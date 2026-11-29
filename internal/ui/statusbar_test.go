package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uikit"
	"github.com/lemoeade/grove/internal/uitest"
)

// toasted 是 s 还在 a.Toast 里，或已经被界面拿去显示了。
func toasted(a *app.App, tt *wui.Tester, s string) bool { return uitest.Toast(a) == s || tt.HasText(s) }

func syms(d *docs.Doc) int {
	if o := d.Outline(); o != nil {
		return len(o.Syms)
	}
	return 0
}

// 状态栏能点的语言、换行、缩进（临时仓库）：语言菜单换了高亮和大纲跟着、多一项"按文件名自动识别"；
// 换行换成 CRLF 算改过、换回来不算，保存按它写；缩进选 2 个空格、把缩进转成空格 / Tab（一步撤销）；
// 行列按字数，选区后面有"选中 N 字""N 处选中"。
func TestStatusBarMenus(t *testing.T) {
	repo := testutil.NewRepo(t, "look")
	repo.Write("a.go", "package a\n\nfunc f() {\n\tx := \"中文\"\n\t_ = x\n}\n")
	repo.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "a.go", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	tt.Frame()

	// 语言
	mustClick(t, tt, "语言 Go")
	menu := shownMenu(t, tt)
	if len(menu) < 4 || menu[0] != "纯文本" || !slices.Contains(menu, "Python") || slices.Contains(menu, "按文件名自动识别") {
		t.Fatalf("语言菜单 %q", menu)
	}
	if err := chooseMenu(t, tt, "Python"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if l := uitest.Buf(d).Language(); l == nil || l.Name != "Python" || uitest.Lang(d) != "Python" {
		t.Fatalf("换成 Python：%v %q", l, uitest.Lang(d))
	}
	mustText(t, tt, "Python")
	mustClick(t, tt, "语言 Python")
	if menu := shownMenu(t, tt); menu[len(menu)-1] != "按文件名自动识别" {
		t.Fatalf("手动选过的语言菜单 %q", menu)
	}
	if err := chooseMenu(t, tt, "纯文本"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if uitest.Buf(d).Language() != nil || uitest.Lang(d) != docs.PlainLang || syms(d) != 0 {
		t.Fatalf("纯文本：%v %q 大纲 %d", uitest.Buf(d).Language(), uitest.Lang(d), syms(d))
	}
	mustClick(t, tt, "语言 纯文本")
	if err := chooseMenu(t, tt, "按文件名自动识别"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if l := uitest.Buf(d).Language(); l == nil || l.Name != "Go" || uitest.Lang(d) != "" || syms(d) == 0 {
		t.Fatalf("回到按文件名：%v %q", l, uitest.Lang(d))
	}

	// 行列：列按字数（Tab 算一个），选区
	at := strings.Index(uitest.Text(d), "\"中文\"") + len("\"中文")
	uitest.Select(d, at, at)
	tt.Frame()
	mustText(t, tt, "行 4，列 10")
	uitest.Select(d, at-len("中文"), at)
	tt.Frame()
	mustText(t, tt, "行 4，列 10（选中 2 字）")
	d.SetSelections(text.Selection{Anchor: 0, Head: 0}, text.Selection{Anchor: at, Head: at})
	tt.Frame()
	mustText(t, tt, "行 4，列 10（2 处选中）")

	// 换行
	mustClick(t, tt, "换行 LF")
	if err := chooseMenu(t, tt, "CRLF"); err != nil {
		t.Fatalf("换行菜单 %v：%q", err, shownMenu(t, tt))
	}
	tt.Frame()
	if uitest.Buf(d).LineEnding() != "\r\n" || !d.Modified() {
		t.Fatalf("换成 CRLF：%q 改过 %v", uitest.Buf(d).LineEnding(), d.Modified())
	}
	mustText(t, tt, "未保存 · ⌘S")
	mustClick(t, tt, "换行 CRLF")
	chooseMenu(t, tt, "LF")
	tt.Frame()
	if d.Modified() {
		t.Fatal("换回 LF 还算改过")
	}
	mustClick(t, tt, "换行 LF")
	chooseMenu(t, tt, "CRLF")
	a.Ed().Save(d)
	if got, _ := os.ReadFile(filepath.Join(repo.Root, "a.go")); !strings.HasPrefix(string(got), "package a\r\n\r\n") || d.Modified() {
		t.Fatalf("按 CRLF 存：%q 改过 %v", got, d.Modified())
	}
	tt.Frame()

	// 缩进：Go 按语言是 Tab；选 2 个空格只管这个文件；转成空格 / Tab 一步撤销
	mustClick(t, tt, "缩进 Tab 4")
	// Grove 菜单的 shownMenu 不列分隔线
	if menu := shownMenu(t, tt); !slices.Equal(menu, []string{"按语言默认", "Tab", "2 个空格", "4 个空格", "8 个空格", "把缩进转成空格", "把缩进转成 Tab"}) {
		t.Fatalf("缩进菜单 %q", menu)
	}
	if err := chooseMenu(t, tt, "2 个空格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if uitest.Indent(d) != "2" || d.IndentStyle() != text.IndentSpaces || d.TabSize() != 2 {
		t.Fatalf("选 2 个空格：%q %v %d", uitest.Indent(d), d.IndentStyle(), d.TabSize())
	}
	before := uitest.Text(d)
	mustClick(t, tt, "缩进 空格 2")
	if err := chooseMenu(t, tt, "把缩进转成空格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := uitest.Text(d); got != strings.ReplaceAll(before, "\t", "  ") || !toasted(a, tt, "2 行的缩进转成了空格") {
		t.Fatalf("转成空格：%q，提示 %q", got, uitest.Toast(a))
	}
	mustClick(t, tt, "缩进 空格 2")
	chooseMenu(t, tt, "把缩进转成 Tab")
	tt.Frame()
	if uitest.Text(d) != before || uitest.Indent(d) != "tab" || !toasted(a, tt, "2 行的缩进转成了 Tab") {
		t.Fatalf("转回 Tab：%q %q", uitest.Text(d), uitest.Indent(d))
	}
	if !uitest.Buf(d).Undo() || uitest.Text(d) != strings.ReplaceAll(before, "\t", "  ") {
		t.Errorf("一步撤销：%q", uitest.Text(d))
	}
	tt.Frame()
	mustClick(t, tt, "缩进 Tab 4") // 转成 Tab 之后宽度跟语言
	if err := chooseMenu(t, tt, "按语言默认"); err != nil {
		t.Fatalf("%v %q", err, shownMenu(t, tt))
	}
	tt.Frame()
	if uitest.Indent(d) != "" || d.IndentStyle() != text.IndentAuto {
		t.Errorf("按语言默认（设置也是按语言）不另记：%q", uitest.Indent(d))
	}
}

// 状态栏的语言菜单带筛选框：面板不比 12 项高、一开就看得到打勾的当前语言；打字只留匹配的、回车选第一项，
// 退格删字、Esc 先清空再关。WORKBENCH_SHOT=目录 时存浅色 / 深色的截图。
func TestLangMenuFilter(t *testing.T) {
	repo := testutil.NewRepo(t, "look")
	repo.Write("a.go", "package a\n\nfunc f() {}\n")
	repo.Commit("base")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "a.go", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	tt.Frame()

	mustClick(t, tt, "语言 Go")
	tt.Frame()
	mustText(t, tt, "打字筛选语言")
	ms := popMenus(t, tt)
	if len(ms) != 1 {
		t.Fatalf("开了 %d 层菜单", len(ms))
	}
	p := ms[0].Panel
	if maxH := float64(uikit.MenuFilterH + 2*uikit.MenuPad + uikit.MenuFilterRows*uikit.MenuItemH); p.H > maxH+0.5 {
		t.Fatalf("语言菜单高 %.0f，最多 %.0f", p.H, maxH)
	}
	for _, it := range ms[0].Items {
		if it.Label == "Go" && (it.Y < p.Y+uikit.MenuFilterH || it.Y+it.H > p.Y+p.H) {
			t.Fatalf("打勾的 Go 没露在面板里：%.0f..%.0f，面板 %.0f..%.0f", it.Y, it.Y+it.H, p.Y, p.Y+p.H)
		}
	}
	shot := func(name string) {
		dir := os.Getenv("WORKBENCH_SHOT")
		if dir == "" {
			return
		}
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Frame()
			suffix := "-light.png"
			if dark {
				suffix = "-dark.png"
			}
			savePNG(t, filepath.Join(dir, name+suffix), tt.Image())
		}
		tt.SetDark(false)
		tt.Frame()
	}
	shot("lang-menu")

	tt.Type("ty")
	tt.Frame()
	if menu := shownMenu(t, tt); len(menu) == 0 || len(menu) > 6 || !slices.Contains(menu, "TypeScript") || slices.Contains(menu, "Go") {
		t.Fatalf("打 ty 留下 %q", menu)
	}
	mustText(t, tt, "ty")
	shot("lang-menu-ty")
	tt.Key(0, wui.KeyBackspace)
	tt.Key(0, wui.KeyBackspace)
	tt.Type("zzzz")
	tt.Frame()
	if menu := shownMenu(t, tt); !slices.Equal(menu, []string{"没有匹配的项"}) {
		t.Fatalf("没有匹配的：%q", menu)
	}
	shot("lang-menu-none")
	tt.Key(0, wui.KeyEscape) // 先清空
	tt.Frame()
	if menu := shownMenu(t, tt); len(menu) < 30 {
		t.Fatalf("Esc 清空后该回到全部，只有 %d 项", len(menu))
	}
	tt.Type("pyt")
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if l := uitest.Buf(d).Language(); l == nil || l.Name != "Python" || len(popMenus(t, tt)) != 0 {
		t.Fatalf("打 pyt 回车该换成 Python、菜单关掉：%v", l)
	}
	mustClick(t, tt, "语言 Python")
	tt.Frame()
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if len(popMenus(t, tt)) != 0 {
		t.Fatal("框里没字时 Esc 该关")
	}
}
