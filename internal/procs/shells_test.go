//go:build unix

package procs

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"github.com/lemoeade/grove/internal/testutil"
)

var newGroup = &syscall.SysProcAttr{Setpgid: true}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(testutil.Budget(10 * time.Second)); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("等不到：%s", what)
		}
	}
}

// newTerm 等 q 能起下一个了，建一个跑 script 的终端加进去；和窗口里一样，尺寸定了（Resize）它才起进程。
func newTerm(t *testing.T, q *Shells, script string) (*terminal.Terminal, *Shell) {
	t.Helper()
	until(t, "能起下一个", q.Ready)
	tm, err := terminal.New(terminal.Options{Command: []string{"/bin/sh", "-c", script}, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tm.Close(); <-tm.Done() })
	return tm, q.Add("/bin/sh", tm.Done())
}

// checkPID 等终端 tm 里的 shell 说出自己的进程号（echo pid=$$），和认出来的比。
func checkPID(t *testing.T, tm *terminal.Terminal, s *Shell) {
	t.Helper()
	until(t, "它自己说的进程号", func() bool { return strings.Contains(tm.Text(), "pid=") })
	if got, want := strings.TrimSpace(tm.Text()), fmt.Sprintf("pid=%d", s.PID()); got != want {
		t.Errorf("认成了 %s，它自己说 %s", want, got)
	}
}

// 一个接一个开的几个终端，各自认出来的就是自己的那个 shell；都开着、关掉几个再开也一样。
func TestShellsInTurn(t *testing.T) {
	var q Shells
	for range 5 {
		var terms []*terminal.Terminal
		var shells []*Shell
		for i := range 4 {
			tm, s := newTerm(t, &q, "echo pid=$$; exec sleep 30")
			if q.Ready() {
				t.Fatal("还没起进程，后面的就能起了")
			}
			tm.Resize(80, 24+i)
			terms, shells = append(terms, tm), append(shells, s)
		}
		for i, s := range shells {
			until(t, "认出来", func() bool { return s.PID() != 0 })
			checkPID(t, terms[i], s)
		}
		for _, tm := range terms[:3] {
			tm.Close()
		}
	}
}

// 认出来之前就结束了的（没起就关了、命令一跑就完）不挡着后面的，也不把后一个的进程认走。
func TestShellsSkipsEnded(t *testing.T) {
	var q Shells
	closed, s0 := newTerm(t, &q, "sleep 30")
	closed.Close()
	quick, s1 := newTerm(t, &q, "true")
	quick.Resize(80, 24)
	<-quick.Done()
	live, s2 := newTerm(t, &q, "echo pid=$$; exec sleep 30")
	live.Resize(80, 24)
	until(t, "认出来", func() bool { return s2.PID() != 0 })
	checkPID(t, live, s2)
	if s0.PID() != 0 || s1.PID() == s2.PID() {
		t.Errorf("没起的 %d，跑完的 %d，在跑的 %d", s0.PID(), s1.PID(), s2.PID())
	}
}

// 前台在跑什么：等命令、有后台任务为空，跑着命令是它的名字；没有终端的子进程不会被认成 shell。
func TestJobInTerminal(t *testing.T) {
	sleeper(t, t.TempDir())
	var q Shells
	tm, err := terminal.New(terminal.Options{Command: []string{"/bin/sh", "-i"}, Env: append(os.Environ(), "PS1=ready> ", "ENV=")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tm.Close(); <-tm.Done() })
	s := q.Add("/bin/sh", tm.Done())
	tm.Resize(80, 24)
	until(t, "提示符", func() bool { return strings.Contains(tm.Text(), "ready>") })
	if s.PID() == 0 || Job(s.PID()) != "" {
		t.Errorf("在提示符那里：进程 %d，前台 %q", s.PID(), Job(s.PID()))
	}
	tm.Send([]byte("sleep 31 &\r"))
	until(t, "后台任务", func() bool { return strings.Count(tm.Text(), "ready>") >= 2 })
	if got := Job(s.PID()); got != "" {
		t.Errorf("只有后台任务：前台 %q", got)
	}
	tm.Send([]byte("sleep 30\r"))
	until(t, "前台是 sleep", func() bool { return Job(s.PID()) == "sleep" })
}

func TestKnownShell(t *testing.T) {
	var none *Shell
	if none.PID() != 0 {
		t.Error("没有 shell 的格没有进程号")
	}
	if s := Known(42); s.PID() != 42 {
		t.Errorf("已经知道的：%d", s.PID())
	}
}
