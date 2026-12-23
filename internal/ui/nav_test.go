package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 面包屑和后退 / 前进：仓库段的菜单列出顶层、从子菜单打开文件；目录段"在文件树里显示"；
// 文件段点了在树里选中它；⌃- / ⌃⇧- 和标题栏的 ‹ › 在打开过的位置间来回。
func TestBreadcrumbAndNav(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	ws := testutil.NamedWorkspace(t, "nav", root) // 和仓库不同名：面包屑有仓库那一段
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "guide.md"), []byte("# 指南\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Ed().OpenFile(r, "README.md", true)
	wait("README 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	a.Tree().EnsureFiles(r)
	wait("文件列表", func() bool { return uitest.Files(r).Loaded })
	tt.Frame()

	// 仓库段：菜单里是"在文件树里显示""在此打开终端"、子目录（子菜单）和顶层文件
	mustClick(t, tt, "位置 demo")
	menu := tt.Menu()
	if want := []string{"在文件树里显示", "在此打开终端", "-", "docs", "a.txt", "README.md", "u.txt"}; !slices.Equal(menu, want) {
		t.Fatalf("仓库段的菜单 %q，要 %q", menu, want)
	}
	if err := tt.ChooseMenuItem("docs", "guide.md"); err != nil {
		t.Fatal(err)
	}
	wait("guide.md 打开", func() bool {
		d := a.Ed().CurrentDoc()
		return d != nil && uitest.Rel(d) == "docs/guide.md" && uitest.Buf(d) != nil
	})
	if !uitest.Pinned(a.Ed().CurrentDoc()) {
		t.Error("从面包屑菜单打开应固定")
	}
	tt.Frame()

	// 目录段：在文件树里显示 → 侧栏切到文件，选中并展开 docs
	uitest.SetSidebar(a, false)
	mustClick(t, tt, "位置 demo/docs")
	if err := tt.ChooseMenuItem("在文件树里显示"); err != nil {
		t.Fatalf("%v；菜单=%q", err, tt.Menu())
	}
	tt.Frame()
	if row, ok := a.Tree().TreeRowAt(uitest.TreeSel(a)); !ok || !row.Dir || row.Path != "docs" || !row.Open || !uitest.Sidebar(a) {
		t.Fatalf("目录段没在树里显示 docs：%+v sidebar=%v", row, uitest.Sidebar(a))
	}
	// 文件段：点了在树里选中这个文件
	mustClick(t, tt, "位置 demo/docs/guide.md")
	if row, _ := a.Tree().TreeRowAt(uitest.TreeSel(a)); row.Path != "docs/guide.md" || row.Dir {
		t.Fatalf("文件段没在树里选中它：%+v", row)
	}

	// 后退 / 前进：快捷键和标题栏按钮
	back, fwd := app.Tip("后退", "nav.back"), app.Tip("前进", "nav.forward")
	at := func(rel string) {
		t.Helper()
		tt.Frame()
		if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != rel {
			t.Fatalf("应在 %s，现在 %+v", rel, d)
		}
	}
	tt.Key(wui.Ctrl, wui.KeyMinus)
	at("README.md")
	tt.Key(wui.Ctrl|wui.Shift, wui.KeyMinus)
	at("docs/guide.md")
	mustClick(t, tt, back)
	at("README.md")
	mustClick(t, tt, fwd)
	at("docs/guide.md")
	if a.Ed().CanForward() {
		t.Error("走到头了还能前进")
	}

	// 目录多于两层：中间的收成"…"，它的菜单列出收起的目录
	deep := filepath.Join(root, "x", "y", "z", "w")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "deep.md"), []byte("深\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Ed().OpenPath(filepath.Join(deep, "deep.md"))
	tt.Frame()
	for _, s := range []string{"位置 demo/x", "位置 省略的目录", "位置 demo/x/y/z/w", "位置 demo/x/y/z/w/deep.md"} {
		mustText(t, tt, s)
	}
	if hasLabel(tt, "位置 demo/x/y") || hasLabel(tt, "位置 demo/x/y/z") {
		t.Fatalf("中间的目录没收起来：%q", tt.Texts())
	}
	a.Tree().LoadFiles(uitest.Repos(a)[0])
	wait("文件列表", func() bool { return uitest.Files(uitest.Repos(a)[0]).Dir("x/y/z") != nil })
	mustClick(t, tt, "位置 省略的目录")
	if menu := tt.Menu(); !slices.Equal(menu, []string{"y", "z"}) {
		t.Fatalf("… 的菜单 %q", menu)
	}
	if err := tt.ChooseMenuItem("z", "在文件树里显示"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if row, _ := a.Tree().TreeRowAt(uitest.TreeSel(a)); !row.Holds("x/y/z") || !row.Dir { // x/y/z/w 合并成一行，选中那一行
		t.Fatalf("… → z → 在文件树里显示 选中的是 %+v", row)
	}
}

// 工作区就是一个同名的仓库时，面包屑从目录写起：仓库名左边的工作区按钮上已经有了。再加一个仓库就写出来。
func TestCrumbOneRepo(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	other := testutil.NewRepo(t, "other")
	for _, two := range []bool{false, true} {
		if two {
			ws = testutil.Workspace(t, root, other.Root)
		}
		a, tt, _ := newUI(t, ws, "")
		a.Ed().OpenFile(uitest.Repos(a)[0], "docs/guide.md", true)
		tt.Frame()
		tt.Frame()
		dir, ok := tt.Find("位置 demo/docs")
		if !ok || hasLabel(tt, "位置 demo") != two {
			t.Fatalf("两个仓库 %v：目录段 %v，仓库段 %v；%q", two, ok, hasLabel(tt, "位置 demo"), tt.Texts())
		}
		ink := 0 // 目录段前面还有几个分隔符
		for _, s := range tt.Texts() {
			if s == "›" {
				ink++
			}
		}
		if want := map[bool]int{false: 1, true: 2}[two]; ink != want {
			t.Errorf("两个仓库 %v：%d 个分隔符，要 %d", two, ink, want)
		}
		if nav, _ := tt.Find("前进（⌃⇧-）"); dir.X < nav.X+nav.W {
			t.Errorf("目录段 %v 压着前进按钮 %v", dir, nav)
		}
	}
}

// hasLabel 是界面上有没有正好是 s 的文字或标签。
func hasLabel(tt *uitest.Tester, s string) bool { return slices.Contains(tt.Texts(), s) }

// 面包屑的目录菜单在很宽的目录树上也有数：mygo 的子菜单是建菜单时一起建的，菜单开着时每帧整个重建，
// 两层 × 每层 80 项不设总数能到上百万项。连子菜单一共不超过 crumbMenuTotal 项，第一层的子目录照样是子菜单；
// 分不够的第二层子目录是一项，选了在文件树里显示。
func TestBreadcrumbMenuBounded(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	ws := testutil.NamedWorkspace(t, "nav", root)
	const n = 45
	for i := range n {
		for j := range n {
			dir := filepath.Join(root, fmt.Sprintf("d%02d", i), fmt.Sprintf("s%02d", j))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for k := range 2 {
				os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", k)), nil, 0o644)
			}
		}
	}
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Ed().OpenFile(r, "README.md", true)
	wait("README 打开", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	a.Tree().EnsureFiles(r)
	wait("文件列表", func() bool { return uitest.Files(r).Loaded })
	tt.Frame()

	// 一个只放这个菜单的小窗口：建一次菜单放了几项（连子菜单）
	items := 0
	mt := newTester(t, func() {
		live(nil, nil, func(*winHook) {
			menuButton(wui.Button("菜单"), func(m menu) {
				items = (&ctxMenus{ed: a.Ed(), term: a.Term(), tree: a.Tree(), focus: a.Win()}).dirMenu(m, r, "", 0, crumbMenuTotal)
			})
		})
	}, 200, 100)
	mt.Frame()
	if err := mt.Click("菜单"); err != nil {
		t.Fatal(err)
	}
	mt.Frame()
	if items == 0 || items > crumbMenuTotal {
		t.Errorf("仓库段的菜单连子菜单放了 %d 项，不该超过 %d", items, crumbMenuTotal)
	}

	mustClick(t, tt, "位置 demo")
	// 第一层的目录照样是子菜单；它下面的 45 个目录分不够项，不再有子菜单，选了在文件树里显示
	if err := tt.ChooseMenuItem("d00", "s00/"); err != nil {
		t.Fatalf("第一层的目录该是子菜单：%v；菜单 %q", err, tt.Menu())
	}
	tt.Frame()
	if row, ok := a.Tree().TreeRowAt(uitest.TreeSel(a)); !ok || !row.Dir || row.Path != "d00/s00" {
		t.Errorf("该在文件树里显示 d00/s00：%+v", row)
	}
}

// 面包屑的文件名（和它前面的图标）上点右键是标签的那个菜单，仓库外的文件也有。
func TestBreadcrumbTabMenu(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	open := func(abs string) {
		t.Helper()
		a.Ed().OpenPath(abs)
		wait(filepath.Base(abs)+" 打开", func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && d.Name() == filepath.Base(abs) && uitest.Ready(d)
		})
		tt.Frame()
		tt.Frame()
	}
	menuAt := func(x, y float32) []string {
		t.Helper()
		tt.RightClickAt(x, y)
		tt.Frame()
		menu := slices.Clone(shownMenu(t, tt))
		tt.CloseMenu()
		tt.Frame()
		return menu
	}
	out := filepath.Join(t.TempDir(), "外面.txt")
	if err := os.WriteFile(out, []byte("外面\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ abs, crumb string }{{filepath.Join(root, "a.txt"), "位置 demo/a.txt"}, {out, out}} {
		open(c.abs)
		tab, ok := tt.Find("标签 " + filepath.Base(c.abs))
		at, ok2 := tt.Find(c.crumb)
		if !ok || !ok2 {
			t.Fatalf("没有标签或面包屑：%q", tt.Texts())
		}
		want := menuAt(tab.X+tab.W/2, tab.Y+tab.H/2)
		if !slices.Contains(want, "关闭其他") {
			t.Fatalf("标签的菜单 %q", want)
		}
		if got := menuAt(at.X+at.W/2, at.Y+at.H/2); !slices.Equal(got, want) {
			t.Errorf("%s：文件名上是 %q，标签上是 %q", c.crumb, got, want)
		}
		if got := menuAt(at.X-iconRow/2, at.Y+at.H/2); !slices.Equal(got, want) {
			t.Errorf("%s：图标上是 %q，标签上是 %q", c.crumb, got, want)
		}
	}
	mustRightClick(t, tt, out, "关闭")
	if d := a.Ed().CurrentDoc(); d == nil || d.Name() != "a.txt" {
		t.Errorf("从面包屑关掉之后当前是 %v", d)
	}
}

// 打开的是文件夹：工作区菜单最后两项说的是文件夹，不是"工作区文件"。
func TestWsMenuFolder(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	a, tt, _ := newUI(t, root, "")
	shown, copied := "", ""
	uitest.OnInFinder(a, func(p string) { shown = p })
	a.W.Proc.CopyText = func(s string) { copied = s }
	name := "工作区 " + a.Ws.WsName()
	mustClick(t, tt, name)
	menu := shownMenu(t, tt)
	if n := len(menu); n < 2 || !slices.Equal(menu[n-2:], []string{"在 Finder 中显示", "复制路径"}) {
		t.Fatalf("菜单最后两项：%q", menu)
	}
	choose(t, tt, "在 Finder 中显示")
	mustClick(t, tt, name)
	choose(t, tt, "复制路径")
	if want := uitest.WsPath(a); shown != want || copied != want {
		t.Errorf("显示 %q，复制 %q，要 %q", shown, copied, want)
	}
}
