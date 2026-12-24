package ui

import (
	"path/filepath"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// allNamed 是读屏里名字正好是 name 的几个。
func allNamed(tt *uitest.Tester, name string) (out []wui.AccessInfo) {
	for _, x := range tt.AccessAll() {
		if x.Name == name {
			out = append(out, x)
		}
	}
	return out
}

// 替换框里的“保留大小写”和编辑器查找条里的是同一个；换完列出换过的文件（键盘走得到、点开看 Diff），
// 提示上的“撤销”直接撤。
func TestReplaceToggleAndChanged(t *testing.T) {
	repo := testutil.NewRepo(t, "p")
	repo.Write("a.txt", "foo Foo\n")
	repo.Write("docs/b.md", "FOO\n")
	repo.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	tt.Key(wui.Cmd|wui.Shift, wui.KeyH)
	tt.Frame()
	tt.Type("foo")
	wait("搜索", func() bool {
		return uitest.SearchDone(a) && !uitest.SearchRunning(a) && tt.HasText("3 处，2 个文件")
	})
	mustClickRow(t, tt, "替换为")
	tt.Type("bar")
	tt.Frame()
	mustText(t, tt, "foobar Foobar") // 一行里的两处在一行里
	mustClick(t, tt, "保留大小写")
	tt.Frame()
	mustText(t, tt, "foobar FooBar")
	mustText(t, tt, "FOOBAR")

	// 查找条里的跟着亮；从那里关掉，这里也灭
	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	tt.Key(wui.Cmd|wui.Alt, wui.KeyF)
	tt.Frame()
	tt.Frame()
	if n := len(allNamed(tt, "保留大小写")); n != 2 {
		t.Fatalf("有 %d 个保留大小写", n)
	}
	for _, x := range allNamed(tt, "保留大小写") {
		if !x.Checked {
			t.Errorf("没都亮着：%+v", x)
		}
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()

	mustClickRow(t, tt, "全部替换（3 处）")
	mustClickRow(t, tt, "全部替换")
	wait("全部替换写完", uitest.Replaced(a))
	tt.Frame()
	tt.Frame()
	b := filepath.Join(repo.Root, "docs", "b.md")
	if got := testutil.ReadFile(t, b); got != "BAR\n" || uitest.Text(a.Ed().CurrentDoc()) != "bar Bar\n" {
		t.Fatalf("换成 %q、%q", got, uitest.Text(a.Ed().CurrentDoc()))
	}
	mustText(t, tt, "换了 3 处，2 个文件")
	accessCheck(t, tt, "换过的文件")
	wait("Git 状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Unstaged == 2 })
	mustClickRow(t, tt, "搜索文字")
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); uitest.Rel(d) != "docs/b.md" || !d.IsChangeDiff() {
		t.Fatalf("↓ ↓ 回车打开的是 %s（Diff %v）", uitest.Rel(d), d.IsChangeDiff())
	}

	// 摘要行的“撤销”先问，提示上的不问
	a.Search().UndoReplace()
	tt.Frame()
	mustText(t, tt, "撤销上次替换？")
	mustClickRow(t, tt, "取消")
	tt.Frame()
	last := allNamed(tt, "撤销")
	at := last[len(last)-1].Bounds
	tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
	tt.Frame()
	if a.Win().Confirming() != nil || testutil.ReadFile(t, b) != "FOO\n" {
		t.Fatalf("提示上的撤销：问了 %v，%q", a.Win().Confirming() != nil, testutil.ReadFile(t, b))
	}
}

// 正在做的事的提示一直留着，做完就地换成结果，不摞成两条；没有结果可说的收掉。
func TestSayingOneThing(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	going := true
	a.SayWhile("thing", "正在做…", func() bool { return going })
	for range 3 {
		tt.Frame()
	}
	mustText(t, tt, "正在做…")
	going = false
	a.Say("做完了")
	a.About("thing")
	for range 3 {
		tt.Frame()
	}
	mustText(t, tt, "做完了")
	if tt.HasText("正在做…") {
		t.Errorf("两条都在：%q", tt.Texts())
	}
	going = true
	a.SayWhile("thing", "又在做…", func() bool { return going })
	for range 3 {
		tt.Frame()
	}
	going = false
	for range 40 {
		tt.Frame()
	}
	if tt.HasText("又在做…") {
		t.Error("做完了还留着")
	}
}
