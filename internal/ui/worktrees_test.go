package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestWorktreeBlock 是 Git 栏里的"工作树"块。临时仓库 proj 旁边两个工作树：wt/feat（提交了一次、
// 还有一处改动）和一个分离 HEAD 的。块头和展开后懒算的状态、单击看分支历史和右栏的胶囊、右键在工作区中打开
// （"工作树"标签、状态栏、"已打开"）、分支菜单里在别处检出的分支灰着，新建 / 锁定 / 移除的对话框。
// 写操作都在 t.TempDir() 的临时仓库上。
func TestWorktreeBlock(t *testing.T) {
	r := testutil.NewRepo(t, "proj")
	r.Write("a.txt", "一\n")
	r.Commit("初始")
	side := filepath.Dir(r.Root)
	feat, demo := filepath.Join(side, "proj-feat"), filepath.Join(side, "proj-demo")
	r.Git("worktree", "add", "-q", "-b", "wt/feat", feat)
	r.Git("worktree", "add", "-q", "--detach", demo)
	f := r.In(feat)
	f.Write("b.txt", "二\n")
	f.Commit("工作树里的提交")
	f.Write("b.txt", "改\n")
	head := r.Git("rev-parse", "HEAD")

	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), termState(t, false))
	showGroups(a)
	a.Exec("view.git")
	pr := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("工作树列表", func() bool { return uitest.AllLoaded(a)() && len(uitest.Worktrees(pr)) == 2 })
	mustText(t, tt, "工作树")
	if tt.HasText("wt/feat") || uitest.WorktreeInfo(pr) != nil {
		t.Fatalf("块默认收着、不算状态：%q", tt.Texts())
	}

	// 展开：两行，状态懒算出来；组头只有图标和个数。wt/feat 有改动（文件夹加改动数徽标），分离 HEAD 的写短哈希、
	// 就是一个文件夹；路径、分支都只在悬停提示里
	mustClick(t, tt, "展开 工作树")
	wait("懒算的状态", func() bool {
		return uitest.WorktreeInfo(pr) != nil && !uitest.WorktreesLoading(pr) && tt.HasText(i18n.Tn("%d 处未提交的改动", 1))
	})
	for _, s := range []string{"wt/feat", git.DetachedName(head), "2", i18n.T("有改动")} {
		mustText(t, tt, s)
	}
	if tt.HasText("proj-demo") || tt.HasText("proj-feat") || tt.HasText(i18n.Tf("%s 有改动", "1")) {
		t.Errorf("行里不写目录名，组头不写说明：%q", tt.Texts())
	}
	accessCheck(t, tt, "工作树块展开")

	// 单击：右栏看 wt/feat 的历史（有它自己的提交），胶囊 × 回到仓库自己的历史
	mustClick(t, tt, "wt/feat")
	wait("工作树的历史", func() bool {
		return uitest.HistAtPath(pr) != "" && uitest.HistReady(app.HistOf(pr)) && tt.HasText("工作树里的提交")
	})
	if _, ok := tt.Find("回到这个仓库自己的历史"); !ok {
		t.Error("头部下面没有工作树的胶囊")
	}
	accessCheck(t, tt, "右栏看工作树的历史")
	tt.Advance(time.Second) // 和下一次点隔开，不算双击
	mustClick(t, tt, "回到这个仓库自己的历史")
	wait("回到自己的历史", func() bool {
		return uitest.HistAtPath(pr) == "" && uitest.HistReady(app.HistOf(pr)) && !tt.HasText("工作树里的提交")
	})

	// 分支菜单：wt/feat 在 proj-feat 检出着，灰的
	tt.Advance(time.Second)
	mustClick(t, tt, i18n.Tf("分支 %s", "main"))
	why := i18n.Tf("在 %s 检出", "proj-feat") // 写在右边
	if !slices.ContainsFunc(popMenus(t, tt)[0].Items, func(n wui.AccessInfo) bool { return n.Name == "wt/feat" && strings.Contains(n.Description, why) }) {
		t.Fatalf("分支菜单里 wt/feat 没写 %q：%+v", why, popMenus(t, tt)[0].Items)
	}
	if err := chooseMenu(t, tt, "wt/feat"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("在别处检出的分支应该灰着：%v", err)
	}
	closeMenu(t, tt)

	// 右键"在工作区中打开"：多一段，段头有"工作树"标签，状态栏写"· 工作树"，原来那行写"已打开"
	tt.Advance(time.Second)
	mustRightClick(t, tt, "wt/feat", i18n.T("在工作区中打开"))
	wait("打开的工作树", func() bool { return len(uitest.Repos(a)) == 2 && uitest.AllLoaded(a)() })
	fr := uitest.Repos(a)[1]
	if !uitest.LinkedWorktree(fr) || a.Ws.Current() != fr || !git.SamePath(uitest.MainWorktree(fr), r.Root) {
		t.Fatalf("打开的工作树：linked=%v main=%q 当前=%s", uitest.LinkedWorktree(fr), uitest.MainWorktree(fr), uitest.RepoName(a.Ws.Current()))
	}
	if _, ok := tt.Find(i18n.T("链接的工作树")); !ok {
		t.Error("段头没有\"工作树\"标签")
	}
	// 标题栏的分支胶囊是打开的工作树的分支（状态栏左边是所有仓库的总况，不写当前仓库）
	mustText(t, tt, i18n.Tf("分支 %s", "wt/feat"))
	mustText(t, tt, i18n.T("已打开"))

	// 锁定：对话框填原因，行上多一把锁
	tt.Advance(time.Second)
	mustRightClick(t, tt, git.DetachedName(head), i18n.T("锁定…"))
	mustText(t, tt, i18n.Tf("锁定工作树 %s", git.DetachedName(head)))
	tt.Type("在 U 盘上")
	accessCheck(t, tt, "锁定工作树的对话框")
	mustClick(t, tt, i18n.T("锁定"))
	wait("锁上", func() bool {
		_, ok := tt.Find(i18n.Tf("已锁定：%s", "在 U 盘上"))
		return uitest.Idle(pr)() && ok
	})

	// 新建：分支名跟着改目录，目录已经有了不让建；建好后打开
	a.Wt().NewWorktree(pr)
	tt.Frame()
	mustText(t, tt, i18n.T("新建工作树"))
	tt.Type("feat")
	wait("后台看完目录", func() bool { tt.Frame(); return tt.HasText(i18n.T("这个目录已经有了")) }) // 画的时候不碰磁盘
	if want := filepath.Join(side, "proj-feat"); uitest.WtDlgDir(a) != want || !tt.HasText(i18n.T("这个目录已经有了")) {
		t.Fatalf("目录 %q（要 %q），已经有了的提示 %v", uitest.WtDlgDir(a), want, tt.HasText(i18n.T("这个目录已经有了")))
	}
	tt.Type("2")
	tt.Frame()
	newDir := filepath.Join(side, "proj-feat2")
	if uitest.WtDlgDir(a) != newDir || tt.HasText(i18n.T("这个目录已经有了")) || !tt.HasText("git worktree add -b feat2 "+newDir) {
		t.Fatalf("目录 %q；texts=%q", uitest.WtDlgDir(a), tt.Texts())
	}
	accessCheck(t, tt, "新建工作树的对话框")
	mustClick(t, tt, i18n.T("新建"))
	wait("新建的工作树", func() bool { return len(uitest.Repos(a)) == 3 && uitest.AllLoaded(a)() && uitest.Idle(pr)() })
	if _, err := os.Stat(filepath.Join(newDir, "a.txt")); err != nil || r.Git("branch", "--list", "feat2") == "" {
		t.Fatalf("工作树没建出来：%v", err)
	}

	// 移除：对话框写路径和"同时删除分支"，删掉后那一段也没了
	a.UseRepo(pr)
	tt.Advance(time.Second)
	mustRightClickRow(t, tt, "feat2", i18n.T("移除工作树…"))
	mustText(t, tt, i18n.Tf("移除工作树 %s？", "feat2"))
	mustText(t, tt, newDir)
	mustText(t, tt, "它在工作区里打开的那一段和标签也会关掉。")
	mustClick(t, tt, i18n.Tf("同时删除分支 %s", "feat2"))
	accessCheck(t, tt, "移除工作树的对话框")
	wait("看完会丢什么", func() bool { tt.Frame(); n, ok := tt.AccessByRole(wui.RoleButton, "移除"); return ok && !n.Disabled })
	mustClick(t, tt, i18n.T("移除"))
	wait("移除", func() bool {
		return len(uitest.Repos(a)) == 2 && uitest.Idle(pr)() && r.Git("branch", "--list", "feat2") == ""
	})
	if _, err := os.Stat(newDir); !os.IsNotExist(err) {
		t.Errorf("目录还在：%v", err)
	}
}

// 新建对话框说得出为什么不能建（指针放上去看得到），起点、已有分支点开时才列、有远程的；移除有改动的工作树只问一次：
// 写着会丢几处，按钮换成"移除并丢掉改动"，命令里有 --force。
func TestWorktreeDialogs(t *testing.T) {
	r := testutil.NewRepo(t, "proj")
	r.Write("a.txt", "一\n")
	r.Commit("初始")
	up := filepath.Join(t.TempDir(), "up.git")
	r.Git("init", "-q", "--bare", up)
	r.Git("remote", "add", "origin", up)
	r.Git("branch", "far")
	r.Git("push", "-q", "origin", "main", "far")
	r.Git("branch", "-D", "far")
	dir := filepath.Join(filepath.Dir(r.Root), "proj-feat")
	r.Git("worktree", "add", "-q", "-b", "feat", dir)
	r.In(dir).Write("a.txt", "改\n")
	r.In(dir).Write("new.txt", "新\n")

	a, tt, wait := newUI(t, testutil.NamedWorkspace(t, "demo", r.Root), termState(t, false))
	pr := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("工作树", func() bool {
		return uitest.AllLoaded(a)() && len(uitest.Worktrees(pr)) == 1 && len(uitest.Branches(pr)) == 4
	})

	a.Wt().NewWorktree(pr)
	tt.Frame()
	tt.Advance(time.Second) // 对话框出来的动画
	hoverOn(t, tt, "新建")
	tt.Advance(time.Second)
	mustText(t, tt, "新建（还没填分支名）")
	if n, ok := tt.AccessByRole(wui.RoleButton, "新建"); !ok || !n.Disabled {
		t.Error("还没填分支名就能新建")
	}
	tt.Type("x")
	tt.Frame()
	if n, ok := tt.AccessByRole(wui.RoleButton, "新建"); !ok || n.Disabled || tt.HasText("还没填分支名") {
		t.Errorf("填好了还不能新建：%q", tt.Texts())
	}
	mustClick(t, tt, "当前 HEAD（main）")
	mustClick(t, tt, "origin/far")
	tt.Frame()
	mustText(t, tt, "git worktree add --no-track -b x "+files.Tilde(filepath.Join(filepath.Dir(r.Root), "proj-x"))+" origin/far")
	mustClick(t, tt, "已有分支")
	tt.Frame()
	mustText(t, tt, "git worktree add --track -b far "+files.Tilde(filepath.Join(filepath.Dir(r.Root), "proj-far"))+" origin/far")
	accessCheck(t, tt, "用远程分支新建工作树的对话框")
	r.Git("update-ref", "-d", "refs/remotes/origin/far")
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("分支没了", func() bool { return len(uitest.Branches(pr)) == 3 })
	tt.Frame()
	mustText(t, tt, "这个分支刚刚被删掉了，换一个")
	tt.Key(0, wui.KeyEscape)

	a.Wt().RemoveWorktree(pr, uitest.Worktrees(pr)[0])
	wait("看完会丢什么", func() bool { tt.Frame(); return tt.HasText("移除并丢掉改动") })
	mustText(t, tt, "里面有 2 处没提交的改动，移除就丢了，不能撤销。")
	mustText(t, tt, "git worktree remove --force "+files.Tilde(uitest.Worktrees(pr)[0].Path))
	if tt.HasText("它在工作区里打开的那一段") {
		t.Error("没打开的工作树说会关掉一段")
	}
	accessCheck(t, tt, "移除有改动的工作树的对话框")
	tt.Key(0, wui.KeyEnter)
	wait("移除", func() bool { _, err := os.Stat(dir); return os.IsNotExist(err) && uitest.Idle(pr)() })
	if a.Win().Confirming() != nil || a.Win().Alerting() != nil {
		t.Errorf("又问了一次：%+v", a.Win().Confirming())
	}
}

// 有子模块的工作树：干净的说明为什么命令里有 --force；子模块里有会丢的一个个写明，太多时只说个数；看不清的说不能移除，
// 不说"git 不会移除"。
func TestWorktreeSubmoduleNote(t *testing.T) {
	note := func(l git.WorktreeLoss, err error) string {
		return wtLossNote(&app.WorktreeDialog{Loss: app.WtLoss{WorktreeLoss: l, Read: true, Err: err}}, nil)
	}
	if got := note(git.WorktreeLoss{Force: true}, nil); !strings.Contains(got, "要 --force 才移除；看过了，没有会丢的。") {
		t.Errorf("干净的：%q", got)
	}
	subs := []git.SubLoss{{Path: "vendor/lib", Dirty: 2, Commits: 1, Stashes: 3}, {Path: "b", Commits: 1}, {Path: "c", Stashes: 1}, {Path: "d", Dirty: 1}, {Path: "e", Dirty: 1}}
	got := note(git.WorktreeLoss{Force: true, Subs: subs}, nil)
	want := "子模块 vendor/lib 里会丢、不能撤销的：2 处没提交的改动、1 个没推送的提交、3 个贮藏。"
	if !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "1 个贮藏。还有 2 个子模块里也有。") {
		t.Errorf("会丢的：%q", got)
	}
	if got := note(git.WorktreeLoss{Force: true}, errors.New("坏了")); got != "里面有子模块，没能看清有没有会丢的，不能移除：坏了。" {
		t.Errorf("看不清的：%q", got)
	}
}

// TestWorktreeKeys：工作树的行是 Git 栏列表里能选中的行。临时仓库 aaa 有两处改动、proj 旁边两个工作树
// （wt/feat 和一个分离 HEAD 的）。从 aaa 最后一项改动按 ↓ 跳过提交框、段头，先停在"工作树"组头，再是第一个工作树：
// 右栏看它的历史，开着的 Diff 不动，也不展开；→ 展开、← 收起、再 ← 回到组头；回车展开 / 收起；↑ 回到改动，
// 右栏回到当前仓库；单击也让它成为选中行，展开它。
func TestWorktreeKeys(t *testing.T) {
	ra := testutil.NewRepo(t, "aaa")
	ra.Write("a.txt", "一\n")
	ra.Commit("初始")
	ra.Write("a.txt", "改\n")
	ra.Write("b.txt", "新\n")
	r := testutil.NewRepo(t, "proj")
	r.Write("a.txt", "一\n")
	r.Commit("初始")
	side := filepath.Dir(r.Root)
	r.Git("worktree", "add", "-q", "-b", "wt/feat", filepath.Join(side, "proj-feat"))
	r.Git("worktree", "add", "-q", "--detach", filepath.Join(side, "proj-demo"))
	f := r.In(filepath.Join(side, "proj-feat"))
	f.Write("b.txt", "二\n")
	f.Commit("工作树里的提交")

	a, tt, wait := newUI(t, testutil.Workspace(t, ra.Root, r.Root), termState(t, false))
	showGroups(a)
	a.Exec("view.git")
	pa, pr := uitest.Repos(a)[0], uitest.Repos(a)[1]
	a.Repos().RefreshRepo(pa, app.WhyManual)
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("状态和工作树", func() bool {
		return uitest.AllLoaded(a)() && uitest.Status(pa).Count == 2 && len(uitest.Worktrees(pr)) == 2
	})
	mustClick(t, tt, "展开 工作树")
	wait("懒算的状态", func() bool { return uitest.WorktreeInfo(pr) != nil && !uitest.WorktreesLoading(pr) })
	tt.Frame()
	ws := a.Git().SortedWorktrees(pr) // 组里按名字排
	w1, w2 := ws[0], ws[1]
	title := func(w app.Worktree) string {
		if w.Branch != "" {
			return w.Branch
		}
		return git.DetachedName(w.Head)
	}
	selRow := func() app.ChangeRow {
		t.Helper()
		rows := a.Git().GitRows()
		if uitest.GitSel(a) < 0 || uitest.GitSel(a) >= len(rows) {
			t.Fatalf("Git 栏没有选中行（%d）", uitest.GitSel(a))
		}
		return rows[uitest.GitSel(a)]
	}
	onWt := func(what string, w app.Worktree) {
		t.Helper()
		wait(what, func() bool {
			return uitest.HistAtPath(pr) == w.Path && uitest.HistReady(app.HistOf(pr))
		})
		tt.Frame()
		if cr := selRow(); uitest.GitRowKind(cr) != app.RowWorktree || uitest.GitRowWt(cr).Path != w.Path {
			t.Fatalf("%s：选中的是 %v %q", what, uitest.GitRowKind(cr), uitest.GitRowWt(cr).Path)
		}
		if a.Ws.Current() != pr {
			t.Errorf("%s：当前仓库是 %s", what, uitest.RepoName(a.Ws.Current()))
		}
		if _, ok := tt.Find("回到这个仓库自己的历史"); !ok {
			t.Error("头部下面没有工作树的胶囊")
		}
	}

	// 选中 aaa 的最后一项改动（未跟踪的 b.txt），预览 Diff
	mustClickRow(t, tt, "b.txt")
	wait("b.txt 的 Diff", func() bool { d := a.Ed().CurrentDoc(); return d != nil && uitest.Change(d).Path == "b.txt" })
	diff := a.Ed().CurrentDoc()
	if cr := selRow(); uitest.GitRowKind(cr) != app.RowChange || uitest.GitRowChange(cr).Path != "b.txt" {
		t.Fatalf("点了 b.txt 选中的是 %v %q", uitest.GitRowKind(cr), uitest.GitRowChange(cr).Path)
	}

	// ↓：跳过 proj 的段头和提交框，停在"工作树"组头；再 ↓ 是第一个工作树；Diff 标签不动
	onHead := func(what string) {
		t.Helper()
		tt.Frame()
		if cr := selRow(); uitest.GitRowKind(cr) != app.RowWorktrees || a.Ws.Current() != pr {
			t.Fatalf("%s：选中的是 %v，当前仓库 %s", what, uitest.GitRowKind(cr), uitest.RepoName(a.Ws.Current()))
		}
	}
	tt.Key(0, wui.KeyDown)
	onHead("↓ 到组头")
	tt.Key(0, wui.KeyDown)
	onWt("↓ 到第一个工作树", w1)
	if a.Ed().CurrentDoc() != diff || len(a.Ed().AllDocs()) != 1 {
		t.Errorf("停到工作树上动了 Diff 标签：%d 个标签", len(a.Ed().AllDocs()))
	}
	accessCheck(t, tt, "选中工作树的行")

	// 停上去不展开；→ 展开：下面是摘要（不停）和比主分支多出的文件；← 收起，再 ← 回到组头；组头上 ← → 收起 / 展开这一段
	if a.Git().WtExpanded(pr, w1) {
		t.Fatal("方向键停上去就展开了")
	}
	tt.Key(0, wui.KeyRight)
	wait("→ 展开", func() bool { return a.Git().WtExpanded(pr, w1) && !uitest.WtExpLoading(a) })
	tt.Frame()
	accessCheck(t, tt, "展开的工作树")
	tt.Key(0, wui.KeyLeft)
	onWt("← 收起，还在它上面", w1)
	if a.Git().WtExpanded(pr, w1) {
		t.Error("← 没有收起")
	}
	tt.Key(0, wui.KeyLeft)
	onHead("← 回到组头")
	tt.Key(0, wui.KeyLeft)
	onHead("← 收起这一段")
	if a.Git().WtShown(pr) {
		t.Error("组头上 ← 没有收起这一段")
	}
	tt.Key(0, wui.KeyRight)
	onHead("→ 展开这一段")
	if !a.Git().WtShown(pr) {
		t.Error("组头上 → 没有展开这一段")
	}

	// 有文件的那个展开着，↓ 停在文件上，开它的 Diff；← 从文件回到它的工作树
	feat := w1
	if feat.Branch == "" {
		feat = w2
	}
	tt.Key(0, wui.KeyDown)
	if feat.Path != w1.Path {
		tt.Key(0, wui.KeyDown)
	}
	onWt("到 wt/feat", feat)
	tt.Key(0, wui.KeyRight)
	wait("读 main...wt/feat", func() bool { return a.Git().WtExpanded(pr, feat) && !uitest.WtExpLoading(a) })
	tt.Frame()
	tt.Key(0, wui.KeyDown)
	wait("↓ 到展开的工作树的文件", func() bool {
		cr := selRow()
		return uitest.GitRowKind(cr) == app.RowWtFile && uitest.GitRowChange(cr).Path == "b.txt" && uitest.GitRowWt(cr).Path == feat.Path
	})
	tt.Frame()
	tt.Key(0, wui.KeyLeft)
	onWt("← 从文件回到它的工作树", feat)
	tt.Key(0, wui.KeyLeft)
	tt.Frame()

	// 停在第二个工作树上
	if feat.Path != w2.Path {
		tt.Key(0, wui.KeyDown)
	}
	onWt("到第二个工作树", w2)

	// 状态重读（行号会变）选中还在这个工作树上
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("重读 proj", uitest.Idle(pr))
	if cr := selRow(); uitest.GitRowKind(cr) != app.RowWorktree || uitest.GitRowWt(cr).Path != w2.Path {
		t.Fatalf("重读状态后选中跑到 %v %q", uitest.GitRowKind(cr), uitest.GitRowWt(cr).Path)
	}

	// 回车：展开 / 收起这个工作树
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if !a.Git().WtExpanded(pr, w2) {
		t.Fatalf("回车应展开 %s", title(w2))
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if a.Git().WtExpanded(pr, w2) {
		t.Errorf("回车应收起 %s", title(w2))
	}

	// 右键在工作区中打开：多一段，段头有"工作树"标签
	tt.Advance(time.Second)
	mustRightClick(t, tt, title(w2), i18n.T("在工作区中打开"))
	wait("打开的工作树", func() bool { return len(uitest.Repos(a)) == 3 && uitest.AllLoaded(a)() })
	if a.Wt().WtRepo(w2) == nil || !uitest.LinkedWorktree(uitest.Repos(a)[2]) {
		t.Fatalf("没有在工作区中打开 %s", w2.Path)
	}
	tt.Frame()
	if _, ok := tt.Find(i18n.T("链接的工作树")); !ok {
		t.Error("打开的工作树段头没有\"工作树\"标签")
	}
	mustText(t, tt, i18n.T("已打开"))
	if cr := selRow(); uitest.GitRowKind(cr) != app.RowWorktree || uitest.GitRowWt(cr).Path != w2.Path {
		t.Fatalf("打开之后选中跑到 %v %q", uitest.GitRowKind(cr), uitest.GitRowWt(cr).Path)
	}
	if dir := os.Getenv("GRAPH_PNG"); dir != "" { // 看选中行上的"已打开"、领先数
		savePNG(t, filepath.Join(dir, "worktree-selected.png"), tt.Image())
	}

	// ↑ 三下：回到第一个工作树、组头，再跳过提交框、段头回到 b.txt；右栏回到当前仓库自己的历史
	tt.Key(0, wui.KeyUp)
	onWt("↑ 回到第一个工作树", w1)
	tt.Key(0, wui.KeyUp)
	onHead("↑ 回到组头")
	if uitest.HistAtPath(pr) != "" {
		t.Error("停在组头上右栏还在看工作树的历史")
	}
	tt.Key(0, wui.KeyUp)
	wait("↑ 回到改动", func() bool { return uitest.HistAtPath(pr) == "" && a.Ws.Current() == pa })
	tt.Frame()
	if cr := selRow(); uitest.GitRowKind(cr) != app.RowChange || uitest.GitRowChange(cr).Path != "b.txt" {
		t.Fatalf("↑ 选中的是 %v %q", uitest.GitRowKind(cr), uitest.GitRowChange(cr).Path)
	}
	if _, ok := tt.Find("回到这个仓库自己的历史"); ok {
		t.Error("回到改动后右栏还在看工作树的历史")
	}

	// 单击工作树的行：它成为列表的选中行，右栏看它
	tt.Advance(time.Second)
	mustClickRow(t, tt, i18n.Tf("工作树 %s", title(w2)))
	onWt("单击第二个工作树", w2)
	if !a.Git().WtExpanded(pr, w2) {
		t.Fatalf("单击选中 %s 应展开它", title(w2))
	}
	// 再点一下这行（已经选着）：收起；再点：展开
	tt.Advance(time.Second)
	mustClickRow(t, tt, i18n.Tf("工作树 %s", title(w2)))
	if a.Git().WtExpanded(pr, w2) {
		t.Errorf("点已经展开的 %s 应收起它", title(w2))
	}
	tt.Advance(time.Second)
	mustClickRow(t, tt, i18n.Tf("工作树 %s", title(w2)))
	if !a.Git().WtExpanded(pr, w2) {
		t.Errorf("再点收着的 %s 应展开它", title(w2))
	}
}

// TestGitRowDoubleClick：列表的 Submitted 回车和双击都报。双击工作树的行是"在工作区中打开"（那一行自己管），
// 不能再当一次回车把刚展开的又收起来；双击贮藏、未跟踪目录也只是点了两下（开了又收），不多切第三下。
func TestGitRowDoubleClick(t *testing.T) {
	r := testutil.NewRepo(t, "proj")
	r.Write("a.txt", "一\n")
	r.Commit("初始")
	r.Write("a.txt", "改\n")
	r.Git("stash", "push", "-q", "-m", "存一下")
	r.Write("dir/x.txt", "新\n")
	side := filepath.Dir(r.Root)
	r.Git("worktree", "add", "-q", "-b", "wt/feat", filepath.Join(side, "proj-feat"))

	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), termState(t, false))
	showGroups(a)
	a.Exec("view.git")
	pr := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(pr, app.WhyManual)
	wait("状态和工作树", func() bool { return uitest.AllLoaded(a)() && len(uitest.Worktrees(pr)) == 1 })
	mustClick(t, tt, "展开 工作树")
	wait("懒算的状态", func() bool { return uitest.WorktreeInfo(pr) != nil && !uitest.WorktreesLoading(pr) })
	tt.Frame()
	double := func(s string) {
		t.Helper()
		tt.Advance(time.Second)
		x, y, err := rowCenter(tt, s)
		if err != nil {
			t.Fatalf("%v；texts=%q", err, tt.Texts())
		}
		tt.ClickAt(x, y)
		tt.Frame()
		tt.ClickAt(x, y)
		tt.Frame()
	}

	w := a.Git().SortedWorktrees(pr)[0]
	// 单击没选着的工作树：展开。列表按下去就换选中，松开那一帧行才报单击，不能当成"点已经选着的那行"又收起来
	mustClickRow(t, tt, i18n.Tf("工作树 %s", "wt/feat"))
	if !a.Git().WtExpanded(pr, w) {
		t.Fatal("单击没选着的工作树：展开了又被收起来")
	}
	// 再点（已经选着）：收起
	tt.Advance(time.Second)
	mustClickRow(t, tt, i18n.Tf("工作树 %s", "wt/feat"))
	if a.Git().WtExpanded(pr, w) {
		t.Fatal("点已经选着、展开着的工作树应收起它")
	}
	// 选中挪到别处再双击它：第一下选中、展开，第二下在工作区中打开，展开着不动
	tt.Advance(time.Second)
	mustClickRow(t, tt, "dir/")
	double(i18n.Tf("工作树 %s", "wt/feat"))
	if !a.Git().WtExpanded(pr, w) {
		t.Error("双击工作树：第一下展开的又被收起来了（双击带来的 Submitted 当成了回车）")
	}
	wait("在工作区中打开", func() bool { return len(uitest.Repos(a)) == 2 && uitest.AllLoaded(a)() })
	if a.Wt().WtRepo(w) == nil {
		t.Fatal("双击工作树没有在工作区中打开它")
	}
	tt.Frame()

	// 未跟踪目录、贮藏：双击是点两下（开了又收），不再多切第三下
	was := uitest.DirOpen(pr)["dir/"]
	double("dir/")
	if uitest.DirOpen(pr)["dir/"] != was {
		t.Error("双击未跟踪目录切了奇数次")
	}
	mustClick(t, tt, "展开 贮藏")
	tt.Frame()
	double("存一下")
	for h, open := range uitest.StashOpen(pr) {
		if open {
			t.Errorf("双击贮藏切了奇数次：%s 开着", h)
		}
	}
}
