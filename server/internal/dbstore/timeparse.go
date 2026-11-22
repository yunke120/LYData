package dbstore

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ParseTime 解析 RTYC.db 里 nTime 的文本形式。
//
// 实测格式不统一（月/日/时不补零，且出现过毫秒位数不同）：
//
//	2024-5-21 14:52:37.524
//	2026-11-18 8:1:38.234
//	2024-11-20 16:52:50.453
//
// 因此不用固定布局，而是逐段解析数字。返回 Unix 毫秒。
func ParseTime(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	// 拆成 "日期 时间" 两段
	sp := strings.IndexAny(s, " T")
	if sp <= 0 {
		return 0, false
	}
	datePart, timePart := s[:sp], s[sp+1:]

	yn, mn, dn, ok := splitNums(datePart, 3, "-/")
	if !ok {
		return 0, false
	}
	// 时间部分可能带毫秒（'.' 或 ':' 分隔都见过）
	var msPart string
	if i := strings.IndexByte(timePart, '.'); i >= 0 {
		timePart, msPart = timePart[:i], timePart[i+1:]
	}
	hn, minN, secN, ok := splitNums(timePart, 3, ":")
	if !ok {
		return 0, false
	}

	ms := 0
	if msPart != "" {
		// 毫秒位可能不足 3 位（.5 表示 500ms）
		digits := onlyDigits(msPart)
		if digits != "" {
			for len(digits) < 3 {
				digits += "0"
			}
			if len(digits) > 3 {
				digits = digits[:3]
			}
			v, err := strconv.Atoi(digits)
			if err != nil {
				return 0, false
			}
			ms = v
		}
	}

	// 必须与 frame.ParseMs（API 层解析 from/to）用同一个时区，
	// 否则建索引的毫秒与查询条件差 8 小时，区间查询全部落空。
	// API 层用 time.Local，这里也用 time.Local。
	t := time.Date(yn, time.Month(mn), dn, hn, minN, secN,
		ms*int(time.Millisecond), time.Local)
	return t.UnixMilli(), true
}

// splitNums 按分隔符取出 n 个整数。
func splitNums(s string, n int, seps string) (int, int, int, bool) {
	out := make([]int, 0, 3)
	cur := strings.Builder{}
	flush := func() bool {
		if cur.Len() == 0 {
			return false
		}
		v, err := strconv.Atoi(cur.String())
		if err != nil {
			return false
		}
		out = append(out, v)
		cur.Reset()
		return true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(seps, c) >= 0 {
			if !flush() {
				return 0, 0, 0, false
			}
			continue
		}
		if c < '0' || c > '9' {
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	if len(out) < n {
		return 0, 0, 0, false
	}
	return out[0], out[1], out[2], true
}

func onlyDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// FormatTime 把毫秒格式化成与 UI 一致的 'YYYY-MM-DD HH:MM:SS.mmm'。
func FormatTime(ms int64) string {
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05.000")
}

// LayoutSummary 便于日志输出。
func (d *DB) LayoutSummary() string {
	var parts []string
	for _, n := range d.layouts {
		l := Layouts[n]
		parts = append(parts, fmt.Sprintf("%d字节(%s)", n, l.Description))
	}
	return strings.Join(parts, "、")
}
