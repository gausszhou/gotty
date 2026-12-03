package session

import (
	"sync"
	"testing"
)

// 重命名与状态轮询是两条独立请求路径:title 的读写必须都在 s.mu 下,
// 否则 -race 直接报(修复前 SetTitle/StateDescription 都是裸字段访问)。
func TestTitleConcurrentAccess(t *testing.T) {
	sess, _ := newMirrorSession(t, &fakeMirror{})

	const iterations = 2000
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			sess.SetTitle("session title")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			_ = sess.StateDescription()
			_ = sess.Title()
		}
	}()
	wg.Wait()

	if got := sess.Title(); got != "session title" {
		t.Fatalf("Title() = %q, want the last written value", got)
	}
}
