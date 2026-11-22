package store

import "errors"

// ErrStale 表示索引在扫描期间被重建，本次结果作废。
var ErrStale = errors.New("索引已重建，结果作废")

// Reader 是 API 层依赖的只读帧数据源。
//
// 数据源只有一种：SQLite 日志库（*DBStore）。保留接口是为了让
// api 层不依赖具体实现，也便于将来接别的数据源时不必改 API。
type Reader interface {
	// Kind 返回来源类型（目前恒为 "db"）。
	Kind() string
	// Root 返回库文件路径。
	Root() string

	// Stats 返回概况（帧数、参数数、时间范围）。
	Stats() Stats
	// Bounds 返回索引覆盖的毫秒区间。
	Bounds() (int64, int64)
	// FrameCount 返回帧数。
	FrameCount() int
	// Times 返回每帧毫秒时间戳，**调用方只读**。
	Times() []int64
	// TimesSnapshot 返回时间戳的独立副本（不受并发删除影响）。
	TimesSnapshot() []int64
	// Flags 返回每帧质量标记，**调用方只读**。
	Flags() []uint8
	// Quality 返回数据质量概览。
	Quality() QualitySummary
	// ValidMask 返回 [lo,hi) 区间每帧是否有效（无效帧应被排除在统计与导出外）。
	ValidMask(lo, hi int) []bool
	// Generation 返回索引代数，重建后变化。
	Generation() uint64
	// CacheInfo 返回列缓存占用。
	CacheInfo() (int, int)

	// RangeIndices 返回时间落在 [fromMs, toMs] 的帧下标区间 [lo, hi)。
	RangeIndices(fromMs, toMs int64) (int, int)
	// NearestIndex 返回时间最接近 ms 的帧下标。
	NearestIndex(ms int64) (int, bool)
	// LoadFrame 读回并解析第 i 帧。
	LoadFrame(i int) (*FrameDetail, error)
	// RawFrames 批量取 [lo, hi) 区间的原始帧，key 是绝对帧下标。
	// 返回 map[下标] = RawFrame{Hex, RowID}（供 xlsx 第二张表）。
	RawFrames(lo, hi int) (map[int]RawFrame, error)
	// Columns 批量取列，返回 代号 -> 整列（无效点为 NaN）。
	Columns(codes []string) (map[string][]float64, error)
	// ColumnsRange 只取 [lo, hi) 区间的列，返回的每列长度都是 hi-lo。
	// 大库（千万级）必须走这个：扫一遍 1300 万行要两分钟，
	// 而看图通常只关心一个时间段，没必要为整个库翻全部数据。
	ColumnsRange(codes []string, lo, hi int) (map[string][]float64, error)

	// DeleteFrame 删除第 i 帧（同时删库原始数据与内存索引）。
	DeleteFrame(i int) error
	// Reload 重建索引（库内容可能被采集软件追加）。
	Reload() error
	// Close 释放资源。
	Close() error
}

var _ Reader = (*DBStore)(nil)

// Stats 是给前端的概况。
type Stats struct {
	Kind        string     `json:"kind"`
	Dir         string     `json:"dir"`
	Frames      int        `json:"frames"`
	Params      int        `json:"params"`
	Files       []FileMeta `json:"files"`
	FileCount   int        `json:"fileCount"`
	StartTime   string     `json:"startTime"`
	EndTime     string     `json:"endTime"`
	BuiltAt     string     `json:"builtAt"`
	UsedBits    int        `json:"usedBits"`
	PayloadBits int        `json:"payloadBits"`
	UnusedBytes float64    `json:"unusedBytes"`
}

// FileMeta 描述数据源（库文件）的基本信息。
type FileMeta struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	MTimeMs    int64  `json:"mtimeMs"`
	Frames     int    `json:"frames"`
	RawFrames  int    `json:"rawFrames"`
	Duplicates int    `json:"duplicates"`
}

// RawFrame 是 xlsx 第二张表需要的一帧原始信息。
type RawFrame struct {
	Hex   string // 896 hex 字符的标准形状帧
	RowID int64  // 库里的物理 rowid
}

// FrameDetail 是单帧查询结果。
type FrameDetail struct {
	Index    int                    `json:"index"`
	File     string                 `json:"file"`
	Offset   int64                  `json:"offset"`
	Seq      int32                  `json:"seq"`
	Time     string                 `json:"time"`
	TimeMs   int64                  `json:"timeMs"`
	Values   map[string]interface{} `json:"values"`
	RawFrame string                 `json:"rawFrame"`
	// Flag 是帧质量标记数值，FlagLabels 是其可读名称。
	Flag       uint8    `json:"flag"`
	FlagLabels []string `json:"flagLabels"`
}
