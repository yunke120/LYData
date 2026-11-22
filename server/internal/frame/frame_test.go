package frame

import (
	"strings"
	"testing"
	"time"

	"lydata/server/internal/params"
	"lydata/server/internal/testutil"
)

func loadSet(t *testing.T) *params.Set {
	t.Helper()
	s, err := params.Load(testutil.SheetPath(t), "")
	if err != nil {
		t.Fatalf("加载参数表失败: %v", err)
	}
	return s
}

// ---- 时间解析（ParseMs 返回 Unix 毫秒） ----

func TestParseMsMillisecond(t *testing.T) {
	ms, err := ParseMs("2025-4-29 14:51:37.440")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	tm := time.UnixMilli(ms)
	if tm.Year() != 2025 || int(tm.Month()) != 4 || tm.Day() != 29 {
		t.Errorf("日期错误: %v", tm)
	}
	if tm.Nanosecond() != 440*1e6 {
		t.Errorf("毫秒位 = %d ns，期望 440ms", tm.Nanosecond())
	}
}

func TestParseMsPad(t *testing.T) {
	ms, err := ParseMs("2025-4-9 1:2:3.45")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if time.UnixMilli(ms).Nanosecond() != 450*1e6 {
		t.Errorf("= %d ns，期望 450ms", time.UnixMilli(ms).Nanosecond())
	}
}

func TestParseMsInvalid(t *testing.T) {
	for _, s := range []string{"not a date", "2025-13-1 0:0:0.1", "2025-2-30 0:0:0.0"} {
		if _, err := ParseMs(s); err == nil {
			t.Errorf("%q 应判为非法", s)
		}
	}
	// 空串表示"不限区间"，返回 0 且不报错
	if v, err := ParseMs(""); err != nil || v != 0 {
		t.Errorf("空串应返回 0，得到 %v / %v", v, err)
	}
}

func TestParseMsPlainDate(t *testing.T) {
	// 纯日期表示该日 00:00:00（API 与测试常用简写）
	ms, err := ParseMs("2099-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if time.UnixMilli(ms).Hour() != 0 || time.UnixMilli(ms).Minute() != 0 {
		t.Errorf("纯日期应解析到当天零点，得到 %v", time.UnixMilli(ms))
	}
}

// ---- 帧解析 ----

func TestBlockLength(t *testing.T) {
	_ = loadSet(t)
	if _, err := Block("00"); err == nil {
		t.Error("长度不足应报错")
	}
	// 合法但非 hex
	bad := strings.Repeat("zz", params.FrameHexLen/2)
	if _, err := Block(bad); err == nil {
		t.Error("非 hex 应报错")
	}
	// 全 00 合法
	good := strings.Repeat("00", params.FrameHexLen/2)
	if _, err := Block(good); err != nil {
		t.Errorf("全零帧应合法: %v", err)
	}
}

func TestParseAllZero(t *testing.T) {
	set := loadSet(t)
	p := NewParser(set)
	vals, err := p.Parse(strings.Repeat("00", params.FrameHexLen/2))
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != len(set.Params) {
		t.Fatalf("字段数 %d，期望 %d", len(vals), len(set.Params))
	}
	// 全零帧：线性参数的 raw=0，应等于偏移量
	for i, def := range set.Params {
		if def.Func == params.Func0010 {
			if vals[i].Num != params.Round(def.Offset, params.Precision) {
				t.Errorf("%s = %v，期望 %v", def.Code, vals[i].Num, def.Offset)
			}
			break
		}
	}
}

func TestPadValues(t *testing.T) {
	set := loadSet(t)
	p := NewParser(set)
	pads, err := p.PadValues()
	if err != nil {
		t.Fatal(err)
	}
	// ZDN118 是 16bit 线性：42405*0.0015-0.768 = 62.8395 -> 62.84
	idx, ok := set.CodeIndex()["ZDN118"]
	if !ok {
		t.Skip("无 ZDN118")
	}
	if pads[idx].Num != 62.84 {
		t.Errorf("ZDN118 填充值 = %v，期望 62.84", pads[idx].Num)
	}
}

func TestPadEqualHex(t *testing.T) {
	a := Value{Text: "0xa5a5", IsHex: true}
	b := Value{Text: "0xA5A5", IsHex: true}
	if !PadEqual(a, b) {
		t.Error("十六进制填充值应大小写不敏感地相等")
	}
	c := Value{Num: 1}
	if PadEqual(a, c) {
		t.Error("跨类型不应相等")
	}
}

func TestParseMs(t *testing.T) {
	m, err := ParseMs("2025-05-01 11:08:41")
	if err != nil {
		t.Fatal(err)
	}
	if m == 0 {
		t.Error("应返回非零毫秒")
	}
	if _, err := ParseMs("2025-05-01 11:08:41.400"); err != nil {
		t.Errorf("带毫秒应可解析: %v", err)
	}
	if _, err := ParseMs("彻底不是时间"); err == nil {
		t.Error("非法时间应报错")
	}
	if v, err := ParseMs(""); err != nil || v != 0 {
		t.Errorf("空串应返回 0: %v %v", v, err)
	}
}
