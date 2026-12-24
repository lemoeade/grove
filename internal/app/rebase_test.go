package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// rebaseApp 在仓库（和 more 里的）上开应用、读好 repo 的状态和当前分支的历史。
func rebaseApp(t *testing.T, repo *testutil.Repo, more ...string) (*App, *Repo, func(string, func() bool)) {
	t.Helper()
	a, wait := newTestApp(t, testutil.Workspace(t, append([]string{repo.Root}, more...)...))
	r := a.Ws.Repos[0]
	a.UseRepo(r)
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Hist().SetHistAll(false)
	a.Hist().LoadHistory(r, true)
	wait("历史", func() bool { return HistOf(r).Loaded && !HistOf(r).Loading && len(HistOf(r).Commits) > 0 })
	return a, r, wait
}

// linearRepo 建 base 加 n 个提交的仓库，第 i 个提交加 i.txt、信息 "c<i>"；返回各提交（base 在 [0]）。
func linearRepo(t *testing.T, name string, n int) *testutil.Repo {
	t.Helper()
	repo := testutil.NewRepo(t, name)
	repo.Write("f.txt", "1\n2\n3\n")
	repo.Commit("base")
	for i := 1; i <= n; i++ {
		repo.Write(fmt.Sprintf("%d.txt", i), fmt.Sprintf("%d\n", i))
		repo.Commit(fmt.Sprintf("c%d", i))
	}
	return repo
}

// 开向导：范围是 HEAD 到选的提交，最老的在上面、全是 pick，Base 是它的父提交（根提交为空）；第一条不能并入；
// squash 的默认信息是上一条（连着并入的几条合在一起）加这一条，改过的不再跟；挪行、重置；不能开的几种情况。
func TestRebasePlan(t *testing.T) {
	repo := linearRepo(t, "plan", 3)
	repo.Git("commit", "-q", "--amend", "-m", "c3", "-m", "正文三")
	a, r, _ := rebaseApp(t, repo, testutil.NewRepo(t, "other").Root) // 两个仓库：有所有仓库视图
	h := HistOf(r)
	c3, c2, c1, base := h.Commits[0], h.Commits[1], h.Commits[2], h.Commits[3]

	if cs, why := a.Hist().RebaseRange(r, c1); why != "" || len(cs) != 3 || cs[0].Hash != c3.Hash {
		t.Fatalf("c1 起的范围 %d 个，why %q", len(cs), why)
	}
	a.Ops().OpenRebase(r, c1)
	d := a.Ed().CurrentDoc()
	if d == nil || d.Kind != docs.Rebase || d.Title != "交互式变基 · plan · 3 个提交" || !a.Win().WantsFocus(FocusEditor) {
		t.Fatalf("向导标签 %+v", d)
	}
	p := d.Rebase
	if p.Base != base.Hash || p.Head != c3.Hash || len(p.Steps) != 3 || p.Steps[0].Commit.Hash != c1.Hash || p.Steps[2].Commit.Hash != c3.Hash {
		t.Fatalf("计划 base %s head %s，%d 步", p.Base, p.Head, len(p.Steps))
	}
	if why := RebaseProblem(p); why != "还没改什么" {
		t.Errorf("没改时 %q", why)
	}

	a.Ops().SetRebaseAction(p, 0, docs.RebaseSquash)
	if p.Steps[0].Action != docs.RebasePick || a.Ws.saying.Text != "前面没有能并入的提交" {
		t.Errorf("第一条 squash：%v，toast %q", p.Steps[0].Action, a.Ws.saying.Text)
	}
	a.Ops().SetRebaseAction(p, 1, docs.RebaseSquash)
	if got := p.Steps[1].Msg; got != "c1\n\nc2" {
		t.Errorf("c2 squash 的默认信息 %q", got)
	}
	a.Ops().SetRebaseAction(p, 2, docs.RebaseSquash)
	if got := p.Steps[2].Msg; got != "c1\n\nc2\n\nc3\n\n正文三" {
		t.Errorf("连着两条 squash 的默认信息 %q", got)
	}
	p.Steps[1].Msg = "一和二" // 像在框里打了字
	p.Defaults()
	if !p.Steps[1].Edited || p.Steps[2].Msg != "一和二\n\nc3\n\n正文三" {
		t.Errorf("改了上一条：edited %v，下一条 %q", p.Steps[1].Edited, p.Steps[2].Msg)
	}
	if RebaseResult(p) != 1 || RebaseCounts(p) != "pick 1、squash 2" || RebaseProblem(p) != "" {
		t.Errorf("结果 %d 个，%q，problem %q", RebaseResult(p), RebaseCounts(p), RebaseProblem(p))
	}
	p.Steps[1].Msg = "  \n"
	if why := RebaseProblem(p); why != "第 2 行的提交信息是空的" {
		t.Errorf("空信息 %q", why)
	}
	a.Ops().SetRebaseAction(p, 0, docs.RebaseDrop)
	if !CanMeld(p, 2) || CanMeld(p, 1) || RebaseProblem(p) != "第 2 行前面没有能并入的提交" {
		t.Errorf("第一条丢掉后：problem %q", RebaseProblem(p))
	}

	a.Ops().ResetRebase(p)
	a.Ops().MoveRebaseStep(p, 2, -1)
	if p.Steps[1].Commit.Hash != c3.Hash || p.Sel != 1 || !p.Changed() {
		t.Errorf("上移：第 2 行 %s，选中 %d", p.Steps[1].Commit.Subject, p.Sel)
	}
	a.Ops().MoveRebaseStep(p, 0, -1) // 第一行上不去
	a.Ops().ResetRebase(p)
	if p.Changed() || p.Steps[1].Commit.Hash != c2.Hash || p.Steps[1].Action != docs.RebasePick {
		t.Errorf("重置后 %+v", p.Steps)
	}

	// 再开同一个仓库：没开始的换成新的范围
	a.Ops().OpenRebase(r, base)
	if d2 := a.Ed().CurrentDoc(); d2 != d || len(d.Rebase.Steps) != 4 || d.Rebase.Base != "" {
		t.Errorf("从根提交开：同一个标签 %v，%d 步，base %q", d2 == d, len(d.Rebase.Steps), d.Rebase.Base)
	}
	if d.Title != "交互式变基 · plan · 4 个提交" || len(a.Ed().AllDocs()) != 1 {
		t.Errorf("标题 %q，%d 个标签", d.Title, len(a.Ed().AllDocs()))
	}
	d.Rebase.Stopped = true
	a.Ops().OpenRebase(r, c2)
	if len(d.Rebase.Steps) != 4 || a.Ws.saying.Text != "这个仓库的变基还没结束" {
		t.Errorf("停着的不换：%d 步，toast %q", len(d.Rebase.Steps), a.Ws.saying.Text)
	}
	d.Rebase.Stopped = false

	// 开不了的：所有仓库视图、进行中的操作、合并提交、超过上限
	a.Hist().SetHistAll(true)
	if _, why := a.Hist().RebaseRange(r, c1); why == "" || a.Hist().RebaseView(r) {
		t.Error("所有仓库视图里能开")
	}
	a.Hist().SetHistAll(false)
	HistOf(r).src.agent = true // 只看 agent 写的：列出来的不是连着的一条
	if a.Hist().RebaseView(r) {
		t.Error("只看 agent 的提交时能开")
	}
	HistOf(r).src.agent = false
	r.Extra.Ongoing = git.Merging
	if _, why := a.Hist().RebaseRange(r, c1); why != "有进行中的操作" {
		t.Errorf("进行中 %q", why)
	}
	r.Extra.Ongoing = git.NoOp
	saved := h.Commits
	m := git.Commit{Hash: "m", Parents: []string{c3.Hash, "x"}}
	h.Commits, r.Extra.Head = append([]git.Commit{m}, saved...), "m"
	if _, why := a.Hist().RebaseRange(r, c1); why != "范围里有合并提交" {
		t.Errorf("合并提交 %q", why)
	}
	long := make([]git.Commit, RebaseLimit+2)
	for i := range long {
		long[i] = git.Commit{Hash: fmt.Sprint("h", i), Parents: []string{fmt.Sprint("h", i+1)}}
	}
	h.Commits, r.Extra.Head = long, "h0"
	if _, why := a.Hist().RebaseRange(r, long[RebaseLimit-1]); why != "" {
		t.Errorf("正好 %d 个 %q", RebaseLimit, why)
	}
	if _, why := a.Hist().RebaseRange(r, long[RebaseLimit]); why != "一次最多 100 个提交" {
		t.Errorf("超过上限 %q", why)
	}
	if _, why := a.Hist().RebaseRange(r, git.Commit{Hash: "nope"}); why == "" {
		t.Error("不在列表里的提交能开")
	}
}

// 计划写成 todo：squash / fixup 都是 fixup，一组最后一条之后 exec 合在一起的信息；reword 是 pick + exec；
// 信息没变的 reword 不加 exec；路径里的单引号按 shell 的写法转义；写信息文件出错就报错。
func TestRebaseTodo(t *testing.T) {
	commit := func(h, subject, body string) git.Commit { return git.Commit{Hash: h, Subject: subject, Body: body} }
	p := &docs.RebasePlan{Steps: []docs.RebaseStep{
		{Commit: commit("A", "a", "正文 a"), Action: docs.RebasePick},
		{Commit: commit("B", "b", ""), Action: docs.RebaseSquash},
		{Commit: commit("C", "c", ""), Action: docs.RebaseFixup},
		{Commit: commit("D", "d", ""), Action: docs.RebaseDrop},
		{Commit: commit("E", "e", ""), Action: docs.RebaseReword, Msg: "e2", Def: "e"},
		{Commit: commit("F", "f", ""), Action: docs.RebaseEdit},
		{Commit: commit("G", "g", ""), Action: docs.RebaseSquash},
		{Commit: commit("H", "h", ""), Action: docs.RebaseReword},
	}}
	var msgs []string
	todo, err := RebaseTodo(p, func(text string) (string, error) {
		msgs = append(msgs, text)
		return fmt.Sprintf("/tmp/it's %d.msg", len(msgs)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	amend := func(n int) string {
		return fmt.Sprintf("exec git -c core.editor=true commit --amend -q -F '/tmp/it'\\''s %d.msg'\n", n)
	}
	want := "pick A\nfixup B\nfixup C\ndrop D\n" + amend(1) + "pick E\n" + amend(2) + "edit F\nfixup G\n" + amend(3) + "pick H\n"
	if todo != want {
		t.Errorf("todo:\n%s\n要:\n%s", todo, want)
	}
	if strings.Join(msgs, "|") != "a\n\n正文 a\n\nb|e2|f\n\ng" {
		t.Errorf("信息 %q", msgs)
	}
	if shellQuote("a'b") != `'a'\''b'` {
		t.Errorf("shellQuote %s", shellQuote("a'b"))
	}
	if _, err := RebaseTodo(p, func(string) (string, error) { return "", os.ErrPermission }); err == nil {
		t.Error("写信息出错没报错")
	}

	// 写进临时文件：todo、两个信息…结尾一个换行
	todoPath, files, err := writeRebaseFiles(p)
	if err != nil {
		t.Fatal(err)
	}
	defer removeFiles(files)
	if len(files) != 4 || files[3] != todoPath || !strings.HasSuffix(todoPath, ".todo") || !strings.HasPrefix(filepath.Base(todoPath), "workbench-rebase-") {
		t.Fatalf("临时文件 %q", files)
	}
	if b, _ := os.ReadFile(files[1]); string(b) != "e2\n" {
		t.Errorf("reword 的信息文件 %q", b)
	}
	if b, _ := os.ReadFile(todoPath); !strings.Contains(string(b), shellQuote(files[0])) {
		t.Errorf("todo 里没有信息文件的路径:\n%s", b)
	}
}

// 6 个提交：c6 挪到 c1 后面并入（squash，改了信息）、c2 丢掉、c3 改信息、c4 并入 c3（fixup）、c5 不动 → 3 个；
// 工作区有没提交的改动，先自动贮藏、做完恢复。先问；跑完 toast、关掉向导、删临时文件。
func TestRebaseRun(t *testing.T) {
	repo := linearRepo(t, "run", 6)
	repo.Write("f.txt", "1\n2\n3\n脏\n")
	a, r, wait := rebaseApp(t, repo)
	h := HistOf(r)
	c1, base := h.Commits[5], h.Commits[6]
	a.Ops().OpenRebase(r, c1)
	d := a.Ed().CurrentDoc()
	p := d.Rebase
	for i := 5; i > 1; i-- {
		a.Ops().MoveRebaseStep(p, i, -1)
	}
	if p.Steps[1].Commit.Subject != "c6" || p.Sel != 1 {
		t.Fatalf("c6 没挪上去：%s", p.Steps[1].Commit.Subject)
	}
	a.Ops().SetRebaseAction(p, 1, docs.RebaseSquash)
	p.Steps[1].Msg = "一和六"
	a.Ops().SetRebaseAction(p, 2, docs.RebaseDrop)
	a.Ops().SetRebaseAction(p, 3, docs.RebaseReword)
	p.Steps[3].Msg = "三（改）"
	a.Ops().SetRebaseAction(p, 4, docs.RebaseFixup)
	if RebaseResult(p) != 3 || RebaseProblem(p) != "" {
		t.Fatalf("结果 %d 个，problem %q", RebaseResult(p), RebaseProblem(p))
	}

	a.Ops().StartRebase(d)
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "改写 6 个提交？" || a.Win().Confirming().Button != "开始变基" ||
		!strings.Contains(a.Win().Confirming().Message, "没提交的改动先自动贮藏") || r.Ops.Busy != "" {
		t.Fatalf("先问：%+v，busy %q", a.Win().Confirming(), r.Ops.Busy)
	}
	a.Win().Accept()
	if r.Ops.Busy != "交互式变基" || !p.Running || len(p.Files) != 3 || RebaseProblem(p) == "" {
		t.Fatalf("跑起来：busy %q running %v，%d 个临时文件", r.Ops.Busy, p.Running, len(p.Files))
	}
	files := p.Files
	wait("变基", func() bool { return idle(r)() && !p.Running })
	if a.Ws.saying.Text != "变基完成：6 个提交 → 3 个" || a.Win().Alerting() != nil {
		t.Fatalf("toast %q，alert %q %q\n%s", a.Ws.saying.Text, a.Win().AlertShown().Title, a.Win().AlertShown().Msg, a.W.Output[len(a.W.Output)-1].Text)
	}
	if a.Ed().GroupOf(d) != nil || rebaseOf(r).plan != nil || len(p.Files) != 0 {
		t.Error("做完向导还开着 / 计划还挂着")
	}
	for _, f := range files {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("临时文件 %s 还在", f)
		}
	}
	if log := repo.Git("log", "--format=%s"); log != "c5\n三（改）\n一和六\nbase" {
		t.Errorf("变基后的历史:\n%s", log)
	}
	if out := repo.Git("show", "--stat", "--format=", "HEAD~2"); !strings.Contains(out, "1.txt") || !strings.Contains(out, "6.txt") {
		t.Errorf("一和六改的文件:\n%s", out)
	}
	if out := repo.Git("ls-files"); strings.Contains(out, "2.txt") {
		t.Errorf("丢掉的 c2 还在:\n%s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(repo.Root, "f.txt")); string(b) != "1\n2\n3\n脏\n" || repo.Git("stash", "list") != "" {
		t.Errorf("自动贮藏没恢复：f.txt %q，stash %q", b, repo.Git("stash", "list"))
	}
	last := a.W.Output[len(a.W.Output)-1]
	if want := fmt.Sprintf("$ git rebase -i %s（6 个提交：pick 2、reword 1、squash 1、fixup 1、drop 1）", git.Short(base.Hash)); last.Title != want {
		t.Errorf("输出栏 %q，要 %q", last.Title, want)
	}
}

// 停在 edit：不弹失败，标签和横幅写停下的原因、临时文件留着（后面 reword 的 exec 还要读），继续完以后标签自己关掉、删临时文件。
func TestRebaseEditStops(t *testing.T) {
	repo := linearRepo(t, "edit", 3)
	a, r, wait := rebaseApp(t, repo)
	a.Ops().OpenRebase(r, HistOf(r).Commits[2])
	d := a.Ed().CurrentDoc()
	p := d.Rebase
	a.Ops().SetRebaseAction(p, 1, docs.RebaseEdit)
	a.Ops().SetRebaseAction(p, 2, docs.RebaseReword)
	p.Steps[2].Msg = "三！"
	a.Ops().StartRebase(d)
	a.Win().Accept()
	wait("停在 edit", func() bool { return idle(r)() && !p.Running && r.Extra.Ongoing == git.Rebasing })
	if at := RebaseAt(r, p); at != 1 {
		t.Errorf("停在计划的第 %d 步，要 1（从 0 起）", at)
	}
	if !p.Stopped || OngoingNote(r) != "停在 edit 这一步，改完再继续" || a.Win().Alerting() != nil {
		t.Fatalf("停下：stopped %v note %q alert %v", p.Stopped, OngoingNote(r), a.Win().Alerting() != nil)
	}
	if a.Ws.saying.Text != "" { // 标签就在眼前，上面写着
		t.Errorf("标签在眼前还弹了 %q", a.Ws.saying.Text)
	}
	if at := r.Extra.Progress; at.Step != 2 || at.Total != 3 || at.Stop != "edit" { // 改提交信息的 exec 不算一步
		t.Errorf("停在 %+v", at)
	}
	if a.Ed().GroupOf(d) == nil || rebaseOf(r).plan != p || len(p.Files) != 2 || RebaseProblem(p) != "这次变基已经开始了" {
		t.Fatalf("停下后向导 / 计划：%d 个文件", len(p.Files))
	}
	for _, f := range p.Files {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("停下时临时文件没了：%v", err)
		}
	}
	files := p.Files
	a.Ops().ContinueOngoing(r)
	wait("继续变基", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp })
	if a.Ed().GroupOf(d) != nil || rebaseOf(r).plan != nil || len(p.Files) != 0 {
		t.Errorf("继续完：标签还开着 %v，%d 个文件", a.Ed().GroupOf(d) != nil, len(p.Files))
	}
	for _, f := range files {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("临时文件 %s 还在", f)
		}
	}
	if log := repo.Git("log", "--format=%s"); log != "三！\nc2\nc1\nbase" {
		t.Errorf("继续以后的历史:\n%s", log)
	}
}

// 换顺序造出冲突：停下、写着几个文件有冲突；向导关了临时文件也留着，横幅里中止以后才删，HEAD 回到原来的。
func TestRebaseConflictStops(t *testing.T) {
	repo := testutil.NewRepo(t, "conflict")
	repo.Write("f.txt", "1\n2\n3\n")
	repo.Commit("base")
	repo.Write("f.txt", "1\nA\n3\n")
	repo.Commit("改成 A")
	repo.Write("f.txt", "1\nB\n3\n")
	repo.Commit("改成 B")
	head := repo.Git("rev-parse", "HEAD")
	a, r, wait := rebaseApp(t, repo)
	a.Ops().OpenRebase(r, HistOf(r).Commits[1])
	d := a.Ed().CurrentDoc()
	p := d.Rebase
	a.Ops().MoveRebaseStep(p, 1, -1)
	a.Ops().StartRebase(d)
	a.Win().Accept()
	wait("冲突", func() bool { return idle(r)() && !p.Running && r.Extra.Ongoing == git.Rebasing })
	if !p.Stopped || OngoingNote(r) != "还有 1 个文件有冲突" || a.Win().Alerting() != nil || r.Status.Conflicts == 0 {
		t.Fatalf("冲突停下：stopped %v note %q alert %v conflicts %d", p.Stopped, OngoingNote(r), a.Win().Alerting() != nil, r.Status.Conflicts)
	}
	files := p.Files
	a.Ed().CloseDoc(d)
	if a.Ed().GroupOf(d) != nil || len(p.Files) == 0 {
		t.Fatal("关向导：标签还在，或临时文件删早了")
	}
	if _, err := os.Stat(files[0]); err != nil {
		t.Fatalf("关了向导临时文件就没了：%v", err)
	}
	a.Ops().AbortOngoing(r)
	a.Win().Accept()
	wait("中止变基", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp && !p.Stopped })
	if rebaseOf(r).plan != nil {
		t.Error("中止以后计划还挂在仓库上")
	}
	if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
		t.Errorf("中止以后临时文件还在：%v", err)
	}
	if got := repo.Git("rev-parse", "HEAD"); got != head {
		t.Errorf("中止以后 HEAD %s，要 %s", got, head)
	}
}

// 停下的变基中止了（在这里或终端里都一样）：标签留着，又是能改、能开始的计划；终端里继续完的，标签自己关掉。
func TestRebaseAfterStop(t *testing.T) {
	repo := linearRepo(t, "after", 3)
	a, r, wait := rebaseApp(t, repo)
	a.Ops().OpenRebase(r, HistOf(r).Commits[2])
	d := a.Ed().CurrentDoc()
	p := d.Rebase
	start := func() {
		t.Helper()
		if why := a.Ops().StartWhy(d); why != "" {
			t.Fatalf("不能开始：%q", why)
		}
		a.Ops().StartRebase(d)
		a.Win().Accept()
		wait("停在 edit", func() bool { return idle(r)() && p.Stopped && RebaseAt(r, p) == 1 })
	}
	back := func(how string) {
		t.Helper()
		wait(how+"以后又能改了", func() bool { return idle(r)() && r.Extra.Ongoing == git.NoOp && !p.Stopped })
		if a.Ed().GroupOf(d) == nil || p.Steps[1].Action != docs.RebaseEdit || len(p.Files) != 0 || RebaseAt(r, p) != -1 {
			t.Fatalf("%s以后：标签开着 %v，第 2 步 %v，%d 个文件", how, a.Ed().GroupOf(d) != nil, p.Steps[1].Action, len(p.Files))
		}
	}
	a.Ops().SetRebaseAction(p, 1, docs.RebaseEdit)
	start()
	if a.Ops().ResetRebase(p); !p.Changed() {
		t.Error("停着的时候重置了计划")
	}
	a.Ops().AbortOngoing(r)
	a.Win().Accept()
	back("中止")
	start()
	repo.Git("rebase", "--abort")
	a.Repos().RefreshRepo(r, WhyManual)
	back("终端里中止")
	start()
	repo.Write("2.txt", "改过\n")
	repo.Git("commit", "-q", "-a", "--amend", "--no-edit")
	repo.Git("rebase", "--continue")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("终端里继续完，标签关掉", func() bool { return a.Ed().GroupOf(d) == nil })
	if len(p.Files) != 0 || rebaseOf(r).plan != nil {
		t.Errorf("还剩 %d 个临时文件", len(p.Files))
	}
}

// 贮藏放回留下的冲突没有进行中的操作，变基一样开始不了；原因和按钮上说的是同一句。
func TestRebaseStartWhy(t *testing.T) {
	repo := linearRepo(t, "why", 3)
	repo.Write("3.txt", "贮藏的\n")
	repo.Git("stash")
	repo.Write("3.txt", "提交的\n")
	repo.Commit("c4")
	a, r, wait := rebaseApp(t, repo)
	a.Ops().OpenRebase(r, HistOf(r).Commits[2])
	d := a.Ed().CurrentDoc()
	if why := a.Ops().StartWhy(d); why != "还没改什么" {
		t.Errorf("没改过的计划：%q", why)
	}
	a.Ops().SetRebaseAction(d.Rebase, 1, docs.RebaseDrop)
	if why := a.Ops().StartWhy(d); why != "" {
		t.Errorf("改过了还说 %q", why)
	}
	if s := StashNote(r); s != "" {
		t.Errorf("没有改动还说 %q", s)
	}
	repo.GitFails("stash", "apply")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("冲突", func() bool { return idle(r)() && r.Status.Conflicts == 1 })
	if r.Extra.Ongoing != git.NoOp {
		t.Fatalf("进行中的操作 %v", r.Extra.Ongoing)
	}
	a.Ops().StartRebase(d)
	if why := a.Ops().StartWhy(d); why != "有没解决的冲突，现在不能变基" || a.Ws.saying.Text != why || a.Win().Confirming() != nil {
		t.Errorf("有冲突：%q，提示 %q", why, a.Ws.saying.Text)
	}
}

// 仓库里有排着的 git 命令时不开始变基；问完到排到它之间 HEAD 变了（终端里又提交了）：不跑，提示，新提交还在、
// 临时文件删掉。
func TestRebaseHeadMoved(t *testing.T) {
	repo := linearRepo(t, "moved", 3)
	a, r, wait := rebaseApp(t, repo)
	a.Ops().OpenRebase(r, HistOf(r).Commits[2])
	d := a.Ed().CurrentDoc()
	p := d.Rebase
	a.Ops().SetRebaseAction(p, 1, docs.RebaseDrop)

	r.Ops.Queue = append(r.Ops.Queue, &Op{Label: "排着的"})
	a.Ops().StartRebase(d)
	if a.Win().Confirming() != nil || a.Ws.saying.Text != "等仓库里的 git 命令跑完再变基" {
		t.Fatalf("有排着的命令还问了：%+v，toast %q", a.Win().Confirming(), a.Ws.saying.Text)
	}
	r.Ops.Queue = nil

	a.Ops().StartRebase(d)
	if a.Win().Confirming() == nil {
		t.Fatal("没问")
	}
	repo.Write("x.txt", "x\n")
	repo.Commit("外面的")
	a.Win().Accept()
	files := p.Files
	wait("核对 HEAD", func() bool { return idle(r)() && !p.Running })
	if msg := a.Win().AlertShown().Msg; msg != "仓库的 HEAD 变了，从历史里重新开一次向导" {
		t.Fatalf("提示 %q", msg)
	}
	if log := repo.Git("log", "--format=%s"); log != "外面的\nc3\nc2\nc1\nbase" || r.Extra.Ongoing != git.NoOp {
		t.Fatalf("HEAD 变了还变基了:\n%s", log)
	}
	for _, f := range files {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("临时文件 %s 还在", f)
		}
	}
}
