package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/tasks"
	"github.com/lemoeade/grove/internal/termd"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 面板 "!"：读完状态后列所有仓库的任务（"仓库 · 命令"，右边是哪个文件），空查询下面一行说找哪些；
// 跑过的（TaskHistory）排最前、标最近跑过，记进 state.json；改了 Makefile 重读状态后跟着变；没有任务的工作区说没认出。
func TestTaskPalette(t *testing.T) {
	alpha, beta := testutil.NewRepo(t, "alpha"), testutil.NewRepo(t, "beta")
	alpha.Write("package.json", `{"scripts":{"dev":"vite","build":"vite build"}}`)
	alpha.Write("pnpm-lock.yaml", "")
	beta.Write("Makefile", ".PHONY: all\nall:\n\techo all\ncheck: all\n")
	beta.Write("go.mod", "module beta\n")
	ws := testutil.Workspace(t, alpha.Root, beta.Root)
	state := t.TempDir()
	a, wait := newTestAppIn(t, ws, state)
	for _, r := range a.Ws.Repos {
		a.Repos().RefreshRepo(r, WhyManual)
	}
	for _, r := range a.Ws.Repos {
		wait("读完状态", idle(r))
	}
	texts := func() []string {
		var out []string
		for _, it := range a.Ws.Palette.Items {
			out = append(out, it.Text+" | "+it.Detail)
		}
		return out
	}
	a.Palette().OpenPalette("!")
	a.Palette().UpdatePalette()
	want := []string{
		"alpha · pnpm run dev | package.json", "alpha · pnpm run build | package.json",
		"beta · make all | Makefile", "beta · make check | Makefile",
		"beta · go build ./... | go.mod", "beta · go test ./... | go.mod", "beta · go vet ./... | go.mod",
	}
	if got := texts(); !slices.Equal(got, want) || a.Ws.Palette.Note != "找 package.json 的 scripts、Makefile / justfile 的目标、cargo / go 的常用命令" {
		t.Fatalf("! 列表：%q，提示 %q", got, a.Ws.Palette.Note)
	}

	// 模糊匹配：命令里的字
	a.Ws.Palette.Text = "!gotest"
	a.Palette().UpdatePalette()
	if got := texts(); len(got) == 0 || got[0] != "beta · go test ./... | go.mod" {
		t.Fatalf("!gotest：%q", got)
	}
	a.Ws.Palette.Text = "!zzzz"
	a.Palette().UpdatePalette()
	if len(a.Ws.Palette.Items) != 0 || a.Ws.Palette.Note != "没有匹配的任务" {
		t.Fatalf("没匹配：%q %q", texts(), a.Ws.Palette.Note)
	}

	// 跑过的靠前（不真跑：只记历史），最近的在最前；存进 state.json
	a.Term().noteTask(a.Ws.Repos[1], a.Ws.Repos[1].Tasks[1]) // make check
	a.Term().noteTask(a.Ws.Repos[0], a.Ws.Repos[0].Tasks[1]) // pnpm run build
	a.Flush()
	a.Ws.Palette.Text = "!"
	a.Palette().UpdatePalette()
	if got := texts(); len(got) != 7 || got[0] != "alpha · pnpm run build | package.json" || got[1] != "beta · make check | Makefile" ||
		!a.Ws.Palette.Items[0].Recent || a.Ws.Palette.Items[2].Recent {
		t.Fatalf("跑过的应靠前：%q", got)
	}
	a.Ws.Palette.Text = "!make"
	a.Palette().UpdatePalette()
	if got := texts(); len(got) < 2 || got[0] != "beta · make check | Makefile" {
		t.Fatalf("!make 跑过的靠前：%q", got)
	}
	st, _ := loadState(state)
	if len(st.TaskHistory) != 2 || st.TaskHistory[0] != (workspace.TaskRun{Repo: a.Ws.Repos[0].Root, Cmd: "pnpm run build"}) {
		t.Fatalf("state.json 里的任务历史：%+v", st.TaskHistory)
	}

	// 改了 Makefile：重读状态后列表跟着变（Stamp 变了才重扫）
	later := time.Now().Add(time.Minute)
	beta.Write("Makefile", "lint:\n")
	os.Chtimes(filepath.Join(beta.Root, "Makefile"), later, later)
	a.Repos().RefreshRepo(a.Ws.Repos[1], WhyManual)
	wait("重读", idle(a.Ws.Repos[1]))
	a.Ws.Palette.Text = "!make"
	a.Palette().UpdatePalette()
	if got := texts(); len(got) != 1 || got[0] != "beta · make lint | Makefile" {
		t.Fatalf("改了 Makefile：%q", got)
	}
	if got := a.Term().TasksOf(a.Ws.Repos[1], "Makefile"); len(got) != 1 || got[0].Cmd != "make lint" || a.Term().TasksOf(a.Ws.Repos[1], "sub/Makefile") != nil {
		t.Fatalf("文件树右键的任务：%+v", got)
	}
	a.Palette().ClosePalette()

	// 没有任务的工作区
	_, ws2 := testutil.TempRepo(t)
	b, wait2 := newTestApp(t, ws2)
	b.Repos().RefreshRepo(b.Ws.Repos[0], WhyManual)
	wait2("读完状态", idle(b.Ws.Repos[0]))
	b.Palette().OpenPalette("!")
	b.Palette().UpdatePalette()
	if len(b.Ws.Palette.Items) != 0 || b.Ws.Palette.Note != "这些仓库里没认出任务 · 找 package.json 的 scripts、Makefile / justfile 的目标、cargo / go 的常用命令" {
		t.Fatalf("没有任务：%d 项，%q", len(b.Ws.Palette.Items), b.Ws.Palette.Note)
	}
}

// 任务复用叫任务名的空闲终端标签前要看 shell 还在不在仓库根：cd 到别处（仓库外、仓库里的子目录）的不用，新开一个
// （任务说好在仓库根跑，敲在别的目录里跑的就是别的项目的脚本）。不起 shell：假终端报 OSC 7 的目录。
func TestTaskTermNeedsRepoRoot(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true}
	r := a.Ws.Repos[0]
	tm := a.Term()
	sub := filepath.Join(root, "pkg")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	named := func() (n int) {
		for _, tab := range TermsOf(r).Tabs {
			if tab.Name == "test" {
				n++
			}
		}
		return n
	}
	moveTo := func(p *TermPane, dir string) {
		p.Term.Feed([]byte("\x1b]7;file://localhost" + dir + "\x07"))
		wait("shell 报了目录", func() bool { return p.shellDir() == dir })
	}

	tm.selectIdleTerm(r, "test")
	first := tm.CurTermTab(r)
	if first.Name != "test" || named() != 1 {
		t.Fatalf("没开出任务的终端标签：%q，%d 个", first.Name, named())
	}
	p := first.Current()
	fakeTerm(t, a, r, p, 900031)
	TermsOf(r).Sel = 0
	tm.selectIdleTerm(r, "test")
	if tm.CurTermTab(r) != first || named() != 1 {
		t.Fatalf("在仓库根空闲着的该接着用：%d 个", named())
	}

	for _, dir := range []string{t.TempDir(), sub} {
		moveTo(p, dir)
		n := named()
		tm.selectIdleTerm(r, "test")
		cur := tm.CurTermTab(r)
		if cur == first || cur.Name != "test" || named() != n+1 {
			t.Fatalf("shell 在 %s：用了原来的终端（%v），%d 个", dir, cur == first, named())
		}
		if d := cur.Current().workDir(); d != "" {
			t.Fatalf("新开的不在仓库根：%q", d)
		}
		tm.closeTab(r, cur)
	}

	moveTo(p, root) // 回到仓库根：又能用
	tm.selectIdleTerm(r, "test")
	if tm.CurTermTab(r) != first || named() != 1 {
		t.Fatalf("回到仓库根之后没用原来的：%d 个", named())
	}
}

// 任务只用确实空着的终端。会话开在终端后台进程里、这边没接着的（重开后还没显示过，或者连接断了），里面可能还在跑东西：
// 没接过的先接上再看，断了的不去动它（重新启动会把那个 shell 关掉），另开一个。
func TestTaskLeavesBackgroundShells(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	inProcTermd(t, a)
	r := a.Ws.Repos[0]
	tm := a.Term()
	task := tasks.Task{Name: "dev", Cmd: "echo dev-$((6*7))"}
	run := func() *TermPane {
		t.Helper()
		tm.RunTask(r, task)
		var p *TermPane
		wait("任务跑了", func() bool {
			p = tm.CurTermTab(r).Current()
			return p.Daemon() && !p.Exited && strings.Contains(p.Term.Text(), "dev-42")
		})
		return p
	}
	alive := func(sid string) bool {
		infos, err := termd.List(termd.SockPath(stateDir))
		return err == nil && slices.ContainsFunc(infos, func(in termd.Info) bool { return in.Sid == sid })
	}
	// leave 换成关了窗口再开、还没显示过的样子：记着同一个会话的新的一格。拿原来那一格清空了接着用的话，旧连接晚到的
	// “会话没了”会算在新接上的头上。
	leave := func(p *TermPane) *TermPane {
		closePane(a.W.Proc, p, false)
		back := &TermPane{ID: p.ID, Sid: p.Sid}
		tab := tm.CurTermTab(r)
		tab.Root, tab.Active = &TermNode{Leaf: back}, back
		return back
	}

	first := run()
	sid := first.Sid
	wait("跑完了", func() bool { return first.Job() == "" })
	first = leave(first)
	if p := run(); p != first || p.Sid != sid {
		t.Errorf("空着的那个该接上接着用：%v %q（原来 %q）", p == first, p.Sid, sid)
	}

	first.Term.Send([]byte("sleep 60\r"))
	wait("sleep 在跑", func() bool { return first.Job() == "sleep" })
	first = leave(first)
	second := run()
	if second == first {
		t.Error("敲进了还在跑 sleep 的终端")
	}
	if tm.CurTermTab(r).Name != "dev" {
		t.Errorf("新开的叫 %q", tm.CurTermTab(r).Name)
	}

	second.conn.Close()
	wait("连接断了", func() bool { return second.lost != "" })
	sid = second.Sid
	if third := run(); third == second {
		t.Error("断了的那个被重新启动了")
	}
	time.Sleep(200 * time.Millisecond) // 关会话是后台做的
	if !alive(sid) {
		t.Error("断了的那个 shell 被关掉了")
	}
}

// tasks.go / treedrag.go / datadrop.go：fish shell 对 \' 和 % 的安全引用。
func TestFishQuoting(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("package.json", `{"scripts":{"evil\\'cmd":"echo 1","%self":"echo 2"}}`)
	ts, err := tasks.Scan(alpha.Root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(ts) != 2 {
		t.Fatalf("应认出 2 个脚本，实际 %d：%+v", len(ts), ts)
	}

	// fish 引号：\' 转义成 \\\'，% 开头必须加引号
	gotFish0 := taskCommand(ts[0], "/opt/homebrew/bin/fish")
	if !strings.Contains(gotFish0, `\\\'`) {
		t.Fatalf("fish taskCommand 未转义 \\'：%q", gotFish0)
	}
	gotFish1 := taskCommand(ts[1], "/opt/homebrew/bin/fish")
	if gotFish1 != "npm run '%self'" {
		t.Fatalf("fish taskCommand 未引用 %%self：%q", gotFish1)
	}
	// POSIX 引号照旧
	gotPosix0 := taskCommand(ts[0], "/bin/zsh")
	if !strings.Contains(gotPosix0, `'\''`) {
		t.Fatalf("posix taskCommand 引号不对：%q", gotPosix0)
	}
	// Args 为空时回退 t.Cmd
	if got := taskCommand(tasks.Task{Cmd: "make all"}, "/opt/homebrew/bin/fish"); got != "make all" {
		t.Fatalf("无 Args 回退不对：%q", got)
	}

	// paneShell 同时支持默认 Settings.Shell 与终端配置 Profile
	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	a.W.Shared.Settings.Shell = "/bin/zsh"
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fishy", Shell: "/opt/homebrew/bin/fish"}}
	if sh := a.Term().paneShell(&TermPane{}); sh != "/bin/zsh" {
		t.Fatalf("默认 shell = %q", sh)
	}
	if sh := a.Term().paneShell(&TermPane{Profile: "fishy"}); sh != "/opt/homebrew/bin/fish" {
		t.Fatalf("profile shell = %q", sh)
	}

	// treedrag ShellTextFor 与 datadrop ShellFiles 对 fish 的转义
	r := &Repo{Root: `/w/dir`}
	drag := TreeDrag{Rows: []TreeRow{
		{Repo: r, Row: files.Row{Path: `a\'b`}},
		{Repo: r, Row: files.Row{Path: `%job`}},
	}}
	if got := drag.ShellTextFor("/opt/homebrew/bin/fish"); !strings.Contains(got, `\\\'`) {
		t.Fatalf("TreeDrag.ShellTextFor(fish) = %q", got)
	}
	data := ShellFiles("/opt/homebrew/bin/fish", []string{`/tmp/a\'b`, `%self`})
	if b, err := data.Read(transfer.Text); err != nil || !strings.Contains(string(b), `\\\'`) || !strings.Contains(string(b), `'%self'`) {
		t.Fatalf("ShellFiles(fish) = %q err=%v", b, err)
	}
}

// $SHELL 和设置里都没有时，终端和格式化命令用系统里有的那个 shell。
func TestShellFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上不看 $SHELL")
	}
	a := Blank()
	t.Setenv("SHELL", "")
	a.W.Shared.Settings.Shell = ""
	sh1 := a.Term().paneShell(&TermPane{})
	sh2 := a.LSP().Shell()
	if sh1 == "" || sh1 != sh2 {
		t.Fatalf("paneShell=%q shell=%q 应一致且非空", sh1, sh2)
	}
	if _, err := os.Stat(sh1); err != nil {
		t.Fatalf("回退 shell %q 不存在：%v", sh1, err)
	}
}
