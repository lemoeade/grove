package ui

import (
	"os"
	"path/filepath"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 起始页：编辑区什么都没开时出来，列着有改动的文件和最近打开的文件；↑↓ 在行间走（到头停住），⏎ 打开；
// 点一行有改动的文件开它的 Diff，起始页就让给它。
func TestStartPage(t *testing.T) {
	alpha := testutil.NewRepo(t, "alpha")
	alpha.Write("a.txt", "a\n")
	alpha.Write("b.txt", "b\n")
	alpha.Commit("初始提交")
	alpha.Write("a.txt", "a2\n")
	alpha.Write("new.txt", "n\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, alpha.Root), "")
	uitest.SetBottomBar(a, false)
	winOf(a.W).bareStart = false
	uitest.Shared(a).Recent = []string{filepath.Join(alpha.Root, "b.txt")}
	a.Repos().RefreshRepo(uitest.Repos(a)[0], app.WhyManual)
	wait("仓库的状态", uitest.AllLoaded(a))
	tt.Frame()
	for _, s := range []string{"有改动的文件", "最近打开", "打开文件…"} {
		if !tt.HasText(s) {
			t.Fatalf("起始页上没有 %q：%q", s, tt.Texts())
		}
	}
	chs := uitest.Status(uitest.Repos(a)[0]).Changes
	if len(chs) != 2 {
		t.Fatalf("改动 = %v，要两个", chs)
	}
	rows := []string{"alpha/" + chs[0].Path, "alpha/" + chs[1].Path, "alpha/b.txt"}

	if err := tt.Focus("快速打开 ⌘P"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, wui.KeyDown) // 键盘在页上、不在哪一行：到第一行
	tt.Frame()
	focus := func(want int) {
		t.Helper()
		for i, r := range rows {
			if tt.Focused(r) != (i == want) {
				t.Fatalf("焦点应在第 %d 行 %q；%q 是 %v", want+1, rows[want], r, tt.Focused(r))
			}
		}
	}
	focus(0)
	for _, k := range []struct {
		key  wui.Key
		want int
	}{{wui.KeyDown, 1}, {wui.KeyDown, 2}, {wui.KeyDown, 2}, {wui.KeyUp, 1}, {wui.KeyDown, 2}} {
		tt.Key(0, k.key)
		tt.Frame()
		tt.Frame()
		focus(k.want)
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "b.txt" {
		t.Fatalf("⏎ 应打开 b.txt：%+v", d)
	}
	if tt.HasText("最近打开") {
		t.Fatal("开了文件以后起始页应让给编辑器")
	}
}

// 点一行有改动的文件开它的 Diff。
func TestStartPageClickChange(t *testing.T) {
	alpha := testutil.NewRepo(t, "alpha")
	alpha.Write("a.txt", "a\n")
	alpha.Commit("初始提交")
	alpha.Write("a.txt", "a2\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, alpha.Root), "")
	uitest.SetBottomBar(a, false)
	winOf(a.W).bareStart = false
	a.Repos().RefreshRepo(uitest.Repos(a)[0], app.WhyManual)
	wait("仓库的状态", uitest.AllLoaded(a))
	tt.Frame()
	mustClick(t, tt, "alpha/a.txt")
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "a.txt" {
		t.Fatalf("点了应开 a.txt 的 Diff：%+v", d)
	}
	if tt.HasText("有改动的文件") {
		t.Fatal("开了 Diff 以后起始页应让给它")
	}
}

// 三个仓库：有改动的两个（alpha 改了一个、多一个未跟踪的，beta 改了一个）的改动都列出来，干净的 gamma 不列；
// ↓ 一行行走过 alpha 走进 beta，⏎ 开的是 beta 那一项的 Diff，当前仓库跟到 beta（第一原则）。
func TestStartPageThreeRepos(t *testing.T) {
	_, beta, _, ws := testutil.ThreeRepos(t)
	a, tt, wait := newUI(t, ws, "")
	uitest.SetBottomBar(a, false)
	winOf(a.W).bareStart = false
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("三个仓库的状态", uitest.AllLoaded(a))
	tt.Frame()
	if !tt.HasText("有改动的文件") {
		t.Fatalf("起始页上没有改动：%q", tt.Texts())
	}
	rows := []string{"alpha/alpha.txt", "alpha/notes.md", "beta/beta.go"}
	if hasLabel(tt, "gamma/gamma.md") {
		t.Fatal("干净的 gamma 不该列改动")
	}
	if err := tt.Focus("快速打开 ⌘P"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, wui.KeyDown) // 键盘在页上、不在哪一行：到第一行
	tt.Frame()
	for i, want := range rows {
		if i > 0 {
			tt.Key(0, wui.KeyDown)
			tt.Frame()
			tt.Frame()
		}
		for _, r := range rows {
			if tt.Focused(r) != (r == want) {
				t.Fatalf("第 %d 步焦点应在 %q；%q 是 %v（texts=%q）", i+1, want, r, tt.Focused(r), tt.Texts())
			}
		}
	}
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.DocRoot(d) != beta.Root || uitest.Rel(d) != "beta.go" {
		t.Fatalf("⏎ 应开 beta.go 的 Diff：%+v", d)
	}
	if cur := a.Ws.Current(); cur == nil || uitest.RepoRoot(cur) != beta.Root {
		t.Errorf("开了 beta 的改动，当前仓库应跟到 beta：%+v", cur)
	}
}

// 刷新以后还在的行留着键盘：键盘在的那个文件从"改了"变成"删了"、"还有 n 个…"的数变了，都还是那一行。
func TestStartPageKeepsFocus(t *testing.T) {
	alpha := testutil.NewRepo(t, "alpha")
	alpha.Write("a.txt", "a\n")
	alpha.Commit("初始提交")
	alpha.Write("a.txt", "a2\n")
	for _, name := range []string{"n1", "n2", "n3", "n4", "n5"} {
		alpha.Write(name, "n\n")
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, alpha.Root), "")
	winOf(a.W).bareStart = false
	r := uitest.Repos(a)[0]
	refresh := func(changes int) {
		t.Helper()
		a.Repos().RefreshRepo(r, app.WhyManual)
		wait("仓库的状态", func() bool { return len(uitest.Status(r).Changes) == changes })
		tt.Frame()
		tt.Frame()
	}
	refresh(6)
	if err := tt.Focus("alpha/a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(alpha.Root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	alpha.Write("n6", "n\n")
	refresh(7)
	if !tt.Focused("alpha/a.txt") {
		t.Error("a.txt 删了，它那一行还在，键盘应留在上面")
	}
	if err := tt.Focus("还有 2 个…"); err != nil {
		t.Fatal(err)
	}
	alpha.Write("n7", "n\n")
	refresh(8)
	if !tt.Focused("还有 3 个…") {
		t.Error(`又多了一个改动，键盘应留在"还有 n 个…"上`)
	}
}

// TestScreenshotStartPage 是 start-page.png / start-page-dark.png（WORKBENCH_SHOT=目录 时才跑）：两个仓库都有改动，
// 最近打开过三个文件，api-server 有一个有改动的工作树；编辑区没开文件，画的是起始页。
func TestScreenshotStartPage(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	shotAuthor(t)
	api := testutil.NewRepo(t, "api-server")
	api.Write("go.mod", "module example.com/api\n\ngo 1.25\n")
	api.Write("main.go", "package main\n\nfunc main() {}\n")
	api.Write("handlers/user.go", "package handlers\n")
	api.Write("handlers/order.go", "package handlers\n")
	api.Commit("Scaffold the API server")
	wt := filepath.Join(filepath.Dir(api.Root), "api-server-search")
	api.Git("worktree", "add", "-q", "-b", "wt/search", wt)
	api.In(wt).Write("search/index.go", "package search\n")
	api.Write("handlers/order.go", "package handlers\n\n// ListOrders returns all orders.\n")
	api.Write("handlers/user.go", "package handlers\n\n// ListUsers returns all users.\n")
	api.Write("store/cache.go", "package store\n")
	web := testutil.NewRepo(t, "web-client")
	web.Write("package.json", "{}\n")
	web.Write("src/App.tsx", "export {}\n")
	web.Commit("Scaffold the web client")
	web.Write("src/App.tsx", "export default function App() {}\n")

	a, tt, wait := newUI(t, testutil.Workspace(t, api.Root, web.Root), termState(t, false))
	shotEnglish(t, a, tt)
	winOf(a.W).bareStart = false
	showGroups(a)
	tt.SetScale(2)
	tt.SetTitleBar(shotBar)
	a.Ed().ShowSidebar(workspace.ModeGit)
	uitest.Shared(a).Recent = []string{filepath.Join(api.Root, "main.go"), filepath.Join(web.Root, "package.json"), filepath.Join(api.Root, "go.mod")}
	for _, r := range uitest.Repos(a) {
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("两个仓库的状态和工作树", func() bool { return uitest.AllLoaded(a)() && len(uitest.Worktrees(uitest.Repos(a)[0])) >= 1 })
	a.Git().ToggleWorktrees(uitest.Repos(a)[0])
	wait("工作树的状态", func() bool {
		return uitest.WorktreeInfo(uitest.Repos(a)[0]) != nil && !uitest.WorktreesLoading(uitest.Repos(a)[0])
	})
	writeShot(t, tt, dir, "start-page.png")
	tt.SetDark(true)
	writeShot(t, tt, dir, "start-page-dark.png")
}
