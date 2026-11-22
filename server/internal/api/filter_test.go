package api

import (
	"net/http"
	"strconv"
	"testing"
)

// TestSeriesFilter 验证条件过滤：只保留满足条件的帧。
func TestSeriesFilter(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	// 查一个已知参数的全量，拿到它的范围
	_, all := get(t, h, "/api/series?codes=ZDN118&maxPoints=0")
	allStat := all["stats"].(map[string]interface{})["ZDN118"].(map[string]interface{})
	lo := allStat["min"].(float64)
	hi := allStat["max"].(float64)
	if lo >= hi {
		t.Skip("fixture 中该参数无变化，无法测过滤")
	}
	mid := (lo + hi) / 2

	// 过滤：只保留 ZDN118 >= mid 的帧
	path := "/api/series?codes=ZDN118&maxPoints=0&filters=ZDN118:" + strconv.FormatFloat(mid, 'f', 6, 64) + ":"
	code, body := get(t, h, path)
	if code != http.StatusOK {
		t.Fatalf("状态码 %d: %v", code, body["error"])
	}
	filtered := body["filteredOut"].(float64)
	if filtered <= 0 {
		t.Error("应过滤掉一部分帧")
	}
	stat := body["stats"].(map[string]interface{})["ZDN118"].(map[string]interface{})
	newMin := stat["min"].(float64)
	if newMin < mid-1e-6 {
		t.Errorf("过滤后 min=%v，应 >= %v", newMin, mid)
	}
	newCount := int(stat["count"].(float64))
	allCount := int(allStat["count"].(float64))
	if newCount >= allCount {
		t.Errorf("过滤后有效数 %d 未小于全量 %d", newCount, allCount)
	}
	t.Logf("过滤阈值 %.3f：全量 %d 帧 → 保留 %d 帧，过滤掉 %v 帧，新 min=%.3f",
		mid, allCount, newCount, filtered, newMin)
}

// TestSeriesFilterMultiple 多条件 AND。
func TestSeriesFilterMultiple(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	// 两个参数各设一个不可能同时满足的条件 → 全部被过滤
	path := "/api/series?codes=ZDN118&maxPoints=0&filters=ZDN118:99999:,ZDN129:99999:"
	code, body := get(t, h, path)
	if code != http.StatusOK {
		t.Fatalf("状态码 %d", code)
	}
	stat := body["stats"].(map[string]interface{})["ZDN118"].(map[string]interface{})
	if stat["count"].(float64) != 0 {
		t.Errorf("不可能条件应过滤掉所有帧，实际 count=%v", stat["count"])
	}
	t.Logf("多条件 AND：count=0，filteredOut=%v", body["filteredOut"])
}

// TestSeriesFilterErrors 非法过滤参数。
func TestSeriesFilterErrors(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()
	for _, p := range []string{
		"/api/series?codes=ZDN118&filters=badformat",
		"/api/series?codes=ZDN118&filters=NOPE:0:5",
		"/api/series?codes=ZDN118&filters=ZDN118:abc:5",
		"/api/export/series.xlsx?codes=ZDN118&filters=NOPE:0:5",
	} {
		code, _ := get(t, h, p)
		if code != http.StatusBadRequest {
			t.Errorf("%s → %d，期望 400", p, code)
		}
	}
}


