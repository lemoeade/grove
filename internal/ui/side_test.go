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
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 在侧边打开（"拆分"子菜单见 TestSplitTab）：文件行右键"在侧边打开"分成左右两组、新文件在右、键盘在右；⌥点在侧边打开（固定），
// 进现有的右组；⌘点多选不受影响；⌥回车把选中的都在侧边打开（不当回车）。
func TestOpenToSide(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, n := range []string{"b.txt", "c.txt", "d.txt", "e.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte(n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	uitest.Settings(a).TreeNoFollow = true // 下面点左边的编辑器会换当前标签，跟随会把树的选中换成 README.md
	a.Ed().ShowSidebar(workspace.ModeFiles)
	if !uitest.RepoExpanded(r) {
		a.Tree().ToggleRepo(r)
	}
	a.Repos().RefreshRepo(r, app.WhyManual)
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.AllLoaded(a)() && uitest.Files(r).Loaded && tt.HasText("e.txt") })
	readme := a.Ed().OpenFile(r, "README.md", true)
	wait("README 读好", func() bool { return uitest.Buf(readme) != nil })
	tt.Frame()

	doc := func(rel string) *docs.Doc {
		for _, d := range a.Ed().AllDocs() {
			if uitest.Rel(d) == rel {
				return d
			}
		}
		return nil
	}
	expect := func(what string, want ...[]string) {
		t.Helper()
		got := groupTitles(a)
		if !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("%s：%q，想要 %q", what, got, want)
		}
	}

	// 右键"在侧边打开"：左右两组，新文件在右，键盘在右
	mustRightClickRow(t, tt, "a.txt", "在侧边打开")
	expect("右键在侧边打开", []string{"README.md"}, []string{"a.txt"})
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "a.txt" || !uitest.Pinned(d) || a.Ed().FocusedGroup() != uitest.EdGroup(uitest.EdB(uitest.EdRoot(a))) {
		t.Fatalf("在侧边打开后当前 %+v", d)
	}
	// ⌥点：不预览，固定标签进现有的右组
	if err := clickRowWith(tt, wui.Alt, "b.txt"); err != nil {
		t.Fatalf("⌥点 b.txt: %v", err)
	}
	tt.Frame()
	tt.Frame()
	expect("⌥点", []string{"README.md"}, []string{"a.txt", "b.txt"})
	if d := doc("b.txt"); d == nil || !uitest.Pinned(d) || a.Ed().CurrentDoc() != d {
		t.Fatalf("⌥点后 b.txt：%+v", d)
	}
	// 回到左组，再⌘点：照旧是多选，不开文件（文件树拿到键盘）
	a.Ed().FocusGroup(uitest.EdGroup(uitest.EdA(uitest.EdRoot(a))))
	tt.Frame()
	for _, n := range []string{"c.txt", "d.txt"} {
		if err := clickRowWith(tt, wui.Cmd, n); err != nil {
			t.Fatalf("⌘点 %s: %v", n, err)
		}
		tt.Frame()
	}
	var chosen []string
	for _, row := range a.Tree().ChosenRows() {
		chosen = append(chosen, row.Path)
	}
	if !slices.Equal(chosen, []string{"b.txt", "c.txt", "d.txt"}) || len(a.Ed().AllDocs()) != 3 || a.Ed().FocusedGroup() != uitest.EdGroup(uitest.EdA(uitest.EdRoot(a))) {
		t.Fatalf("⌘点：选中 %q，标签 %q", chosen, groupTitles(a))
	}
	// ⌥回车：选中的都进左组旁边的右组，开着的 b.txt 只是选中，最后一个当前
	tt.Key(wui.Alt, wui.KeyEnter)
	tt.Frame()
	expect("⌥回车", []string{"README.md"}, []string{"a.txt", "b.txt", "c.txt", "d.txt"})
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "d.txt" || a.Ed().FocusedGroup() != uitest.EdGroup(uitest.EdB(uitest.EdRoot(a))) {
		t.Fatalf("⌥回车后当前 %+v", d)
	}
	wait("都读好", func() bool {
		return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Buf(d) == nil })
	})
	tt.Frame()
}

// 标签右键"拆分"在"固定标签"上面，四个方向都能分，放不下的方向灰，组里只有它一个时整项灰。
// 点左边的编辑器键盘回到左组。
func TestSplitTab(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, n := range []string{"b.txt", "c.txt", "d.txt", "e.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte(n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.AllLoaded(a))
	readme := a.Ed().OpenFile(r, "README.md", true)
	for _, n := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		a.Ed().FocusGroup(a.Ed().GroupOf(readme))
		a.Ed().OpenFileSide(r, n)
	}
	wait("都读好", func() bool {
		return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Buf(d) == nil })
	})
	tt.Frame()
	doc := func(rel string) *docs.Doc {
		for _, d := range a.Ed().AllDocs() {
			if uitest.Rel(d) == rel {
				return d
			}
		}
		return nil
	}
	expect := func(what string, want ...[]string) {
		t.Helper()
		got := groupTitles(a)
		if !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("%s：%q，想要 %q", what, got, want)
		}
	}

	expect("在侧边打开四个", []string{"README.md"}, []string{"a.txt", "b.txt", "c.txt", "d.txt"})
	mustClickRow(t, tt, "编辑 README.md")
	tt.Frame()
	if a.Ed().FocusedGroup() != uitest.EdGroup(uitest.EdA(uitest.EdRoot(a))) {
		t.Fatalf("点左边的编辑器后键盘不在左组")
	}
	a.Ed().FocusGroup(a.Ed().GroupOf(doc("d.txt")))
	tt.Frame()

	// 标签右键：d.txt 向右分出去（编辑器右键照 VS Code 没有拆分）
	mustRightClickRow(t, tt, "标签 d.txt", "拆分", "向右拆分")
	expect("标签右键向右拆分", []string{"README.md"}, []string{"a.txt", "b.txt", "c.txt"}, []string{"d.txt"})
	// 标签右键："拆分"和"在另一组里再开一份"挨着；c.txt 已经固定了，没有"固定标签"；这组太窄，向左灰；向下分
	if err := rightClickRow(tt, "标签 c.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m := shownMenu(t, tt); !slices.Contains(m, "拆分") || slices.Index(m, "在另一组里再开一份") != slices.Index(m, "拆分")+1 || slices.Contains(m, "固定标签") {
		t.Fatalf("标签菜单：%q", m)
	}
	if err := chooseMenu(t, tt, "拆分", "向左拆分"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("太窄时向左拆分：%v", err)
	}
	if err := chooseMenu(t, tt, "拆分", "向下拆分"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	expect("向下拆分", []string{"README.md"}, []string{"a.txt", "b.txt"}, []string{"c.txt"}, []string{"d.txt"})
	mustRightClickRow(t, tt, "标签 b.txt", "拆分", "向上拆分")
	expect("向上拆分", []string{"README.md"}, []string{"b.txt"}, []string{"a.txt"}, []string{"c.txt"}, []string{"d.txt"})
	if a.Ed().CurrentDoc() != doc("b.txt") {
		t.Fatalf("向上拆分后当前 %v", uitest.Title(a.Ed().CurrentDoc()))
	}
	// 组里只有它一个：整项灰
	if err := rightClickRow(tt, "标签 a.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	split := "拆分（" + a.Ed().SplitWhy(doc("a.txt"), app.SideRight) + "）"
	if err := chooseMenu(t, tt, split, "向右拆分"); err == nil || !strings.Contains(err.Error(), "is disabled") {
		t.Fatalf("一个标签时%s：%v", split, err)
	}
	closeMenu(t, tt)
	// 向左：左边那组再开一个，把它分到左边
	a.Ed().FocusGroup(a.Ed().GroupOf(readme))
	e := a.Ed().OpenFile(r, "e.txt", true)
	wait("e.txt 读好", func() bool { return uitest.Buf(e) != nil })
	tt.Frame()
	mustRightClickRow(t, tt, "标签 e.txt", "拆分", "向左拆分")
	expect("向左拆分", []string{"e.txt"}, []string{"README.md"}, []string{"b.txt"}, []string{"a.txt"}, []string{"c.txt"}, []string{"d.txt"})
	if a.Ed().CurrentDoc() != e {
		t.Fatalf("向左拆分后当前 %v", uitest.Title(a.Ed().CurrentDoc()))
	}
	accessCheck(t, tt, "六组")
}
