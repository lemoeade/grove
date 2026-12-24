package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 工作树都建在 t.TempDir() 里：主仓库 proj 旁边一个分支工作树（经过符号链接加进工作区）、一个分离 HEAD 的，
// 仓库里面 .claude/worktrees/x 一个；另一个没有工作树的仓库一条工作树命令都不跑。
func TestRepoWorktrees(t *testing.T) {
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.Local)
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.CommitAt("初始", t0)
	side := filepath.Dir(m.Root)
	feat, det := filepath.Join(side, "proj-feat"), filepath.Join(side, "proj-demo")
	nest := filepath.Join(m.Root, ".claude", "worktrees", "x")
	m.Git("worktree", "add", "-q", "-b", "wt/feat", feat)
	m.In(feat).Write("f.txt", "工作树\n")
	m.In(feat).CommitAt("工作树里的提交", t0.Add(2*time.Hour))
	m.Git("worktree", "add", "-q", "--detach", det)
	m.Git("worktree", "add", "-q", "-b", "nest", nest)
	if out := testutil.GitOut(t, m.Root, "ls-files", "-o", "--exclude-standard"); !strings.Contains(out, ".claude/worktrees/x/") {
		t.Fatalf("套在里面的工作树应在 ls-files 里：%q", out)
	}
	o := testutil.NewRepo(t, "other")
	o.Write("b.txt", "二\n")
	o.Commit("一")
	link := filepath.Join(t.TempDir(), "feat-link")
	if err := os.Symlink(feat, link); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	ws := testutil.NamedWorkspace(t, "工作树", m.Root, o.Root, link)
	a, wait := newTestAppIn(t, ws, stateDir)
	showGroups(a)
	a.Repos().RefreshAll(WhyOpen)
	mr, or, lr := a.Ws.Repos[0], a.Ws.Repos[1], a.Ws.Repos[2]
	wait("三个读完", func() bool { return idle(mr)() && idle(or)() && idle(lr)() })

	// 主仓库：三个，不含自己，最新提交的在前
	if len(mr.Wt.List) != 3 || mr.Wt.Linked || mr.Wt.MainRoot != "" || mr.Wt.Err != nil {
		t.Fatalf("主仓库的工作树：%+v linked=%v %v", mr.Wt.List, mr.Wt.Linked, mr.Wt.Err)
	}
	for _, w := range mr.Wt.List {
		if w.Main || git.SamePath(w.Path, m.Root) {
			t.Errorf("列表里有自己：%+v", w)
		}
	}
	if w := mr.Wt.List[0]; w.Branch != "wt/feat" || !w.Time.Equal(t0.Add(2*time.Hour)) {
		t.Errorf("第一个应是最新的 wt/feat：%+v", w)
	}
	if or.HasWorktrees() || or.Wt.List != nil {
		t.Errorf("没有工作树的仓库：%+v", or.Wt.List)
	}
	// 链接的工作树（经过符号链接加进来的）：主的在最前，MainRoot 是主仓库；主仓库列表里那条"已打开"认得出它
	if !lr.Wt.Linked || !git.SamePath(lr.Wt.MainRoot, m.Root) || len(lr.Wt.List) != 3 || !lr.Wt.List[0].Main {
		t.Fatalf("链接的工作树：linked=%v main=%q %+v", lr.Wt.Linked, lr.Wt.MainRoot, lr.Wt.List)
	}
	if a.Wt().WtRepo(mr.Wt.List[0]) != lr || a.Wt().WtRepo(lr.Wt.List[0]) != mr {
		t.Error("已打开：经过符号链接没认出来")
	}
	if wr := a.Wt().WtRepo(wtAt(t, mr, det)); wr != nil {
		t.Errorf("没打开的认成了 %s", wr.Root)
	}

	// 文件树里没有套在里面的工作树
	a.Tree().EnsureFiles(mr)
	wait("文件树", func() bool { return FilesOf(mr).Loaded && !FilesOf(mr).Loading })
	if slices.ContainsFunc(FilesOf(mr).Paths, func(p string) bool { return strings.HasPrefix(p, ".claude") }) || !slices.Contains(FilesOf(mr).Paths, "a.txt") {
		t.Errorf("文件树：%v", FilesOf(mr).Paths)
	}

	// Git 栏：改动下面一行"工作树 3"，默认收着；干净的另一个仓库还是收成一行，链接的工作树那一段不再列一遍（主仓库也开着）
	rows := a.Git().GitRows()
	i := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Repo == mr && cr.Kind == RowWorktrees })
	if i < 2 || rows[i-1].Kind != RowChange || rows[i].Count != 3 || slices.ContainsFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowWorktree }) {
		t.Fatalf("工作树块：%d %+v", i, rows[max(i, 0)])
	}
	if a.Git().WtListed(lr) || a.Git().GitOpen(lr) || hasRow(rows, lr, RowWorktrees) {
		t.Error("主仓库也开着，链接的工作树那一段又列了一遍")
	}
	if a.Git().GitOpen(or) {
		t.Error("干净、没有工作树的仓库应收着")
	}
	a.Git().ToggleWorktrees(mr)
	if n := len(slices.DeleteFunc(slices.Clone(a.Git().GitRows()), func(cr ChangeRow) bool { return cr.Repo != mr || cr.Kind != RowWorktree })); n != 3 || !mr.Wt.Loading {
		t.Fatalf("展开后 %d 行、loading=%v", n, mr.Wt.Loading)
	}
	wait("懒算", func() bool { return mr.Wt.Info != nil && !mr.Wt.Loading })
	if info := mr.Wt.Info[wtAt(t, mr, feat).Path]; info == nil || info.Ahead != 1 || info.Behind != 0 || info.Dirty != 0 || info.Err != nil {
		t.Errorf("wt/feat：%+v", info)
	}
	if info := lr.Wt.Info; info != nil {
		t.Error("收着的块不该算")
	}
	if err := os.WriteFile(filepath.Join(det, "new.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Wt().RefreshWorktrees(mr)
	wait("重算", func() bool {
		return idle(mr)() && !mr.Wt.Loading && mr.Wt.Info[wtAt(t, mr, det).Path] != nil && mr.Wt.Info[wtAt(t, mr, det).Path].Dirty == 1
	})

	// 右栏看工作树的历史：它那个分支往前，提交图在；在 Git 栏里选一项改动就回到自己的历史
	a.Hist().ShowWorktreeHistory(mr, mr.Wt.List[0])
	wait("工作树历史", func() bool { return HistOf(mr).Loaded && !HistOf(mr).Loading })
	h := HistOf(mr)
	if h.At.Name != "wt/feat" || len(h.Commits) != 2 || h.Commits[0].Subject != "工作树里的提交" || !h.HasGraph() || RefHead(mr) != h.Commits[0].Hash {
		t.Fatalf("工作树历史：%q %+v", h.At.Name, h.Commits)
	}
	rows = a.Git().GitRows()
	pickGit(a, slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowChange && cr.Repo == mr }), PickKeys)
	wait("回到自己的历史", func() bool { return HistOf(mr).Loaded && !HistOf(mr).Loading })
	if h.At.Path != "" || len(h.Commits) != 1 || h.Commits[0].Subject != "初始" {
		t.Errorf("点别处之后：%q %+v", h.At.Path, h.Commits)
	}

	// 目录没了：可清理
	if err := os.RemoveAll(det); err != nil {
		t.Fatal(err)
	}
	a.Wt().RefreshWorktrees(mr)
	wait("可清理", func() bool { return idle(mr)() && wtAt(t, mr, det).Prunable && !mr.Wt.Loading })

	// 展开的块记在会话里，重开还展开着
	a.Flush()
	b, wait2 := newTestAppIn(t, ws, stateDir)
	showGroups(b)
	if !PanelOf(b.Ws.Repos[0]).WtOpen || PanelOf(b.Ws.Repos[1]).WtOpen || PanelOf(b.Ws.Repos[2]).WtOpen {
		t.Errorf("重开后 wtOpen：%v %v %v", PanelOf(b.Ws.Repos[0]).WtOpen, PanelOf(b.Ws.Repos[1]).WtOpen, PanelOf(b.Ws.Repos[2]).WtOpen)
	}
	b.Repos().RefreshAll(WhyOpen)
	wait2("重开后懒算", func() bool { return idle(b.Ws.Repos[0])() && b.Ws.Repos[0].Wt.Info != nil && !b.Ws.Repos[0].Wt.Loading })
}

// wtAt 是仓库工作树列表里目录为 dir 的那条。
func wtAt(t *testing.T, r *Repo, dir string) Worktree {
	t.Helper()
	for _, w := range r.Wt.List {
		if git.SamePath(w.Path, dir) {
			return w
		}
	}
	t.Fatalf("%s 的工作树里没有 %s：%+v", r.Name, dir, r.Wt.List)
	return Worktree{}
}

// 写操作只在临时仓库上：新建（默认同级目录、已存在不让建）→ 自动打开；锁定；移除锁着又有改动的，对话框里写着会丢几处、
// 再确认一次锁着的，"同时删除分支"没合并的再问才 -D；检出已有分支；目录删了之后清理。
func TestWorktreeOps(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	m.Git("branch", "free")
	side := filepath.Dir(m.Root)
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "写", m.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))

	// 对话框：默认建新分支，目录跟着分支名走；目录已经有了不让建
	a.Exec("git.newWorktree")
	d := a.Wt().WtDlg()
	if d == nil || d.Kind != WtNew || !d.NewBranch || !d.OpenAfter || d.Repo != r {
		t.Fatalf("对话框：%+v", d)
	}
	d.Name = "wt/fix-io"
	a.Wt().WtDirFollow()
	dir := filepath.Join(side, "proj-fix-io")
	if d.Dir != dir || !a.Wt().WtCanCreate() {
		t.Fatalf("默认目录 %q（要 %q）can=%v", d.Dir, dir, a.Wt().WtCanCreate())
	}
	os.Mkdir(dir, 0o755)
	d.dirAsked = "" // 按目录缓存着：同一个目录不再去看磁盘
	wait("后台看到目录已经有了", func() bool { return !a.Wt().WtCanCreate() })
	os.Remove(dir)
	d.dirAsked = ""
	wait("后台看到目录没了", a.Wt().WtCanCreate)
	if got := WtBranches(r); !slices.Equal(got, []string{"free"}) {
		t.Errorf("能检出的已有分支：%v", got)
	}

	a.Wt().CreateWorktree()
	wait("新建并打开", func() bool {
		return idle(r)() && len(a.Ws.Repos) == 2 && idle(a.Ws.Repos[1])() && len(r.Wt.List) == 1
	})
	wr := a.Ws.Repos[1]
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() || !wr.Wt.Linked || a.Ws.Current() != wr || a.Wt().WtRepo(r.Wt.List[0]) != wr {
		t.Fatalf("新建的工作树：%v linked=%v cur=%v", err, wr.Wt.Linked, a.Ws.Current().Name)
	}
	if got := testutil.GitOut(t, dir, "branch", "--show-current"); got != "wt/fix-io" {
		t.Errorf("新工作树的分支 %q", got)
	}

	// 锁定（带原因）
	a.Wt().LockWorktree(r, r.Wt.List[0])
	a.Wt().WtDlg().Reason = " 在 U 盘上 "
	a.Wt().DoLockWorktree()
	wait("锁定", func() bool { return idle(r)() && len(r.Wt.List) == 1 && r.Wt.List[0].Locked })
	if w := r.Wt.List[0]; w.LockReason != "在 U 盘上" {
		t.Errorf("锁定原因 %q", w.LockReason)
	}

	// 工作树里提交一次（分支就没合并）、再留一个未跟踪的文件；移除：写着 1 处 → 锁着的再确认；再问删分支 → -D
	m.In(dir).Write("b.txt", "工作树\n")
	m.In(dir).Commit("工作树的提交")
	m.In(dir).Write("scratch.txt", "没提交\n")
	a.Wt().RemoveWorktree(r, r.Wt.List[0])
	if a.Wt().WtDlg() == nil || a.Wt().WtDlg().Kind != WtRemove || a.Wt().WtDlg().DeleteBranch {
		t.Fatalf("移除对话框：%+v", a.Wt().WtDlg())
	}
	a.Wt().WtDlg().DeleteBranch = true
	if a.Wt().DoRemoveWorktree(); a.Wt().WtDlg() == nil || a.Wt().WtRemoveWhy() == "" {
		t.Fatal("还没看完会丢什么就能移除")
	}
	lossRead(a, wait)
	if d := a.Wt().WtDlg(); d.Loss.Dirty != 1 || d.Loss.Loose != 0 || d.WtForce() != 2 {
		t.Fatalf("会丢的：%+v", d.Loss)
	}
	a.Wt().DoRemoveWorktree()
	if c := a.Win().Confirming(); c == nil || c.Button != "强制移除" || !strings.Contains(c.Message, "在 U 盘上") {
		t.Fatalf("锁着的没再确认：%+v", c)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("还没确认就删了")
	}
	a.Win().Accept()
	wait("强制移除、问删分支", func() bool { return idle(r)() && a.Win().Confirming() != nil })
	if _, err := os.Stat(dir); !os.IsNotExist(err) || len(a.Ws.Repos) != 1 || len(r.Wt.List) != 0 {
		t.Fatalf("强制移除后：%v 段数 %d %+v", err, len(a.Ws.Repos), r.Wt.List)
	}
	if a.Win().Confirming().Button != "强制删除" || !strings.Contains(testutil.GitOut(t, m.Root, "branch", "--list", "wt/fix-io"), "wt/fix-io") {
		t.Fatalf("没合并的分支应先问：%+v", a.Win().Confirming())
	}
	a.Win().Accept()
	wait("删分支", idle(r))
	if got := testutil.GitOut(t, m.Root, "branch", "--list", "wt/fix-io"); got != "" {
		t.Errorf("分支还在：%q", got)
	}

	// 从一个有同名标签的分支新建
	m.Git("tag", "free")
	a.Wt().NewWorktree(r)
	a.Wt().WtDlg().Name, a.Wt().WtDlg().OpenAfter = "from-free", false
	a.Wt().WtDlg().Base = "free"
	a.Wt().WtDirFollow()
	fromDir := a.Wt().WtDlg().Dir
	a.Wt().CreateWorktree()
	wait("从 free 新建", idle(r))
	if a.Win().Alerting() != nil || len(r.Wt.List) != 1 {
		t.Fatalf("从 free 新建：%q %+v", a.Win().AlertShown().Msg, r.Wt.List)
	}
	m.Git("worktree", "remove", fromDir)
	refresh(a, r, wait)

	// 检出已有的分支，不打开
	a.Wt().NewWorktree(r)
	a.Wt().WtDlg().NewBranch, a.Wt().WtDlg().Existing, a.Wt().WtDlg().OpenAfter = false, "free", false
	a.Wt().WtDirFollow()
	freeDir := filepath.Join(side, "proj-free")
	if a.Wt().WtDlg().Dir != freeDir {
		t.Fatalf("已有分支的默认目录 %q", a.Wt().WtDlg().Dir)
	}
	a.Wt().CreateWorktree()
	wait("检出已有分支", func() bool { return idle(r)() && len(r.Wt.List) == 1 })
	if w := r.Wt.List[0]; w.Branch != "free" || len(a.Ws.Repos) != 1 {
		t.Fatalf("%+v 段数 %d", w, len(a.Ws.Repos))
	}

	// 没有失效的：不问；删掉目录后清理（先列出来、问过再清）
	a.Wt().PruneWorktrees(r)
	wait("没有失效的", func() bool { return a.Ws.saying.Text == "没有失效的工作树" })
	if err := os.RemoveAll(freeDir); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshRepo(r, WhyManual)
	wait("可清理", func() bool { return idle(r)() && len(r.Wt.List) == 1 && r.Wt.List[0].Prunable })
	a.Exec("git.pruneWorktrees")
	wait("清理前问", func() bool { return a.Win().Confirming() != nil })
	if !strings.Contains(a.Win().Confirming().Message, "proj-free") || a.Win().Confirming().Button != "清理" {
		t.Fatalf("清理的确认：%+v", a.Win().Confirming())
	}
	a.Win().Accept()
	wait("清理", func() bool { return idle(r)() && len(r.Wt.List) == 0 })
	if r.HasWorktrees() || slices.ContainsFunc(a.Git().GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowWorktrees }) {
		t.Error("清理后还有工作树块")
	}
}

// lossRead 等移除对话框看完里面会丢什么。
func lossRead(a *App, wait func(string, func() bool)) {
	wait("看完会丢什么", func() bool { return a.Wt().WtDlg().Loss.Read })
}

// 新建工作树的对话框开着时分支变了：列表跟着变，选中的没了、在别处检出了就写明、不让建；还缺什么说得出来。
// 远程分支两处都能选：检出它是建一个跟着它的本地分支，当起点时新分支不跟着它。
func TestNewWorktreeBranches(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	up := filepath.Join(t.TempDir(), "up.git")
	m.Git("init", "-q", "--bare", up)
	m.Git("remote", "add", "origin", up)
	m.Git("branch", "free")
	m.Git("branch", "team/far")
	m.Git("push", "-q", "origin", "main", "team/far")
	m.Git("branch", "-D", "team/far")
	side := filepath.Dir(m.Root)
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "分支", m.Root))
	r := a.Ws.Repos[0]
	refresh(a, r, wait)

	a.Wt().NewWorktree(r)
	d := a.Wt().WtDlg()
	d.OpenAfter = false
	why := func(what, want string) {
		t.Helper()
		if got := a.Wt().WtCreateWhy(); got != want || a.Wt().WtCanCreate() != (want == "") {
			t.Errorf("%s：不能建的原因 %q，要 %q", what, got, want)
		}
	}
	why("刚打开", "还没填分支名")
	d.Name = "main"
	why("重名", "已经有这个名字了")
	d.Name, d.Dir, d.DirEdited = "mine", "", true
	why("没有目录", "还没填目录")
	d.Dir = "proj-mine"
	why("相对的目录", "要写绝对路径")
	d.DirEdited = false
	a.Wt().WtDirFollow()
	why("都填了", "")
	if got := WtBases(r); !slices.Equal(got, []string{"", "free", "main", "origin/main", "origin/team/far"}) {
		t.Errorf("起点：%q", got)
	}
	d.Base = "free"
	why("起点是 free", "")

	a.Wt().WtSetNewBranch(false)
	if d.Existing != "free" || !slices.Equal(WtBranches(r), []string{"free", "origin/team/far"}) {
		t.Errorf("已有分支：选了 %q，能选 %q", d.Existing, WtBranches(r))
	}
	why("已有的 free", "")
	m.Git("worktree", "add", "-q", filepath.Join(side, "elsewhere"), "free")
	refresh(a, r, wait)
	why("在别处检出了", "这个分支刚刚在别的工作树里检出了，换一个")
	m.Git("worktree", "remove", filepath.Join(side, "elsewhere"))
	m.Git("branch", "-D", "free")
	refresh(a, r, wait)
	why("删掉了", "这个分支刚刚被删掉了，换一个")
	if !slices.Equal(WtBranches(r), []string{"origin/team/far"}) {
		t.Errorf("删掉的还在列表里：%q", WtBranches(r))
	}
	a.Wt().WtSetNewBranch(true)
	why("起点删掉了", "这个分支刚刚被删掉了，换一个")

	// 起点是远程分支：新分支不跟着它
	d.Base = "origin/team/far"
	why("起点是远程分支", "")
	a.Wt().CreateWorktree()
	wait("从远程分支新建", func() bool { return idle(r)() && len(r.Wt.List) == 1 })
	if got := testutil.GitOut(t, filepath.Join(side, "proj-mine"), "status", "-sb"); got != "## mine" {
		t.Errorf("从远程分支新建的：%q", got)
	}

	// 检出远程分支：建一个同名的、跟着它的本地分支
	a.Wt().NewWorktree(r)
	d = a.Wt().WtDlg()
	d.OpenAfter = false
	a.Wt().WtSetNewBranch(false)
	dir := filepath.Join(side, "proj-far")
	if d.Existing != "origin/team/far" || !d.WtRemote() || d.WtBranch() != "team/far" || d.WtDir() != dir {
		t.Fatalf("远程分支：%q → %q，目录 %q", d.Existing, d.WtBranch(), d.WtDir())
	}
	a.Wt().CreateWorktree()
	wait("检出远程分支", func() bool { return idle(r)() && len(r.Wt.List) == 2 })
	if got := testutil.GitOut(t, dir, "status", "-sb"); got != "## team/far...origin/team/far" {
		t.Errorf("检出的远程分支：%q", got)
	}
	if got := WtBranches(r); len(got) != 0 {
		t.Errorf("本地已经有了的远程分支还在列表里：%q", got)
	}
}

// 移除开着的工作树：说一声那一段和标签也会关掉，没保存的标签留着。
func TestRemoveOpenWorktree(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "开着", m.Root, dir))
	r, wr := a.Ws.Repos[0], a.Ws.Repos[1]
	refresh(a, r, wait)
	refresh(a, wr, wait)
	w := r.Wt.List[0]
	if got := a.Wt().WtCloses(w); got != "它在工作区里打开的那一段和标签也会关掉。" {
		t.Errorf("开着的：%q", got)
	}
	a.Wt().RemoveWorktree(r, w)
	lossRead(a, wait)
	if d := a.Wt().WtDlg(); d.Loss.Dirty != 0 || d.WtForce() != 0 {
		t.Errorf("没有改动的：%+v", d.Loss)
	}
	a.Wt().DoRemoveWorktree()
	wait("移除", func() bool { return idle(r)() && len(r.Wt.List) == 0 })
	if len(a.Ws.Repos) != 1 || a.Win().Confirming() != nil || a.Wt().WtCloses(w) != "" {
		t.Errorf("移除后：%d 段，%+v", len(a.Ws.Repos), a.Win().Confirming())
	}
}

// 工作树的 HEAD 不在分支上（agent 常这么建）、里面的提交哪个分支都没有：移除后找不回来（它的 reflog 也跟着删），对话框里
// 写着；有分支留着那些提交时不写。只问一次：问着的时候里面又多了提交、改动（agent 还在干活）就不移除。
func TestRemoveDetachedWorktree(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-agent")
	m.Git("worktree", "add", "-q", "--detach", dir)
	m.In(dir).Write("b.txt", "二\n")
	m.In(dir).Commit("只在这里")
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "分离", m.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", func() bool { return idle(r)() && len(r.Wt.List) == 1 })
	gone := func() bool { _, err := os.Stat(dir); return os.IsNotExist(err) }
	ask := func(dirty, loose int) {
		t.Helper()
		a.Wt().RemoveWorktree(r, r.Wt.List[0])
		lossRead(a, wait)
		if l := a.Wt().WtDlg().Loss; l.Dirty != dirty || l.Loose != loose || l.Err != nil || l.LooseErr != nil {
			t.Fatalf("会丢的：%+v，要 %d 处改动、%d 个提交", l, dirty, loose)
		}
	}
	kept := func(what string) {
		t.Helper()
		a.Wt().DoRemoveWorktree()
		wait(what, func() bool { return a.Win().Alerting() != nil || gone() })
		if al := a.Win().AlertShown(); gone() || al.Msg != "工作树 proj-agent 里又有了新的提交或改动，这次没做；看一眼再试" {
			t.Fatalf("%s：%+v", what, al)
		}
		a.Win().Dismiss(a.Win().Alerting())
		wait(what, idle(r))
	}
	ask(0, 1)
	m.In(dir).Write("b.txt", "三\n")
	m.In(dir).Commit("问着的时候又提交了")
	kept("只说了 1 个提交")

	m.In(dir).Git("branch", "keep")
	m.In(dir).Write("scratch.txt", "没提交\n")
	ask(1, 0)
	m.In(dir).Write("later.txt", "问着的时候 agent 又写了\n")
	kept("只说了 1 处改动")

	m.In(dir).Git("clean", "-fdq")
	ask(0, 0)
	m.In(dir).Write("late.txt", "没有改动的，问着的时候也多了\n")
	kept("说的是没有改动")

	ask(1, 0)
	a.Wt().DoRemoveWorktree()
	wait("移除", func() bool { return gone() || a.Win().Confirming() != nil || a.Win().Alerting() != nil })
	if a.Win().Confirming() != nil || a.Win().Alerting() != nil {
		t.Errorf("已经写明了会丢 1 处改动，不该再问：%+v", a.Win().Confirming())
	}
	wait("跑完", idle(r))
}

// 用户设了 status.showUntrackedFiles=no：git worktree remove 自己检查时也看不到未跟踪的文件，会直接删掉。对话框照样写着。
func TestRemoveWorktreeHiddenUntracked(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	m.Git("config", "status.showUntrackedFiles", "no")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	m.In(dir).Write("notes.md", "还没提交过\n")
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "未跟踪", m.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", func() bool { return idle(r)() && len(r.Wt.List) == 1 })
	gone := func() bool { _, err := os.Stat(dir); return os.IsNotExist(err) }
	a.Wt().RemoveWorktree(r, r.Wt.List[0])
	lossRead(a, wait)
	if d := a.Wt().WtDlg(); d.Loss.Dirty != 1 || d.WtForce() != 1 {
		t.Fatalf("没说未跟踪的文件会一起删：%+v", d.Loss)
	}
	a.Wt().DoRemoveWorktree()
	wait("移除", func() bool { return gone() && idle(r)() })
}

// 没能看清里面有没有改动时：锁着的不让移除（强制的话 git 不拦，改动就没了）；没锁的不带 --force，由 git 自己拒绝。
func TestRemoveWorktreeUnread(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	m.In(dir).Write("notes.md", "还没提交过\n")
	m.Git("worktree", "lock", dir)
	if err := os.WriteFile(filepath.Join(m.Root, ".git", "worktrees", "proj-feat", "index"), []byte("坏的索引"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "看不清", m.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", func() bool { return idle(r)() && len(r.Wt.List) == 1 })
	kept := func() {
		t.Helper()
		if _, err := os.Stat(filepath.Join(dir, "notes.md")); err != nil {
			t.Fatalf("没提交的文件没了：%v", err)
		}
	}
	a.Wt().RemoveWorktree(r, r.Wt.List[0])
	lossRead(a, wait)
	d := a.Wt().WtDlg()
	if d.Loss.Err == nil || !strings.Contains(a.Wt().WtRemoveWhy(), "先解锁") {
		t.Fatalf("锁着又没看清的能移除：%+v %q", d.Loss, a.Wt().WtRemoveWhy())
	}
	if a.Wt().DoRemoveWorktree(); a.Wt().WtDlg() != d || a.Win().Confirming() != nil {
		t.Fatal("点不了的移除往下走了")
	}
	kept()
	a.Win().Dismiss(d)

	a.Wt().UnlockWorktree(r, r.Wt.List[0])
	wait("解锁", func() bool { return idle(r)() && len(r.Wt.List) == 1 && !r.Wt.List[0].Locked })
	a.Wt().RemoveWorktree(r, r.Wt.List[0])
	lossRead(a, wait)
	if d := a.Wt().WtDlg(); a.Wt().WtRemoveWhy() != "" || d.WtForce() != 0 {
		t.Fatalf("没锁的：%q --force %d 个", a.Wt().WtRemoveWhy(), d.WtForce())
	}
	a.Wt().DoRemoveWorktree()
	wait("git 不肯", func() bool { return idle(r)() && a.Win().Alerting() != nil })
	kept()
}

// 有子模块的仓库的工作树：干净的能移除（git 要 --force，自己先看过），它和里面的子模块在工作区里打开的段都关掉；问着的
// 时候子模块里多了提交就不移除，外面的 git status 是看不出来的；看不清的不让移除，不管锁没锁。
func TestRemoveWorktreeSubmodule(t *testing.T) {
	m, _ := testutil.SubmoduleRepo(t, "proj")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	in, sub := m.In(dir), m.In(filepath.Join(dir, "vendor", "lib"))
	in.Git("-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init", "--", "vendor/lib")
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "子模块", m.Root, dir, sub.Root))
	r := a.Ws.Repos[0]
	for _, r := range a.Ws.Repos {
		refresh(a, r, wait)
	}
	gone := func() bool { _, err := os.Stat(dir); return os.IsNotExist(err) }
	ask := func(what string, subs ...git.SubLoss) {
		t.Helper()
		a.Wt().RemoveWorktree(r, r.Wt.List[0])
		lossRead(a, wait)
		if d := a.Wt().WtDlg(); d.Loss.Dirty != 0 || !slices.Equal(d.Loss.Subs, subs) || d.WtForce() != 1 || a.Wt().WtRemoveWhy() != "" {
			t.Fatalf("%s：%+v，--force %d 个，%q", what, d.Loss, d.WtForce(), a.Wt().WtRemoveWhy())
		}
	}
	ask("干净的")
	sub.Git("switch", "-q", "-c", "topic")
	sub.Write("new.txt", "新\n")
	sub.Commit("问着的时候提交的")
	in.Commit("记下它")
	a.Wt().DoRemoveWorktree()
	wait("又多了提交", func() bool { return a.Win().Alerting() != nil || gone() })
	if al := a.Win().AlertShown(); gone() || !strings.Contains(al.Msg, "又有了新的提交或改动") {
		t.Fatalf("没说过的提交跟着丢了：%+v", al)
	}
	a.Win().Dismiss(a.Win().Alerting())
	wait("停下", idle(r))
	ask("没推送的提交", git.SubLoss{Path: "vendor/lib", Commits: 1})
	a.Win().Dismiss(a.Wt().WtDlg())

	head := filepath.Join(m.Root, ".git", "worktrees", "proj-feat", "modules", "vendor", "lib", "HEAD")
	if err := os.Rename(head, head+".off"); err != nil {
		t.Fatal(err)
	}
	a.Wt().RemoveWorktree(r, r.Wt.List[0])
	lossRead(a, wait)
	d := a.Wt().WtDlg()
	if d.Loss.Err == nil || a.Wt().WtRemoveWhy() == "" {
		t.Fatalf("没看清的能移除：%+v", d.Loss)
	}
	if a.Wt().DoRemoveWorktree(); a.Wt().WtDlg() != d {
		t.Fatal("点不了的移除往下走了")
	}
	a.Win().Dismiss(d)
	if err := os.Rename(head+".off", head); err != nil {
		t.Fatal(err)
	}

	sub.Git("push", "-q", "origin", "topic")
	ask("推送了的")
	if got := a.Wt().WtCloses(r.Wt.List[0]); got != "它和里面的子模块在工作区里打开的段和标签也会关掉。" {
		t.Errorf("跟着关的：%q", got)
	}
	a.Wt().DoRemoveWorktree()
	wait("移除", func() bool { return idle(r)() && len(r.Wt.List) == 0 })
	if !gone() || len(a.Ws.Repos) != 1 || a.Win().Alerting() != nil {
		t.Errorf("移除后：目录没了 %v，%d 段，%+v", gone(), len(a.Ws.Repos), a.Win().Alerting())
	}
}

// 锁定 / 移除对话框开着时工作树在终端里被移除了：对话框关掉，确认也不跑 git。
func TestWorktreeDialogGone(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	dir := filepath.Join(filepath.Dir(m.Root), "proj-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", dir)
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "没了", m.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", func() bool { return idle(r)() && len(r.Wt.List) == 1 })
	w := r.Wt.List[0]
	for _, open := range []func(){func() { a.Wt().RemoveWorktree(r, w) }, func() { a.Wt().LockWorktree(r, w) }} {
		open()
		d := a.Wt().WtDlg()
		if d == nil || len(r.Wt.List) == 1 && a.Wt().WtGone(d) { // 第二轮开的时候就已经没了
			t.Fatalf("对话框：%+v", d)
		}
		if len(r.Wt.List) == 1 {
			m.Git("worktree", "remove", dir)
			a.Repos().RefreshRepo(r, WhyManual)
			wait("列表里没了", func() bool { return idle(r)() && len(r.Wt.List) == 0 })
		}
		if !a.Wt().WtGone(d) {
			t.Fatal("工作树没了，WtGone 还是 false")
		}
		if d.Kind == WtRemove {
			a.Wt().DoRemoveWorktree()
		} else {
			a.Wt().DoLockWorktree()
		}
		if a.Wt().WtDlg() != nil || r.Ops.Busy != "" || len(r.Ops.Queue) != 0 {
			t.Errorf("确认后还跑了 git：dlg=%v busy=%q queue=%d", a.Wt().WtDlg(), r.Ops.Busy, len(r.Ops.Queue))
		}
		wait("没在跑", idle(r))
		if c := a.Win().Confirming(); c != nil {
			t.Errorf("又问了：%+v", c)
		}
	}
}

// 切到在别的工作树里检出的分支：不跑 git（它会拒绝），提示在哪检出。
func TestSwitchRefusedElsewhere(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	m.Git("worktree", "add", "-q", "-b", "feat", filepath.Join(filepath.Dir(m.Root), "proj-feat"))
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "切", m.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	i := slices.IndexFunc(r.Branches, func(b git.Branch) bool { return b.Name == "feat" })
	if i < 0 || !r.Branches[i].CheckedOutElsewhere(r.Root) {
		t.Fatalf("分支：%+v", r.Branches)
	}
	a.Ops().SwitchBranch(r, r.Branches[i])
	if a.Ws.saying.Text != "feat 已在 proj-feat 检出" || r.Ops.Busy != "" || len(r.Ops.Queue) != 0 || a.Win().Confirming() != nil {
		t.Errorf("toast %q busy %q", a.Ws.saying.Text, r.Ops.Busy)
	}
	if got := testutil.GitOut(t, m.Root, "branch", "--show-current"); got != "main" {
		t.Errorf("当前分支 %q", got)
	}
}

// 在算工作树状态时块收起来（或仓库没了工作树）：那轮作废，Loading 也得跟着清，不然标题一直转圈。
func TestWtInfoCancelClearsLoading(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	r := a.Ws.Current()
	wts := []Worktree{{Worktree: git.Worktree{Path: filepath.Join(t.TempDir(), "wt"), Branch: "wt"}}}

	r.Wt.List, r.Wt.Loading = wts, true // 上一轮还在算
	PanelOf(r).WtOpen, PanelOf(r).wtAuto = false, false
	a.Wt().setWorktrees(r, git.Extra{}, wtList{real: r.Root, wts: wts})
	if r.Wt.Loading {
		t.Error("块收着、那轮作废了，Loading 还是真的")
	}

	r.Wt.Loading = true
	a.Wt().clearWorktrees(r)
	if r.Wt.Loading {
		t.Error("没有工作树了，Loading 还是真的")
	}
}

// "新建工作树"对话框每画一帧都问目录在不在：画的时候不碰磁盘（挂死的网络卷上每敲一个字都会卡住窗口），
// 目录变了在后台看一次，看完才报"这个目录已经有了"；同一个目录不再去看。
func TestWtDirProbedInBackground(t *testing.T) {
	m := testutil.NewRepo(t, "proj")
	m.Write("a.txt", "一\n")
	m.Commit("初始")
	a, wait := newTestApp(t, testutil.NamedWorkspace(t, "目录", m.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))

	a.Wt().NewWorktree(r)
	d := a.Wt().WtDlg()
	if d == nil {
		t.Fatal("没开对话框")
	}
	d.Name = "feat"
	d.Dir = t.TempDir() // 已经有了的目录
	if a.Wt().WtDirExists() {
		t.Fatal("画的时候同步看了磁盘：这一帧就知道目录在")
	}
	wait("后台看完", a.Wt().WtDirExists)
	if a.Wt().WtCanCreate() {
		t.Error("目录已经有了还能建")
	}
	asked := d.dirProbing.Count()
	for range 3 {
		a.Wt().WtDirExists()
	}
	if d.dirProbing.Count() != asked {
		t.Errorf("同一个目录又去看了 %d 次", d.dirProbing.Count()-asked)
	}
	d.Dir = filepath.Join(d.Dir, "new")
	if a.Wt().WtDirExists() || !a.Wt().WtCanCreate() {
		t.Error("换成不在的目录后应能建")
	}
}
