package ui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uikit"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// issue #48：文件树的右键菜单是 Grove 自己画的。按住拖、延迟、三角这些在 app/popmenu_test.go 里直接喂事件测；
// 这里在真界面上（三个仓库）测接线：右键开、描边、点外面关掉且不落到底下的行、灰项悬停出原因、子菜单停一会儿才开、
// Esc / 失去焦点 / 滚动文件树关掉。设了 WORKBENCH_SHOT 时顺便截图（浅色、深色）。
func TestTreeGroveMenu(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	gamma.Write("menu.txt", "m\n")
	gamma.Commit("加 menu.txt")
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	shot := os.Getenv("WORKBENCH_SHOT")

	open := func(name string) {
		t.Helper()
		closeMenu(t, tt)
		if err := rightClickRow(tt, name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if ms := popMenus(t, tt); len(ms) != 1 {
			t.Fatalf("右键 %s 开了 %d 层画出来的菜单（系统菜单 %q）", name, len(ms), tt.Menu())
		}
	}
	item := func(lv int, label string) accNode {
		t.Helper()
		ms := popMenus(t, tt)
		if len(ms) <= lv {
			t.Fatalf("第 %d 层没开", lv)
		}
		for _, it := range ms[lv].Items {
			if it.Label == label {
				return it
			}
		}
		t.Fatalf("第 %d 层没有 %q：%q", lv, label, shownMenu(t, tt))
		return accNode{}
	}

	// 右键开、对着的那一行有描边（Owner 是那一行），选中不变
	before := uitest.TreeSel(a)
	open("menu.txt")
	if !menuOnRow(wsOf(a.W, a.Ws), rowKey(t, k, "menu.txt")) {
		t.Fatalf("菜单该对着 menu.txt：%+v", wsOf(a.W, a.Ws).menu.Owner)
	}
	if uitest.TreeSel(a) != before {
		t.Fatal("右键不该改选中")
	}
	if shot != "" {
		writeShot(t, tt, shot, "tree-menu.png")
	}

	// 灰项停 0.5 s 出原因
	d := item(0, "查看 diff")
	if d.States&accessDisabled == 0 {
		t.Fatal("没改动的文件，查看 diff 该灰着")
	}
	tt.Move(float32(d.X+d.W/2), float32(d.Y+d.H/2))
	tt.Frame()
	if tt.HasText("没有改动") {
		t.Fatal("刚指上就出了原因")
	}
	tt.Advance(uikit.MenuTipDelay + 50*time.Millisecond)
	tt.Frame()
	if !tt.HasText("没有改动") {
		t.Fatal("停够了该出灰项的原因")
	}
	if shot != "" {
		writeShot(t, tt, shot, "tree-menu-why.png")
		tt.SetDark(true)
		writeShot(t, tt, shot, "tree-menu-why-dark.png")
		tt.SetDark(false)
		tt.Frame()
	}

	// 点外面：关菜单，这一下不落到底下的行上（不选中、不打开）
	panel := popMenus(t, tt)[0].Panel
	b, ok := tt.Find("alpha")
	if !ok {
		t.Fatal("找不到 alpha")
	}
	x, y := b.X+b.W/2, b.Y+b.H/2
	if float64(y) >= panel.Y && float64(y) < panel.Y+panel.H && float64(x) >= panel.X && float64(x) < panel.X+panel.W {
		t.Fatal("测不到：alpha 在菜单底下")
	}
	open1 := uitest.RepoExpanded(uitest.Repos(a)[0])
	tt.ClickAt(x, y)
	tt.Frame()
	tt.Frame()
	if wsOf(a.W, a.Ws).menu.IsOpen() || len(popMenus(t, tt)) != 0 {
		t.Fatal("点外面该关菜单")
	}
	if uitest.TreeSel(a) != before || uitest.RepoExpanded(uitest.Repos(a)[0]) != open1 || len(uitest.Docs(a)) != 0 {
		t.Fatalf("点外面的那一下落到了底下：选中 %d→%d，展开 %v→%v，%d 个标签", before, uitest.TreeSel(a), open1, uitest.RepoExpanded(uitest.Repos(a)[0]), len(uitest.Docs(a)))
	}

	// 子菜单：停一会儿才开
	open("gamma")
	r := item(0, "更多")
	tt.Move(float32(r.X+r.W/2), float32(r.Y+r.H/2))
	tt.Frame()
	if len(popMenus(t, tt)) != 1 {
		t.Fatal("刚指上子菜单就开了")
	}
	tt.Advance(uikit.MenuSubDelay + 50*time.Millisecond)
	tt.Frame()
	if len(popMenus(t, tt)) != 2 {
		t.Fatal("停够了子菜单该开")
	}
	if shot != "" {
		writeShot(t, tt, shot, "tree-menu-sub.png")
		tt.SetDark(true)
		writeShot(t, tt, shot, "tree-menu-sub-dark.png")
		tt.SetDark(false)
		tt.Frame()
	}

	// Esc
	open("menu.txt")
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if wsOf(a.W, a.Ws).menu.IsOpen() {
		t.Fatal("Esc 该关")
	}
	// 失去焦点（窗口不再是输入去的那个；窗口里别的东西拿键盘不算，见 TestGroveMenuNoFlash）
	open("menu.txt")
	tt.Frame()
	tt.Frame()
	tt.SetFocused(false)
	tt.SetWindowActive(false)
	tt.Frame()
	tt.Frame()
	if wsOf(a.W, a.Ws).menu.IsOpen() {
		t.Fatal("窗口失去焦点该关")
	}
	tt.SetWindowActive(true)
	tt.SetFocused(true)
	tt.Frame()
	// 滚文件树
	open("menu.txt")
	tt.Scroll(x, y, 0, 30)
	tt.Frame()
	if wsOf(a.W, a.Ws).menu.IsOpen() {
		t.Fatal("滚文件树该关")
	}
	// 键盘：↓ 回车选第一项（打开）
	open("menu.txt")
	tt.Key(0, wui.KeyDown)
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if dd := a.Ed().CurrentDoc(); dd == nil || uitest.Rel(dd) != "menu.txt" {
		t.Fatalf("↓ 回车该选“打开”：%v", dd)
	}
}

// ⇧F10 / 菜单键：文件树有键盘时在光标那一行左边、紧挨着它下面打开它的菜单，第一项高亮，↓ 回车马上能用；
// Esc 关了键盘回到文件树。
func TestTreeGroveMenuByKey(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a

	for _, key := range []struct {
		mods wui.Modifiers
		key  wui.Key
	}{{wui.Shift, wui.KeyF10}, {0, wui.KeyContextMenu}} {
		uitest.SetTreeSel(a, rowIndex(t, k, "beta.go"))
		a.Win().RequestFocus(app.FocusFiles)
		tt.Frame()
		tt.Frame()
		if !a.Tree().TreeHasFocus() {
			t.Fatal("文件树该有键盘")
		}
		tt.Key(key.mods, key.key)
		tt.Frame()
		if !wsOf(a.W, a.Ws).menu.IsOpen() || !menuOnRow(wsOf(a.W, a.Ws), rowKey(t, k, "beta.go")) {
			t.Fatalf("%v：该开 beta.go 的菜单：open=%v owner=%+v", key, wsOf(a.W, a.Ws).menu.IsOpen(), wsOf(a.W, a.Ws).menu.Owner)
		}
		row := wsOf(a.W, a.Ws).treeSpans[uitest.TreeSel(a)]
		ms := popMenus(t, tt)
		if len(ms) != 1 {
			t.Fatalf("开了 %d 层", len(ms))
		}
		p := ms[0].Panel
		if abs(p.X-float64(max(row.X, uikit.MenuMargin))) > 1 || abs(p.Y-float64(row.Y+row.H)) > 1 { // 离窗口边至少 MenuMargin
			t.Fatalf("菜单该在那一行左边、紧挨着下面：面板 (%.0f, %.0f)，行 %+v", p.X, p.Y, row)
		}
		if h := wsOf(a.W, a.Ws).menu.Levels()[0].Hot; h != 0 {
			t.Fatalf("第一项该高亮：%d", h)
		}
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if wsOf(a.W, a.Ws).menu.IsOpen() {
			t.Fatal("Esc 该关")
		}
		if !a.Tree().TreeHasFocus() {
			t.Fatal("键盘开的菜单关了，键盘该回到文件树")
		}
	}

	// 回车选第一项（打开）
	uitest.SetTreeSel(a, rowIndex(t, k, "beta.go"))
	tt.Frame()
	tt.Key(wui.Shift, wui.KeyF10)
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "beta.go" {
		t.Fatalf("⇧F10 回车该打开 beta.go：%v", d)
	}
}

// 菜单开着时在文件树别处右键：关掉这份、在右键的那一行（或空白处）、指针处开一份新的；右键多选外面的一行照旧：
// 那一行描边、选中不清。左键点外面只关、被吞掉（TestTreeGroveMenu 测了）。
func TestTreeGroveMenuRightClickElsewhere(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a

	clickRow(tt, "alpha.txt")
	tt.Frame()
	if err := clickRowWith(tt, wui.Cmd, "notes.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if uitest.TreeChosen(a).Len() != 2 {
		t.Fatalf("该选着两行：%d", uitest.TreeChosen(a).Len())
	}
	sel := uitest.TreeSel(a)
	if err := rightClickRow(tt, "notes.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !menuOnRow(wsOf(a.W, a.Ws), rowKey(t, k, "notes.md")) {
		t.Fatalf("菜单该对着 notes.md：%+v", wsOf(a.W, a.Ws).menu.Owner)
	}

	// 右键选中外面的 beta.go：菜单换成它的，开在指针处
	b, ok := tt.Find("beta.go")
	if !ok {
		t.Fatal("找不到 beta.go")
	}
	x, y := b.X+10, b.Y+b.H/2 // 名字的左头（VS Code 风格的行满宽，+2 就贴着窗口边，菜单要往里挪）：菜单开在 notes.md 名字的中间，盖不到这里
	if p := popMenus(t, tt)[0].Panel; float64(x) >= p.X && float64(x) < p.X+p.W && float64(y) >= p.Y && float64(y) < p.Y+p.H {
		t.Fatal("测不到：beta.go 在菜单底下")
	}
	tt.RightClickAt(x, y)
	tt.Frame()
	if !wsOf(a.W, a.Ws).menu.IsOpen() || !menuOnRow(wsOf(a.W, a.Ws), rowKey(t, k, "beta.go")) {
		t.Fatalf("右键别的行该开它的菜单：open=%v owner=%+v", wsOf(a.W, a.Ws).menu.IsOpen(), wsOf(a.W, a.Ws).menu.Owner)
	}
	ms := popMenus(t, tt)
	if len(ms) != 1 {
		t.Fatalf("该只有一份菜单：%d 层", len(ms))
	}
	if p := ms[0].Panel; abs(p.X-float64(x)) > 1 && abs(p.X+p.W-float64(x)) > 1 {
		t.Fatalf("新菜单该开在指针处：面板 %+v，指针 (%.0f, %.0f)", p, x, y)
	}
	if uitest.TreeChosen(a).Len() != 2 || uitest.TreeSel(a) != sel {
		t.Fatalf("右键多选外面的行不该改选中：%d 行，光标 %d→%d", uitest.TreeChosen(a).Len(), sel, uitest.TreeSel(a))
	}
	if len(uitest.Docs(a)) > 1 {
		t.Fatalf("右键不该打开文件：%d 个标签", len(uitest.Docs(a)))
	}

	// 右键行下面的空白处：空白处的菜单
	last := wsOf(a.W, a.Ws).treeSpans[len(a.Tree().TreeRows())-1]
	p := popMenus(t, tt)[0].Panel
	bx, by := float64(last.X+4), float64(last.Y+last.H+30) // 别落在开着的菜单上
	if bx >= p.X && bx < p.X+p.W {                         // 菜单在行底下展开，盖住了左边：点它右边
		bx = p.X + p.W + 10
	}
	if bx >= float64(last.X+last.W) {
		t.Fatalf("测不到：空白处都被菜单盖着（菜单 %+v）", p)
	}
	tt.RightClickAt(float32(bx), float32(by))
	tt.Frame()
	if o, ok := wsOf(a.W, a.Ws).menu.Owner.(treeOwner); !wsOf(a.W, a.Ws).menu.IsOpen() || !ok || !o.Blank {
		t.Fatalf("右键空白处该开空白处的菜单：open=%v owner=%+v", wsOf(a.W, a.Ws).menu.IsOpen(), wsOf(a.W, a.Ws).menu.Owner)
	}
	if !slices.Contains(shownMenu(t, tt), "显示被忽略的文件") {
		t.Fatalf("空白处的菜单：%q", shownMenu(t, tt))
	}
	closeMenu(t, tt)
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// 高亮项是淡填充（字色的 8%–10%，不超过 12%）、字色不变；叠在面板底上之后字和底至少 4.5:1，浅色深色都量。
func TestGroveMenuHotContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := wui.LightTheme()
		if dark {
			th = wui.DarkTheme()
		}
		bg, fg := gmenuHot(th)
		if fg != th.Text {
			t.Errorf("dark=%v：高亮项的字该不变色：%v", dark, fg)
		}
		if bg.A == 0 || bg.A > 31 {
			t.Errorf("dark=%v：高亮项该是淡填充：%v", dark, bg)
		}
		// 叠在面板底上之后，字照样够 4.5:1
		panel := gmenuBg(th)
		hot := panel.Mix(wui.RGBA(bg.R, bg.G, bg.B, 1), float32(bg.A)/255)
		if r := contrast(fg, hot); r < 4.5 {
			t.Errorf("dark=%v：高亮项 %v 上的字 %v 只有 %.2f:1", dark, hot, fg, r)
		}
	}
}

// Grove 菜单关掉以后键盘回到打开它之前有键盘的元素：Esc、点外面、选了一项都一样（右键标签时文件树有键盘）。
func TestGroveMenuGivesFocusBack(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	r := k.repo("alpha")
	a.Ed().OpenFile(r, "alpha.txt", true)
	a.Ed().OpenFile(r, "notes.md", true)
	tt.Frame()

	focusTree := func() {
		t.Helper()
		a.Win().RequestFocus(app.FocusFiles)
		tt.Frame()
		tt.Frame()
		if !a.Tree().TreeHasFocus() {
			t.Fatal("文件树该有键盘")
		}
	}
	openTab := func() {
		t.Helper()
		if err := rightClickRow(tt, i18n.Tf("标签 %s", "notes.md")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !wsOf(a.W, a.Ws).menu.IsOpen() || a.Tree().TreeHasFocus() {
			t.Fatalf("菜单该开着、键盘在菜单上：open=%v tree=%v", wsOf(a.W, a.Ws).menu.IsOpen(), a.Tree().TreeHasFocus())
		}
	}
	back := func(how string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if wsOf(a.W, a.Ws).menu.IsOpen() {
			t.Fatalf("%s：菜单该关了", how)
		}
		if !a.Tree().TreeHasFocus() {
			t.Fatalf("%s：键盘该回到文件树", how)
		}
	}

	focusTree()
	openTab()
	tt.Key(0, wui.KeyEscape)
	back("Esc")

	openTab()
	ms := popMenus(t, tt)
	p := ms[0].Panel
	tt.ClickAt(float32(p.X+p.W+40), float32(p.Y+p.H+40))
	back("点外面")

	openTab()
	if err := chooseMenu(t, tt, i18n.T("关闭其他")); err != nil {
		t.Fatal(err)
	}
	back("选了一项")
	if n := len(a.Ed().AllDocs()); n != 1 {
		t.Fatalf("“关闭其他”该只剩一个标签：%d", n)
	}
}

// 标签的右键菜单开着时标签关了（菜单里 ⌘W 照样关标签）：下一帧重建菜单不崩，菜单自己关掉。
func TestTabMenuAfterTabClosed(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	r := k.repo("alpha")
	a.Ed().OpenFile(r, "alpha.txt", true)
	d := a.Ed().OpenFile(r, "notes.md", true)
	tt.Frame()
	if err := rightClickRow(tt, i18n.Tf("标签 %s", "notes.md")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !wsOf(a.W, a.Ws).menu.IsOpen() {
		t.Fatal("菜单该开着")
	}
	a.Ed().CloseDoc(d)
	tt.Frame()
	tt.Frame()
	if wsOf(a.W, a.Ws).menu.IsOpen() {
		t.Error("标签关了，菜单该关了")
	}
}

// ⇧F10 / 菜单键：键盘在历史列表上时开选中那个提交的 Grove 菜单，在那一行左下角，第一项高亮；Esc 关掉。
func TestCtxMenuByKey(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, t.TempDir())
	uitest.SetBottomBar(a, false)
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
	wait("alpha 的历史", func() bool { return tt.HasText("alpha 2") })

	for _, key := range []struct {
		mods wui.Modifiers
		key  wui.Key
	}{{wui.Shift, wui.KeyF10}, {0, wui.KeyContextMenu}} {
		mustClickRow(t, tt, "alpha 2")
		tt.Frame()
		tt.Frame()
		tt.Key(key.mods, key.key)
		tt.Frame()
		tt.Frame()
		o, ok := wsOf(a.W, a.Ws).menu.Owner.(menuOwner)
		if !wsOf(a.W, a.Ws).menu.IsOpen() || !ok || o.Kind != "commit" {
			t.Fatalf("%v：该开选中提交的菜单：open=%v owner=%+v 系统菜单=%q", key, wsOf(a.W, a.Ws).menu.IsOpen(), wsOf(a.W, a.Ws).menu.Owner, tt.Menu())
		}
		if h := wsOf(a.W, a.Ws).menu.Levels()[0].Hot; h != 0 {
			t.Fatalf("第一项该高亮：%d", h)
		}
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if wsOf(a.W, a.Ws).menu.IsOpen() {
			t.Fatal("Esc 该关")
		}
	}
}

// Grove 菜单的截图（设了 WORKBENCH_SHOT 才跑）：仓库菜单、它的“分支”子菜单（当前分支打勾）、状态栏语言菜单（带勾）、
// 段头分支按钮的菜单，浅色深色各一张。
func TestGroveMenuShots(t *testing.T) {
	shot := os.Getenv("WORKBENCH_SHOT")
	if shot == "" {
		t.Skip("WORKBENCH_SHOT 没设")
	}
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	alpha.Git("branch", "topic/menu")
	// 编辑器里铺满代码：语言菜单盖在上面，看得出面板是磨砂的
	src := "package alpha\n\nimport \"fmt\"\n"
	for i := range 40 {
		src += fmt.Sprintf("\n// Step%d 打印第 %d 步，返回它的平方。\nfunc Step%d(n int) int {\n\tfmt.Println(\"step\", %d, n)\n\treturn n * n\n}\n", i, i, i, i)
	}
	alpha.Write("dirty.go", src)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	r := k.repo("alpha")
	d := a.Ed().OpenFile(r, "dirty.go", true)
	k.wait("读好", func() bool { return uitest.Ready(d) })
	a.Ed().ShowSidebar(workspace.ModeGit)
	tt.Frame()
	tt.Frame()

	both := func(name string) {
		t.Helper()
		writeShot(t, tt, shot, name+".png")
		tt.SetDark(true)
		writeShot(t, tt, shot, name+"-dark.png")
		tt.SetDark(false)
		tt.Frame()
	}
	item := func(label string) accNode {
		t.Helper()
		ms := popMenus(t, tt)
		for i := len(ms) - 1; i >= 0; i-- {
			for _, it := range ms[i].Items {
				if it.Label == label {
					return it
				}
			}
		}
		t.Fatalf("菜单里没有 %q：%q", label, shownMenu(t, tt))
		return accNode{}
	}

	// 仓库菜单（Git 栏段头右键）和“分支”子菜单
	if err := rightClickRow(tt, i18n.Tf("%s（仓库）", "alpha")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(popMenus(t, tt)) != 1 {
		t.Fatalf("右键段头该开一层菜单：%q", shownMenu(t, tt))
	}
	both("gmenu-repo")
	br := item(i18n.T("分支"))
	tt.Move(float32(br.X+br.W/2), float32(br.Y+br.H/2))
	tt.Frame()
	tt.Advance(uikit.MenuSubDelay + 50*time.Millisecond)
	tt.Frame()
	if len(popMenus(t, tt)) != 2 {
		t.Fatalf("停在“分支”上该开子菜单：%d 层", len(popMenus(t, tt)))
	}
	both("gmenu-submenu")
	closeMenu(t, tt)

	// 带勾的：状态栏的语言
	mustClick(t, tt, i18n.Tf("语言 %s", "Go"))
	tt.Frame()
	if len(popMenus(t, tt)) != 1 {
		t.Fatalf("点状态栏的语言该开菜单：%q", shownMenu(t, tt))
	}
	both("gmenu-checked")
	closeMenu(t, tt)

	// 段头的分支按钮
	mustClick(t, tt, i18n.Tf("切换 %s 的分支", "alpha"))
	tt.Frame()
	if len(popMenus(t, tt)) != 1 {
		t.Fatalf("点分支按钮该开菜单：%q", shownMenu(t, tt))
	}
	both("gmenu-branch")
	closeMenu(t, tt)
}

// menuWithWhy 是现在显示的菜单的项，灰着的照系统菜单那样把原因括在标签后面（withWhy）：Grove 菜单的原因是悬停提示，
// 测试里拼回标签好和原来的断言比。没有分隔线。
func menuWithWhy(t *testing.T, tt *wui.Tester, a *app.App) []string {
	t.Helper()
	if m := tt.Menu(); m != nil {
		return m
	}
	ls := wsOf(a.W, a.Ws).menu.Levels()
	if !wsOf(a.W, a.Ws).menu.IsOpen() || len(ls) == 0 {
		return nil
	}
	out := []string{}
	for _, it := range ls[len(ls)-1].Items {
		if !it.Sep {
			out = append(out, withWhy(it.Label, it.Why))
		}
	}
	return out
}

// 文件和目录的右键菜单顶层不超过 14 项（不常用的在"更多"里），文件行没有新建，破坏性的项标了 Danger。
func TestFileMenuShape(t *testing.T) {
	repo := testutil.NewRepo(t, "shape")
	repo.Write("a.txt", "a\n")
	repo.Write("docs/b.md", "b\n")
	repo.Commit("加文件")
	repo.Write("a.txt", "改\n")
	k := newTreeKit(t, repo.Root)
	tt, a := k.tt, k.a

	items := func(name string) []uikit.MenuEntry {
		t.Helper()
		closeMenu(t, tt)
		if err := rightClickRow(tt, name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		return wsOf(a.W, a.Ws).menu.Levels()[0].Items
	}
	count := func(es []uikit.MenuEntry) (n int) {
		for _, e := range es {
			if !e.Sep {
				n++
			}
		}
		return n
	}
	find := func(es []uikit.MenuEntry, label string) *uikit.MenuEntry {
		for i := range es {
			if es[i].Label == label {
				return &es[i]
			}
		}
		return nil
	}

	k.wait("a.txt 有改动", func() bool { return tt.HasText("a.txt") && len(uitest.Status(k.repo("shape")).Changes) > 0 })
	f := items("a.txt")
	if n := count(f); n > 15 { // 13 项，加上有改动时的暂存、丢弃
		t.Errorf("文件行顶层 %d 项", n)
	}
	for _, gone := range []string{"新建文件…", "新建文件夹…", "添加到 .gitignore", "用默认应用打开", "查看本地历史", "选择以进行比较"} {
		if find(f, gone) != nil {
			t.Errorf("文件行顶层不该有 %q", gone)
		}
	}
	more := find(f, "更多")
	if more == nil {
		t.Fatal("文件行没有更多")
	}
	for _, want := range []string{"查看本地历史", "选择以进行比较", "与剪贴板比较", "添加到 .gitignore", "用默认应用打开"} {
		if find(more.Sub, want) == nil {
			t.Errorf("更多里没有 %q", want)
		}
	}
	for label, danger := range map[string]bool{"移到废纸篓…": true, "丢弃改动…": true, "重命名…": false, "暂存": false} {
		if e := find(f, label); e == nil || e.Danger != danger {
			t.Errorf("%q：%+v，Danger 该是 %v", label, e, danger)
		}
	}

	d := items("docs")
	if n := count(d); n > 14 {
		t.Errorf("目录行顶层 %d 项", n)
	}
	if find(d, "新建文件…") == nil {
		t.Error("目录行该有新建文件")
	}
	if more := find(d, "更多"); more == nil || find(more.Sub, "查看目录历史") == nil || find(more.Sub, "收起所有目录") == nil {
		t.Errorf("目录的更多：%+v", more)
	}
	closeMenu(t, tt)
}

// 高亮项只换底色：不描框（描框会把字往里挤 1 pt，悬停时字像在跳）、字不换色也不挪。两种风格、浅色深色都量：
// 同一项高亮和不高亮各画一张，字的像素（和底差得多的点）位置一样；VS Code 风格的底是灰的半透明，不带强调色。
func TestGroveMenuHotOnlyFill(t *testing.T) {
	defer vsLook.Store(vsLook.Load())
	it := uikit.MenuEntry{Label: "复制路径", Keys: "⌥⌘C"}
	for _, vs := range []bool{true, false} {
		vsLook.Store(vs)
		for _, dark := range []bool{false, true} {
			ink := func(hot bool) map[[2]int]bool {
				tt := wui.NewTester(func(c *wui.Context) {
					t := c.Theme()
					wui.Column(c).Width(240).Height(uikit.MenuItemH).Background(t.Background).Children(func() {
						gmenuItem(c, t, it, hot, 20)
					})
				}, 240, int(uikit.MenuItemH))
				tt.SetDark(dark)
				tt.Frame()
				img := tt.Image()
				bg := img.RGBAAt(1, img.Bounds().Dy()/2)
				pts := map[[2]int]bool{}
				for y := 0; y < img.Bounds().Dy(); y++ {
					for x := 0; x < img.Bounds().Dx(); x++ {
						p := img.RGBAAt(x, y)
						if d := int(p.R) - int(bg.R); d > 60 || d < -60 {
							pts[[2]int{x, y}] = true
						}
					}
				}
				return pts
			}
			off, on := ink(false), ink(true)
			if len(off) == 0 {
				t.Fatalf("vs=%v dark=%v：没量到字", vs, dark)
			}
			diff := 0
			for p := range off {
				if !on[p] {
					diff++
				}
			}
			for p := range on {
				if !off[p] {
					diff++
				}
			}
			if diff > len(off)/8 { // 换了底以后抗锯齿的边上有几个点过不过阈值会变
				t.Errorf("vs=%v dark=%v：高亮后字的像素变了 %d / %d（描了框或字挪了、换了色）", vs, dark, diff, len(off))
			}
		}
	}
	for _, th := range []*wui.Theme{wui.LightTheme(), wui.DarkTheme()} {
		h := vsMenuHot(th)
		if h.R != h.G || h.G != h.B || h.A == 0 || h.A > 31 {
			t.Errorf("dark=%v：VS Code 风格菜单的高亮该是灰的淡底：%v", th.Dark, h)
		}
	}
}

// 按住右键开菜单、拖到项上松开选它：按着的这次记在菜单上（收事件的函数每帧重建，记在里面的丢了：拖着不高亮、松开不选）。
func TestTreeGroveMenuHoldDrag(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	gamma.Write("menu.txt", "m\n")
	gamma.Commit("加 menu.txt")
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	var copied string
	a.W.Proc.CopyText = func(s string) { copied = s }

	x, y, err := rowCenter(tt, "menu.txt")
	if err != nil {
		t.Fatal(err)
	}
	tt.PressButton(1, x, y)
	tt.Frame()
	tt.Frame() // 按着过了几帧：收事件的函数换过了
	ms := popMenus(t, tt)
	if len(ms) != 1 {
		t.Fatalf("按住右键没开菜单：%d 层", len(ms))
	}
	var it accNode
	for _, n := range ms[0].Items {
		if n.Label == i18n.T("复制路径") {
			it = n
		}
	}
	if it.Label == "" {
		t.Fatalf("菜单里没有复制路径：%q", shownMenu(t, tt))
	}
	ix, iy := float32(it.X+it.W/2), float32(it.Y+it.H/2)
	tt.Move((x+ix)/2, (y+iy)/2)
	tt.Frame()
	tt.Move(ix, iy)
	tt.Frame()
	tt.ReleaseButton(1, ix, iy)
	tt.Frame()
	if len(popMenus(t, tt)) != 0 || !strings.HasSuffix(copied, "menu.txt") {
		t.Fatalf("拖到复制路径上松开该选它：还开着 %d 层，复制了 %q", len(popMenus(t, tt)), copied)
	}
}

// 标签右键的"关闭已保存的"关的是那个标签所在的组，⌥⌘W 关的是键盘所在的组：右键没有键盘的那组里的标签时
// 不标 ⌥⌘W（按了关的是另一组），右键键盘所在那组的标签时照常标出来。
func TestTabMenuCloseSavedKey(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	r := k.repo("alpha")
	a.Ed().OpenFile(r, "alpha.txt", true)
	notes := a.Ed().OpenFile(r, "notes.md", true)
	a.Ed().SplitDoc(notes, app.SideRight) // notes.md 到右边新的一组，键盘跟过去
	tt.Frame()
	if len(a.Ed().Groups()) != 2 || a.Ed().GroupOf(notes) != a.Ed().FocusedGroup() {
		t.Fatalf("没分成两组、键盘不在 notes.md 那组：%d 组", len(a.Ed().Groups()))
	}
	key := app.KeyText("file.closeSaved")
	if key == "" {
		t.Fatal("file.closeSaved 没有键")
	}
	menuOn := func(name string) {
		t.Helper()
		if err := rightClickRow(tt, i18n.Tf("标签 %s", name)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !slices.Contains(shownMenu(t, tt), i18n.T("关闭已保存的")) {
			t.Fatalf("%s 的标签菜单：%v", name, shownMenu(t, tt))
		}
	}
	menuOn("alpha.txt") // 左边那组，键盘不在
	if tt.HasText(key) {
		t.Errorf("右键没有键盘的那组里的标签，\"关闭已保存的\"不该标 %s（按了关的是另一组）", key)
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	menuOn("notes.md")
	if !tt.HasText(key) {
		t.Errorf("右键键盘所在那组的标签，\"关闭已保存的\"该标 %s", key)
	}
}

// 文件树右键菜单开着时按项上标着的键（F2、⌥⏎、⌘⌫）：做那一项（对着右键的那一行），不是被菜单吞掉、什么也不做。
func TestTreeMenuAccelerators(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	openMenu := func(row string) {
		t.Helper()
		if err := rightClickRow(tt, row); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !wsOf(a.W, a.Ws).menu.IsOpen() {
			t.Fatalf("%s 的菜单没开", row)
		}
	}
	after := func() {
		tt.Frame()
		tt.Frame()
	}

	openMenu("alpha.txt")
	tt.Key(0, wui.KeyF2)
	after()
	i := slices.IndexFunc(a.Tree().TreeRows(), uitest.TreeRowIsEdit)
	if i < 0 || a.Tree().TreeRows()[i].Path != "alpha.txt" || !tt.Focused("新名字") || wsOf(a.W, a.Ws).menu.IsOpen() {
		t.Fatalf("菜单开着按 F2 该重命名 alpha.txt：%+v", uitest.TreeEdit(a))
	}
	tt.Key(0, wui.KeyEscape)
	after()
	if uitest.TreeEdit(a) != nil {
		t.Fatal("Esc 没取消重命名")
	}

	openMenu("alpha.txt")
	tt.Key(wui.Cmd, wui.KeyBackspace)
	after()
	if !tt.HasText("把文件“alpha.txt”移到废纸篓？") {
		t.Fatalf("菜单开着按 ⌘⌫ 该问移到废纸篓：%q", tt.Texts())
	}
	mustClickRow(t, tt, "取消")
	after()

	a.Ed().OpenFile(k.repo("alpha"), "notes.md", true) // 有标签开着，侧边才是另一组
	tt.Frame()
	openMenu("alpha.txt")
	tt.Key(wui.Alt, wui.KeyEnter)
	after()
	if len(a.Ed().Groups()) != 2 {
		t.Fatalf("菜单开着按 ⌥⏎ 该在侧边打开 alpha.txt：%d 组", len(a.Ed().Groups()))
	}
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "alpha.txt" {
		t.Fatalf("侧边开的不是 alpha.txt：%+v", d)
	}
}
