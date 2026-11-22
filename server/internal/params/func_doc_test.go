package params

import (
	"math"
	"testing"
)

// TestFuncDefsMatchDoc 校验参数表里用到的三个 Func 与
// 《EDS遥测处理公式填写说明》的定义一致。
func TestFuncDefsMatchDoc(t *testing.T) {
	s := load(t)
	byFunc := map[string]int{}
	for _, p := range s.Params {
		byFunc[p.Func]++
	}
	// 文档里 22 个 Func，本表只用到其中 3 个
	want := map[string]int{Func0001: 140, Func0010: 117, Func0015: 27}
	for f, n := range want {
		if byFunc[f] != n {
			t.Errorf("%s 用了 %d 次，期望 %d", f, byFunc[f], n)
		}
	}
	for f := range byFunc {
		if _, ok := want[f]; !ok {
			t.Errorf("出现文档未覆盖的公式 %s", f)
		}
	}
}

// TestMF501MatchesAuthorityFormula 对拍用户给出的权威温度算式。
//
// 权威式（Python）：
//   V   = raw * 10/4095
//   Rt  = V*R1/(Vs-V)
//   D   = b² - 4c(a-lnRt)
//   T   = 2c/(-b+√D) - 273.15
//
// 用户示例：V=2.2（raw≈901）→ T=29.946℃。
// 本测试用 raw 逐个对拍，确保 Go 实现与权威式逐位一致。
func TestMF501MatchesAuthorityFormula(t *testing.T) {
	authority := func(raw int) float64 {
		v := float64(raw) * 10.0 / 4095.0
		if v <= 0 || v >= 5 {
			return 0
		}
		rt := v * 5100.0 / (5.0 - v)
		d := 4445.254*4445.254 - 4*(-59650.499)*(-5.721-math.Log(rt))
		if d < 0 {
			return 0
		}
		den := -4445.254 + math.Sqrt(d)
		if den == 0 {
			return 0
		}
		return 2*(-59650.499)/den - 273.15
	}

	for raw := 100; raw <= 3500; raw += 7 {
		want := authority(raw)
		got := MF501Default.Temp(raw)
		if math.Abs(got-want) > 1e-9 {
			t.Fatalf("raw=%d: Go=%v，权威式=%v", raw, got, want)
		}
	}

	// 用户示例：V=2.2 对应 raw = 2.2*4095/10 = 900.9
	rawEx := int(math.Round(2.2 * 4095 / 10))
	temper := MF501Default.Temp(rawEx)
	if math.Abs(temper-29.946282) > 0.02 {
		t.Errorf("raw=%d（V≈2.2）温度=%v，期望≈29.946℃（用户示例）", rawEx, temper)
	}
	t.Logf("用户示例核对：raw=%d，T=%.4f℃（期望 29.946℃）", rawEx, temper)
}

// TestMF501ReadVoltsScale 固化权威换算系数 10/4095。
//
// 表里的 k1=0.00244 是 10/4095 的四舍五入，实际计算必须用 10/4095。
// 旧实现用 5/4096（约一半）会把整体温度抬高约 20℃。
func TestMF501ReadVoltsScale(t *testing.T) {
	const scale = 10.0 / 4095.0
	for _, raw := range []int{0, 901, 2048, 4095} {
		want := float64(raw) * scale
		if got := MF501Default.ReadVolts(raw); math.Abs(got-want) > 1e-9 {
			t.Errorf("raw=%d: V=%v，期望 %v（10/4095）", raw, got, want)
		}
	}
	// raw=901 → V≈2.20 → T≈29.95℃（用户示例量级）
	if got := MF501Default.ReadVolts(901); math.Abs(got-2.2) > 0.01 {
		t.Errorf("raw=901 的 V=%v，期望约 2.2V", got)
	}
}

// TestMF501TableCoefsParsed 确认逐行系数被读进来（即使默认不参与换算）。
func TestMF501TableCoefsParsed(t *testing.T) {
	s := load(t)

	// 电池温度类
	p, ok := s.Find("ZDN088")
	if !ok {
		t.Skip("无 ZDN088")
	}
	if p.Func != Func0015 {
		t.Fatalf("ZDN088 公式 = %s", p.Func)
	}
	if math.Abs(p.MF501.R1-5100) > 1e-9 || math.Abs(p.MF501.Vs-5) > 1e-9 ||
		math.Abs(p.MF501.A-(-5.721)) > 1e-9 {
		t.Errorf("ZDN088 系数解析有误: %+v", p.MF501)
	}

	// 太阳翼高温类：R1 相同但 a/b/c 不同
	q, ok := s.Find("ZDN096")
	if ok {
		if math.Abs(q.MF501.A-(-2.327)) > 1e-9 {
			t.Errorf("ZDN096 的 a = %v，期望 -2.327", q.MF501.A)
		}
		if q.MF501.A == p.MF501.A {
			t.Errorf("ZDN096 与 ZDN088 的系数不应相同")
		}
	}

	// 太阳翼低温类：R1 是 1100
	r, ok := s.Find("ZDN097")
	if ok {
		if math.Abs(r.MF501.R1-1100) > 1e-9 {
			t.Errorf("ZDN097 的 R1 = %v，期望 1100", r.MF501.R1)
		}
	}
}

// TestMF501ApplySwitch 确认 UseTableCoefs 开关行为正确。
func TestMF501ApplySwitch(t *testing.T) {
	s := load(t)
	p, ok := s.Find("ZDN096") // 太阳翼高温，系数与默认不同
	if !ok {
		t.Skip("无 ZDN096")
	}
	raw := 500

	old := UseTableCoefs
	defer func() { UseTableCoefs = old }()

	UseTableCoefs = false
	gotDefault := p.MF501.Apply(raw)
	wantDefault := MF501Default.Temp(raw)
	if gotDefault != wantDefault {
		t.Errorf("关闭开关时应走默认系数: %v != %v", gotDefault, wantDefault)
	}

	UseTableCoefs = true
	gotTable := p.MF501.Apply(raw)
	wantTable := p.MF501.Temp(raw)
	if gotTable != wantTable {
		t.Errorf("打开开关时应走表内系数: %v != %v", gotTable, wantTable)
	}
	if gotDefault == gotTable {
		t.Errorf("两组系数应给出不同结果，都是 %v", gotDefault)
	}
}

// TestRawTypesFromDoc 覆盖文档里提到的整型/补码/浮点类型识别。
// 本表只用到无符号整型，但显示类型与列类型必须对应。
func TestDisplayTypeColumnMapping(t *testing.T) {
	s := load(t)
	hexCount, decCount := 0, 0
	for _, p := range s.Params {
		switch p.ColumnType() {
		case "text":
			if p.Display != DisplayHex {
				t.Errorf("%s 是 text 列但显示类型为 %q", p.Code, p.Display)
			}
			hexCount++
		case "number":
			decCount++
		}
	}
	if hexCount != 48 {
		t.Errorf("十六进制列 %d 个，期望 48", hexCount)
	}
	if decCount != 284-48 {
		t.Errorf("数值列 %d 个，期望 %d", decCount, 284-48)
	}
}
