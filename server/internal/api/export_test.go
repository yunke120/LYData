package api

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// getCSV 取一个 CSV 响应，返回状态码、头部与解析后的行。
func getCSV(t *testing.T, h http.Handler, path string) (int, http.Header, [][]string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	raw := rec.Body.String()
	if rec.Code != http.StatusOK {
		return rec.Code, rec.Header(), nil, raw
	}
	// CSV 前 3 字节可能是 BOM，先剥掉再交给 csv.Reader
	body := strings.TrimPrefix(raw, "\ufeff")
	r := csv.NewReader(strings.NewReader(body))
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatalf("%s 的 CSV 解析失败: %v（前 200 字节：%q）", path, err, firstN(body, 200))
	}
	return rec.Code, rec.Header(), rows, body
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func TestFrameCSVShape(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	code, hdr, rows, _ := getCSV(t, srv.Handler(), "/api/export/frame.csv?index=0")
	if code != http.StatusOK {
		t.Fatalf("状态码 %d", code)
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := hdr.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("Content-Disposition = %q", cd)
	}

	wantHeader := []string{"参数代号", "参数名称", "取值", "单位", "处理公式"}
	if len(rows) == 0 {
		t.Fatal("CSV 为空")
	}
	if strings.Join(rows[0], "|") != strings.Join(wantHeader, "|") {
		t.Errorf("表头 = %v，期望 %v", rows[0], wantHeader)
	}
	// 表头 + 284 个参数
	if len(rows) != 1+284 {
		t.Errorf("行数 = %d，期望 %d", len(rows), 1+284)
	}
	// 每行 5 列
	for i, r := range rows[1:] {
		if len(r) != 5 {
			t.Fatalf("第 %d 行列数 = %d: %v", i+1, len(r), r)
		}
	}
}

func TestFrameCSVNamesAndUnits(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	_, _, rows, _ := getCSV(t, srv.Handler(), "/api/export/frame.csv?index=0")

	byCode := map[string][]string{}
	for _, r := range rows[1:] {
		byCode[r[0]] = r
	}

	checks := []struct {
		code, name, unit, fn string
	}{
		{"ZDN118", "单体电压1", "V", "Func0010"},
		{"ZDN013", "充放电模块1温度", "℃", "Func0015"},
		{"ZDN140", "充放电状态标识", "", "Func0001"},
	}
	for _, c := range checks {
		r, ok := byCode[c.code]
		if !ok {
			t.Errorf("缺少 %s", c.code)
			continue
		}
		if r[1] != c.name {
			t.Errorf("%s 名称 = %q，期望 %q", c.code, r[1], c.name)
		}
		if r[3] != c.unit {
			t.Errorf("%s 单位 = %q，期望 %q", c.code, r[3], c.unit)
		}
		if r[4] != c.fn {
			t.Errorf("%s 公式 = %q，期望 %q", c.code, r[4], c.fn)
		}
	}
}

func TestFrameCSVByTime(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	// 取首帧自己的时间（NearestIndex 一定能命中），不写死日期
	_, detail := get(t, srv.Handler(), "/api/frame?index=0")
	timeStr, _ := detail["time"].(string)
	if timeStr == "" {
		t.Skip("取不到首帧时间")
	}
	code, _, rows, _ := getCSV(t, srv.Handler(),
		"/api/export/frame.csv?time="+url.QueryEscape(timeStr))
	if code != http.StatusOK {
		t.Fatalf("状态码 %d", code)
	}
	if len(rows) != 1+284 {
		t.Errorf("行数 = %d", len(rows))
	}
}

func TestFrameCSVErrors(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	for _, path := range []string{
		"/api/export/frame.csv",
		"/api/export/frame.csv?index=abc",
		"/api/export/frame.csv?index=999999999",
		"/api/export/frame.csv?time=garbage",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Errorf("%s 应报错，却返回 200", path)
		}
		if !strings.Contains(rec.Body.String(), "error") {
			t.Errorf("%s 应返回 JSON 错误，实际 %q", path, firstN(rec.Body.String(), 120))
		}
	}
}

func TestSeriesCSVShape(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	// 不指定时间：用 fixture 全部 300 帧，避免写死时间点
	path := "/api/export/series.csv?codes=ZDN118,ZDN013"
	code, hdr, rows, _ := getCSV(t, srv.Handler(), path)
	if code != http.StatusOK {
		t.Fatalf("状态码 %d", code)
	}
	if cd := hdr.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if len(rows) < 2 {
		t.Fatalf("行数 = %d", len(rows))
	}

	// 表头：时间, 帧序号, 两个参数（带中文名与单位）
	want := []string{
		"时间", "帧序号",
		"ZDN118 单体电压1(V)",
		"ZDN013 充放电模块1温度(℃)",
	}
	if strings.Join(rows[0], "|") != strings.Join(want, "|") {
		t.Errorf("表头 = %v\n期望 %v", rows[0], want)
	}
	// 每行 4 列
	for i, r := range rows {
		if len(r) != 4 {
			t.Fatalf("第 %d 行列数 = %d: %v", i, len(r), r)
		}
	}
	// 首行时间应形如 YYYY-MM-DD HH:MM:SS.mmm（不依赖具体日期）
	if len(rows[1][0]) < 23 || rows[1][0][4] != '-' || rows[1][0][7] != '-' {
		t.Errorf("首行时间 = %q", rows[1][0])
	}
}

func TestSeriesCSVDashIfEmptyUnit(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	// ZDN140 单位是空，表头不应出现 "()"
	_, _, rows, _ := getCSV(t, srv.Handler(), "/api/export/series.csv?codes=ZDN140")
	if len(rows) == 0 {
		t.Fatal("无数据")
	}
	if strings.Contains(rows[0][2], "()") {
		t.Errorf("空单位不应渲染成括号: %q", rows[0][2])
	}
	if !strings.HasPrefix(rows[0][2], "ZDN140") {
		t.Errorf("表头 = %q", rows[0][2])
	}
}

func TestSeriesCSVEmptyRange(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, _, rows, _ := getCSV(t, srv.Handler(),
		"/api/export/series.csv?codes=ZDN118&from=2099-01-01&to=2099-01-02")
	if code != http.StatusOK {
		t.Fatalf("状态码 %d", code)
	}
	if len(rows) != 1 {
		t.Errorf("空区间应只有表头，实际 %d 行", len(rows))
	}
}

func TestSeriesCSVErrors(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()
	for _, path := range []string{
		"/api/export/series.csv",
		"/api/export/series.csv?codes=",
		"/api/export/series.csv?codes=NOPE",
		"/api/export/series.csv?codes=ZDN118&from=garbage",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s 应 400，得到 %d", path, rec.Code)
		}
	}
}

func TestCSVBOM(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	// 直接看原始字节，确认 BOM 存在（Excel 打开中文才不乱码）
	req := httptest.NewRequest(http.MethodGet, "/api/export/frame.csv?index=0", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	b := rec.Body.Bytes()
	if len(b) < 3 || b[0] != 0xEF || b[1] != 0xBB || b[2] != 0xBF {
		t.Errorf("缺少 UTF-8 BOM，前 3 字节 = %v", b[:min(3, len(b))])
	}
}

func TestCSVFilenameEncoding(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	_, hdr, _, _ := getCSV(t, srv.Handler(), "/api/export/frame.csv?index=0")
	cd := hdr.Get("Content-Disposition")
	// 必须同时给 filename 与 filename*，后者按 RFC 5987 百分号编码
	if !strings.Contains(cd, `filename="`) {
		t.Errorf("缺少 filename: %q", cd)
	}
	if !strings.Contains(cd, "filename*=UTF-8''") {
		t.Errorf("缺少 filename*: %q", cd)
	}
	if strings.Contains(cd, "℃") {
		t.Errorf("头部不应出现未编码的非 ASCII: %q", cd)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
