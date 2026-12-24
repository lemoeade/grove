package ui

import (
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 进行中横幅，临时仓库：合并停在冲突上时横幅写着合并什么、还有几个冲突，继续是灰的、没有跳过，
// 中止走原来的确认；暂存之后小字变了、继续能点，点了出合并提交、横幅没了。变基停在第 1 / 2 步：有跳过，先问，跳过后做完。
func TestOngoingBanner(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if uitest.Extra(r).Ongoing != git.Merging || uitest.Status(r).Conflicts != 1 {
		t.Fatalf("应在合并、1 个冲突: %v %+v", uitest.Extra(r).Ongoing, uitest.Status(r))
	}
	mustText(t, tt, "合并 feature")
	mustText(t, tt, "到 main")
	mustText(t, tt, "还有 1 个文件有冲突")
	if hasLabel(tt, "中止合并") {
		t.Error("冲突组的标题上不该再有一个中止：横幅上就有")
	}
	if shows(tt, "跳过") {
		t.Error("合并不该有跳过")
	}
	if a.CanRun(app.Find("git.continue")) || a.CanRun(app.Find("git.skip")) || !a.CanRun(app.Find("git.abort")) {
		t.Error("有冲突时 Git 菜单：继续、跳过应是灰的，中止能点")
	}
	accessCheck(t, tt, "合并停在冲突上的横幅")
	rightClickBlank(t, tt)
	if err := chooseMenu(t, tt, "继续合并"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("有冲突时右键里的继续合并应是灰的: %v；菜单=%q", err, shownMenu(t, tt))
	}
	closeMenu(t, tt)
	if shows(tt, "继续合并") || shows(tt, "提交…") || shows(tt, "写提交信息…") {
		t.Error("有冲突时横幅上只该有眼下能做的，提交框收着")
	}
	mustClick(t, tt, "中止")
	mustText(t, tt, "中止进行到一半的合并？")
	mustClick(t, tt, "取消")
	if uitest.Extra(r).Ongoing != git.Merging {
		t.Fatal("取消后应还在合并")
	}

	// 主按钮一路点下去：打开 → 下一处 → 标记为已解决 → 继续
	mustClick(t, tt, "打开 c.txt")
	d := a.Ed().CurrentDoc()
	if d == nil || uitest.Rel(d) != "c.txt" {
		t.Fatal("没打开冲突的文件")
	}
	wait("读文件", func() bool { return uitest.Buf(d) != nil && !uitest.Loading(d) })
	tt.Frame()
	mustText(t, tt, "下一处冲突")
	a.Ops().ResolveCurrent(d, docs.TakeOurs)
	tt.Frame()
	if len(d.ConflictBlocks()) != 0 {
		t.Fatal("冲突没解决")
	}
	mustClick(t, tt, "标记为已解决")
	wait("暂存", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 0 })
	tt.Frame()
	mustText(t, tt, "冲突都解决了，可以继续")
	mustText(t, tt, "冲突都解决了") // 编辑器里的冲突条也留着，继续就在上面
	b, _ := tt.Find("继续合并")
	tt.ClickCount(b.Center(), 2)
	if uitest.Busy(r) != "" {
		t.Error("双击的第二下不该把合并也做掉")
	}
	mustClick(t, tt, "写提交信息…")
	if !app.CommitShown(r) {
		t.Error("要自己写信息时提交框该打开")
	}
	a.Git().CloseCommitBox(r)
	tt.Frame()
	if !a.CanRun(app.Find("git.continue")) {
		t.Error("冲突解决了 Git 菜单里的继续应能点")
	}
	mustClick(t, tt, "继续合并")
	wait("继续合并", func() bool { return uitest.Idle(r)() && uitest.Extra(r).Ongoing == git.NoOp })
	tt.Frame()
	if shows(tt, "合并 feature") || shows(tt, "中止") {
		t.Error("合并做完横幅应没了")
	}
	if parents := strings.Fields(repo.Git("rev-list", "--parents", "-n1", "HEAD")); len(parents) != 3 {
		t.Errorf("应是合并提交: %v", parents)
	}

	// 变基停在第 1 / 2 步
	rb := testutil.RebaseRepo(t, "rebase")
	a, tt, wait = newUI(t, testutil.Workspace(t, rb.Root), "")
	r = uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	mustText(t, tt, "变基中（1 / 2）：topic one")
	mustText(t, tt, "topic → main")
	if !a.CanRun(app.Find("git.skip")) {
		t.Error("变基时 Git 菜单里的跳过应能点")
	}
	accessCheck(t, tt, "变基停在冲突上的横幅")
	rightClickBlank(t, tt)
	if menu := strings.Join(shownMenu(t, tt), "|"); !strings.Contains(menu, "继续变基") || !strings.Contains(menu, "跳过这个提交…") || !strings.Contains(menu, "中止变基…") {
		t.Errorf("右键菜单: %s", menu)
	}
	closeMenu(t, tt)
	mustClick(t, tt, "跳过")
	mustText(t, tt, "跳过停在的这个提交？")
	if uitest.Busy(r) != "" {
		t.Fatal("问的时候就跑了")
	}
	mustClick(t, tt, "跳过这个提交")
	wait("跳过", func() bool { return uitest.Idle(r)() && uitest.Extra(r).Ongoing == git.NoOp })
	tt.Frame()
	if shows(tt, "变基中（1 / 2）：topic one") {
		t.Error("变基做完横幅应没了")
	}
	if log := rb.Git("log", "--format=%s"); log != "topic two\nmain change\nbase" {
		t.Errorf("跳过后的历史:\n%s", log)
	}
}

// 横幅的主按钮双击：第二下不算到刚换上的下一步上，可只管那一下，之后用键盘按还是管用的。
func TestStepButtonAfterDoubleClick(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "c.txt", "a\n", "b\n", "c\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("状态", uitest.Idle(r))
	tt.Frame()
	b, ok := tt.Find("打开 c.txt")
	if !ok {
		t.Fatalf("没有打开冲突文件的按钮：%q", tt.Texts())
	}
	tt.ClickCount(b.Center(), 2)
	d := a.Ed().CurrentDoc()
	wait("读文件", func() bool { return uitest.Buf(d) != nil && !uitest.Loading(d) })
	repo.Write("c.txt", "b\n")
	repo.Git("add", "c.txt")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("解决了", func() bool { return uitest.Idle(r)() && uitest.Status(r).Conflicts == 0 })
	tt.Frame()
	if err := tt.Focus("继续合并"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, wui.KeyEnter)
	wait("合并完", func() bool { tt.Frame(); return uitest.Idle(r)() && !shows(tt, "继续合并") })
	if n := len(strings.Fields(repo.Git("rev-list", "--parents", "-n1", "HEAD"))); n != 3 {
		t.Errorf("HEAD 不是合并提交：%d", n)
	}
}

// 横幅的按钮只有一行：放不下的收进"更多"，先收"写提交信息…"，现在该做的一步总在外面；收起来的在菜单里照样能做。
func TestStopButtonsFold(t *testing.T) {
	rb := testutil.RebaseRepo(t, "rebase")
	a, tt, wait := newUI(t, testutil.Workspace(t, rb.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	rb.Write("f.txt", "1\nTM\n3\n")
	rb.Git("add", "f.txt")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("解决了", func() bool {
		return uitest.Idle(r)() && uitest.Extra(r).Ongoing == git.Rebasing && uitest.Status(r).Conflicts == 0
	})
	for _, c := range []struct {
		w    float32
		out  []string // 在外面的
		menu []string // 收起来的
	}{
		{420, []string{"继续变基", "写提交信息…", "跳过", "中止"}, nil},
		{280, []string{"继续变基", "跳过", "中止"}, []string{"写提交信息…"}},
		{200, []string{"继续变基", "中止"}, []string{"写提交信息…", "跳过这个提交…"}},
	} {
		*a.PanelSize(app.PanelSidebar, defaultSidebarW) = c.w
		tt.Frame()
		tt.Frame()
		var y float32
		for i, s := range c.out {
			b, ok := tt.Find(s)
			if !ok || b.X+b.W > c.w || i > 0 && abs32(b.Center().Y-y) > 1 {
				t.Errorf("宽 %v：%s 在 %v（%v），应在同一行、不出侧栏", c.w, s, b, ok)
			}
			y = b.Center().Y
		}
		for _, s := range c.menu {
			if shows(tt, s) {
				t.Errorf("宽 %v：%s 该收起来", c.w, s)
			}
		}
		if len(c.menu) == 0 {
			continue
		}
		mustClick(t, tt, "更多")
		tt.Frame()
		if got := strings.Join(shownMenu(t, tt), "|"); got != strings.Join(c.menu, "|") {
			t.Errorf("宽 %v：更多里是 %q，应为 %q", c.w, got, c.menu)
		}
		if c.w > 200 {
			closeMenu(t, tt)
		}
	}
	if err := chooseMenu(t, tt, "跳过这个提交…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	mustText(t, tt, "跳过停在的这个提交？")
}

// 段头上琥珀的记号只有一个：停在合并里的写"合并中"，收着也不再写几个冲突；没有停着的操作、有冲突的（放回贮藏留下的）收着时写
// "有冲突"，展开了冲突组就在下面，不写。
func TestHeadMark(t *testing.T) {
	merging := testutil.ConflictRepo(t, "api", "c.txt", "1\n2\n", "1\n我的\n", "1\n他们的\n")
	clash := testutil.NewRepo(t, "web")
	clash.Write("f.txt", "1\n")
	clash.Commit("base")
	clash.Write("f.txt", "贮藏的\n")
	clash.Git("stash", "-q")
	clash.Write("f.txt", "提交的\n")
	clash.Commit("other")
	clash.GitFails("stash", "pop")
	a, tt, wait := newUI(t, testutil.Workspace(t, merging.Root, clash.Root), "")
	a.Exec("view.git")
	rs := uitest.Repos(a)
	for _, r := range rs {
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("git status", uitest.Idle(r))
	}
	tt.Frame()
	if uitest.Status(rs[1]).Conflicts != 1 || uitest.Extra(rs[1]).Ongoing != git.NoOp {
		t.Fatalf("web 应有 1 个冲突、没有停着的操作：%+v", uitest.Status(rs[1]))
	}
	if !hasLabel(tt, "合并中") || hasLabel(tt, "有冲突") {
		t.Errorf("展开着时应只有“合并中”：%q", tt.Texts())
	}
	accessCheck(t, tt, "展开着的段头")
	for _, r := range rs {
		a.Git().ToggleGitRepo(r)
	}
	tt.Frame()
	if n := len(slices.DeleteFunc(tt.Texts(), func(s string) bool { return s != "合并中" && s != "有冲突" && !strings.HasSuffix(s, "个冲突") })); n != 3 {
		t.Errorf("收着时两个仓库应各有一个记号，加上标题栏的共 3 个，有 %d 个：%q", n, tt.Texts())
	}
	mustText(t, tt, "合并中")
	mustText(t, tt, "有冲突")
	accessCheck(t, tt, "收着的段头")
}
