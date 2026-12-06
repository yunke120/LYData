// Package params 读取并编译参数表（表单（公开）.xlsx）。
//
// 表里 284 行定义了一个 426 字节数据区里前 396 字节的位布局：
//   - 长度(byte) 可以是 0.25 / 0.5 / 1 / 2，即 2/4/8/16 bit，高位在前
//   - 处理公式决定如何把原始整数变成工程量
package params

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// Precision 是十进制显示保留的小数位。历史实现固定 3 位，保持一致。
const Precision = 3

// Func0010 线性换算；Func0015 MF501 温度；Func0001 原值直出。
const (
	Func0001 = "Func0001"
	Func0010 = "Func0010"
	Func0015 = "Func0015"
)

// Display 缺省显示类型。
const (
	DisplayHex     = "十六进制"
	DisplayDecimal = "十进制"
	DisplayMeaning = "物理意义"
)

// Param 是一个已编译的参数定义。
type Param struct {
	Index   int     `json:"index"`
	Code    string  `json:"code"`
	Name    string  `json:"name"`
	Unit    string  `json:"unit"`
	Bits    int     `json:"bits"`
	ByteLen float64 `json:"byteLen"`
	Func    string  `json:"func"`
	Display string  `json:"display"`
	// Group 是界面左侧分组，来自分组.xlsx（按参数名称匹配）。
	Group string `json:"group,omitempty"`
	// Scale/Offset 只在 Func0010 有意义：工程值 = raw*Scale + Offset。
	Scale  float64 `json:"scale"`
	Offset float64 `json:"offset"`
	// MF501 只在 Func0015 有意义：热敏电阻分压解温度用的五个系数。
	MF501 MF501Coefs `json:"mf501,omitempty"`
	// Range 是表里的“正常值范围”原始文本，如 "[0,5]"。
	Range string `json:"range"`
	// RangeLo/RangeHi 是解析后的上下限；RangeValid=false 表示该参数无范围（表里是 "/"）。
	RangeLo     float64 `json:"rangeLo,omitempty"`
	RangeHi     float64 `json:"rangeHi,omitempty"`
	RangeValid  bool    `json:"rangeValid"`
}

// InRange 判断一个工程值是否在正常范围内。NaN 与无范围参数返回 true。
func (p Param) InRange(v float64) bool {
	if !p.RangeValid || math.IsNaN(v) {
		return true
	}
	return v >= p.RangeLo && v <= p.RangeHi
}

// parseRange 解析 "正常值范围" 列。
//
// 实测格式："/"（无范围）、"[0,5]"、"[-40,70]"、"[88,92.4]"、
// "[1,0xFFFF]"（十六进制上限）。不是闭区间的文本一律按无范围处理，
// 避免用错误阈值误报越限。
func parseRange(s string) (lo, hi float64, valid bool) {
	t := strings.TrimSpace(s)
	if t == "" || t == "/" || t == "-" {
		return 0, 0, false
	}
	if len(t) < 2 || t[0] != '[' || t[len(t)-1] != ']' {
		return 0, 0, false
	}
	parts := strings.Split(t[1:len(t)-1], ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	parseNum := func(x string) (float64, bool) {
		x = strings.TrimSpace(x)
		if x == "" {
			return 0, false
		}
		// 十六进制上限，如 0xFFFF
		if len(x) > 2 && (strings.HasPrefix(x, "0x") || strings.HasPrefix(x, "0X")) {
			if v, err := strconv.ParseUint(x[2:], 16, 64); err == nil {
				return float64(v), true
			}
			return 0, false
		}
		if v, err := strconv.ParseFloat(x, 64); err == nil {
			return v, true
		}
		return 0, false
	}
	lo, ok1 := parseNum(parts[0])
	hi, ok2 := parseNum(parts[1])
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return lo, hi, true
}

// ColumnType 返回对应的存储类型：十六进制列按文本保存。
func (p Param) ColumnType() string {
	if p.Display == DisplayHex {
		return "text"
	}
	return "number"
}

// Set 是一整份参数表。
type Set struct {
	Params []Param `json:"params"`
	// GroupOrder 是左侧分组的显示顺序，来自分组.xlsx 第 1 行。
	GroupOrder []string `json:"groupOrder,omitempty"`
	// UsedBits 参数表实际占用的位数。
	UsedBits int `json:"usedBits"`
	// PayloadBits 帧数据区总位数。
	PayloadBits int `json:"payloadBits"`
	// Shifts[i] 是 Params[i] 在数据块里的右移量（用于位切片）。
	Shifts []int `json:"-"`
}

// UnusedBytes 返回参数表未覆盖的尾部字节数。
func (s *Set) UnusedBytes() float64 {
	return float64(s.PayloadBits-s.UsedBits) / 8
}

// CodeIndex 返回代号到下标的映射。
func (s *Set) CodeIndex() map[string]int {
	m := make(map[string]int, len(s.Params))
	for i, p := range s.Params {
		m[p.Code] = i
	}
	return m
}

// Find 按代号取参数。
func (s *Set) Find(code string) (Param, bool) {
	for _, p := range s.Params {
		if p.Code == code {
			return p, true
		}
	}
	return Param{}, false
}

// Load 读取参数表。sheet 为空时取第一个工作表。
func Load(path, sheet string) (*Set, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("打开参数表失败: %w", err)
	}
	defer f.Close()
	set, err := loadFrom(f, sheet, path)
	if err != nil {
		return nil, err
	}
	// 分组：优先用注入的字节（打包版），否则从参数表同目录找 分组.xlsx。
	gb := injectedGroups
	if len(gb) == 0 {
		gb, _ = os.ReadFile(filepath.Join(filepath.Dir(path), "分组.xlsx"))
	}
	if len(gb) > 0 {
		applyGroups(set, gb)
	}
	return set, nil
}

// LoadBytes 从内存中的 xlsx 字节读取参数表，用于内置参数表。
func LoadBytes(data []byte, sheet, label string) (*Set, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解析内置参数表失败: %w", err)
	}
	defer f.Close()
	set, err := loadFrom(f, sheet, label)
	if err != nil {
		return nil, err
	}
	if len(injectedGroups) > 0 {
		applyGroups(set, injectedGroups)
	}
	return set, nil
}

// injectedGroups 是运行时注入的分组表字节（打包版从 embed 读取）。
var injectedGroups []byte

// SetGroupsSource 注入分组表字节，供打包版使用。无分组时界面回退到按名称推断。
func SetGroupsSource(data []byte) { injectedGroups = data }

// applyGroups 解析分组.xlsx 并把分组写进每个 Param。
// 分组表：第 1 行是组名（电压/电流/…），每列下面列出该组参数名称。
func applyGroups(set *Set, data []byte) {
	gf, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return // 分组表损坏时静默回退，不影响参数加载
	}
	defer gf.Close()
	sheets := gf.GetSheetList()
	if len(sheets) == 0 {
		return
	}
	rows, err := gf.GetRows(sheets[0])
	if err != nil || len(rows) == 0 {
		return
	}
	// name -> group，记录列顺序用于稳定排序
	name2group := map[string]string{}
	order := []string{}
	for ci, head := range rows[0] {
		group := strings.TrimSpace(head)
		if group == "" {
			continue
		}
		order = append(order, group)
		for _, row := range rows[1:] {
			if ci < len(row) {
				if nm := strings.TrimSpace(row[ci]); nm != "" {
					name2group[nm] = group
				}
			}
		}
	}
	set.GroupOrder = order
	for i := range set.Params {
		if g, ok := name2group[set.Params[i].Name]; ok {
			set.Params[i].Group = g
		}
	}
}

func loadFrom(f *excelize.File, sheet, label string) (*Set, error) {
	if sheet == "" {
		sheets := f.GetSheetList()
		if len(sheets) == 0 {
			return nil, errors.New("参数表没有工作表")
		}
		sheet = sheets[0]
	}
	rows, err := f.GetRows(sheet)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 的工作表 %s 失败: %w", label, sheet, err)
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("%s 没有数据行", label)
	}

	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.TrimSpace(h)] = i
	}
	required := []string{"参数代号", "参数名称", "长度(byte)", "公式系数1", "处理公式", "公式系数2", "单位", "缺省显示类型"}
	for _, r := range required {
		if _, ok := col[r]; !ok {
			return nil, fmt.Errorf("参数表缺少列 %q（实际表头：%v）", r, rows[0])
		}
	}

	set := &Set{}
	for _, row := range rows[1:] {
		code := strings.TrimSpace(cell(row, col["参数代号"]))
		if code == "" {
			continue
		}
		byteLen, err := strconv.ParseFloat(strings.TrimSpace(cell(row, col["长度(byte)"])), 64)
		if err != nil || byteLen <= 0 {
			return nil, fmt.Errorf("参数 %s 的长度非法: %q", code, cell(row, col["长度(byte)"]))
		}
		bits := int(math.Round(byteLen * 8))
		fn := strings.TrimSpace(cell(row, col["处理公式"]))
		rangeText := strings.TrimSpace(cell(row, col["正常值范围"]))
		rlo, rhi, rvalid := parseRange(rangeText)
		scale, offset := 1.0, 0.0
		mf := MF501Default
		switch fn {
		case Func0010:
			scale, offset, err = parseLinear(row, col, code)
			if err != nil {
				return nil, err
			}
		case Func0015:
			// 逐行读取表单里的五个系数（R1,Vs,a,b,c）用于换算：系数以表单为准，
			// 表单改了就跟随，不在程序里写死。表内 27 个温度参数有 3 组系数
			// （电池温度、太阳翼高温、太阳翼低温），必须各用各的。
			mf, err = parseMF501(row, col, code)
			if err != nil {
				return nil, err
			}
		case Func0001:
			// 直读，无需额外系数
		default:
			// 未知公式必须拒载：文档定义了 22 个 Func，本表只用 3 个。
			// 若静默 fallthrough 到"直读"，数值会错得毫无提示
			// （用户用 -sheet 换新表时尤其危险）。
			// 未填公式的行（如整行备注）按直读处理，与历史行为一致。
			if fn != "" {
				return nil, fmt.Errorf(
					"参数 %s 使用了未实现的处理公式 %q（本程序支持 %s / %s / %s，见《EDS遥测处理公式填写说明》）",
					code, fn, Func0001, Func0010, Func0015)
			}
		}
		set.Params = append(set.Params, Param{
			Index:   len(set.Params),
			Code:    code,
			Name:    strings.TrimSpace(cell(row, col["参数名称"])),
			Unit:    strings.TrimSpace(cell(row, col["单位"])),
			Bits:    bits,
			ByteLen: byteLen,
			Func:    fn,
			Display: strings.TrimSpace(cell(row, col["缺省显示类型"])),
			Scale:   scale,
			Offset:  offset,
			MF501:   mf,
			Range:   rangeText,
			RangeLo: rlo,
			RangeHi: rhi,
			RangeValid: rvalid,
		})
	}
	if len(set.Params) == 0 {
		return nil, errors.New("参数表为空")
	}

	for _, p := range set.Params {
		set.UsedBits += p.Bits
	}
	// 帧数据区 = (896-44)/2 = 426 字节
	set.PayloadBits = PayloadBytes * 8
	if set.UsedBits > set.PayloadBits {
		return nil, fmt.Errorf("参数表需要 %d bit，但数据区只有 %d bit", set.UsedBits, set.PayloadBits)
	}
	// 参数从最高位开始顺序占位
	shift := set.PayloadBits
	set.Shifts = make([]int, len(set.Params))
	for i, p := range set.Params {
		shift -= p.Bits
		set.Shifts[i] = shift
	}
	return set, nil
}

// 帧常量：896 个 hex 字符，前 44 个是帧头。
const (
	FrameHexLen   = 896
	HeaderHexLen  = 44
	PayloadBytes  = (FrameHexLen - HeaderHexLen) / 2
	FramePrefix   = "083EC"
	FrameLogLines = 7
)

// FramePrefixes 是全部已确认的帧头命令字。
//
// 帧头固定为 "083" + 一个命令字：
//   083EC…  常规数据帧（仓库 data\ 里的 2025 年日志）
//   083FC…  同一批数据的另一种命令字（2026-11-14 日志实测，位 0 差 1）
//
// 早先只认 083EC，导致 083FC 的日志被整份跳过、报“没有可用的帧”。
// 实测 083FC 帧在结构（7 行 × 128 字符 = 896）与内容（参数表解析出的
// 单体电压 3.801 V 等）上都与 083EC 完全一致，故一并接受。
var FramePrefixes = []string{"083EC", "083FC"}

// IsFrameHeader 判断某行数据段是否为一帧的开头。
func IsFrameHeader(data string) bool {
	for _, p := range FramePrefixes {
		if strings.HasPrefix(data, p) {
			return true
		}
	}
	return false
}

func cell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return row[i]
}

// parseLinear 解析“公式系数1 / 公式系数2”，系数为空或 "/" 时取 1。
func parseLinear(row []string, col map[string]int, code string) (float64, float64, error) {
	k1 := 1.0
	if s := strings.TrimSpace(cell(row, col["公式系数1"])); s != "" && s != "/" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("参数 %s 的公式系数1 无法解析: %q", code, s)
		}
		k1 = v
	}
	raw := strings.TrimSpace(cell(row, col["公式系数2"]))
	if raw == "" || raw == "/" {
		return k1, 0, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("参数 %s 的公式系数2 无法解析: %q", code, raw)
	}
	k2, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return 0, 0, fmt.Errorf("参数 %s 的公式系数2 前半段无法解析: %q", code, parts[0])
	}
	b, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		return 0, 0, fmt.Errorf("参数 %s 的公式系数2 偏移无法解析: %q", code, parts[1])
	}
	return k1 * k2, b, nil
}

// parseMF501 解析 Func0015 的系数2：`R1,Vs,a,b,c`。
//
// 表里 27 个温度参数用了三组不同系数（电池温度、太阳翼高温、太阳翼低温），
// 必须逐行读取，不能沿用历史实现的硬编码。
func parseMF501(row []string, col map[string]int, code string) (MF501Coefs, error) {
	raw := strings.TrimSpace(cell(row, col["公式系数2"]))
	if raw == "" || raw == "/" {
		return MF501Default, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 5 {
		return MF501Default, fmt.Errorf(
			"参数 %s 的公式系数2 需要 5 个数（R1,Vs,a,b,c），实际 %d 个: %q",
			code, len(parts), raw)
	}
	vals := make([]float64, 5)
	for i, s := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return MF501Default, fmt.Errorf("参数 %s 的第 %d 个系数无法解析: %q", code, i+1, s)
		}
		vals[i] = v
	}
	return MF501Coefs{R1: vals[0], Vs: vals[1], A: vals[2], B: vals[3], C: vals[4]}, nil
}

// MF501 是 MF501 热敏电阻的 Steinhart-Hart 反解，异常时返回 0（与历史实现一致）。
//
// 等价于 MF501Coef(raw, R1=5100, Vs=5, a=-5.721, b=4445.254, c=-59650.499)，
// 保留这个无参版本供不想改历史结果的调用方使用。
func MF501(raw int) float64 {
	return MF501Coef(raw, MF501Default)
}

// MF501Coefs 是 Func0015 的五个系数，含义见
// 《EDS遥测处理公式填写说明》：系数1 拉偏电阻 R1、系数2 上拉电源 Vs、
// 系数3~5 为拟合系数 a/b/c。
type MF501Coefs struct {
	R1 float64 // 拉偏电阻，欧姆
	Vs float64 // 上拉电源，伏特
	A  float64 // 公式系数 a
	B  float64 // 公式系数 b
	C  float64 // 公式系数 c
}

// MF501Default 是参数表里 27 个温度参数中 18 个使用的那组系数
// （`5100,5,-5.721,4445.254,-59650.499`），与历史硬编码值一致。
var MF501Default = MF501Coefs{R1: 5100, Vs: 5, A: -5.721, B: 4445.254, C: -59650.499}

// ReadVolts 把原始码换算成热敏电阻端电压。
//
// 【权威换算】系数 = 10/4095 = 0.002442，即参数表里 k1=0.00244 的精确形式。
// 表里的 0.00244 是 10/4095 的四舍五入，实际计算必须用 10/4095：
//
//	V = raw * 10 / 4095
//
// 依据用户给出的计算示例：V=2.2 → T=29.946℃，对应 raw≈901，
// 用 10/4095 正好得到 V≈2.198、T≈29.99℃，与示例一致。
// 之前用的 5/4096=0.00122 只有权威值的一半，会把温度整体抬高约 20℃，
// 这是错的。
//
// 注意 c.Vs 是上拉电源（当前 27 行全是 5V），定义为满量程电压；
// 10/4095 是 12 位 ADC 的换算（4095 = 2^12-1），两者互不相同：
//   - c.Vs 用于分压公式 Rt = V*R1/(Vs-V) 与定义域检查 v<Vs
//   - 10/4095 用于把原始码换算成伏特
func (c MF501Coefs) ReadVolts(raw int) float64 {
	return float64(raw) * 10.0 / 4095.0
}

// Temp 由原始码解出摄氏温度（权威公式，推导与换算见 ReadVolts 及函数体）。
func (c MF501Coefs) Temp(raw int) float64 {
	v := c.ReadVolts(raw)
	if v <= 0 || v >= c.Vs {
		return 0
	}
	rt := v * c.R1 / (c.Vs - v)
	if rt <= 0 {
		return 0
	}
	lnRt := math.Log(rt)
	// 权威公式（与用户提供的 Python 示例逐字对应）：
	//   D = b² - 4c(a - lnRt)
	//   t = 2c / (-b + √D) - 273.15
	// 注意加号根：-b+√D；另一根 -b-√D 落在 -259℃ 附近，无物理意义。
	disc := c.B*c.B - 4*c.C*(c.A-lnRt)
	if disc < 0 {
		return 0
	}
	denominator := -c.B + math.Sqrt(disc)
	if denominator == 0 {
		return 0
	}
	t := 2*c.C/denominator - 273.15
	if math.IsNaN(t) || math.IsInf(t, 0) {
		return 0
	}
	return t
}

// MF501Coef 用给定系数解温度。
func MF501Coef(raw int, c MF501Coefs) float64 { return c.Temp(raw) }

// Apply 返回该参数实际用于折算的温度。
//
// UseTableCoefs 控制温度换算是否使用表单中该参数自己的系数。
//
// 默认 true：公式系数以表单（表单（公开）.xlsx）为准，表单改了系数就跟随，
// 不在程序里写死。表单里 27 个温度参数有 3 组系数（电池温度、太阳翼高温、
// 太阳翼低温），parseMF501 已逐行读入，换算时必须用各行自己的那组。
//
// 历史背景：早期版本默认 false，让所有温度参数都用写死的 MF501Default，
// 那是为了在系数尚未与设备方核实时保持既有曲线不变。现在明确要求
// "公式系数按表单读取、不写死"，因此改为默认使用表内系数。
// MF501Default 仅作为表单该列为空/"/"时的回退值保留。
var UseTableCoefs = true

// Apply 按该参数自己的系数折算温度。
//
// 正常路径（UseTableCoefs=true，默认）始终用 c 自己的系数——c 来自表单该行，
// 表单改了即跟随。UseTableCoefs=false 是现场应急回退口：一旦表单系数被改错、
// 需要临时恢复历史曲线时才关掉，那时一律用 MF501Default。
func (c MF501Coefs) Apply(raw int) float64 {
	if UseTableCoefs {
		return c.Temp(raw)
	}
	return MF501Default.Temp(raw)
}

// Round 按固定小数位舍入，与 Python 的 round() 逐位一致。
//
// 不能用 math.Round(v*1000)/1000：float64 的 3.8025 实际是
// 3.8025000000000002，Python 按真实十进制值正确舍入得到 3.803，
// 而先乘再舍会把它当成正好 .5 而走偶数规则得到 3.802。
// strconv.FormatFloat 同样按精确二进制值正确舍入（.5 时取偶），
// 因此能复现历史产物的每一个数字。
func Round(v float64, digits int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	r, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return v
	}
	return r
}
