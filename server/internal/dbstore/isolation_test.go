package dbstore

import "testing"

// TestProductIsolation 固化产品隔离：只有 LY(420)，DY(598) 全链路过滤。
func TestProductIsolation(t *testing.T) {
	// 布局表里不应有 598
	if _, ok := LayoutFor(598); ok {
		t.Fatal("Layouts 里不应有 DY(598)，必须产品隔离")
	}
	// 420 布局正确
	l, ok := LayoutFor(420)
	if !ok {
		t.Fatal("缺少 LY(420) 布局")
	}
	if l.PayloadOff != 22 || l.PayloadLen != 396 {
		t.Errorf("LY 布局 = %d/%d，期望 22/396", l.PayloadOff, l.PayloadLen)
	}
	// substr 常量固定为 45/792
	if LYSubstrStart != 45 || LYSubstrLen != 792 {
		t.Errorf("substr = %d/%d，期望 45/792", LYSubstrStart, LYSubstrLen)
	}
	// layoutFilter 只返回 420
	where, args := (&DB{layouts: []int{420, 598}}).layoutFilter()
	if where != "nByteCount IN (?)" || len(args) != 1 || args[0] != 420 {
		t.Errorf("layoutFilter = %s %v，期望只含 420", where, args)
	}
}

// TestClassifyPayload 验证无效帧分类。
func TestClassifyPayload(t *testing.T) {
	cases := []struct {
		name    string
		data    []byte
		hexErr  bool
		want    uint8
		wantOK  bool
	}{
		{"全零", make([]byte, 396), false, FlagAllZero, false},
		{"全A5", fill(396, 0xA5), false, FlagPadA5, false},
		{"正常", fill(396, 0x3C), false, 0, true},
		{"hex损坏", fill(396, 0x3C), true, FlagHexCorrupt, false},
		{"空数据", nil, false, FlagAllZero, false},
	}
	for _, c := range cases {
		got := ClassifyPayload(c.data, c.hexErr)
		if got != c.want {
			t.Errorf("%s: flag=%d，期望 %d", c.name, got, c.want)
		}
		if ok := IsValidFrame(got); ok != c.wantOK {
			t.Errorf("%s: IsValid=%v，期望 %v", c.name, ok, c.wantOK)
		}
	}
	// 时间无效单独叠加
	f := ClassifyPayload(fill(396, 0x3C), false) | FlagTimeInvalid
	if IsValidFrame(f) {
		t.Error("时间无效的帧不应算有效")
	}
}

func fill(n int, b byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
