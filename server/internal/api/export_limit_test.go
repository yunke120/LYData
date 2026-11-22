package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestExportRowLimits 验证导出行数护栏：超限时返回 400 且给出明确提示。
func TestExportRowLimits(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	// 临时把阈值调小到 10，fixture 有 200 帧必然超限
	oldX, oldC := xlsxMaxRows, csvMaxRows
	xlsxMaxRows, csvMaxRows = 10, 10
	defer func() { xlsxMaxRows, csvMaxRows = oldX, oldC }()

	for _, path := range []string{
		"/api/export/series.xlsx?codes=ZDN118",
		"/api/export/series.csv?codes=ZDN118",
	} {
		code, body := get(t, h, path)
		if code != http.StatusBadRequest {
			t.Errorf("%s → %d，期望 400；body=%v", path, code, body)
		}
		msg, _ := body["error"].(string)
		if !strings.Contains(msg, "超出") || !strings.Contains(msg, "缩小时间范围") {
			t.Errorf("%s 错误提示不明确: %q", path, msg)
		}
		t.Logf("%s → %d: %s", path, code, msg)
	}
}

// TestExportRowLimitAllowed 验证未超限时正常导出。
func TestExportRowLimitAllowed(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	// 阈值调大到 fixture 帧数以上
	oldX := xlsxMaxRows
	xlsxMaxRows = 1000000
	defer func() { xlsxMaxRows = oldX }()

	req := httptest.NewRequest(http.MethodGet, "/api/export/series.xlsx?codes=ZDN118&maxPoints=50", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("未超限应 200，实际 %d: %s", rec.Code, firstN(rec.Body.String(), 120))
	}
}
