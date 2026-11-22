package api

import "math"

// decimateIndices 选出去重有序的抽稀下标（区间相对）。
//
// 目标：
//  1. 保尖峰：每列的全局 min/max 一定保留（单帧过冲/掉零是电池测试最关心的）
//  2. 总预算：不管选了几列，总点数约 maxPoints，不会 8 列膨胀到 8×maxPoints
//  3. 形状：尖峰之外的点按时间均匀补足，保证曲线整体形状
//
// 返回的第一个/最后一个下标总是 0 与 total-1（端点对齐）。
func decimateIndices(cols map[string][]float64, codes []string, total, maxPoints int) []int {
	if total <= 0 {
		return nil
	}
	if maxPoints <= 0 || total <= maxPoints {
		out := make([]int, total)
		for i := range out {
			out[i] = i
		}
		return out
	}

	chosen := make(map[int]bool, maxPoints*2)
	// 1) 每列的 min/max 点（尖峰必留）
	for _, code := range codes {
		col := cols[code]
		minI, maxI := -1, -1
		minV, maxV := math.NaN(), math.NaN()
		for i, v := range col {
			if math.IsNaN(v) {
				continue
			}
			if minI < 0 || v < minV {
				minV, minI = v, i
			}
			if maxI < 0 || v > maxV {
				maxV, maxI = v, i
			}
		}
		if minI >= 0 {
			chosen[minI] = true
		}
		if maxI >= 0 {
			chosen[maxI] = true
		}
	}

	// 2) 均匀补足到约 maxPoints
	need := maxPoints - len(chosen)
	if need > 0 {
		stride := float64(total) / float64(need+1)
		for k := 1; k <= need && k < total; k++ {
			i := int(float64(k) * stride)
			if i >= 0 && i < total {
				chosen[i] = true
			}
		}
	}

	// 3) 端点必取
	chosen[0] = true
	chosen[total-1] = true

	out := make([]int, 0, len(chosen))
	for i := 0; i < total; i++ {
		if chosen[i] {
			out = append(out, i)
		}
	}
	return out
}
