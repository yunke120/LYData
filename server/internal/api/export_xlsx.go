package api

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"lydata/server/internal/frame"
)

// Excel 单表上限 1,048,576 行；这里留一半余量，同时限制 Sheet2
// 原始 hex 的内存占用（50 万 × 896B ≈ 450 MB，仍偏大但可接受）。
// 用 var 而非 const，便于测试临时调小验证护栏。
var xlsxMaxRows = 500000

// handleSeriesXLSX 导出带两张表的 Excel：
//
//	Sheet1 "解析数据"：时间 + 各参数工程量（与 CSV 一致）
//	Sheet2 "原始帧"  ：帧下标、时间、rowid、完整 hex
//
// CSV 无法表达多张工作表，所以这个功能必须用 xlsx。
// 与 CSV 一样：默认按区间原始帧导出（不跟随界面抽稀），
// maxPoints 显式给定才抽稀。无效点留空。
func (s *Server) handleSeriesXLSX(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawCodes := strings.TrimSpace(q.Get("codes"))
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

	idxLo, idxHi := s.Store.RangeIndices(fromMs, toMs)

	// 抽稀步长：maxPoints=0 或未传 -> 不抽稀
	step := 1
	if v := q.Get("maxPoints"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if q.Get("mode") != "raw" {
				total := idxHi - idxLo
				if total > n {
					step = (total + n - 1) / n
				}
			}
		}
	}

	// 抽样下标
	var picked []int
	for i := idxLo; i < idxHi; i += step {
		picked = append(picked, i)
	}
	if len(picked) > 0 && picked[len(picked)-1] != idxHi-1 {
		picked = append(picked, idxHi-1)
	}

	// 护栏：默认不抽稀时，全库区间可能上千万帧。
	// Excel 单表上限 1,048,576 行，且 Sheet2 会把所有原始 hex 拉进内存
	// （1300 万帧 × 896 字符 ≈ 12 GB），必须提前拦截。
	if len(picked) > xlsxMaxRows {
		writeErr(w, http.StatusBadRequest,
			"区间 %d 帧超出 Excel 导出上限 %d，请缩小时间范围或用 maxPoints 抽稀",
			len(picked), xlsxMaxRows)
		return
	}

	cols, err := s.loadColumnsRange(codes, idxLo, idxHi)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 仅有效帧开关：无效帧不进导出
	s.applyValidOnly(r, codes, idxLo, idxHi, cols)
	// 条件过滤：不满足条件的帧置 NaN，不进导出
	if _, err := s.applyRequestFilters(r, codes, idxLo, idxHi, cols); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	times := s.Store.TimesSnapshot()

	f := excelize.NewFile()
	defer f.Close()

	// ---- Sheet1：解析数据 ----
	const dataSheet = "解析数据"
	f.SetSheetName("Sheet1", dataSheet)
	header := []string{"时间", "帧序号"}
	for _, c := range codes {
		p, _ := s.ParamSet.Find(c)
		label := p.Code
		if p.Name != "" {
			label += " " + p.Name
		}
		if p.Unit != "" && p.Unit != "/" {
			label += "(" + p.Unit + ")"
		}
		header = append(header, label)
	}
	for col, v := range header {
		cell, _ := excelize.CoordinatesToCellName(col+1, 1)
		_ = f.SetCellValue(dataSheet, cell, v)
	}
	// 表头样式
	style, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "#FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"#2563EB"}},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	lastCol, _ := excelize.CoordinatesToCellName(len(header), 1)
	_ = f.SetCellStyle(dataSheet, "A1", lastCol, style)

	for row, fi := range picked {
		// 删除并发：times/cols 可能比 picked 短，跳过越界点
		if fi >= len(times) {
			continue
		}
		r := row + 2
		cell, _ := excelize.CoordinatesToCellName(1, r)
		_ = f.SetCellValue(dataSheet, cell, frame.FormatMs(times[fi]))
		cell, _ = excelize.CoordinatesToCellName(2, r)
		_ = f.SetCellValue(dataSheet, cell, fi)
		for j, c := range codes {
			ci := fi - idxLo
			v := math.NaN()
			if ci >= 0 && ci < len(cols[c]) {
				v = cols[c][ci]
			}
			cell, _ = excelize.CoordinatesToCellName(j+3, r)
			if !math.IsNaN(v) {
				_ = f.SetCellValue(dataSheet, cell, v)
			}
		}
	}
	_ = f.AutoFilter(dataSheet, "A1:" + lastCol, nil)
	_ = f.SetColWidth(dataSheet, "A", "A", 24)
	_ = f.SetPanes(dataSheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})

	// ---- Sheet2：原始帧 ----
	const rawSheet = "原始帧"
	_, _ = f.NewSheet(rawSheet)
	rawHeader := []string{"帧序号", "时间", "rowid", "原始帧(hex)"}
	for col, v := range rawHeader {
		cell, _ := excelize.CoordinatesToCellName(col+1, 1)
		_ = f.SetCellValue(rawSheet, cell, v)
	}
	lastRaw, _ := excelize.CoordinatesToCellName(len(rawHeader), 1)
	_ = f.SetCellStyle(rawSheet, "A1", lastRaw, style)

	rawFrames, err := s.Store.RawFrames(idxLo, idxHi)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取原始帧失败: "+err.Error())
		return
	}
	for row, fi := range picked {
		if fi >= len(times) {
			continue
		}
		r := row + 2
		rf, ok := rawFrames[fi]
		if !ok {
			continue
		}
		cell, _ := excelize.CoordinatesToCellName(1, r)
		_ = f.SetCellValue(rawSheet, cell, fi)
		cell, _ = excelize.CoordinatesToCellName(2, r)
		_ = f.SetCellValue(rawSheet, cell, frame.FormatMs(times[fi]))
		cell, _ = excelize.CoordinatesToCellName(3, r)
		_ = f.SetCellValue(rawSheet, cell, rf.RowID)
		cell, _ = excelize.CoordinatesToCellName(4, r)
		_ = f.SetCellValue(rawSheet, cell, rf.Hex)
	}
	_ = f.AutoFilter(rawSheet, "A1:" + lastRaw, nil)
	_ = f.SetColWidth(rawSheet, "D", "D", 40)
	_ = f.SetPanes(rawSheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})

	f.SetActiveSheet(0)
	name := fmt.Sprintf("LYData_%s_%s.xlsx",
		strings.Join(codes, "-"), csvStamp(frame.FormatMs(fromMs)))

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`,
			asciiFallback(name), urlEncode(name)))

	if err := f.Write(w); err != nil {
		fmt.Fprintf(stderr(), "写入 xlsx 失败: %v\n", err)
	}
}

// stderr 抽象输出，便于测试。
func stderr() io.Writer { return os.Stderr }

var _ = time.Now
