// Command server 是 LYData 的 Go 后端：把 SQLite 日志库当数据源，对外提供曲线 API。
//
// 前端与参数表已嵌入二进制，双击即可运行；也可以用 -web / -sheet 指定外部文件。
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"lydata/server/internal/api"
	"lydata/server/internal/assets"
	"lydata/server/internal/params"
	"lydata/server/internal/store"
)

var (
	// version 由构建脚本用 -ldflags "-X main.version=..." 注入。
	version = "dev"
	// commit 同上。
	commit = "none"
	// buildTime 同上。
	buildTime = "unknown"
)

// usage 打印用法。位置参数与 -data 等价，两种都列出来。
func usage() {
	out := flag.CommandLine.Output()
	fmt.Fprintf(out, "LYData —— 电池测试数据分析\n\n")
	fmt.Fprintf(out, "用法:\n")
	fmt.Fprintf(out, "  LYData.exe [数据目录] [选项]\n")
	fmt.Fprintf(out, "  LYData.exe -data D:\\测试数据\n\n")
	fmt.Fprintf(out, "示例:\n")
	fmt.Fprintf(out, "  LYData.exe ./data                    用当前目录下的 data\n")
	fmt.Fprintf(out, "  LYData.exe D:\\测试数据 -addr :8770   指定目录并对局域网开放\n")
	fmt.Fprintf(out, "  LYData.exe -info                     只看数据概况\n\n")
	fmt.Fprintf(out, "选项:\n")
	flag.PrintDefaults()
}

// splitArgs 把命令行分成「位置参数」和「选项」两组，使位置参数可以写在任意位置。
//
// 规则：
//   - 以 - 或 -- 开头的视为选项；布尔开关不带值，非布尔选项的值紧跟其后。
//   - 其余视为位置参数。
//   - "--" 之后的全部当位置参数。
//
// 只有非布尔选项才需要消费下一个 token，这里用 flag 已注册的类型判断。
func splitArgs(args []string) (pos []string, flags []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		flags = append(flags, a)
		if strings.Contains(name, "=") {
			continue // -data=x 形式自带值
		}
		// 查这个 flag 是否需要值
		f := flag.Lookup(name)
		if f == nil {
			// 未知选项，交给 flag 报错
			continue
		}
		if isBoolFlag(f) {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return pos, flags, nil
}

// isBoolFlag 判断该 flag 是否为布尔开关（不需要跟值）。
func isBoolFlag(f *flag.Flag) bool {
	type boolFlag interface{ IsBoolFlag() bool }
	if bf, ok := f.Value.(boolFlag); ok {
		return bf.IsBoolFlag()
	}
	return false
}

func main() {
	var (
		dbPath   = flag.String("data", "", "SQLite 日志库路径，如 .\\db\\RTYC.db（默认自动查找）")
		sheet    = flag.String("sheet", "", "参数表 xlsx 路径（默认用内置参数表）")
		webDir   = flag.String("web", "", "前端目录（默认用内置前端）")
		addr     = flag.String("addr", "127.0.0.1:8770", "监听地址，用 :8770 可对局域网开放")
		maxPts   = flag.Int("max-points", 4000, "曲线单次返回的最大点数")
		// DB 源默认不预热：Columns() 会整表扫 1300 万帧，8 列要几分钟，
		// 而用户打开页面只关心选中的几条曲线。需要时显式 -warm N。
		warm     = flag.Int("warm", 0, "启动时后台预热前 N 个参数列（默认 0；大库预热会扫全表）")
		infoOnly = flag.Bool("info", false, "只打印数据概况然后退出")
		showVer  = flag.Bool("version", false, "打印版本号然后退出")
		openURL  = flag.Bool("open", true, "启动后尝试用默认浏览器打开页面")
	)
	flag.Usage = usage
	// Go 的 flag 遇到第一个位置参数就停止解析，`LYData.exe ./data -addr :8770`
	// 里的 -addr 会被当成第二个位置参数。这里先做一遍分离：
	// 把非选项的参数摘出来当数据目录，剩下的照常交给 flag 解析。
	posArgs, flagArgs, err := splitArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n\n", err)
		usage()
		pauseStdin()
		os.Exit(2)
	}
	if err := flag.CommandLine.Parse(flagArgs); err != nil {
		// flag 已经自己打印了错误和用法
		pauseStdin()
		os.Exit(2)
	}
	if len(posArgs) > 1 {
		fmt.Fprintf(os.Stderr, "错误: 只能指定一个数据目录，收到 %d 个: %v\n\n", len(posArgs), posArgs)
		usage()
		pauseStdin()
		os.Exit(2)
	}
	if len(posArgs) == 1 {
		if *dbPath != "" {
			fmt.Fprintf(os.Stderr, "错误: 数据库路径不能同时用 -data 和位置参数指定\n\n")
			usage()
			pauseStdin()
			os.Exit(2)
		}
		*dbPath = posArgs[0]
	}

	if *showVer {
		fmt.Printf("LYData %s (commit %s, built %s)\n", version, commit, buildTime)
		return
	}

	root := appRoot()
	fmt.Printf("LYData %s  —— 电池测试数据分析\n", version)
	fmt.Printf("程序目录 : %s\n", root)

	// 分组表：打包版用 embed 的 groups.xlsx；开发版 params.Load 会读同目录的 分组.xlsx。
	// 必须在 loadParams 之前注入——参数集是在加载时就把 Group 写进每个 Param 的。
	if gb := assets.GroupsBytes(); len(gb) > 0 {
		params.SetGroupsSource(gb)
	}

	// ---- 参数表：外部优先，否则用内置 ----
	paramSet, sheetLabel, err := loadParams(*sheet)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("参数表   : %s\n", sheetLabel)

	// ---- SQLite 日志库 ----
	// 显式（-data 或位置参数）> 环境变量 LYDATA_DATA_DIR > 程序目录\db\RTYC.db。
	// 相对路径：命令行参数按当前工作目录解释；环境变量按程序目录解释。
	explicit, fromOsEnv := *dbPath, false
	if explicit == "" {
		explicit = os.Getenv("LYDATA_DATA_DIR")
		fromOsEnv = explicit != ""
	}
	if explicit == "" {
		// 自动查找：程序目录及逐级向上的 db\RTYC.db
		up := root
		for i := 0; i < 4; i++ {
			cand := filepath.Join(up, "db", "RTYC.db")
			if _, err := os.Stat(cand); err == nil {
				explicit = cand
				break
			}
			parent := filepath.Dir(up)
			if parent == up {
				break
			}
			up = parent
		}
	}
	if explicit == "" || !looksLikeDB(explicit) {
		fmt.Fprintf(os.Stderr, "\n找不到可用的 SQLite 日志库。\n")
		if explicit != "" {
			fmt.Fprintf(os.Stderr, "指定路径不是有效数据库: %s\n", explicit)
		}
		fmt.Fprintf(os.Stderr, "\n请这样启动：\n")
		fmt.Fprintf(os.Stderr, "  LYData.exe -data \"%s\"\n", filepath.Join(root, "db", "RTYC.db"))
		fmt.Fprintf(os.Stderr, "  或设置环境变量 LYDATA_DATA_DIR\n")
		pauseStdin()
		os.Exit(1)
	}
	if !filepath.IsAbs(explicit) {
		if fromOsEnv {
			explicit = filepath.Join(root, explicit)
		} else if cwd, err := os.Getwd(); err == nil {
			explicit = filepath.Join(cwd, explicit)
		}
	}
	srcPath, err := filepath.Abs(explicit)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("数据源   : %s（SQLite 日志库）\n", srcPath)

	fmt.Printf("参数     : %d 个，占用 %d bit，数据区 %d bit，未映射 %g 字节\n",
		len(paramSet.Params), paramSet.UsedBits, paramSet.PayloadBits, paramSet.UnusedBytes())

	t0 := time.Now()
	reader, err := store.OpenDB(store.DBOptions{
		Path:     srcPath,
		ParamSet: paramSet,
	})
	if err != nil {
		fatal(err)
	}
	defer reader.Close()
	fmt.Printf("索引     : %d 帧，用时 %v\n",
		reader.Stats().Frames, time.Since(t0).Round(time.Millisecond))

	if *infoOnly {
		s := reader.Stats()
		fmt.Printf("时间范围 : %s ~ %s\n", s.StartTime, s.EndTime)
		for _, f := range s.Files {
			fmt.Printf("  %-32s 帧=%d\n", f.Name, f.Frames)
		}
		return
	}

	// ---- 前端 ----
	var webFS fs.FS
	if *webDir != "" {
		webFS = os.DirFS(*webDir)
	} else if assets.HasWeb() {
		webFS, err = assets.WebFS()
		if err != nil {
			fatal(fmt.Errorf("内置前端不可用: %w", err))
		}
	}
	if webFS == nil {
		fmt.Printf("提示：没有前端资源，仅提供 API\n")
	}

	// 用可切换 reader 包装：bm2db 转换完成后可运行时切换到新 db，
	// 无需重启进程。Close 交给进程退出，避免切换时在途读请求持有旧 store。
	holder := store.NewSwitchableReader(reader)
	srv := &api.Server{
		Store: holder, ParamSet: paramSet, WebFS: webFS,
		DataDir: srcPath, MaxPoints: *maxPts, Holder: holder,
	}

	// ---- 端口占用时自动顺延 ----
	ln, finalAddr, err := listen(*addr)
	if err != nil {
		fatal(err)
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	url := "http://" + finalAddr
	if strings.HasPrefix(finalAddr, ":") {
		url = "http://127.0.0.1" + finalAddr
	}
	fmt.Printf("\n服务已启动: %s\n", url)
	if webFS != nil {
		fmt.Printf("浏览器打开: %s/\n", url)
	}
	fmt.Printf("API 示例  : %s/api/series?codes=ZDN118\n", url)
	fmt.Printf("按 Ctrl+C 退出\n\n")

	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "服务异常: %v\n", err)
		}
	}()

	// ---- 后台预热 ----
	if *warm > 0 {
		go warmUp(reader, paramSet, *warm)
	}

	// ---- 打开浏览器 ----
	if *openURL && webFS != nil {
		go func() {
			time.Sleep(400 * time.Millisecond)
			openBrowser(url + "/")
		}()
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	fmt.Println("\n正在关闭……")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

func warmUp(st store.Reader, set *params.Set, n int) {
	if n > len(set.Params) {
		n = len(set.Params)
	}
	codes := make([]string, 0, n)
	for _, p := range set.Params[:n] {
		codes = append(codes, p.Code)
	}
	t := time.Now()
	if _, err := st.Columns(codes); err != nil {
		fmt.Fprintf(os.Stderr, "预热失败: %v\n", err)
		return
	}
	fmt.Printf("预热完成: %d 列，用时 %v\n", len(codes), time.Since(t).Round(time.Millisecond))
}

func loadParams(external string) (*params.Set, string, error) {
	if external != "" {
		set, err := params.Load(external, "")
		if err != nil {
			return nil, "", fmt.Errorf("读取参数表 %s 失败: %w", external, err)
		}
		return set, external, nil
	}
	if len(assets.SheetBytes()) > 0 {
		set, err := params.LoadBytes(assets.SheetBytes(), "", "内置参数表")
		if err == nil {
			return set, fmt.Sprintf("内置（%s）", assets.SheetName), nil
		}
		// 内置表异常时退回磁盘查找
		fmt.Fprintf(os.Stderr, "内置参数表不可用（%v），尝试从磁盘查找\n", err)
	}
	// 未内置时从磁盘找：先看程序目录，再逐级向上（开发时 exe 常在
	// dist\...\ 或临时目录，参数表在仓库根）。
	var cands []string
	seen := map[string]bool{}
	addCand := func(dir string) {
		for _, rel := range []string{
			filepath.Join("docs", "表单（公开）.xlsx"),
			"表单（公开）.xlsx",
			filepath.Join("data", "表单（公开）.xlsx"),
			filepath.Join("config", "表单（公开）.xlsx"),
		} {
			p := filepath.Join(dir, rel)
			if abs, err := filepath.Abs(p); err == nil && !seen[abs] {
				seen[abs] = true
				cands = append(cands, abs)
			}
		}
	}
	addCand(appRoot())
	if wd, err := os.Getwd(); err == nil && wd != appRoot() {
		addCand(wd)
	}
	up := appRoot()
	for i := 0; i < 3; i++ {
		parent := filepath.Dir(up)
		if parent == up {
			break
		}
		up = parent
		addCand(up)
	}

	for _, p := range cands {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		set, err := params.Load(p, "")
		if err != nil {
			return nil, "", fmt.Errorf("参数表 %s 无法解析: %w", p, err)
		}
		return set, p, nil
	}
	return nil, "", fmt.Errorf(
		"找不到参数表：请用 -sheet 指定，或放在 %s",
		filepath.Join(appRoot(), "docs", "表单（公开）.xlsx"))
}

// listen 尝试监听 addr；端口被占用时依次尝试后续端口。
func listen(addr string) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, ln.Addr().String(), nil
	}
	host, portStr, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return nil, "", fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	var port int
	if _, e := fmt.Sscanf(portStr, "%d", &port); e != nil || port == 0 {
		return nil, "", fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	for i := 1; i <= 20; i++ {
		cand := net.JoinHostPort(host, fmt.Sprintf("%d", port+i))
		if l, e := net.Listen("tcp", cand); e == nil {
			fmt.Fprintf(os.Stderr, "提示：端口 %d 已被占用，改用 %d\n", port, port+i)
			return l, l.Addr().String(), nil
		}
	}
	return nil, "", fmt.Errorf("监听 %s 失败，后续 20 个端口也被占用: %w", addr, err)
}

// appRoot 返回可执行文件所在目录；开发模式下退回工作目录。
func appRoot() string {
	exe, err := os.Executable()
	if err == nil {
		if resolved, e := filepath.EvalSymlinks(exe); e == nil {
			exe = resolved
		}
		dir := filepath.Dir(exe)
		// go run / go test 时 exe 在临时目录，改用工作目录
		if !strings.Contains(strings.ToLower(dir), "go-build") {
			return dir
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// resolveDataDir 按优先级挑一个能用的数据目录，返回绝对路径与所有尝试过的候选。
// 显式指定（-data / 环境变量）时只认它，不做猜测。
//
// 自动查找会向上走几层，因为开发时 exe 常位于 dist\LYData-x.y.z-windows-x64\，
// 而源数据在仓库根的 data\。
// looksLikeDB 判断给定路径是否是 SQLite 日志库。
//
// 认 .db/.sqlite/.db3 扩展名，或文件头为 "SQLite format 3"。
// 后者兜住现场把库改成别的名字的情况。
func looksLikeDB(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return false
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".db", ".sqlite", ".sqlite3", ".db3":
		return true
	}
	fh, err := os.Open(p)
	if err != nil {
		return false
	}
	defer fh.Close()
	buf := make([]byte, 16)
	n, _ := fh.Read(buf)
	return n >= 15 && string(buf[:15]) == "SQLite format 3"
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "错误: %v\n", err)
	pauseStdin()
	os.Exit(1)
}

// pauseStdin 在双击运行时（stdin 是控制台）暂停，方便看到错误信息。
// 重定向或管道时不暂停，避免脚本卡住。
func pauseStdin() {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return
	}
	// 只有字符设备（控制台）才等待
	if fi.Mode()&os.ModeCharDevice == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "\n按回车键退出……")
	_, _ = os.Stdin.Read(make([]byte, 1))
}
