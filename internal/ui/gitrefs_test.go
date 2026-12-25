package ui

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 分支和标签的 Git 日常操作在界面上的入口（临时仓库 + 临时裸远程）：分支下拉底下的改名 / 发布 / 删除分支 / 删除远程分支、
// 标签子菜单底下的新建 / 推送 / 删除标签、历史右键"在这里打标签…"、仓库右键"远程"里的改名 / 删除 / 添加。
func TestGitRefsMenus(t *testing.T) {
	repo := testutil.NewRepo(t, "refs")
	repo.Write("a.txt", "a\n")
	repo.Commit("base")
	repo.Git("branch", "feature")
	repo.Write("b.txt", "b\n")
	repo.Commit("main two")
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", bare)
	repo.Git("remote", "add", "origin", bare)
	repo.Git("push", "-q", "-u", "origin", "main")
	repo.Git("push", "-q", "origin", "feature")
	other := filepath.Join(t.TempDir(), "other.git")
	repo.Git("init", "-q", "--bare", "-b", "main", other)
	repo.Git("push", "-q", other, "feature:x")
	remoteRefs := func(prefix string) []string {
		return strings.Fields(testutil.GitOut(t, bare, "for-each-ref", "--format=%(refname)", prefix))
	}

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.UseRepo(r)
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	tt.Frame()
	hasTag := func(name string) bool {
		return slices.ContainsFunc(uitest.Tags(r), func(x git.Tag) bool { return x.Name == name })
	}
	cur := func() string { b, _ := app.CurrentBranch(r); return b.Name }

	// 分支下拉底下：新建分支、改名、删除分支、删除远程分支（有上游，没有"发布"）
	mustClickRow(t, tt, "分支 main")
	menu := shownMenu(t, tt)
	i := slices.Index(menu, "新建分支…")
	if i < 0 || !slices.Equal(menu[i:], []string{"新建分支…", "重命名当前分支…", "删除分支", "删除远程分支"}) {
		t.Fatalf("分支菜单: %q", menu)
	}
	if err := chooseMenu(t, tt, "删除分支", "main"); err == nil {
		t.Error("删除分支里不该有当前分支")
	}
	if err := chooseMenu(t, tt, "删除分支", "feature"); err != nil {
		t.Fatal(err)
	}
	wait("删分支的问话", func() bool { return a.Win().Confirming() != nil })
	if uitest.ConfirmTitle(a) != "删除分支 feature？" || !strings.Contains(uitest.ConfirmMsg(a), "都已经在当前分支里了") {
		t.Fatalf("删分支的问话: %+v", a.Win().Confirming())
	}
	mustClickRow(t, tt, "删除分支")
	wait("删 feature", func() bool {
		return uitest.Idle(r)() && !slices.ContainsFunc(uitest.Branches(r), func(b git.Branch) bool { return b.Name == "feature" })
	})

	// 新建标签（打在 HEAD）→ 推送 → 删除时勾"同时删除 origin 上的"
	mustClickRow(t, tt, "分支 main")
	if err := chooseMenu(t, tt, "标签", "新建标签…"); err != nil {
		t.Fatalf("新建标签: %v；菜单=%q", err, shownMenu(t, tt))
	}
	tt.Frame()
	if !tt.HasText("打在 main 的 HEAD 上；写了信息是附注标签，不写是轻量标签。") || !tt.Focused("标签名") {
		t.Fatalf("新建标签对话框: %q", tt.Texts())
	}
	tt.Type("v2")
	tt.Frame()
	if !tt.HasText("git tag v2") {
		t.Errorf("没有命令预览：%q", tt.Texts())
	}
	mustClickRow(t, tt, "新建")
	wait("打标签", func() bool { return uitest.Idle(r)() && hasTag("v2") })
	mustClickRow(t, tt, "分支 main")
	if err := chooseMenu(t, tt, "标签", "推送标签到 origin", "v2"); err != nil {
		t.Fatalf("推送标签: %v；菜单=%q", err, shownMenu(t, tt))
	}
	wait("推送标签", func() bool {
		return uitest.Idle(r)() && slices.Equal(remoteRefs("refs/tags"), []string{"refs/tags/v2"})
	})
	mustClickRow(t, tt, "分支 main")
	if err := chooseMenu(t, tt, "标签", "删除标签", "v2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	mustClickRow(t, tt, "同时删除 origin 上的")
	if !uitest.RefAlsoRemote(a) || !tt.HasText("git tag -d v2 && git push origin --delete refs/tags/v2") {
		t.Fatalf("删标签对话框: %+v %q", a.Ops().RefDlg(), tt.Texts())
	}
	mustClickRow(t, tt, "删除标签")
	wait("删标签", func() bool { return uitest.Idle(r)() && !hasTag("v2") && len(remoteRefs("refs/tags")) == 0 })

	// 改名：上游取消，菜单里多了"发布到 origin"，点了在远程上新建 trunk
	mustClickRow(t, tt, "分支 main")
	if err := chooseMenu(t, tt, "重命名当前分支…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("trunk")
	tt.Key(0, wui.KeyEnter)
	wait("改名", func() bool { return uitest.Idle(r)() && cur() == "trunk" && app.Upstream(r) == "" })
	tt.Frame()
	mustClickRow(t, tt, "分支 trunk")
	if err := chooseMenu(t, tt, "发布到 origin（推送并设置上游）"); err != nil {
		t.Fatalf("发布: %v；菜单=%q", err, shownMenu(t, tt))
	}
	wait("发布", func() bool { return uitest.Idle(r)() && app.Upstream(r) == "origin/trunk" })
	if got := remoteRefs("refs/heads"); !slices.Equal(got, []string{"refs/heads/feature", "refs/heads/main", "refs/heads/trunk"}) {
		t.Errorf("远程分支 %q", got)
	}

	// 删除远程分支 origin/feature（本地的 feature 前面删了）；origin/main 是裸远程的 HEAD，git 会拒绝删
	mustClickRow(t, tt, "分支 trunk")
	if err := chooseMenu(t, tt, "删除远程分支", "origin/feature"); err != nil {
		t.Fatal(err)
	}
	wait("删远程分支的问话", func() bool { return a.Win().Confirming() != nil })
	mustClickRow(t, tt, "删除远程分支")
	wait("删远程分支", func() bool {
		return uitest.Idle(r)() && slices.Equal(remoteRefs("refs/heads"), []string{"refs/heads/main", "refs/heads/trunk"})
	})

	// 历史右键"在这里打标签…"：打在那个提交上
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	a.Hist().LoadHistory(r, true)
	h := app.HistOf(r)
	wait("历史", func() bool { return uitest.HistReady(h) && len(uitest.Commits(h)) == 2 })
	tt.Frame()
	base := uitest.Commits(h)[1]
	mustRightClickRow(t, tt, "base", "在这里打标签…")
	if !tt.HasText("打在 提交 " + base.Short + " 上；写了信息是附注标签，不写是轻量标签。") {
		t.Fatalf("历史里打标签: %q", tt.Texts())
	}
	tt.Type("v0")
	tt.Key(0, wui.KeyEnter)
	wait("打在 base 上", func() bool { return uitest.Idle(r)() && hasTag("v0") })
	if got := repo.Git("rev-parse", "v0"); got != base.Hash {
		t.Errorf("v0 打在 %s，不是 %s", got, base.Hash)
	}

	// 列表空着的地方右键"远程"：添加（接着抓取）→ 删除
	rightClickBlank(t, tt, "更多", "远程", "添加远程…")
	if !tt.Focused("远程名") {
		t.Fatalf("添加远程的焦点不在名字框：%q", tt.Texts())
	}
	tt.Type("up")
	tt.Key(0, wui.KeyTab)
	tt.Type(other)
	tt.Key(0, wui.KeyEnter)
	wait("添加并抓取", func() bool {
		return uitest.Idle(r)() && app.HasRemote(r, "up") && slices.ContainsFunc(uitest.Branches(r), func(b git.Branch) bool { return b.Name == "up/x" })
	})
	tt.Advance(time.Minute) // 通知摆在菜单上面，等它们走
	tt.Frame()
	rightClickBlank(t, tt, "更多", "远程", "删除 up…")
	wait("删远程的问话", func() bool { return a.Win().Confirming() != nil })
	if uitest.ConfirmTitle(a) != "删除远程 up？" || !strings.Contains(uitest.ConfirmMsg(a), "本地的 1 个远程分支引用（up/…）会一起删") {
		t.Fatalf("删远程的问话: %+v", a.Win().Confirming())
	}
	mustClickRow(t, tt, "删除远程")
	wait("删远程", func() bool { return uitest.Idle(r)() && !app.HasRemote(r, "up") })
}

// 名字不行的先说：新建分支、新建工作树的名字框下面当场写红字、按钮点不了、⏎ 没用，不等 git 报错。
func TestNewBranchNameErr(t *testing.T) {
	repo := testutil.NewRepo(t, "names")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始")
	repo.Git("branch", "feat/x")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("分支", func() bool { return uitest.Idle(r)() && len(uitest.Branches(r)) == 2 })
	try := func(what, field, button string, open func() bool) {
		t.Helper()
		tt.Frame()
		if !tt.Focused(field) {
			t.Fatalf("%s：键盘不在名字框里：%q", what, tt.Texts())
		}
		for _, c := range []struct{ name, err string }{
			{"main", "已经有这个名字了"},
			{"feat", "和已有的分支 feat/x 冲突"},
			{"main/y", "和已有的分支 main 冲突"},
			{"a b", "名字里不能有空格、控制字符和 ~^:?*[\\"},
			{"-x", "名字不能以 - 开头"},
		} {
			tt.Key(wui.Cmd, wui.KeyA)
			tt.Type(c.name)
			tt.Frame()
			mustText(t, tt, c.err)
			if n, ok := tt.AccessByRole(wui.RoleButton, button); !ok || !n.Disabled {
				t.Errorf("%s %q：按钮还能点", what, c.name)
			}
			tt.Key(0, wui.KeyEnter)
			tt.Frame()
			if !open() {
				t.Fatalf("%s %q：⏎ 照样建了", what, c.name)
			}
		}
		tt.Key(wui.Cmd, wui.KeyA)
		tt.Type("feat/y")
		tt.Frame()
		if tt.HasText("已经有这个名字了") || tt.HasText("冲突") {
			t.Errorf("%s feat/y：不该有红字：%q", what, tt.Texts())
		}
		if n, ok := tt.AccessByRole(wui.RoleButton, button); !ok || n.Disabled {
			t.Errorf("%s feat/y：按钮该能点", what)
		}
	}
	a.Ops().OpenNewBranch(r, "")
	try("新建分支", "分支名", "新建", func() bool { return a.Ops().RefDlg() != nil })
	a.Win().Dismiss(a.Ops().RefDlg())
	a.Wt().NewWorktree(r)
	try("新建工作树", "分支名", "新建", func() bool { return a.Wt().WtDlg() != nil })
}

// RefNameErr 和 git check-ref-format 说法一致：它放行的 git 都收，它拦的 git 都不收（只读，不碰仓库）。
func TestRefNameErr(t *testing.T) {
	names := []string{"main", "feat/x", "release/v1.2", "a.b", "a-b", "@x", "x@y", "a@b{c", "v1", "中文分支",
		"release/.hidden", "feat@{x", "a//b", "/x", "x/", "@", "a\x01b", "a\x7fb", "a b", "a~b", "a^b", "a:b", "a?b",
		"a*b", "a[b", "a\\b", "-x", "a..b", "x.lock", "a/b.lock/c", "x.", ".x", "a/.b"}
	for _, n := range names {
		err := app.RefNameErr(n, "", false)
		// 以 - 开头的 refs/heads/-x 格式上合法，但 git branch / tag / remote 都当成选项拒绝
		gitOK := !strings.HasPrefix(n, "-") && exec.Command("git", "check-ref-format", "refs/heads/"+n).Run() == nil
		if (err == "") != gitOK {
			t.Errorf("%q: RefNameErr=%q, git 收=%v", n, err, gitOK)
		}
	}
}
