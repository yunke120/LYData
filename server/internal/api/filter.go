package api

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"lydata/server/internal/params"
)

// FilterCond 是一条帧级过滤条件：只保留 参数值 ∈ [Min, Max] 的帧。
type FilterCond struct {
	Code string  `json:"code"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
}

// parseFilters 解析 filters 查询参数。
//
// 格式：code:min:max,code2:min2:max2
//   - 用冒号分隔，负数天然支持（如 ZDN013:-40:70）
//   - min/max 可留空表示不限（如 ZDN118::4.2 只限制上限）
//   - 空串表示无过滤
func parseFilters(raw string, set *params.Set) ([]FilterCond, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var out []FilterCond
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		pieces := strings.Split(part, ":")
		if len(pieces) != 3 {
			return nil, fmt.Errorf("过滤条件格式错误: %q（应为 参数:最小:最大）", part)
		}
		code := strings.TrimSpace(pieces[0])
		if code == "" {
			return nil, fmt.Errorf("过滤条件缺少参数代号: %q", part)
		}
		if _, ok := set.Find(code); !ok {
			return nil, fmt.Errorf("过滤条件的参数 %s 不存在", code)
		}
		minV, maxV := math.Inf(-1), math.Inf(1)
		if s := strings.TrimSpace(pieces[1]); s != "" {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, fmt.Errorf("过滤条件 %s 的最小值 %q 不是数字", code, s)
			}
			minV = v
		}
		if s := strings.TrimSpace(pieces[2]); s != "" {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, fmt.Errorf("过滤条件 %s 的最大值 %q 不是数字", code, s)
			}
			maxV = v
		}
		if minV > maxV {
			minV, maxV = maxV, minV
		}
		out = append(out, FilterCond{Code: code, Min: minV, Max: maxV})
	}
	return out, nil
}

// buildFilterMask 按条件过滤帧：返回 [lo,hi) 每帧是否保留。
// 多条件 AND；NaN 值不满足任何条件（被过滤掉）。
func (s *Server) buildFilterMask(conds []FilterCond, lo, hi int) ([]bool, error) {
	n := hi - lo
	keep := make([]bool, n)
	for i := range keep {
		keep[i] = true
	}
	if len(conds) == 0 {
		return keep, nil
	}
	// 去重：同一参数多条条件也只需取一次列
	uniq := map[string]bool{}
	for _, c := range conds {
		uniq[c.Code] = true
	}
	codes := make([]string, 0, len(uniq))
	for code := range uniq {
		codes = append(codes, code)
	}
	filterCols, err := s.loadColumnsRange(codes, lo, hi)
	if err != nil {
		return nil, err
	}
	for _, c := range conds {
		col := filterCols[c.Code]
		for i := 0; i < n && i < len(col); i++ {
			v := col[i]
			if math.IsNaN(v) || v < c.Min || v > c.Max {
				keep[i] = false
			}
		}
	}
	return keep, nil
}

// applyRequestFilters 从请求里解析过滤条件并应用到列，返回被过滤掉帧数。
func (s *Server) applyRequestFilters(r *http.Request, codes []string, lo, hi int,
	cols map[string][]float64) (int, error) {
	conds, err := parseFilters(r.URL.Query().Get("filters"), s.ParamSet)
	if err != nil || len(conds) == 0 {
		return 0, err
	}
	mask, err := s.buildFilterMask(conds, lo, hi)
	if err != nil {
		return 0, err
	}
	out := 0
	for _, ok := range mask {
		if !ok {
			out++
		}
	}
	applyMask(mask, codes, cols)
	return out, nil
}

// applyMask 把不满足条件的帧在所有列里置 NaN，使其不进曲线与统计。
func applyMask(mask []bool, codes []string, cols map[string][]float64) {
	for _, code := range codes {
		col := cols[code]
		for i, ok := range mask {
			if !ok && i < len(col) {
				col[i] = math.NaN()
			}
		}
	}
}
