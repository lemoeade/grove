package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// ongoingApp 在仓库上开应用、读好状态，应停在 op 上。
func ongoingApp(t *testing.T, repo *testutil.Repo, op git.Ongoing) (*App, *Repo, func(string, func() bool)) {
	t.Helper()
	a, r, wait := dailyApp(t, repo)
	if r.Extra.Ongoing != op {
		t.Fatalf("应停在%v: %v", op, r.Extra.Ongoing)
	}
	return a, r, wait
}

// 变基停在第 1 / 2 步：有冲突时继续只提示、不排命令；解决、暂存后继续，变基做完，两个提交都在 main 上面。
func TestContinueRebase(t *testing.T) {
	repo := testutil.RebaseRepo(t, "rebase")
	a, r, wait := ongoingApp(t, repo, git.Rebasing)
	if got := OngoingTitle(r); got != "变基中（1 / 2）：topic one" {
		t.Errorf("标题 %q", got)
	}
	if got := OngoingNote(r); !strings.HasPrefix(got, "还有 1 个文件有冲突") {
		t.Errorf("小字 %q", got)
	}

	a.Ops().ContinueOngoing(r)
	if a.Ws.saying.Text != "还有 1 个文件有冲突" || r.Ops.Busy != "" || len(r.Ops.Queue) != 0 {
		t.Fatalf("有冲突时不该跑: toast %q busy %q queue %d", a.Ws.saying.Text, r.Ops.Busy, len(r.Ops.Queue))
	}

	repo.Write("f.txt", "1\nTM\n3\n")
	repo.Git("add", "f.txt")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if got := OngoingNote(r); got != "冲突都解决了，可以继续" {
		t.Errorf("解决后小字 %q", got)
	}

	a.Ops().ContinueOngoing(r)
	if r.Ops.Busy != "继续变基" {
		t.Fatalf("Busy = %q", r.Ops.Busy)
	}
	wait("继续变基", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if a.Ws.saying.Text != "继续变基完成" {
		t.Errorf("toast %q", a.Ws.saying.Text)
	}
	if log := repo.Git("log", "--format=%s"); log != "topic two\ntopic one\nmain change\nbase" {
		t.Errorf("变基后的历史:\n%s", log)
	}
	if OngoingTitle(r) != "" {
		t.Errorf("做完了还有标题 %q", OngoingTitle(r))
	}
}

// 变基两步都冲突：继续第一步之后又停在第二步，提示换一句，横幅变成第 2 / 2 步。跳过、中止的是问的那一步，不是后来的。
func TestContinueStopsAgain(t *testing.T) {
	repo := testutil.NewRepo(t, "again")
	repo.Write("f.txt", "1\n2\n3\n")
	repo.Commit("base")
	repo.Git("switch", "-q", "-c", "topic")
	repo.Write("f.txt", "1\nT\n3\n")
	repo.Commit("topic one")
	repo.Write("f.txt", "1\nT2\n3\n")
	repo.Commit("topic two")
	repo.Git("switch", "-q", "main")
	repo.Write("f.txt", "1\nM\n3\n")
	repo.Commit("main change")
	repo.Git("switch", "-q", "topic")
	repo.GitFails("rebase", "main")
	a, r, wait := ongoingApp(t, repo, git.Rebasing)

	repo.Write("f.txt", "1\nMT\n3\n") // 和 topic one 不一样，第二步改 T 那行就又冲突
	repo.Git("add", "f.txt")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	a.Ops().SkipOngoing(r) // 问着要不要跳过 topic one 的时候，变基走到了 topic two
	a.Ops().ContinueOngoing(r)
	wait("继续变基", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
	if got := a.Ws.saying; got.Text != "第 2 / 2 步又有冲突" || got.Action != "打开 f.txt" || r.Extra.Ongoing != git.Rebasing {
		t.Errorf("提示 %q [%s]，%v", got.Text, got.Action, r.Extra.Ongoing)
	}
	a.Ws.saying.Run()
	if d := a.Ed().CurrentDoc(); d == nil || d.Rel != "f.txt" {
		t.Errorf("提示上的按钮打开的是 %+v", d)
	}
	a.Win().Accept()
	wait("不跳过", idle(r))
	if got := OngoingTitle(r); got != "变基中（2 / 2）：topic two" {
		t.Errorf("标题 %q：问的是 topic one，跳过的却是 topic two", got)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 问着要不要中止的时候，终端里做完了这次变基，又开始了另一次：不中止那一次
	a.Ops().AbortOngoing(r)
	repo.Write("f.txt", "1\nMT2\n3\n")
	repo.Git("add", "f.txt")
	repo.Git("-c", "core.editor=true", "rebase", "--continue")
	repo.Git("switch", "-q", "-c", "other", "HEAD~2")
	repo.Write("f.txt", "1\nO\n3\n")
	repo.Commit("other")
	repo.GitFails("rebase", "topic")
	a.Win().Accept()
	wait("不中止", idle(r))
	if now := git.ReadOngoing(r.Extra.GitDir); now != git.Rebasing || a.Win().Alerting() == nil || a.Win().AlertShown().Msg != headMoved() {
		t.Errorf("问的不是这次变基：%v %+v", now, a.Win().AlertShown())
	}
}

// 跳过先问；确认后变基跳过 topic one（它的改动不进结果），做完 topic two。
func TestSkipRebase(t *testing.T) {
	repo := testutil.RebaseRepo(t, "skip")
	a, r, wait := ongoingApp(t, repo, git.Rebasing)

	a.Ops().SkipOngoing(r)
	if a.Win().Confirming() == nil || !strings.Contains(a.Win().Confirming().Title, "跳过") ||
		!strings.Contains(a.Win().Confirming().Message, "topic one") || a.Win().Confirming().Button != "跳过这个提交" {
		t.Fatalf("跳过应先问: %+v", a.Win().Confirming())
	}
	if r.Ops.Busy != "" || len(r.Ops.Queue) != 0 {
		t.Fatal("问的时候就跑了")
	}
	a.Win().Accept()
	wait("跳过", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if a.Ws.saying.Text != "跳过这个提交完成" {
		t.Errorf("toast %q", a.Ws.saying.Text)
	}
	if log := repo.Git("log", "--format=%s"); log != "topic two\nmain change\nbase" {
		t.Errorf("跳过后的历史:\n%s", log)
	}
	if f := repo.Git("show", "HEAD:f.txt"); f != "1\nM\n3" {
		t.Errorf("f.txt 应是 main 的: %q", f)
	}
}

// 合并：解决、暂存后继续，出一个两个父提交的合并提交，用的是 MERGE_MSG；合并没有跳过。
func TestContinueMerge(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
	a, r, wait := ongoingApp(t, repo, git.Merging)
	if got := OngoingTitle(r); got != "合并中：Merge branch 'feature'" {
		t.Errorf("标题 %q", got)
	}
	a.Ops().SkipOngoing(r)
	if a.Win().Confirming() != nil {
		t.Fatal("合并不该有跳过")
	}

	repo.Write("c.txt", "1\n我的\n")
	repo.Git("add", "c.txt")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	if got := OngoingNote(r); got != "冲突都解决了，可以继续" {
		t.Errorf("小字 %q", got)
	}
	a.Ops().ContinueOngoing(r)
	wait("继续合并", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if parents := strings.Fields(repo.Git("rev-list", "--parents", "-n1", "HEAD")); len(parents) != 3 {
		t.Errorf("应有两个父提交: %v", parents)
	}
	if subj := repo.Git("log", "-1", "--format=%s"); subj != "Merge branch 'feature'" {
		t.Errorf("合并提交信息 %q", subj)
	}
}

// "继续"失败、git 说这个提交没有改动了：补一句用"跳过"；合并和别的失败不补。
func TestSkipHint(t *testing.T) {
	empty := errors.New("The previous cherry-pick is now empty, possibly due to conflict resolution.")
	if err := skipHint([]string{"cherry-pick", "--continue"}, empty); !strings.Contains(err.Error(), "用“跳过”") {
		t.Errorf("拣选空了: %v", err)
	}
	if err := skipHint([]string{"rebase", "--continue"}, errors.New("No changes - did you forget to use 'git add'?")); !strings.Contains(err.Error(), "用“跳过”") {
		t.Errorf("变基空了: %v", err)
	}
	if err := skipHint([]string{"merge", "--continue"}, errors.New("nothing to commit")); err.Error() != "nothing to commit" {
		t.Errorf("合并不该补: %v", err)
	}
	if err := skipHint([]string{"rebase", "--continue"}, errors.New("error: could not lock")); err.Error() != "error: could not lock" {
		t.Errorf("别的失败不该补: %v", err)
	}
	if err := skipHint([]string{"push"}, empty); err != empty {
		t.Errorf("别的命令不该补: %v", err)
	}
}

// ongoing.go：仓库移除（r.Gone()）后跑完的 runStep 不得污染 Toast / Alert，且 Cmd 使用 opCmdLine。
func TestOngoingStepAfterRepoGone(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	r.Extra.GitDir = filepath.Join(r.Root, ".git")

	// 直接拦截排队观察 Op.Cmd 和跑完说什么
	r.Ops.Queue = []*Op{{Label: "blocker"}}
	blocker, _ := r.Ops.Next(r.Ctx())
	a.Ops().runStep(r, "继续变基", nil, []string{"rebase", "--continue", "--end-of-options"})
	if len(r.Ops.Queue) != 1 {
		t.Fatalf("runStep 未入队：%d", len(r.Ops.Queue))
	}
	op := r.Ops.Queue[0]
	if strings.Contains(op.Cmd, "--end-of-options") {
		t.Fatalf("op.Cmd 应经 opCmdLine 省略 --end-of-options：%q", op.Cmd)
	}
	// 清空排队后移除仓库（置 r.Gone()）
	r.Ops.Queue = nil
	blocker.Cancel()
	r.Ops.Finish(blocker)
	a.Repos().removeRepo(r)
	if !r.Gone() {
		t.Fatal("移除后 r.Gone() 应为 true")
	}
	a.Ws.saying = Saying{}
	for _, res := range []opResult{{err: git.ErrCanceled}, {out: "CONFLICT (content)", err: errors.New("exit 1")}, {out: "fatal: bad", err: errors.New("exit 128")}, {}} {
		a.Ops().endOp(r, op, res)
	}
	if a.Ws.saying.Text != "" || a.Win().Alerting() != nil {
		t.Fatalf("r.Gone() 后不应写 Toast/Alert：toast=%q alert=%v", a.Ws.saying.Text, a.Win().Alerting() != nil)
	}
}

// 横幅上的主按钮一路带着走（OngoingStep）：打开冲突文件、光标在第一处；还有标记时去下一处；标记处理完了标记为已解决；
// 换下一个文件，工作区里没有的（这边删了）开 Diff、直接标记；都解决了是继续，做完出合并提交。看"两边的 diff"不算在看那个文件。
func TestOngoingSteps(t *testing.T) {
	repo := testutil.NewRepo(t, "steps")
	lines := func(a, b string) string { return "0\n" + a + "\n2\n3\n4\n5\n6\n" + b + "\n8\n" }
	repo.Write("a.txt", lines("1", "7"))
	repo.Write("gone.txt", "底\n")
	repo.Commit("base")
	repo.Git("switch", "-q", "-c", "other")
	repo.Write("a.txt", lines("他们", "他们"))
	repo.Write("gone.txt", "他们\n")
	repo.Commit("other")
	repo.Git("switch", "-q", "main")
	repo.Write("a.txt", lines("我的", "我的"))
	repo.Git("rm", "-q", "gone.txt")
	repo.Commit("main")
	repo.GitFails("merge", "-q", "other")
	if err := os.Remove(filepath.Join(repo.Root, "gone.txt")); err != nil { // git 把他们那份留在了工作区里：就要这种没有文件的
		t.Fatal(err)
	}
	a, r, wait := ongoingApp(t, repo, git.Merging)
	do := func(want OngoingStep) {
		t.Helper()
		got := a.Ops().OngoingStep(r, nil)
		if got != want {
			t.Fatalf("该做 %+v，是 %+v", want, got)
		}
		a.Ops().DoOngoingStep(r, got)
	}
	cur := func() *docs.Doc { return a.Ed().CurrentDoc() }

	// 看"两边的 diff"：不算在看它，第一步还是打开
	a.Ops().OpenStagesDiff(r, "a.txt")
	do(OngoingStep{Kind: StepOpen, Path: "a.txt"})
	wait("a.txt", func() bool { return cur().IsFile() && cur().Rel == "a.txt" && cur().Buf != nil && !cur().Loading })
	if got := cur().CaretPos().Line; got != 1 {
		t.Errorf("光标该在第一处冲突，在第 %d 行", got)
	}
	do(OngoingStep{Kind: StepNext})
	if b := cur().ConflictBlocks(); len(b) != 2 || cur().CaretPos().Line != b[1].Start {
		t.Errorf("光标该在第二处冲突，在第 %d 行：%+v", cur().CaretPos().Line, b)
	}
	if r.Status.Conflicts != 2 {
		t.Fatalf("走一走不该标记什么：%+v", r.Status)
	}
	for len(cur().ConflictBlocks()) > 0 {
		a.Ops().ResolveCurrent(cur(), docs.TakeOurs)
	}
	do(OngoingStep{Kind: StepResolve, Path: "a.txt"})
	wait("a.txt 解决了", func() bool { return idle(r)() && r.Status.Conflicts == 1 })

	do(OngoingStep{Kind: StepOpen, Path: "gone.txt"})
	if cur().Kind != docs.Diff || cur().Rel != "gone.txt" {
		t.Fatalf("工作区里没有的该开 Diff，开的是 %v %q", cur().Kind, cur().Rel)
	}
	wait("Diff", func() bool { return !cur().Loading })
	do(OngoingStep{Kind: StepResolve, Path: "gone.txt"})
	wait("问删掉还是留下", func() bool { return a.Win().Confirming() != nil })
	a.Win().Accept()
	wait("都解决了", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
	do(OngoingStep{})
	wait("合并完", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if parents := strings.Fields(repo.Git("rev-list", "--parents", "-n1", "HEAD")); len(parents) != 3 {
		t.Errorf("应是合并提交: %v", parents)
	}
}

// 合并停着时提交框收着，解决了也不因为有已暂存的就展开；点开、写了信息才在。
func TestCommitBoxFoldsWhileStopped(t *testing.T) {
	repo := testutil.ConflictRepo(t, "fold", "c.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
	a, r, wait := ongoingApp(t, repo, git.Merging)
	box := func() bool {
		return slices.ContainsFunc(a.Git().GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowCommit })
	}
	if box() {
		t.Error("有冲突时提交框该收着")
	}
	repo.Write("c.txt", "1\n两个都要\n")
	repo.Git("add", "c.txt")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("暂存", func() bool { return idle(r)() && r.Status.Conflicts == 0 && r.Status.Staged == 1 })
	if box() {
		t.Error("解决了、还没继续时提交框该收着")
	}
	a.Git().OpenCommit(r)
	if !box() {
		t.Error("点开了提交框该在")
	}
	*a.Git().CommitMsgInput(r) = "自己写的合并信息"
	a.Git().CloseCommitBox(r)
	if !box() {
		t.Error("写了字的提交框不能收走")
	}
	a.Git().Commit(r)
	wait("提交", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if got := repo.Git("log", "-1", "--format=%s|%p"); !strings.HasPrefix(got, "自己写的合并信息|") || len(strings.Fields(got)) != 2 {
		t.Errorf("应是自己写的信息的合并提交：%q", got)
	}
}

// 主按钮一路点下去：文件大得只读打开时照样认得出标记，先问；不点就什么都没暂存。
func TestOngoingStepBigFile(t *testing.T) {
	pad := strings.Repeat("垫一行，凑够大小\n", docs.MaxEditBytes/20)
	repo := testutil.ConflictRepo(t, "big", "c.txt", "1\n2\n"+pad, "1\n我的\n"+pad, "1\n他们的\n"+pad)
	a, r, wait := ongoingApp(t, repo, git.Merging)
	a.Ops().DoOngoingStep(r, a.Ops().OngoingStep(r, nil))
	d := a.Ed().CurrentDoc()
	wait("打开", func() bool { return !d.Loading })
	if !d.Big {
		t.Fatalf("%d 字节还能编辑，测不到大文件", d.Size)
	}
	a.Ops().DoOngoingStep(r, a.Ops().OngoingStep(r, nil))
	wait("问", func() bool { return a.Win().Confirming() != nil || r.Status.Conflicts == 0 })
	if c := a.Win().Confirming(); c == nil || c.Title != "还有 1 处冲突标记，标成已解决？" {
		t.Fatalf("大文件里的标记也要先问：%+v", c)
	}
	a.Win().Cancel()
	if r.Status.Conflicts != 1 || r.Ops.Busy != "" {
		t.Errorf("没点就不该动：%+v %q", r.Status, r.Ops.Busy)
	}
}

// 看着 HEAD ↔ 工作区的 Diff：文件还在，标记只能在文件里改，主按钮是打开它，不是标记为已解决。
func TestOngoingStepFromDiff(t *testing.T) {
	repo := testutil.ConflictRepo(t, "diff", "c.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
	a, r, wait := ongoingApp(t, repo, git.Merging)
	d := a.Ed().OpenDiff(r, r.Status.Changes[0], true)
	wait("Diff", func() bool { return !d.Loading })
	if got, want := a.Ops().OngoingStep(r, nil), (OngoingStep{Kind: StepOpen, Path: "c.txt"}); got != want {
		t.Errorf("该做 %+v，是 %+v", want, got)
	}
}

// 从来没有标记的冲突（一边删了、二进制、子模块）：标记为已解决就是选了 git 留下的那一份，先说清再做；取消了什么都不动。
func TestResolveWithoutMarkers(t *testing.T) {
	sub := func(t *testing.T) *testutil.Repo {
		main, _ := testutil.SubmoduleRepo(t, "app")
		lib := filepath.Join(main.Root, "vendor", "lib")
		bump := func(msg string) {
			main.Git("-C", lib, "commit", "-q", "--allow-empty", "-m", msg)
			main.Git("commit", "-qam", msg)
		}
		main.Git("switch", "-q", "-c", "feature")
		main.Git("-C", lib, "switch", "-q", "-c", "x")
		bump("他们的")
		main.Git("switch", "-q", "main")
		main.Git("-C", lib, "switch", "-q", "-c", "y", "HEAD~1")
		bump("我们的")
		main.GitFails("merge", "feature")
		return main
	}
	conflict := func(file, base, ours, theirs string) func(*testing.T) *testutil.Repo {
		return func(t *testing.T) *testutil.Repo { return testutil.ConflictRepo(t, "c", file, base, ours, theirs) }
	}
	for _, c := range []struct {
		name, path, button string
		repo               func(*testing.T) *testutil.Repo
	}{
		{"他们删了", "c.txt", "留下文件", conflict("c.txt", "1\n2\n", "1\n我的\n", "")},
		{"二进制", "c.bin", "用现在的文件", conflict("c.bin", "1\x00\n2\n", "1\x00\n我的\n", "1\x00\n他们的\n")},
		{"子模块", "vendor/lib", "用现在的提交", sub},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, r, wait := ongoingApp(t, c.repo(t), git.Merging)
			for i := 0; a.Win().Confirming() == nil; i++ {
				if i == 3 || r.Status.Conflicts == 0 {
					t.Fatalf("没问就过去了：%+v", r.Status)
				}
				st := a.Ops().OngoingStep(r, nil)
				a.Ops().DoOngoingStep(r, st)
				if d := a.Ed().CurrentDoc(); st.Kind == StepOpen {
					wait("打开", func() bool { return !d.Loading })
					continue
				}
				wait("问", func() bool { return a.Win().Confirming() != nil || idle(r)() && r.Status.Conflicts == 0 })
			}
			ask := *a.Win().Confirming()
			if ask.Button != c.button || !strings.Contains(ask.Title, filepath.Base(c.path)) {
				t.Errorf("问的是 %q，按钮 %q", ask.Title, ask.Button)
			}
			a.Win().Cancel()
			if r.Status.Conflicts != 1 || r.Ops.Busy != "" {
				t.Fatalf("取消了不该动：%+v %q", r.Status, r.Ops.Busy)
			}
			a.Ops().MarkResolvedPath(r, c.path) // Git 栏行上的 ✓ 也问
			wait("再问", func() bool { return a.Win().Confirming() != nil })
			a.Win().Accept()
			wait("解决了", func() bool { return idle(r)() && r.Status.Conflicts == 0 })
		})
	}
}

// 拣选的改动都已经在了：说清楚，该做的一步是跳过，没什么可丢就不问；这时又改了文件的照旧先问，状态没读到新改动的也不会丢掉它。
func TestSkipEmptyPick(t *testing.T) {
	setup := func(name string) (*testutil.Repo, *App, *Repo, func(string, func() bool)) {
		repo := testutil.NewRepo(t, name)
		repo.Write("f.txt", "1\n")
		repo.Commit("base")
		repo.Git("switch", "-q", "-c", "side")
		repo.Write("f.txt", "2\n")
		repo.Commit("two")
		repo.Git("switch", "-q", "main")
		repo.Write("f.txt", "2\n")
		repo.Commit("two here")
		a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
		r := a.Ws.Repos[0]
		a.Repos().RefreshRepo(r, WhyManual)
		wait("状态", idle(r))
		a.Ops().CherryPick(r, git.Commit{Hash: repo.Git("rev-parse", "side"), Parents: []string{"x"}, Subject: "two"})
		wait("拣选停下", func() bool { return idle(r)() && r.Extra.Ongoing == git.CherryPicking })
		return repo, a, r, wait
	}

	_, a, r, wait := setup("empty")
	if got := a.Ws.saying; a.Win().Alerting() != nil || !strings.HasSuffix(got.Text, "停下了：这个提交的改动都已经在了") || got.Action != "跳过" {
		t.Fatalf("停下说的是 %q [%s]，弹框 %v", got.Text, got.Action, a.Win().Alerting() != nil)
	}
	if got := OngoingNote(r); got != "这个提交的改动都已经在了" {
		t.Errorf("横幅 %q", got)
	}
	if st := a.Ops().OngoingStep(r, nil); st.Kind != StepSkip || !a.Ops().PrimaryStep(r, nil) {
		t.Errorf("该做的一步 %+v", st)
	}
	a.Ops().ContinueOngoing(r)
	if got := a.Ws.saying; r.Ops.Busy != "" || got.Kind != SayingNot || got.Action != "跳过" {
		t.Errorf("继续应该不跑，说 %+v", got)
	}
	a.Ops().DoOngoingStep(r, a.Ops().OngoingStep(r, nil))
	if a.Win().Confirming() != nil {
		t.Fatal("没什么可丢还问")
	}
	wait("跳过", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })

	repo, a, r, wait := setup("dirty")
	repo.Write("f.txt", "手改的\n") // 状态还没重读
	a.Ops().SkipOngoing(r)
	wait("不跳过", idle(r))
	if b, _ := os.ReadFile(filepath.Join(repo.Root, "f.txt")); string(b) != "手改的\n" || r.Extra.Ongoing != git.CherryPicking {
		t.Fatalf("跳过丢了刚改的：%q，%v", b, r.Extra.Ongoing)
	}
	a.Win().Dismiss(a.Win().Alerting())
	if OngoingEmpty(r) {
		t.Fatal("重读以后还说没剩下改动")
	}
	a.Ops().SkipOngoing(r)
	if a.Win().Confirming() == nil {
		t.Error("有改动时跳过应先问")
	}
}

// 同一步只有一个黑的：标记都处理完的文件在眼前时在它的条上，变基标签在眼前时在标签上，别的时候在横幅上；冲突没了、提交框开着时都不是。
func TestPrimaryStep(t *testing.T) {
	repo := testutil.RebaseRepo(t, "primary")
	a, r, _ := ongoingApp(t, repo, git.Rebasing)
	ops := a.Ops()
	only := func(what string, want *docs.Doc, docs ...*docs.Doc) {
		t.Helper()
		if got := ops.PrimaryStep(r, nil); got != (want == nil) {
			t.Errorf("%s：横幅 %v", what, got)
		}
		for _, d := range docs {
			if got := ops.PrimaryStep(r, d); got != (want == d) {
				t.Errorf("%s：%s 上 %v", what, d.Title, got)
			}
		}
	}
	only("没开标签", nil)
	ops.DoOngoingStep(r, ops.OngoingStep(r, nil)) // 打开 f.txt
	f := a.Ed().CurrentDoc()
	only("还有冲突标记", nil, f)
	ops.ResolveAll(f, docs.TakeTheirs)
	if a.Win().Confirming() != nil {
		a.Win().Accept()
	}
	only("标记处理完了", f, f)
	plan := docs.NewRebase(r.Root, "变基", &docs.RebasePlan{Stopped: true})
	rebaseOf(r).plan = plan.Rebase
	a.Ed().addDoc(plan, true)
	only("变基标签在眼前", plan, plan, f)
	r.Status.Conflicts = 0
	only("没有冲突了，提交框收着", plan, plan, f)
	a.Git().OpenCommit(r)
	if ops.PrimaryStep(r, nil) || ops.PrimaryStep(r, plan) {
		t.Error("提交框开着，提交才是主按钮")
	}
}
