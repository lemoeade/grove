package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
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

// 冲突条：有几处、是谁的；全部用我的直接做、提示上能撤销；用我的之后说解决了几处、剩几处，只剩一处就没有“全部用…”；
// 下一处挪光标、⌃⌥2 用他们的；都解决了换成"标记为已解决"，点了保存并暂存，条留着，接着是继续合并。
func TestMergeBar(t *testing.T) {
	a, r, tt, wait := mergeUI(t, "a\n2\n3\n4\n5\n6\n7\nz\n",
		"a\n我的二\n3\n4\n5\n6\n我的七\nz\n", "a\n他们的二\n3\n4\n5\n6\n他们的七\nz\n")
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return uitest.Buf(d) != nil })
	tt.Frame()
	mustText(t, tt, "2 处冲突")
	if !d.UsingEd() {
		t.Fatal("有冲突块时没用 ged 的编辑器")
	}
	if backs, bars := conflictPaint(d); backs != 2*5 || bars != 2 {
		t.Errorf("冲突块没染色: %d 行底色、%d 道红条", backs, bars)
	}
	accessCheck(t, tt, "冲突条")

	if notes := sideNotes(nil, d.ConflictBlocks(), conflictSidesOf(a.Ops(), r, d), style.Color{}); len(notes) != 4 ||
		notes[0].Text != sideGap+"我的 · main" || notes[1].Text != sideGap+"他们的 · feature" {
		t.Errorf("标记行尾写的是 %+v", notes)
	}

	mustClick(t, tt, "全部用我的")
	mustText(t, tt, "2 处冲突都用了我的")
	if len(d.ConflictBlocks()) != 0 {
		t.Fatal("全部用我的没做")
	}
	mustClick(t, tt, "撤销")
	if len(d.ConflictBlocks()) != 2 {
		t.Fatal("提示上的撤销没回去")
	}

	mustClick(t, tt, "用我的")
	mustText(t, tt, "已解决 1 处，还有 1 处")
	if shows(tt, "全部用我的") || shows(tt, "全部用他们的") {
		t.Error("只剩一处了还有“全部用…”")
	}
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
	mustText(t, tt, "冲突都解决了")
	accessCheck(t, tt, "冲突都解决了")
}

// 几个文件都有冲突：标记一个以后条上说还有几个，按钮打开下一个，光标落在它的第一处。
func TestMergeBarNext(t *testing.T) {
	repo := testutil.ConflictsRepo(t, "three", "a.txt", "b.txt", "c.txt")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 3 })
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return uitest.Buf(d) != nil && len(d.ConflictBlocks()) == 1 })
	tt.Frame()
	mustClick(t, tt, "用他们的")
	mustClick(t, tt, "标记为已解决")
	wait("标记", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 2 })
	tt.Frame()
	mustText(t, tt, "a.txt 已解决")
	mustText(t, tt, "还有 2 个文件有冲突")
	accessCheck(t, tt, "还有别的冲突文件")
	mustClick(t, tt, "打开 b.txt")
	wait("下一个", func() bool {
		cur := a.Ed().CurrentDoc()
		return uitest.Rel(cur) == "b.txt" && len(cur.ConflictBlocks()) == 1 && cur.CaretPos().Line == uitest.BlockStart(cur.ConflictBlocks()[0])
	})
}

// 冲突块两头写着是谁的、哪个分支的：变基和放回贮藏时我的在下半，说不出分支的只写谁的；问题、blame 的字让给它，别的行照旧。
func TestConflictSides(t *testing.T) {
	pick := func(t *testing.T) *testutil.Repo {
		repo := testutil.ConflictRepo(t, "pick", "f.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
		repo.Git("merge", "--abort")
		repo.GitFails("cherry-pick", "feature")
		return repo
	}
	for _, c := range []struct {
		name         string
		repo         func(*testing.T) *testutil.Repo
		upper, lower string
	}{
		{"合并", func(t *testing.T) *testutil.Repo { return testutil.ConflictsRepo(t, "m", "f.txt") }, "我的 · main", "他们的 · feature"},
		{"变基", func(t *testing.T) *testutil.Repo { return testutil.RebaseRepo(t, "r") }, "他们的 · main", "我的 · topic"},
		{"拣选", pick, "我的 · main", "他们的 · %s"},
		{"放回贮藏", func(t *testing.T) *testutil.Repo {
			repo := testutil.NewRepo(t, "s")
			repo.Write("f.txt", "1\n2\n")
			repo.Commit("base")
			repo.Write("f.txt", "1\n没提交的\n")
			repo.Git("stash")
			repo.Write("f.txt", "1\n提交了的\n")
			repo.Commit("next")
			repo.GitFails("stash", "pop")
			return repo
		}, "他们的 · main", "我的 · 贮藏"},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := c.repo(t)
			a, _, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
			r := uitest.Repos(a)[0]
			a.Repos().RefreshRepo(r, app.WhyManual)
			wait("状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 1 })
			d := a.Ed().OpenFile(r, "f.txt", true)
			wait("读文件", func() bool { return uitest.Buf(d) != nil && len(d.ConflictBlocks()) == 1 })
			if c.name == "拣选" {
				c.lower = fmt.Sprintf(c.lower, git.Short(strings.TrimSpace(repo.Git("rev-parse", "feature"))))
			}
			side := conflictSidesOf(a.Ops(), r, d)
			if side.upper != c.upper || side.lower != c.lower {
				t.Errorf("上半 %q、下半 %q，应是 %q、%q", side.upper, side.lower, c.upper, c.lower)
			}
			mine, theirs := side.tip("x", true), side.tip("x", false)
			if !strings.HasPrefix(mine, "我的") || !strings.HasPrefix(theirs, "他们的") {
				t.Errorf("提示 %q、%q", mine, theirs)
			}
			b := d.ConflictBlocks()[0]
			start, end := uitest.BlockStart(b), uitest.BlockEnd(b)
			got := sideNotes([]ged.Note{{Line: 0, Text: "a"}, {Line: start, Text: "b"}, {Line: end, Text: "c"}, {Line: end + 1, Text: "d"}},
				d.ConflictBlocks(), side, style.Color{})
			want := []ged.Note{{Line: 0, Text: "a"}, {Line: start, Text: sideGap + c.upper}, {Line: end, Text: sideGap + c.lower}, {Line: end + 1, Text: "d"}}
			if !slices.EqualFunc(got, want, func(a, b ged.Note) bool { return a.Line == b.Line && a.Text == b.Text }) {
				t.Errorf("行尾的字 %+v", got)
			}
		})
	}
}

// 冲突条始终一行：越窄收进“更多”的越多，先收“全部用…”，收起来的菜单里都有。
func TestMergeBarFolds(t *testing.T) {
	a, r, tt, wait := mergeUI(t, "a\n2\n3\n4\n5\n6\n7\nz\n",
		"a\n我的二\n3\n4\n5\n6\n我的七\nz\n", "a\n他们的二\n3\n4\n5\n6\n他们的七\nz\n")
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return uitest.Buf(d) != nil })
	all := []string{"全部用我的", "全部用他们的", "两边的 diff", "两个都要", "用他们的", "用我的"} // 先收的在前
	last := 0
	for _, w := range []float32{1400, 900, 760, 700, 640, 600} {
		tt.Resize(w, 800)
		tt.Frame()
		tt.Frame()
		folded := 0
		for i, name := range all {
			if !shows(tt, name) {
				if folded != i {
					t.Errorf("宽 %v：%s 收起来了，该先收的还在", w, name)
				}
				folded++
			}
		}
		if folded < last {
			t.Errorf("宽 %v：收了 %d 个，更宽时收了 %d 个", w, folded, last)
		}
		last = folded
	}
	if last == 0 || last == len(all) {
		t.Fatalf("600 宽时收了 %d 个", last)
	}
	mustClickIn(t, tt, "更多", defaultSidebarW+40, 600)
	if m := shownMenu(t, tt); !slices.Contains(m, "全部用我的") || !slices.Contains(m, "全部用他们的") {
		t.Errorf("更多里是 %v", m)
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
	mustText(t, tt, "两个都要") // 冲突条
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
	mustText(t, tt, "两个都要")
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

// 没有标记的冲突也有冲突条：一边删了的给“保留”“删除…”，没有主按钮；两边都换了的来回换，现在的那边灰着，窄了收进“更多”。
// 右键菜单上是同样的几项。
func TestWholeBar(t *testing.T) {
	a, r, tt, wait := mergeUI(t, "1\n2\n", "1\n我的\n", "")
	a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { tt.Frame(); return shows(tt, "feature 里删掉了这个文件，main 里改过") })
	accessCheck(t, tt, "一边删了")
	if err := rightClickRow(tt, "c.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if items := shownMenu(t, tt); !slices.Contains(items, "保留文件") || !slices.Contains(items, "删除文件…") {
		t.Errorf("右键菜单：%q", items)
	}
	closeMenu(t, tt)
	mustClick(t, tt, "删除…")
	if a.Win().Confirming() == nil {
		t.Fatal("删除没问")
	}
	a.Win().Accept()
	wait("删掉了", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 0 })
	tt.Frame()
	mustText(t, tt, "冲突都解决了")

	a, r, tt, wait = mergeUI(t, "1\x00\n2\n", "1\x00\n我的\n", "1\x00\n他们的\n")
	a.Ed().OpenFile(r, "c.txt", true)
	now := func(of string) func() bool {
		return func() bool {
			tt.Frame()
			return uitest.Idle(r)() && shows(tt, "两边都改了这个二进制文件，现在是 "+of+" 的")
		}
	}
	wait("是我们的", now("main"))
	mustClick(t, tt, "用他们的 · feature")
	wait("换成他们的", now("feature"))
	accessCheck(t, tt, "两边都改了")
	if err := rightClickRow(tt, "c.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if items := shownMenu(t, tt); !slices.Contains(items, "用我的 · main") || !slices.Contains(items, "用他们的 · feature") {
		t.Errorf("右键菜单：%q", items)
	}
	closeMenu(t, tt)
	tt.Resize(760, 600)
	tt.Frame()
	if shows(tt, "用我的 · main") || !shows(tt, "标记为已解决") {
		t.Error("窄了该收起选一边的，留着标记")
	}
	tt.Resize(1280, 800)
	tt.Frame()
	mustClickIn(t, tt, "标记为已解决", defaultSidebarW+40, 1280)
	wait("标记了", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 0 })
}
