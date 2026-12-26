package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// ⌘K Z、⌘K ⌘W 这些窗口的组合键：键盘在编辑器里、在 Diff 里、哪也不在，都一样；等第二下时状态栏写着，Esc 不等了，
// 第二下的字母不会打进文件；编辑器自己的（⌘K ⌘0）照旧。
func TestWindowChords(t *testing.T) {
	r0 := testutil.NewRepo(t, "chords")
	r0.Write("a.go", "package a\n\nfunc A() {\n\t_ = 1\n}\n")
	r0.Commit("初始提交")
	r0.Write("a.go", "package a\n\nfunc A() {\n\t_ = 2\n}\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	a.Repos().RefreshAll(app.WhyManual)
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	const waiting = "⌘K，等第二个键…"
	chord := func(when string) {
		t.Helper()
		for _, want := range []bool{true, false} {
			tt.Key(wui.Cmd, wui.KeyK)
			tt.Frame()
			if !tt.HasText(waiting) {
				t.Fatalf("%s：⌘K 之后状态栏没写在等", when)
			}
			tt.Key(0, wui.KeyZ)
			tt.Frame()
			tt.Frame()
			if a.Win().ZenOn() != want || tt.HasText(waiting) {
				t.Fatalf("%s：⌘K Z 之后禅模式 %v，应为 %v", when, a.Win().ZenOn(), want)
			}
		}
	}
	chord("哪也不在")
	mustClick(t, tt, "筛选文件")
	chord("筛选框里")
	if q := uitest.TreeFilter(a); q != "" {
		t.Errorf("组合键打进了筛选框：%q", q)
	}

	d := a.Ed().OpenFile(r, "a.go", true)
	wait("读文件", func() bool { return uitest.Ready(d) })
	tt.Frame()
	tt.Frame()
	before := uitest.Text(d)
	chord("编辑器里")
	tt.Key(wui.Cmd, wui.KeyK)
	tt.Frame()
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if tt.HasText(waiting) {
		t.Error("Esc 之后还在等")
	}
	if uitest.Text(d) != before {
		t.Errorf("组合键打进了文件：%q", uitest.Text(d))
	}
	tt.Key(wui.Cmd, wui.KeyK)
	tt.Key(wui.Cmd, wui.KeyW)
	wait("⌘K ⌘W 关掉全部标签", func() bool { return a.Ed().CurrentDoc() == nil })
}

// ⌃` 从编辑器到终端、再按收起，键盘回编辑器。
func TestTermToggleKey(t *testing.T) {
	r0 := testutil.NewRepo(t, "toggle")
	r0.Write("a.txt", "a\n")
	r0.Commit("初始提交")
	a, tt, wait := termUI(t, testutil.Workspace(t, r0.Root), termState(t, false))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return uitest.Ready(d) })
	tt.Frame()
	for i := range 2 {
		tt.Key(wui.Ctrl, wui.KeyBackquote)
		tt.Frame()
		readyPane(t, a, tt)
		if !a.Term().TermShown() || len(uitest.TermTabs(r)) != 1 {
			t.Fatalf("第 %d 次 ⌃`：终端露着 %v，%d 个标签", i+1, a.Term().TermShown(), len(uitest.TermTabs(r)))
		}
		tt.Key(wui.Ctrl, wui.KeyBackquote)
		tt.Frame()
		tt.Frame()
		if a.Term().TermShown() {
			t.Fatalf("第 %d 次：再按没收起", i+1)
		}
		tt.Type("x")
		tt.Frame()
	}
	if got := uitest.Text(d); got != "xxa\n" {
		t.Errorf("收起以后键盘不在编辑器里：%q", got)
	}
}
