package ui

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/keys"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// ⇧F10 / 菜单键：键盘在历史列表上时开选中那个提交的菜单，Esc 关掉。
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
		m := shownMenu(t, tt)
		if !slices.Contains(m, "复制提交哈希") {
			t.Fatalf("%v：该开选中提交的菜单：%q", key, m)
		}
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if tt.Menu() != nil {
			t.Fatal("Esc 该关")
		}
	}
}

// menuWithWhy 返回现在显示的菜单的项，灰着且带原因提示（Desc）的拼回“标签（原因）”，便于断言。不含分隔线。
func menuWithWhy(t *testing.T, tt *uitest.Tester) []string {
	t.Helper()
	ms := popMenus(t, tt)
	if len(ms) == 0 {
		return nil
	}
	out := make([]string, 0, len(ms[len(ms)-1].Items))
	for _, it := range ms[len(ms)-1].Items {
		out = append(out, withWhy(it.Name, it.Description))
	}
	return out
}

// 文件树右键菜单（mygo 原生 PopoverMenus）：右键开且不改选中、灰项带原因提示、子菜单可展开、
// 点外面/Esc 关掉、键盘 ↓ 回车可选第一项。设了 WORKBENCH_SHOT 时顺便截图（浅色、深色）。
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
		if ms := popMenus(t, tt); len(ms) != 1 || tt.Menu() == nil {
			t.Fatalf("右键 %s 开了 %d 层弹出菜单（tt.Menu %q）", name, len(ms), tt.Menu())
		}
	}
	item := func(lv int, label string) wui.AccessInfo {
		t.Helper()
		ms := popMenus(t, tt)
		if len(ms) <= lv {
			t.Fatalf("第 %d 层没开", lv)
		}
		for _, it := range ms[lv].Items {
			if it.Name == label {
				return it
			}
		}
		t.Fatalf("第 %d 层没有 %q：%q", lv, label, shownMenu(t, tt))
		return wui.AccessInfo{}
	}

	// 右键开、选中不变（MenuKeepsSelection）
	before := uitest.TreeSel(a)
	open("menu.txt")
	if uitest.TreeSel(a) != before {
		t.Fatal("右键不该改选中")
	}
	if shot != "" {
		writeShot(t, tt, shot, "tree-menu.png")
	}

	// 灰项带原因描述，悬停出提示
	d := item(0, "查看 diff")
	if !d.Disabled {
		t.Fatal("没改动的文件，查看 diff 该灰着")
	}
	if d.Description != "没有改动" {
		t.Fatalf("灰项描述 %q，要 %q", d.Description, "没有改动")
	}
	tt.MoveTo(d.UnclippedBounds.Center())
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("没有改动") {
		t.Fatal("停够了该出灰项的原因")
	}
	if shot != "" {
		writeShot(t, tt, shot, "tree-menu-why.png")
		for _, dark := range []bool{true, false} { // 换深浅色整个窗口重建，开着的菜单跟着关：再开一次
			tt.SetDark(dark)
			tt.Frame()
			open("menu.txt")
			tt.MoveTo(d.UnclippedBounds.Center())
			tt.Frame()
			tt.Advance(700 * time.Millisecond)
			tt.Frame()
			if dark {
				writeShot(t, tt, shot, "tree-menu-why-dark.png")
			}
		}
	}

	// 点外面关菜单
	panel := popMenus(t, tt)[0].Panel.UnclippedBounds
	b, ok := tt.Find("alpha")
	if !ok {
		t.Fatal("找不到 alpha")
	}
	x, y := b.X+b.W/2, b.Y+b.H/2
	if panel.Contains(b.Center()) {
		t.Fatal("测不到：alpha 在菜单底下")
	}
	tt.ClickAt(x, y)
	tt.Frame()
	tt.Frame()
	if tt.Menu() != nil || len(popMenus(t, tt)) != 0 {
		t.Fatal("点外面该关菜单")
	}

	// 子菜单可展开
	open("gamma")
	r := item(0, "更多")
	tt.MoveTo(r.UnclippedBounds.Center())
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if len(popMenus(t, tt)) != 2 {
		t.Fatalf("停在子菜单上该开第 2 层：%d 层", len(popMenus(t, tt)))
	}
	if shot != "" {
		writeShot(t, tt, shot, "tree-menu-sub.png")
		tt.SetDark(true)
		writeShot(t, tt, shot, "tree-menu-sub-dark.png")
		tt.SetDark(false)
		tt.Frame()
	}

	// Esc 关菜单
	open("menu.txt")
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if tt.Menu() != nil {
		t.Fatal("Esc 该关")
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

// ⇧F10 / 菜单键：文件树有键盘时在光标那一行下面打开它的菜单，Esc 关了键盘回到文件树，回车直接选第一项（打开）。
func TestTreeGroveMenuByKey(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a

	for _, key := range []struct {
		mods wui.Modifiers
		key  wui.Key
	}{{wui.Shift, wui.KeyF10}, {0, wui.KeyContextMenu}} {
		mustClickRow(t, tt, "beta.go")
		a.Win().RequestFocus(app.FocusFiles)
		tt.Frame()
		tt.Frame()
		if !a.Tree().TreeHasFocus() {
			t.Fatal("文件树该有键盘")
		}
		tt.Key(key.mods, key.key)
		tt.Frame()
		if tt.Menu() == nil || !slices.Contains(shownMenu(t, tt), "打开") {
			t.Fatalf("%v：该开 beta.go 的菜单：%q", key, shownMenu(t, tt))
		}
		row, _ := treeBox(a, uitest.TreeSel(a))
		ms := popMenus(t, tt)
		if len(ms) != 1 {
			t.Fatalf("开了 %d 层", len(ms))
		}
		if p := ms[0].Panel.UnclippedBounds; p.Y < row.Y+row.H-4 {
			t.Fatalf("菜单该在那一行下面：面板 (%.0f, %.0f)，行 %+v", p.X, p.Y, row)
		}
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if tt.Menu() != nil {
			t.Fatal("Esc 该关")
		}
		if !a.Tree().TreeHasFocus() {
			t.Fatal("键盘开的菜单关了，键盘该回到文件树")
		}
	}

	// 回车选第一项（打开）：先关掉刚才点 beta.go 预览出的标签，再测 ⇧F10 回车打开
	a.Exec("file.closeAll")
	tt.Frame()
	mustClickRow(t, tt, "alpha.txt")
	a.Exec("file.closeAll")
	a.Win().RequestFocus(app.FocusFiles)
	tt.Frame()
	tt.Frame()
	tt.Key(wui.Shift, wui.KeyF10)
	tt.Frame()
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "alpha.txt" {
		t.Fatalf("⇧F10 回车该打开 alpha.txt：%v", d)
	}
}

// 多选外面的行右键不改多选；空白处右键开空白处菜单。
func TestTreeMenuKeepsMultiSelectionAndBlank(t *testing.T) {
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

	// 右键多选外面的 beta.go：开的是单文件菜单，多选不变、不打开文件
	if err := rightClickRow(tt, "beta.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m := shownMenu(t, tt); !slices.Contains(m, "打开") || slices.Contains(m, "复制 2 项") {
		t.Fatalf("右键多选外面的行该开单文件菜单：%q", m)
	}
	if uitest.TreeChosen(a).Len() != 2 || uitest.TreeSel(a) != sel {
		t.Fatalf("右键多选外面的行不该改选中：%d 行，光标 %d→%d", uitest.TreeChosen(a).Len(), sel, uitest.TreeSel(a))
	}
	if len(uitest.Docs(a)) > 1 {
		t.Fatalf("右键不该打开文件：%d 个标签", len(uitest.Docs(a)))
	}
	closeMenu(t, tt)

	// 右键行下面的空白处：空白处的菜单
	last, _ := treeBox(a, len(a.Tree().TreeRows())-1)
	tt.RightClickAt(last.X+10, last.Y+last.H+30)
	tt.Frame()
	if !slices.Contains(shownMenu(t, tt), "显示被忽略的文件") {
		t.Fatalf("空白处的菜单：%q", shownMenu(t, tt))
	}
	closeMenu(t, tt)
}

// 弹出菜单关掉以后键盘回到打开它之前有键盘的元素：Esc、点外面、选了一项都一样（右键标签时文件树有键盘）。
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
		if tt.Menu() == nil || a.Tree().TreeHasFocus() {
			t.Fatalf("菜单该开着、键盘在菜单上：menu=%q tree=%v", tt.Menu(), a.Tree().TreeHasFocus())
		}
	}
	back := func(how string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if tt.Menu() != nil {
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
	p := ms[0].Panel.UnclippedBounds
	tt.ClickAt(p.X+p.W+40, p.Y+p.H+40)
	tt.Frame()
	tt.Frame()
	if tt.Menu() != nil {
		t.Fatal("点外面：菜单该关了")
	}

	focusTree()
	openTab()
	if err := chooseMenu(t, tt, i18n.T("关闭其他")); err != nil {
		t.Fatal(err)
	}
	back("选了一项")
	if n := len(a.Ed().AllDocs()); n != 1 {
		t.Fatalf("“关闭其他”该只剩一个标签：%d", n)
	}
}

// 标签的右键菜单开着时标签关了：下一帧重建菜单不崩，菜单自己关掉。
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
	if tt.Menu() == nil {
		t.Fatal("菜单该开着")
	}
	a.Ed().CloseDoc(d)
	tt.Frame()
	tt.Frame()
	if tt.Menu() != nil {
		t.Error("标签关了，菜单该关了")
	}
}

// 弹出菜单的截图（设了 WORKBENCH_SHOT 才跑）：仓库菜单、它的“分支”子菜单（当前分支打勾）、状态栏语言菜单（带勾）、
// 段头分支按钮的菜单，浅色深色各一张。
func TestGroveMenuShots(t *testing.T) {
	shot := os.Getenv("WORKBENCH_SHOT")
	if shot == "" {
		t.Skip("WORKBENCH_SHOT 没设")
	}
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	alpha.Git("branch", "topic/menu")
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

	// 浅色、深色各一张。换深浅色整个窗口重建，开着的菜单跟着关：每次都从 open 开起
	both := func(name string, open func()) {
		t.Helper()
		for _, dark := range []bool{true, false} {
			tt.SetDark(dark)
			tt.Frame()
			open()
			writeShot(t, tt, shot, name+map[bool]string{true: "-dark.png", false: ".png"}[dark])
			closeMenu(t, tt)
		}
	}
	item := func(label string) wui.AccessInfo {
		t.Helper()
		ms := popMenus(t, tt)
		for i := len(ms) - 1; i >= 0; i-- {
			for _, it := range ms[i].Items {
				if it.Name == label {
					return it
				}
			}
		}
		t.Fatalf("菜单里没有 %q：%q", label, shownMenu(t, tt))
		return wui.AccessInfo{}
	}

	one := func(why string) {
		t.Helper()
		tt.Frame()
		if len(popMenus(t, tt)) != 1 {
			t.Fatalf("%s：%q", why, shownMenu(t, tt))
		}
	}
	repoMenu := func() {
		t.Helper()
		if err := rightClickRow(tt, i18n.Tf("%s（仓库）", "alpha")); err != nil {
			t.Fatal(err)
		}
		one("右键段头该开一层菜单")
	}
	both("gmenu-repo", repoMenu)
	both("gmenu-submenu", func() {
		repoMenu()
		br := item(i18n.T("分支"))
		tt.MoveTo(br.UnclippedBounds.Center())
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if len(popMenus(t, tt)) != 2 {
			t.Fatalf("停在“分支”上该开子菜单：%d 层", len(popMenus(t, tt)))
		}
	})
	both("gmenu-checked", func() {
		mustClick(t, tt, i18n.Tf("语言 %s", "Go"))
		one("点状态栏的语言该开菜单")
	})
	both("gmenu-branch", func() {
		mustClick(t, tt, i18n.Tf("切换 %s 的分支", "alpha"))
		one("点分支按钮该开菜单")
	})
}

// 文件和目录的右键菜单顶层不超过 15 项（不常用的在"更多"里），文件行没有新建，破坏性的项标了 Danger。
func TestFileMenuShape(t *testing.T) {
	repo := testutil.NewRepo(t, "shape")
	repo.Write("a.txt", "a\n")
	repo.Write("docs/b.md", "b\n")
	repo.Commit("加文件")
	repo.Write("a.txt", "改\n")
	k := newTreeKit(t, repo.Root)
	tt, a := k.tt, k.a

	k.wait("a.txt 有改动", func() bool { return tt.HasText("a.txt") && len(uitest.Status(k.repo("shape")).Changes) > 0 })

	collect := func(path string) []stubEntry {
		t.Helper()
		for _, tr := range a.Tree().TreeRows() {
			if tr.Path == path {
				sm := &stubMenu{}
				treeOf(a).rowMenu(sm, tr, uitest.TreeRowSeg(tr), false)
				return sm.items
			}
		}
		t.Fatalf("文件树里找不到 %q", path)
		return nil
	}
	count := func(es []stubEntry) (n int) {
		for _, e := range es {
			if !e.Sep {
				n++
			}
		}
		return n
	}
	find := func(es []stubEntry, label string) *stubEntry {
		for i := range es {
			if es[i].Label == label {
				return &es[i]
			}
		}
		return nil
	}

	f := collect("a.txt")
	if n := count(f); n > 15 { // 13 项，加上有改动时的暂存、丢弃
		t.Errorf("文件行顶层 %d 项", n)
	}
	for _, gone := range []string{"新建文件…", "新建文件夹…", "添加到 .gitignore", "用默认应用打开", "查看本地历史", "标记为比较起点"} {
		if find(f, gone) != nil {
			t.Errorf("文件行顶层不该有 %q", gone)
		}
	}
	more := find(f, "更多")
	if more == nil {
		t.Fatal("文件行没有更多")
	}
	for _, want := range []string{"查看本地历史", "标记为比较起点", "与剪贴板比较", "用默认应用打开"} {
		if find(more.Sub, want) == nil {
			t.Errorf("更多里没有 %q", want)
		}
	}
	if find(more.Sub, "添加到 .gitignore") != nil { // git 跟踪着的，写了也不管用
		t.Error("跟踪着的文件的更多里有添加到 .gitignore")
	}
	for label, danger := range map[string]bool{"移到废纸篓…": false, "丢弃改动…": true, "重命名…": false, "暂存": false} {
		if e := find(f, label); e == nil || e.Danger != danger {
			t.Errorf("%q：%+v，Danger 该是 %v", label, e, danger)
		}
	}

	d := collect("docs")
	if n := count(d); n > 14 {
		t.Errorf("目录行顶层 %d 项", n)
	}
	if find(d, "新建文件…") == nil {
		t.Error("目录行该有新建文件")
	}
	if more := find(d, "更多"); more == nil || find(more.Sub, "查看目录历史") == nil || find(more.Sub, "收起所有目录") == nil {
		t.Errorf("目录的更多：%+v", more)
	}

	// 验证实际 PopoverMenu 也自动整理首尾和连续分隔线（无首尾 "-"、无连续 "-"）
	if err := rightClickRow(tt, "a.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	raw := tt.Menu()
	if len(raw) == 0 || raw[0] == "-" || raw[len(raw)-1] == "-" {
		t.Fatalf("菜单首尾不该有分隔线：%q", raw)
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] == "-" && raw[i-1] == "-" {
			t.Fatalf("菜单不该有连续分隔线：%q", raw)
		}
	}
	closeMenu(t, tt)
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

// issue #6：窗口底下右键文件树，mygo PopoverMenus 整份显示在窗口里、往上翻，不折叠、不滚；三个仓库，点的是最后一个仓库底下的文件。
// 先在高窗口里右键同一个文件量出整份菜单，再把窗口压矮、让那个文件落到最底下一行再右键，两次的项要一样多、一样高。
func TestTreeMenuFitsAtBottom(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	for i := range 30 {
		gamma.Write(fmt.Sprintf("g%02d.txt", i), "g\n")
	}
	gamma.Commit("多些文件")
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt := k.tt
	const name = "g29.txt"
	open := func(h int) (uitest.PopMenu, float32) {
		t.Helper()
		tt.SetSize(1000, h)
		tt.Frame()
		k.a.Exec("file.closeAll")
		tt.Frame()
		treeOf(k.a).list.ScrollToEnd()
		tt.Frame()
		tt.Frame()
		b, ok := tt.Find(name)
		if !ok {
			t.Fatalf("窗口高 %d：找不到 %s", h, name)
		}
		x, y := b.X+b.W/2, b.Y+b.H/2
		tt.RightClickAt(x, y)
		tt.Frame()
		ms := popMenus(t, tt)
		if len(ms) != 1 {
			t.Fatalf("窗口高 %d：右键 %s 开了 %d 层菜单（tt.Menu %q）", h, name, len(ms), tt.Menu())
		}
		return ms[0], y
	}
	full, _ := open(1800)
	closeMenu(t, tt)
	if len(full.Items) < 10 {
		t.Fatalf("高窗口里 %s 的菜单只有 %d 项", name, len(full.Items))
	}

	const h = 700
	m, y := open(h)
	defer closeMenu(t, tt)
	p, whole := m.Panel.UnclippedBounds, full.Panel.UnclippedBounds
	t.Logf("点在 y=%.0f；菜单 %.0f..%.0f、%d 项（整份高 %.0f）；窗口高 %d", y, p.Y, p.Y+p.H, len(m.Items), whole.H, h)
	if room := h - y; room >= whole.H {
		t.Fatalf("%s 下面还放得下整份菜单（y=%.0f，窗口高 %d，菜单高 %.0f），测不到", name, y, h, whole.H)
	}
	if p.Y < 0 || p.Y+p.H > h+0.5 {
		t.Fatalf("菜单出了窗口：%.0f..%.0f，窗口高 %d", p.Y, p.Y+p.H, h)
	}
	if p.Y >= y {
		t.Fatalf("下面放不下时菜单该往上开：菜单顶 %.0f，点在 %.0f", p.Y, y)
	}
	if len(m.Items) != len(full.Items) || p.H < whole.H-0.5 {
		t.Fatalf("菜单折起来了：%d 项、高 %.0f，整份是 %d 项、高 %.0f", len(m.Items), p.H, len(full.Items), whole.H)
	}
	for _, it := range m.Items {
		b := it.UnclippedBounds
		if b.Y < p.Y-0.5 || b.Y+b.H > p.Y+p.H+0.5 || b.H < full.Items[0].UnclippedBounds.H-0.5 {
			t.Fatalf("菜单项 %q 没整个露出来：%.0f..%.0f，菜单 %.0f..%.0f", it.Name, b.Y, b.Y+b.H, p.Y, p.Y+p.H)
		}
	}
}

// stubMenu 用于单测验证菜单结构（如 Danger 标记、分隔线整理与子菜单内容）。
type stubEntry struct {
	Label    string
	Sep      bool
	Disabled bool
	Danger   bool
	Why      string
	Tail     string // 右边灰着写的值
	Key      string // 写着的键
	Sub      []stubEntry
}

type stubMenu struct {
	items   []stubEntry
	hasItem bool
	wantSep bool
}

func (s *stubMenu) flushSep() {
	if s.hasItem && s.wantSep {
		s.items = append(s.items, stubEntry{Sep: true})
	}
	s.hasItem, s.wantSep = true, false
}

func (s *stubMenu) Item(label string) menuItem {
	s.flushSep()
	s.items = append(s.items, stubEntry{Label: label})
	return &stubItem{e: &s.items[len(s.items)-1]}
}

func (s *stubMenu) Separator() {
	if s.hasItem {
		s.wantSep = true
	}
}

func (s *stubMenu) Submenu(label string, build func(menu)) menuItem {
	s.flushSep()
	sub := &stubMenu{}
	build(sub)
	s.items = append(s.items, stubEntry{Label: label, Sub: sub.items})
	return &stubItem{e: &s.items[len(s.items)-1]}
}

type stubItem struct{ e *stubEntry }

func (i *stubItem) Disabled(d bool) menuItem   { i.e.Disabled = i.e.Disabled || d; return i }
func (i *stubItem) Checked(bool) menuItem      { return i }
func (i *stubItem) Trailing(v string) menuItem { i.e.Tail = v; return i }
func (i *stubItem) Keys(text string) menuItem  { i.e.Key = text; return i }
func (i *stubItem) Shortcut(mods wui.Modifiers, key wui.Key) menuItem {
	i.e.Key = keys.Label(mods, key)
	return i
}
func (i *stubItem) Why(why string) menuItem {
	if why != "" {
		i.e.Disabled, i.e.Why = true, why
	}
	return i
}
func (i *stubItem) Danger() menuItem   { i.e.Danger = true; return i }
func (i *stubItem) Do(func()) menuItem { return i }
