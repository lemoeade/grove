package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// slowOp 在仓库里排一条 30 秒的 git 命令（alias 跑 sleep），等着取消。
func slowOp(a *app.App, r *app.Repo) {
	a.Ops().RunOp(r, "慢命令", "-c", "alias.slow=!sleep 30", "slow")
}

// choose 选开着的菜单里的一项。
func choose(t *testing.T, tt *uitest.Tester, item ...string) {
	t.Helper()
	if err := chooseMenu(t, tt, item...); err != nil {
		t.Fatalf("选 %q: %v；菜单=%q", item, err, shownMenu(t, tt))
	}
	tt.Frame()
	tt.Frame()
}

// git 写命令的队列：状态栏上写着在跑什么、还有几条，Git 栏段头有队列按钮（标题栏上没有），队列菜单里移出队列和取消；
// 全部抓取排在别的命令后面时状态栏有进度、点 × 停止；全部拉取跳过没有上游的；退出前问在跑的命令。
func TestQueueUI(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	rb := testutil.NewRepo(t, "b")
	rb.Write("b.txt", "b\n")
	rb.Commit("b")
	a, tt, wait := newUI(t, testutil.Workspace(t, root, rb.Root), "")
	uitest.SetBottomBar(a, false)
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("两个仓库的状态", uitest.AllLoaded(a))
	a.Exec("view.git")
	r := uitest.Repos(a)[0]
	allIdle := func() bool {
		return uitest.Batch(a) == nil && uitest.Idle(uitest.Repos(a)[0])() && uitest.Idle(uitest.Repos(a)[1])()
	}

	// 慢命令在跑，暂存全部排在后面
	slowOp(a, r)
	a.Ops().StageAll(r)
	tt.Frame()
	if n := countText(tt, "排队 1"); n != 1 {
		t.Errorf("只有 Git 栏段头写\"排队 1\"：%d", n)
	}
	mustText(t, tt, "demo 正在慢命令… · 还有 1 条")
	mustClick(t, tt, "demo 的 git 队列")
	menu := shownMenu(t, tt)
	for _, want := range []string{"正在跑：$ git -c alias.slow=!sleep 30 slow", "取消慢命令", "排队 1 条", "1. 移出队列：暂存全部"} {
		if !slices.Contains(menu, want) {
			t.Errorf("队列菜单里没有 %q：%q", want, menu)
		}
	}
	choose(t, tt, "1. 移出队列：暂存全部")
	if len(uitest.Queued(r)) != 0 || r.Running() == nil || !slices.Contains(outputTitles(a), "$ git add -A") {
		t.Fatalf("移出队列：queue=%d running=%v 输出=%q", len(uitest.Queued(r)), r.Running(), outputTitles(a))
	}
	if countText(tt, "排队 1") != 0 {
		t.Error("移出之后还写着排队")
	}
	mustText(t, tt, "demo 正在慢命令…")
	mustClick(t, tt, "demo 的 git 队列")
	choose(t, tt, "取消慢命令")
	wait("取消后重读状态", uitest.Idle(r))
	mustText(t, tt, "已取消：慢命令")
	if _, ok := tt.Find("demo 的 git 队列"); ok {
		t.Error("队列空了按钮还在")
	}
	if uitest.Status(r).Staged != 0 {
		t.Error("移出队列的暂存全部跑了")
	}

	// 全部抓取排在慢命令后面：状态栏有进度；点 × 停止，后面的仓库不跑
	slowOp(a, r)
	mustClick(t, tt, "全部抓取")
	if uitest.Batch(a) == nil || len(uitest.Queued(r)) != 1 {
		t.Fatalf("全部抓取应排在慢命令后面：batch=%v queue=%d", uitest.Batch(a), len(uitest.Queued(r)))
	}
	mustText(t, tt, "抓取 1/2：demo…")
	mustClick(t, tt, "停止全部抓取")
	if uitest.Batch(a) != nil || len(uitest.Queued(r)) != 0 || r.Running() == nil {
		t.Fatalf("停止：batch=%v queue=%d running=%v", uitest.Batch(a), len(uitest.Queued(r)), r.Running())
	}
	mustText(t, tt, "全部抓取已停止：成功 0 个，跳过 1 个，没跑 1 个")
	if tt.HasText("抓取 1/2：demo…") {
		t.Error("停了状态栏还有进度")
	}

	// 退出前问在跑的命令：取消就不退
	a.Space().RequestLeave("")
	tt.Frame()
	mustText(t, tt, "中断 git 命令再退出？")
	mustText(t, tt, "demo：慢命令 还没跑完。退出会中断正在跑的、不跑排着的。")
	mustClick(t, tt, "取消")
	if uitest.Leave(a) != nil || uitest.ForceClose(a) || r.Running() == nil {
		t.Fatalf("取消了还要退出：%+v %v", uitest.Leave(a), uitest.ForceClose(a))
	}
	a.Ops().CancelOp(r)
	wait("取消", allIdle)

	// 都空着：两个仓库都抓（没有远程，什么也不做）；拉取都没有上游，跳过
	mustClick(t, tt, "全部抓取")
	wait("全部抓取完", allIdle)
	mustText(t, tt, "全部抓取完成：成功 2 个")
	if _, ok := tt.Find("全部拉取"); ok {
		t.Error("没有落后的提交，不该有“全部拉取”按钮")
	}
	a.Exec("git.pullAll")
	wait("全部拉取完", allIdle)
	mustText(t, tt, "全部拉取完成：成功 0 个，跳过 2 个")
}

// 队列菜单开着时队列往前走了一条：点的那几项管的还是写着的那条——"移出队列"不按原来的序号拿掉别的，
// "取消"不取消接着跑起来的下一条。
func TestQueueMenuMovedOn(t *testing.T) {
	r0 := testutil.NewRepo(t, "demo")
	r0.Write("a.txt", "a\n")
	r0.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	a.Ed().ShowSidebar(workspace.ModeGit)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	for _, label := range []string{"甲", "乙", "丙"} {
		a.Ops().RunOp(r, label, "-c", "alias.slow=!sleep 30", "slow")
	}
	a.Ops().RunOp(r, "丁", "-c", "alias.slow=!sleep 1", "slow")
	next := func(label string) {
		a.Ops().CancelOp(r)
		wait("轮到"+label, func() bool { return uitest.Busy(r) == label })
	}

	tt.Frame()
	mustClick(t, tt, "正在甲… · 还有 3 条")
	shownMenu(t, tt)
	next("乙")
	choose(t, tt, "2. 移出队列：丙")
	if q := uitest.Queued(r); !slices.Equal(q, []string{"丁"}) {
		t.Fatalf("点了移出丙，还排着 %v，应该只剩丁", q)
	}

	tt.Frame()
	mustClick(t, tt, "正在乙… · 还有 1 条")
	shownMenu(t, tt)
	next("丁")
	choose(t, tt, "取消乙")
	tt.Frame()
	wait("丁停了", uitest.Idle(r))
	mustText(t, tt, "丁完成") // 没被"取消乙"取消
}

// 状态栏上正在跑的：哪个仓库的都写（GitRepo 的在前），× 取消的是那个仓库的；摆不下两项以上，多出来的合成一句。
// 标题栏上推送在排队时按钮灰着不转，轮到了才转。
func TestStatusBarRunning(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	rs := uitest.Repos(a)
	for _, r := range rs {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
	settle := func() { tt.Frame(); tt.Frame() }
	settle()
	run := func(r *app.Repo) string { return uitest.RepoName(r) + " 正在慢命令…" }

	slowOp(a, rs[2])
	settle()
	mustText(t, tt, run(rs[2])) // 不是当前仓库也写
	sum, _ := tt.Find("所有仓库：" + reposSummary(rs).line())
	if it, ok := tt.Find(run(rs[2])); !ok || it.X < sum.X+sum.W || it.H != statusHeight {
		t.Errorf("正在跑的 %+v 应在总况 %+v 后面、整条高", it, sum)
	}
	slowOp(a, rs[1])
	slowOp(a, rs[0])
	settle()
	if r := a.Ws.GitRepo(); r != rs[0] || !tt.HasText(run(rs[0])) || !tt.HasText(run(rs[1])) || tt.HasText(run(rs[2])) {
		t.Errorf("GitRepo（%s）的在最前，一共写两个：%q", uitest.RepoName(r), tt.Texts())
	}
	left, _ := tt.Find(run(rs[0]))
	if right, _ := tt.Find(run(rs[1])); left.X > right.X {
		t.Errorf("GitRepo 的在后面：%.1f > %.1f", left.X, right.X)
	}
	mustText(t, tt, "另有 1 个仓库在跑")

	mustClick(t, tt, "取消慢命令") // 第一个 ×
	wait("只停了 GitRepo 的", uitest.Idle(rs[0]))
	settle()
	if rs[1].Running() == nil || rs[2].Running() == nil || tt.HasText("另有 1 个仓库在跑") {
		t.Errorf("别的仓库的也停了，或者还说另有：%q", tt.Texts())
	}
	a.Ops().CancelOp(rs[1])
	a.Ops().CancelOp(rs[2])
	wait("都停了", func() bool { return uitest.Idle(rs[1])() && uitest.Idle(rs[2])() })
	settle()
	if tt.HasText(run(rs[1])) || tt.HasText(run(rs[2])) {
		t.Errorf("停了还写着：%q", tt.Texts())
	}

	r := rs[0]
	slowOp(a, r)
	a.Ops().RunOp(r, "推送", "-c", "alias.slow=!sleep 30", "slow")
	uitest.LastKind(r, repo.PushOp)
	if st := syncOf(a.W.Settings(), r); !st.canPush() || !st.pushOff || st.pushRun || st.pushTip != "推送在排队" {
		t.Errorf("推送在排队：%+v", st)
	}
	a.Ops().CancelOp(r)
	wait("轮到推送", func() bool { return uitest.Busy(r) == "推送" })
	if st := syncOf(a.W.Settings(), r); !st.pushOff || !st.pushRun || st.pushTip != "正在推送…" {
		t.Errorf("正在推送：%+v", st)
	}
	a.Ops().CancelOp(r)
	wait("停了", uitest.Idle(r))

	// 窄窗口、放大了、命令名又长：那句话和总况缩短，× 还在，不压到右边的行列上
	d := a.Ed().OpenFile(r, "alpha.txt", true)
	wait("alpha.txt 读好", func() bool { return uitest.Ready(d) })
	long := strings.Repeat("长", 60)
	a.Ops().RunOp(r, long, "-c", "alias.slow=!sleep 30", "slow")
	slowOp(a, rs[1])
	for _, z := range []int{100, 125, 150, 175, 200} {
		tt.SetSize(960, 700)
		a.Prefs().SetZoom(z)
		settle()
		it, ok := tt.Find("alpha 正在" + long + "…")
		stop, ok1 := tt.Find("取消" + long)
		pos, ok2 := tt.Find("行 1，列 1")
		if !ok || !ok1 || !ok2 {
			t.Fatalf("%d%%：少了哪一项：%q", z, tt.Texts())
		}
		end := stop.X + stop.W
		if more, ok := tt.Find("另有 1 个仓库在跑"); ok {
			end = max(end, more.X+more.W)
		}
		if other, ok := tt.Find("取消慢命令"); ok {
			end = max(end, other.X+other.W)
		}
		if stop.X+0.5 < it.X+it.W || stop.W < 1 || end > pos.X+0.5 {
			t.Errorf("%d%%：话 %+v，× %+v，左边一共到 %.1f，行列从 %.1f 起", z, it, stop, end, pos.X)
		}
	}
	a.Ops().CancelOp(r)
	a.Ops().CancelOp(rs[1])
	wait("都停了", func() bool { return uitest.Idle(r)() && uitest.Idle(rs[1])() })
}

// 工作区菜单里的最近工作区：列出别的（不列现在这个），点了换过去；终端里有程序在跑时先问；
// 清除最近工作区之后这一组都没有了，提示上能撤销；磁盘上找不到的留着、变灰。
func TestRecentWorkspacesUI(t *testing.T) {
	ra, rb := testutil.NewRepo(t, "a"), testutil.NewRepo(t, "b")
	for _, r := range []*testutil.Repo{ra, rb} {
		r.Write("README.md", "# "+filepath.Base(r.Root)+"\n")
		r.Commit("一")
	}
	wsA, wsB := testutil.NamedWorkspace(t, "甲", ra.Root), testutil.NamedWorkspace(t, "乙", rb.Root)
	itemA, itemB := app.WsLabel(wsA), app.WsLabel(wsB)
	a, tt, wait := termUI(t, wsA, termState(t, true))
	a.Start()
	wait("甲的状态", func() bool { return uitest.Idle(uitest.Repos(a)[0])() })
	claimed := func() {
		p := readyPane(t, a, tt)
		wait("知道 shell 是哪个进程", func() bool { return p.Job() == "" }) // 刚起的 shell 算"可能有命令在跑"
	}
	claimed()
	a.Space().OpenWorkspace(wsB)
	wait("乙的状态", func() bool { return a.Ws.WsName() == "乙" && uitest.Idle(uitest.Repos(a)[0])() })
	claimed()

	mustClick(t, tt, "工作区 乙")
	menu := shownMenu(t, tt)
	for _, want := range []string{"打开文件夹…", "打开工作区文件…", "最近的工作区", itemA, "清除最近工作区", "添加仓库…", "在 Finder 中显示工作区文件", "复制工作区文件路径"} {
		if !slices.Contains(menu, want) {
			t.Errorf("工作区菜单里没有 %q：%q", want, menu)
		}
	}
	if slices.Contains(menu, itemB) {
		t.Errorf("列出了现在这个工作区：%q", menu)
	}
	choose(t, tt, itemA)
	if uitest.WsPath(a) != wsA || uitest.Leave(a) != nil {
		t.Fatalf("没换到甲：%s %+v", uitest.WsPath(a), uitest.Leave(a))
	}
	wait("甲的状态", func() bool { return uitest.Idle(uitest.Repos(a)[0])() })

	// 终端里有程序在跑：换之前问，取消就不换
	p := readyPane(t, a, tt)
	tt.Type("sleep 30")
	tt.Key(0, wui.KeyEnter)
	wait("sleep 在前台", func() bool { return p.Job() == "sleep" })
	mustClick(t, tt, "工作区 甲")
	choose(t, tt, itemB)
	mustText(t, tt, "关掉终端？")
	mustText(t, tt, "“sleep”还在运行，关掉终端会结束它。")
	mustClick(t, tt, "取消")
	if uitest.Leave(a) != nil || uitest.WsPath(a) != wsA || uitest.Term(p) == nil {
		t.Fatalf("取消了还是换了：%+v %s", uitest.Leave(a), uitest.WsPath(a))
	}
	mustClick(t, tt, "工作区 甲")
	choose(t, tt, itemB)
	mustClick(t, tt, "结束并切换")
	if uitest.WsPath(a) != wsB || uitest.Term(p) != nil {
		t.Fatalf("结束并切换：%s term=%v", uitest.WsPath(a), uitest.Term(p))
	}
	wait("乙的状态", func() bool { return uitest.Idle(uitest.Repos(a)[0])() })

	mustClick(t, tt, "工作区 乙")
	choose(t, tt, "清除最近工作区")
	mustText(t, tt, "已清除最近工作区")
	mustClick(t, tt, "工作区 乙")
	if menu := shownMenu(t, tt); slices.Contains(menu, itemA) || slices.Contains(menu, "最近的工作区") || slices.Contains(menu, "清除最近工作区") {
		t.Errorf("清除后这一组应都没有了：%q", menu)
	}
	tt.CloseMenu()
	mustClick(t, tt, "撤销")
	mustClick(t, tt, "工作区 乙")
	if menu := shownMenu(t, tt); !slices.Contains(menu, itemA) {
		t.Errorf("撤销清除后甲没回来：%q", menu)
	}
	tt.CloseMenu()

	// 磁盘上找不到的留着、变灰
	os.Remove(wsA)
	wait("看出甲不在了", func() bool {
		return slices.Contains(a.Space().RecentWorkspaces(), app.RecentWorkspace{Path: wsA, Gone: true})
	})
	mustClick(t, tt, "工作区 乙")
	if err := chooseMenu(t, tt, itemA); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("甲不在了，那一项应是灰的：%v", err)
	}
	tt.CloseMenu()
}
