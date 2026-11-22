package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"lydata/server/internal/bmconv"
	"lydata/server/internal/store"
)

// handleSource 返回当前数据源路径（供前端展示/确认切换结果）。
func (s *Server) handleSource(w http.ResponseWriter, r *http.Request) {
	root := ""
	if s.Store != nil {
		root = s.Store.Root()
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"root":     root,
		"kind":     s.Store.Kind(),
		"dir":      filepath.Dir(root),
		"switched": s.Holder != nil,
	})
}

// handleListBm 列出数据源目录下的 .bm 文件（供前端选择）。
func (s *Server) handleListBm(w http.ResponseWriter, r *http.Request) {
	dir := s.bmSearchDir()
	type item struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	items := []item{}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".bm") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if fi, err := e.Info(); err == nil {
				items = append(items, item{Name: e.Name(), Path: full, Size: fi.Size()})
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name > items[j].Name })
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"dir":   dir,
		"files": items,
	})
}

// bmSearchDir 返回 .bm 默认搜索目录：当前数据源所在目录。
func (s *Server) bmSearchDir() string {
	if s.DataDir == "" {
		return "."
	}
	return filepath.Dir(s.DataDir)
}

// handleBm2Db 把 .bm 转换成可读取的 SQLite db，并可选切换到新数据源。
//
// 参数：
//   src    —— .bm 路径（绝对路径；缺省时自动取目录下唯一/最新的 .bm）
//   dst    —— 输出 db 路径（缺省时把 .bm 同名换成 .db，前缀 bm_）
//   switch —— 1/true 表示转换完成后切换数据源并重建索引（默认 1）
func (s *Server) handleBm2Db(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	src := strings.TrimSpace(q.Get("src"))
	if src == "" {
		candidates := listBmFiles(s.bmSearchDir())
		if len(candidates) == 0 {
			writeErr(w, http.StatusBadRequest, "未找到 .bm 文件，请用 src 指定路径")
			return
		}
		src = candidates[0]
	}
	absSrc, err := filepath.Abs(src)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bm 路径无效: %v", err)
		return
	}
	if fi, err := os.Stat(absSrc); err != nil || fi.IsDir() {
		writeErr(w, http.StatusNotFound, "bm 文件不存在: %s", absSrc)
		return
	}

	dst := strings.TrimSpace(q.Get("dst"))
	if dst == "" {
		base := strings.TrimSuffix(filepath.Base(absSrc), filepath.Ext(absSrc))
		dst = filepath.Join(filepath.Dir(absSrc), "bm_"+base+".db")
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "输出路径无效: %v", err)
		return
	}
	// 不允许把数据源 RTYC.db 覆盖掉
	if s.DataDir != "" && samePath(absDst, s.DataDir) {
		writeErr(w, http.StatusBadRequest, "输出 db 不能覆盖当前数据源 RTYC.db")
		return
	}

	doSwitch := q.Get("switch") != "0" && !strings.EqualFold(q.Get("switch"), "false")

	res, err := bmconv.Convert(absSrc, absDst)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "bm 转换失败: %v", err)
		return
	}

	if doSwitch {
		if s.Holder == nil {
			writeErr(w, http.StatusInternalServerError, "当前服务未启用数据源切换（请重启服务）")
			return
		}
		newStore, err := store.OpenDB(store.DBOptions{Path: absDst, ParamSet: s.ParamSet})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "新 db 建立索引失败: %v", err)
			return
		}
		old := s.Holder.Swap(newStore)
		// 不立即 Close 旧 store：可能还有在途读请求持有它。
		// 交给进程退出时统一释放（切换次数有限，可接受）。
		_ = old
		res.Switched = true
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":      true,
		"result":  res,
		"message": fmt.Sprintf("已转换 %d 条记录为 %d 帧", res.Records, res.Frames),
		"elapsed": res.Elapsed,
	})
}

// listBmFiles 返回目录下的 .bm 绝对路径，按修改时间倒序。
func listBmFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type withTime struct {
		path string
		mt   time.Time
	}
	var ws []withTime
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".bm") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		ws = append(ws, withTime{filepath.Join(dir, e.Name()), fi.ModTime()})
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].mt.After(ws[j].mt) })
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.path)
	}
	return out
}

func samePath(a, b string) bool {
	aa, ea := filepath.Abs(a)
	bb, eb := filepath.Abs(b)
	if ea != nil || eb != nil {
		return false
	}
	return strings.EqualFold(aa, bb)
}

// handleUploadBm 接收前端拖入的 .bm 文件，保存到数据源目录后返回其路径。
// 前端拿到路径再调用 /api/bm2db 转换（这样进度条由前端控制，转换阶段也可显示）。
func (s *Server) handleUploadBm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	// 限制 512MB，防止误传超大文件
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "解析上传失败: %v", err)
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少文件字段 file: %v", err)
		return
	}
	defer file.Close()

	name := filepath.Base(hdr.Filename)
	if !strings.EqualFold(filepath.Ext(name), ".bm") {
		writeErr(w, http.StatusBadRequest, "只接受 .bm 文件，收到: %s", name)
		return
	}
	dir := s.bmSearchDir()
	// 防覆盖：同名时加时间戳
	dst := filepath.Join(dir, name)
	if _, err := os.Stat(dst); err == nil {
		ts := time.Now().Format("20060102_150405")
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		dst = filepath.Join(dir, fmt.Sprintf("%s_%s.bm", stem, ts))
	}
	out, err := os.Create(dst)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建上传文件失败: %v", err)
		return
	}
	n, err := io.Copy(out, file)
	out.Close()
	if err != nil {
		os.Remove(dst)
		writeErr(w, http.StatusInternalServerError, "写入上传文件失败: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "path": dst, "name": filepath.Base(dst), "size": n,
	})
}

// handleListDb 列出数据源目录下的 .db 文件（供"打开数据库"选择）。
func (s *Server) handleListDb(w http.ResponseWriter, r *http.Request) {
	dir := s.bmSearchDir()
	type item struct {
		Name    string `json:"name"`
		Path    string `json:"path"`
		Size    int64  `json:"size"`
		Current bool   `json:"current"`
	}
	items := []item{}
	curRoot := ""
	if s.Store != nil {
		curRoot = s.Store.Root()
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".db") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if fi, err := e.Info(); err == nil {
				items = append(items, item{
					Name: e.Name(), Path: full, Size: fi.Size(),
					Current: samePath(full, curRoot),
				})
			}
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Current != items[j].Current {
			return items[i].Current
		}
		return items[i].Name > items[j].Name
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{"dir": dir, "files": items})
}

// handleOpenDb 切换当前数据源到指定 .db 文件（重建索引后生效）。
func (s *Server) handleOpenDb(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		writeErr(w, http.StatusBadRequest, "缺少 path 参数")
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil || !looksLikeDbFile(abs) {
		writeErr(w, http.StatusBadRequest, "不是有效的数据库文件: %s", path)
		return
	}
	if s.Holder == nil {
		writeErr(w, http.StatusInternalServerError, "当前服务未启用数据源切换")
		return
	}
	start := time.Now()
	newStore, err := store.OpenDB(store.DBOptions{Path: abs, ParamSet: s.ParamSet})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "打开数据库失败: %v", err)
		return
	}
	s.Holder.Swap(newStore)
	st := newStore.Stats()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "root": abs, "frames": st.Frames,
		"elapsed": time.Since(start).Round(time.Millisecond).String(),
	})
}

// looksLikeDbFile 判断文件是否像 SQLite 库（扩展名或头字节）。
func looksLikeDbFile(p string) bool {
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
	buf := make([]byte, 15)
	n, _ := fh.Read(buf)
	return n == 15 && string(buf) == "SQLite format 3"
}
