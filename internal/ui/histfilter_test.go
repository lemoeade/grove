package ui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 临时仓库上走一遍右栏历史的筛选：搜索框按提交信息 / 作者 / 哈希开头找，"所有分支"开关（记进 state.json），
// 看一个文件的历史（文件跟着重命名往前找）和胶囊上的 ×，展开的提交的详情。文件树的右键菜单在 histfilter_x_test.go。
func TestHistoryFilter(t *testing.T) {
	repo := testutil.NewRepo(t, "hist")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	repo.Write("b.txt", "b\n")
	repo.Git("add", "-A")
	repo.Git("commit", "-q", "-m", "修复登录", "--author", "张三 <z@example.com>")
	repo.Write("a.txt", "a（改过）\n")
	repo.Commit("改 a")
	repo.Write("docs/.keep", "")
	repo.Git("mv", "a.txt", "docs/a.txt")
	repo.Commit("挪 a")
	repo.Git("switch", "-q", "-c", "feature")
	repo.Write("f.txt", "f\n")
	repo.Commit("分支上的提交")
	repo.Git("switch", "-q", "main")
	ws := testutil.Workspace(t, repo.Root)

	stateDir := t.TempDir()
	a, tt, wait := newUI(t, ws, stateDir)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	subjects := func() []string {
		var out []string
		for _, c := range uitest.Commits(app.HistOf(r)) {
			out = append(out, c.Subject)
		}
		return out
	}
	waitHist := func(what string, want ...string) {
		t.Helper()
		wait(what, func() bool {
			return uitest.HistReady(app.HistOf(r)) && slices.Equal(subjects(), want)
		})
	}
	all := []string{"挪 a", "改 a", "修复登录", "初始提交"}
	waitHist("历史", all...)

	// 搜索框：提交信息、作者、哈希开头；停手一会儿才重读
	search := func(q string) {
		t.Helper()
		if !tt.HasText("搜索提交") {
			mustClickRow(t, tt, "搜索历史") // 点放大镜展开搜索框
		}
		mustClickRow(t, tt, "搜索提交")
		tt.Key(wui.Cmd, wui.KeyA)
		tt.Key(0, wui.KeyBackspace)
		if q != "" {
			tt.Type(q)
		}
		tt.Frame()
	}
	search("登录")
	waitHist("按信息找", "修复登录")
	search("张三")
	waitHist("按作者找", "修复登录")
	short := repo.Git("rev-parse", "--short=7", "HEAD~1")
	search(short)
	waitHist("按哈希找", "改 a")
	search("没有这个")
	waitHist("找不到")
	mustText(t, tt, "没有对得上的提交")
	search("")
	waitHist("清空搜索", all...)

	// 所有分支：多出分支上的提交，记进 state.json
	pickHistShow(t, tt, "所有分支")
	waitHist("所有分支", append([]string{"分支上的提交"}, all...)...)
	if !uitest.Layout(a).HistBranches {
		t.Fatal("所有分支没记下来")
	}
	b, err := app.New(ws, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !uitest.Layout(b).HistBranches {
		t.Error("state.json 里没有所有分支")
	}
	b.Close()
	pickHistShow(t, tt, "所有分支")
	waitHist("只当前分支", all...)

	// 文件历史跟着重命名往前找到 a.txt 的提交，能再搜
	a.Hist().ShowFileHistory(r, "docs/a.txt", false)
	waitHist("文件历史", "挪 a", "改 a", "初始提交")
	mustText(t, tt, "docs/a.txt")
	search("改")
	waitHist("文件历史里再搜", "改 a")
	search("")
	waitHist("文件历史", "挪 a", "改 a", "初始提交")
	mustClickRow(t, tt, "不再只看这个文件")
	waitHist("去掉文件筛选", all...)
	if tt.HasText("docs/a.txt") {
		t.Error("胶囊没去掉")
	}

	// 展开的提交：卡片上是短哈希和作者；完整哈希、邮箱、父提交在"更多"菜单里
	mustClickRow(t, tt, "修复登录")
	wait("展开", func() bool { return uitest.ExpandedCommit(app.HistOf(r)) != "" && !uitest.FilesLoading(app.HistOf(r)) })
	mustText(t, tt, "张三")
	mustText(t, tt, repo.Git("rev-parse", "--short=7", "HEAD~2"))
	if _, ok := tt.Find("复制提交哈希"); !ok {
		t.Error("短哈希胶囊没有标签")
	}
	a.Ed().ShowSidebar(workspace.ModeGit) // 文件页上也有一个"更多"
	tt.Frame()
	mustClickRow(t, tt, "更多")
	tt.Frame()
	menu := shownMenu(t, tt)
	for _, want := range []string{repo.Git("rev-parse", "HEAD~2"), "张三 <z@example.com>", "父提交 " + repo.Git("rev-parse", "--short=7", "HEAD~3")} {
		if !slices.Contains(menu, want) {
			t.Errorf("更多菜单里没有 %q：%q", want, menu)
		}
	}
}

// "只看 agent 写的"：只留正文里有 agent 的 Co-Authored-By 的提交（普通人的不算），行上有四角星；和搜索叠加；
// "所有仓库"里也筛；关了回来。
func TestHistoryAgentFilter(t *testing.T) {
	repo := testutil.NewRepo(t, "agent")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	repo.Write("a.txt", "b\n")
	repo.Commit("修登录\n\nCo-Authored-By: Claude <noreply@anthropic.com>")
	repo.Write("a.txt", "c\n")
	repo.Commit("加文档\n\nCo-authored-by: 张三 <z@example.com>")
	repo.Write("a.txt", "d\n")
	repo.Commit("改样式\n\nco-authored-by: Codex <codex@openai.com>")
	ws := testutil.Workspace(t, repo.Root)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	subjects := func() []string {
		var out []string
		for _, c := range uitest.Commits(app.HistOf(r)) {
			out = append(out, c.Subject)
		}
		return out
	}
	waitHist := func(what string, want ...string) {
		t.Helper()
		wait(what, func() bool {
			tt.Frame()
			return uitest.HistReady(app.HistOf(r)) && slices.Equal(subjects(), want)
		})
	}
	all := []string{"改样式", "加文档", "修登录", "初始提交"}
	waitHist("历史", all...)
	if got := uitest.Commits(app.HistOf(r))[2].Agent; got != "Claude" {
		t.Errorf("修登录的 agent 是 %q", got)
	}

	pickHistShow(t, tt, "只看 agent 写的")
	waitHist("只看 agent", "改样式", "修登录")
	if !a.Hist().HistFiltered(r) || a.Hist().HistGraph(r) {
		t.Errorf("只看 agent 时 HistFiltered=%v HistGraph=%v", a.Hist().HistFiltered(r), a.Hist().HistGraph(r))
	}

	// 和搜索叠加
	mustClickRow(t, tt, "搜索历史")
	mustClickRow(t, tt, "搜索提交")
	tt.Type("登录")
	tt.Frame()
	waitHist("只看 agent + 搜索", "修登录")
	tt.Key(0, wui.KeyEscape) // Esc：有字先清掉，再按一下收起搜索框
	tt.Frame()
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	waitHist("收起搜索", "改样式", "修登录")
	if a.Hist().HistFinding() {
		t.Errorf("Esc 没收起搜索框：q=%q", uitest.HistQuery(a))
	}

	// 所有仓库里也只看 agent 的
	a.Hist().SetHistAll(true)
	wait("所有仓库", func() bool {
		tt.Frame()
		return a.Hist().AllHistDone() && !a.Hist().AllHistLoading() && app.AllHistShown(a.Hist().AllHistRows()) == 2
	})
	a.Hist().SetHistAll(false)
	tt.Frame()

	pickHistShow(t, tt, "只看 agent 写的")
	waitHist("关掉只看 agent", all...)
	if !a.Hist().HistGraph(r) {
		t.Error("关掉只看 agent 后提交图没回来")
	}
}

// 命令"在历史里搜索"：右栏关着就打开、展开搜索框、键盘给它；键盘在历史里时 ⌘F 也是它，在编辑器里还是查找。
// 正看着仓库外文件的本地历史时回到提交。放大镜开着时提示是"关闭搜索"。
func TestHistSearchCommand(t *testing.T) {
	repo := testutil.NewRepo(t, "find")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	a, tt, wait, r := histUI(t, repo, 1)
	a.Exec("view.right")
	tt.Frame()
	typed := func(what string) {
		t.Helper()
		tt.Frame()
		tt.Type("初")
		tt.Frame()
		if got := uitest.HistQuery(a); got != "初" || !tt.HasText("搜索提交") {
			t.Fatalf("%s：搜索框 %v，里面是 %q", what, tt.HasText("搜索提交"), got)
		}
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		if a.Hist().HistFinding() || !a.Hist().HistHasFocus() {
			t.Fatalf("%s：Esc 之后搜索框 %v，键盘在历史里 %v", what, a.Hist().HistFinding(), a.Hist().HistHasFocus())
		}
		wait("不筛的历史", func() bool { tt.Frame(); return uitest.HistReady(app.HistOf(r)) && tt.HasText("初始提交") })
	}
	a.Exec("history.search")
	if !uitest.RightBar(a) {
		t.Fatal("命令没打开右栏")
	}
	typed("命令")

	mustClickRow(t, tt, "初始提交")
	tt.Key(wui.Cmd, wui.KeyF)
	typed("键盘在历史里按 ⌘F")

	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("打开 a.txt", func() bool { tt.Frame(); return uitest.Buf(d) != nil })
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyF)
	tt.Frame()
	tt.Frame()
	if a.Hist().HistFinding() || !tt.Focused("在文件里查找") {
		t.Errorf("键盘在编辑器里按 ⌘F：历史的搜索框 %v，查找条 %v", a.Hist().HistFinding(), tt.Focused("在文件里查找"))
	}

	a.Hist().ShowLocalHistory(filepath.Join(t.TempDir(), "notes.txt"))
	tt.Frame()
	mustClickRow(t, tt, "搜索历史")
	typed("看着本地历史时点放大镜")

	mustClickRow(t, tt, "搜索历史")
	x, y, err := rowCenter(tt, "搜索历史")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]float32{{5, 5}, {x, y}} {
		tt.Move(p[0], p[1])
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
	}
	mustText(t, tt, "关闭搜索")

	// 一条也没有时收起搜索框，键盘也还在历史里
	tt.Type("没有这个")
	wait("搜不到", func() bool { tt.Frame(); return tt.HasText("没有对得上的提交") })
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	tt.Key(0, wui.KeyEscape)
	wait("回到不筛的历史", func() bool { tt.Frame(); return uitest.HistReady(app.HistOf(r)) && tt.HasText("初始提交") })
	if a.Hist().HistFinding() || !a.Hist().HistHasFocus() {
		t.Errorf("搜不到时 Esc 之后：搜索框 %v，键盘在历史里 %v", a.Hist().HistFinding(), a.Hist().HistHasFocus())
	}
}

// 只看 agent 写的时 git 照着提交信息里的署名在整段历史里找：最近两百个里一个都没有，更早的那个第一页就出来，
// "当前仓库"和"所有仓库"都是。
func TestHistoryAgentOlder(t *testing.T) {
	repo := testutil.NewRepo(t, "older")
	repo.Write("a.txt", "a\n")
	repo.Commit("修登录\n\nCo-Authored-By: Claude <noreply@anthropic.com>")
	repo.ManyCommits(git.LogPage)
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	pickHistShow(t, tt, "只看 agent 写的")
	wait("当前仓库", func() bool {
		tt.Frame()
		return uitest.HistReady(app.HistOf(r)) && uitest.HistDone(app.HistOf(r)) && tt.HasText("修登录")
	})
	if n := len(uitest.Commits(app.HistOf(r))); n != 1 {
		t.Errorf("只看 agent 写的有 %d 个", n)
	}
	a.Hist().SetHistAll(true)
	wait("所有仓库", func() bool {
		tt.Frame()
		return a.Hist().AllHistDone() && app.AllHistShown(a.Hist().AllHistRows()) == 1 && tt.HasText("修登录")
	})
	if tt.HasText("正在读更早的提交…") || tt.HasText("没有对得上的提交") {
		t.Error("读完了底下还写着字")
	}
}

// 没有对得上的提交：写在中间，按钮去掉挡着的那个条件；读历史失败可以重试。
func TestHistoryNothing(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	h := app.HistOf(r)
	shows := func(what string, texts ...string) {
		t.Helper()
		wait(what, func() bool {
			tt.Frame()
			return uitest.HistReady(h) && !slices.ContainsFunc(texts, func(s string) bool { return !tt.HasText(s) })
		})
	}
	for _, all := range []bool{false, true} {
		a.Hist().SetHistAll(all)
		shows("历史", "初始提交")

		mustClickRow(t, tt, "搜索历史")
		tt.Type("没有这个")
		shows("搜不到", "没有对得上的提交", "清除搜索")
		mustClickRow(t, tt, "清除搜索")
		shows("清除搜索后", "初始提交")
		if tt.HasText("搜索提交") {
			t.Error("清除搜索后搜索框还开着")
		}

		pickHistShow(t, tt, "只看 agent 写的")
		shows("没有 agent 写的", "没有对得上的提交", "清除筛选")
		mustClickRow(t, tt, "清除筛选")
		shows("清除筛选后", "初始提交")
	}
	a.Hist().SetHistAll(false)

	uitest.FailHist(h, "fatal: bad object")
	wait("读不了", func() bool { tt.Frame(); return tt.HasText("读历史失败") })
	mustText(t, tt, "fatal: bad object")
	mustClickRow(t, tt, "重试")
	shows("重试后", "初始提交")
	if tt.HasText("读历史失败") {
		t.Error("重试后还写着失败")
	}
}

// pickHistShow 点历史头部的"显示"按钮，在弹出的菜单里勾 / 取消 item。
func pickHistShow(t *testing.T, tt *uitest.Tester, item string) {
	t.Helper()
	mustClickRow(t, tt, "显示")
	choose(t, tt, item)
}

// 文件树右键"查看目录历史 / 查看文件历史"：右栏只看动过它的提交，文件跟着重命名往前找。
func TestTreeFileHistory(t *testing.T) {
	repo := testutil.NewRepo(t, "hist")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	repo.Write("a.txt", "a（改过）\n")
	repo.Commit("改 a")
	repo.Write("docs/.keep", "")
	repo.Git("mv", "a.txt", "docs/a.txt")
	repo.Commit("挪 a")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	waitHist := func(what string, want ...string) {
		t.Helper()
		wait(what, func() bool {
			var got []string
			for _, c := range uitest.Commits(app.HistOf(r)) {
				got = append(got, c.Subject)
			}
			return uitest.HistReady(app.HistOf(r)) && slices.Equal(got, want)
		})
	}

	// 文件树右键：目录历史只看动过 docs 的提交；文件历史跟着重命名往前找到 a.txt 的提交
	a.Ed().ShowSidebar(workspace.ModeFiles)
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Files(r).Loaded && tt.HasText("docs") })
	mustRightClickRow(t, tt, "docs", "更多", "查看目录历史")
	waitHist("目录历史", "挪 a")
	mustText(t, tt, "docs")
	a.Tree().ToggleDir(r, "docs")
	wait("展开 docs", func() bool { return tt.HasText("a.txt") })
	mustRightClickRow(t, tt, "a.txt", "查看文件历史")
	waitHist("文件历史", "挪 a", "改 a", "初始提交")
	mustText(t, tt, "docs/a.txt")
}
