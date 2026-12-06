// Package api 提供 HTTP 接口。
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"lydata/server/internal/frame"
	"lydata/server/internal/params"
	"lydata/server/internal/store"
)

// Server 持有依赖。
type Server struct {
	// Store 是只读帧数据源；可以是 txt 目录（*store.Store）
	// 或 SQLite 日志库（*store.DBStore）。
	Store    store.Reader
	ParamSet *params.Set
	// WebFS 非空时托管前端（可以是嵌入的 FS 或 os.DirFS）。
	WebFS fs.FS
	// DataDir 用于展示给前端。
	DataDir string
	// MaxPoints 是曲线接口单次返回的点数上限。
	MaxPoints int
	// Holder 是运行时可切换数据源的持有者。为 nil 时 Store 为静态数据源，
	// bm2db 切换功能不可用（测试中直接构造 Server 时常见）。
	Holder *store.SwitchableReader
}

// Handler 组装路由。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/meta", s.handleMeta)
	mux.HandleFunc("/api/params", s.handleParams)
	mux.HandleFunc("/api/stats", s.handleStats)
	mux.HandleFunc("/api/series", s.handleSeries)
	mux.HandleFunc("/api/frame", s.handleFrame)
	mux.HandleFunc("/api/frame/delete", s.handleDeleteFrame)
	mux.HandleFunc("/api/table", s.handleTable)
	mux.HandleFunc("/api/reload", s.handleReload)
	mux.HandleFunc("/api/source", s.handleSource)
	mux.HandleFunc("/api/bm/files", s.handleListBm)
	mux.HandleFunc("/api/bm2db", s.handleBm2Db)
	mux.HandleFunc("/api/bm/upload", s.handleUploadBm)
	mux.HandleFunc("/api/db/list", s.handleListDb)
	mux.HandleFunc("/api/db/open", s.handleOpenDb)
	mux.HandleFunc("/api/db/split", s.handleDbSplit)
	mux.HandleFunc("/api/db/merge", s.handleDbMerge)
	mux.HandleFunc("/api/fs/browse", s.handleFsBrowse)
	mux.HandleFunc("/api/export/frame.csv", s.handleFrameCSV)
	mux.HandleFunc("/api/export/series.csv", s.handleSeriesCSV)
	mux.HandleFunc("/api/export/series.xlsx", s.handleSeriesXLSX)
	if s.WebFS != nil {
		mux.Handle("/", s.staticHandler())
	}
	return logMiddleware(corsMiddleware(sameOriginMiddleware(mux)))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":   true,
		"time": time.Now().Format(time.RFC3339),
	})
}

// handleMeta 一次性给前端所需的全部元信息。
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	st := s.Store.Stats()
	lo, hi := s.Store.Bounds()
	nCols, maxCols := s.Store.CacheInfo()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"params":     s.ParamSet.Params,
		"groupOrder": s.ParamSet.GroupOrder,
		"stats":      st,
		"quality":    s.Store.Quality(),
		"timeRange":  map[string]interface{}{"minMs": lo, "maxMs": hi},
		"frameCount": st.Frames,
		"cache":      map[string]int{"columns": nCols, "max": maxCols},
		"precision":  params.Precision,
	})
}

func (s *Server) handleParams(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"params": s.ParamSet.Params})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Store.Stats())
}

// handleReload 重新扫描数据目录，让新放进来的 txt 立刻可用。
func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if err := s.Store.Reload(); err != nil {
		writeErr(w, http.StatusInternalServerError, "重新扫描失败: %v", err)
		return
	}
	st := s.Store.Stats()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":       true,
		"frames":   st.Frames,
		"files":    st.FileCount,
		"elapsed":  time.Since(start).Round(time.Millisecond).String(),
		"start":    st.StartTime,
		"end":      st.EndTime,
	})
}

// loadColumnsRange 取 [lo, hi) 区间的列，遇索引重建自动重试一次。
//
// 返回的每列长度都是 hi-lo，下标是区间相对的。
func (s *Server) loadColumnsRange(codes []string, lo, hi int) (map[string][]float64, error) {
	for attempt := 0; attempt < 2; attempt++ {
		cols, err := s.Store.ColumnsRange(codes, lo, hi)
		if err == nil {
			return cols, nil
		}
		if !errors.Is(err, store.ErrStale) {
			return nil, err
		}
	}
	return nil, store.ErrStale
}

// applyValidOnly 把无效帧的列值置 NaN，使其不进导出与统计。
// 返回是否启用了该开关。
func (s *Server) applyValidOnly(r *http.Request, codes []string, lo, hi int, cols map[string][]float64) bool {
	q := r.URL.Query()
	validOnly := q.Get("validOnly") == "1" || q.Get("validOnly") == "true"
	if !validOnly {
		return false
	}
	mask := s.Store.ValidMask(lo, hi)
	for _, code := range codes {
		col := cols[code]
		for i, ok := range mask {
			if !ok && i < len(col) {
				col[i] = math.NaN()
			}
		}
	}
	return true
}

// loadColumns 取整列，遇索引重建自动重试一次。
//
// 列扫描要花 1 秒多，期间用户点了「重扫数据」就会作废；
// 重试一次即可拿到按新索引算的列，无需把错误抛给用户。
func (s *Server) loadColumns(codes []string) (map[string][]float64, error) {
	for attempt := 0; attempt < 2; attempt++ {
		cols, err := s.Store.Columns(codes)
		if err == nil {
			return cols, nil
		}
		if !errors.Is(err, store.ErrStale) {
			return nil, err
		}
	}
	return nil, store.ErrStale
}

// seriesResponse 是曲线接口的返回。
type seriesResponse struct {
	Times  []string             `json:"times"`
	TimeMs []int64              `json:"timeMs"`
	// FrameIdx[k] 是曲线第 k 个点对应的全局帧序号（tooltip 显示"第几帧"）。
	FrameIdx []int `json:"frameIdx"`
	Series map[string][]*float64 `json:"series"`
	// Stats 每列的统计，便于前端直接显示 min/max/avg。
	Stats    map[string]colStat `json:"stats"`
	// Alerts 每列的越限统计（次数/区间/极值时间戳）。
	Alerts   map[string]colAlert `json:"alerts"`
	Total    int                `json:"total"`
	Returned int                `json:"returned"`
	Step     int                `json:"step"`
	FromMs   int64              `json:"fromMs"`
	ToMs     int64              `json:"toMs"`
	Invalid  map[string]int     `json:"invalid"`
	// FilteredOut 是被条件过滤掉的帧数（Total 中不满足条件的帧）。
	FilteredOut int `json:"filteredOut"`
	// HitIdx 每个参数在抽稀后曲线点中的越限下标（前端 markPoint 高亮用）。
	HitIdx map[string][]int `json:"hitIdx"`
}

type colStat struct {
	Min   *float64 `json:"min"`
	Max   *float64 `json:"max"`
	Avg   *float64 `json:"avg"`
	Count int      `json:"count"`
}

// colAlert 是一列参数的越限汇总。
type colAlert struct {
	Enabled   bool    `json:"enabled"`
	Lo        float64 `json:"lo"`
	Hi        float64 `json:"hi"`
	Count     int     `json:"count"`     // 越限帧数
	Ratio     float64 `json:"ratio"`     // 越限占比
	FirstMs   int64   `json:"firstMs"`   // 首次越限时间
	LastMs    int64   `json:"lastMs"`    // 末次越限时间
	MinMs     int64   `json:"minMs"`     // 越低限极值时间
	MaxMs     int64   `json:"maxMs"`     // 越高限极值时间
	MinVal    float64 `json:"minVal"`    // 最低值
	MaxVal    float64 `json:"maxVal"`    // 最高值
	// SpikeIdx 是越限帧在区间内的相对下标（用于前端高亮），最多保留一批。
	SpikeIdx []int `json:"spikeIdx"`
}

// handleSeries 返回指定参数在时间区间内的曲线。
// 查询：codes=ZDN118,ZDN129 & from=<ms|字符串> & to=... & maxPoints=2000 & mode=auto|raw
func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawCodes := strings.TrimSpace(q.Get("codes"))
	if rawCodes == "" {
		rawCodes = strings.TrimSpace(q.Get("code"))
	}
	if rawCodes == "" {
		writeErr(w, http.StatusBadRequest, "缺少 codes 参数")
		return
	}
	var codes []string
	seen := map[string]bool{}
	for _, c := range strings.Split(rawCodes, ",") {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		if _, ok := s.ParamSet.Find(c); !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("参数 %s 不存在", c))
			return
		}
		seen[c] = true
		codes = append(codes, c)
	}
	if len(codes) == 0 {
		writeErr(w, http.StatusBadRequest, "codes 为空")
		return
	}

	lo, hi := s.Store.Bounds()
	fromMs, err := frame.ParseMs(q.Get("from"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	toMs, err := frame.ParseMs(q.Get("to"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if fromMs == 0 {
		fromMs = lo
	}
	if toMs == 0 {
		toMs = hi
	}
	if toMs < fromMs {
		fromMs, toMs = toMs, fromMs
	}

	// maxPoints 语义：
	//   未传      -> 用服务端默认（-max-points）
	//   > 0       -> 按该点数抽稀
	//   = 0       -> 不抽稀，返回全部帧（前端「全量」档位用这个）
	//   < 0 或非法 -> 忽略，用默认
	maxPoints := s.MaxPoints
	if v := q.Get("maxPoints"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			if n == 0 {
				maxPoints = 0 // 0 表示不抽稀，见下方 step 计算
			} else {
				maxPoints = n
			}
		}
	}
	raw := q.Get("mode") == "raw"

	// 1) 选出区间内的帧下标
	idxLo, idxHi := s.Store.RangeIndices(fromMs, toMs)
	total := idxHi - idxLo
		if total <= 0 {
		writeJSON(w, http.StatusOK, &seriesResponse{
			Times: []string{}, TimeMs: []int64{}, FrameIdx: []int{}, Series: map[string][]*float64{},
			Stats: map[string]colStat{}, Alerts: map[string]colAlert{}, Invalid: map[string]int{},
			HitIdx: map[string][]int{},
			Total: 0, Returned: 0, Step: 1,
			FromMs: fromMs, ToMs: toMs,
		})
		return
	}

	// 先取 [idxLo, idxHi) 的列数据（区间相对下标），再决定抽稀。
	// 只有拿到列才能做保尖峰抽稀（等间隔抽稀看不到尖峰）。
	cols, err := s.loadColumnsRange(codes, idxLo, idxHi)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 用独立快照：并发删除会原地移动 times 底层数组，直接拿共享 slice
	// 会让本次请求的 picked 下标与缩短后的数组错位甚至越界。
	times := s.Store.TimesSnapshot()

	// 删除可能与本次查询并发发生：以实际拿到的列长度为准，
	// 避免 total 用的是删除前的值、cols 却是删除后的（长度不一致会越界）。
	if len(codes) > 0 {
		if n := len(cols[codes[0]]); n > 0 && n < total {
			total = n
			if idxLo+total > len(times) {
				total = len(times) - idxLo
			}
			if total < 0 {
				total = 0
			}
		}
	}
	if total <= 0 {
		writeJSON(w, http.StatusOK, &seriesResponse{
			Times: []string{}, TimeMs: []int64{}, FrameIdx: []int{},
			Series: map[string][]*float64{}, Stats: map[string]colStat{},
			Alerts: map[string]colAlert{}, Invalid: map[string]int{},
			HitIdx: map[string][]int{}, Total: 0, Returned: 0, Step: 1,
			FromMs: fromMs, ToMs: toMs,
		})
		return
	}

	// "仅有效帧"开关：把无效帧（全零/A5/hex损坏等）的列值置 NaN，
	// 这样它们既不进曲线也不进统计。
	s.applyValidOnly(r, codes, idxLo, idxHi, cols)

	// 条件过滤：只保留满足所有条件的帧（帧级 AND）。
	// 不满足条件的帧在全部列里置 NaN，与 validOnly 同等对待。
	filteredOut, err := s.applyRequestFilters(r, codes, idxLo, idxHi, cols)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	// 保尖峰抽稀：对每列取 min/max 并合并成同一个下标集合。
	var relPicked []int
	if raw || maxPoints <= 0 || total <= maxPoints {
		relPicked = make([]int, total)
		for i := range relPicked {
			relPicked[i] = i
		}
	} else {
		relPicked = decimateIndices(cols, codes, total, maxPoints)
	}
	// picked 是绝对帧下标
	picked := make([]int, len(relPicked))
	for k, i := range relPicked {
		picked[k] = idxLo + i
	}
	step := 1
	if len(picked) < total {
		step = total / len(picked)
		if step < 1 {
			step = 1
		}
	}

	resp := &seriesResponse{
		Times:  make([]string, len(picked)),
		TimeMs: make([]int64, len(picked)),
		FrameIdx: make([]int, len(picked)),
		Series: make(map[string][]*float64, len(codes)),
		Stats:  make(map[string]colStat, len(codes)),
		Alerts: make(map[string]colAlert, len(codes)),
		Total:  total, Returned: len(picked), Step: step,
		FromMs: fromMs, ToMs: toMs,
		Invalid: map[string]int{},
		HitIdx:  map[string][]int{},
		FilteredOut: filteredOut,
	}
	for k, fi := range picked {
		resp.TimeMs[k] = times[fi]
		resp.Times[k] = frame.FormatMs(times[fi])
		resp.FrameIdx[k] = fi
	}
	for _, code := range codes {
		col := cols[code]
		def, _ := s.ParamSet.Find(code)
		vals := make([]*float64, len(picked))
		var st colStat
		var sum float64
		invalid := 0
		// 统计按**全区间**算，不受抽稀影响。
		// 尖峰（过冲、掉零正是电池测试最关心的）现在也一定在曲线里。
		al := colAlert{
			Enabled: def.RangeValid,
			Lo:      def.RangeLo, Hi: def.RangeHi,
		}
		// 上界取 min(len(col), len(times)-idxLo)：删除并发可能让 times 快照
		// 比 cols 短，直接用 len(col) 会 times[idxLo+i] 越界。
		statN := len(col)
		if t := len(times) - idxLo; t < statN {
			statN = t
		}
		if statN < 0 {
			statN = 0
		}
		for i := 0; i < statN; i++ {
			v := col[i]
			if math.IsNaN(v) {
				continue
			}
			if st.Min == nil || v < *st.Min {
				m := v
				st.Min = &m
			}
			if st.Max == nil || v > *st.Max {
				m := v
				st.Max = &m
			}
			sum += v
			st.Count++

			// 越限统计
			if !def.InRange(v) {
				ms := times[idxLo+i]
				al.Count++
				if al.Count == 1 {
					al.FirstMs = ms
					al.MinVal, al.MaxVal = v, v
					al.MinMs, al.MaxMs = ms, ms
				} else {
					al.LastMs = ms
					if v < al.MinVal {
						al.MinVal, al.MinMs = v, ms
					}
					if v > al.MaxVal {
						al.MaxVal, al.MaxMs = v, ms
					}
				}
				if len(al.SpikeIdx) < 500 {
					al.SpikeIdx = append(al.SpikeIdx, i)
				}
			}
		}
		if st.Count > 0 {
			avg := sum / float64(st.Count)
			st.Avg = &avg
		}
		if al.Count > 0 && st.Count > 0 {
			al.Ratio = float64(al.Count) / float64(st.Count)
		}
		// 曲线点用抽稀结果，同时记录哪些抽稀点是越限的（前端高亮）
		hits := make([]int, 0)
		for k, i := range relPicked {
			if i >= len(col) || idxLo+i >= len(times) {
				continue
			}
			v := col[i]
			if math.IsNaN(v) {
				invalid++
				continue
			}
			vv := v
			vals[k] = &vv
			if !def.InRange(v) {
				hits = append(hits, k)
			}
		}
		resp.HitIdx[code] = hits
		resp.Series[code] = vals
		resp.Stats[code] = st
		resp.Alerts[code] = al
		resp.Invalid[code] = invalid
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleFrame 返回单帧明细：index=<帧下标> 或 time=<时间>
func (s *Server) handleFrame(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if v := q.Get("index"); v != "" {
		i, err := strconv.Atoi(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "index 必须是整数")
			return
		}
		d, err := s.Store.LoadFrame(i)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, d)
		return
	}
	if v := q.Get("time"); v != "" {
		ms, err := frame.ParseMs(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		i, ok := s.Store.NearestIndex(ms)
		if !ok {
			writeErr(w, http.StatusNotFound, "没有找到匹配的帧")
			return
		}
		d, err := s.Store.LoadFrame(i)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, d)
		return
	}
	writeErr(w, http.StatusBadRequest, "需要 index 或 time 参数")
}

// handleDeleteFrame 删除指定帧（POST /api/frame/delete?index=N）。
//
// 会物理删除 SQLite 里的原始行并同步内存索引。此操作不可撤销。
func (s *Server) handleDeleteFrame(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "删除帧需要 POST")
		return
	}
	v := r.URL.Query().Get("index")
	if v == "" {
		writeErr(w, http.StatusBadRequest, "缺少 index 参数")
		return
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 {
		writeErr(w, http.StatusBadRequest, "index 必须是非负整数")
		return
	}
	if err := s.Store.DeleteFrame(i); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "deleted": i,
		"frames": s.Store.FrameCount(),
	})
}

// handleTable 返回区间内的明细表（分页）。
func (s *Server) handleTable(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lo, hi := s.Store.Bounds()
	fromMs, err := frame.ParseMs(q.Get("from"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	toMs, err := frame.ParseMs(q.Get("to"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if fromMs == 0 {
		fromMs = lo
	}
	if toMs == 0 {
		toMs = hi
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 2000 {
			limit = n
		}
	}
	offset := 0
	if v := q.Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	var codes []string
	for _, c := range strings.Split(q.Get("codes"), ",") {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, ok := s.ParamSet.Find(c); !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("参数 %s 不存在", c))
			return
		}
		codes = append(codes, c)
	}
	if len(codes) == 0 {
		writeErr(w, http.StatusBadRequest, "缺少 codes 参数")
		return
	}

	idxLo, idxHi := s.Store.RangeIndices(fromMs, toMs)
	total := idxHi - idxLo
	if total < 0 {
		total = 0
	}
	cols, err := s.loadColumns(codes)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	times := s.Store.TimesSnapshot()

	rows := make([]map[string]interface{}, 0, limit)
	// 删除并发：收缩上界，避免 times/cols 比 idxHi 短
	end := idxHi
	if len(times) < end {
		end = len(times)
	}
	for i := idxLo + offset; i < end && len(rows) < limit; i++ {
		if len(codes) > 0 && i >= len(cols[codes[0]]) {
			break
		}
		row := map[string]interface{}{
			"index": i,
			"time":  frame.FormatMs(times[i]),
			"timeMs": times[i],
		}
		for _, c := range codes {
			v := cols[c][i]
			if math.IsNaN(v) {
				row[c] = nil
			} else {
				row[c] = v
			}
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"rows": rows, "total": total, "offset": offset, "limit": limit, "codes": codes,
	})
}

// serveFile 从 fs.FS 读取并写出文件（Go 1.20 没有 http.ServeFileFS）。
func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "读取 %s 失败", name)
		return
	}
	st, err := fs.Stat(fsys, name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "读取 %s 失败", name)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(int64(len(data)), 10))
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, name, st.ModTime(), bytes.NewReader(data))
}

// staticHandler 提供前端产物，未命中时回落到 index.html（SPA）。
// WebFS 可以是嵌入的 embed.FS，也可以是 os.DirFS，路径一律用正斜杠。
func (s *Server) staticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || name == "." {
			name = "index.html"
		}
		if st, err := fs.Stat(s.WebFS, name); err == nil && !st.IsDir() {
			// 带哈希的资源名可长缓存
			if strings.Contains(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			serveFile(w, r, s.WebFS, name)
			return
		}
		if _, err := fs.Stat(s.WebFS, "index.html"); err != nil {
			writeErr(w, http.StatusNotFound, "前端资源缺失（缺少 index.html）")
			return
		}
		// SPA 回落：任何未命中的路由都交给前端
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		serveFile(w, r, s.WebFS, "index.html")
	})
}

// ---- 工具 ----

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, format string, args ...interface{}) {
	writeJSON(w, code, map[string]interface{}{
		"error": fmt.Sprintf(format, args...),
		"code":  code,
	})
}

// sameOriginMiddleware 保护写端点免受跨站请求伪造（CSRF）。
//
// CORS 是 *，跨站 no-cors 简单 POST 无需预检就能发出；若不加防护，
// 任意网页都能静默调用删帧/重建索引，破坏 14 GB 生产库。
//
// 规则：
//   - 只校验写端点（删帧、重建索引），读端点不受影响
//   - Origin/Referer 非空时，其 host 必须与请求 Host 同源，否则 403
//   - 无 Origin/Referer（curl、本机脚本）放行，不破坏现场用法
//   - 不用 CSRF token（会破坏 curl 调用）
func sameOriginMiddleware(next http.Handler) http.Handler {
	guarded := map[string]bool{
		"/api/frame/delete": true,
		"/api/reload":       true,
		"/api/bm2db":        true,
		"/api/bm/upload":    true,
		"/api/db/open":      true,
		"/api/db/split":     true,
		"/api/db/merge":     true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !guarded[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if !sameHost(origin, r.Host) {
				writeErr(w, http.StatusForbidden, "跨站请求被拒绝（Origin 与 Host 不同源）")
				return
			}
		} else if ref := r.Header.Get("Referer"); ref != "" {
			if !sameHost(ref, r.Host) {
				writeErr(w, http.StatusForbidden, "跨站请求被拒绝（Referer 与 Host 不同源）")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameHost 判断 rawURL 的 host 是否与 hostPort 一致。
func sameHost(rawURL, hostPort string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, hostPort)
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		if d := time.Since(start); d > 800*time.Millisecond {
			fmt.Fprintf(os.Stderr, "[慢查询] %s%s 用时 %v\n", r.URL.Path, queryString(r), d.Round(time.Millisecond))
		}
	})
}

func queryString(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}
