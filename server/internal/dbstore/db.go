// Package dbstore 把 SQLite 日志库当作帧数据源。
//
// 现场采集软件把每一帧写成 RTYCTable 的一行：
//
//	RTYCTable(nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))
//
// sData 是整帧的十六进制串（无分隔、无时间戳前缀），nTime 是该帧时间。
//
// 【产品隔离】库里混着两个产品的数据：
//   - nByteCount=420 → 产品 LY，本程序唯一处理对象
//   - nByteCount=598 → 产品 DY（DYC 遥测），无对应表单，全链路过滤
//
// 全库 SQL 层一律带 nByteCount=420，DY 帧不进索引、不进统计、不进导出。
package dbstore

import (
	"encoding/hex"
	"database/sql"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // 纯 Go 实现，无需 CGO
)

// ProductByteCount 是本程序唯一处理的帧长：产品 LY。
// 库里 598 字节帧属于产品 DY（DYC 遥测），无对应参数表，全链路过滤。
const ProductByteCount = 420

// 420 字节帧的参数区布局：22 字节帧头 + 396 字节参数区（+2 字节 CRC）。
// 对应 sData 十六进制串从第 45 个字符（1 基）开始，长度 792 字符。
const (
	LYPayloadOff  = 22
	LYPayloadLen  = 396
	LYSubstrStart = LYPayloadOff*2 + 1 // = 45，SQL substr 从 1 开始
	LYSubstrLen   = LYPayloadLen * 2   // = 792
)

// Layout 描述一帧的布局。
type Layout struct {
	Bytes       int
	PayloadOff  int
	PayloadLen  int
	Description string
}

// Layouts 只保留产品 LY（420 字节）。DY(598) 已按产品隔离要求移除。
var Layouts = map[int]Layout{
	ProductByteCount: {
		Bytes: ProductByteCount, PayloadOff: LYPayloadOff, PayloadLen: LYPayloadLen,
		Description: "产品 LY 标准遥测帧",
	},
}

// FilteredByteCount 是被产品隔离过滤掉的帧长（DY）。
const FilteredByteCount = 598

// LayoutFor 返回该帧长对应的布局。
func LayoutFor(byteCount int) (Layout, bool) {
	l, ok := Layouts[byteCount]
	return l, ok
}

// Frame 是从库里读出的一帧。
type Frame struct {
	RowID     int64
	TimeText  string // 原始 nTime 文本，如 "2024-5-21 14:52:37.524"
	ByteCount int
	// Data 在 Fetch 时是整帧字节；在 EachFrame 时只有参数区（396 字节），
	// 由 payloadOnly 区分。这样可以省掉大字段的整行搬运。
	Data    []byte
	Note    string
	Layout  Layout

	payloadOnly bool
}

// Payload 返回参数区字节。
func (f Frame) Payload() []byte {
	if f.payloadOnly {
		return f.Data
	}
	end := f.Layout.PayloadOff + f.Layout.PayloadLen
	if end > len(f.Data) {
		end = len(f.Data)
	}
	return f.Data[f.Layout.PayloadOff:end]
}

// HexPayload 返回参数区的十六进制串。
func (f Frame) HexPayload() string {
	return strings.ToUpper(fmt.Sprintf("%x", f.Payload()))
}

// Block 直接给出 Parser.ParseRawBlock 需要的字节块，不经过十六进制字符串。
//
// 这是列扫描的热路径：1300 万帧 × 每帧一次 hex 编码/解码纯属浪费，
// 参数区本来就是从库里解出来的原始字节。
func (f Frame) Block() []byte {
	const payloadLen = 426
	buf := make([]byte, payloadLen)
	copy(buf, f.Payload()) // 396 字节，其余补 0
	return buf
}

// WriteBlock 把参数区写进调用方提供的缓冲（长度 426），避免每帧分配。
func (f Frame) WriteBlock(dst []byte) {
	const payloadLen = 426
	for i := range dst {
		dst[i] = 0
	}
	copy(dst, f.Payload())
}

// HexFrame 拼出一个「标准形状」的 896 字符帧，仅用于展示与单帧接口。
//
// Parser 要求 44 hex 帧头 + 852 hex 参数区（= 426 字节），
// 但 DB 的参数区只有 396 字节。因此补零到 426 字节：
// 参数表只用到前 396 字节，多出来的 30 字节本来就是"未映射"区，
// 填 0 不影响任何参数。
//
// 帧头用 083EC 前缀 + 零，仅为满足形状；DB 源不依赖帧头判断
// （它按 rowid 取，不存在抽帧歧义）。
func (f Frame) HexFrame() string {
	const (
		headerHex  = 44
		payloadLen = 426
	)
	head := "083EC" + strings.Repeat("0", headerHex-5)

	p := f.Payload()
	buf := make([]byte, payloadLen)
	copy(buf, p) // 只拷 396 字节，剩余 30 字节保持 0

	return head + hexEncode(buf)
}

const hexDigits = "0123456789ABCDEF"

// hexEncode 是手写的十六进制编码。
//
// 不用 fmt.Sprintf("%x") 或 encoding/hex：这是逐帧热路径，
// fmt 的反射与分配会让 1300 万帧多花几十秒。
func hexEncode(b []byte) string {
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = hexDigits[c>>4]
		out[i*2+1] = hexDigits[c&0x0f]
	}
	return string(out)
}

// Options 是打开数据库的参数。
type Options struct {
	// Path 是 .db 文件路径。
	Path string
	// Layouts 限定要读的帧布局；为空表示用 Layouts 里的全部（目前只有 420）。
	Layouts []int
}

// DB 是帧库句柄。conn 是只读连接（建索引与查询都用），
// writeConn 是删除时懒加载的可写连接（用 mutex 保护）。
type DB struct {
	path    string
	conn    *sql.DB
	layouts []int

	mu        sync.Mutex
	writeConn *sql.DB
}

// Open 以只读方式打开日志库。
//
// 用 modernc.org/sqlite（纯 Go）：本机没有 C 编译器，mattn/go-sqlite3 用不了。
// 连接串里显式 mode=ro，避免误写 14 GB 的现场库。
func Open(opt Options) (*DB, error) {
	abs, err := filepath.Abs(opt.Path)
	if err != nil {
		return nil, err
	}
	layouts := opt.Layouts
	if len(layouts) == 0 {
		for k := range Layouts {
			layouts = append(layouts, k)
		}
	}
	for _, n := range layouts {
		if _, ok := Layouts[n]; !ok {
			return nil, fmt.Errorf("不支持的帧长 %d 字节（已知：%s）", n, layoutList())
		}
	}

	// modernc.org/sqlite 的连接串用 "_pragma=名(值)" 形式，多个用 & 连接。
	// 关键：PRAGMA 必须写在 DSN 里，让**每个**池连接都生效。
	// 若只在 sql.DB.Exec 里设，MaxOpenConns>1 时其余连接拿默认值。
	dsn := fmt.Sprintf(
		"file:%s?mode=ro&_pragma=busy_timeout(10000)&_pragma=query_only(1)&_pragma=cache_size(-131072)",
		filepath.ToSlash(abs))

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	// modernc 版本对并发读支持有限，限制连接数避免抖动
	conn.SetMaxOpenConns(maxInt(2, runtime.NumCPU()/2))
	conn.SetMaxIdleConns(2)

	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("连接数据库失败（%s）: %w", abs, err)
	}

	// DSN 里的 _pragma 已让每个连接生效；这里再 Exec 一次是无害的兜底
	// （某些 modernc 版本对 DSN pragma 解析有差异）。库 14 GB，缓存 128 MB。
	if _, err := conn.Exec("PRAGMA cache_size = -131072"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("设置缓存失败: %w", err)
	}
	return &DB{path: abs, conn: conn, layouts: layouts}, nil
}

func layoutList() string {
	var parts []string
	for n, l := range Layouts {
		parts = append(parts, fmt.Sprintf("%d(参数区@%d)", n, l.PayloadOff))
	}
	return strings.Join(parts, ", ")
}

// maxInt 是 Go 1.20 的 max（内置 max 从 1.21 起才有）。
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// writer 返回可写连接（懒加载）。删除帧时才打开，平时连接串仍是 mode=ro。
func (d *DB) writer() (*sql.DB, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.writeConn != nil {
		return d.writeConn, nil
	}
	// 显式读写模式。注意：modernc 对 DSN 里的 _pragma 解析不稳，
	// busy_timeout 必须在连接建立后用 Exec 显式设置（见下方）。
	// 写连接只有 1 个，但按 DSN 方式设 busy_timeout 仍更稳妥
	// （Exec 只作用于当前连接，未来若改成多连接不会失效）。
	dsn := fmt.Sprintf("file:%s?mode=rw&_pragma=busy_timeout(30000)",
		filepath.ToSlash(d.path))
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开可写连接失败: %w", err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("连接可写库失败: %w", err)
	}
	// 关键：设 busy_timeout，让写操作遇到读锁时等待而不是立刻 SQLITE_BUSY。
	// 现场库还有别的采集进程/只读连接池在读，30 秒足够它们释放共享锁。
	if _, err := conn.Exec("PRAGMA busy_timeout = 30000"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("设置写超时失败: %w", err)
	}
	d.writeConn = conn
	return conn, nil
}

// DeleteFrame 按 rowid 物理删除 RTYCTable 里的一帧。
//
// 只删指定行、不碰其他数据；返回删除是否命中。
// 写操作带重试：现场库可能被采集进程或本程序的只读连接池持有锁，
// SQLITE_BUSY 时等一会儿再试，最多重试 5 次。
func (d *DB) DeleteFrame(rowID int64) (bool, error) {
	w, err := d.writer()
	if err != nil {
		return false, err
	}
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(200*attempt) * time.Millisecond)
		}
		res, err := w.Exec("DELETE FROM RTYCTable WHERE rowid = ?", rowID)
		if err == nil {
			n, err := res.RowsAffected()
			if err != nil {
				return false, err
			}
			return n > 0, nil
		}
		lastErr = err
		// 只有 SQLITE_BUSY / locked 才重试；其他错误立即返回
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "locked") && !strings.Contains(msg, "busy") {
			break
		}
	}
	return false, fmt.Errorf("删除 rowid=%d 失败: %w", rowID, lastErr)
}

func (d *DB) Close() error {
	d.mu.Lock()
	if d.writeConn != nil {
		_ = d.writeConn.Close()
		d.writeConn = nil
	}
	d.mu.Unlock()
	return d.conn.Close()
}

// Path 返回库文件路径。
func (d *DB) Path() string { return d.path }

// Layouts 返回启用的帧长列表。
func (d *DB) Layouts() []int { return append([]int(nil), d.layouts...) }

func (d *DB) layoutFilter() (string, []interface{}) {
	// 产品隔离：只认 420（LY）。d.layouts 即使传了别的值也不放行 DY。
	ns := make([]int, 0, len(d.layouts))
	for _, n := range d.layouts {
		if n == ProductByteCount {
			ns = append(ns, n)
		}
	}
	if len(ns) == 0 {
		ns = []int{ProductByteCount}
	}
	ph := make([]string, len(ns))
	args := make([]interface{}, len(ns))
	for i, n := range ns {
		ph[i] = "?"
		args[i] = n
	}
	return "nByteCount IN (" + strings.Join(ph, ",") + ")", args
}

// Stats 是库级统计。
type Stats struct {
	Rows       int64            `json:"rows"`       // LY 可解析帧数
	TotalRows  int64            `json:"totalRows"`  // 表内总行数
	FilteredDY int64            `json:"filteredDY"` // 被产品隔离过滤的 DY(598) 帧数
	MinTime    string           `json:"minTime"`
	MaxTime   string           `json:"maxTime"`
	PerLayout map[int]int64    `json:"perLayout"`
	Path      string           `json:"path"`
	SizeBytes int64            `json:"sizeBytes"`
}

// CountByteCount 统计某个 nByteCount 的行数（单次带条件 count）。
//
// 只查一列、只匹配一种帧长，比 Probe 的 4 次全表聚合快得多。
func (d *DB) CountByteCount(n int) (int64, error) {
	var c int64
	err := d.conn.QueryRow(
		"SELECT count(*) FROM RTYCTable WHERE nByteCount = ?", n).Scan(&c)
	return c, err
}

// Probe 统计可解析的帧数、时间范围与各布局占比。
//
// 注意：Probe 会做 4 次全表聚合（约 3 分钟），启动路径不要调用它。
// build() 已经遍历了所有 LY 帧，帧数/时间/布局直接从内存拿；
// 启动只需要 CountByteCount(598) 拿 DY 过滤数即可。
func (d *DB) Probe() (*Stats, error) {
	where, args := d.layoutFilter()
	st := &Stats{Path: d.path, PerLayout: map[int]int64{}}

	if err := d.conn.QueryRow("SELECT count(*) FROM RTYCTable").Scan(&st.TotalRows); err != nil {
		return nil, fmt.Errorf("统计总行数失败: %w", err)
	}
	if err := d.conn.QueryRow(
		"SELECT count(*) FROM RTYCTable WHERE "+where, args...).Scan(&st.Rows); err != nil {
		return nil, fmt.Errorf("统计可解析帧数失败: %w", err)
	}
	// 产品隔离核对：统计被过滤掉的 DY(598) 帧数
	if err := d.conn.QueryRow(
		"SELECT count(*) FROM RTYCTable WHERE nByteCount = ?", FilteredByteCount,
	).Scan(&st.FilteredDY); err != nil {
		return nil, fmt.Errorf("统计 DY 过滤帧数失败: %w", err)
	}
	if st.Rows == 0 {
		return st, nil
	}

	// nTime 是 TEXT，格式 'YYYY-M-D H:MM:SS.mmm'，字典序不等于时间序
	// （月/日不补零）。因此按 rowid 的首末行取时间，写作顺序即采集顺序。
	if err := d.conn.QueryRow(
		"SELECT nTime FROM RTYCTable WHERE "+where+" ORDER BY rowid LIMIT 1",
		args...).Scan(&st.MinTime); err != nil {
		return nil, fmt.Errorf("读取起始时间失败: %w", err)
	}
	if err := d.conn.QueryRow(
		"SELECT nTime FROM RTYCTable WHERE "+where+" ORDER BY rowid DESC LIMIT 1",
		args...).Scan(&st.MaxTime); err != nil {
		return nil, fmt.Errorf("读取结束时间失败: %w", err)
	}

	rows, err := d.conn.Query(
		"SELECT nByteCount, count(*) FROM RTYCTable WHERE "+where+" GROUP BY nByteCount", args...)
	if err != nil {
		return nil, fmt.Errorf("统计帧长分布失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		var c int64
		if err := rows.Scan(&n, &c); err != nil {
			return nil, err
		}
		st.PerLayout[n] = c
	}
	return st, rows.Err()
}

// 帧质量标记（[]uint8，每位一个含义）。
const (
	FlagOK          uint8 = 0 // 完全有效
	FlagAllZero     uint8 = 1 << 0
	FlagPadA5       uint8 = 1 << 1
	FlagHexCorrupt  uint8 = 1 << 2
	FlagTimeInvalid uint8 = 1 << 3
)

// FlagNames 用于前端展示与测试。
var FlagNames = map[uint8]string{
	FlagAllZero: "全零帧", FlagPadA5: "0xA5填充", FlagHexCorrupt: "hex损坏",
	FlagTimeInvalid: "时间解析失败",
}

// ClassifyPayload 按参数区字节判断质量标记（不含时间）。
//
// 判定顺序：先全零，再全 A5。实测全零帧约 11%，是采集空转；
// 全 A5 帧是未采样区，也应标为无效。
//
// 注意：**部分 A5 不算无效**。参数表只覆盖前 396 字节，正常帧尾部
// 本来就有 A5 填充，若把"含 A5"判无效会把几乎所有正常帧误杀。
func ClassifyPayload(p []byte, hexErr bool) uint8 {
	var f uint8
	if hexErr {
		f |= FlagHexCorrupt
	}
	if len(p) == 0 {
		return f | FlagAllZero
	}
	// 快速路径：首字节既非 0 也非 A5，说明整帧不可能是全零/全 A5，
	// 直接返回。绝大多数正常帧走这条，避免 396 字节 × 810 万帧的逐字节循环。
	first := p[0]
	if first != 0 && first != 0xA5 {
		return f
	}
	// 慢速路径：首字节是 0 或 A5，才需要确认是否整帧都相同。
	target := first
	for _, b := range p[1:] {
		if b != target {
			return f // 混合，正常帧
		}
	}
	if target == 0 {
		return f | FlagAllZero
	}
	return f | FlagPadA5
}

// IsValidFrame 判断一个标记是否代表可作为有效数据。
// 全零、全A5、hex 损坏、时间无效的帧都不能用。
func IsValidFrame(f uint8) bool {
	return f&(FlagAllZero|FlagPadA5|FlagHexCorrupt|FlagTimeInvalid) == 0
}

// Row 是遍历时的一帧（不含数据体，便于先建索引）。
type Row struct {
	RowID     int64
	TimeText  string
	ByteCount int
}

// FullRow 是建索引时带参数区的一帧，用于打质量标记。
type FullRow struct {
	RowID     int64
	TimeText  string
	ByteCount int
	// Hex 是参数区的原始 hex 串（792 字符）。质量判断直接在 hex 上做，
	// 避免每帧 792 字符的 hex 解码——那是启动阶段最大的开销。
	Hex    string
	HexErr bool // hex 串含非法字符
}

// IsAllByte 判断一段 hex 串是否全部由同一字节（如 "00" / "A5"）重复构成。
func IsAllByte(hexStr string, b byte) bool {
	if hexStr == "" {
		return false
	}
	hi, lo := hexDigits[b>>4], hexDigits[b&0x0f]
	for i := 0; i < len(hexStr); i += 2 {
		if i+1 >= len(hexStr) || hexStr[i] != hi || hexStr[i+1] != lo {
			return false
		}
	}
	return true
}

// EachRow 按 rowid 顺序遍历所有可解析帧的元信息。
//
// 先只读 nTime/nByteCount 建索引，真正取 sData 留到查询时——这样
// 1300 万行的索引可以在几十秒内建好，而不用把 14 GB 数据搬进内存。
// EachRow 顺序遍历所有 LY 帧的元信息（不含数据体）。
// 生产路径用 EachFullRow 建索引；本方法供诊断/测试核对库内容。
func (d *DB) EachRow(fn func(Row) error) error {
	where, args := d.layoutFilter()
	q := "SELECT rowid, nTime, nByteCount FROM RTYCTable WHERE " + where + " ORDER BY rowid"
	rows, err := d.conn.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.RowID, &r.TimeText, &r.ByteCount); err != nil {
			return err
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// EachFullRow 顺序遍历所有 LY 帧，同时取参数区用于打质量标记。
//
// 建索引阶段用这个（一次性读 nTime + 参数区 sData），避免先建索引
// 再二次扫描。substr 固定 45/792，只搬参数区、不搬整帧。
// EachFullRow 按 rowid 顺序遍历，带出质量判断需要的 hex 串。
//
// includeFiltered=true 时不加 nByteCount 过滤，回调能看见 DY(598) 行
// （Hex 为空、ByteCount=598），供 build 顺带统计过滤数，
// 免去单独一次 count(*) 全表扫描。
func (d *DB) EachFullRow(batch int, includeFiltered bool, fn func([]FullRow) error) error {
	if batch <= 0 {
		batch = 512
	}
	where := "1=1"
	var args []interface{}
	if !includeFiltered {
		where, args = d.layoutFilter()
	}
	// 参数区偏移只对 420 有效；用 CASE 让 DY 行的 substr 落空（不搬数据）。
	q := fmt.Sprintf(
		"SELECT rowid, nTime, nByteCount, "+
			"CASE WHEN nByteCount = %d THEN substr(sData, %d, %d) ELSE '' END "+
			"FROM RTYCTable WHERE %s ORDER BY rowid",
		ProductByteCount, LYSubstrStart, LYSubstrLen, where)

	rows, err := d.conn.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	buf := make([]FullRow, 0, batch)
	for rows.Next() {
		var (
			id    int64
			timeS string
			bcRaw sql.NullString // 库里 34 行异常帧的 nByteCount 是乱码文本，需容错
			data  string
		)
		if err := rows.Scan(&id, &timeS, &bcRaw, &data); err != nil {
			return err
		}
		// 非法 nByteCount 的行直接跳过（含 DY 之外的异常帧）
		if !bcRaw.Valid {
			continue
		}
		bc, err := strconv.Atoi(strings.TrimSpace(bcRaw.String))
		if err != nil {
			continue
		}
		buf = append(buf, FullRow{
			RowID: id, TimeText: timeS, ByteCount: bc,
			Hex: data, HexErr: !isHexString(data),
		})
		if len(buf) >= batch {
			if err := fn(buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
	}
	if len(buf) > 0 {
		if err := fn(buf); err != nil {
			return err
		}
	}
	return rows.Err()
}

// isHexString 判断整串是否为合法 hex（无空白、偶数长度）。
func isHexString(s string) bool {
	if len(s)%2 != 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

// EachFrame 按 rowid 顺序顺序遍历所有可解析帧。
//
// 这是**唯一**适合大库的遍历方式：实测顺序读 1300 万行约 130 秒，
// 而按 rowid 随机取（每批 512 个 IN 查询）要 25400 次往返、慢一个量级。
//
// 关键优化：用 substr 在 SQL 层只取参数区对应的那一段十六进制字符，
// 而不是把整行 1196/840 字符都搬进 Go。参数区 396 字节 = 792 hex 字符，
// 相比 598 字节帧的 1196 字符能少传 34%。
func (d *DB) EachFrame(batch int, fn func([]Frame) error) error {
	return d.eachFrameRange(batch, 0, 0, fn)
}

// EachFrameBetween 只遍历 rowid 落在 [lo, hi] 的帧。
//
// 这是交互式查询的正道：看图只关心一个时间段，没必要翻整库。
// 传 lo=0, hi=0 表示不限。
func (d *DB) EachFrameBetween(batch int, lo, hi int64, fn func([]Frame) error) error {
	return d.eachFrameRange(batch, lo, hi, fn)
}

func (d *DB) eachFrameRange(batch int, lo, hi int64, fn func([]Frame) error) error {
	if batch <= 0 {
		batch = 256
	}
	where, args := d.layoutFilter()
	cond := where
	if lo > 0 {
		cond += " AND rowid >= ?"
		args = append(args, lo)
	}
	if hi > 0 {
		cond += " AND rowid <= ?"
		args = append(args, hi)
	}

	// 产品隔离后所有帧都是 420 字节，参数区固定从第 45 个字符开始、
	// 长度 792 字符（396 字节）。不再需要按 nByteCount 分支的 CASE。
	q := fmt.Sprintf(
		"SELECT rowid, nTime, nByteCount, substr(sData, %d, %d) "+
			"FROM RTYCTable WHERE %s ORDER BY rowid",
		LYSubstrStart, LYSubstrLen, cond)

	rows, err := d.conn.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	buf := make([]Frame, 0, batch)
	for rows.Next() {
		var (
			id    int64
			timeS string
			bc    int
			data  string
		)
		if err := rows.Scan(&id, &timeS, &bc, &data); err != nil {
			return err
		}
		lay, ok := LayoutFor(bc)
		if !ok {
			continue
		}
		payload, err := decodeHex(data)
		if err != nil {
			continue // 单帧损坏跳过
		}
		buf = append(buf, Frame{
			RowID: id, TimeText: timeS, ByteCount: bc,
			Data: payload, Layout: lay, payloadOnly: true,
		})
		if len(buf) >= batch {
			if err := fn(buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
	}
	if len(buf) > 0 {
		if err := fn(buf); err != nil {
			return err
		}
	}
	return rows.Err()
}

// RowIDRange 返回第 a..b 帧（按索引下标）对应的 rowid 区间。
//
// 索引里 rowid 升序排列，所以下标区间直接映射成 rowid 区间，
// 用 rowid 过滤比全表扫再丢弃快得多。
// RowIDFor 把按时间排序后的帧下标映射回库 rowid。
// 供诊断/测试核对索引；生产路径直接用 DBStore.rowIDs。
func (d *DB) RowIDFor(idx int, rowIDs []int64) (int64, bool) {
	if idx < 0 || idx >= len(rowIDs) {
		return 0, false
	}
	return rowIDs[idx], true
}

// Fetch 按 rowid 批量取帧数据。返回 rowid -> 原始字节。
//
// 批量而不是逐条：单条查询要 4~5 ms，1300 万帧光往返就要十几小时。
func (d *DB) Fetch(rowIDs []int64) (map[int64]Frame, error) {
	out := make(map[int64]Frame, len(rowIDs))
	if len(rowIDs) == 0 {
		return out, nil
	}
	ph := make([]string, len(rowIDs))
	args := make([]interface{}, len(rowIDs))
	for i, id := range rowIDs {
		ph[i] = "?"
		args[i] = id
	}
	where, wargs := d.layoutFilter()
	q := "SELECT rowid, nTime, nByteCount, sData, sShuoMing FROM RTYCTable WHERE " +
		where + " AND rowid IN (" + strings.Join(ph, ",") + ")"
	qargs := append(append([]interface{}{}, wargs...), args...)

	rows, err := d.conn.Query(q, qargs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id     int64
			timeS  string
			bc     int
			data   string
			note   sql.NullString
		)
		if err := rows.Scan(&id, &timeS, &bc, &data, &note); err != nil {
			return nil, err
		}
		lay, ok := LayoutFor(bc)
		if !ok {
			continue
		}
		raw, err := decodeHex(data)
		if err != nil {
			continue // 单帧损坏不影响整体
		}
		out[id] = Frame{
			RowID: id, TimeText: timeS, ByteCount: bc,
			Data: raw, Note: note.String, Layout: lay,
		}
	}
	return out, rows.Err()
}

// decodeHex 把十六进制串解成字节。
//
// 走 encoding/hex 的批量解码，不用逐字符循环：后者是纯 Go 循环，
// 1300 万行 × 1196 字符会花掉几十秒；标准库对 ASCII hex 有专门优化。
// 库里的 sData 不应含空白（实测无），但为稳妥先做一次快速检查，
// 只有确实含空白时才走慢路径。
func decodeHex(s string) ([]byte, error) {
	if s == "" {
		return nil, fmt.Errorf("空帧")
	}
	// 快速判断是否全为 hex 且无空白
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		clean = false
		break
	}
	if clean {
		if len(s)%2 != 0 {
			return nil, fmt.Errorf("十六进制长度为奇数")
		}
		out := make([]byte, len(s)/2)
		if _, err := hex.Decode(out, []byte(s)); err != nil {
			return nil, err
		}
		return out, nil
	}

	// 含空白/杂字符：先过滤再做长度检查
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			buf = append(buf, c)
		}
	}
	if len(buf)%2 != 0 {
		return nil, fmt.Errorf("十六进制长度为奇数")
	}
	out := make([]byte, len(buf)/2)
	if _, err := hex.Decode(out, buf); err != nil {
		return nil, err
	}
	return out, nil
}
