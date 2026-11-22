package store

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"lydata/server/internal/dbstore"
	"lydata/server/internal/frame"
	"lydata/server/internal/params"
)

// DBStore 把 SQLite 日志库当成帧数据源，实现与 txt 版一致的 Reader。
//
// 设计要点（都来自实测）：
//
//   - **索引只读元信息**。1300 万行、14 GB，先把 rowid + nTime + nByteCount
//     扫一遍建内存索引（约 40 秒），sData 留到查询时按 rowid 批量取。
//     实测按 rowid 精确取 100 帧只要 0.00 秒，而 count(*) 全表要 30 秒。
//   - **按 rowid 区间批量取帧**。列扫描一次取一批（默认 512 帧），
//     用 IN 查询而不是逐条，避免 1300 万次往返。
//   - **不做整列缓存常驻**。32.5 万帧 × 8 字节 = 2.6 MB/列还能接受，
//     但 1300 万帧 × 8 字节 = 104 MB/列，所以 DB 源的列缓存上限更小。
type DBStore struct {
	mu     sync.RWMutex
	scanMu sync.Mutex

	db       *dbstore.DB
	paramSet *params.Set
	parser   *frame.Parser
	code2i   map[string]int

	// rowIDs[i] 是第 i 帧（按时间升序）在库里的 rowid。
	rowIDs []int64
	// times[i] 是第 i 帧的毫秒时间戳。
	times []int64
	// byteCounts[i] 是第 i 帧的原始 nByteCount。
	byteCounts []int32
	// flags[i] 是第 i 帧的质量标记（见 dbstore.Flag*）。
	flags []uint8
	// quality 是各标记类型的计数与有效帧数。
	quality QualitySummary

	pad    []frame.Value
	padRaw []int64

	generation uint64
	builtAt    time.Time

	cols     map[string][]float64
	colOrder []string
	maxCols  int
}

// QualitySummary 是数据质量概览（供 /api/meta 与前端统计条）。
type QualitySummary struct {
	Total         int            `json:"total"`
	Valid         int            `json:"valid"`
	AllZero       int            `json:"allZero"`
	PadA5         int            `json:"padA5"`
	HexCorrupt    int            `json:"hexCorrupt"`
	TimeInvalid   int            `json:"timeInvalid"`
	// Exception 为历史字段：产品隔离后非 420 帧不进索引，恒为 0。
	// 保留以兼容 API 形状，勿用于判断。
	Exception     int            `json:"exception"`
	FilteredDY    int64          `json:"filteredDY"`
}

// dbMaxCachedCols 比 txt 版小：DB 的帧数可能高一个数量级。
const dbMaxCachedCols = 8

// DBOptions 是打开 DB 源的参数。
type DBOptions struct {
	Path     string
	Layouts  []int
	ParamSet *params.Set
}

// OpenDB 打开 SQLite 日志库并建立内存索引。
func OpenDB(opt DBOptions) (*DBStore, error) {
	if opt.ParamSet == nil {
		return nil, errors.New("缺少参数表")
	}
	db, err := dbstore.Open(dbstore.Options{Path: opt.Path, Layouts: opt.Layouts})
	if err != nil {
		return nil, err
	}
	s := &DBStore{
		db:       db,
		paramSet: opt.ParamSet,
		parser:   frame.NewParser(opt.ParamSet),
		code2i:   opt.ParamSet.CodeIndex(),
		cols:     map[string][]float64{},
		maxCols:  dbMaxCachedCols,
	}
	if s.pad, err = s.parser.PadValues(); err != nil {
		db.Close()
		return nil, err
	}
	s.padRaw = s.parser.PadRaw()

	if err := s.build(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// build 扫一遍元信息+参数区建内存索引，并为每帧打质量标记。
func (s *DBStore) build() error {
	verbose := os.Getenv("LY_BUILD_VERBOSE") != ""
	var buildStart time.Time
	if verbose {
		buildStart = time.Now()
	}
	var (
		ids    []int64
		times  []int64
		counts []int32
		flags  []uint8
	)
	qs := QualitySummary{}

	// 建索引阶段一次性读参数区，直接分类，避免二次扫描 14 GB 库。
	scanStart := time.Now()
	err := s.db.EachFullRow(512, true, func(batch []dbstore.FullRow) error {
		for _, r := range batch {
			// DY(598) 行顺带计数，不解析、不进索引（产品隔离）
			if r.ByteCount == dbstore.FilteredByteCount {
				qs.FilteredDY++
				continue
			}
			if r.ByteCount != dbstore.ProductByteCount {
				continue
			}
			ms, ok := dbstore.ParseTime(r.TimeText)
			// 质量分类直接在 hex 串上做，省掉每帧 792 字符的解码。
			var flag uint8
			if r.HexErr {
				flag |= dbstore.FlagHexCorrupt
			} else if dbstore.IsAllByte(r.Hex, 0) {
				flag |= dbstore.FlagAllZero
			} else if dbstore.IsAllByte(r.Hex, 0xA5) {
				flag |= dbstore.FlagPadA5
			}
			if !ok {
				flag |= dbstore.FlagTimeInvalid
			}

			// 累计质量统计（每帧只计一次各维度）
			qs.Total++
			if flag&dbstore.FlagAllZero != 0 {
				qs.AllZero++
			}
			if flag&dbstore.FlagPadA5 != 0 {
				qs.PadA5++
			}
			if flag&dbstore.FlagHexCorrupt != 0 {
				qs.HexCorrupt++
			}
			if flag&dbstore.FlagTimeInvalid != 0 {
				qs.TimeInvalid++
			}
			if dbstore.IsValidFrame(flag) {
				qs.Valid++
			}

			// 时间解析失败的帧无法进入时间轴，跳过（但已计入统计）
			if !ok {
				continue
			}
			ids = append(ids, r.RowID)
			times = append(times, ms)
			counts = append(counts, int32(r.ByteCount))
			flags = append(flags, flag)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("扫描日志库失败: %w", err)
	}
	if verbose {
		fmt.Fprintf(errOut(), "[build] 扫描+分类 %v（%d 帧）\n",
			time.Since(scanStart).Round(time.Millisecond), len(ids))
	}
	if len(ids) == 0 {
		return errors.New("日志库里没有可用的帧")
	}

	// 库里按 rowid 写入即采集顺序，但不同表单混在一起时时间可能不完全单调；
	// 这里做一次稳定排序保证 Times 单调，RangeIndices 才能二分。
	sortStart := time.Now()
	idx := make([]int, len(ids))
	for i := range idx {
		idx[i] = i
	}
	stableSortByTime(idx, times)
	if verbose {
		fmt.Fprintf(errOut(), "[build] 排序 %v\n", time.Since(sortStart).Round(time.Millisecond))
	}

	s.mu.Lock()
	s.rowIDs = make([]int64, len(idx))
	s.times = make([]int64, len(idx))
	s.byteCounts = make([]int32, len(idx))
	s.flags = make([]uint8, len(idx))
	for k, i := range idx {
		s.rowIDs[k] = ids[i]
		s.times[k] = times[i]
		s.byteCounts[k] = counts[i]
		s.flags[k] = flags[i]
	}
	// DY 过滤数已在 EachFullRow(includeFiltered=true) 一遍扫描中顺带统计，
	// 不再需要额外的 count(*) 全表扫描。
	s.quality = qs
	atomic.AddUint64(&s.generation, 1)
	s.builtAt = time.Now()
	s.cols = map[string][]float64{}
	s.colOrder = nil
	s.mu.Unlock()
	if verbose {
		fmt.Fprintf(errOut(), "[build] 总计 %v\n", time.Since(buildStart).Round(time.Millisecond))
	}
	return nil
}

// stableSortByTime 对下标按 times 升序做稳定排序（插入排序 + 分块，避免
// 引入 sort 包的开销；1300 万条实际接近有序，插入排序很合适）。
func stableSortByTime(idx []int, times []int64) {
	// 先做一轮块内插入排序（块大小 64）
	const block = 64
	for start := 0; start < len(idx); start += block {
		end := start + block
		if end > len(idx) {
			end = len(idx)
		}
		for i := start + 1; i < end; i++ {
			v := idx[i]
			t := times[v]
			j := i - 1
			for j >= start && times[idx[j]] > t {
				idx[j+1] = idx[j]
				j--
			}
			idx[j+1] = v
		}
	}
	// 再按块归并（每块已有序）
	tmp := make([]int, len(idx))
	for size := block; size < len(idx); size *= 2 {
		for lo := 0; lo < len(idx); lo += size * 2 {
			mid := lo + size
			hi := lo + size*2
			if mid > len(idx) {
				mid = len(idx)
			}
			if hi > len(idx) {
				hi = len(idx)
			}
			if mid >= hi {
				continue
			}
			i, j, k := lo, mid, lo
			for i < mid && j < hi {
				if times[idx[i]] <= times[idx[j]] {
					tmp[k] = idx[i]
					i++
				} else {
					tmp[k] = idx[j]
					j++
				}
				k++
			}
			for i < mid {
				tmp[k] = idx[i]
				i++
				k++
			}
			for j < hi {
				tmp[k] = idx[j]
				j++
				k++
			}
			copy(idx[lo:hi], tmp[lo:hi])
		}
	}
}

// RawFrames 批量取 [lo, hi) 区间的原始帧 hex，key 是绝对帧下标。
//
// 供 xlsx 第二张表用。DB 里存的是变长帧（420/598 字节），
// 这里统一转成 896 hex 的"标准形状"（参数区补零），与单帧接口一致。
func (s *DBStore) RawFrames(lo, hi int) (map[int]RawFrame, error) {
	s.mu.RLock()
	n := len(s.rowIDs)
	if lo < 0 {
		lo = 0
	}
	if hi > n {
		hi = n
	}
	if hi < lo {
		hi = lo
	}
	var loID, hiID int64
	if hi > lo {
		loID, hiID = s.rowIDs[lo], s.rowIDs[hi-1]
	}
	rowIDs := s.rowIDs
	s.mu.RUnlock()

	out := make(map[int]RawFrame, hi-lo)
	if hi == lo {
		return out, nil
	}
	pos := lo
	err := s.db.EachFrameBetween(512, loID, hiID, func(batch []dbstore.Frame) error {
		for _, f := range batch {
			for pos < hi && rowIDs[pos] < f.RowID {
				pos++
			}
			if pos >= hi || rowIDs[pos] != f.RowID {
				continue
			}
			out[pos] = RawFrame{Hex: f.HexFrame(), RowID: f.RowID}
		}
		return nil
	})
	return out, err
}

func (s *DBStore) Kind() string { return "db" }

func (s *DBStore) Root() string { return s.db.Path() }

func (s *DBStore) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := Stats{
		Kind: "db", Dir: s.db.Path(),
		Frames: len(s.rowIDs), Params: len(s.paramSet.Params),
		UsedBits:    s.paramSet.UsedBits,
		PayloadBits: s.paramSet.PayloadBits,
		UnusedBytes: s.paramSet.UnusedBytes(),
		BuiltAt:     s.builtAt.Format(time.RFC3339),
	}
	if len(s.times) > 0 {
		out.StartTime = dbstore.FormatTime(s.times[0])
		out.EndTime = dbstore.FormatTime(s.times[len(s.times)-1])
	}
	// 把库文件当作「一个文件」展示，保持与 txt 版界面一致
	out.Files = []FileMeta{{
		Name:   fileNameOf(s.db.Path()),
		Frames: len(s.rowIDs),
	}}
	out.FileCount = 1
	return out
}

func (s *DBStore) Bounds() (int64, int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.times) == 0 {
		return 0, 0
	}
	return s.times[0], s.times[len(s.times)-1]
}

func (s *DBStore) FrameCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.rowIDs)
}

// Times 返回每帧毫秒时间戳（调用方只读）。
func (s *DBStore) Times() []int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.times
}

// TimesSnapshot 返回时间戳的独立副本，避免并发删除移动底层数组。
func (s *DBStore) TimesSnapshot() []int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]int64, len(s.times))
	copy(out, s.times)
	return out
}

// Flags 返回每帧质量标记（调用方只读）。
func (s *DBStore) Flags() []uint8 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.flags
}

// Quality 返回数据质量概览。
func (s *DBStore) Quality() QualitySummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.quality
}

// ValidMask 返回 [lo,hi) 区间每帧是否有效。
func (s *DBStore) ValidMask(lo, hi int) []bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if lo < 0 {
		lo = 0
	}
	if hi > len(s.flags) {
		hi = len(s.flags)
	}
	if hi < lo {
		hi = lo
	}
	out := make([]bool, hi-lo)
	for i := lo; i < hi; i++ {
		out[i-lo] = dbstore.IsValidFrame(s.flags[i])
	}
	return out
}

func (s *DBStore) Generation() uint64 { return atomic.LoadUint64(&s.generation) }

func (s *DBStore) CacheInfo() (int, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.cols), s.maxCols
}

func (s *DBStore) RangeIndices(fromMs, toMs int64) (int, int) {
	times := s.Times()
	lo := lowerBound(times, fromMs)
	hi := upperBound(times, toMs)
	if hi < lo {
		hi = lo
	}
	return lo, hi
}

func (s *DBStore) NearestIndex(ms int64) (int, bool) {
	times := s.Times()
	if len(times) == 0 {
		return 0, false
	}
	i := lowerBound(times, ms)
	switch {
	case i == 0:
		return 0, true
	case i >= len(times):
		return len(times) - 1, true
	}
	if times[i]-ms < ms-times[i-1] {
		return i, true
	}
	return i - 1, true
}

func (s *DBStore) LoadFrame(i int) (*FrameDetail, error) {
	s.mu.RLock()
	n := len(s.rowIDs)
	if i < 0 || i >= n {
		s.mu.RUnlock()
		return nil, fmt.Errorf("帧下标 %d 越界（共 %d 帧）", i, n)
	}
	rowID := s.rowIDs[i]
	ms := s.times[i]
	flag := s.flags[i]
	s.mu.RUnlock()

	frames, err := s.db.Fetch([]int64{rowID})
	if err != nil {
		return nil, err
	}
	f, ok := frames[rowID]
	if !ok {
		return nil, fmt.Errorf("rowid %d 取帧失败", rowID)
	}
	vals, err := s.parser.Parse(f.HexFrame())
	if err != nil {
		return nil, err
	}

	out := make(map[string]interface{}, len(s.paramSet.Params))
	for j, def := range s.paramSet.Params {
		if vals[j].IsHex {
			out[def.Code] = vals[j].Text
		} else {
			out[def.Code] = vals[j].Num
		}
	}
	// 单帧查看：无效帧也允许查看（用户要能排查），但返回标记供前端提示
	var labels []string
	for bit, name := range dbstore.FlagNames {
		if flag&bit != 0 {
			labels = append(labels, name)
		}
	}
	return &FrameDetail{
		Index: i, File: fileNameOf(s.db.Path()), Offset: rowID, Seq: int32(i + 1),
		Time: dbstore.FormatTime(ms), TimeMs: ms,
		Values: out, RawFrame: f.HexFrame(),
		Flag: flag, FlagLabels: labels,
	}, nil
}

// ColumnsRange 只取 [lo, hi) 区间的列，返回的每列长度都是 hi-lo。
//
// 这是交互式查询的正确入口。全表 1300 万行扫一遍要 130 秒，
// 而用户看图通常只关心一个时间段；按 rowid 区间过滤后，
// 查 1 小时数据只需扫几千行、几十毫秒。
func (s *DBStore) ColumnsRange(codes []string, lo, hi int) (map[string][]float64, error) {
	s.mu.RLock()
	n := len(s.rowIDs)
	if lo < 0 {
		lo = 0
	}
	if hi > n {
		hi = n
	}
	if hi < lo {
		hi = lo
	}
	var loID, hiID int64
	if hi > lo {
		loID = s.rowIDs[lo]
		hiID = s.rowIDs[hi-1]
	}
	rowIDs := s.rowIDs
	gen := atomic.LoadUint64(&s.generation)
	// 先确认 code 都存在
	idxs := make([]int, 0, len(codes))
	for _, c := range codes {
		idx, ok := s.code2i[c]
		if !ok {
			s.mu.RUnlock()
			return nil, fmt.Errorf("参数 %s 不存在", c)
		}
		idxs = append(idxs, idx)
	}
	s.mu.RUnlock()

	span := hi - lo
	out := make(map[string][]float64, len(codes))
	cols := make([][]float64, len(codes))
	for i := range cols {
		cols[i] = make([]float64, span)
		for k := range cols[i] {
			cols[i][k] = math.NaN()
		}
	}
	if span == 0 {
		for i, c := range codes {
			out[c] = cols[i]
		}
		return out, nil
	}

	// 区间内按 rowid 顺序扫，线性推进下标
	pos := lo
	blockBuf := make([]byte, 426)
	err := s.db.EachFrameBetween(512, loID, hiID, func(batch []dbstore.Frame) error {
		for _, f := range batch {
			for pos < hi && rowIDs[pos] < f.RowID {
				pos++
			}
			if pos >= hi || rowIDs[pos] != f.RowID {
				continue
			}
			off := pos - lo
			f.WriteBlock(blockBuf)
			raws := s.parser.ParseRawBlock(blockBuf)
			for j, idx := range idxs {
				if v, ok := s.parser.ColumnValue(idx, raws[idx], s.padRaw[idx]); ok {
					cols[j][off] = v
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.Generation() != gen {
		return nil, ErrStale
	}
	for i, c := range codes {
		out[c] = cols[i]
	}
	return out, nil
}

// Columns 批量取列。
//
// 必须**顺序扫一遍全表**，不能按 rowid 分批随机取：
// 实测顺序读 1300 万行约 113 秒，而 512 一组的随机 IN 查询要 25400 次
// 往返、慢一个量级。一次顺读把所有请求的列都填上，多列几乎不加价。
//
// 代价是每次冷查一列都要重扫全表（约 2 分钟）。为此缓存必须够大、
// 且同一批 code 应一次请求完（前端正好是这么用的：一次最多 8 条曲线）。
func (s *DBStore) Columns(codes []string) (map[string][]float64, error) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	s.mu.RLock()
	out := make(map[string][]float64, len(codes))
	var todo []string
	var idxs []int
	for _, c := range codes {
		if col, ok := s.cols[c]; ok {
			out[c] = col
			continue
		}
		idx, ok := s.code2i[c]
		if !ok {
			s.mu.RUnlock()
			return nil, fmt.Errorf("参数 %s 不存在", c)
		}
		todo = append(todo, c)
		idxs = append(idxs, idx)
	}
	n := len(s.rowIDs)
	rowIDs := s.rowIDs
	gen := atomic.LoadUint64(&s.generation)
	s.mu.RUnlock()
	if len(todo) == 0 {
		return out, nil
	}

	cols := make([][]float64, len(todo))
	for i := range cols {
		cols[i] = make([]float64, n)
		for k := range cols[i] {
			cols[i][k] = math.NaN()
		}
	}

	// 顺读全表，按 rowid 单调递增的特性线性推进下标：
	// 不要为 1300 万行建 map（几百 MB），也不要二分（log 次跳转）。
	// EachFrame 按 rowid 升序给出，rowIDs 也升序，所以 pos 只前进。
	pos := 0
	// 复用同一块缓冲，避免 1300 万次 426 字节分配
	blockBuf := make([]byte, 426)
	err := s.db.EachFrame(512, func(batch []dbstore.Frame) error {
		for _, f := range batch {
			for pos < n && rowIDs[pos] < f.RowID {
				pos++
			}
			if pos >= n || rowIDs[pos] != f.RowID {
				continue // 索引建立后追加的行，等 Reload
			}
			off := pos
			// 只切位、只换算被请求的列。
			// 不能调 parser.Parse：它会为全部 284 个参数走一遍
			// params.Round（内部是 strconv.FormatFloat/ParseFloat），
			// 1300 万帧下慢 20 倍以上。
			// 也直接吃字节块，不走 hex 字符串往返。
			f.WriteBlock(blockBuf)
			raws := s.parser.ParseRawBlock(blockBuf)
			for j, idx := range idxs {
				if v, ok := s.parser.ColumnValue(idx, raws[idx], s.padRaw[idx]); ok {
					cols[j][off] = v
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if atomic.LoadUint64(&s.generation) != gen {
		s.mu.Unlock()
		return nil, ErrStale
	}
	for j, code := range todo {
		s.putColumnLocked(code, cols[j])
		out[code] = cols[j]
	}
	s.mu.Unlock()
	return out, nil
}

func (s *DBStore) putColumnLocked(code string, col []float64) {
	if _, exists := s.cols[code]; exists {
		s.cols[code] = col
		return
	}
	if len(s.colOrder) >= s.maxCols {
		delete(s.cols, s.colOrder[0])
		s.colOrder = s.colOrder[1:]
	}
	s.cols[code] = col
	s.colOrder = append(s.colOrder, code)
}

// DeleteFrame 删除第 i 帧：先从库里删原始行，成功后同步移除内存索引，
// 并让列缓存失效（否则缓存里还留着该帧的数据、长度也不对）。
func (s *DBStore) DeleteFrame(i int) error {
	s.mu.RLock()
	n := len(s.rowIDs)
	if i < 0 || i >= n {
		s.mu.RUnlock()
		return fmt.Errorf("帧下标 %d 越界（共 %d 帧）", i, n)
	}
	rowID := s.rowIDs[i]
	flag := s.flags[i]
	s.mu.RUnlock()

	ok, err := s.db.DeleteFrame(rowID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("rowid=%d 已不存在（数据库可能已被外部修改，请重建索引）", rowID)
	}

	// 内存索引增量移除：copy-on-write。
	// 不能原地 append 前移——在途的 Columns/ColumnsRange/RawFrames 扫描
	// 持有同一底层数组的快照，原地移动会与它们并发读写（Go 内存模型的数据竞争）。
	// 这里分配新切片整体替换，让旧扫描继续读旧数组，本请求的 generation++ 会让它
	// 最终作废重试。810 万元素拷贝约几十毫秒，删除是低频操作，代价可接受。
	s.mu.Lock()
	// 再次校验：期间可能有人删了别的帧导致下标漂移
	if i >= len(s.rowIDs) || s.rowIDs[i] != rowID {
		s.mu.Unlock()
		return ErrStale
	}
	s.rowIDs = copyRemoveInt64(s.rowIDs, i)
	s.times = copyRemoveInt64(s.times, i)
	s.byteCounts = copyRemoveInt32(s.byteCounts, i)
	s.flags = copyRemoveUint8(s.flags, i)

	// 质量统计同步减一
	q := &s.quality
	q.Total--
	if dbstore.IsValidFrame(flag) {
		q.Valid--
	}
	if flag&dbstore.FlagAllZero != 0 {
		q.AllZero--
	}
	if flag&dbstore.FlagPadA5 != 0 {
		q.PadA5--
	}
	if flag&dbstore.FlagHexCorrupt != 0 {
		q.HexCorrupt--
	}
	if flag&dbstore.FlagTimeInvalid != 0 {
		q.TimeInvalid--
	}

	// 列缓存整批失效（长度变了，缓存里的列不能再用）
	s.cols = map[string][]float64{}
	s.colOrder = nil
	atomic.AddUint64(&s.generation, 1)
	s.mu.Unlock()
	return nil
}

// Reload 重建索引（库内容可能被采集软件追加）。
func (s *DBStore) Reload() error {
	return s.build()
}

func (s *DBStore) Close() error { return s.db.Close() }

// ---- 小工具 ----

// errOut 返回告警输出流（抽出来便于测试替换）。
func errOut() io.Writer { return os.Stderr }

// copyRemove* 返回删除下标 i 后的新切片（copy-on-write），不修改原底层数组。
func copyRemoveInt64(src []int64, i int) []int64 {
	out := make([]int64, len(src)-1)
	copy(out, src[:i])
	copy(out[i:], src[i+1:])
	return out
}
func copyRemoveInt32(src []int32, i int) []int32 {
	out := make([]int32, len(src)-1)
	copy(out, src[:i])
	copy(out[i:], src[i+1:])
	return out
}
func copyRemoveUint8(src []uint8, i int) []uint8 {
	out := make([]uint8, len(src)-1)
	copy(out, src[:i])
	copy(out[i:], src[i+1:])
	return out
}

// fileNameOf 取路径的文件名部分，用于界面展示。
func fileNameOf(p string) string { return filepath.Base(p) }

// lowerBound 返回第一个 a[i] >= v 的下标。
func lowerBound(a []int64, v int64) int {
	lo, hi := 0, len(a)
	for lo < hi {
		mid := (lo + hi) / 2
		if a[mid] < v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// upperBound 返回第一个 a[i] > v 的下标。
func upperBound(a []int64, v int64) int {
	lo, hi := 0, len(a)
	for lo < hi {
		mid := (lo + hi) / 2
		if a[mid] <= v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}
