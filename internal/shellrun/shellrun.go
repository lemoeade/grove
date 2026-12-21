// Package shellrun 在 login shell 里跑一条外部命令（格式化和检查都用：internal/app/langclient 的 format.go、internal/app/problems），
// 以及把一个字符串写成 shell 的一个参数。起子进程的几件事也只在这里定一次，git、语言服务器、终端都用：没指定时用哪个 shell
// （Default / System）、取消时连同它起的进程一起结束（SetProcGroup / SetProcSession / KillGroup）、输出最多留多少（Capped）、
// Windows 上不弹控制台窗口（HideConsole）。不认识应用状态。
package shellrun

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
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

// missing 是 stderr 里最后一行报的没找到的命令；没报为空。从后往前找：login shell 的 rc 文件打的“没找到”在前面，
// shell 找不到这条命令的报错在最后。
func missing(stderr string) string {
	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		for _, re := range notFound {
			if m := re.FindStringSubmatch(lines[i]); m != nil {
				return strings.Trim(m[1], "'\"`")
			}
		}
	}
	return ""
}

// MaxStderr 是 Run 最多留的 stderr 字节数，多出的丢掉，末尾记一行"…"。
const MaxStderr = 1 << 20

// killGrace 是 Run 超时或取消时发 SIGTERM 后等待进程组自行退出的宽限。
const killGrace = 500 * time.Millisecond

// Result 是 Run 跑一条外部命令的结果。
type Result struct {
	Stdout, Stderr    string // Stderr 去掉了头尾空白
	Truncated         bool   // stdout 超过 maxOut，Stdout 只留了开头
	Exit              int    // 退出码；没跑起来、超时、取消时为 -1
	Timeout, Canceled bool
	Missing           string // 命令没装（退出码 127）：shell 报的没找到的那个命令，没认出时是 cmd 的第一个词
	Err               error  // 别的没跑起来的原因
}

// Succeeded 是 err（exec.Cmd 的 Run、Wait 返回的）说命令自己成功退出了（退出码 0）。exec.ErrWaitDelay 也是：只是它留在后台的进程
// （钩子、rc 文件里起的）还占着输出的管道，等了 WaitDelay 不再等，不能当成命令失败。超时、取消恰好在它退出以后才到的，以这个为准。
func Succeeded(err error) bool { return err == nil || errors.Is(err, exec.ErrWaitDelay) }

// Run 在 login shell（shell -lc）里、dir 下跑 cmd，stdin 进标准输入，最多等 timeout；格式化和检查共用。
// 超时、ctx 取消时连同它起的子进程（同一个进程组）一起杀掉。stdout 最多留 maxOut 字节、stderr 最多 MaxStderr，
// 多出的读掉丢弃（命令照常跑完，退出码照旧），Truncated / "…" 记一下——大仓库的检查一次吐几百 MB 也不全留在内存里。
func Run(ctx context.Context, shell, dir, cmd, stdin string, timeout time.Duration, maxOut int) Result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := exec.CommandContext(ctx, shell, "-lc", cmd)
	c.Dir = dir
	c.Stdin = strings.NewReader(stdin)
	stdout, stderr := &Capped{Max: maxOut}, &Capped{Max: MaxStderr}
	c.Stdout, c.Stderr = stdout, stderr
	SetProcGroup(c, killGrace)
	err := c.Run()
	res := Result{Stdout: stdout.String(), Stderr: strings.TrimSpace(stderr.String()), Exit: -1, Truncated: stdout.Over()}
	if stderr.Over() {
		res.Stderr += "\n…"
	}
	var exit *exec.ExitError
	switch {
	case Succeeded(err):
		res.Exit = 0
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.Timeout = true
	case ctx.Err() != nil:
		res.Canceled = true
	case errors.As(err, &exit):
		res.Exit = exit.ExitCode()
		// 只有 127 是 shell 找不到命令：别的退出码是命令自己出错，stderr 里的“没找到”是 rc 文件打的，不算
		if res.Exit == 127 {
			if res.Missing = missing(res.Stderr); res.Missing == "" {
				res.Missing, _, _ = strings.Cut(strings.TrimSpace(cmd), " ")
			}
		}
	default:
		res.Err = err
	}
	return res
}

// Capped 收一个子进程的一路输出，最多留开头 Max 字节，多出的丢掉但照样说写成了：命令不会因为管道断了提前退出
// （也不会收到 SIGPIPE），照常跑完，退出码照旧。零值一个字节都不留。一个 goroutine 写，写完再读。
// buf 不嵌入：嵌入的 bytes.Buffer 带 ReadFrom，io.Copy 会绕过这里的 Write。
type Capped struct {
	Max  int
	buf  bytes.Buffer
	over bool
}

func (c *Capped) Write(p []byte) (int, error) {
	if room := c.Max - c.buf.Len(); len(p) > room {
		c.over = true
		c.buf.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return c.buf.Write(p)
}

// Bytes 是留下的那些字节（不拷贝）。
func (c *Capped) Bytes() []byte { return c.buf.Bytes() }

// String 是留下的那些字节。
func (c *Capped) String() string { return c.buf.String() }

// Over 是有没有丢掉过字节。
func (c *Capped) Over() bool { return c.over }

// Quote 把 s 写成 sh / bash / zsh 的一个参数：不用引号的原样，别的用单引号包，里面的单引号先收掉引号、
// 写一个反斜杠转义的单引号、再开引号。
func Quote(s string) string {
	if plain(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// QuoteFor 把 s 写成 shell 的一个参数。fish 的单引号里反斜杠也是转义，要写成两个。
func QuoteFor(shell, s string) string {
	if plain(s) || !isFish(shell) {
		return Quote(s)
	}
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// plain 是 s 不用加引号：只有字母、数字和 _@%+=:,./-，开头不是 =（zsh 把 =cmd 换成命令的路径）和 %（fish 的作业）。
func plain(s string) bool {
	return s != "" && s[0] != '=' && s[0] != '%' && !strings.ContainsFunc(s, func(r rune) bool { return !shellSafe(r) })
}

func isFish(shell string) bool {
	base := strings.ToLower(filepath.Base(shell))
	return strings.TrimSuffix(base, ".exe") == "fish"
}

func shellSafe(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r)
}

// Default 是没指定 shell 时用的那个：$SHELL，没设是 System()。设置里的 Shell、终端配置里的 Shell 由调用的一方先看。
func Default() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return System()
}

// System 是这台机器自带的 shell：Windows 上是 %COMSPEC%，没设是 cmd.exe；别处是 /bin/zsh、/bin/bash 里有的第一个，
// 都没有是 /bin/sh。
func System() string {
	return system(runtime.GOOS, os.Getenv, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
}

// system 是 System 的规则；系统、环境变量和文件在不在由参数给，测试在 macOS 上也走得到 Windows 那一支。
func system(goos string, getenv func(string) string, exists func(string) bool) string {
	if goos == "windows" {
		return cmp.Or(getenv("COMSPEC"), "cmd.exe")
	}
	for _, sh := range []string{"/bin/zsh", "/bin/bash"} {
		if exists(sh) {
			return sh
		}
	}
	return "/bin/sh"
}

// NoLoginFlag 是 shell（路径或程序名，\ 和 / 都认）不吃 Unix 登录 shell 的 -l：Windows 原生的 cmd / PowerShell，
// 和 wsl（wsl -l 是列出发行版、列完就退出，不是开一个登录 shell）。终端设置（workspace.DefaultShellCommand）和
// termd 起 shell（termd.shellCommand）都按它决定加不加 -l，只在 Windows 上问。
func NoLoginFlag(shell string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(shell, `\`, "/")))
	switch strings.TrimSuffix(base, ".exe") {
	case "cmd", "powershell", "pwsh", "wsl":
		return true
	}
	return false
}
