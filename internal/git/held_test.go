//go:build unix

package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// hook 写一个钩子脚本，返回它的路径。
func hook(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// 钩子留在后台的进程占着输出的管道，git 自己成功退出了：提交、克隆都算成了，不陪那个进程等完，输出也在。
func TestOpHookLeavesProcess(t *testing.T) {
	defer func(d time.Duration) { killAfter = d }(killAfter)
	defer func(d time.Duration) { opTimeout = d }(opTimeout)
	killAfter, opTimeout = 0, 4*time.Second // 等 1 秒就不等了；克隆 4 秒没有进展算停住
	r := testutil.NewRepo(t, "hook")
	r.Write("a.txt", "a\n")
	r.Commit("root")

	hook(t, filepath.Join(r.Root, ".git/hooks/post-commit"), "sleep 8 &")
	r.Write("a.txt", "b\n")
	if out, err := RunOp(context.Background(), r.Root, "", "commit", "-am", "second"); err != nil {
		t.Errorf("提交成了却报 %v（输出 %q）", err, out)
	}
	if got := r.Git("log", "-1", "--format=%s"); got != "second" {
		t.Fatalf("最近的提交是 %q", got)
	}

	tmpl := t.TempDir()
	hook(t, filepath.Join(tmpl, "hooks/post-checkout"), "echo checked out >&2; sleep 8 &")
	dst := filepath.Join(t.TempDir(), "copy")
	if out, err := RunStream(context.Background(), filepath.Dir(dst), nil, nil, nil, "clone", "--template="+tmpl, r.Root, dst); err != nil {
		t.Errorf("克隆成了却报 %v（输出 %q）", err, out)
	}
	if _, err := os.Stat(filepath.Join(dst, "a.txt")); err != nil {
		t.Error(err)
	}
}

// 只读的命令：只有 stderr 被占着时标准输出已经读到头，照用；标准输出也被占着时说不准有没有读全，重跑一遍。
func TestReadLeavesProcess(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "held")
	r.Write("a.txt", "a\n")
	r.Commit("root")
	r.Write("a.txt", "b\n")
	fsm := hook(t, filepath.Join(t.TempDir(), "fsmonitor"), `sleep 4 >/dev/null & printf 'token\0/\0'`)
	r.Git("config", "core.fsmonitor", fsm)
	if out, err := RunCtx(context.Background(), r.Root, "status", "--porcelain"); err != nil || string(out) != " M a.txt\n" {
		t.Errorf("stderr 被占着：%q %v", out, err)
	}
	r.Git("config", "--unset", "core.fsmonitor")

	flag := filepath.Join(t.TempDir(), "ran")
	r.Git("config", "alias.held", "!"+hook(t, filepath.Join(t.TempDir(), "held"), "if [ ! -e '"+flag+"' ]; then sleep 4 & fi\necho x >> '"+flag+"'\necho all"))
	if out, err := RunCtx(context.Background(), r.Root, "held"); err != nil || string(out) != "all\n" {
		t.Errorf("标准输出被占着：%q %v", out, err)
	}
	if b, _ := os.ReadFile(flag); string(b) != "x\nx\n" {
		t.Errorf("跑的次数：%q", b)
	}
}
