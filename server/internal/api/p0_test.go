package api

import (
	"math"
	"net/http"
	"testing"
)

// TestSeriesAlerts 验证越限统计带时间与值。
func TestSeriesAlerts(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	// ZDN118 范围 [0,4.5]，单体电压应在范围内；用 ZDN140（状态量）测越限
	// 直接用全区间查一个已知有范围的参数
	code, body := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=50")
	if code != http.StatusOK {
		t.Fatalf("状态码 %d", code)
	}
	stats, ok := body["stats"].(map[string]interface{})
	if !ok {
		t.Fatal("缺少 stats")
	}
	_ = stats

	alerts, ok := body["alerts"].(map[string]interface{})
	if !ok {
		t.Fatal("缺少 alerts")
	}
	al, ok := alerts["ZDN118"].(map[string]interface{})
	if !ok {
		t.Fatal("缺少 ZDN118 的 alerts")
	}
	if _, has := al["enabled"]; !has {
		t.Error("越限信息缺少 enabled")
	}
	if _, has := al["count"]; !has {
		t.Error("越限信息缺少 count")
	}
	if _, has := al["minMs"]; !has {
		t.Error("越限信息缺少 minMs（极值时间戳）")
	}
	if _, has := al["maxVal"]; !has {
		t.Error("越限信息缺少 maxVal（极值）")
	}
	t.Logf("ZDN118 越限：enabled=%v count=%v lo=%v hi=%v",
		al["enabled"], al["count"], al["lo"], al["hi"])
}

// TestSeriesValidOnly 验证仅有效帧开关影响返回。
func TestSeriesValidOnly(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	_, all := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=0")
	_, valid := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=0&validOnly=1")

	allStats := all["stats"].(map[string]interface{})["ZDN118"].(map[string]interface{})
	validStats := valid["stats"].(map[string]interface{})["ZDN118"].(map[string]interface{})
	allCount := int(allStats["count"].(float64))
	validCount := int(validStats["count"].(float64))
	if validCount > allCount {
		t.Errorf("仅有效帧 count=%d 反而大于全量 count=%d", validCount, allCount)
	}
	t.Logf("全量有效值 %d，仅有效帧后 %d（减少 %d）", allCount, validCount, allCount-validCount)
}

// TestSeriesPeaksMaxEqualsFull 验证抽稀后曲线上能看到全量 max。
func TestSeriesPeaksMaxEqualsFull(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	// 全量拉一遍，取 stats.max（全区间计算）
	_, full := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=0")
	fs := full["stats"].(map[string]interface{})["ZDN118"].(map[string]interface{})
	fullMax := fs["max"].(float64)

	// 抽稀到 20 点，曲线点里的最大应等于全量 max（保尖峰）
	_, s := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=20")
	series := s["series"].(map[string]interface{})["ZDN118"].([]interface{})
	curveMax := math.Inf(-1)
	for _, v := range series {
		if v == nil {
			continue
		}
		if x := v.(float64); x > curveMax {
			curveMax = x
		}
	}
	if math.Abs(curveMax-fullMax) > 1e-9 {
		t.Errorf("抽稀后曲线 max=%v，全量 max=%v（尖峰丢失）", curveMax, fullMax)
	}
	t.Logf("抽稀后曲线 max=%.3f == 全量 max=%.3f", curveMax, fullMax)
}

// TestMetaQuality 验证 /api/meta 返回质量概览与 DY 过滤计数。
func TestMetaQuality(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	_, meta := get(t, srv.Handler(), "/api/meta")
	q, ok := meta["quality"].(map[string]interface{})
	if !ok {
		t.Fatal("meta 缺少 quality")
	}
	for _, k := range []string{"total", "valid", "allZero", "padA5", "hexCorrupt", "timeInvalid", "filteredDY"} {
		if _, has := q[k]; !has {
			t.Errorf("quality 缺少字段 %s", k)
		}
	}
	stats := meta["stats"].(map[string]interface{})
	if stats["kind"] != "db" {
		t.Errorf("stats.kind = %v，期望 db", stats["kind"])
	}
	t.Logf("质量概览：total=%v valid=%v allZero=%v filteredDY=%v",
		q["total"], q["valid"], q["allZero"], q["filteredDY"])
}
