//go:build unix

package lsp

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/procs"
)

// ownProc 是测试起的一个进程：pid 和开始时间（清理时核对，对不上就不碰）。
type ownProc struct {
	pid   int
	start int64
	exe   string
}

func (p ownProc) alive() bool {
	q, ok := procs.Get(p.pid)
	return ok && q.Start/1e6 == p.start
}

// killOwn 在 p 还是测试起的那个进程时杀掉它（group 时连同进程组）。
func killOwn(p ownProc, group bool) {
	if !p.alive() {
		return
	}
	if group {
		syscall.Kill(-p.pid, syscall.SIGKILL)
	} else {
		syscall.Kill(p.pid, syscall.SIGKILL)
	}
}

func factsOf(t *testing.T, pid int) ownProc {
	t.Helper()
	p, ok := procs.Get(pid)
	if !ok {
		t.Fatalf("没有进程 %d", pid)
	}
	return ownProc{pid: pid, start: p.Start / 1e6, exe: exeOf(pid)}
}

// startOrphan 起一个孤儿（父进程 1、自己一个进程组、组里有个 sleep），返回它和 sleep。结束时（还活着就）杀掉。
func startOrphan(t *testing.T) (leader, child ownProc) { return startOrphanWith(t, false) }

// startOrphanWith 同 startOrphan；trap 为 true 时孤儿和 sleep 都不理 SIGTERM。
func startOrphanWith(t *testing.T, trap bool) (leader, child ownProc) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := exec.Command(exe, "-test.run=^$")
	c.Env = append(os.Environ(), EnvOrphanHelper+"="+dir)
	if trap {
		c.Env = append(c.Env, envOrphanTrap+"=1")
	}
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("帮手：%v %s", err, out)
	}
	read := func(name string) int {
		var n int
		waitUntil(t, name+" 文件", 5*time.Second, func() bool {
			b, err := os.ReadFile(filepath.Join(dir, name))
			n, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			return err == nil && n > 0
		})
		return n
	}
	leaderPid, childPid := read("pid"), read("child")
	t.Cleanup(func() { killOwn(leader, true); killOwn(child, false) })
	// argv[0]：exec 绝对路径起的是全路径，sh 按 PATH 找到的 sleep 只是 "sleep"。等到两个都是这样再往下：
	// 刚起来的进程有一小会儿读不到参数，sh 起的 sleep 在 exec 之前还是 sh
	waitUntil(t, "看到 /bin/sh 和它起的 sleep", 5*time.Second, func() bool {
		leader, child = factsOf(t, leaderPid), factsOf(t, childPid)
		return leader.exe == "/bin/sh" && filepath.Base(child.exe) == "sleep"
	})
	waitUntil(t, "孤儿被 launchd 收养", 5*time.Second, func() bool {
		p, ok := procs.Get(leader.pid)
		return ok && p.Parent == 1 && p.Group == leader.pid
	})
	return leader, child
}

func putRecord(t *testing.T, dir string, r *pidRecord) {
	t.Helper()
	r.dir = dir
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writeLocked(); err != nil {
		t.Fatal(err)
	}
}

func TestCleanOrphans(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	if k, err := CleanOrphans(""); k != nil || err != nil {
		t.Fatal(k, err)
	}
	if k, err := CleanOrphans(filepath.Join(t.TempDir(), "nope")); k != nil || err != nil {
		t.Fatal("目录不存在：", k, err)
	}
	dir := filepath.Join(t.TempDir(), "lsp")

	// 1. 对得上的孤儿：连同进程组杀掉
	orphan, grandchild := startOrphan(t)
	putRecord(t, dir, &pidRecord{Pid: orphan.pid, Start: orphan.start, Exes: []string{"/usr/local/bin/some-ls", "/bin/sh"}, Name: "x"})

	// 2. 测试自己的子进程（父进程不是 1）：别的 Grove 还在跑的服务器，不碰、记录留着
	live := exec.Command("/bin/sleep", "300")
	live.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := live.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { live.Process.Kill(); live.Wait() })
	liveP := factsOf(t, live.Process.Pid)
	putRecord(t, dir, &pidRecord{Pid: liveP.pid, Start: liveP.start, Exes: []string{"/bin/sleep"}})

	// 3. 开始时间对不上（pid 被重用了）：不碰，删记录
	reused, _ := startOrphan(t)
	putRecord(t, dir, &pidRecord{Pid: reused.pid, Start: reused.start - 1, Exes: []string{"/bin/sh"}})

	// 4. 可执行文件对不上：不碰，删记录
	other, _ := startOrphan(t)
	putRecord(t, dir, &pidRecord{Pid: other.pid, Start: other.start, Exes: []string{"/usr/bin/clangd"}})

	// 5. 进程已经不在了：删记录
	dead := exec.Command("/usr/bin/true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	deadPid := dead.Process.Pid
	if procs.Alive(deadPid) {
		t.Skipf("pid %d 又被用了", deadPid)
	}
	putRecord(t, dir, &pidRecord{Pid: deadPid, Start: time.Now().Unix(), Exes: []string{"/usr/bin/true"}})

	// 6. 坏文件、名字和内容对不上的、写了一半的临时文件（新的留着，旧的删掉）、别的文件
	os.WriteFile(filepath.Join(dir, "123.json"), []byte("{\"pid\": 12"), 0o644)
	os.WriteFile(filepath.Join(dir, "77777.json"), []byte(`{"pid": 1, "start": 1, "exes": ["/sbin/launchd"]}`), 0o644)
	freshTmp, oldTmp := filepath.Join(dir, ".5.1.tmp"), filepath.Join(dir, ".6.2.tmp")
	os.WriteFile(freshTmp, []byte("{"), 0o644)
	os.WriteFile(oldTmp, []byte("{"), 0o644)
	old := time.Now().Add(-2 * staleTmp)
	os.Chtimes(oldTmp, old, old)
	os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o644)

	killed, err := CleanOrphans(dir)
	if err != nil || !slices.Equal(killed, []int{orphan.pid}) {
		t.Fatalf("杀掉的 %v（要 [%d]） %v", killed, orphan.pid, err)
	}
	waitUntil(t, "孤儿和它组里的 sleep 都死了", 5*time.Second, func() bool { return !orphan.alive() && !grandchild.alive() })
	for _, p := range []ownProc{liveP, reused, other} {
		if !p.alive() {
			t.Errorf("%d（%s）不该被杀", p.pid, p.exe)
		}
	}
	var left []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		left = append(left, e.Name())
	}
	want := []string{".5.1.tmp", strconv.Itoa(liveP.pid) + ".json", "README"}
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("剩下的文件 %q，要 %q", left, want)
	}

	// 再清一次：什么都不杀（活着的那个父进程还在）
	if killed, err := CleanOrphans(dir); len(killed) != 0 || err != nil {
		t.Errorf("第二次：%v %v", killed, err)
	}
}

// TestCleanOrphansStubborn：孤儿收到 SIGTERM 不退出时，过了宽限期连同进程组 SIGKILL。
func TestCleanOrphansStubborn(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	leader, child := startOrphanWith(t, true)
	dir := filepath.Join(t.TempDir(), "lsp")
	putRecord(t, dir, &pidRecord{Pid: leader.pid, Start: leader.start, Exes: []string{"/bin/sh"}})
	start := time.Now()
	killed, err := CleanOrphans(dir)
	if err != nil || !slices.Equal(killed, []int{leader.pid}) {
		t.Fatal(killed, err)
	}
	if el := time.Since(start); el < orphanGrace {
		t.Errorf("没等宽限期就返回了（%v）：SIGTERM 不该杀得掉", el)
	}
	waitUntil(t, "孤儿和 sleep 都被 SIGKILL", 5*time.Second, func() bool { return !leader.alive() && !child.alive() })
}
