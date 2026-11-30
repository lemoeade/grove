package app

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// 这个文件在拼装层：在 login shell 里跑一条外部命令（格式化和检查都用：语言服务模块的 format.go、问题模块的 lint.go），
// toolRun 是两边共用的结果。

// notFound 从 shell 的报错里认出没装的命令，一种一种试（zsh 的 "zsh:1: command not found: x" 也能被 bash 那种从开头配上）：
// zsh 的 "command not found: x"、fish 的 "Unknown command: x"、bash / sh 的 "x: command not found"。
var notFound = []*regexp.Regexp{
	regexp.MustCompile(`command not found: (\S+)`),
	regexp.MustCompile(`Unknown command:? (\S+)`),
	regexp.MustCompile(`(\S+): command not found`),
}

// missing 是 stderr 里报的第一个没找到的命令；没报为空。
func missing(stderr string) string {
	for _, re := range notFound {
		if m := re.FindStringSubmatch(stderr); m != nil {
			return strings.Trim(m[1], "'\"`")
		}
	}
	return ""
}

// toolRun 是 runTool 跑一条外部命令的结果。
type toolRun struct {
	stdout, stderr    string // stderr 去掉了头尾空白
	exit              int    // 退出码；没跑起来、超时、取消时为 -1
	timeout, canceled bool
	missing           string // 命令没装（退出码 127 或 shell 报了没找到）：没找到的那个命令
	err               error  // 别的没跑起来的原因
}

// runTool 在 login shell（shell -lc）里、dir 下跑 cmd，stdin 进标准输入，最多等 timeout；格式化和检查共用。
// 超时、ctx 取消时连同它起的子进程（同一个进程组）一起杀掉。
func runTool(ctx context.Context, shell, dir, cmd, stdin string, timeout time.Duration) toolRun {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := exec.CommandContext(ctx, shell, "-lc", cmd)
	c.Dir = dir
	c.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	err := c.Run()
	res := toolRun{stdout: stdout.String(), stderr: strings.TrimSpace(stderr.String()), exit: -1}
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.timeout = true
	case ctx.Err() != nil:
		res.canceled = true
	case errors.As(err, &exit):
		res.exit = exit.ExitCode()
		if res.missing = missing(res.stderr); res.missing == "" && res.exit == 127 {
			res.missing, _, _ = strings.Cut(strings.TrimSpace(cmd), " ")
		}
	case err != nil:
		res.err = err
	default:
		res.exit = 0
	}
	return res
}
