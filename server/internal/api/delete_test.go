package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"lydata/server/internal/params"
	"lydata/server/internal/store"
	"lydata/server/internal/testutil"
)

// newTempDBServer 用临时副本开一个测试库，避免删除测试污染 fixture.db。
func newTempDBServer(t *testing.T) (*Server, func()) {
	t.Helper()
	src := testutil.FixtureDB(t)
	dir := t.TempDir()
	dst := filepath.Join(dir, "test.db")
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	in.Close()
	out.Close()

	set, err := params.Load(testutil.SheetPath(t), "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenDB(store.DBOptions{Path: dst, ParamSet: set})
	if err != nil {
		t.Fatal(err)
	}
	return &Server{Store: st, ParamSet: set, MaxPoints: 800}, func() { st.Close() }
}

func TestDeleteFrame(t *testing.T) {
	srv, closer := newTempDBServer(t)
	defer closer()
	h := srv.Handler()

	before := srv.Store.FrameCount()
	if before <= 1 {
		t.Skip("fixture 帧数不足")
	}
	// 取第 1 帧的时间，删后用同一时间查应命中原第 2 帧
	_, d0 := get(t, h, "/api/frame?index=1")
	t0, _ := d0["time"].(string)

	// GET 删除接口应 405
	req := httptest.NewRequest(http.MethodGet, "/api/frame/delete?index=1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 删除应 405，实际 %d", rec.Code)
	}

	// POST 删除
	req = httptest.NewRequest(http.MethodPost, "/api/frame/delete?index=1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("删除失败：%d %s", rec.Code, firstN(rec.Body.String(), 200))
	}
	after := srv.Store.FrameCount()
	if after != before-1 {
		t.Errorf("帧数 %d → %d，期望 -1", before, after)
	}

	// 质量统计总数也应减一
	_, meta := get(t, srv.Handler(), "/api/meta")
	q := meta["quality"].(map[string]interface{})
	if int(q["total"].(float64)) != after {
		t.Errorf("quality.total=%v，与帧数 %d 不一致", q["total"], after)
	}

	// 删除后按原时间查，应命中前移过来的帧（仍能找到）
	_, byTime := get(t, h, "/api/frame?time="+url.QueryEscape(t0))
	if byTime["index"] == nil {
		t.Error("删除后按时间查询失败")
	}

	// 库里该 rowid 应真的不存在了：用 /api/frame 取末帧不应 panic
	_, last := get(t, h, "/api/frame?index="+itoa(after-1))
	if last["index"] == nil {
		t.Error("删除后末帧查询失败")
	}
	t.Logf("删除成功：%d → %d 帧，质量 total=%v", before, after, q["total"])
}

func TestDeleteFrameErrors(t *testing.T) {
	srv, closer := newTempDBServer(t)
	defer closer()
	h := srv.Handler()
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/api/frame/delete", http.StatusBadRequest},             // 缺 index
		{"/api/frame/delete?index=abc", http.StatusBadRequest},   // 非法
		{"/api/frame/delete?index=-1", http.StatusBadRequest},    // 负数
		{"/api/frame/delete?index=99999999", http.StatusInternalServerError}, // 越界
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Errorf("%s → %d，期望 %d", tc.path, rec.Code, tc.code)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
