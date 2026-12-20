//go:build unix

package shellrun

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// group 是测试起的一个带着子进程的 /bin/sh。
type group struct {
	cmd    *exec.Cmd
	child  int           // 脚本印出来的那个进程号（它起的子进程，或者它自己）
	exited chan struct{} // cmd 退出、被 Wait 收走以后关上
}

// startGroup 起 /bin/sh 跑 script（set 决定它是自己一个进程组还是自己一个会话），等它印出一个进程号。像 exec.Cmd 的
// Run 那样一直在 Wait：退了没人收的进程（僵尸）还占着进程组，KillGroup 看不出它已经退了。测试结束时还没退的，
// 不经过被测的函数、直接把这一组杀掉。
func startGroup(t *testing.T, ctx context.Context, set func(*exec.Cmd), script string) *group {
	t.Helper()
	c := exec.CommandContext(ctx, "/bin/sh", "-c", script)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	set(c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	g := &group{cmd: c, exited: make(chan struct{})}
	line, err := bufio.NewReader(out).ReadString('\n')
	go func() { c.Wait(); close(g.exited) }()
	t.Cleanup(func() {
		select {
		case <-g.exited:
			// 脚本起的子进程还在这一组里才是测试的（进程号可能已经是别人的了）
			if pgid, err := syscall.Getpgid(g.child); g.child > 1 && err == nil && pgid == c.Process.Pid {
				syscall.Kill(g.child, syscall.SIGKILL)
			}
		default:
			syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
			<-g.exited
		}
	})
	if g.child, _ = strconv.Atoi(strings.TrimSpace(line)); err != nil || g.child <= 1 {
		t.Fatalf("没读到进程号：%q %v", line, err)
	}
	return g
}

// gone 等命令退出、脚本印出来的那个进程也没有了；budget 内没等到是 false。
func (g *group) gone(budget time.Duration) bool {
	select {
	case <-g.exited:
	case <-time.After(budget):
		return false
	}
	for end := time.Now().Add(budget); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(g.child, 0), syscall.ESRCH) {
			return true
		}
	}
	return false
}

func procGroup(c *exec.Cmd) { SetProcGroup(c, 0) }

// 只给 2 以上的进程号带头的组发信号：0 是 Grove 自己这一组，1 取负是“所有进程”，负数取负是不相干的进程。
// 只拿信号 0（只问在不在，什么都不发）来试，不拿这些进程号去调 KillGroup：这条规矩坏了的那天，测试不能把自己
// （或者整台机器上的进程）杀掉。
func TestSignalGroupRefusesNonChildren(t *testing.T) {
	for _, pid := range []int{1, 0, -1, -2, -4321} {
		if err := SignalGroup(pid, 0); !errors.Is(err, errNotChild) {
			t.Errorf("SignalGroup(%d, 0) = %v，应该不发", pid, err)
		}
	}
	if err := SignalGroup(os.Getpid(), 0); errors.Is(err, errNotChild) {
		t.Errorf("SignalGroup(自己的进程号, 0) = %v，2 以上的应该发", err)
	}
}

// KillGroup 连命令起的子进程一起杀掉；组已经没有了不算错：直接 SIGKILL 的是 nil，先 SIGTERM 的是 os.ErrProcessDone。
func TestKillGroup(t *testing.T) {
	g := startGroup(t, context.Background(), procGroup, `sleep 300 & echo $!; wait`)
	pid := g.cmd.Process.Pid
	if pgid, err := syscall.Getpgid(g.child); err != nil || pgid != pid {
		t.Fatalf("子进程的进程组是 %d（%v），应该是命令的进程号 %d", pgid, err, pid)
	}
	if err := KillGroup(pid, 0); err != nil {
		t.Fatalf("KillGroup：%v", err)
	}
	if !g.gone(5 * time.Second) {
		t.Fatalf("命令 %d 或者它起的子进程 %d 还在", pid, g.child)
	}
	if err := KillGroup(pid, 0); err != nil {
		t.Errorf("组已经没有了，直接 SIGKILL 应该不算错：%v", err)
	}
	if err := KillGroup(pid, time.Second); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("组已经没有了，先 SIGTERM 应该是 os.ErrProcessDone：%v", err)
	}
}

// 有宽限的：听 SIGTERM 的自己收尾退出，不用等满宽限；不听的过了宽限被 SIGKILL，连它的子进程。
func TestKillGroupGrace(t *testing.T) {
	// 这一段不留长命的子进程：shell 接了 SIGTERM（trap）时，它刚 fork 出来、还没 exec 的子进程会把这时候到的 SIGTERM
	// 弄丢，那就得等到 SIGKILL
	g := startGroup(t, context.Background(), procGroup, `trap 'exit 0' TERM; echo $$; while :; do sleep 0.05; done`)
	start := time.Now()
	if err := KillGroup(g.cmd.Process.Pid, 20*time.Second); err != nil {
		t.Fatalf("KillGroup：%v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("听 SIGTERM 的也等了 %v", d)
	}
	if !g.gone(5 * time.Second) {
		t.Errorf("进程 %d 还在", g.child)
	}

	// 忽略的信号（trap ''）fork、exec 以后还是忽略的，子进程也不听
	g = startGroup(t, context.Background(), procGroup, `trap '' TERM; sleep 300 & echo $!; wait`)
	start = time.Now()
	if err := KillGroup(g.cmd.Process.Pid, 300*time.Millisecond); err != nil {
		t.Fatalf("KillGroup：%v", err)
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Errorf("不听 SIGTERM 的只等了 %v 就 SIGKILL，宽限是 300ms", d)
	}
	if !g.gone(5 * time.Second) {
		t.Errorf("不听 SIGTERM 的命令 %d 或者它的子进程 %d 还在", g.cmd.Process.Pid, g.child)
	}
}

// SetProcSession 起的命令自己一个会话（没有控制终端），也是自己一个进程组；ctx 取消时连它起的子进程一起杀掉。
// SetProcGroup 起的还在调用的一方的会话里。
func TestSetProcSession(t *testing.T) {
	mine, err := unix.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		set     func(*exec.Cmd)
		session bool
	}{
		{"SetProcSession", SetProcSession, true},
		{"SetProcGroup", procGroup, false},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		g := startGroup(t, ctx, tc.set, `sleep 300 & echo $!; wait`)
		pid := g.cmd.Process.Pid
		sid, err1 := unix.Getsid(pid)
		pgid, err2 := syscall.Getpgid(pid)
		if err1 != nil || err2 != nil {
			t.Fatalf("%s：%v %v", tc.name, err1, err2)
		}
		if pgid != pid {
			t.Errorf("%s：进程组 %d，应该是自己 %d", tc.name, pgid, pid)
		}
		if want := map[bool]int{true: pid, false: mine}[tc.session]; sid != want {
			t.Errorf("%s：会话 %d，应该是 %d", tc.name, sid, want)
		}
		cancel()
		if !g.gone(5 * time.Second) {
			t.Errorf("%s：取消以后命令 %d 或者它起的子进程 %d 还在", tc.name, pid, g.child)
		}
	}
}
