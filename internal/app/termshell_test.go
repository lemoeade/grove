package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 一起开的几格（还原分屏、两个窗口同时开）各有各的 shell：每一格认出来的进程号是它自己的 shell 说的那个，cd 到哪里、
// 在跑什么也是自己的。以前按先后分，两格里就有三成是反的：名字、图标、关之前的提问都说成别的格的。
func TestPanesOwnShells(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	open := func() (*App, func(string, func() bool)) {
		a, wait := newTestApp(t, ws)
		a.W.Shared.Settings.Shell, a.W.Shared.Settings.TermDaemon = "/bin/sh", false
		a.Ws.Term.agents = &agentPoller{quit: true}
		t.Cleanup(a.Close)
		return a, wait
	}
	a, waitA := open()
	b, waitB := open()
	apps, waits := []*App{a, b}, []func(string, func() bool){waitA, waitB} // 各转各的主线程
	var panes []*TermPane
	var dirs []string
	for i := range 4 {
		x := apps[i%2]
		r := x.Ws.Repos[0]
		x.Term().NewTerminal(r, "")
		_, _, p := x.Term().ActivePane()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		p.Dir = dir
		x.Term().StartPane(r, p)
		if i > 0 && (p.Term != nil || !p.pending()) {
			t.Fatalf("前一格的 shell 还没认出来，第 %d 格就起了", i)
		}
		panes, dirs = append(panes, p), append(dirs, dir)
	}
	for i, p := range panes {
		waits[i%2](fmt.Sprintf("第 %d 格起来", i), func() bool { return p.Term != nil && p.shell.PID() != 0 })
		p.Term.Send([]byte("cd sub; echo pid=$$.; sleep 60\r"))
	}
	for i, p := range panes {
		waits[i%2](fmt.Sprintf("第 %d 格在跑 sleep", i), func() bool { return p.Job() == "sleep" })
		if want := fmt.Sprintf("pid=%d.", p.shell.PID()); !strings.Contains(p.Term.Text(), want) {
			t.Errorf("第 %d 格认成了 %s：\n%s", i, want, p.Term.Text())
		}
		if got := p.workDir(); got != filepath.Join(dirs[i], "sub") {
			t.Errorf("第 %d 格在 %q，该在 %s 的 sub", i, got, dirs[i])
		}
	}

	// 退出了还记得最后在哪里；重新启动从原来的目录起
	p := panes[0]
	p.Term.Close()
	waitA("退出", func() bool { return p.Exited })
	if got := p.workDir(); got != filepath.Join(dirs[0], "sub") {
		t.Errorf("退出之后说在 %q", got)
	}
}

// 前一个终端还没起来就关掉的，不挡着后面的；等着起的那一格关掉了，轮到它时不起。
func TestPaneClosedWhileWaiting(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	a.W.Shared.Settings.Shell, a.W.Shared.Settings.TermDaemon = "/bin/sh", false
	a.Ws.Term.agents = &agentPoller{quit: true}
	t.Cleanup(a.Close)
	r, tm := a.Ws.Repos[0], a.Term()
	var tabs []*TermTab
	for range 3 {
		tm.NewTerminal(r, "")
		_, tab, p := tm.ActivePane()
		tm.StartPane(r, p)
		tabs = append(tabs, tab)
	}
	first, second, third := tabs[0].Current(), tabs[1].Current(), tabs[2].Current()
	typed := false
	third.ready = append(third.ready, func() { typed = third.Term != nil })
	tm.closeTab(r, tabs[0])
	tm.closeTab(r, tabs[1])
	wait("第三格起来", func() bool { return third.shell.PID() != 0 })
	if first.Term != nil || second.Term != nil || second.shell != nil {
		t.Error("关掉的格又起来了")
	}
	if !typed {
		t.Error("等终端建好的事没做")
	}
}
