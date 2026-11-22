package dbstore

import "testing"

func TestParseTime(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		// 实测见过的格式：月/日/时不补零，毫秒三位
		{"2024-5-21 14:52:37.524", "2024-05-21 14:52:37.524", true},
		{"2026-11-18 8:1:38.234", "2026-11-18 08:01:38.234", true},
		{"2024-11-20 16:52:50.453", "2024-11-20 16:52:50.453", true},
		// 无毫秒
		{"2025-04-29 14:51:37", "2025-04-29 14:51:37.000", true},
		// 毫秒不足三位
		{"2025-04-29 14:51:37.5", "2025-04-29 14:51:37.500", true},
		{"2025-04-29 14:51:37.05", "2025-04-29 14:51:37.050", true},
		// T 分隔
		{"2025-04-29T14:51:37.440", "2025-04-29 14:51:37.440", true},
		// 非法
		{"", "", false},
		{"garbage", "", false},
		{"2025-04-29", "", false},
	}
	for _, c := range cases {
		ms, ok := ParseTime(c.in)
		if ok != c.ok {
			t.Errorf("ParseTime(%q) ok=%v，期望 %v", c.in, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		got := FormatTime(ms)
		if got != c.want {
			t.Errorf("ParseTime(%q) = %s，期望 %s", c.in, got, c.want)
		}
	}
}

func TestParseTimeOrdering(t *testing.T) {
	// 库里时间文本不是定长的（8:1:38 vs 16:52:50），
	// 解析后必须能正确比较先后
	a, ok1 := ParseTime("2026-11-18 8:1:38.234")
	b, ok2 := ParseTime("2026-11-18 16:52:50.453")
	if !ok1 || !ok2 {
		t.Fatal("解析失败")
	}
	if a >= b {
		t.Errorf("8:1 应早于 16:52，得到 %d >= %d", a, b)
	}
}
