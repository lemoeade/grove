package ui

import (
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

// TestCompareMenu：文件行右键"选择以进行比较"，别的文件右键多出"与 a.go 比较"（同一个文件上没有），选了开成比较标签、
// 标签条有上 / 下一处和"在编辑器中打开左边的文件"，两边的名字在各自那栏上面，右边是文件的能改、不写只读；剪贴板空着"与剪贴板比较"说一声，
// 有字时开成“文件 ↔ 剪贴板”；多选正好两个文件有"比较这两个文件"，三个没有。
func TestCompareMenu(t *testing.T) {
	r0 := testutil.NewRepo(t, "cmpui")
	r0.Write("a.go", "package a\n\nvar x = 1\n")
	r0.Write("b.go", "package a\n\nvar x = 2\n")
	r0.Write("c.go", "package a\n")
	r0.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	clip := ""
	a.W.Proc.ReadClipboard = func() string { return clip }
	a.Ed().ShowSidebar(workspace.ModeFiles)
	r := uitest.Repos(a)[0]
	if !uitest.RepoExpanded(r) {
		a.Tree().ToggleRepo(r)
	}
	a.Repos().RefreshRepo(r, app.WhyManual)
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.AllLoaded(a)() && uitest.Files(r).Loaded && tt.HasText("c.go") })

	menu := func(name string) []string {
		t.Helper()
		if err := rightClickRow(tt, name); err != nil {
			t.Fatalf("右键 %q: %v", name, err)
		}
		tt.Frame()
		if slices.Contains(shownMenu(t, tt), "更多") { // 比较的几项在"更多"里，多选的菜单没有它
			if err := chooseMenu(t, tt, "更多"); err != nil {
				t.Fatal(err)
			}
		}
		m := shownMenu(t, tt)
		closeMenu(t, tt)
		tt.Frame()
		return m
	}
	if m := menu("a.go"); !slices.Contains(m, "选择以进行比较") || !slices.Contains(m, "与剪贴板比较") || slices.ContainsFunc(m, func(s string) bool { return strings.HasPrefix(s, "与 ") && s != "与剪贴板比较" }) {
		t.Fatalf("没选过时的菜单 %q", m)
	}
	mustRightClickRow(t, tt, "a.go", "更多", "与剪贴板比较")
	if !tt.HasText("剪贴板是空的") || len(uitest.Docs(a)) != 0 {
		t.Errorf("剪贴板空着：toast %q，标签 %d", uitest.Toast(a), len(uitest.Docs(a)))
	}
	mustRightClickRow(t, tt, "a.go", "更多", "选择以进行比较")
	if a.Tree().CompareSelName() != "a.go" {
		t.Fatalf("已选 %q", a.Tree().CompareSelName())
	}
	if m := menu("a.go"); slices.Contains(m, "与 a.go 比较") {
		t.Errorf("同一个文件上不该有与 a.go 比较：%q", m)
	}
	mustRightClickRow(t, tt, "b.go", "更多", "与 a.go 比较")
	d := a.Ed().CurrentDoc()
	if d == nil || uitest.Kind(d) != docs.Compare || uitest.Title(d) != "a.go ↔ b.go" {
		t.Fatalf("当前标签 %+v", d)
	}
	wait("比较标签", func() bool { return uitest.DiffModel(d) != nil && tt.HasText("a.go") && tt.HasText("b.go") })
	if tt.HasText("只读") {
		t.Errorf("右边是文件的比较能改，不该写只读：%q", tt.Texts())
	}
	mustText(t, tt, "a.go ↔ b.go")
	for _, tip := range []string{app.Tip("上一处改动", "diff.prevHunk"), app.Tip("下一处改动", "diff.nextHunk"), "在编辑器中打开左边的文件"} {
		if _, ok := tt.Find(tip); !ok {
			t.Errorf("标签条上没有 %q", tip)
		}
	}

	clip = "package a\n\nvar x = 3\n"
	a.Exec("file.closeAll")
	tt.Frame()
	mustRightClickRow(t, tt, "c.go", "更多", "与剪贴板比较")
	wait("和剪贴板比", func() bool { return tt.HasText("剪贴板") && tt.HasText("c.go ↔ 剪贴板") })

	a.Exec("file.closeAll")
	tt.Frame()
	clickRow(tt, "a.go")
	tt.Frame()
	clickRowWith(tt, wui.Cmd, "c.go")
	tt.Frame()
	mustRightClickRow(t, tt, "c.go", "比较这两个文件")
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Title(d) != "a.go ↔ c.go" {
		t.Fatalf("比较这两个文件：%+v", d)
	}
	a.Exec("file.closeAll")
	tt.Frame()
	clickRowWith(tt, wui.Cmd, "b.go")
	tt.Frame()
	if m := menu("b.go"); slices.Contains(m, "比较这两个文件") {
		t.Errorf("选了三个不该有比较这两个文件：%q", m)
	}
}
