package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 会改仓库的操作只在临时仓库上测：用户的 5 个仓库从头到尾只读。

// 临时仓库上走一遍界面里的 git 操作：Git 栏右键暂存、提交框提交、右栏展开提交看文件的 diff、
// 全文 / 局部切换、分支菜单切分支、新建分支、在命令面板里跑 `>git` 命令、确认后删未跟踪文件、
// 出错提示、三个区域的开关和持久化。
func TestGitOps(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, tt, wait := newUI(t, ws, stateDir)
	if len(uitest.Repos(a)) != 1 {
		t.Fatalf("有 %d 个仓库", len(uitest.Repos(a)))
	}
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if uitest.Status(r).Branch != "main" || uitest.Status(r).Unstaged != 1 || uitest.Status(r).Untracked != 1 || uitest.Status(r).Staged != 0 {
		t.Fatalf("初始状态不对: %+v", uitest.Status(r))
	}
	mustText(t, tt, commitPlaceholder()) // 没暂存时提交框收成一行
	mustText(t, tt, "历史")

	// Git 栏右键 a.txt → 暂存
	if err := rightClickRow(tt, "a.txt"); err != nil {
		t.Fatal(err)
	}
	menu := shownMenu(t, tt)
	for _, want := range []string{"打开", "暂存", "丢弃改动…", "在 Finder 中显示", "复制仓库内路径"} {
		if !slices.Contains(menu, want) {
			t.Errorf("变更右键菜单里没有 %q: %v", want, menu)
		}
	}
	if err := chooseMenu(t, tt, "暂存"); err != nil {
		t.Fatal(err)
	}
	wait("暂存完成", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 1 })
	if uitest.Status(r).Unstaged != 0 {
		t.Errorf("暂存后还有未暂存: %+v", uitest.Status(r))
	}

	// 有已暂存的改动，提交框自己展开：敲信息，⌘↩ 提交
	mustClickRow(t, tt, "提交信息")
	tt.Type("改第 20 行")
	tt.Frame()
	if uitest.CommitMsg(r) != "改第 20 行" {
		t.Fatalf("提交信息没进字段: %q", uitest.CommitMsg(r))
	}
	tt.Key(wui.Cmd, wui.KeyEnter)
	wait("提交完成", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 && uitest.CommitMsg(r) == "" })
	if got := testutil.GitOut(t, root, "log", "-1", "--format=%s"); got != "改第 20 行" {
		t.Errorf("最新提交是 %q", got)
	}
	if uitest.Status(r).Count != 1 || uitest.Status(r).Untracked != 1 {
		t.Errorf("提交后应只剩 u.txt 未跟踪: %+v", uitest.Status(r))
	}

	// 右栏：3 个提交；点"加 a.txt"展开，点它的 a.txt 开提交里的 Diff 标签（整个文件是新增的）
	h := app.HistOf(r)
	wait("历史读完", func() bool { return uitest.HistReady(h) && len(uitest.Commits(h)) == 3 })
	if uitest.Commits(h)[0].Subject != "改第 20 行" || uitest.Commits(h)[2].Subject != "初始提交" {
		t.Fatalf("历史顺序不对: %+v", uitest.Commits(h))
	}
	mustText(t, tt, "加 a.txt")
	mustClickRow(t, tt, "加 a.txt")
	second := uitest.Commits(h)[1].Hash
	wait("提交的文件列表", func() bool { return uitest.FilesFor(h) == second && !uitest.FilesLoading(h) })
	if len(uitest.CommitFiles(h)) != 1 || uitest.CommitFiles(h)[0].Path != "a.txt" || uitest.CommitFiles(h)[0].Code != 'A' {
		t.Fatalf("提交里的文件不对: %+v", uitest.CommitFiles(h))
	}
	mustClickRow(t, tt, "a.txt")
	wait("提交里 a.txt 的 diff", func() bool { return diffDoc(a, second) != nil })
	d := diffDoc(a, second)
	// diff 视图把末尾换行后的空行也算一行，所以是 40 或 41
	if added, deleted := uitest.DiffModel(d).Stats(); added < 40 || added > 41 || deleted != 0 {
		t.Errorf("新增文件的 diff 应是 +40 −0，得到 +%d −%d", added, deleted)
	}
	if uitest.Change(d).Kind != git.InCommit || uitest.Pinned(d) {
		t.Errorf("应是提交里的预览 Diff 标签: %+v pinned=%v", uitest.Change(d), uitest.Pinned(d))
	}
	mustText(t, tt, git.Short(second))            // 标签上的名字后面
	mustText(t, tt, "a.txt @ "+git.Short(second)) // 面包屑

	// 最新那个提交只改了一行：局部 diff 折叠大部分，全文展开整个文件；预览标签被顶掉
	mustClickRow(t, tt, "改第 20 行")
	first := uitest.Commits(h)[0].Hash
	wait("最新提交的文件", func() bool { return uitest.FilesFor(h) == first && !uitest.FilesLoading(h) })
	bar, _ := tt.Find("调整右栏宽度")
	mustClickIn(t, tt, "a.txt", bar.X, 1e5) // 右栏里的，不是标签
	wait("最新提交的 diff", func() bool { return diffDoc(a, first) != nil })
	d = diffDoc(a, first)
	if len(uitest.Docs(a)) != 1 {
		t.Errorf("预览 Diff 标签应被顶掉，现在有 %d 个标签", len(uitest.Docs(a)))
	}
	if added, deleted := uitest.DiffModel(d).Stats(); added != 1 || deleted != 1 {
		t.Errorf("改一行的 diff 应是 +1 −1，得到 +%d −%d", added, deleted)
	}
	if uitest.FullDiff(a) {
		t.Error("默认应是局部 diff")
	}
	mustClickRow(t, tt, app.Tip(i18n.T("只看改动附近"), "diff.full")) // 关掉就是全文
	if !uitest.FullDiff(a) {
		t.Errorf("点全文后还是局部")
	}
	tt.Key(wui.Cmd|wui.Alt, wui.KeyF)
	tt.Frame()
	if uitest.FullDiff(a) {
		t.Errorf("⌥⌘F 应切回局部")
	}

	// 标题栏的分支胶囊：列出 main（当前）和 feature，切到 feature
	mustClickRow(t, tt, "分支 main")
	menu = shownMenu(t, tt)
	if !slices.Contains(menu, "main") || !slices.Contains(menu, "feature") || !slices.Contains(menu, "新建分支…") {
		t.Fatalf("分支菜单: %v", menu)
	}
	if err := chooseMenu(t, tt, "feature"); err != nil {
		t.Fatal(err)
	}
	wait("切到 feature", func() bool { return uitest.Idle(r)() && uitest.Status(r).Branch == "feature" })
	if got := testutil.GitOut(t, root, "branch", "--show-current"); got != "feature" {
		t.Errorf("实际分支是 %q", got)
	}
	wait("feature 的历史", func() bool {
		return uitest.HistReady(h) && len(uitest.Commits(h)) == 3 && uitest.Commits(h)[0].Subject == "feature 提交"
	})
	if _, ok := tt.Find("分支 feature"); !ok {
		t.Errorf("标题栏没显示新分支: %q", tt.Texts())
	}

	// "Git 操作"菜单 → 新建分支… → 对话框里敲名字回车
	mustClickRow(t, tt, "Git 操作")
	menu = menuWithWhy(t, tt)
	for _, want := range []string{"抓取（fetch --prune）（没有远程）", "推送并设置上游（没有上游，也没有 origin）", "暂存全部",
		"贮藏改动（stash）（没有可贮藏的改动）", "新建分支…", "运行 git 命令…"} {
		if !slices.Contains(menu, want) {
			t.Errorf("Git 菜单里没有 %q: %v", want, menu)
		}
	}
	if err := chooseMenu(t, tt, "新建分支…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Ops().RefDlg() == nil || !tt.HasText("在 demo 里从 feature 新建并切换过去") {
		t.Fatalf("新建分支对话框没开: dlg=%+v texts=%q", a.Ops().RefDlg(), tt.Texts())
	}
	tt.Type("topic/x")
	tt.Key(0, wui.KeyEnter)
	wait("新分支", func() bool { return uitest.Idle(r)() && uitest.Status(r).Branch == "topic/x" })
	if a.Ops().RefDlg() != nil {
		t.Errorf("对话框应已关闭并清空: %+v", a.Ops().RefDlg())
	}

	// “运行 git 命令…”打开命令面板并带着 ">git "：回车在当前仓库跑，面板关掉，输出记进底栏的"输出"并切过去
	n0 := len(uitest.Output(a))
	a.Exec("git.command")
	tt.Frame()
	if !uitest.PaletteOpen(a) || uitest.PaletteText(a) != ">git " || !tt.Focused("快速打开或命令") {
		t.Fatalf("没带着 >git 打开面板: open=%v text=%q", uitest.PaletteOpen(a), uitest.PaletteText(a))
	}
	tt.Type("branch --show-current")
	tt.Frame()
	mustText(t, tt, "在 demo · topic/x 里运行")
	tt.Key(0, wui.KeyEnter)
	wait("命令跑完", func() bool { return uitest.Idle(r)() && len(uitest.Output(a)) > n0 })
	tt.Frame()
	if uitest.PaletteOpen(a) || uitest.PaletteText(a) != "" {
		t.Errorf("回车后面板应关掉并清空: %+v", uitest.PaletteText(a))
	}
	if last := uitest.Output(a)[len(uitest.Output(a))-1]; uitest.EntryFailed(last) || uitest.EntryTitle(last) != "$ git branch --show-current" || uitest.EntryText(last) != "topic/x" {
		t.Errorf("命令输出: %+v", last)
	}
	if uitest.BottomTab(a) != app.BottomOutput || !uitest.BottomBar(a) {
		t.Errorf("跑完应切到底栏的输出: tab=%d bar=%v", uitest.BottomTab(a), uitest.BottomBar(a))
	}
	if len(uitest.PaletteHistory(a)) != 1 || uitest.PaletteHistory(a)[0] != "branch --show-current" {
		t.Errorf("命令历史不对: %v", uitest.PaletteHistory(a))
	}
	// 再开：跑过的列在下面，回车把它填回输入框（不直接跑）；改成一条会失败的命令
	a.Exec("git.command")
	tt.Frame()
	mustText(t, tt, "git branch --show-current")
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if !uitest.PaletteOpen(a) || uitest.PaletteText(a) != ">git branch --show-current" {
		t.Fatalf("选跑过的命令应填回输入框: open=%v text=%q", uitest.PaletteOpen(a), uitest.PaletteText(a))
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type(">git no-such-subcommand")
	tt.Key(0, wui.KeyEnter)
	wait("失败的命令", func() bool { return uitest.Idle(r)() && uitest.EntryFailed(uitest.LastOutput(a)) })
	tt.Frame()
	n := len(uitest.Output(a))
	if n < 2 || uitest.EntryTitle(uitest.Output(a)[n-2]) != "$ git branch --show-current" || !uitest.EntryFailed(uitest.Output(a)[n-1]) {
		t.Errorf("输出里没记下两条命令: %+v", uitest.Output(a))
	}
	mustClickRow(t, tt, "输出 "+itoa(n))
	if uitest.BottomTab(a) != app.BottomOutput || !tt.HasText("$ git no-such-subcommand") {
		t.Errorf("底栏的输出标签没显示命令: tab=%d", uitest.BottomTab(a))
	}

	// Git 栏右键 u.txt → 删除文件… → 先取消，再确认
	if err := rightClickRow(tt, "u.txt"); err != nil {
		t.Fatal(err)
	}
	if err := chooseMenu(t, tt, "删除文件…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Win().Confirming() == nil || !tt.HasText("删除未跟踪的 u.txt？") {
		t.Fatalf("没弹确认: confirm=%v texts=%q", a.Win().Confirming(), tt.Texts())
	}
	mustClickRow(t, tt, "取消")
	if a.Win().Confirming() != nil {
		t.Error("取消后确认框还在")
	}
	if _, err := os.Stat(filepath.Join(root, "u.txt")); err != nil {
		t.Fatal("取消后文件不该被删")
	}
	mustRightClickRow(t, tt, "u.txt", "删除文件…")
	mustClickRow(t, tt, "删除")
	wait("文件删掉", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 0 })
	if _, err := os.Stat(filepath.Join(root, "u.txt")); !os.IsNotExist(err) {
		t.Errorf("u.txt 还在: %v", err)
	}
	if tt.HasText("未跟踪 1") {
		t.Errorf("干净了还写着改动数：%q", tt.Texts())
	}

	// 没有上游时拉取按钮灰着；直接调（点时再查）也不跑，提示原因
	a.Ops().Pull(r)
	tt.Frame()
	if r.Running() != nil || len(uitest.Queued(r)) > 0 || a.Win().Alerting() != nil {
		t.Error("没有上游时拉取不该跑")
	}
	mustText(t, tt, "没有上游")

	// 区域：⌘J 关底栏，右栏的 × 关右栏，标题栏按钮再开；设置写进 state.json，重开生效
	tt.Key(wui.Cmd, wui.KeyJ)
	tt.Frame()
	if _, tab := tt.Find("终端"); uitest.BottomBar(a) || tab {
		t.Error("⌘J 没关掉底栏")
	}
	mustClickRow(t, tt, app.Tip("关闭右栏", "view.right"))
	if uitest.RightBar(a) || tt.HasText("加 a.txt") {
		t.Error("× 没关掉右栏")
	}
	mustClickRow(t, tt, app.Tip("右栏（历史）", "view.right"))
	if !uitest.RightBar(a) || !tt.HasText("加 a.txt") {
		t.Error("标题栏按钮没打开右栏")
	}
	st, err := uitest.LoadState(stateDir)
	if err != nil || !st.Sidebar || st.SidebarMode != workspace.ModeGit || !st.RightBar || st.BottomBar || st.FullDiff {
		t.Errorf("state.json 没记下区域开关 (%v): %+v", err, st)
	}
	b, err := app.New(ws, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if uitest.BottomBar(b) || !uitest.RightBar(b) || uitest.SidebarMode(b) != workspace.ModeGit {
		t.Errorf("重开后区域 %+v", *uitest.Layout(b))
	}
}

// 历史分页：第一页 200 条，停在开头不往下读；滚到快到底时自己读第二页，读完了底下什么也不写。
func TestHistoryPaging(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	// 一个 fast-import 造 198 个提交（原来循环里起六百个 git，机器忙时偶尔 "could not parse HEAD"）；
	// 之后 reset 只动索引、n.txt 照写，工作区和逐个提交时一样（a.txt 改着、u.txt 未跟踪）
	cmd := exec.Command("sh", "-c", `set -e
br=$(git symbolic-ref HEAD); now=$(date +%s)
for i in $(seq 1 198); do
	printf 'commit %s\ncommitter 测试 <t@example.com> %s +0000\ndata <<EOM\n第 %s 次\nEOM\n' "$br" "$now" "$i"
	if [ "$i" = 1 ]; then printf 'from %s^0\n' "$br"; fi
	printf 'M 100644 inline n.txt\ndata <<EOM\n%s\nEOM\n\n' "$i"
done | git fast-import --quiet
git reset -q
echo 198 > n.txt`)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("造提交: %v\n%s", err, out)
	}
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	h := app.HistOf(r)
	wait("历史第一页", func() bool { return uitest.HistReady(h) })
	if len(uitest.Commits(h)) != git.LogPage || uitest.HistDone(h) {
		t.Fatalf("第一页 %d 条 done=%v", len(uitest.Commits(h)), uitest.HistDone(h))
	}
	tt.Frame()
	tt.Advance(4 * histNearWait)
	tt.Frame()
	if uitest.HistLoading(h) || uitest.HistDone(h) {
		t.Fatal("停在开头就读了第二页")
	}
	tt.Frame()
	x, y := float32(1440-160), float32(400)
	wait("第二页", func() bool {
		tt.Scroll(x, y, 0, 400)
		tt.Advance(2 * histNearWait)
		tt.Frame()
		return !uitest.HistLoading(h) && uitest.HistDone(h)
	})
	if len(uitest.Commits(h)) != 200 || uitest.Commits(h)[199].Subject != "初始提交" {
		t.Errorf("读完应是 200 条，最后是初始提交: %d %q", len(uitest.Commits(h)), uitest.Commits(h)[len(uitest.Commits(h))-1].Subject)
	}
	wait("最早的提交", func() bool {
		tt.Scroll(x, y, 0, 4000)
		tt.Frame()
		return tt.HasText("初始提交")
	})
	if tt.HasText("正在读更早的提交…") {
		t.Error("读完了底下还写着正在读")
	}
}
