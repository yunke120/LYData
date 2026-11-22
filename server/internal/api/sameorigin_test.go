package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestSameOriginGuard 验证写端点的同源校验：
// 恶意 Origin/Referer 应 403，无 Origin/curl 放行，同源放行。
func TestSameOriginGuard(t *testing.T) {
	srv, closer := newTestServer(t)
	defer closer()
	h := srv.Handler()

	cases := []struct {
		name    string
		path    string
		method  string
		headers map[string]string
		want    int
	}{
		{"恶意 Origin 删帧", "/api/frame/delete?index=0", http.MethodPost,
			map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{"恶意 Referer 删帧", "/api/frame/delete?index=0", http.MethodPost,
			map[string]string{"Referer": "http://evil.example/x"}, http.StatusForbidden},
		{"无 Origin 删帧（curl）", "/api/frame/delete?index=0", http.MethodPost, nil, http.StatusOK},
		{"同源 Origin 删帧", "/api/frame/delete?index=0", http.MethodPost,
			map[string]string{"Origin": "http://example.com"}, http.StatusOK},
		{"恶意 Origin reload", "/api/reload", http.MethodGet,
			map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{"无 Origin reload", "/api/reload", http.MethodGet, nil, http.StatusOK},
		{"读端点不受限", "/api/meta", http.MethodGet,
			map[string]string{"Origin": "http://evil.example"}, http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// 同源用例要匹配 httptest 的默认 Host = example.com
			req := httptest.NewRequest(c.method, c.path, nil)
			for k, v := range c.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("状态码 = %d，期望 %d；body=%s", rec.Code, c.want, firstN(rec.Body.String(), 120))
			}
		})
	}
}

func TestSameHost(t *testing.T) {
	cases := []struct {
		raw, host string
		want      bool
	}{
		{"http://example.com", "example.com", true},
		{"https://example.com/path", "example.com", true},
		{"http://EXAMPLE.com:8770", "example.com:8770", true},
		{"http://evil.com", "example.com", false},
		{"not a url", "example.com", false},
		{"http://example.com.evil.com", "example.com", false},
	}
	for _, c := range cases {
		if got := sameHost(c.raw, c.host); got != c.want {
			t.Errorf("sameHost(%q,%q)=%v，期望 %v", c.raw, c.host, got, c.want)
		}
	}
}
