package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// TestSeriesXLSXShape 验证 xlsx 有两张表、表头与数据正确。
func TestSeriesXLSXShape(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	req := httptest.NewRequest(http.MethodGet,
		"/api/export/series.xlsx?codes=ZDN118,ZDN013", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d: %s", rec.Code, firstN(rec.Body.String(), 200))
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "spreadsheetml") {
		t.Errorf("Content-Type = %q", ct)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.Contains(cd, "attachment") || !strings.Contains(cd, "filename*=") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("PK")) {
		t.Error("不是 zip/xlsx 文件")
	}

	f, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("打开 xlsx 失败: %v", err)
	}
	defer f.Close()

	names := f.GetSheetList()
	if len(names) != 2 || names[0] != "解析数据" || names[1] != "原始帧" {
		t.Errorf("工作表 = %v，期望 [解析数据 原始帧]", names)
	}

	// Sheet1 表头
	all1, err := f.GetRows("解析数据")
	if err != nil {
		t.Fatal(err)
	}
	header1 := all1[0]
	want1 := []string{"时间", "帧序号", "ZDN118 单体电压1(V)", "ZDN013 充放电模块1温度(℃)"}
	if strings.Join(header1, "|") != strings.Join(want1, "|") {
		t.Errorf("Sheet1 表头 = %v\n期望 %v", header1, want1)
	}

	// Sheet2 表头
	all2, err := f.GetRows("原始帧")
	if err != nil {
		t.Fatal(err)
	}
	header2 := all2[0]
	want2 := []string{"帧序号", "时间", "rowid", "原始帧(hex)"}
	if strings.Join(header2, "|") != strings.Join(want2, "|") {
		t.Errorf("Sheet2 表头 = %v\n期望 %v", header2, want2)
	}

	// 行数应与 /api/meta 的帧数一致（产品隔离后 fixture 里 598 帧被过滤）
	_, meta := get(t, srv.Handler(), "/api/meta")
	wantRows := int(meta["frameCount"].(float64)) + 1
	if len(all1) != wantRows {
		t.Errorf("Sheet1 行数 = %d，期望 %d", len(all1), wantRows)
	}
	rows2, err := f.GetRows("原始帧")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows2) != wantRows {
		t.Errorf("Sheet2 行数 = %d，期望 %d", len(rows2), wantRows)
	}

	// 原始帧 hex 长度应为 896
	if len(rows2) > 1 {
		if got := len(rows2[1][3]); got != 896 {
			t.Errorf("原始帧 hex 长度 = %d，期望 896", got)
		}
		if !strings.HasPrefix(rows2[1][3], "083") {
			t.Errorf("原始帧前缀 = %q", firstN(rows2[1][3], 10))
		}
	}
}

// TestSeriesXLSXSampled 验证 maxPoints 抽稀时两张表行数一致。
func TestSeriesXLSXSampled(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	req := httptest.NewRequest(http.MethodGet,
		"/api/export/series.xlsx?codes=ZDN118&maxPoints=20", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 %d", rec.Code)
	}
	f, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	rows1, _ := f.GetRows("解析数据")
	rows2, _ := f.GetRows("原始帧")
	if len(rows1) != len(rows2) {
		t.Errorf("两表行数不一致: %d vs %d", len(rows1), len(rows2))
	}
	if len(rows1) > 30 {
		t.Errorf("抽稀后行数 = %d，期望约 21", len(rows1))
	}
}

// TestSeriesXLSXErrors 验证参数错误。
func TestSeriesXLSXErrors(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	for _, path := range []string{
		"/api/export/series.xlsx",
		"/api/export/series.xlsx?codes=NOPE",
		"/api/export/series.xlsx?codes=ZDN118&from=garbage",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s 应 400，得到 %d", path, rec.Code)
		}
	}
}
