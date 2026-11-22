package frame

import (
	"math/big"
	"strings"
	"testing"

	"lydata/server/internal/params"
)

// 参考实现：用 big.Int 直接右移+掩码，作为位切片的标准答案。
func refExtract(block []byte, shift, bits int) int64 {
	whole := new(big.Int).SetBytes(block)
	mask := new(big.Int).Lsh(big.NewInt(1), uint(bits))
	mask.Sub(mask, big.NewInt(1))
	tmp := new(big.Int).Rsh(whole, uint(shift))
	tmp.And(tmp, mask)
	return tmp.Int64()
}

func TestCompileOpAgainstBigInt(t *testing.T) {
	set := loadSet(t)
	// 造一个有区分度的数据块
	block := make([]byte, params.PayloadBytes)
	for i := range block {
		block[i] = byte((i*37 + 11) & 0xFF)
	}
	for i, def := range set.Params {
		op := compileOp(set.Shifts[i], def.Bits)
		if op.byteIdx < 0 || op.byteIdx+op.span > len(block) {
			t.Fatalf("%s: 窗口越界 byteIdx=%d span=%d", def.Code, op.byteIdx, op.span)
		}
		var v uint64
		for k := 0; k < op.span; k++ {
			v = v<<8 | uint64(block[op.byteIdx+k])
		}
		got := int64((v >> uint(op.shift)) & op.mask)
		want := refExtract(block, set.Shifts[i], def.Bits)
		if got != want {
			t.Fatalf("%s(bits=%d shift=%d): 字节取位=%d，标准答案=%d",
				def.Code, def.Bits, set.Shifts[i], got, want)
		}
	}
}

func TestCompileOpAllOnes(t *testing.T) {
	set := loadSet(t)
	block := make([]byte, params.PayloadBytes)
	for i := range block {
		block[i] = 0xFF
	}
	for i, def := range set.Params {
		op := compileOp(set.Shifts[i], def.Bits)
		var v uint64
		for k := 0; k < op.span; k++ {
			v = v<<8 | uint64(block[op.byteIdx+k])
		}
		got := int64((v >> uint(op.shift)) & op.mask)
		want := int64(1)<<uint(def.Bits) - 1
		if got != want {
			t.Fatalf("%s: 全 1 数据取到 %d，期望 %d", def.Code, got, want)
		}
	}
}

func TestParseBlockMatchesParse(t *testing.T) {
	set := loadSet(t)
	p := NewParser(set)
	// 用真实帧同时走两条路径
	raw := strings.Repeat("00", params.HeaderHexLen/2) +
		strings.Repeat("3C", params.PayloadBytes)
	a, err := p.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	block, err := Block(raw)
	if err != nil {
		t.Fatal(err)
	}
	b := p.ParseBlock(block)
	if len(a) != len(b) {
		t.Fatalf("长度不一致 %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("第 %d 项不一致 %+v vs %+v", i, a[i], b[i])
		}
	}
}
