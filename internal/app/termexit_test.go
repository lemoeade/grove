package app

import (
	"errors"
	"io/fs"
	"os/exec"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 正常退出（退出码 0）的那一格自己关掉，别的退出码留着；键盘不在那一格时谁也不抢：在后台退的不把键盘拉到终端里。
func TestShellEnded(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true}
	r, tm := a.Ws.Repos[0], a.Term()
	a.W.Lay.BottomBar, a.W.BottomTab = true, BottomTerminal
	_, tab, p := tm.ActivePane()
	tm.NewTerminal(r, "")
	_, tab2, p2 := tm.ActivePane()
	tm.SplitPane(r, tab2, p2, true)
	q := tab2.Active

	// 键盘在 q：它正常退出，这一格关掉，键盘给剩下的
	a.Win().DropFocus(FocusTerminal)
	tm.FocusPane(r, q)
	tm.shellEnded(r, q, 0)
	if tab2.PaneCount() != 1 || tab2.Current() != p2 || a.Win().Focusing() != (FocusReq{To: FocusTerminal, Term: tab2}) {
		t.Fatalf("有键盘的那一格退了：%d 格，焦点 %+v", tab2.PaneCount(), a.Win().Focusing())
	}

	// 出错退出的留着
	tm.shellEnded(r, p2, 3)
	if tab2.PaneCount() != 1 || !p2.Exited || p2.ExitCode != 3 {
		t.Fatalf("退出码 3：%d 格，退出 %v %d", tab2.PaneCount(), p2.Exited, p2.ExitCode)
	}

	// 没显示的标签在后台退了：只关掉它，键盘还在编辑器里、当前的标签不变
	a.Win().RequestFocus(FocusEditor)
	a.Ws.Term.beginFrame()
	tm.shellEnded(r, p, 0)
	if tabOf(r, p) != nil || tm.CurTermTab(r) != tab2 || len(TermsOf(r).Tabs) != 1 {
		t.Fatalf("后台的 %v 没关对：剩 %d 个，当前 %v", tab, len(TermsOf(r).Tabs), tm.CurTermTab(r))
	}
	if !a.Win().WantsFocus(FocusEditor) {
		t.Fatalf("后台退出抢了键盘：%+v", a.Win().Focusing())
	}
}

// 底栏正显示的最后一个终端关了、挪到编辑器区了，底栏收起；再打开（⌘J、⇧⌘J、换位置）直接有一个新的。
// 正看着输出、是别的仓库的，不收。
func TestBottomFolds(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	tm := a.Term()
	r, other := a.Ws.Repos[0], a.Ws.Repos[1]
	a.UseRepo(r)
	lay := &a.W.Lay
	open := func() { lay.BottomBar, a.W.BottomTab = true, BottomTerminal }
	closeAll := func(r *Repo) {
		for _, tab := range tm.TermTabs(r) {
			tm.CloseTermTab(r, tab)
		}
	}

	open()
	a.Win().ToggleBottomMax()
	closeAll(r)
	if lay.BottomBar || a.Ws.BottomMax || a.Win().WantsFocus(FocusTerminal) {
		t.Fatalf("最后一个关了：底栏开着 %v，最大化 %v，焦点 %+v", lay.BottomBar, a.Ws.BottomMax, a.Win().Focusing())
	}
	for what, reopen := range map[string]func(){
		"⌘J": func() { a.Exec("view.bottom") }, "⇧⌘J": func() { a.Exec("view.maximizeBottom") }, "换位置": a.Prefs().ToggleBottomDock,
	} {
		if reopen(); !lay.BottomBar || len(TermsOf(r).Tabs) != 1 || !a.Win().WantsFocus(FocusTerminal) {
			t.Fatalf("%s：底栏开着 %v，%d 个终端，焦点 %+v", what, lay.BottomBar, len(TermsOf(r).Tabs), a.Win().Focusing())
		}
		closeAll(r)
	}
	open()
	tm.NewTerminal(r, "")
	tm.MoveTermToEditor(r, TermsOf(r).Tabs[0])
	if lay.BottomBar || !a.Win().focusingTerm(TermsOf(r).Ed[0]) {
		t.Fatalf("挪到编辑器区：底栏开着 %v，焦点 %+v", lay.BottomBar, a.Win().Focusing())
	}

	open()
	tm.NewTerminal(r, "")
	closeAll(other)
	if !lay.BottomBar {
		t.Fatal("别的仓库的关了，底栏也收起了")
	}
	a.W.BottomTab = BottomOutput
	closeAll(r)
	if !lay.BottomBar || len(TermsOf(r).Tabs) != 0 {
		t.Fatalf("正看着输出：底栏开着 %v，剩 %d 个", lay.BottomBar, len(TermsOf(r).Tabs))
	}
}

// 程序找不到时写它的名字，别的错照原样。
func TestShellErr(t *testing.T) {
	_, notFound := exec.LookPath("/no/such/shell")
	other := errors.New("别的")
	for _, c := range []struct {
		err  error
		want string
	}{
		{notFound, "找不到 /no/such/shell"},
		{&exec.Error{Name: "fizz", Err: exec.ErrNotFound}, "找不到 fizz"},
		{&fs.PathError{Op: "fork/exec", Path: "/bin/zz", Err: fs.ErrNotExist}, "找不到 /bin/zz"},
		{&fs.PathError{Op: "fork/exec", Path: "/bin/zz", Err: fs.ErrPermission}, "fork/exec /bin/zz: permission denied"},
		{other, "别的"},
	} {
		if got := shellErr(c.err).Error(); got != c.want {
			t.Errorf("%v：%q，该是 %q", c.err, got, c.want)
		}
	}
}
