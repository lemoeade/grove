package lsp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// 孤儿清理的测试只碰测试自己起的进程：孤儿是测试二进制以帮手身份（EnvOrphanHelper）起的 /bin/sh，帮手马上退出，
// sh 被 launchd 收养（父进程 1），自己一个进程组，组里还有一个 sleep。每个进程都在 t.Cleanup 里按开始时间核对后再杀，
// 从不按名字、也不给不是自己起的进程发信号。记录目录在 t.TempDir() 里。

// EnvOrphanHelper 不为空时测试二进制是帮手：起一个孤儿，把它的 pid 写进这个目录的 pid 文件，
// 组里 sleep 的 pid 写进 child 文件，然后退出。
const EnvOrphanHelper = "GROVE_ORPHAN_HELPER"

// envOrphanTrap 为 "1" 时帮手起的孤儿不理 SIGTERM。
const envOrphanTrap = "GROVE_ORPHAN_TRAP"

// OrphanHelperMain 在 TestMain 开头调（manager_test.go）：是帮手时起孤儿后退出，否则直接返回。
func OrphanHelperMain() {
	dir := os.Getenv(EnvOrphanHelper)
	if dir == "" {
		return
	}
	script := `sleep 300 & echo $! > "$1.tmp" && mv "$1.tmp" "$1"; wait`
	if os.Getenv(envOrphanTrap) == "1" {
		script = `trap '' TERM; ` + script // 不理 SIGTERM（sleep 继承），清理时要等到 SIGKILL
	}
	c := exec.Command("/bin/sh", "-c", script, "sh", filepath.Join(dir, "child"))
	setProcAttr(c) // 自己一个进程组，和语言服务器一样
	if err := c.Start(); err != nil {
		os.Exit(3)
	}
	os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(c.Process.Pid)), 0o644)
	os.Exit(0) // 不等 sh：它被 launchd 收养
}

// waitUntil 等 ok 为真，最多 d（真的时间）。
func waitUntil(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("等不到：%s", what)
		}
	}
}
