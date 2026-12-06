package app

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/lemoeade/grove/internal/testutil"
)

// TestClaimPidsSkipsExited：认领到之前就退出的格要出队，不能把下一个格的 shell 认走；
// 读完子进程表之后才退出的进程也不分给谁。
func TestClaimPidsSkipsExited(t *testing.T) {
	a, _ := newTestApp(t, t.TempDir())
	tm := a.Term()
	start := func() int {
		c := exec.Command("sleep", "30")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill(); c.Wait() })
		return c.Process.Pid
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	live1, live2 := start(), start()

	dead := &TermPane{Term: new(terminal.Terminal), Exited: true} // shell 一启动就退了
	p1 := &TermPane{Term: new(terminal.Terminal)}
	p2 := &TermPane{Term: new(terminal.Terminal)}
	for _, p := range []*TermPane{dead, p1, p2} {
		tm.queuePid(p)
	}
	if !tm.claimPids([]int{gone.Process.Pid, live1, live2}) {
		t.Fatalf("还有格在等：%d", waiting(a))
	}
	if dead.pid != 0 || p1.pid != live1 || p2.pid != live2 {
		t.Errorf("认领错位：dead %d p1 %d（要 %d）p2 %d（要 %d）", dead.pid, p1.pid, live1, p2.pid, live2)
	}
}

// waiting 是共用的队里还有几格在等认领进程号。
func waiting(a *App) int {
	cl := &a.W.Proc.shared.claim
	cl.Lock()
	defer cl.Unlock()
	return len(cl.wait)
}

func sleeper(t *testing.T) int {
	t.Helper()
	c := exec.Command("sleep", "30")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	return c.Process.Pid
}

// 两个窗口同时有格在等认领：shell 都是这个进程的子进程，按启动先后排在一个队里分，先轮询到的窗口
// 不能把另一个窗口的 shell 认走（以前各排各的队：窗口甲把乙的 shell 当成自己第二格的）。
// 关掉了的、终端已经结束了的格（退出的回调还没回来）不占位。
func TestClaimPidsAcrossWindows(t *testing.T) {
	a, _ := newTestApp(t, t.TempDir())
	b, _ := newTestApp(t, t.TempDir())
	if a.W.Proc.shared != b.W.Proc.shared {
		t.Skip("两个 App 不共用进程状态")
	}
	k1, k2, k3 := sleeper(t), sleeper(t), sleeper(t)
	a1 := &TermPane{Term: new(terminal.Terminal)}
	b1 := &TermPane{Term: new(terminal.Terminal)}
	a2 := &TermPane{Term: new(terminal.Terminal)}
	closed := &TermPane{Term: new(terminal.Terminal)}
	a.Term().queuePid(a1)
	b.Term().queuePid(closed)
	b.Term().queuePid(b1)
	a.Term().queuePid(a2)
	closed.Term = nil // 认领到之前关了
	if !a.Term().claimPids([]int{k1, k2, k3}) {
		t.Fatalf("还有格在等：%d", waiting(a))
	}
	if a1.pid != k1 || b1.pid != k2 || a2.pid != k3 || closed.pid != 0 {
		t.Errorf("认领错位：甲 %d %d，乙 %d（要 %d %d，%d）", a1.pid, a2.pid, b1.pid, k1, k3, k2)
	}
	if !b.Term().claimPids([]int{k1, k2, k3}) || b1.pid != k2 {
		t.Errorf("乙再轮询一次：%d", b1.pid)
	}
}

// 关窗口、换工作区前在主线程上读 shell 的目录（NoteTermDirs）：所有没报目录的格一次 lsof 读完，不是一格一次
// （终端多了关窗口就卡）。procCwds 一次读几个进程，没了的进程不耽误别的。
func TestNoteTermDirsOneLsof(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	a.Ws.Term.agents = &agentPoller{quit: true}
	r := a.Ws.Repos[0]
	tm := a.Term()
	var panes []*TermPane
	for i := range 3 {
		if i > 0 {
			tm.NewTerminal(r, "")
		}
		_, _, p := tm.ActivePane()
		fakeTerm(t, a, r, p, 900041+i)
		panes = append(panes, p)
	}
	calls := 0
	a.W.Host.cwds = func(pids []int) map[int]string {
		calls++
		dirs := map[int]string{}
		for _, pid := range pids {
			dirs[pid] = fmt.Sprintf("/dir/%d", pid)
		}
		return dirs
	}
	tm.NoteTermDirs()
	if calls != 1 {
		t.Errorf("读了 %d 次目录，该是一次", calls)
	}
	for i, p := range panes {
		if want := fmt.Sprintf("/dir/%d", 900041+i); p.cwd != want {
			t.Errorf("第 %d 格记的是 %q，该是 %q", i, p.cwd, want)
		}
	}

	// 真的 lsof：两个活着的进程（在不同的目录）和一个没了的
	start := func(dir string) int {
		c := exec.Command("sleep", "30")
		c.Dir = dir
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill(); c.Wait() })
		return c.Process.Pid
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	d1, d2 := t.TempDir(), t.TempDir()
	p1, p2 := start(d1), start(d2)
	dirs := procCwds([]int{p1, gone.Process.Pid, p2})
	for pid, want := range map[int]string{p1: d1, p2: d2} {
		if real, _ := filepath.EvalSymlinks(want); dirs[pid] != real && dirs[pid] != want {
			t.Errorf("进程 %d 的目录是 %q，该是 %q", pid, dirs[pid], want)
		}
	}
	if d, ok := dirs[gone.Process.Pid]; ok {
		t.Errorf("没了的进程也有目录 %q", d)
	}
	if procCwd(p1) != dirs[p1] {
		t.Errorf("procCwd 和 procCwds 不一样：%q", procCwd(p1))
	}
}

// TestJobNameWindowsExe 验证 Windows 可执行文件后缀 .exe 与解释器脚本名统一归一化。
func TestJobNameWindowsExe(t *testing.T) {
	cases := []struct {
		comm string
		args []string
		want string
	}{
		{"claude.exe", nil, "claude"},
		{"CODEX.EXE", nil, "CODEX"},
		{"node.exe", []string{`C:\Program Files\nodejs\node.exe`, `C:\Users\u\codex.js`}, "codex"},
		{"python.exe", []string{"python.exe", "-u", `C:\tools\aider.py`}, "aider"},
		{"", []string{`C:\bin\gemini.exe`}, "gemini"},
	}
	for _, tc := range cases {
		if got := jobName(tc.comm, tc.args); got != tc.want {
			t.Errorf("jobName(%q, %v) = %q，期望 %q", tc.comm, tc.args, got, tc.want)
		}
	}
}
