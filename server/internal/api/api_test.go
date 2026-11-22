package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lydata/server/internal/params"
	"lydata/server/internal/store"
	"lydata/server/internal/testutil"
)

func newTestServer(t *testing.T) (*Server, func()) {
	t.Helper()
	set, err := params.Load(testutil.SheetPath(t), "")
	if err != nil {
		t.Fatal(err)
	}
	// 用小 fixture（200 帧）而不是 14 GB 现场库，测试才能秒级跑完
	st, err := store.OpenDB(store.DBOptions{
		Path:     testutil.FixtureDB(t),
		ParamSet: set,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Store: st, ParamSet: set, MaxPoints: 800}
	return srv, func() { st.Close() }
}

func get(t *testing.T, h http.Handler, path string) (int, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body map[string]interface{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s 返回非法 JSON: %v", path, err)
		}
	}
	return rec.Code, body
}

func TestHealth(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, body := get(t, srv.Handler(), "/api/health")
	if code != 200 || body["ok"] != true {
		t.Fatalf("health = %d %v", code, body)
	}
}

func TestMeta(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, body := get(t, srv.Handler(), "/api/meta")
	if code != 200 {
		t.Fatalf("状态码 %d", code)
	}
	ps, _ := body["params"].([]interface{})
	if len(ps) != 284 {
		t.Errorf("参数数 = %d", len(ps))
	}
	if body["frameCount"].(float64) <= 0 {
		t.Error("帧数为 0")
	}
	tr, ok := body["timeRange"].(map[string]interface{})
	if !ok || tr["minMs"].(float64) <= 0 {
		t.Error("缺少时间范围")
	}
}

func TestSeriesBasic(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, body := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=500")
	if code != 200 {
		t.Fatalf("状态码 %d: %v", code, body)
	}
	times, _ := body["times"].([]interface{})
	timeMs, _ := body["timeMs"].([]interface{})
	if len(times) == 0 || len(times) != len(timeMs) {
		t.Fatalf("times=%d timeMs=%d", len(times), len(timeMs))
	}
	if int(body["returned"].(float64)) != len(times) {
		t.Errorf("returned=%v 与 times 长度 %d 不一致", body["returned"], len(times))
	}
	if body["total"].(float64) < float64(len(times)) {
		t.Error("total 小于 returned")
	}
	series, ok := body["series"].(map[string]interface{})
	if !ok {
		t.Fatal("缺少 series")
	}
	vals, ok := series["ZDN118"].([]interface{})
	if !ok {
		t.Fatal("缺少 ZDN118 序列")
	}
	if len(vals) != len(times) {
		t.Errorf("序列长度 %d != 时间长度 %d", len(vals), len(times))
	}
	// 至少有一个非空点
	nonNull := 0
	for _, v := range vals {
		if v != nil {
			nonNull++
		}
	}
	if nonNull == 0 {
		t.Error("全部为 null")
	}
	// 填充值 62.84 不应出现
	for _, v := range vals {
		if f, ok := v.(float64); ok && f > 10 {
			t.Errorf("出现疑似填充值 %v", f)
			break
		}
	}
}

func TestSeriesMulti(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, body := get(t, srv.Handler(), "/api/series?codes=ZDN118,ZDN129,ZDN004&maxPoints=100")
	if code != 200 {
		t.Fatalf("状态码 %d", code)
	}
	series := body["series"].(map[string]interface{})
	for _, c := range []string{"ZDN118", "ZDN129", "ZDN004"} {
		if _, ok := series[c]; !ok {
			t.Errorf("缺少序列 %s", c)
		}
	}
	stats := body["stats"].(map[string]interface{})
	if _, ok := stats["ZDN118"]; !ok {
		t.Error("缺少 stats")
	}
}

func TestSeriesValidation(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	for _, path := range []string{
		"/api/series",
		"/api/series?codes=",
		"/api/series?codes=NOT_EXIST",
		"/api/series?codes=ZDN118&from=garbage",
	} {
		if code, _ := get(t, h, path); code != http.StatusBadRequest {
			t.Errorf("%s 应返回 400，得到 %d", path, code)
		}
	}
}

func TestSeriesEmptyRange(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	// 远在未来，没有帧
	code, body := get(t, srv.Handler(), "/api/series?codes=ZDN118&from=2099-01-01&to=2099-01-02")
	if code != 200 {
		t.Fatalf("状态码 %d: %v", code, body)
	}
	times, _ := body["times"].([]interface{})
	if len(times) != 0 {
		t.Errorf("应为空，得到 %d 点", len(times))
	}
}

func TestSeriesRawMode(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	// 不指定时间，用整个 fixture 的 300 帧：auto 会抽稀到 maxPoints，
	// raw 逐帧返回。fixture 只有 300 帧，所以 maxPoints 设得小一些。
	_, a := get(t, srv.Handler(), "/api/series?codes=ZDN118&maxPoints=20&mode=auto")
	_, b := get(t, srv.Handler(), "/api/series?codes=ZDN118&mode=raw")
	if b["step"].(float64) != 1 {
		t.Errorf("raw 模式 step = %v，期望 1", b["step"])
	}
	if a["step"].(float64) <= 1 {
		t.Errorf("auto 模式应抽稀，step = %v", a["step"])
	}
}

func TestFrameEndpoint(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	code, body := get(t, h, "/api/frame?index=0")
	if code != 200 {
		t.Fatalf("状态码 %d: %v", code, body)
	}
	vals, ok := body["values"].(map[string]interface{})
	if !ok || len(vals) != 284 {
		t.Errorf("字段数 = %d", len(vals))
	}
	if len(body["rawFrame"].(string)) != params.FrameHexLen {
		t.Error("原始帧长度不对")
	}
	for _, k := range []string{"index", "file", "time", "offset", "seq"} {
		if _, ok := body[k]; !ok {
			t.Errorf("缺少字段 %s", k)
		}
	}

	// 按时间查：用第 0 帧自己的时间（NearestIndex 会找到它）
	t0, ok := body["time"].(string)
	if !ok || t0 == "" {
		t.Fatal("取不到首帧时间")
	}
	_, byTime := get(t, h, "/api/frame?time="+url.QueryEscape(t0))
	if byTime["index"] == nil {
		t.Error("按时间查询失败")
	}

	// 缺参数
	if code, _ := get(t, h, "/api/frame"); code != http.StatusBadRequest {
		t.Errorf("缺参数应 400，得到 %d", code)
	}
	// 越界
	if code, _ := get(t, h, "/api/frame?index=999999999"); code != http.StatusNotFound {
		t.Errorf("越界应 404，得到 %d", code)
	}
	// 非法 index
	if code, _ := get(t, h, "/api/frame?index=abc"); code != http.StatusBadRequest {
		t.Errorf("非法 index 应 400，得到 %d", code)
	}
}

func TestTableEndpoint(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, body := get(t, srv.Handler(), "/api/table?codes=ZDN118&limit=5&offset=0")
	if code != 200 {
		t.Fatalf("状态码 %d: %v", code, body)
	}
	rows, _ := body["rows"].([]interface{})
	if len(rows) != 5 {
		t.Errorf("行数 = %d，期望 5", len(rows))
	}
	first := rows[0].(map[string]interface{})
	if _, ok := first["time"]; !ok {
		t.Error("缺少 time 列")
	}
	if _, ok := first["ZDN118"]; !ok {
		t.Error("缺少参数列")
	}
}

func TestStatsEndpoint(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	code, body := get(t, srv.Handler(), "/api/stats")
	if code != 200 {
		t.Fatalf("状态码 %d", code)
	}
	if body["frames"].(float64) <= 0 {
		t.Error("frames 为 0")
	}
	files, _ := body["files"].([]interface{})
	if len(files) == 0 {
		t.Error("files 为空")
	}
}

func TestReloadEndpoint(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	req := httptest.NewRequest(http.MethodPost, "/api/reload", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("状态码 %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ok"] != true || body["frames"].(float64) <= 0 {
		t.Errorf("重扫结果异常: %v", body)
	}
}

func TestCORS(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	req := httptest.NewRequest(http.MethodOptions, "/api/meta", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("OPTIONS 状态码 = %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("缺少 CORS 头")
	}
}

func TestStaticFallbackWithoutFrontend(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	srv.WebFS = os.DirFS(t.TempDir()) // 空目录，没有 index.html
	code, _ := get(t, srv.Handler(), "/")
	if code != http.StatusNotFound {
		t.Errorf("缺前端时应 404，得到 %d", code)
	}
}

func TestStaticServesIndexAndAssets(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"),
		[]byte("<!doctype html><title>ok</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	jsPath := filepath.Join(dir, "assets", "app.js")
	if err := os.WriteFile(jsPath, []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.WebFS = os.DirFS(dir)
	h := srv.Handler()

	// 首页
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>ok</title>") {
		t.Errorf("首页 = %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("首页 Content-Type = %q", rec.Header().Get("Content-Type"))
	}

	// 静态资源 + 长缓存头
	req = httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Errorf("资源 = %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("资源 Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}

	// SPA 路由回落
	req = httptest.NewRequest(http.MethodGet, "/some/deep/route", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>ok</title>") {
		t.Errorf("SPA 回落 = %d", rec.Code)
	}
}

func TestErrorShape(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	_, body := get(t, srv.Handler(), "/api/series?codes=NOPE")
	msg, ok := body["error"].(string)
	if !ok || !strings.Contains(msg, "NOPE") {
		t.Errorf("错误信息应包含参数名: %v", body)
	}
	if body["code"].(float64) != 400 {
		t.Errorf("code 字段 = %v", body["code"])
	}
}
