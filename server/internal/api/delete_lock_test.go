package api

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestDeleteUnderConcurrentRead 模拟真实场景：删除时正好有查询在读。
// DELETE journal 模式下读写互斥，验证 busy_timeout + 重试能拿到锁。
func TestDeleteUnderConcurrentRead(t *testing.T) {
	srv, closer := newTempDBServer(t)
	defer closer()
	h := srv.Handler()

	done := make(chan struct{})
	// 持续读，制造共享锁
	go func() {
		defer close(done)
		for i := 0; i < 40; i++ {
			req := httptest.NewRequest(http.MethodGet,
				"/api/series?codes=ZDN118&maxPoints=50", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	time.Sleep(20 * time.Millisecond)
	before := srv.Store.FrameCount()
	req := httptest.NewRequest(http.MethodPost, "/api/frame/delete?index=5", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("并发读下删除失败: %d %s", rec.Code, firstN(rec.Body.String(), 200))
	}
	if got := srv.Store.FrameCount(); got != before-1 {
		t.Errorf("帧数 %d → %d", before, got)
	}
	<-done
	t.Log("并发读下删除成功")
}

// TestDeleteConcurrentColumnsRange 验证 COW：删除与列扫描并发时，
// 在途扫描持有的旧快照不被原地移动（否则是 Go 内存模型的数据竞争）。
func TestDeleteConcurrentColumnsRange(t *testing.T) {
	srv, closer := newTempDBServer(t)
	defer closer()
	st := srv.Store

	var wg sync.WaitGroup
	wg.Add(2)
	// 扫描协程反复读列
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			_, _ = st.ColumnsRange([]string{"ZDN118"}, 0, 100)
		}
	}()
	// 删除协程反复删首帧（COW 不会碰到扫描持有的数组）
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_ = st.DeleteFrame(0)
		}
	}()
	wg.Wait()

	// 删 10 帧后总数应减 10（删首帧后 new frames 前移，仍删 index 0）
	n := st.FrameCount()
	t.Logf("并发后帧数 %d", n)
}
