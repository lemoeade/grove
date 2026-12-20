//go:build unix

package lsp_test

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

func execManager(t *testing.T) *lsp.Manager {
	t.Helper()
	m := lsp.NewManager(lsp.Options{
		Spawner:     lsp.ExecSpawner{},
		Env:         lsptest.Env(t),
		Debounce:    -1,
		StopTimeout: 500 * time.Millisecond,
		InitTimeout: testutil.Budget(10 * time.Second),
	})
	t.Cleanup(func() { m.StopAll(time.Second) })
	return m
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func childPid(t *testing.T, log string) int {
	t.Helper()
	var pid int
	waitFor(t, "子进程的 pid", 5*time.Second, func() bool {
		for _, l := range lsptest.ReadLog(log) {
			if rest, ok := strings.CutPrefix(l, "child "); ok {
				pid, _ = strconv.Atoi(rest)
				return pid > 0
			}
		}
		return false
	})
	return pid
}

func TestExecStopAllKillsGroup(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	m := execManager(t)
	r1, _, _ := roots(t)
	log := filepath.Join(t.TempDir(), "fake.log")
	spec := lsptest.ExecSpec(fakeName, true, lsptest.Slow, log, lsptest.EnvDelay+"=1m", lsptest.EnvChild+"=1")
	s := m.Ensure("w", spec, r1)
	waitFor(t, "Ready", 10*time.Second, func() bool { return s.State() == lsp.Ready })
	pid := s.Status().Pid
	child := childPid(t, log)
	if !alive(pid) || !alive(child) {
		t.Fatal("进程没起来")
	}
	if pgid, _ := syscall.Getpgid(pid); pgid != pid {
		t.Fatalf("服务器不是自己一个进程组：pgid %d pid %d", pgid, pid)
	}
	start := time.Now()
	m.StopAll(500 * time.Millisecond)
	if el := time.Since(start); el > testutil.Budget(700*time.Millisecond) {
		t.Fatalf("StopAll 用了 %v", el)
	}
	waitFor(t, "服务器和子进程都死了", 3*time.Second, func() bool { return !alive(pid) && !alive(child) })
	if !has(lsptest.ReadLog(log), lsp.MethodShutdown) {
		t.Fatal("没先发 shutdown")
	}
}

func TestExecGracefulAndCrash(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	m := execManager(t)
	r1, r2, _ := roots(t)
	okLog := filepath.Join(t.TempDir(), "ok.log")
	s := m.Ensure("w", lsptest.ExecSpec(fakeName, true, lsptest.OK, okLog), r1)
	crashLog := filepath.Join(t.TempDir(), "crash.log")
	c := m.Ensure("w", lsptest.ExecSpec(fakeName+"-crash", true, lsptest.Crash, crashLog), r2)
	c.Open(doc("w", "h", filepath.Join(r2, "a.go"), r2, 1, "x"))
	waitFor(t, "Ready", 10*time.Second, func() bool { return s.State() == lsp.Ready })
	waitFor(t, "崩溃", 10*time.Second, func() bool { return c.Status().Crashes >= 1 })
	st := c.Status()
	if !errors.Is(st.Err, lsp.ErrCrashed) || !strings.Contains(st.Err.Error(), "exit status 2") || !strings.Contains(st.Stderr, "will crash") {
		t.Fatalf("崩溃状态 %+v", st)
	}
	p := filepath.Join(r1, "m.go")
	text := "package m\nfunc Hello() {}\nvar _ = Hello\n"
	s.Open(doc("w", "h", p, r1, 1, text))
	def, err := s.Definition(context.Background(), doc("w", "h", p, r1, 1, text), strings.LastIndex(text, "Hello")+2)
	if err != nil || len(def.Locations) != 1 || def.Locations[0].Range.Start.Line != 1 {
		t.Fatalf("definition %+v %v", def, err)
	}
	pid := s.Status().Pid
	m.Stop(fakeName)
	waitFor(t, "正常退出", 3*time.Second, func() bool { return !alive(pid) })
	if l := lsptest.ReadLog(okLog); len(l) == 0 || l[len(l)-1] != "exit 0" {
		t.Fatalf("日志 %v", l)
	}
}
