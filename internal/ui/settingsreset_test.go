package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// settingsWindow 是开着的设置窗口 sv（用户在它那边）和工作台窗口 tt。
func settingsWindow(t *testing.T, w, h float32) (a *app.App, sv, tt *uitest.Tester, wait func(string, func() bool)) {
	t.Helper()
	_, ws := testutil.TempRepo(t)
	a, tt, wait = newUI(t, ws, t.TempDir())
	sv = newTester(t, SettingsView(a), w, h)
	sv.SetLocale(i18n.Locale())
	a.Win().AtSettings(true)
	sv.Frame()
	return a, sv, tt, wait
}

// focusOn 是键盘在哪个控件上。
func focusOn(tt *uitest.Tester) (in wui.AccessInfo) {
	for _, x := range tt.AccessAll() {
		if x.Focused {
			in = x
		}
	}
	return in
}

// 改过的一项前面有短竖线，指针上去有“恢复默认值”：点了放回默认，别的项不动，提示弹在设置窗口里，能撤销。没改过的没有。
func TestSettingReset(t *testing.T) {
	a, sv, _, _ := settingsWindow(t, 860, 900)
	s := uitest.Settings(a)
	settingsFormOf(a.W.Proc).show("编辑器")
	sv.Frame()
	back := func(name string) (wui.AccessInfo, bool) { return sv.Access("把“" + name + "”放回默认") }
	if _, ok := back("字号"); ok {
		t.Fatal("没改过的有恢复默认")
	}
	s.EditorSize, s.Wrap, s.LineHeight = 15, "all", 0
	a.Prefs().SettingsChanged()
	sv.Frame()
	b, ok := back("字号")
	if _, wrap := back("软换行"); !ok || !wrap {
		t.Fatalf("改过的两项该有恢复默认：%q", sv.Texts())
	}
	if _, ok := back("行高"); ok {
		t.Error("没改过的行高有恢复默认")
	}
	row, _ := sv.Visible("字号")
	if mid := b.Bounds.Y + b.Bounds.H/2; mid < row.Y || mid > row.Y+row.H || b.Bounds.X < row.X {
		t.Errorf("恢复默认不在名字那一行：名字 %v 按钮 %v", row, b.Bounds)
	}
	sv.Move(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
	sv.Frame()
	sv.ClickAt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
	sv.Frame()
	sv.Frame()
	if _, ok := back("字号"); ok || s.EditorSize != 0 || s.Wrap != "all" {
		t.Fatalf("点了恢复默认：%+v", *s)
	}
	mustText(t, sv, "“编辑器字号”已恢复默认")
	if in := focusOn(sv); in.Name != "字号" || in.Value != "12.5" {
		t.Errorf("恢复后键盘在 %q（%q）", in.Name, in.Value)
	}
	mustClick(t, sv, "撤销")
	if s.EditorSize != 15 {
		t.Fatalf("撤销后字号 %v", s.EditorSize)
	}

	// 按键盘：按钮没了，键盘到这一项的控件上
	if err := sv.Focus("把“软换行”放回默认"); err != nil {
		t.Fatal(err)
	}
	sv.Key(0, wui.KeyEnter)
	sv.Frame()
	sv.Frame()
	if in := focusOn(sv); s.Wrap != "" || in.Name != "软换行" {
		t.Errorf("键盘恢复后：软换行 %q，键盘在 %q", s.Wrap, in.Name)
	}
}

// 格式化命令一种语言一行：内置的语言能单独恢复，自己加的只有“移除”；语言服务器改过的有竖线、没有恢复默认。
func TestSettingResetTables(t *testing.T) {
	a, sv, _, _ := settingsWindow(t, 860, 2400)
	s := uitest.Settings(a)
	s.Formatters = map[string]string{"Go": "goimports", "Nim": "nimpretty"}
	s.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	a.Prefs().SettingsChanged()
	form := settingsFormOf(a.W.Proc)
	form.show(formatPageName)
	sv.Frame()
	b, ok := sv.Access("把“Go”放回默认")
	if !ok {
		t.Fatalf("Go 那一行没有恢复默认：%q", sv.Texts())
	}
	if _, ok := sv.Access("把“Nim”放回默认"); ok {
		t.Error("自己加的语言有恢复默认")
	}
	sv.ClickAt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
	sv.Frame()
	if _, ok := s.Formatters["Go"]; ok || s.Formatters["Nim"] != "nimpretty" {
		t.Fatalf("恢复 Go：%v", s.Formatters)
	}
	sv.Frame()
	mustClick(t, sv, "撤销")
	if s.Formatters["Go"] != "goimports" {
		t.Fatalf("撤销：%v", s.Formatters)
	}
	l := lspSettings{sf: form, t: form.t}
	on, off := l.row(langserver.Gopls), l.row(langserver.Clangd)
	if !form.changed(on) || form.changed(off) || form.field(on, false).reset != nil {
		t.Errorf("语言服务器：gopls 改过 %v，clangd 改过 %v", form.changed(on), form.changed(off))
	}
}

// ⋯ 里“只看改过的”：各组里改过的都列出来（快捷键也算），一样的不在；能和搜索一起用；点一组就回到那一组。都没改过时说一声。
func TestSettingsOnlyChanged(t *testing.T) {
	a, sv, _, _ := settingsWindow(t, 860, 900)
	s := uitest.Settings(a)
	only := func() {
		t.Helper()
		mustClick(t, sv, "更多")
		if err := sv.ChooseMenuItem("只看改过的"); err != nil {
			t.Fatal(err)
		}
		sv.Frame()
		sv.Frame()
	}
	only()
	mustText(t, sv, "改过的设置")
	mustText(t, sv, "都是默认的")
	s.EditorSize, s.PullMode = 15, "rebase"
	a.Prefs().SettingsChanged()
	sv.Frame()
	sv.Frame()
	has := func(want []string, not []string) {
		t.Helper()
		got := sv.Texts()
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("该有 %q：%q", w, got)
			}
		}
		for _, n := range not {
			if slices.Contains(got, n) {
				t.Errorf("不该有 %q：%q", n, got)
			}
		}
	}
	has([]string{"改过的设置：2 项", "字号", "拉取方式"}, []string{"行高", "提交后推送", "都是默认的"})
	settingsFormOf(a.W.Proc).query.Set("拉取")
	sv.Frame()
	sv.Frame()
	has([]string{"“拉取”：改过的 1 项", "拉取方式"}, []string{"字号"})
	settingsFormOf(a.W.Proc).query.Set("")
	sv.Frame()
	// 恢复一项，它就不在了；再点一次菜单回到原来那组
	a.Prefs().ResetSetting("editorSize")
	sv.Frame()
	sv.Frame()
	has([]string{"拉取方式"}, []string{"字号"})
	mustClick(t, sv, "外观")
	has([]string{"界面缩放"}, []string{"改过的设置：1 项", "拉取方式"})
}

// 在设置窗口里点的恢复默认、导入，问在设置窗口里：工作台窗口不画，也不抢到前面；关掉设置窗口就是没答。
func TestAskOverSettings(t *testing.T) {
	a, sv, tt, wait := settingsWindow(t, 860, 640)
	s := uitest.Settings(a)
	s.EditorSize = 15
	a.Prefs().SettingsChanged()
	sv.Frame()
	ask := func() {
		t.Helper()
		mustClick(t, sv, "更多")
		if err := sv.ChooseMenuItem("恢复默认…"); err != nil {
			t.Fatal(err)
		}
		wait("问恢复默认", func() bool { return a.Win().Confirming() != nil })
		sv.Frame()
		tt.Frame()
		if !sv.HasText("恢复默认设置？") || tt.HasText("恢复默认设置？") {
			t.Fatalf("问在设置窗口里：设置 %v 工作台 %v", sv.HasText("恢复默认设置？"), tt.HasText("恢复默认设置？"))
		}
	}
	ask()
	sv.Key(0, wui.KeyEscape)
	sv.Frame()
	if sv.HasText("恢复默认设置？") || s.EditorSize != 15 {
		t.Fatalf("Esc 是取消：%+v", *s)
	}
	ask()
	sv.Key(0, wui.KeyEnter)
	sv.Frame()
	sv.Frame()
	tt.Frame()
	if s.EditorSize != 0 || !sv.HasText("已恢复默认设置") || tt.HasText("已恢复默认设置") {
		t.Fatalf("⏎ 是恢复：字号 %v，设置 %q", s.EditorSize, sv.Texts())
	}
	mustClick(t, sv, "撤销")
	if s.EditorSize != 15 {
		t.Fatalf("撤销：%v", s.EditorSize)
	}
	ask()
	a.Win().SettingsClosed()
	sv.Frame()
	tt.Frame()
	if len(a.Win().SettingsDialogs()) != 0 || tt.HasText("恢复默认设置？") || s.EditorSize != 15 {
		t.Error("关了设置窗口还问着")
	}
}
