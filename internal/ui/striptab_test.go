package ui

import (
	"fmt"
	"testing"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 终端放在右边时把底栏拖窄、拖宽，当前的终端标签（连同它的 ×）一直整个看得见。
func TestNarrowTabInView(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, termState(t, true))
	uitest.Settings(a).TermDock = "right"
	uitest.SetRightBar(a, false)
	readyPane(t, a, tt)
	r := uitest.Repos(a)[0]
	for range 3 {
		a.Exec("term.new")
		settleUI(tt)
	}
	inView := func(when string) {
		t.Helper()
		tab, ok := tt.Find(a.Term().Label(a.Term().CurTermTab(r)))
		handle, _ := tt.Find(i18n.T("调整终端宽度"))
		more, _ := tt.Find("新建和切换终端")
		out, _ := tt.Find(i18n.T("输出"))
		if !ok || tab.X < out.X+out.W || tab.X+tab.W > more.X+0.5 || tab.X < handle.X {
			t.Errorf("%s：当前标签 %+v 没整个露出来（%.0f–%.0f）", when, tab, out.X+out.W, more.X)
		}
	}
	for _, i := range []int{3, 1, 0, 2} {
		a.Term().SelectTermTab(r, i)
		for _, w := range []float32{420, 300, workspace.TermMinW, 380} {
			uitest.Layout(a).TermW = w
			settleUI(tt)
			inView(fmt.Sprintf("第 %d 个标签，底栏宽 %.0f", i+1, w))
		}
	}
}
