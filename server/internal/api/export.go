package api

import (
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lydata/server/internal/frame"
	"lydata/server/internal/params"
)

// handleFrameCSV 导出一帧的全部参数为 CSV。
//
// 与 /api/frame 一样支持 ?index= 或 ?time=。
// 列为：参数代号, 参数名称, 取值, 单位, 处理公式
func (s *Server) handleFrameCSV(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	var idx int
	if v := q.Get("index"); v != "" {
		i, err := strconv.Atoi(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "index 必须是整数")
			return
		}
		idx = i
	} else if v := q.Get("time"); v != "" {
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
		idx = i
	} else {
		writeErr(w, http.StatusBadRequest, "需要 index 或 time 参数")
		return
	}

	d, err := s.Store.LoadFrame(idx)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}

	name := fmt.Sprintf("LYData_frame_%d_%s.csv", d.Index, csvStamp(d.Time))
	setCSVHeaders(w, name)

	// 加 BOM，Excel 打开中文不乱码
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	defer cw.Flush()

	_ = cw.Write([]string{"参数代号", "参数名称", "取值", "单位", "处理公式"})
	for _, p := range s.ParamSet.Params {
		v, ok := d.Values[p.Code]
		if !ok {
			continue
		}
		_ = cw.Write([]string{
			p.Code,
			p.Name,
			csvValue(v, p),
			dashIfEmpty(p.Unit),
			p.Func,
		})
	}
}

// handleSeriesCSV 导出时间区间内若干参数的曲线数据为 CSV。
//
// 查询同 /api/series：codes / from / to / mode / maxPoints。
// 表头第一列是时间，其余每列一个参数，列名用「代号 名称(单位)」。
func (s *Server) handleSeriesCSV(w http.ResponseWriter, r *http.Request) {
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

	// 导出默认按原始帧输出（不抽稀）；显式给 maxPoints 才抽稀
	step := 1
	if v := q.Get("maxPoints"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if v := q.Get("mode"); v != "raw" {
				idxLo, idxHi := s.Store.RangeIndices(fromMs, toMs)
				total := idxHi - idxLo
				if total > n {
					step = (total + n - 1) / n
				}
			}
		}
	}

	idxLo, idxHi := s.Store.RangeIndices(fromMs, toMs)
	if idxHi <= idxLo {
		setCSVHeaders(w, "LYData_series_empty.csv")
		_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
		cw := csv.NewWriter(w)
		defer cw.Flush()
		_ = cw.Write(append([]string{"时间"}, codes...))
		return
	}

	// 护栏：CSV 虽无 Excel 的硬性行数上限，但千万行导出极慢且占带宽。
	if n := idxHi - idxLo; n > csvMaxRows {
		writeErr(w, http.StatusBadRequest,
			"区间 %d 帧超出 CSV 导出上限 %d，请缩小时间范围或用 maxPoints 抽稀",
			n, csvMaxRows)
		return
	}

	// 同样只取区间：DB 源整列要扫全库，导出也只需要这一段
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

	setCSVHeaders(w, fmt.Sprintf("LYData_%s_%s.csv",
		strings.Join(codes, "-"), csvStamp(frame.FormatMs(fromMs))))

	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	defer cw.Flush()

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
	_ = cw.Write(header)

	// 删除并发时 cols/times 可能比 idxHi 短，收缩上界避免越界。
	limit := idxHi
	if len(codes) > 0 {
		if n := len(cols[codes[0]]); idxLo+n < limit {
			limit = idxLo + n
		}
	}
	if t := len(times); t < limit {
		limit = t
	}

	row := make([]string, 0, len(header))
	for i := idxLo; i < limit; i += step {
		row = row[:0]
		row = append(row, frame.FormatMs(times[i]), strconv.Itoa(i))
		for _, c := range codes {
			ci := i - idxLo
			v := math.NaN()
			if ci < len(cols[c]) {
				v = cols[c][ci]
			}
			if math.IsNaN(v) {
				row = append(row, "")
			} else {
				row = append(row, strconv.FormatFloat(v, 'f', params.Precision, 64))
			}
		}
		_ = cw.Write(row)
	}
}

// setCSVHeaders 设置下载响应头。文件名含中文，按 RFC 5987 同时给 filename*。
// csvMaxRows 是 CSV 导出的行数上限（var 便于测试临时调小）。
var csvMaxRows = 2000000

func setCSVHeaders(w http.ResponseWriter, filename string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`,
			asciiFallback(filename), urlEncode(filename)))
}

// asciiFallback 给老浏览器兜一个纯 ASCII 文件名。
func asciiFallback(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 128 {
			b.WriteRune(r)
		}
	}
	if b.Len() <= len(".csv") {
		return "lydata.csv"
	}
	return b.String()
}

// urlEncode 按 RFC 5987 做百分号编码（保留字母数字与 -._~）。
func urlEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteString(fmt.Sprintf("%%%02X", c))
	}
	return b.String()
}

// csvValue 把取值格式化成字符串。十六进制列保留 0x 前缀。
func csvValue(v interface{}, p params.Param) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return ""
		}
		return strconv.FormatFloat(x, 'f', params.Precision, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		return fmt.Sprint(x)
	}
}

func dashIfEmpty(s string) string {
	if s == "" || s == "/" {
		return ""
	}
	return s
}

// csvStamp 把 'YYYY-MM-DD HH:MM:SS.mmm' 变成文件名安全的形式。
func csvStamp(t string) string {
	r := strings.NewReplacer(" ", "_", ":", "", "-", "")
	out := r.Replace(t)
	if len(out) > 20 {
		out = out[:20]
	}
	if out == "" {
		out = time.Now().Format("20060102_150405")
	}
	return out
}
