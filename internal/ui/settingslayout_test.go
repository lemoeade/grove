package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 设置的分块（settingsGroups）：写着的每一项都真的有；有几块的页每块都有标题，只有一块的页一个也不写。
func TestSettingsGroups(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, t.TempDir())
	newTester(t, SettingsView(a), 860, 640)
	first, titled := map[int]string{}, map[int]int{} // 每页的第一项；每页有几个标题
	seen := map[settingKey]bool{}
	for _, r := range settingsFormOf(a.W.Proc).rows {
		k := settingKey{r.Page, r.Label}
		if seen[k] {
			t.Errorf("%s 页有两项都叫 %q", settingsPages[r.Page], r.Label)
		}
		seen[k] = true
		if _, ok := first[r.Page]; !ok {
			first[r.Page] = r.Label
		}
	}
	for k, title := range settingsGroups {
		if !seen[k] {
			t.Errorf("%s 页没有 %q 这一项（小标题 %q 不会出来）", settingsPages[k.page], k.label, title)
		}
		titled[k.page]++
	}
	for p, n := range titled {
		if n < 2 {
			t.Errorf("%s 页只有一块，不用小标题", settingsPages[p])
		}
		if settingsGroups[settingKey{p, first[p]}] == "" {
			t.Errorf("%s 页别的块有小标题，第一块（从 %q 起）没有", settingsPages[p], first[p])
		}
	}
}

// 设置每一页的控件在同一列里：下拉、文字框、数字框左右都对齐，开关和按钮靠右；窗口再宽这一列也不跟着跑远。
func TestSettingsColumn(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	for _, lang := range []string{"", "en"} {
		i18n.Set(lang)
		_, ws := testutil.TempRepo(t)
		a, _, _ := newUI(t, ws, t.TempDir())
		for _, w := range []float32{640, 860, 1400} {
			st := newTester(t, SettingsView(a), w, 2400)
			st.SetLocale(i18n.Locale())
			right := min(w, settingsNavW+setPageW+2*setPageX) - setPageX - setPadX - 1 // 1 是卡片的边线
			for p, name := range settingsPages {
				if p == keysPage {
					continue
				}
				settingsFormOf(a.W.Proc).show(name)
				st.Frame()
				settingsColumn(t, st, lang+" "+name, right)
			}
		}
	}
}

// settingsColumn 量现在这一页的控件：下拉正好占满这一列；文字框从这一列的左边开始（数字框的在一圈边线里，差 1）；
// 开关到右边，按钮不出去。right 是这一列的右边。
func settingsColumn(t *testing.T, st *uitest.Tester, name string, right float32) {
	t.Helper()
	near := func(a, b float32) bool { return max(a, b)-min(a, b) <= 1 }
	left := right - settingCtlW
	n := 0
	for _, x := range st.AccessAll() {
		b := x.Bounds
		if b.X < settingsNavW || b.W == 0 {
			continue
		}
		ok := b.X+b.W <= right+0.5
		switch x.Role {
		case wui.RoleSwitch:
			ok = near(b.X+b.W, right)
		case wui.RolePopUpButton, wui.RoleComboBox:
			ok = near(b.X, left) && near(b.X+b.W, right)
		case wui.RoleTextField:
			ok = near(b.X, left)
		case wui.RoleButton: // 只要不出去：片段目录的两个按钮在说明下面，靠左
		default:
			continue
		}
		n++
		if !ok {
			t.Errorf("%s：%q 在 %v，这一列是 %v–%v", name, x.Name, b, left, right)
		}
	}
	if n == 0 {
		t.Errorf("%s：一个控件也没有", name)
	}
}
