package ui

import (
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 编辑器标签切换（#19）：三个仓库各开一个文件，⇧⌘] / ⇧⌘[ 和 ⌥⌘→ / ⌥⌘← 按标签条顺序走、到头绕回；
// ⌃Tab 回到上一个用过的标签（连按两次来回），⌃⇧Tab 走到最久没用的。
func TestEditorTabSwitch(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("读完状态", uitest.AllLoaded(a))
	for _, f := range []struct {
		root, rel string
	}{{alpha.Root, "alpha.txt"}, {beta.Root, "beta.go"}, {gamma.Root, "gamma.md"}} {
		a.Ed().OpenFile(a.RepoFor(f.root), f.rel, true)
		wait("读文件 "+f.rel, func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Rel(d) == f.rel && !uitest.Loading(d) })
	}
	if len(uitest.Docs(a)) != 3 || uitest.DocSel(a) != 2 {
		t.Fatalf("开了 %d 个标签、当前第 %d 个，应为 3 个、第 2 个", len(uitest.Docs(a)), uitest.DocSel(a))
	}
	tt.Frame()
	press := func(mods wui.Modifiers, key wui.Key, want int, what string) {
		t.Helper()
		tt.Key(mods, key)
		tt.Frame()
		if uitest.DocSel(a) != want {
			t.Fatalf("%s 之后当前是第 %d 个标签（%s），应为第 %d 个", what, uitest.DocSel(a), uitest.Rel(a.Ed().CurrentDoc()), want)
		}
	}
	press(wui.Cmd|wui.Shift, wui.KeyBracketRight, 0, "⇧⌘]（绕回）")
	press(wui.Cmd|wui.Shift, wui.KeyBracketRight, 1, "⇧⌘]")
	press(wui.Cmd|wui.Shift, wui.KeyBracketLeft, 0, "⇧⌘[")
	press(wui.Cmd|wui.Shift, wui.KeyBracketLeft, 2, "⇧⌘[（绕回）")
	press(wui.Cmd|wui.Alt, wui.KeyRight, 0, "⌥⌘→（绕回）")
	press(wui.Cmd|wui.Alt, wui.KeyLeft, 2, "⌥⌘←（绕回）")

	// 最近用过的：2 ← 0 ← 2 …，现在是 2，上一个用过的是 0
	press(wui.Ctrl, wui.KeyTab, 0, "⌃Tab")
	press(wui.Ctrl, wui.KeyTab, 2, "再按 ⌃Tab（来回）")
	a.Ed().SelectDoc(1)
	tt.Frame()
	press(wui.Ctrl, wui.KeyTab, 2, "切到 1 之后 ⌃Tab")
	press(wui.Ctrl|wui.Shift, wui.KeyTab, 0, "⌃⇧Tab（最久没用的）")
}

// 键盘在终端里时 ⇧⌘] / ⌥⌘→ 切的是终端标签，编辑器的标签不动（编辑器的见 TestEditorTabSwitch）。
func TestTermTabSwitch(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("读完状态", uitest.AllLoaded(a))
	a.Ed().OpenFile(a.RepoFor(alpha.Root), "alpha.txt", true)
	a.Ed().OpenFile(a.RepoFor(beta.Root), "beta.go", true)
	wait("读文件", func() bool { d := a.Ed().CurrentDoc(); return d != nil && !uitest.Loading(d) })
	tt.Frame()
	// 键盘在终端里：⇧⌘] / ⌥⌘→ 切终端标签，编辑器标签不动
	r := a.Term().TermRepo()
	a.Exec("view.bottom")
	readyPane(t, a, tt)
	tt.Key(wui.Ctrl|wui.Shift, wui.KeyBackquote) // 再开一个终端标签
	tt.Frame()
	if len(uitest.TermTabs(r)) != 2 || uitest.TermSel(r) != 1 {
		t.Fatalf("⌃⇧` 之后 %d 个终端标签、当前第 %d 个", len(uitest.TermTabs(r)), uitest.TermSel(r))
	}
	readyPane(t, a, tt)
	before := uitest.DocSel(a)
	tt.Key(wui.Cmd|wui.Shift, wui.KeyBracketRight)
	wait("⇧⌘] 切终端标签", func() bool { return uitest.TermSel(r) == 0 })
	readyPane(t, a, tt)
	tt.Key(wui.Cmd|wui.Alt, wui.KeyRight)
	wait("⌥⌘→ 切终端标签", func() bool { return uitest.TermSel(r) == 1 })
	if uitest.DocSel(a) != before {
		t.Fatalf("键盘在终端里时编辑器标签从第 %d 个变成了第 %d 个", before, uitest.DocSel(a))
	}

	// 编辑器区的终端：挨着它的是编辑器的标签，切那些，底栏的不动（以前切的是底栏的，键盘也跟着跳到底栏去了）
	a.Exec("term.newEditor")
	tt.Frame()
	ed := uitest.EdTerms(r)[0]
	testutil.WaitTermReady(t, tt, uitest.Term(ed.Current()), 300*time.Millisecond, 15*time.Second)
	at := uitest.DocSel(a)
	tt.Key(wui.Cmd|wui.Shift, wui.KeyBracketLeft)
	tt.Frame()
	if uitest.DocSel(a) != at-1 || uitest.TermSel(r) != 1 {
		t.Fatalf("编辑器区的终端里 ⇧⌘[：编辑器标签第 %d 个（原来第 %d 个），底栏的第 %d 个", uitest.DocSel(a), at, uitest.TermSel(r))
	}
}
