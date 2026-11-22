package store

import "sync"

// SwitchableReader 是一个可运行时切换底层数据源的 Reader 代理。
//
// 设计目的：bm2db 转换完成后，把当前数据源切换到新生成的 db，
// 而不必重启进程。所有 Reader 方法都转发给 current，切换用写锁保护，
// 在读请求进行期间不会替换底层 reader。
//
// api.Server 持有的是这个代理（作为 store.Reader），因此现有全部
// s.Store.XXX 调用无需改动。测试里直接传真实 DBStore 也不受影响。
type SwitchableReader struct {
	mu      sync.RWMutex
	current Reader
}

// NewSwitchableReader 用 initial 作为初始数据源。
func NewSwitchableReader(initial Reader) *SwitchableReader {
	return &SwitchableReader{current: initial}
}

// get 取当前数据源（读锁）。
func (s *SwitchableReader) get() Reader {
	s.mu.RLock()
	r := s.current
	s.mu.RUnlock()
	return r
}

// Swap 原子切换到底层 reader，返回并关闭旧 reader。
// 传 nil current 时 get() 会 panic，因此调用方必须保证 next 非 nil。
func (s *SwitchableReader) Swap(next Reader) (old Reader) {
	s.mu.Lock()
	old = s.current
	s.current = next
	s.mu.Unlock()
	return old
}

// Current 返回当前底层 reader（供诊断/接口展示 Root）。
func (s *SwitchableReader) Current() Reader { return s.get() }

// ---- Reader 接口转发 ----

func (s *SwitchableReader) Kind() string { return s.get().Kind() }
func (s *SwitchableReader) Root() string { return s.get().Root() }
func (s *SwitchableReader) Stats() Stats { return s.get().Stats() }
func (s *SwitchableReader) Bounds() (int64, int64) { return s.get().Bounds() }
func (s *SwitchableReader) FrameCount() int { return s.get().FrameCount() }
func (s *SwitchableReader) Times() []int64 { return s.get().Times() }
func (s *SwitchableReader) TimesSnapshot() []int64 { return s.get().TimesSnapshot() }
func (s *SwitchableReader) Flags() []uint8 { return s.get().Flags() }
func (s *SwitchableReader) Quality() QualitySummary { return s.get().Quality() }
func (s *SwitchableReader) ValidMask(lo, hi int) []bool { return s.get().ValidMask(lo, hi) }
func (s *SwitchableReader) Generation() uint64 { return s.get().Generation() }
func (s *SwitchableReader) CacheInfo() (int, int) { return s.get().CacheInfo() }
func (s *SwitchableReader) RangeIndices(fromMs, toMs int64) (int, int) {
	return s.get().RangeIndices(fromMs, toMs)
}
func (s *SwitchableReader) NearestIndex(ms int64) (int, bool) { return s.get().NearestIndex(ms) }
func (s *SwitchableReader) LoadFrame(i int) (*FrameDetail, error) { return s.get().LoadFrame(i) }
func (s *SwitchableReader) RawFrames(lo, hi int) (map[int]RawFrame, error) {
	return s.get().RawFrames(lo, hi)
}
func (s *SwitchableReader) Columns(codes []string) (map[string][]float64, error) {
	return s.get().Columns(codes)
}
func (s *SwitchableReader) ColumnsRange(codes []string, lo, hi int) (map[string][]float64, error) {
	return s.get().ColumnsRange(codes, lo, hi)
}
func (s *SwitchableReader) DeleteFrame(i int) error { return s.get().DeleteFrame(i) }
func (s *SwitchableReader) Reload() error { return s.get().Reload() }
func (s *SwitchableReader) Close() error { return s.get().Close() }

var _ Reader = (*SwitchableReader)(nil)
