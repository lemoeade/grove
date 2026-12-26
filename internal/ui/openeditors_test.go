package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 打开的编辑器：默认没有；视图菜单打开后两组三个文档各一行、按组分开、灰字是目录（好几个仓库时前面有仓库名）；点行换组和标签，
// 悬停行上的 × 关掉它（那一格和标签条是同一个 tabClose：有改动没悬停是一个点），全部保存、收起、关闭全部（两组都关）；
// 再关掉开关就没了。
func TestOpenEditors(t *testing.T) {
	r0 := testutil.NewRepo(t, "oe")
	r0.Write("a.txt", "a\n")
	r0.Write("sub/b.go", "package sub\n")
	r0.Write("c.md", "# c\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().OpenFile(r, "sub/b.go", true)
	a.Ed().OpenFileSide(r, "c.md")
	wait("三个文件读进来", func() bool {
		tt.Frame()
		return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Buf(d) == nil })
	})
	if len(a.Ed().Groups()) != 2 {
		t.Fatalf("应该两组：%d", len(a.Ed().Groups()))
	}
	row := func(name string) string { return i18n.Tf("打开的编辑器 %s", name) }
	if shows(tt, "打开的编辑器") || shows(tt, row("a.txt")) {
		t.Fatal("默认不该有打开的编辑器")
	}
	a.Exec("view.openEditors")
	tt.Frame()
	tt.Frame()
	if !uitest.Settings(a).ShowOpenEditors || !shows(tt, "打开的编辑器") {
		t.Fatalf("视图菜单打开以后该有：%q", tt.Texts())
	}
	for _, s := range []string{"第 1 组", "第 2 组", row("a.txt"), row("b.go"), row("c.md"), "sub"} {
		if !shows(tt, s) {
			t.Errorf("没有 %q；texts=%q", s, tt.Texts())
		}
	}
	above(t, tt, "第 1 组", row("a.txt"))
	above(t, tt, row("b.go"), "第 2 组")
	above(t, tt, "第 2 组", row("c.md"))
	last, _ := tt.Find(row("c.md"))
	wait("文件树画出行", func() bool { tt.Frame(); _, ok := treeBox(a, 0); return ok })
	if tree, _ := treeBox(a, 0); tree.Y < last.Y+last.H {
		t.Errorf("文件树（%v）应在打开的编辑器（到 %.0f）下面", tree, last.Y+last.H)
	}

	// 键盘在第二组（c.md）；点 a.txt 那一行回到第一组的 a.txt，键盘给编辑器
	gs := a.Ed().Groups()
	if a.Ed().FocusedGroup() != gs[1] {
		t.Fatal("在侧边打开以后键盘该在第二组")
	}
	mustClick(t, tt, row("a.txt"))
	if a.Ed().FocusedGroup() != gs[0] || a.Ed().CurrentDoc() == nil || uitest.Rel(a.Ed().CurrentDoc()) != "a.txt" {
		t.Fatalf("点行没换到第一组的 a.txt：%v", a.Ed().CurrentDoc())
	}
	tt.Frame()
	uitest.Buf(a.Ed().CurrentDoc()).Edit(text.Edit{Text: "x"})
	tt.Frame()
	// 悬停 b.go 那一行，× 关掉它（标签条上它不是当前标签，× 只有这一个）
	hoverOn(t, tt, row("b.go"))
	mustClick(t, tt, i18n.Tf("关闭 %s", "b.go"))
	if slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Rel(d) == "sub/b.go" }) {
		t.Fatal("× 没关掉 b.go")
	}
	tt.Frame()
	if shows(tt, row("b.go")) {
		t.Error("关掉以后行还在")
	}

	save, all := "全部保存", "关闭全部标签（所有组）"
	tt.Move(700, 400)
	tt.Frame()
	tt.Frame()
	if shows(tt, save) || shows(tt, all) {
		t.Error("指针不在这一段的头上，按钮还画着")
	}
	hoverOn(t, tt, "打开的编辑器")
	mustClick(t, tt, save)
	if got, _ := os.ReadFile(filepath.Join(r0.Root, "a.txt")); !strings.Contains(string(got), "x") || a.Ed().DirtyDocs() != 0 {
		t.Fatalf("全部保存没写盘：%q，还有 %d 个没保存", got, a.Ed().DirtyDocs())
	}

	mustClick(t, tt, i18n.Tf("收起 %s", "打开的编辑器"))
	if !uitest.Layout(a).OpenEditorsFolded || shows(tt, row("a.txt")) {
		t.Fatal("收起以后行还在")
	}
	// 收着也写着有几个；有没保存的加一个点（标签条和别处的点不算：数多出来的）
	mustText(t, tt, "2")
	tt.Move(700, 400)
	tt.Frame()
	dots := func() (n int) {
		for _, e := range tt.AccessAll() {
			if e.Name == "有没保存的改动" {
				n++
			}
		}
		return n
	}
	was := dots()
	uitest.Buf(a.Ed().CurrentDoc()).Edit(text.Edit{Text: "y"})
	tt.Frame()
	if n := dots() - was; n != 2 { // 标签上一个、这一段的头上一个
		t.Errorf("收着又有没保存的，多了 %d 个点", n)
	}
	a.Exec("file.save")
	tt.Frame()
	if dots() != was {
		t.Error("保存以后点还在")
	}
	mustClick(t, tt, i18n.Tf("展开 %s", "打开的编辑器"))
	if !shows(tt, row("a.txt")) {
		t.Fatal("展开以后没有行")
	}

	hoverOn(t, tt, "打开的编辑器")
	mustClick(t, tt, all) // 两组都关（⌘K ⌘W 只关有键盘的那组）
	if n := len(a.Ed().AllDocs()); n != 0 {
		t.Fatalf("关闭全部以后还有 %d 个标签", n)
	}
	if shows(tt, row("a.txt")) || shows(tt, "第 1 组") {
		t.Error("关闭全部以后行还在")
	}
	mustText(t, tt, "没有打开的文件")
	mustRightClick(t, tt, "打开的编辑器")
	for _, want := range []string{"全部保存（没有打开的文件）", "关闭已保存的（没有打开的文件）", "关闭全部（没有打开的文件）", "隐藏这一段"} {
		if m := menuWithWhy(t, tt); !slices.Contains(m, want) {
			t.Errorf("什么也没开时右键没有 %q：%q", want, m)
		}
	}
	closeMenu(t, tt)

	a.Exec("view.openEditors")
	tt.Frame()
	if uitest.Settings(a).ShowOpenEditors || shows(tt, "打开的编辑器") {
		t.Error("再关掉开关以后还在")
	}
}

// 打开的编辑器头上的右键管所有组的标签：全部保存、关闭已保存的（改过的留着）、隐藏这一段。
func TestOpenEditorsMenu(t *testing.T) {
	r0 := testutil.NewRepo(t, "oemenu")
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		r0.Write(f, "x\n")
	}
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().ShowSidebar(workspace.ModeFiles)
	uitest.Settings(a).ShowOpenEditors = true
	first := a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().OpenFile(r, "b.txt", true)
	a.Ed().OpenFileSide(r, "c.txt")
	wait("读进来", func() bool {
		tt.Frame()
		return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Buf(d) == nil })
	})
	menu := func() []string {
		t.Helper()
		mustRightClick(t, tt, "打开的编辑器")
		return menuWithWhy(t, tt)
	}
	if m := menu(); !slices.Contains(m, "全部保存（都保存了）") || !slices.Contains(m, "关闭已保存的") {
		t.Errorf("都保存了时的右键：%q", m)
	}
	closeMenu(t, tt)
	uitest.Buf(first).Edit(text.Edit{Text: "y"}) // 键盘在第二组，改过的在第一组
	tt.Frame()
	mustRightClick(t, tt, "打开的编辑器")
	if err := chooseMenu(t, tt, "关闭已保存的"); err != nil {
		t.Fatal(err)
	}
	if ds := a.Ed().AllDocs(); len(ds) != 1 || ds[0] != first {
		t.Fatalf("两组里该只剩改过的 a.txt：%d 个", len(ds))
	}
	tt.Frame()
	if m := menu(); !slices.Contains(m, "关闭已保存的（都有没保存的改动）") {
		t.Errorf("只剩改过的时的右键：%q", m)
	}
	if err := chooseMenu(t, tt, "全部保存"); err != nil {
		t.Fatal(err)
	}
	if n := a.Ed().DirtyDocs(); n != 0 {
		t.Errorf("还有 %d 个没保存", n)
	}
	mustRightClick(t, tt, "打开的编辑器")
	if err := chooseMenu(t, tt, "隐藏这一段"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if uitest.Settings(a).ShowOpenEditors || shows(tt, "打开的编辑器") {
		t.Error("隐藏以后还在")
	}
}

// 打开的编辑器最多露 9 行半，再多在段里滚，下面的文件树不被挤走；换到露不全的标签就滚到它，自己滚开了不拉回来。
func TestOpenEditorsCap(t *testing.T) {
	r0 := testutil.NewRepo(t, "oecap")
	for i := range 12 {
		r0.Write(fmt.Sprintf("f%02d.txt", i), "x\n")
	}
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().ShowSidebar(workspace.ModeFiles)
	for i := range 12 {
		a.Ed().OpenFile(r, fmt.Sprintf("f%02d.txt", i), true)
	}
	uitest.Settings(a).ShowOpenEditors = true
	wait("文件树画出行", func() bool { tt.Frame(); _, ok := treeBox(a, 0); return ok })
	tt.Frame()
	top, ok1 := tt.Find(i18n.Tf("收起 %s", "打开的编辑器"))
	tree, ok2 := treeBox(a, 0) // 文件树的第一行
	rowH := treeOf(a).rowHeight()
	if !ok1 || !ok2 || rowH <= 0 {
		t.Fatalf("没找到这一段的头或文件树的第一行（行高 %v）：%q", rowH, tt.Texts())
	}
	from, to := top.Y+top.H/2+sideHeadH/2, tree.Y // 头下面到文件树
	if h := to - from; h < rowH*app.OpenEditorsMax || h > rowH*app.OpenEditorsMax+16 {
		t.Errorf("12 个标签这一段高 %.0f（行高 %.0f，该是 9 行半）", h, rowH)
	}
	// 一行整个露着
	whole := func(name string) bool {
		rc, ok := tt.Find(i18n.Tf("打开的编辑器 %s", name))
		return ok && rc.Y >= from-1 && rc.Y+rc.H <= from+rowH*app.OpenEditorsMax+1
	}
	if !whole("f11.txt") || whole("f00.txt") {
		t.Error("一展开该滚到当前的 f11.txt")
	}
	a.Ed().SelectDoc(0)
	tt.Frame()
	tt.Frame()
	if !whole("f00.txt") || whole("f11.txt") {
		t.Error("换到 f00.txt 以后该滚回顶上")
	}
	tt.Scroll(top.X+20, from+rowH, 0, 1000)
	tt.Frame()
	a.Ed().CloseDoc(a.Ed().AllDocs()[5]) // 自己滚开以后关了别的：不拉回当前的
	tt.Frame()
	tt.Frame()
	if whole("f00.txt") || !whole("f11.txt") {
		t.Error("关别的标签把列表拉回去了")
	}
}

// 点"打开的编辑器"里的一行键盘给编辑器，直接打得了字。
func TestOpenEditorsType(t *testing.T) {
	r0 := testutil.NewRepo(t, "oe")
	r0.Write("a.txt", "a\n")
	r0.Write("b.txt", "b\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	a.Ed().ShowSidebar(workspace.ModeFiles)
	d := a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().OpenFileSide(r, "b.txt")
	wait("读进来", func() bool { tt.Frame(); return uitest.Buf(d) != nil })
	uitest.Settings(a).ShowOpenEditors = true
	tt.Frame()
	mustClick(t, tt, i18n.Tf("打开的编辑器 %s", "a.txt"))
	tt.Frame()
	tt.Type("x")
	tt.Frame()
	if a.Ed().DirtyDocs() != 1 {
		t.Fatalf("在编辑器里打了字该有一个没保存的：%d", a.Ed().DirtyDocs())
	}
}

// 写死在文案里的键跟着 keybindings.json 走：快速打开改成 ⌃P，标题栏和起始页上都写 ⌃P、不再写 ⌘P；去掉键就都不写，
// 不留空括号。保存改成 ⌃S，改过的文件状态栏“未保存 · ⌃S”、设置文档的横幅和“没应用 · ⌃S”跟着变。
func TestHintsFollowKeys(t *testing.T) {
	r0 := testutil.NewRepo(t, "hints")
	r0.Write("a.txt", "a\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	winOf(a.W).bareStart = false // 起始页的命令后面写着键
	p := a.Prefs().KeybindingsPath()
	t.Cleanup(func() {
		os.Remove(p)
		a.Prefs().LoadKeybindings()
	})
	a.Repos().RefreshRepo(uitest.Repos(a)[0], app.WhyManual)
	wait("git status", uitest.Idle(uitest.Repos(a)[0]))
	tt.Frame()
	written := func(key string) (n int) {
		for _, s := range tt.Texts() {
			if s == key {
				n++
			}
		}
		return n
	}
	if written("⌘P") != 2 {
		t.Fatalf("默认键该写在标题栏和起始页上：%q", tt.Texts())
	}
	a.Prefs().SetKeybinding(app.Find("file.quickOpen"), wui.Ctrl, wui.KeyP)
	tt.Frame()
	if written("⌃P") != 2 || written("⌘P") != 0 {
		t.Fatalf("改成 ⌃P 以后：%q", tt.Texts())
	}
	a.Prefs().SetKeybinding(app.Find("file.quickOpen"), 0, 0)
	tt.Frame()
	if written("⌃P") != 0 || written("⌘P") != 0 || !tt.HasText("快速打开…") {
		t.Fatalf("去掉键以后：%q", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, "（）") || strings.Contains(s, "或  按") {
			t.Errorf("留了空的键：%q", s)
		}
	}

	a.Prefs().SetKeybinding(app.Find("file.save"), wui.Ctrl, wui.KeyS)
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "a.txt", true)
	wait("a.txt 读进来", func() bool { tt.Frame(); return uitest.Buf(d) != nil })
	mustClick(t, tt, "编辑 a.txt")
	tt.Type("新")
	tt.Frame()
	if !d.Modified() || !shows(tt, "未保存 · ⌃S") || shows(tt, "未保存 · ⌘S") {
		t.Errorf("改过的文件状态栏没跟着 ⌃S：modified=%v %q", d.Modified(), tt.Texts())
	}
	a.Prefs().OpenSettingsDoc()
	tt.Frame()
	if d = a.Ed().CurrentDoc(); d == nil {
		t.Fatal("设置文档没开")
	}
	if !hasPrefixText(tt, "这是 state.json 里的 settings；⌃S 保存即生效") || hasPrefixText(tt, "这是 state.json 里的 settings；⌘S") {
		t.Errorf("设置文档横幅没跟着 ⌃S：%q", tt.Texts())
	}
	tt.Type(" ")
	tt.Frame()
	if !shows(tt, "没应用 · ⌃S") || shows(tt, "没应用 · ⌘S") {
		t.Errorf("设置文档的状态没跟着 ⌃S：%q", tt.Texts())
	}
	a.Prefs().SetKeybinding(app.Find("file.save"), 0, 0)
	tt.Frame()
	if !shows(tt, "没应用") || !hasPrefixText(tt, "这是 state.json 里的 settings；保存即生效") {
		t.Errorf("去掉保存键以后该只写“没应用”、横幅不带键：%q", tt.Texts())
	}
}
