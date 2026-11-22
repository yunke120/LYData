package frame

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"os"
	"strings"
	"testing"
)


// baselineFile 是固化下来的等价性判据。
//
// 内容由旧的 Python 参考实现产出（原 rexunhuan/parsed_data.db，58,515 帧全量
// 中的分层抽样 1502 帧、426,568 个字段），由 tools/extract_baseline.py 生成。
// 把判据做成 fixture 而不是保留 396 MB 的数据库，好处是测试可独立运行、
// 不依赖任何历史产物；代价是只覆盖抽样帧（每 39 帧取 1，含首末帧）。
const baselineFile = "testdata/baseline.json.gz"

type baselineCase struct {
	ID int64 `json:"id"`
	Raw string `json:"raw"`
	// Values 里数值列是 float64，十六进制列是字符串（如 "0xa5a5"），
	// 因此用 interface{} 接收后再按类型判定。
	Values map[string]interface{} `json:"values"`
}

type baselineSet struct {
	Note       string         `json:"note"`
	Source     string         `json:"source"`
	FrameCount int            `json:"frameCount"`
	ParamCount int            `json:"paramCount"`
	Codes      []string       `json:"codes"`
	Cases      []baselineCase `json:"cases"`
}

func loadBaseline(t *testing.T) *baselineSet {
	t.Helper()
	fh, err := os.Open(baselineFile)
	if err != nil {
		t.Skipf("缺少基准样本 %s: %v", baselineFile, err)
	}
	defer fh.Close()
	zr, err := gzip.NewReader(fh)
	if err != nil {
		t.Fatalf("基准文件损坏: %v", err)
	}
	defer zr.Close()
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("读取基准失败: %v", err)
	}
	var set baselineSet
	if err := json.Unmarshal(data, &set); err != nil {
		t.Fatalf("解析基准失败: %v", err)
	}
	if len(set.Cases) == 0 {
		t.Fatal("基准样本为空")
	}
	return &set
}

// TestAgainstPythonBaseline 把 Go 解析结果与 Python 参考实现逐字段比对。
//
// 这是双实现迁移最硬的保险：只要这 42 万个字段对得上，
// 就能确定位切片、三种公式、舍入规则全部一致。
//
// 注意温度字段（Func0015）：用户后来给出权威温度公式（V=raw*10/4095），
// 基准里的温度值已用 tools/regen_baseline_temp.py 按该公式重算，
// 因此温度算法的独立对拍由 TestMF501MatchesAuthorityFormula
// （在 params 包，直接对拍用户给的 Python 算式）负责；
// 本测试继续独立核对 Func0001/Func0010 的 38.6 万字段与位布局。
func TestAgainstPythonBaseline(t *testing.T) {
	bl := loadBaseline(t)
	set := loadSet(t)
	parser := NewParser(set)
	idxCode := make(map[int]string, len(set.Params))
	for i, p := range set.Params {
		idxCode[i] = p.Code
	}

	t.Logf("基准：%d 帧，%d 参数（%s）", bl.FrameCount, bl.ParamCount, bl.Source)

	var checked, diff, skipped int
	for _, c := range bl.Cases {
		vals, err := parser.Parse(c.Raw)
		if err != nil {
			t.Errorf("帧 %d 解析失败: %v", c.ID, err)
			continue
		}
		for i, v := range vals {
			code := idxCode[i]
			rawWant, ok := c.Values[code]
			if !ok {
				skipped++
				continue // 参考实现该字段无值（填充/空）
			}
			checked++

			// 十六进制列：基准是 "0x..." 字符串
			if v.IsHex {
				s, isStr := rawWant.(string)
				if !isStr {
					diff++
					if diff <= 10 {
						t.Errorf("帧 %d %s: Go=%q 但基准是数值 %v", c.ID, code, v.Text, rawWant)
					}
					continue
				}
				if !strings.EqualFold(s, v.Text) {
					diff++
					if diff <= 10 {
						t.Errorf("帧 %d %s: Go=%q 基准=%q", c.ID, code, v.Text, s)
					}
				}
				continue
			}

			// 数值列
			want, isNum := rawWant.(float64)
			if !isNum {
				diff++
				if diff <= 10 {
					t.Errorf("帧 %d %s: Go=%v 但基准是字符串 %v", c.ID, code, v.Num, rawWant)
				}
				continue
			}
			if math.Abs(v.Num-want) > 1e-6 {
				diff++
				if diff <= 10 {
					t.Errorf("帧 %d %s: Go=%v 基准=%v", c.ID, code, v.Num, want)
				}
			}
		}
	}
	t.Logf("比对 %d 帧、%d 个字段，差异 %d（跳过 %d 个基准无值字段）",
		len(bl.Cases), checked, diff, skipped)
	if diff > 0 {
		t.Fatalf("与参考基准存在 %d 处差异", diff)
	}
	if checked < 100000 {
		t.Errorf("只比对了 %d 个字段，样本可能被截断", checked)
	}
}

// TestBaselineCoversRange 确认抽样覆盖了整段时间（首末帧都在），
// 避免 fixture 退化成一堆连续帧。
func TestBaselineCoversRange(t *testing.T) {
	bl := loadBaseline(t)
	if len(bl.Cases) < 100 {
		t.Fatalf("样本太少: %d", len(bl.Cases))
	}
	first, last := bl.Cases[0].ID, bl.Cases[len(bl.Cases)-1].ID
	span := last - first
	if span < 1000 {
		t.Errorf("抽样跨度只有 %d 帧，覆盖不足", span)
	}
	t.Logf("抽样跨度：帧 %d → %d（%d 帧）", first, last, span)
}

