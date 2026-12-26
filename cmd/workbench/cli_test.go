package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/cli"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == cliSend {
		os.Exit(sendMain(os.Args[2]))
	}
	os.Exit(m.Run())
}

// 没有开着的退出 notRunning、不占着锁；有开着的（这个测试进程）就交过去、退出 0。锁在自己的临时目录里，碰不到平时开着的 Grove。
func TestCLISend(t *testing.T) {
	dir, err := os.MkdirTemp("", "gs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	send := func() int {
		t.Helper()
		err := exec.Command(os.Args[0], cliSend, cli.Request{Files: []cli.File{{Path: "/x"}}}.Arg()).Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0
	}
	for range 2 {
		if got := send(); got != notRunning {
			t.Fatalf("没有开着的：退出 %d", got)
		}
	}
	if !mygo.App.RequestSingleInstanceLock() {
		t.Fatal("锁还占着")
	}
	if got := send(); got != 0 {
		t.Errorf("有开着的：退出 %d", got)
	}
}

func TestBundle(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "Grove.app", "Contents", "MacOS", "Grove")
	if got := bundle(exe); got != filepath.Join(dir, "Grove.app") {
		t.Errorf("包：%q", got)
	}
	if got := bundle(filepath.Join(dir, "workbench")); got != "" {
		t.Errorf("不在包里：%q", got)
	}
}
