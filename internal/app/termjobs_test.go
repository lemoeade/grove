package app

import (
	"os/exec"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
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
	a.Ws.Term.pidWait = []*TermPane{dead, p1, p2}
	if !tm.claimPids([]int{gone.Process.Pid, live1, live2}) {
		t.Fatalf("还有格在等：%d", len(a.Ws.Term.pidWait))
	}
	if dead.pid != 0 || p1.pid != live1 || p2.pid != live2 {
		t.Errorf("认领错位：dead %d p1 %d（要 %d）p2 %d（要 %d）", dead.pid, p1.pid, live1, p2.pid, live2)
	}
}
