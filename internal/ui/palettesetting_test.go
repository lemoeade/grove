package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 命令面板里找到的设置：一行写着名字、在哪一页、现在的值；回车翻到设置窗口的那一项，滚到看得见的地方，键盘在它的控件上，值不变。
// 设置窗口已经开着、已经在那一页上时也翻过去。
func TestPaletteOpensSetting(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	opened := 0
	uitest.OnOpenSettings(a, func() { opened++ })
	pick := func(q, label string) {
		t.Helper()
		a.Palette().OpenPalette(q)
		tt.Frame()
		tt.Frame()
		row, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s：没有 %q：%q", q, label, tt.Texts())
		}
		tt.Click(label)
		tt.Frame()
		if uitest.PaletteOpen(a) || row.Empty() {
			t.Fatalf("%s：面板没关", q)
		}
	}
	size := uitest.Settings(a).EditorSize
	pick(">编辑器字号", "设置 编辑器字号，12.5 pt")
	if opened != 1 {
		t.Fatalf("设置窗口开了 %d 次", opened)
	}
	sv := newTester(t, SettingsView(a), 640, 420)
	settle := func() {
		for range 4 {
			sv.Frame()
		}
	}
	// 看得见：整个在窗口里
	shown := func(label string) {
		t.Helper()
		b, ok := sv.Find(label)
		if !ok || b.Empty() || b.Y < 0 || b.Y+b.H > 420 {
			t.Fatalf("%s 不在看得见的地方：%v %+v\n%q", label, ok, b, sv.Texts())
		}
		if got := focusOn(sv).Name; got != label {
			t.Errorf("键盘在 %q 上，要在 %s 上", got, label)
		}
	}
	settle()
	shown("字号")

	// 同一页的另一项，设置窗口开着
	pick(">自动保存", "设置 自动保存，"+paletteValue(t, a, "自动保存"))
	settle()
	shown("自动保存")
	// 又是它：滚走了也翻回来
	sv.Scroll(320, 200, 0, -5000)
	settle()
	pick(">自动保存", "设置 自动保存，"+paletteValue(t, a, "自动保存"))
	settle()
	shown("自动保存")
	if uitest.Settings(a).EditorSize != size {
		t.Error("翻过去不该改设置")
	}
}

// paletteValue 是面板里现在写着的那一项设置的值。
func paletteValue(t *testing.T, a *app.App, name string) string {
	t.Helper()
	for _, ref := range uitest.ListedSettings(a) {
		if ref.Name == name {
			return ref.Value
		}
	}
	t.Fatalf("没有叫 %s 的设置", name)
	return ""
}

// 给面板找的设置和设置窗口里画的是同一些：每一页的每一项都在，名字不重，翻得到；有值的读得出来。
func TestPaletteSettingRefs(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, "")
	refs := uitest.ListedSettings(a)
	names := map[string]bool{}
	pages := map[string]int{}
	for _, ref := range refs {
		if !slices.Contains(settingsPages, ref.Page) || ref.Label == "" || ref.Name == "" {
			t.Errorf("%+v", ref)
		}
		if at := ref.Page + "/" + ref.Name; names[at] {
			t.Errorf("%s 有两项", at)
		} else {
			names[at] = true
		}
		pages[ref.Page]++
		if k := ref.Page + "/" + ref.Name; ref.Value == "" && (k == "外观/主题" || k == "编辑器/编辑器字号" || k == "更新/版本") {
			t.Errorf("%s 没有值", k)
		}
	}
	for i, p := range settingsPages {
		if pages[p] == 0 && i != keysPage {
			t.Errorf("%s 这一页一项都没有", p)
		}
	}
	keys := map[string]bool{}
	for _, ref := range refs {
		keys[ref.Name] = true
	}
	for _, k := range []string{"theme", "zoom", "lang", "autoSave"} {
		if n := workspace.SettingLabel(k); n == "" || !keys[n] {
			t.Errorf("没有 %s（%s）", k, n)
		}
	}
}

// 面板里各种行念什么：命令带上另一种语言的名字。
func TestPaletteLabelOtherName(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	a, tt, _, _, _ := mixedPalette(t)
	tt.Key(wui.Cmd, wui.KeyP)
	tt.Frame()
	tt.Type("push")
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "命令 推送，Push")
	if !uitest.PaletteOpen(a) {
		t.Fatal("面板没开")
	}
}
