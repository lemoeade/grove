package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 起始页：编辑区什么都没开时出来，从上到下是打开 / 搜索 / 新建这几个命令、最近打开的文件、有改动的文件；↑↓ 在行间走
// （到头停住），⏎ 打开；点命令就执行，点一行有改动的文件开它的 Diff，起始页就让给它。只有一个仓库时不写仓库标题。
// recentTexts 是起始页"最近打开"那一块里写的字。
func recentTexts(tt *uitest.Tester) []string {
	texts := tt.Texts()
	i, j := slices.Index(texts, "最近打开"), slices.Index(texts, "有改动的文件")
	if i < 0 || j < i {
		return nil
	}
	return texts[i+1 : j]
}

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
	for _, s := range []string{"开始", "最近打开", "有改动的文件"} {
		if !tt.HasText(s) {
			t.Fatalf("起始页上没有 %q：%q", s, tt.Texts())
		}
	}
	if texts := tt.Texts(); slices.Index(texts, "开始") > slices.Index(texts, "最近打开") || slices.Index(texts, "最近打开") > slices.Index(texts, "有改动的文件") {
		t.Fatalf("三块的顺序：%q", texts)
	}
	if got := recentTexts(tt); slices.Contains(got, "alpha") {
		t.Errorf("只有一个仓库，最近的文件后面不写它的名字：%q", got)
	}
	chs := uitest.Status(uitest.Repos(a)[0]).Changes
	if len(chs) != 2 {
		t.Fatalf("改动 = %v，要两个", chs)
	}
	rows := []string{"打开文件夹…", "底栏（终端 / 输出）", "b.txt", chs[0].Path, chs[1].Path}

	if err := tt.Focus("快速打开…"); err != nil {
		t.Fatal(err)
	}
	for range 4 { // 快速打开、搜索、新建文件、打开文件、打开文件夹
		tt.Key(0, wui.KeyDown)
		tt.Frame()
	}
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
	}{{wui.KeyDown, 1}, {wui.KeyDown, 2}, {wui.KeyDown, 3}, {wui.KeyDown, 4}, {wui.KeyDown, 4}, {wui.KeyUp, 3}, {wui.KeyUp, 2}} {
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

	a.Exec("file.closeAll")
	tt.Frame()
	mustClick(t, tt, "a.txt")
	tt.Frame()
	if d := a.Ed().CurrentDoc(); d == nil || uitest.Rel(d) != "a.txt" || uitest.Kind(d) != docs.Diff {
		t.Fatalf("点了应开 a.txt 的 Diff：%+v", d)
	}
	if tt.HasText("有改动的文件") {
		t.Fatal("开了 Diff 以后起始页应让给它")
	}

	a.Exec("file.closeAll")
	tt.Frame()
	mustClick(t, tt, "底栏（终端 / 输出）") // 点命令就执行；底栏开着时不列它（那时点它是关掉）
	if !uitest.BottomBar(a) || hasLabel(tt, "底栏（终端 / 输出）") {
		t.Fatalf("点了应打开底栏、不再列它：%v %q", uitest.BottomBar(a), tt.Texts())
	}
}

// 第一次打开（没有 state.json）：侧栏的文件树和编辑器，历史、终端都收着；⌥⌘B、⌘J 打开，存下来，下次照旧开着。
func TestFirstLaunchLayout(t *testing.T) {
	repo := testutil.NewRepo(t, "solo")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始提交")
	ws, stateDir := testutil.Workspace(t, repo.Root), t.TempDir()
	open := func() (*app.App, *uitest.Tester) {
		dr := uitest.Start(t, ws, stateDir, func(a *app.App) func() { return View(a) })
		dr.T.Frame()
		return dr.A, dr.T
	}
	a, tt := open()
	if !shows(tt, "筛选文件") || shows(tt, "调整右栏宽度") || shows(tt, "调整底栏高度") || !tt.HasText("开始") {
		t.Fatalf("第一次打开该只有文件树和编辑区：%q", tt.Texts())
	}
	tt.Key(wui.Alt|wui.Cmd, wui.KeyB)
	tt.Frame()
	if !shows(tt, "调整右栏宽度") {
		t.Fatal("⌥⌘B 该打开历史")
	}
	uitest.SetBottomBar(a, true)
	a.MarkDirty()
	a.Close()
	if a, tt = open(); !uitest.RightBar(a) || !uitest.BottomBar(a) || !shows(tt, "调整右栏宽度") {
		t.Fatalf("存过的布局该照旧：右栏 %v 底栏 %v", uitest.RightBar(a), uitest.BottomBar(a))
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
	if err := tt.Focus("底栏（终端 / 输出）"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, wui.KeyDown) // 没有最近的文件：命令下面就是改动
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
	uitest.Shared(a).Recent = []string{filepath.Join(beta.Root, "beta.go")}
	a.Exec("file.closeAll")
	tt.Frame()
	if got := recentTexts(tt); !slices.Contains(got, "beta") {
		t.Errorf("有几个仓库时，最近的文件后面写着是哪个仓库的：%q", got)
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
	if err := tt.Focus("a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(alpha.Root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	alpha.Write("n6", "n\n")
	refresh(7)
	if !tt.Focused("a.txt") {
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
// 最近打开过三个文件；编辑区没开文件，画的是起始页。侧栏是文件树，别的面板照第一次打开时的样子收着。
func TestScreenshotStartPage(t *testing.T) {
	dir := shotDir(t)
	shotAuthor(t)
	api := testutil.NewRepo(t, "api-server")
	api.Write("go.mod", "module example.com/api\n\ngo 1.25\n")
	api.Write("main.go", "package main\n\nfunc main() {}\n")
	api.Write("handlers/user.go", "package handlers\n")
	api.Write("handlers/order.go", "package handlers\n")
	api.Commit("Scaffold the API server")
	api.Write("handlers/order.go", "package handlers\n\n// ListOrders returns all orders.\n")
	api.Write("handlers/user.go", "package handlers\n\n// ListUsers returns all users.\n")
	api.Write("store/cache.go", "package store\n")
	web := testutil.NewRepo(t, "web-client")
	web.Write("package.json", "{}\n")
	web.Write("src/App.tsx", "export {}\n")
	web.Commit("Scaffold the web client")
	web.Write("src/App.tsx", "export default function App() {}\n")

	a, tt, wait := newUI(t, testutil.Workspace(t, api.Root, web.Root), termState(t, false))
	uitest.SetRightBar(a, false)
	shotEnglish(t, a, tt)
	winOf(a.W).bareStart = false
	tt.SetScale(2)
	tt.SetTitleBar(shotBar)
	uitest.Shared(a).Recent = []string{filepath.Join(api.Root, "main.go"), filepath.Join(web.Root, "package.json"), filepath.Join(api.Root, "go.mod")}
	for _, r := range uitest.Repos(a) {
		a.Tree().EnsureFiles(r)
		a.Repos().RefreshRepo(r, app.WhyManual)
	}
	wait("两个仓库的状态和文件", func() bool { return uitest.AllLoaded(a)() && tt.HasText("go.mod") && tt.HasText("package.json") })
	writeShot(t, tt, dir, "start-page.png")
	tt.SetDark(true)
	writeShot(t, tt, dir, "start-page-dark.png")
}
