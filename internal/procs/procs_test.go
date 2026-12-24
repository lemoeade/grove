//go:build unix

package procs

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 进程的事只在这个包里问：别处再起 ps、lsof，或者自己用信号 0 看进程在不在，这里就不过。
func TestOneDefinition(t *testing.T) {
	testutil.OneDefinition(t, "internal/procs",
		testutil.OneDef{Re: regexp.MustCompile(`"(/bin/|/usr/sbin/)?(ps|lsof)"`), Use: "procs.Get / procs.Args / procs.Cwd / procs.Memory"},
		testutil.OneDef{Re: regexp.MustCompile(`\b(syscall|unix)\.Kill\([^,-]+, 0\)`), Use: "procs.Alive"})
}

// sleeper 起一个在 dir 里睡着的进程，自己一个进程组，测试完了杀掉。
func sleeper(t *testing.T, dir string) *exec.Cmd {
	t.Helper()
	c := exec.Command("/bin/sleep", "30")
	c.Dir, c.SysProcAttr = dir, newGroup
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	return c
}

func TestProc(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	pid := sleeper(t, dir).Process.Pid
	p, ok := Get(pid)
	if !ok || p.PID != pid || p.Parent != os.Getpid() || p.Group != pid || p.Name != "sleep" {
		t.Errorf("Get：%+v %v", p, ok)
	}
	if at := time.UnixMicro(p.Start); at.Before(before.Add(-2*time.Second)) || at.After(time.Now().Add(2*time.Second)) {
		t.Errorf("起的时候是 %v，该在 %v 之后一点", at, before)
	}
	if got := Args(pid); !slices.Equal(got, []string{"/bin/sleep", "30"}) {
		t.Errorf("Args = %q", got)
	}
	if got := Cwd(pid); got != dir {
		t.Errorf("Cwd = %q，该是 %q", got, dir)
	}
	// 刚起来的时候内存还没映进来（机器忙时量到过 32 KB），等它够数
	n, rss := Memory(pid)
	for end := time.Now().Add(5 * time.Second); rss < 100<<10 && time.Now().Before(end); n, rss = Memory(pid) {
		time.Sleep(5 * time.Millisecond)
	}
	if n != 1 || rss < 100<<10 || rss > 100<<20 {
		t.Errorf("Memory = %d 个进程，%d 字节", n, rss)
	}
	if !slices.ContainsFunc(children(os.Getpid()), func(k Proc) bool { return k == p }) {
		t.Error("子进程里没有它")
	}
	if !Alive(pid) || !Alive(1) {
		t.Error("它和 1 号进程都该在")
	}
	if got := Job(pid); got != "" {
		t.Errorf("没有终端的进程前台是 %q", got)
	}
}

// 退出了的（父进程收了的、还没收的）、没有的进程号：什么都读不到，也不 panic。
func TestGoneProc(t *testing.T) {
	c := exec.Command("/bin/cat")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	in.Close()
	io.Copy(io.Discard, out) // 关了输出就是在退了
	pid := c.Process.Pid
	for end := time.Now().Add(testutil.Budget(5 * time.Second)); ; time.Sleep(time.Millisecond) {
		if _, ok := Get(pid); !ok {
			break
		}
		if time.Now().After(end) {
			t.Fatal("只等着来收的进程还算在")
		}
	}
	c.Wait()
	for _, pid := range []int{pid, 0, -1} {
		if _, ok := Get(pid); ok || Alive(pid) || Args(pid) != nil || Cwd(pid) != "" || Job(pid) != "" {
			t.Errorf("进程 %d 没有了，还读得到", pid)
		}
		if n, rss := Memory(pid); n != 0 || rss != 0 {
			t.Errorf("进程组 %d 没有了，还有 %d 个进程、%d 字节", pid, n, rss)
		}
	}
}
