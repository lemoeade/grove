package ui

import (
	"fmt"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// ⌃Tab：点一下松开回到上一个用过的标签，不画列表；按住 ⌃ 时列出最近用过的，每按一次 Tab 往下一个，⇧ 往回，
// 松开才切，经过的不算用过；⌃Esc 不切；没按着修饰键（从菜单、⌘P 跑）当场切。
func TestTabPicker(t *testing.T) {
	r0 := testutil.NewRepo(t, "demo")
	for i := range 4 {
		r0.Write(fmt.Sprintf("f%d.txt", i), "a\n")
	}
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	for i := range 4 {
		d := a.Ed().OpenFile(uitest.Repos(a)[0], fmt.Sprintf("f%d.txt", i), true)
		wait("编辑器", func() bool { tt.Frame(); return uitest.Ready(d) })
	}
	const label = "最近用过的标签"
	cur := func() string { return uitest.Title(a.Ed().CurrentDoc()) }
	tab := func(mods wui.Modifiers) { tt.Key(wui.Ctrl|mods, wui.KeyTab); tt.Frame() }
	is := func(what, want string) {
		t.Helper()
		if tt.Frame(); cur() != want || a.Ed().PickingTab() {
			t.Fatalf("%s：现在是 %s，要 %s（还在挑：%v）", what, cur(), want, a.Ed().PickingTab())
		}
	}
	quick := func() {
		tt.HoldModifiers(wui.Ctrl)
		tab(0)
		if tt.HasText(label) {
			t.Error("刚按下就画了列表")
		}
		tt.HoldModifiers(0)
	}
	quick()
	is("点一下", "f2.txt")
	quick()
	is("再点一下", "f3.txt")

	tt.HoldModifiers(wui.Ctrl) // 3 2 1 0
	tab(0)
	tab(0)
	tt.Advance(2 * tabPickDelay)
	mustText(t, tt, label)
	if cur() != "f3.txt" {
		t.Errorf("还没松开就切到了 %s", cur())
	}
	tab(0)
	tab(0)
	tab(0)
	tt.HoldModifiers(wui.Ctrl | wui.Shift)
	tab(wui.Shift)
	tab(wui.Shift)
	tt.HoldModifiers(wui.Ctrl)
	tt.HoldModifiers(0)
	is("转一圈多一个，再往回两个", "f0.txt")
	if tt.Frame(); tt.HasText(label) {
		t.Error("松开后列表还在")
	}
	quick()
	is("经过的不算用过", "f3.txt")

	tt.HoldModifiers(wui.Ctrl)
	tab(0)
	tt.Advance(2 * tabPickDelay)
	tt.Key(wui.Ctrl, wui.KeyEscape)
	tt.HoldModifiers(0)
	is("⌃Esc", "f3.txt")

	tt.HoldModifiers(wui.Ctrl)
	tab(0)
	tt.Advance(2 * tabPickDelay)
	box, _ := tt.Find(label)
	at := wui.Point{X: box.X + box.W/2, Y: box.Y + 3.5*paletteRowH} // f3 f0 f2 f1 的最后一行
	tt.PressButton(1, at.X, at.Y)                                   // 按着 ⌃，macOS 把点一下算成右键
	tt.ReleaseButton(1, at.X, at.Y)
	tt.HoldModifiers(0)
	is("点一行", "f1.txt")

	a.Exec("view.recentTab")
	tt.Frame()
	is("从菜单跑", "f3.txt")
}
