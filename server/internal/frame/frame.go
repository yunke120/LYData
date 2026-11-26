// Package frame 把 SQLite 日志库里的原始帧解析成工程量。
//
// 早期版本从这里解析 txt 日志（7 行拼一帧），数据源切换到 SQLite 后
// 那部分已删除：现在输入是 dbstore.Frame 的 426 字节参数区（十六进制
// 解码后的字节），本包只负责按参数表位切片、换算公式得到数值。
package frame

import (
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"lydata/server/internal/params"
)

// ParseMs 把时间文本解析成 Unix 毫秒。
//
// 支持 "YYYY-MM-DD HH:MM:SS.mmm"、"YYYY-MM-DD HH:MM:SS"（无毫秒），
// 以及 ISO 的 T 分隔。毫秒位不足 3 位时右补零。
var (
	tsRe  = regexp.MustCompile(`^\s*(\d{4})-(\d{1,2})-(\d{1,2})[ T](\d{1,2}):(\d{1,2}):(\d{1,2})(?:[:.](\d{1,3}))?\s*$`)
	dayRe = regexp.MustCompile(`^\s*(\d{4})-(\d{1,2})-(\d{1,2})\s*$`)
)

func ParseMs(s string) (int64, error) {
	// 纯日期表示该日 00:00:00（测试与 API 都常用这种简写）
	if m := dayRe.FindStringSubmatch(s); m != nil {
		n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
		t := time.Date(n(1), time.Month(n(2)), n(3), 0, 0, 0, 0, time.Local)
		if t.Year() != n(1) || int(t.Month()) != n(2) || t.Day() != n(3) {
			return 0, fmt.Errorf("非法日期: %q", s)
		}
		return t.UnixMilli(), nil
	}
	m := tsRe.FindStringSubmatch(s)
	if m == nil {
		// 空串在 API 里表示"不限区间"，返回 0
		if strings.TrimSpace(s) == "" {
			return 0, nil
		}
		return 0, fmt.Errorf("时间格式不对: %q（应为 YYYY-MM-DD HH:MM:SS[.mmm]）", s)
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	frac := m[7]
	for len(frac) < 3 {
		frac += "0"
	}
	ms, _ := strconv.Atoi(frac)
	t := time.Date(n(1), time.Month(n(2)), n(3), n(4), n(5), n(6),
		ms*int(time.Millisecond), time.Local)
	// time.Date 会规范化越界值，回读校验拒绝非法日期
	if t.Year() != n(1) || int(t.Month()) != n(2) || t.Day() != n(3) {
		return 0, fmt.Errorf("非法日期: %q", s)
	}
	return t.UnixMilli(), nil
}

// FormatMs 把 Unix 毫秒转成前端与排序都友好的格式。
func FormatMs(ms int64) string {
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05.000")
}

// Value 是一个参数在一帧里的取值：数值或十六进制文本。
type Value struct {
	Num   float64
	Text  string
	IsHex bool
}

// Parser 把参数表编译成可直接作用于整数的高效解析器。
//
// 参数表的位偏移是静态的，因此每帧只需一次 hex 解码，
// 然后按预编译的 (字节下标, 右移, 掩码) 取位。
type Parser struct {
	Set  *params.Set
	ops  []bitOp
	// kind[i] 缓存该参数属于哪一类换算，避免每帧重复字符串比较
	kind []uint8
}

const (
	kindRawNumber uint8 = iota // Func0001 + 十进制
	kindRawHex                 // Func0001 + 十六进制
	kindLinear                 // Func0010
	kindMF501                  // Func0015
)

// bitOp 描述一个参数在 426 字节数据区里的取位方式。
type bitOp struct {
	byteIdx int    // 窗口起始字节下标
	shift   int    // 窗口内右移量（从窗口最低位算）
	mask    uint64 // 位宽掩码
	span    int    // 窗口字节数（1..8）
}

// NewParser 构造解析器。
func NewParser(set *params.Set) *Parser {
	p := &Parser{
		Set:  set,
		ops:  make([]bitOp, len(set.Params)),
		kind: make([]uint8, len(set.Params)),
	}
	for i, def := range set.Params {
		p.ops[i] = compileOp(set.Shifts[i], def.Bits)
		switch def.Func {
		case params.Func0010:
			p.kind[i] = kindLinear
		case params.Func0015:
			p.kind[i] = kindMF501
		default:
			if def.Display == params.DisplayHex {
				p.kind[i] = kindRawHex
			} else {
				p.kind[i] = kindRawNumber
			}
		}
	}
	return p
}

// compileOp 把「距最低位的右移量 + 位宽」换算成字节窗口读取方式。
//
// 数据区按大端解释，共 426 字节 = 3408 bit。取 whole = 整个数据区当大整数，
// 字段取值就是 (whole >> shift) & mask，因此字段最低位的绝对位下标
// （自最低位=0 起）正是 shift。
func compileOp(shift, bits int) bitOp {
	total := params.PayloadBytes * 8
	lowBit := shift                        // 字段最低位的绝对位下标
	highBit := shift + bits - 1            // 字段最高位的绝对位下标
	firstByte := (total - 1 - highBit) / 8 // 最高位所在字节（位下标越大越靠前）
	lastByte := (total - 1 - lowBit) / 8   // 最低位所在字节
	span := lastByte - firstByte + 1
	// 窗口最低字节的位 0 对应的绝对位下标
	windowLowBit := total - 8*(lastByte+1)
	shiftInWindow := lowBit - windowLowBit
	mask := uint64(1)<<uint(bits) - 1
	return bitOp{byteIdx: firstByte, shift: shiftInWindow, mask: mask, span: span}
}

// Block 把 896 hex 字符解码成 426 字节数据区。
func Block(rawHex string) ([]byte, error) {
	if len(rawHex) != params.FrameHexLen {
		return nil, fmt.Errorf("帧长度 %d，期望 %d", len(rawHex), params.FrameHexLen)
	}
	b, err := hex.DecodeString(rawHex[params.HeaderHexLen:])
	if err != nil {
		return nil, fmt.Errorf("帧内容不是合法 hex: %w", err)
	}
	if len(b) != params.PayloadBytes {
		return nil, fmt.Errorf("数据区 %d 字节，期望 %d", len(b), params.PayloadBytes)
	}
	return b, nil
}

// Parse 解析一帧，返回与 Set.Params 等长的取值切片。
func (p *Parser) Parse(rawHex string) ([]Value, error) {
	block, err := Block(rawHex)
	if err != nil {
		return nil, err
	}
	return p.ParseBlock(block), nil
}

// ParseBlock 解析已解码的数据区。compileOp 保证窗口不越界。
func (p *Parser) ParseBlock(block []byte) []Value {
	out := make([]Value, len(p.ops))
	for i, op := range p.ops {
		var v uint64
		for k := 0; k < op.span; k++ {
			v = v<<8 | uint64(block[op.byteIdx+k])
		}
		raw := int64((v >> uint(op.shift)) & op.mask)
		out[i] = p.convert(i, raw)
	}
	return out
}

// convert 按预编译的类型换算，热路径上不做字符串比较。
func (p *Parser) convert(i int, raw int64) Value {
	switch p.kind[i] {
	case kindLinear:
		def := p.Set.Params[i]
		return Value{Num: params.Round(float64(raw)*def.Scale+def.Offset, params.Precision)}
	case kindMF501:
		// 用表单里该参数自己的五个系数（见 params.MF501Coefs），表单改了即跟随。
		return Value{Num: params.Round(p.Set.Params[i].MF501.Apply(int(raw)), params.Precision)}
	case kindRawHex:
		return Value{Text: "0x" + strconv.FormatInt(raw, 16), IsHex: true}
	}
	return Value{Num: float64(raw)}
}

// ParseRaw 只解析单个参数位宽下的原始整数（列扫描用，避免构造成整个 Value 切片）。
func (p *Parser) ParseRawBlock(block []byte) []int64 {
	out := make([]int64, len(p.ops))
	for i, op := range p.ops {
		var v uint64
		for k := 0; k < op.span; k++ {
			v = v<<8 | uint64(block[op.byteIdx+k])
		}
		out[i] = int64((v >> uint(op.shift)) & op.mask)
	}
	return out
}

// ColumnValue 由原始整数换算成列里用的数值；十六进制列与填充值返回 false。
//
// 这里用 math.Round 而不是 params.Round：后者为与 Python round() 逐位一致
// 走了 strconv.FormatFloat（约 300ns/次），284 列 × 25 万帧会被它拖垮。
// 曲线展示不需要复现 Python 的舍入边界差异，回归比对走 Parse 那条路径。
func (p *Parser) ColumnValue(i int, raw int64, padRaw int64) (float64, bool) {
	if raw == padRaw || p.kind[i] == kindRawHex {
		return 0, false
	}
	switch p.kind[i] {
	case kindLinear:
		def := p.Set.Params[i]
		return fastRound(float64(raw)*def.Scale+def.Offset, params.Precision), true
	case kindMF501:
		return fastRound(p.Set.Params[i].MF501.Apply(int(raw)), params.Precision), true
	}
	return float64(raw), true
}

// fastRound 是 math.Round 的定点版，比 strconv 快一个数量级。
func fastRound(v float64, digits int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	p := 1.0
	for i := 0; i < digits; i++ {
		p *= 10
	}
	return math.Round(v*p) / p
}

// PadRaw 返回每个参数在填充区（全 0xA5）时的原始整数。
// paddedBlock 返回全 0xA5 的填充数据区（426 字节）。
// 参数表里任何参数落在填充区的取值都由此推得，天然对齐任意位宽。
func paddedBlock() []byte {
	b := make([]byte, params.PayloadBytes)
	for i := range b {
		b[i] = 0xA5
	}
	return b
}

// PadRaw 返回每个参数在填充区（全 0xA5）时的原始整数。
func (p *Parser) PadRaw() []int64 {
	return p.ParseRawBlock(paddedBlock())
}

// PadValues 返回每个参数“落在填充区”时的取值（已换算）。
func (p *Parser) PadValues() ([]Value, error) {
	padded := strings.Repeat("00", params.HeaderHexLen/2) +
		strings.Repeat("A5", params.PayloadBytes)
	return p.Parse(padded)
}

// PadEqual 判断取值是否等于填充值。
func PadEqual(v, pad Value) bool {
	if v.IsHex || pad.IsHex {
		return v.IsHex && pad.IsHex && strings.EqualFold(v.Text, pad.Text)
	}
	return v.Num == pad.Num
}

// IsNaN 便捷判断。
func IsNaN(f float64) bool { return math.IsNaN(f) }
