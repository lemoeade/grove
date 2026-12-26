package ui

import (
	"image/color"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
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
		tt.HoldModifiers(0) // ⌃Tab 松开才切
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

// 键盘在终端里时 ⇧⌘]、只有一格时的 ⌥⌘→ 切的是终端标签，编辑器的标签不动（编辑器的见 TestEditorTabSwitch）。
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

// 键盘在编辑器组里时跟着标签走：⌃Tab 到图片、Diff、Markdown 预览、终端再 ⌃Tab 回来，关掉它们，接着打的字都进文件
// （以前只有文件换文件接得上，换成别的种类键盘就没了，打的字哪也不去）；点标签（当前的也是）把键盘给它，点别的标签的 × 键盘留在原处。
// 键盘在文件树里时换标签不抢。
func TestKeyboardFollowsTabs(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "pic.png", 8, 8, color.RGBA{A: 255})
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	settle := func() {
		for range 4 {
			tt.Frame()
		}
	}
	open := func(rel string) *docs.Doc {
		t.Helper()
		a.Ed().OpenFile(r, rel, true)
		wait("读 "+rel, func() bool { return !uitest.Loading(a.Ed().CurrentDoc()) })
		settle()
		return a.Ed().CurrentDoc()
	}
	file := open("a.txt")
	// typed 说现在打的字进没进 a.txt
	typed := func() bool {
		t.Helper()
		if a.Ed().CurrentDoc() != file {
			t.Fatalf("当前标签是 %q，应为 a.txt", uitest.Title(a.Ed().CurrentDoc()))
		}
		was := uitest.Buf(file).String()
		tt.Type("x")
		tt.Frame()
		return uitest.Buf(file).String() != was
	}
	ctrlTab := func() {
		tt.Key(wui.Ctrl, wui.KeyTab)
		tt.HoldModifiers(0)
		settle()
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	for _, kind := range []struct {
		name string
		open func()
	}{
		{"图片", func() { open("pic.png") }},
		{"Markdown 预览", func() { uitest.SetPreviewing(open("README.md"), true); tt.Frame() }},
		{"Diff", func() {
			a.Ed().ShowDiffFor(r, "a.txt")
			wait("diff", func() bool { return !uitest.Loading(a.Ed().CurrentDoc()) })
		}},
		{"终端", func() {
			a.Exec("term.newEditor")
			tt.Frame()
			testutil.WaitTermReady(t, tt, uitest.Term(uitest.EdTerms(r)[0].Current()), 300*time.Millisecond, 15*time.Second)
		}},
	} {
		kind.open()
		settle()
		other := a.Ed().CurrentDoc()
		click("标签 a.txt")
		if !typed() {
			t.Fatalf("%s：点 a.txt 的标签没拿到键盘", kind.name)
		}
		for range 2 { // 来回两趟
			ctrlTab()
			if a.Ed().CurrentDoc() != other {
				t.Fatalf("⌃Tab 到了 %q，应为%s", uitest.Title(a.Ed().CurrentDoc()), kind.name)
			}
			if other.IsTerm() && !a.Term().TermHasFocus() {
				t.Fatal("⌃Tab 到终端标签，键盘没给终端")
			}
			ctrlTab()
			if !typed() {
				t.Fatalf("⌃Tab 到%s再回来，键盘丢了", kind.name)
			}
		}
		switch {
		case other.IsTerm(): // 留着
		case other.IsChangeDiff(): // 切过去 ⌘W：换上来的是文件
			ctrlTab()
			tt.Key(wui.Cmd, wui.KeyW)
			settle()
		default: // 指针移上去出的 ×
			f, ok := tt.Find("标签 " + uitest.FullTitle(other))
			if !ok {
				t.Fatalf("没有%s的标签", kind.name)
			}
			tt.Move(f.X+f.W/2, f.Y+f.H/2)
			tt.Frame()
			click("关闭 " + uitest.FullTitle(other))
		}
		if gone := a.Ed().GroupOf(other) == nil; gone == other.IsTerm() || !typed() {
			t.Fatalf("关掉%s（关了 %v）以后键盘不在 a.txt 里了", kind.name, gone)
		}
	}

	click("标签 a.txt") // 点的就是当前标签
	if !typed() {
		t.Fatal("点当前标签以后键盘丢了")
	}

	// 键盘在文件树里：换标签不抢
	uitest.SetSidebarMode(a, "files")
	a.Win().RequestFocus(app.FocusFiles)
	settle()
	open("pic.png")
	open("a.txt")
	if typed() {
		t.Fatal("键盘在文件树里，换标签时被编辑器抢走了")
	}
}
