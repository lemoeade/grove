package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// conflictApp 在 ConflictRepo 上开应用、读好状态、打开那个冲突文件。
func conflictApp(t *testing.T, base, ours, theirs string) (*App, *Repo, *docs.Doc, func(string, func() bool)) {
	t.Helper()
	repo := testutil.ConflictRepo(t, "merge", "c.txt", base, ours, theirs)
	a, r, wait := dailyApp(t, repo)
	if r.Status.Conflicts != 1 || r.Extra.Ongoing != git.Merging {
		t.Fatalf("应在合并、1 个冲突: %v %+v", r.Extra.Ongoing, r.Status)
	}
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	return a, r, d, wait
}

// 一块冲突的四种解法，每次之后 ⌘Z 回到原样；只改缓冲区，磁盘上的还带着标记。
func TestResolveConflict(t *testing.T) {
	a, _, d, _ := conflictApp(t, "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	blocks, flagged := a.Ops().Conflicted(d)
	if len(blocks) != 1 || !flagged || blocks[0].OursLabel != "HEAD" || blocks[0].TheirsLabel != "feature" {
		t.Fatalf("冲突块 %+v，仓库标着 %v", blocks, flagged)
	}
	orig := d.Buf.String()
	for _, c := range []struct {
		how  docs.Take
		want string
	}{
		{docs.TakeOurs, "1\n我的\n3\n"},
		{docs.TakeTheirs, "1\n他们的\n3\n"},
		{docs.TakeBoth, "1\n我的\n他们的\n3\n"},
		{docs.TakeBothReversed, "1\n他们的\n我的\n3\n"},
	} {
		a.Ops().ResolveConflict(d, 0, c.how)
		if got := d.Buf.String(); got != c.want {
			t.Errorf("how %d: %q, want %q", c.how, got, c.want)
		}
		if p := d.CaretPos(); p.Line != 1 {
			t.Errorf("how %d: 光标在第 %d 行，应在换上的第一行", c.how, p.Line)
		}
		if n := len(d.ConflictBlocks()); n != 0 {
			t.Errorf("how %d: 还剩 %d 块", c.how, n)
		}
		d.Buf.Undo()
		if got := d.Buf.String(); got != orig {
			t.Fatalf("how %d: ⌘Z 后 %q", c.how, got)
		}
	}
	if disk, _ := os.ReadFile(d.Abs); string(disk) != orig {
		t.Errorf("磁盘上的被改了: %q", disk)
	}
}

// 八千处冲突“全部用我的”：每行行首在哪整篇只算一遍。一块块各算一遍时是 8 秒 CPU（每块都把一百多万行首重新数过），
// 现在不到 0.1 秒。
func TestResolveAllManyBlocks(t *testing.T) {
	const n = 8000
	repo := testutil.NewRepo(t, "many")
	var src, want strings.Builder
	for i := range n {
		fmt.Fprintf(&src, "line %d\n<<<<<<< HEAD\nours %d\n=======\ntheirs %d\n>>>>>>> feature\n", i, i, i)
		fmt.Fprintf(&want, "line %d\nours %d\n", i, i)
	}
	repo.Write("c.txt", src.String())
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	d := a.Ed().OpenFile(a.Ws.Repos[0], "c.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
	if got := len(d.ConflictBlocks()); got != n {
		t.Fatalf("应有 %d 处冲突，认出 %d 处", n, got)
	}
	cpu := testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
	a.Ops().ResolveAll(d, docs.TakeOurs)
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(800*time.Millisecond) {
		t.Errorf("%d 处冲突全部用我的用了 %v CPU，应在 0.8 秒内", n, el)
	}
	if d.Buf.String() != want.String() {
		t.Errorf("全部用我的以后不是每处都换成了我的（%d 字节，应是 %d）", d.Buf.Len(), want.Len())
	}
	d.Buf.Undo()
	if d.Buf.String() != src.String() {
		t.Error("一次 ⌘Z 没回到原样")
	}
}

// 两块：解决第一块之后第二块还认得出来；下一处 / 上一处绕着走；"全部用我的"不问，提示上的"撤销"、一次 ⌘Z 都全回去。
func TestResolveConflictBlocks(t *testing.T) {
	base := "a\n2\n3\n4\n5\n6\n7\nz\n"
	a, _, d, _ := conflictApp(t, base, "a\n我的二\n3\n4\n5\n6\n我的七\nz\n", "a\n他们的二\n3\n4\n5\n6\n他们的七\nz\n")
	blocks := d.ConflictBlocks()
	if len(blocks) != 2 {
		t.Fatalf("应有两块: %+v\n%s", blocks, d.Buf.String())
	}
	orig := d.Buf.String()

	d.JumpTo(docs.Jump{Line: 0})
	a.Ops().GoToConflict(d, 1)
	if d.CaretPos().Line != blocks[0].Start || a.Ops().CurrentConflict(d) != 0 {
		t.Errorf("下一处: 第 %d 行", d.CaretPos().Line)
	}
	a.Ops().GoToConflict(d, 1)
	if d.CaretPos().Line != blocks[1].Start || a.Ops().CurrentConflict(d) != 1 {
		t.Errorf("再下一处: 第 %d 行", d.CaretPos().Line)
	}
	a.Ops().GoToConflict(d, 1) // 绕回第一块
	if d.CaretPos().Line != blocks[0].Start {
		t.Errorf("绕回: 第 %d 行", d.CaretPos().Line)
	}
	a.Ops().GoToConflict(d, -1) // 往上绕到最后一块
	if d.CaretPos().Line != blocks[1].Start {
		t.Errorf("上一处绕回: 第 %d 行", d.CaretPos().Line)
	}

	a.Ops().ResolveConflict(d, 0, docs.TakeTheirs)
	left := d.ConflictBlocks()
	if len(left) != 1 || a.Ops().CurrentConflict(d) != 0 {
		t.Fatalf("解决第一块后: %+v", left)
	}
	if lines := strings.Split(d.Buf.String(), "\n"); lines[left[0].Start+1] != "我的七" || lines[left[0].Mid+1] != "他们的七" {
		t.Errorf("剩下的一块不对: %+v\n%s", left[0], d.Buf.String())
	}
	a.Ops().ResolveCurrent(d, docs.TakeOurs) // 光标在第一块换上的那行，"当前"是后面那块
	if got := d.Buf.String(); got != "a\n他们的二\n3\n4\n5\n6\n我的七\nz\n" {
		t.Errorf("两块都解决: %q", got)
	}
	d.Buf.Undo()
	d.Buf.Undo()
	if d.Buf.String() != orig {
		t.Fatalf("两次 ⌘Z 后 %q", d.Buf.String())
	}

	for name, undo := range map[string]func(said Saying){
		"⌘Z":     func(Saying) { d.Buf.Undo() },
		"提示上的撤销": func(said Saying) { said.Run() },
	} {
		a.Ops().ResolveAll(d, docs.TakeOurs)
		if got := d.Buf.String(); got != "a\n我的二\n3\n4\n5\n6\n我的七\nz\n" || a.Win().Confirming() != nil {
			t.Errorf("全部用我的: %q，问了 %+v", got, a.Win().Confirming())
		}
		said := a.TakeSaid()
		if said.Text != "2 处冲突都用了我的" || said.Action != "撤销" {
			t.Fatalf("提示 %+v", said)
		}
		if undo(said); d.Buf.String() != orig {
			t.Errorf("%s 没全回去: %q", name, d.Buf.String())
		}
	}
	// 之后又改过的，提示上的撤销不动它
	a.Ops().ResolveAll(d, docs.TakeTheirs)
	said := a.TakeSaid()
	d.Buf.Edit(text.Edit{Text: "x"})
	now := d.Buf.String()
	if said.Run(); d.Buf.String() != now || a.Said().Kind != SayingNot {
		t.Errorf("又改过了还撤：%q，%+v", d.Buf.String(), a.Said())
	}
}

// 标记为已解决：没保存的先保存，再 git add；还有标记先问。没开着的文件看磁盘上的标记。
func TestMarkResolved(t *testing.T) {
	a, r, d, wait := conflictApp(t, "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")

	// 还有标记：先问，不点就什么都不做
	a.Ops().MarkResolved(d)
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "还有 1 处冲突标记，标成已解决？" {
		t.Fatalf("有标记应先问: %+v", a.Win().Confirming())
	}
	a.Win().Cancel()
	a.Ops().MarkResolvedPath(r, "c.txt") // 开着的照标签来，也问
	if a.Win().Confirming() == nil {
		t.Fatal("Git 栏的标记为已解决也应先问")
	}
	a.Win().Cancel()

	a.Ops().ResolveConflict(d, 0, docs.TakeTheirs) // 用我的就和 HEAD 一样，git add 之后没有可暂存的了
	if !d.Modified() {
		t.Fatal("解决之后应是没保存")
	}
	if _, flagged := a.Ops().Conflicted(d); !flagged {
		t.Fatal("没 git add 之前仓库还当它是冲突")
	}
	a.Ops().MarkResolved(d)
	if a.Win().Confirming() != nil {
		t.Fatalf("没有标记了不该问: %+v", a.Win().Confirming())
	}
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if r.Status.Staged != 1 || d.Modified() {
		t.Errorf("标记后 %+v，还没保存 %v", r.Status, d.Modified())
	}
	if disk, _ := os.ReadFile(filepath.Join(r.Root, "c.txt")); string(disk) != "1\n他们的\n3\n" {
		t.Errorf("磁盘上 %q", disk)
	}
	if _, flagged := a.Ops().Conflicted(d); flagged {
		t.Error("暂存后仓库不该再当它是冲突")
	}
}

// 没开着的冲突文件：磁盘上还有标记就问，点了才 git add（标记原样进索引）。读文件数标记在后台，不在主线程上。
func TestMarkResolvedPath(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	a, r, wait := dailyApp(t, repo)
	a.Ops().MarkResolvedPath(r, "c.txt")
	if a.Win().Confirming() != nil {
		t.Fatal("磁盘上的文件应在后台读，不在点的那一下读完就问")
	}
	wait("读磁盘上的标记", func() bool { return a.Win().Confirming() != nil })
	if a.Win().Confirming().Button != "仍然标记" {
		t.Fatalf("磁盘上有标记应先问: %+v", a.Win().Confirming())
	}
	a.Win().Accept()
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if r.Status.Staged != 1 || !strings.Contains(testutil.GitOut(t, r.Root, "show", ":c.txt"), "<<<<<<< HEAD") {
		t.Errorf("标记后 %+v", r.Status)
	}
}

// 同一个冲突文件的 HEAD ↔ 工作区（'U'）和两边（'S'）是两个标签。
func TestConflictKey(t *testing.T) {
	a, r, _, wait := conflictApp(t, "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	u := a.Ed().OpenDiff(r, r.Status.Changes[0], true)
	s := a.Ops().OpenStagesDiff(r, "c.txt")
	if u == s || u.Key() == s.Key() {
		t.Fatalf("'U' 和 'S' 应是两个标签: %+v %+v", u.Key(), s.Key())
	}
	if s.FullTitle() != "c.txt · 两边" || u.FullTitle() != "c.txt · 冲突" {
		t.Errorf("标题 %q %q", u.Title, s.Title)
	}
	if again := a.Ops().OpenStagesDiff(r, "c.txt"); again != s {
		t.Error("再开两边的 diff 应回到同一个标签")
	}
	wait("读 diff", func() bool { return !s.Loading && !u.Loading })
	if s.DiffModel == nil || s.Info != "" {
		t.Fatalf("两边的 diff 没读出来: %q", s.Info)
	}
	if old, nw := string(s.Raw[0]), string(s.Raw[1]); old != "1\n我的\n3\n" || nw != "1\n他们的\n3\n" {
		t.Errorf("两边 %q ↔ %q", old, nw)
	}
	a.UseRepo(r)
	a.Ed().SelectDoc(slices.Index(a.Ws.Editor.Docs, s))
	a.Git().syncChangeSel()
	if a.Git().GitSelRow() < 0 || a.Git().GitRows()[a.Git().GitSelRow()].Change.Path != "c.txt" {
		t.Errorf("两边的 diff 也该选中 Git 栏的冲突行: %d", a.Git().GitSelRow())
	}
}

// 冲突都用了我的：git add 之后和 HEAD 一样、没有已暂存的，提交框照样能提交这次合并（两个父提交）。
func TestCommitMergeAllOurs(t *testing.T) {
	a, r, d, wait := conflictApp(t, "1\n2\n3\n", "1\n我的\n3\n", "1\n他们的\n3\n")
	PanelOf(r).CommitMsg = "合并 feature"
	if CommitWhy(r) == "" || MergeReady(r) {
		t.Fatal("还有冲突时不该能提交")
	}
	a.Ops().ResolveConflict(d, 0, docs.TakeOurs)
	a.Ops().MarkResolved(d)
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if r.Status.Staged != 0 || !MergeReady(r) || CommitWhy(r) != "" || !CommitShown(r) {
		t.Fatalf("冲突都解决了应能提交合并: %+v，%v %q", r.Status, MergeReady(r), CommitWhy(r))
	}
	a.Git().Commit(r)
	wait("提交", func() bool { return idle(r)() && r.Extra.Ongoing != git.Merging })
	if a.Win().Alerting() != nil {
		t.Fatalf("提交失败: %q", a.Win().AlertShown().Msg)
	}
	if parents := strings.Fields(testutil.GitOut(t, r.Root, "rev-list", "--parents", "-1", "HEAD")); len(parents) != 3 {
		t.Errorf("应是合并提交: %q", parents)
	}
	if got := testutil.GitOut(t, r.Root, "log", "-1", "--format=%s"); got != "合并 feature" {
		t.Errorf("提交信息 %q", got)
	}
	PanelOf(r).CommitMsg = "再来"
	if CommitWhy(r) == "" {
		t.Error("合并提交完了、没有暂存的不该还能提交")
	}
}

// 一个个文件解决下去：记着解决了几处；标记以后冲突条还留着，该做的一步是打开下一个，都解决了是继续；存盘、暂存都不弹提示，
// 不自己打开别的标签；继续完了条就没了。
func TestConflictDone(t *testing.T) {
	a, r, wait := ongoingApp(t, testutil.ConflictsRepo(t, "two", "a.txt", "b.txt"), git.Merging)
	ops := a.Ops()
	resolve := func(rel string) *docs.Doc {
		t.Helper()
		d := a.Ed().CurrentDoc()
		wait("读文件", func() bool { return d.Rel == rel && d.Buf != nil && !d.Loading })
		a.BeginFrame()
		if n := d.ConflictBlocks(); len(n) != 1 || d.CaretPos().Line != n[0].Start || ops.ConflictsSolved(d) != 0 {
			t.Fatalf("%s：%d 处冲突，光标在第 %d 行，解决了 %d 处", rel, len(n), d.CaretPos().Line, ops.ConflictsSolved(d))
		}
		ops.ResolveCurrent(d, docs.TakeTheirs)
		a.BeginFrame()
		if ops.ConflictsSolved(d) != 1 || ops.ConflictDone(d) {
			t.Fatalf("%s：解决了 %d 处，还没标记就算完了：%v", rel, ops.ConflictsSolved(d), ops.ConflictDone(d))
		}
		if d.Buf.Undo(); ops.ConflictsSolved(d) != 0 {
			t.Fatal("⌘Z 回来的还算解决了")
		}
		d.Buf.Redo()
		a.TakeSaid()
		ops.MarkResolved(d)
		wait("标记", func() bool { return idle(r)() && !r.HasChange(git.Conflict, rel) })
		a.BeginFrame()
		if said := a.Said(); said.Text != "" {
			t.Errorf("%s 标记以后弹了 %q", rel, said.Text)
		}
		if cur := a.Ed().CurrentDoc(); cur != d || d.Modified() {
			t.Errorf("%s 标记以后眼前是 %s，没保存 %v", rel, cur.Title, d.Modified())
		}
		if !ops.ConflictDone(d) || !ops.PrimaryStep(r, d) || ops.PrimaryStep(r, nil) {
			t.Errorf("%s 标记以后条没留着，或者主按钮不在条上：%v %v %v", rel, ops.ConflictDone(d), ops.PrimaryStep(r, d), ops.PrimaryStep(r, nil))
		}
		return d
	}
	ops.OpenConflict(r, r.Status.Changes[0], false)
	d := resolve("a.txt")
	next := ops.OngoingStep(r, d)
	if next != (OngoingStep{Kind: StepOpen, Path: "b.txt"}) {
		t.Fatalf("该打开 b.txt，是 %+v", next)
	}
	ops.DoOngoingStep(r, next)
	d = resolve("b.txt")
	if next = ops.OngoingStep(r, d); next.Kind != StepContinue {
		t.Fatalf("都解决了该继续，是 %+v", next)
	}
	ops.DoOngoingStep(r, next)
	wait("继续", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if ops.ConflictDone(d) {
		t.Error("合并完了条还在")
	}
}

// 我们删了、他们改了的冲突开着它的 Diff：标记以后不自己换到列表里下一个的 Diff。
func TestMarkGoneStays(t *testing.T) {
	repo := testutil.ConflictRepo(t, "gone", "c.txt", "1\n2\n", "", "1\n他们的\n")
	a, r, wait := ongoingApp(t, repo, git.Merging)
	repo.Write("z.txt", "别的改动\n")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("状态", func() bool { return idle(r)() && len(r.Status.Changes) == 2 })
	a.W.Lay.Sidebar, a.W.Lay.SidebarMode = true, workspace.ModeGit
	d := a.Ops().OpenConflict(r, r.Status.Changes[0], false)
	wait("Diff", func() bool { return !d.Loading })
	a.Ops().MarkResolvedPath(r, "c.txt")
	wait("标记", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if ask := a.Win().Confirming(); ask != nil {
		t.Errorf("一边删了的不用问：%q", ask.Title)
	}
	if cur := a.Ed().CurrentDoc(); cur != d {
		t.Errorf("标记以后自己换到了 %s", cur.Title)
	}
}

// 点冲突的那一行光标落在第一处；已经在眼前的不动它的光标。
func TestOpenConflictJumps(t *testing.T) {
	a, r, wait := ongoingApp(t, testutil.ConflictsRepo(t, "two", "a.txt", "b.txt"), git.Merging)
	open := func(i int) *docs.Doc {
		d := a.Ops().OpenConflict(r, r.Status.Changes[i], true)
		wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
		a.BeginFrame()
		return d
	}
	d := open(0)
	if d.CaretPos().Line != d.ConflictBlocks()[0].Start {
		t.Fatalf("打开时光标在第 %d 行", d.CaretPos().Line)
	}
	d.JumpTo(docs.Jump{Line: 0})
	if open(0); d.CaretPos().Line != 0 {
		t.Error("本来就在眼前，光标还是挪了")
	}
	open(1)
	if open(0); d.CaretPos().Line != d.ConflictBlocks()[0].Start {
		t.Error("从别的标签回来，光标没到第一处")
	}
}

// conflicts.go：ResolveAll 撤销的 nil-buf / 关闭保护、MarkResolved 回调的 NeedsOverwrite/Gone 保护、MarkResolvedPath FIFO 保护。
func TestConflictsGuards(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	conflictTxt := "<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> other\n"
	alpha.Write("c.txt", conflictTxt)
	alpha.Commit("add conflict file")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	// 11a. ResolveAll：关了标签再点提示上的"撤销"，不得 panic
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
	a.Ops().ResolveAll(d, docs.TakeOurs)
	undo := a.TakeSaid().Run
	a.Ed().RemoveDoc(d)
	d.Buf = nil
	undo() // 不得 panic

	// 11b. MarkResolvedPath 遇到 FIFO 立刻报错，不阻塞
	fifoRel := "conflict.fifo"
	fifoAbs := filepath.Join(r.Root, fifoRel)
	testutil.Fifo(t, fifoAbs)
	a.Ops().MarkResolvedPath(r, fifoRel)
	wait("FIFO 报错", func() bool { return a.Win().Alerting() != nil })
	if a.Win().AlertShown().Title != "标记为已解决失败" {
		t.Fatalf("FIFO 告警标题不对：%q", a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())
}

// 变基停在冲突上时，"用我的"留下的是我的提交（标记的下半：HEAD 是上游那边），合并时还是上半；放回贮藏的冲突里
// 我的是没提交的改动，也在下半。
func TestTakeMineWhileRebasing(t *testing.T) {
	repo := testutil.RebaseRepo(t, "rebase")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("git status", func() bool { return idle(r)() && r.Extra.Ongoing == git.Rebasing })
	open := func() *docs.Doc {
		t.Helper()
		d := a.Ed().OpenFile(r, "f.txt", true)
		wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
		if len(d.ConflictBlocks()) != 1 {
			t.Fatalf("应有一处冲突：%q", d.Buf.String())
		}
		return d
	}
	d := open()
	for how, want := range map[docs.Take]string{
		docs.TakeOurs: "1\nT\n3\n", docs.TakeTheirs: "1\nM\n3\n", docs.TakeBoth: "1\nT\nM\n3\n", docs.TakeBothReversed: "1\nM\nT\n3\n",
	} {
		a.Ops().ResolveCurrent(d, how)
		if got := d.Buf.String(); got != want {
			t.Errorf("变基时 %v：%q，应是 %q（T 是我的提交，M 是上游）", how, got, want)
		}
		d.Buf.Undo()
	}
	a.Ops().ResolveAll(d, docs.TakeOurs)
	if got := d.Buf.String(); got != "1\nT\n3\n" {
		t.Errorf("变基时全部用我的：%q", got)
	}

	stash := testutil.NewRepo(t, "stash")
	stash.Write("f.txt", "1\n2\n3\n")
	stash.Commit("base")
	stash.Write("f.txt", "1\n没提交的\n3\n")
	stash.Git("stash")
	stash.Write("f.txt", "1\n拉下来的\n3\n")
	stash.Commit("upstream")
	stash.GitFails("stash", "pop")
	b, wait := newTestApp(t, testutil.Workspace(t, stash.Root))
	a, r = b, b.Ws.Repos[0]
	d = open()
	a.Ops().ResolveCurrent(d, docs.TakeOurs)
	if got := d.Buf.String(); got != "1\n没提交的\n3\n" {
		t.Errorf("放回贮藏时用我的：%q", got)
	}
}
