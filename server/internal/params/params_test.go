package params

import (
	"math"
	"testing"

	"lydata/server/internal/testutil"
)

func sheetPath(t *testing.T) string {
	t.Helper()
	return testutil.SheetPath(t)
}

func load(t *testing.T) *Set {
	t.Helper()
	s, err := Load(sheetPath(t), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

func TestParamCount(t *testing.T) {
	s := load(t)
	if len(s.Params) != 284 {
		t.Fatalf("参数数 %d，期望 284", len(s.Params))
	}
}

func TestCodesUnique(t *testing.T) {
	s := load(t)
	seen := map[string]bool{}
	for _, p := range s.Params {
		if seen[p.Code] {
			t.Fatalf("重复代号 %s", p.Code)
		}
		seen[p.Code] = true
	}
}

func TestLayout(t *testing.T) {
	s := load(t)
	if s.UsedBits != 3168 {
		t.Errorf("UsedBits = %d，期望 3168", s.UsedBits)
	}
	if s.PayloadBits != 3408 {
		t.Errorf("PayloadBits = %d，期望 3408", s.PayloadBits)
	}
	if s.UnusedBytes() != 30 {
		t.Errorf("UnusedBytes = %v，期望 30", s.UnusedBytes())
	}
}

func TestLinearCoefficients(t *testing.T) {
	s := load(t)
	p, ok := s.Find("ZDN118")
	if !ok {
		t.Fatal("ZDN118 不存在")
	}
	if p.Name != "单体电压1" {
		t.Errorf("名称 = %q", p.Name)
	}
	if p.Bits != 16 {
		t.Errorf("位宽 = %d，期望 16", p.Bits)
	}
	if p.Scale != 0.0015 || p.Offset != -0.768 {
		t.Errorf("系数 = %v / %v，期望 0.0015 / -0.768", p.Scale, p.Offset)
	}
}

// TestZDN261UsesTableFormula 锁定「恒压基准目标点」必须按表单里的函数和系数计算。
// 用户曾把该函数误写成 Func0001（显示原始值 1680），正确应为 Func0010：
// 1680 × 0.00244 × 22 = 90.1824。表单改了这里应跟随，此测试防止回归。
func TestZDN261UsesTableFormula(t *testing.T) {
	s := load(t)
	p, ok := s.Find("ZDN261")
	if !ok {
		t.Fatal("ZDN261 不存在")
	}
	if p.Func != Func0010 {
		t.Errorf("ZDN261 处理公式 = %s，期望 %s（恒压基准目标点必须按线性公式换算）",
			p.Func, Func0010)
	}
	// 表单系数1=0.00244、系数2=22,0 → scale = 0.05368
	if math.Abs(p.Scale-0.05368) > 1e-9 || p.Offset != 0 {
		t.Errorf("ZDN261 系数 = %v / %v，期望 0.05368 / 0", p.Scale, p.Offset)
	}
	got := Round(1680*p.Scale+p.Offset, 3)
	if math.Abs(got-90.182) > 1e-9 {
		t.Errorf("ZDN261 raw=1680 算得 %v，期望 90.182", got)
	}
}

// TestGroupsFromXlsx 确认左侧分组来自 分组.xlsx，284 个参数全部分组，
// 且组顺序与表单第 1 行一致。
func TestGroupsFromXlsx(t *testing.T) {
	s := load(t)
	wantOrder := []string{"电压", "电流", "充放电", "温度", "继电器状态", "单体电压", "下位机", "预留"}
	if len(s.GroupOrder) != len(wantOrder) {
		t.Fatalf("组数 = %d (%v)，期望 %d", len(s.GroupOrder), s.GroupOrder, len(wantOrder))
	}
	for i, g := range wantOrder {
		if s.GroupOrder[i] != g {
			t.Errorf("组顺序[%d] = %q，期望 %q", i, s.GroupOrder[i], g)
		}
	}
	grouped := 0
	for _, p := range s.Params {
		if p.Group == "" {
			t.Errorf("参数 %s (%s) 未分组", p.Code, p.Name)
		} else {
			grouped++
		}
	}
	if grouped != len(s.Params) {
		t.Errorf("已分组 %d/%d", grouped, len(s.Params))
	}
	// 抽样核对归属
	cases := map[string]string{"ZDN118": "单体电压", "ZDN040": "电压", "ZDN041": "电流", "ZDN013": "温度"}
	for code, want := range cases {
		p, ok := s.Find(code)
		if !ok {
			continue
		}
		if p.Group != want {
			t.Errorf("%s 组 = %q，期望 %q", code, p.Group, want)
		}
	}
}

func TestFuncDistribution(t *testing.T) {
	s := load(t)
	got := map[string]int{}
	for _, p := range s.Params {
		got[p.Func]++
	}
	want := map[string]int{Func0001: 139, Func0010: 118, Func0015: 27}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d，期望 %d", k, got[k], v)
		}
	}
}

func TestShiftsDescending(t *testing.T) {
	s := load(t)
	// 参数从最高位开始顺序占位，第一个参数的右移量最大
	for i := 1; i < len(s.Shifts); i++ {
		if s.Shifts[i] >= s.Shifts[i-1] {
			t.Fatalf("右移量未递减：i=%d %d >= %d", i, s.Shifts[i], s.Shifts[i-1])
		}
	}
	if s.Shifts[0]+s.Params[0].Bits != s.PayloadBits {
		t.Errorf("首参数未对齐到最高位")
	}
}

func TestMF501(t *testing.T) {
	// 常温附近应落在合理温度范围
	for _, raw := range []int{1500, 2000, 2500} {
		v := MF501(raw)
		if v < -50 || v > 150 {
			t.Errorf("MF501(%d) = %v，超出合理范围", raw, v)
		}
	}
}

func TestRound(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{1.23456, 1.235},
		{-0.7682, -0.768},
		{62.8395, 62.84},
	}
	for _, c := range cases {
		if got := Round(c.in, 3); got != c.want {
			t.Errorf("Round(%v) = %v，期望 %v", c.in, got, c.want)
		}
	}
}
