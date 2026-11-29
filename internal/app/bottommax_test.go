package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 最大化底栏：命令切 BottomMax、BottomH 不动；关底栏、打开文件、切组、进禅模式都还原；底栏关着时打开并最大化；不存进 state。
func TestBottomMax(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	a.W.Lay.BottomBar, a.W.Lay.BottomH = true, 333

	a.Exec("view.maximizeBottom")
	if !a.Ws.BottomMax || !a.Win().BottomMaxed() || a.W.Lay.BottomH != 333 {
		t.Fatalf("执行后应最大化、BottomH 不变: max=%v H=%v", a.Ws.BottomMax, a.W.Lay.BottomH)
	}
	if c := Find("view.maximizeBottom"); c == nil || !c.Checked(a) {
		t.Error("菜单里应打勾")
	}
	a.Exec("view.maximizeBottom")
	if a.Ws.BottomMax || a.W.Lay.BottomH != 333 {
		t.Fatalf("再执行应还原: max=%v H=%v", a.Ws.BottomMax, a.W.Lay.BottomH)
	}

	// 关底栏清掉
	a.Exec("view.maximizeBottom")
	a.Exec("view.bottom")
	if a.Ws.BottomMax || a.W.Lay.BottomBar {
		t.Fatal("关底栏应取消最大化")
	}
	// 底栏关着时执行：打开并直接最大化
	a.Exec("view.maximizeBottom")
	if !a.W.Lay.BottomBar || !a.Win().BottomMaxed() {
		t.Fatal("底栏关着时执行应打开并最大化")
	}

	// 打开文件后清掉
	a.Ed().OpenFile(r, "a.txt", true)
	if a.Ws.BottomMax {
		t.Fatal("打开文件后应还原")
	}
	// 切到已开着的标签也还原
	a.Ed().OpenFile(r, "README.md", true)
	a.Exec("view.maximizeBottom")
	a.Ed().SelectDoc(0)
	if a.Ws.BottomMax {
		t.Fatal("切标签后应还原")
	}
	// 问题面板关底栏也清掉
	a.Exec("view.maximizeBottom")
	a.W.BottomTab = BottomProblems
	a.Probs().ToggleProblems()
	if a.Ws.BottomMax || a.W.Lay.BottomBar {
		t.Fatal("⇧⌘M 关底栏应取消最大化")
	}
	// 禅模式进来时还原
	a.Exec("view.maximizeBottom")
	a.Win().ToggleZen()
	if a.Ws.BottomMax {
		t.Fatal("进禅模式应还原")
	}
	a.Win().ToggleZen()
	if a.W.Lay.BottomH != 333 {
		t.Errorf("BottomH 被改了: %v", a.W.Lay.BottomH)
	}
}
