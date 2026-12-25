package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 临时仓库（推到临时的裸仓库）上走一遍提交框的几样：历史里"未推送"的标记、勾"修改上一次提交"只改信息、
// ↑ / ↓ 翻以前写过的提交信息、修改已经推送过的提交先问。
func TestCommitAmend(t *testing.T) {
	repo := testutil.NewRepo(t, "amend")
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", bare)
	repo.Write("a.txt", "a\n")
	repo.Commit("第一次")
	repo.Git("remote", "add", "origin", bare)
	repo.Git("push", "-q", "-u", "origin", "main")
	repo.Write("b.txt", "b\n")
	repo.Commit("第二次")
	ws := testutil.Workspace(t, repo.Root)

	a, tt, wait := newUI(t, ws, "")
	uitest.Shared(a).CommitMsgs = []string{"甲", "乙"}
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	head := repo.Git("rev-parse", "HEAD")
	if !uitest.Extra(r).HasRemote || !uitest.Extra(r).Unpushed[head] || len(uitest.Extra(r).Unpushed) != 1 || uitest.Extra(r).HeadPushed() {
		t.Fatalf("应只有 HEAD 没推送: %+v", uitest.Extra(r))
	}

	// 右栏：没推送的那个提交带标记
	if !uitest.RightBar(a) {
		a.Exec("view.right")
	}
	wait("历史", func() bool {
		return uitest.HistReady(app.HistOf(r)) && len(uitest.Commits(app.HistOf(r))) == 2
	})
	if n := countText(tt, "未推送"); n != 1 {
		t.Errorf("历史里应有 1 个未推送标记，有 %d 个", n)
	}

	// 工作区干净、没暂存也能修改上一次提交（列表空着的地方右键）：框里换成上一次的信息，改了提交，提交数不变
	rightClickBlank(t, tt, "修改上一次提交…")
	if !uitest.Amend(r) {
		t.Fatal("右键菜单没勾上修改上一次提交")
	}
	wait("上一次的信息", func() bool { return uitest.CommitMsg(r) == "第二次" })
	mustText(t, tt, "只改上一次提交的信息")
	focusCommitBox(t, tt)
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Type("第二次（改过）")
	tt.Frame()
	tt.Key(wui.Cmd, wui.KeyEnter)
	wait("修改完成", func() bool { return uitest.Idle(r)() && !uitest.Amend(r) && uitest.CommitMsg(r) == "" })
	if got := repo.Git("log", "-1", "--format=%s"); got != "第二次（改过）" {
		t.Errorf("最新提交是 %q", got)
	}
	if n := repo.Git("rev-list", "--count", "HEAD"); n != "2" {
		t.Errorf("修改后应还是 2 个提交，有 %s 个", n)
	}
	if want := []string{"第二次（改过）", "甲", "乙"}; !slices.Equal(uitest.Shared(a).CommitMsgs, want) {
		t.Errorf("提交信息历史 %q，应为 %q", uitest.Shared(a).CommitMsgs, want)
	}
	if !slices.Contains(outputTitles(a), "$ git commit -q -m 第二次（改过） --amend") {
		t.Errorf("输出栏没记这条命令: %q", outputTitles(a))
	}

	// 空着的提交框里 ↑ 往前翻、↓ 往回翻，翻过最近那条回到空；写了别的 ↑ 不动
	a.Git().OpenCommit(r)
	tt.Frame()
	focusCommitBox(t, tt)
	for _, step := range []struct {
		key  wui.Key
		want string
	}{{wui.KeyUp, "第二次（改过）"}, {wui.KeyUp, "甲"}, {wui.KeyUp, "乙"}, {wui.KeyUp, "乙"}, {wui.KeyDown, "甲"},
		{wui.KeyDown, "第二次（改过）"}, {wui.KeyDown, ""}} {
		tt.Key(0, step.key)
		tt.Frame()
		if uitest.CommitMsg(r) != step.want {
			t.Fatalf("按 %v 后框里是 %q，应为 %q", step.key, uitest.CommitMsg(r), step.want)
		}
	}
	tt.Type("x")
	tt.Key(0, wui.KeyUp)
	tt.Frame()
	if uitest.CommitMsg(r) != "x" {
		t.Errorf("写了字再按 ↑ 不该翻: %q", uitest.CommitMsg(r))
	}
	tt.Key(wui.Cmd, wui.KeyA)
	tt.Key(0, wui.KeyBackspace)
	tt.Frame()

	// 推送之后再修改：先问，取消就不动
	repo.Git("push", "-q", "origin", "main")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("推送后的状态", func() bool { return uitest.Idle(r)() && uitest.Extra(r).HeadPushed() })
	wait("标记消失", func() bool { return countText(tt, "未推送") == 0 })
	chooseCommitMenu(t, tt, "修改上一次提交…")
	wait("上一次的信息", func() bool { return uitest.CommitMsg(r) == "第二次（改过）" })
	mustClick(t, tt, "修改提交")
	mustText(t, tt, "修改已经推送过的提交？")
	mustClick(t, tt, "取消")
	if got := repo.Git("rev-parse", "HEAD"); got == head || got != repo.Git("rev-parse", "origin/main") {
		t.Errorf("取消后 HEAD 不该变: %s", got)
	}
	// 取消勾选：框里放回勾上前写的（空）
	chooseCommitMenu(t, tt, "修改上一次提交…")
	if uitest.Amend(r) || uitest.CommitMsg(r) != "" {
		t.Errorf("取消勾选后 amend=%v 框里 %q", uitest.Amend(r), uitest.CommitMsg(r))
	}
}

// 临时仓库里合并出冲突：段头标"合并中"，冲突分组上"中止合并"先问，确认后回到合并前。
func TestAbortMerge(t *testing.T) {
	repo := testutil.NewRepo(t, "conflict")
	repo.Write("c.txt", "原来\n")
	repo.Commit("初始提交")
	repo.Git("switch", "-q", "-c", "feature")
	repo.Write("c.txt", "分支上改的\n")
	repo.Commit("分支上改")
	repo.Git("switch", "-q", "main")
	repo.Write("c.txt", "主线上改的\n")
	repo.Commit("主线上改")
	repo.GitFails("merge", "feature") // 应停在冲突上
	ws := testutil.Workspace(t, repo.Root)

	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	if uitest.Extra(r).Ongoing != git.Merging || uitest.Status(r).Conflicts != 1 {
		t.Fatalf("应在合并、1 个冲突: %v %+v", uitest.Extra(r).Ongoing, uitest.Status(r))
	}
	mustText(t, tt, "合并中")
	if !a.CanRun(app.Find("git.abort")) {
		t.Error("Git 菜单里的中止合并应能点")
	}
	mustClick(t, tt, "中止")
	mustText(t, tt, "中止进行到一半的合并？")
	mustClick(t, tt, "取消")
	if _, err := os.Stat(filepath.Join(repo.Root, ".git", "MERGE_HEAD")); err != nil {
		t.Fatal("取消后应还在合并")
	}
	mustClick(t, tt, "中止")
	mustText(t, tt, "中止进行到一半的合并？")
	mustClickIn(t, tt, "中止", defaultSidebarW, 4000) // 对话框里的，不是横幅上的
	wait("中止完成", func() bool { return uitest.Idle(r)() && uitest.Extra(r).Ongoing == git.NoOp })
	if uitest.Status(r).Count != 0 || shows(tt, "合并中") || shows(tt, "中止") {
		t.Errorf("中止后应干净: %+v", uitest.Status(r))
	}
	if got, _ := os.ReadFile(filepath.Join(repo.Root, "c.txt")); string(got) != "主线上改的\n" {
		t.Errorf("中止后 c.txt 是 %q", got)
	}
	if !slices.Contains(outputTitles(a), "$ git merge --abort") {
		t.Errorf("输出栏没记这条命令: %q", outputTitles(a))
	}
}

// 提交按钮是强调色的图标按钮：默认侧栏宽度下右边和输入框对齐、不超出（已暂存两位数、三位数时也一样），
// 读屏的名字带文件数；不能提交（没写信息）时点了不提交。
func TestCommitButton(t *testing.T) {
	repo := testutil.NewRepo(t, "btn")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	ws := testutil.Workspace(t, repo.Root)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	n := 0
	for _, want := range []int{12, 120} {
		for ; n < want; n++ {
			repo.Write("f"+strconv.Itoa(n)+".txt", "x\n")
		}
		repo.Git("add", "-A")
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("git status", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == want })
		if !app.CommitShown(r) {
			a.Git().OpenCommit(r)
		}
		uitest.SetCommitMsg(r, "")
		tt.Frame()
		label := i18n.Tn("提交 %d 个文件", want)
		// “✓ 提交”一直在：没写信息时灰着，点了把键盘给输入框、不提交
		if !tt.HasText(label) {
			t.Fatal("没写信息时也该有提交按钮")
		}
		uitest.SetCommitOpen(r, false)
		tt.Frame()
		_ = tt.Click(label)
		tt.Frame()
		if !uitest.CommitOpen(r) || app.Committing(r) {
			t.Errorf("没写信息点提交该展开输入框、不提交：open=%v committing=%v", uitest.CommitOpen(r), app.Committing(r))
		}
		uitest.SetCommitMsg(r, "一百二十个")
		tt.Frame()
		btn, ok := tt.Find(label)
		if !ok {
			t.Fatalf("没有读屏名字是 %q 的提交按钮: %q", label, tt.Texts())
		}
		box, ok := tt.Find(i18n.T("提交信息"))
		if !ok {
			t.Fatal("没有提交信息框")
		}
		if btn.X+btn.W > box.X+box.W+0.5 {
			t.Errorf("%d 个文件：提交按钮 %v 超出了输入框 %v 的右边", want, btn, box)
		}
		if btn.H != commitBtnH {
			t.Errorf("提交按钮的高：%v", btn)
		}
	}

	// 前面排着慢命令，提交排在后面：按钮灰着，点了不再排一条。
	// 不调 Disabled（那样 Tab 停不到它），提示里写原因
	slowOp(a, r)
	a.Git().Commit(r)
	tt.Frame()
	label := i18n.Tn("提交 %d 个文件", 120)
	var found *wui.AccessInfo
	nodes := accessTree(t, tt)
	for i := range nodes {
		if nodes[i].Name == label {
			found = &nodes[i]
		}
	}
	switch {
	case found == nil:
		t.Fatalf("无障碍树里没有 %q", label)
	case found.Disabled:
		t.Error("不能提交时按钮不该是 Disabled：那样没有悬停提示")
	case !strings.Contains(found.Description, i18n.T("正在提交")):
		t.Errorf("提示里该写原因：%q", found.Description)
	}
	_ = tt.Click(label)
	tt.Frame()
	if len(uitest.Queued(r)) != 1 {
		t.Errorf("灰着的按钮点了又排了一条：%d", len(uitest.Queued(r)))
	}
	a.Ops().CancelOp(r) // 慢命令取消了，排着的提交接着跑完
	wait("提交完", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 })
	if got := repo.Git("log", "-1", "--format=%s"); got != "一百二十个" {
		t.Errorf("最新提交 %q", got)
	}
}

// 什么都没暂存：按钮写"提交全部 N 个文件"，一下子暂存（含未跟踪的）并提交；只有一个文件时不写"全部"。
func TestCommitAllButton(t *testing.T) {
	repo := testutil.NewRepo(t, "all")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	repo.Write("a.txt", "b\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Unstaged == 1 })
	a.Git().OpenCommit(r)
	uitest.SetCommitMsg(r, "一个文件")
	tt.Frame()
	mustText(t, tt, i18n.Tn("提交 %d 个文件", 1))

	repo.Write("new.txt", "新\n")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读到未跟踪的", func() bool { return uitest.Idle(r)() && uitest.Status(r).Untracked == 1 })
	uitest.SetCommitMsg(r, "全部")
	tt.Frame()
	mustClick(t, tt, i18n.Tf("提交全部 %s 个文件", "2"))
	wait("提交完", func() bool { return uitest.Idle(r)() && uitest.Status(r).Count == 0 })
	if got := repo.Git("show", "--format=%s", "--name-only", "HEAD"); !strings.Contains(got, "全部") || !strings.Contains(got, "a.txt") || !strings.Contains(got, "new.txt") {
		t.Errorf("最新提交 %q", got)
	}
	if uitest.CommitMsg(r) != "" {
		t.Errorf("提交后框里还有 %q", uitest.CommitMsg(r))
	}
}

// 已暂存了几个文件时，按钮和 ⌘↩ 只提交它们，别的改动不带上。
func TestCommitStagedOnly(t *testing.T) {
	repo := testutil.NewRepo(t, "part")
	repo.Write("a.txt", "a\n")
	repo.Write("b.txt", "b\n")
	repo.Commit("初始提交")
	repo.Write("a.txt", "a2\n")
	repo.Write("b.txt", "b2\n")
	repo.Git("add", "a.txt")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 1 })
	uitest.SetCommitMsg(r, "只提交 a")
	tt.Frame()
	mustClick(t, tt, i18n.Tn("提交 %d 个文件", 1))
	wait("提交完", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 && uitest.Status(r).Unstaged == 1 })
	if got := repo.Git("show", "--format=", "--name-only", "HEAD"); got != "a.txt" {
		t.Errorf("提交里的文件 %q", got)
	}
}

// ▾ 里的"提交并推送"：自动推送关着也推，没写信息时灰着带原因。
func TestCommitAndPush(t *testing.T) {
	repo := testutil.NewRepo(t, "push")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo.Git("init", "-q", "--bare", "-b", "main", bare)
	repo.Git("remote", "add", "origin", bare)
	repo.Git("push", "-q", "-u", "origin", "main")
	repo.Write("a.txt", "b\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Unstaged == 1 })
	tt.Frame()

	openCommitMenu(t, tt)
	if !menuDisabled(t, tt, "提交并推送") {
		t.Errorf("没写信息时提交并推送该灰着：%q", shownMenu(t, tt))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()

	a.Git().OpenCommit(r)
	uitest.SetCommitMsg(r, "推上去")
	tt.Frame()
	chooseCommitMenu(t, tt, "提交并推送")
	wait("推送完", func() bool {
		return uitest.Idle(r)() && uitest.Status(r).Count == 0 && repo.Git("rev-parse", "HEAD") == repo.Git("rev-parse", "origin/main")
	})
	if got := repo.Git("log", "-1", "--format=%s", "origin/main"); got != "推上去" {
		t.Errorf("远程最新提交 %q", got)
	}
}

// openCommitMenu 开提交框的 ▾；没写信息时 ▾ 要指针在框上才有。
func openCommitMenu(t *testing.T, tt *uitest.Tester) {
	t.Helper()
	tt.Frame()
	if _, ok := tt.Find("更多提交操作"); !ok {
		for _, s := range []string{i18n.T("提交信息"), commitPlaceholder()} {
			if _, ok := tt.Find(s); ok {
				hoverOn(t, tt, s)
				break
			}
		}
	}
	mustClick(t, tt, "更多提交操作")
	tt.Frame()
}

// menuDisabled 是开着的菜单里 label 这一项灰着。
func menuDisabled(t *testing.T, tt *uitest.Tester, label string) bool {
	t.Helper()
	ms := popMenus(t, tt)
	if len(ms) == 0 {
		t.Fatal("菜单没开")
	}
	for _, it := range ms[len(ms)-1].Items {
		if it.Name == i18n.T(label) {
			return it.Disabled
		}
	}
	t.Fatalf("菜单里没有 %q：%q", label, shownMenu(t, tt))
	return false
}

// chooseCommitMenu 选提交框 ▾ 里的一项。
func chooseCommitMenu(t *testing.T, tt *uitest.Tester, item ...string) {
	t.Helper()
	openCommitMenu(t, tt)
	choose(t, tt, item...)
}

// focusCommitBox 点进提交信息框（光标放在最后）。
func focusCommitBox(t *testing.T, tt *uitest.Tester) {
	t.Helper()
	mustClick(t, tt, "提交信息")
	tt.Key(wui.Cmd, wui.KeyDown)
	tt.Frame()
}

// 提交框是 Git 栏列表里的一行，列表按字母跳到那个名字的行：焦点在框里时字母归框，不能被列表接走（接走了 macOS 就不出字）。
// 焦点在列表上时照样跳。
func TestCommitBoxTakesLetters(t *testing.T) {
	_, rb, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	a.Exec("view.git")
	beta := uitest.Repos(a)[1]
	rb.Write("beta.go", "package beta // 改\n")
	rb.Write("n1.go", "package beta\n")
	a.Repos().RefreshRepo(beta, app.WhyManual)
	wait("状态", func() bool { return uitest.Idle(beta)() && uitest.Status(beta).Count == 2 })
	sel := func() string {
		if i := a.Git().GitSelRow(); i >= 0 {
			return gitRowLabel(a.Git().GitRows()[i])
		}
		return ""
	}

	mustClick(t, tt, "提交 beta 的改动…")
	if !tt.Focused("提交信息") {
		t.Fatalf("点了框没拿到键盘")
	}
	was := sel()
	tt.TypeKeys("N1 beta") // 两个文件名的开头
	if got := uitest.CommitMsg(beta); got != "N1 beta" {
		t.Errorf("打进去的是 %q", got)
	}
	if got := sel(); got != was {
		t.Errorf("打字时列表从 %q 跳到了 %q", was, got)
	}

	mustClickRow(t, tt, "beta.go")
	tt.Advance(2 * time.Second) // 过了这么久，前面敲的字母不算数
	tt.TypeKeys("n")
	if got := sel(); got != "n1.go" || uitest.CommitMsg(beta) != "N1 beta" {
		t.Errorf("列表上按 N 选中 %q，信息 %q", got, uitest.CommitMsg(beta))
	}
}

// countText 是界面上正好是 s 的文字有几处。
func countText(tt *uitest.Tester, s string) int {
	n := 0
	for _, x := range tt.Texts() {
		if x == s {
			n++
		}
	}
	return n
}

// outputTitles 是输出栏里每条命令的标题。
func outputTitles(a *app.App) []string {
	var out []string
	for _, o := range uitest.Output(a) {
		out = append(out, uitest.EntryTitle(o))
	}
	return out
}

// 写着提交信息时别的程序（agent）在改文件：上下的行来了又走、前面的仓库多出一段，提交框还是那一个——字、光标、焦点和
// 没上屏的拼音都在。
func TestCommitBoxSurvivesRows(t *testing.T) {
	ra, rb, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	a.Exec("view.git")
	alpha, beta := uitest.Repos(a)[0], uitest.Repos(a)[1]
	refresh := func() {
		t.Helper()
		for _, r := range uitest.Repos(a) {
			a.Repos().RefreshRepo(r, app.WhyManual)
		}
		wait("状态", uitest.AllLoaded(a))
		tt.Frame()
	}
	ra.Git("stash", "push", "-q", "-u") // alpha 先是干净的，排在前面
	rb.Write("beta.go", "package beta // 改\n")
	refresh()
	a.Git().OpenCommit(beta)
	tt.Frame()
	if !tt.Focused("提交信息") {
		t.Fatalf("开提交框没拿到焦点：%q", tt.Texts())
	}
	tt.Type("修复")
	tt.Compose("deng", 4)
	for i, f := range []string{"1.txt", "2.txt", "3.txt"} {
		ra.Write(f, "a\n")
		rb.Write("0"+f, "b\n")
		if i == 1 {
			rb.Git("add", "-A") // 多一个"已暂存"组，按钮上的字也变
		}
		refresh()
		if !tt.Focused("提交信息") {
			t.Fatalf("第 %d 次刷新丢了焦点", i+1)
		}
	}
	if uitest.Status(alpha).Untracked == 0 {
		t.Fatal("alpha 没读到新文件，这个测试没测到东西")
	}
	tt.Type("登录") // 输入法上屏，换掉没上屏的
	tt.Frame()
	if got := uitest.CommitMsg(beta); got != "修复登录" {
		t.Errorf("提交信息 %q，要 \"修复登录\"", got)
	}
}

// 空着按 Esc 收起提交框、提交完它自己收起来，键盘留在收着的那一行上，回车再展开（以前焦点跟着输入框没了）。
func TestCommitBoxKeepsKeyboard(t *testing.T) {
	repo := testutil.NewRepo(t, "keys")
	repo.Write("a.txt", "a\n")
	repo.Write("b.txt", "b\n")
	repo.Commit("初始提交")
	repo.Write("a.txt", "a2\n")
	repo.Write("b.txt", "b2\n")
	repo.Git("add", "a.txt")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	a.Exec("view.git")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读状态", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 1 })
	idle := "提交 keys 的改动…"
	folded := func() bool { return !app.CommitShown(r) && tt.Focused(idle) }

	a.Git().OpenCommit(r)
	tt.Frame()
	tt.Type("改 a")
	tt.Key(wui.Cmd, wui.KeyEnter)
	wait("提交完", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 0 && uitest.Status(r).Unstaged == 1 })
	wait("提交完键盘在收着的提交框上", folded)
	tt.Key(0, wui.KeyEnter)
	wait("回车再展开", func() bool { return app.CommitShown(r) && tt.Focused("提交信息") })
	tt.Key(0, wui.KeyEscape)
	wait("Esc 收起，键盘在收着的提交框上", folded)
}

// 提交完一处改动都没有了，提交框那一行跟着没了：键盘留在 Git 页的列表上，不会哪也不在。一个仓库、几个仓库，按 ⌘↩、点按钮都一样。
func TestCommitToCleanKeepsKeyboard(t *testing.T) {
	for _, many := range []bool{false, true} {
		for _, click := range []bool{false, true} {
			_, beta, _, ws := testutil.ThreeRepos(t)
			if !many {
				ws = testutil.Workspace(t, beta.Root)
			}
			a, tt, wait := newUI(t, ws, "")
			r := uitest.Repos(a)[0]
			if many {
				r = uitest.Repos(a)[1]
			}
			a.Exec("view.git")
			a.Repos().RefreshRepo(r, app.WhyManual)
			wait("读状态", func() bool { tt.Frame(); return uitest.Idle(r)() && uitest.Status(r).Count == 1 })
			a.Git().OpenCommit(r)
			tt.Frame()
			tt.Type("改 N")
			tt.Frame()
			if click {
				if err := tt.Click(i18n.Tn("提交 %d 个文件", 1)); err != nil {
					t.Fatal(err)
				}
			} else {
				tt.Key(wui.Cmd, wui.KeyEnter)
			}
			wait("提交完", func() bool { tt.Frame(); return uitest.Idle(r)() && uitest.Status(r).Count == 0 })
			wait("键盘在 Git 页的列表上", func() bool { tt.Frame(); return tt.Focused("改动列表") })
		}
	}
}
