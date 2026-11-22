package params

import "testing"

func TestParseRange(t *testing.T) {
	cases := []struct {
		in          string
		lo, hi      float64
		valid       bool
	}{
		{"/", 0, 0, false},
		{"", 0, 0, false},
		{"[0,5]", 0, 5, true},
		{"[-40,70]", -40, 70, true},
		{"[88,92.4]", 88, 92.4, true},
		{"[1,0xFFFF]", 1, 65535, true},
		{"[1,65535]", 1, 65535, true},
		{"[3.7,4.3]", 3.7, 4.3, true},
		{"0,5", 0, 0, false}, // 缺括号
		{"[a,b]", 0, 0, false},
	}
	for _, c := range cases {
		lo, hi, ok := parseRange(c.in)
		if ok != c.valid || (ok && (lo != c.lo || hi != c.hi)) {
			t.Errorf("parseRange(%q) = %v,%v,%v，期望 %v,%v,%v",
				c.in, lo, hi, ok, c.lo, c.hi, c.valid)
		}
	}
}

func TestInRange(t *testing.T) {
	p := Param{RangeLo: 0, RangeHi: 5, RangeValid: true}
	if !p.InRange(2.5) || !p.InRange(0) || !p.InRange(5) {
		t.Error("区间内应判为正常")
	}
	if p.InRange(-0.1) || p.InRange(5.1) {
		t.Error("越界应判为异常")
	}
	// 无范围参数永远正常
	none := Param{RangeValid: false}
	if !none.InRange(9999) {
		t.Error("无范围参数不应报越限")
	}
}

func TestRangeParsedFromSheet(t *testing.T) {
	set := load(t)
	var withRange, withoutRange int
	var zdn118 Param
	for _, p := range set.Params {
		if p.RangeValid {
			withRange++
		} else {
			withoutRange++
		}
		if p.Code == "ZDN118" {
			zdn118 = p
		}
	}
	// 实测 284 行里 158 行有范围、126 行是 "/"
	if withRange < 100 || withoutRange < 50 {
		t.Errorf("范围解析异常：有范围 %d，无范围 %d", withRange, withoutRange)
	}
	if !zdn118.RangeValid || zdn118.RangeLo != 0 || zdn118.RangeHi != 4.5 {
		t.Errorf("ZDN118 范围 = %v..%v valid=%v，期望 0..4.5",
			zdn118.RangeLo, zdn118.RangeHi, zdn118.RangeValid)
	}
	t.Logf("参数表范围：有范围 %d，无范围 %d", withRange, withoutRange)
}
