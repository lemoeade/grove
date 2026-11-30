// Package shellrun 在 login shell 里跑一条外部命令（格式化和检查都用：internal/app 的 format.go、internal/app/problems），
// 以及把一个字符串写成 shell 的一个参数。不认识应用状态。
package shellrun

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

// Off 是设置里“这种语言不格式化 / 不检查”的写法。
const Off = "-"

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

// Result 是 Run 跑一条外部命令的结果。
type Result struct {
	Stdout, Stderr    string // Stderr 去掉了头尾空白
	Exit              int    // 退出码；没跑起来、超时、取消时为 -1
	Timeout, Canceled bool
	Missing           string // 命令没装（退出码 127 或 shell 报了没找到）：没找到的那个命令
	Err               error  // 别的没跑起来的原因
}

// Run 在 login shell（shell -lc）里、dir 下跑 cmd，stdin 进标准输入，最多等 timeout；格式化和检查共用。
// 超时、ctx 取消时连同它起的子进程（同一个进程组）一起杀掉。
func Run(ctx context.Context, shell, dir, cmd, stdin string, timeout time.Duration) Result {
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
	res := Result{Stdout: stdout.String(), Stderr: strings.TrimSpace(stderr.String()), Exit: -1}
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.Timeout = true
	case ctx.Err() != nil:
		res.Canceled = true
	case errors.As(err, &exit):
		res.Exit = exit.ExitCode()
		if res.Missing = missing(res.Stderr); res.Missing == "" && res.Exit == 127 {
			res.Missing, _, _ = strings.Cut(strings.TrimSpace(cmd), " ")
		}
	case err != nil:
		res.Err = err
	default:
		res.Exit = 0
	}
	return res
}

// Quote 把 s 写成 shell 的一个参数：只有字母、数字和 _@%+=:,./- 的原样，别的（空格、引号、$、中文……）
// 整个用单引号包，里面的单引号先收掉引号、写一个反斜杠转义的单引号、再开引号。
func Quote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !shellSafe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellSafe(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r)
}
