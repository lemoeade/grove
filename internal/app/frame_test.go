package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestEndFrameCap 验证自重排 AfterFrame 回调在单帧内有轮次上限，不会卡死主线程。
func TestEndFrameCap(t *testing.T) {
	a := Blank()
	runs := 0
	var self func()
	self = func() {
		runs++
		a.AfterFrame(self)
	}
	a.AfterFrame(self)
	redraw := a.EndFrame()
	if !redraw || runs != maxAfterRounds {
		t.Fatalf("EndFrame 轮次上限：redraw=%v runs=%d，期望 true / %d", redraw, runs, maxAfterRounds)
	}
	a.W.after = nil
}

// TestSwitchClearsAfterFrame 验证切换工作区时清空旧工作区排下的 AfterFrame 回调。
func TestSwitchClearsAfterFrame(t *testing.T) {
	_, ws1 := testutil.TempRepo(t)
	r2 := testutil.NewRepo(t, "ws2")
	r2.Write("b.txt", "hello\n")
	r2.Commit("init")
	ws2 := testutil.Workspace(t, r2.Root)

	a, _ := newTestApp(t, ws1)
	t.Cleanup(a.Close)

	ran := false
	a.AfterFrame(func() { ran = true })
	a.Space().switchTo(wsTarget{path: ws2, roots: []string{r2.Root}})
	if len(a.W.after) != 0 {
		t.Fatalf("switchTo 后仍有旧 AfterFrame：%d", len(a.W.after))
	}
	a.EndFrame()
	if ran {
		t.Fatal("旧工作区的 AfterFrame 不应在新工作区里执行")
	}
}
