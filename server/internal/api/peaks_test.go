package api

import (
	"math"
	"reflect"
	"testing"
)

// TestDecimateKeepsSpikes 验证抽稀保留每列 min/max 尖峰。
func TestDecimateKeepsSpikes(t *testing.T) {
	const n = 1000
	col := make([]float64, n)
	for i := range col {
		col[i] = 3.8
	}
	col[500] = 4.992 // 单帧过冲
	col[700] = -0.768 // 掉零

	cols := map[string][]float64{"A": col}
	picked := decimateIndices(cols, []string{"A"}, n, 100)

	hasMax, hasMin := false, false
	for _, i := range picked {
		if i == 500 {
			hasMax = true
		}
		if i == 700 {
			hasMin = true
		}
	}
	if !hasMax || !hasMin {
		t.Errorf("尖峰丢失: max=%v min=%v", hasMax, hasMin)
	}
	if len(picked) > 110 {
		t.Errorf("点数 %d 超出预算约 100", len(picked))
	}
	if picked[0] != 0 || picked[len(picked)-1] != n-1 {
		t.Errorf("端点未保留: %d..%d", picked[0], picked[len(picked)-1])
	}
}

// TestDecimateMultiColumnBudget 多列不会膨胀到 N×maxPoints。
func TestDecimateMultiColumnBudget(t *testing.T) {
	const n = 5000
	cols := map[string][]float64{}
	var codes []string
	for c := 0; c < 8; c++ {
		code := string(rune('A' + c))
		col := make([]float64, n)
		for i := range col {
			col[i] = float64(i%100) + 1
		}
		cols[code] = col
		codes = append(codes, code)
	}
	picked := decimateIndices(cols, codes, n, 200)
	if len(picked) > 230 { // 允许端点与尖峰带来的少量富余
		t.Errorf("8 列抽稀点数 %d，期望约 200（不该膨胀到 1600）", len(picked))
	}
	if len(picked) < 200 {
		t.Errorf("点数 %d 少于 200", len(picked))
	}
}

// TestDecimateSmallData 小数据不抽稀。
func TestDecimateSmallData(t *testing.T) {
	cols := map[string][]float64{"A": {1, 2, 3}}
	got := decimateIndices(cols, []string{"A"}, 3, 100)
	if !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Errorf("小数据不应抽稀: %v", got)
	}
	if got := decimateIndices(nil, nil, 0, 100); len(got) != 0 {
		t.Errorf("空数据应返回空: %v", got)
	}
}

// TestDecimateIgnoresNaN NaN 不应被当作 min/max。
func TestDecimateIgnoresNaN(t *testing.T) {
	cols := map[string][]float64{"A": {math.NaN(), 5, math.NaN(), 1, math.NaN()}}
	got := decimateIndices(cols, []string{"A"}, 5, 3)
	// min=1(idx3), max=5(idx1)，加上均匀点，不应把 NaN 的 idx0/2/4 当极值
	for _, i := range got {
		if math.IsNaN(cols["A"][i]) {
			// 均匀补足可能选到 NaN 点，这是允许的；只要求 min/max 点在内
		}
	}
	hasMin, hasMax := false, false
	for _, i := range got {
		if i == 3 {
			hasMin = true
		}
		if i == 1 {
			hasMax = true
		}
	}
	if !hasMin || !hasMax {
		t.Errorf("min/max 未保留: min=%v max=%v picked=%v", hasMin, hasMax, got)
	}
}
