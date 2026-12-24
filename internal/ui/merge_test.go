package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// mergeUI 在合并到一半、c.txt 有冲突的临时仓库上开界面，侧栏是 Git 栏，状态读好。
func mergeUI(t *testing.T, base, ours, theirs string) (*app.App, *app.Repo, *uitest.Tester, func(string, func() bool)) {
	t.Helper()
	repo := testutil.ConflictRepo(t, "merge", "c.txt", base, ours, theirs)
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if uitest.Status(r).Conflicts != 1 {
		t.Fatalf("应有 1 个冲突: %+v", uitest.Status(r))
	}
	return a, r, tt, wait
}

// 冲突条：第几处、用我的之后剩一处、下一处挪光标、⌃⌥2 用他们的、全部用我的先问；都解决了换成"标记为已解决"，
// 点了保存并暂存，条就没了。
func TestMergeBar(t *testing.T) {
	a, r, tt, wait := mergeUI(t, "a\n2\n3\n4\n5\n6\n7\nz\n",
		"a\n我的二\n3\n4\n5\n6\n我的七\nz\n", "a\n他们的二\n3\n4\n5\n6\n他们的七\nz\n")
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return uitest.Buf(d) != nil })
	tt.Frame()
	mustText(t, tt, "第 1 / 2 处冲突")
	mustText(t, tt, "2 处冲突") // 状态栏
	if !d.UsingEd() {
		t.Fatal("有冲突块时没用 ged 的编辑器")
	}
	if backs, bars := conflictPaint(d); backs != 2*5 || bars != 2 {
		t.Errorf("冲突块没染色: %d 行底色、%d 道红条", backs, bars)
	}
	accessCheck(t, tt, "冲突条")

	mustClick(t, tt, "全部用我的")
	mustText(t, tt, "2 处冲突全部用我的？")
	mustClick(t, tt, "取消")
	if len(d.ConflictBlocks()) != 2 {
		t.Fatal("取消了还是改了")
	}

	mustClick(t, tt, "用我的")
	mustText(t, tt, "第 1 / 1 处冲突")
	if got := uitest.Line(d, 1); got != "我的二" {
		t.Errorf("用我的之后第 2 行是 %q", got)
	}
	mustClick(t, tt, "下一处冲突")
	if left := d.ConflictBlocks(); len(left) != 1 || d.CaretPos().Line != uitest.BlockStart(left[0]) {
		t.Errorf("下一处: 光标在第 %d 行，块 %+v", d.CaretPos().Line, left)
	}

	// 键盘在编辑器里：⌃⌥2 用他们的（编辑器的 OnInput 接 ⌃⌥ 的键）
	if !tt.Focused("编辑 c.txt") {
		mustClick(t, tt, "编辑 c.txt")
		a.Ops().GoToConflict(d, 1)
		tt.Frame()
	}
	tt.Key(wui.Ctrl|wui.Alt, wui.Key2)
	tt.Frame()
	if got := uitest.Text(d); got != "a\n我的二\n3\n4\n5\n6\n他们的七\nz\n" {
		t.Fatalf("⌃⌥2 之后 %q", got)
	}
	mustText(t, tt, "冲突标记都处理完了")
	if backs, bars := conflictPaint(d); backs != 0 || bars != 0 {
		t.Error("没有块了底色还在")
	}
	accessCheck(t, tt, "冲突标记都处理完了")

	mustClick(t, tt, "标记为已解决")
	wait("暂存", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 0 })
	tt.Frame()
	if d.Modified() || uitest.Status(r).Staged != 1 || shows(tt, "冲突标记都处理完了") {
		t.Errorf("标记后: 没保存 %v，%+v", d.Modified(), uitest.Status(r))
	}
}

// 编辑器的右键菜单开着时，别的程序（agent、合并工具）在磁盘上解决了前面一处：点"用他们的"换的还是光标所在的那处，不是
// 按原来的序号数到的下一处。
func TestMergeMenuAfterReload(t *testing.T) {
	a, r, tt, wait := mergeUI(t, "甲\n2\n3\n4\n5\n乙\n2\n3\n4\n5\n丙\n2\n",
		"我的甲\n2\n3\n4\n5\n我的乙\n2\n3\n4\n5\n我的丙\n2\n", "他们的甲\n2\n3\n4\n5\n他们的乙\n2\n3\n4\n5\n他们的丙\n2\n")
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return uitest.Buf(d) != nil && len(d.ConflictBlocks()) == 3 })
	a.Ops().GoToConflict(d, 1) // 打开时光标在第一处
	tt.Frame()
	if i := a.Ops().ConflictAtCursor(d); i != 1 {
		t.Fatalf("光标在第 %d 处", i)
	}
	if err := tt.Focus("编辑 c.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Key(wui.Shift, wui.KeyF10)
	tt.Frame()
	shownMenu(t, tt)

	first := d.ConflictBlocks()[0]
	lines := strings.SplitAfter(uitest.Text(d), "\n")
	rest := strings.Join(slices.Concat(lines[:uitest.BlockStart(first)], []string{"我的甲\n"}, lines[uitest.BlockStart(first)+5:]), "")
	if err := os.WriteFile(filepath.Join(uitest.RepoRoot(r), "c.txt"), []byte(rest), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("重读文件", func() bool { return len(d.ConflictBlocks()) == 2 })
	choose(t, tt, "用他们的")
	got := uitest.Text(d)
	if !strings.Contains(got, "\n5\n他们的乙\n2\n") || len(d.ConflictBlocks()) != 1 {
		t.Errorf("换的不是光标那处：\n%s", got)
	}
}

// conflictPaint 数 ged 编辑器上冲突块涂了几行底、几道红条（conflictFill 对每一行问一遍）。
func conflictPaint(d *docs.Doc) (backs, bars int) {
	fill := conflictFill(wui.LightTheme(), d.ConflictBlocks(), false)
	if fill == nil {
		return 0, 0
	}
	for i := range uitest.Buf(d).LineCount() {
		back, bar := fill(i)
		if back != (style.Color{}) {
			backs++
		}
		if bar != (style.Color{}) {
			bars++
		}
	}
	return backs, bars
}

// Git 栏单击冲突行开编辑器（带冲突条）；右键"查看 diff（HEAD ↔ 工作区）"、"两边的 diff"各开一个 Diff；
// 指针在行上时右边的 ✓ 是"标记为已解决"，还有标记就先问。
func TestConflictRowOpensEditor(t *testing.T) {
	a, r, tt, wait := mergeUI(t, "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	row, ok := tt.Find("c.txt")
	if !ok {
		t.Fatalf("Git 栏没有 c.txt: %q", tt.Texts())
	}
	x, y := row.X+row.W/2, row.Y+row.H/2

	mustClickRow(t, tt, "c.txt")
	wait("打开文件", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Buf(d) != nil })
	tt.Frame()
	if d := a.Ed().CurrentDoc(); uitest.Kind(d) != docs.File || uitest.Rel(d) != "c.txt" {
		t.Fatalf("单击冲突行应开文件，开的是 %v %q", uitest.Kind(d), uitest.Title(d))
	}
	mustText(t, tt, "第 1 / 1 处冲突")
	if uitest.GitSel(a) < 0 || uitest.GitRowChange(a.Git().GitRows()[uitest.GitSel(a)]).Kind != git.Conflict {
		t.Errorf("Git 栏的冲突行应还选着: %d", uitest.GitSel(a))
	}

	tt.RightClickAt(x, y)
	tt.Frame()
	menu := shownMenu(t, tt)
	for _, want := range []string{"在编辑器中解决冲突", "查看 diff（HEAD ↔ 工作区）", "两边的 diff", "标记为已解决"} {
		if !slices.Contains(menu, want) {
			t.Errorf("冲突行的右键菜单里没有 %q: %q", want, menu)
		}
	}
	if err := chooseMenu(t, tt, "查看 diff（HEAD ↔ 工作区）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d := a.Ed().CurrentDoc(); uitest.Kind(d) != docs.Diff || uitest.Change(d).Code != 'U' {
		t.Fatalf("应开 HEAD ↔ 工作区的 Diff: %v %q", uitest.Kind(d), uitest.Title(d))
	}

	tt.RightClickAt(x, y)
	tt.Frame()
	if err := chooseMenu(t, tt, "两边的 diff"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	s := a.Ed().CurrentDoc()
	if uitest.Kind(s) != docs.Diff || uitest.Change(s).Code != 'S' || uitest.FullTitle(s) != "c.txt · 两边" {
		t.Fatalf("应开两边的 diff: %v %q", uitest.Kind(s), uitest.Title(s))
	}
	wait("读两边", func() bool { return !uitest.Loading(s) })
	tt.Frame()
	mustText(t, tt, "feature") // 右边那栏上面：合进来的分支（左边的 main 标题栏上也有）
	if tt.HasText("HEAD 那边（:2）↔ 合进来的（:3）") {
		t.Error("两栏上面写着名字，状态栏还写一遍")
	}
	if n := len(a.Ed().AllDocs()); n != 3 {
		t.Errorf("应有文件、HEAD Diff、两边 diff 三个标签，有 %d 个", n)
	}

	tt.Move(x, y)
	tt.Frame()
	if !shows(tt, "标记为已解决") {
		t.Fatalf("指针在冲突行上应有 ✓: %q", tt.Texts())
	}
	accessCheck(t, tt, "冲突行上的 ✓")
	mustClick(t, tt, "标记为已解决")
	mustText(t, tt, "还有 1 处冲突标记，标成已解决？")
	mustClick(t, tt, "取消")
	if uitest.Status(r).Conflicts != 1 {
		t.Errorf("取消了还是暂存了: %+v", uitest.Status(r))
	}
}

// 变基停在冲突上：编辑器里我的（绿）是下半，⌃⌥1 和冲突条的"用我的"留下的是我的提交。
func TestMergeBarRebase(t *testing.T) {
	repo := testutil.RebaseRepo(t, "rebase")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 1 })
	d := a.Ed().OpenFile(r, "f.txt", true)
	wait("读文件", func() bool { return uitest.Buf(d) != nil })
	tt.Frame()
	mustText(t, tt, "第 1 / 1 处冲突")
	accessCheck(t, tt, "变基时的冲突条")
	th := wui.LightTheme()
	mine, _ := conflictFill(th, d.ConflictBlocks(), a.Ops().MineBelow(d))(uitest.BlockStart(d.ConflictBlocks()[0]) + 3)
	if mine != changeLine(th, th.Success) {
		t.Errorf("我的提交那行的底色是 %v，不是绿的", mine)
	}
	mustClick(t, tt, "用我的")
	if got := uitest.Text(d); got != "1\nT\n3\n" {
		t.Errorf("用我的之后 %q，应留下我的提交 T", got)
	}
}
