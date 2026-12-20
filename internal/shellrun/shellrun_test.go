package shellrun

import (
	"bytes"
	"context"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Capped 留下的是写进来的那些字节的开头 Max 个；每次 Write 都说全写成了；丢过字节 Over 才是真。
func TestCapped(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 11))
	for i := 0; i < 20000; i++ {
		c := &Capped{Max: r.IntN(40)}
		var all []byte
		for k := r.IntN(8); k > 0; k-- {
			p := make([]byte, r.IntN(20))
			for j := range p {
				p[j] = byte('a' + r.IntN(26))
			}
			all = append(all, p...)
			if n, err := c.Write(p); n != len(p) || err != nil {
				t.Fatalf("Write(%d 字节) = %d, %v", len(p), n, err)
			}
		}
		want := all[:min(len(all), c.Max)]
		if !bytes.Equal(c.Bytes(), want) || c.String() != string(want) || c.Over() != (len(all) > c.Max) {
			t.Fatalf("Max %d，写了 %d 字节：留了 %q（Over %v），应为 %q", c.Max, len(all), c.Bytes(), c.Over(), want)
		}
	}
	var zero Capped
	if n, err := zero.Write([]byte("abc")); n != 3 || err != nil || len(zero.Bytes()) != 0 || !zero.Over() {
		t.Errorf("零值：n=%d err=%v 留了 %q Over=%v", n, err, zero.Bytes(), zero.Over())
	}
	// io.Copy 见到 ReadFrom 会绕过 Write，上限就不管用了
	if _, ok := any(&Capped{}).(io.ReaderFrom); ok {
		t.Error("Capped 不能有 ReadFrom")
	}
}

// 没指定 shell 时：$SHELL；没设时 Windows 上是 %COMSPEC%、再没有 cmd.exe，别处是 /bin/zsh、/bin/bash 里有的第一个，都没有 /bin/sh。
func TestDefaultShell(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	has := func(paths ...string) func(string) bool {
		return func(p string) bool { return strings.Contains(" "+strings.Join(paths, " ")+" ", " "+p+" ") }
	}
	for _, tc := range []struct {
		goos   string
		getenv func(string) string
		exists func(string) bool
		want   string
	}{
		{"darwin", env(), has("/bin/zsh", "/bin/bash", "/bin/sh"), "/bin/zsh"},
		{"linux", env(), has("/bin/bash", "/bin/sh"), "/bin/bash"},
		{"linux", env(), has("/bin/sh"), "/bin/sh"},
		{"linux", env(), has(), "/bin/sh"},
		{"linux", env("COMSPEC", `C:\cmd.exe`), has("/bin/bash"), "/bin/bash"}, // 别处不看 %COMSPEC%
		{"windows", env("COMSPEC", `C:\Windows\System32\cmd.exe`), has(), `C:\Windows\System32\cmd.exe`},
		{"windows", env(), has(), "cmd.exe"},
		{"windows", env(), has("/bin/zsh", "/bin/bash", "/bin/sh"), "cmd.exe"}, // Windows 上不找 /bin 下的
	} {
		if got := system(tc.goos, tc.getenv, tc.exists); got != tc.want {
			t.Errorf("system(%s) = %q，应为 %q", tc.goos, got, tc.want)
		}
	}
	t.Setenv("SHELL", "/opt/homebrew/bin/fish")
	if got := Default(); got != "/opt/homebrew/bin/fish" {
		t.Errorf("设了 $SHELL：Default() = %q", got)
	}
	t.Setenv("SHELL", "")
	if got := Default(); got == "" || got != System() {
		t.Errorf("没设 $SHELL：Default() = %q，System() = %q", got, System())
	}
}

// 输出超过上限只留开头、Truncated；命令照常跑完，退出码不受影响。
func TestRunCapsOutput(t *testing.T) {
	// 4 MB stdout、2 MB stderr，最后退出 3
	cmd := `head -c 4194304 /dev/zero | tr '\0' x; head -c 2097152 /dev/zero | tr '\0' y >&2; exit 3`
	res := Run(context.Background(), "/bin/sh", t.TempDir(), cmd, "", 30*time.Second, 1000)
	if len(res.Stdout) != 1000 || strings.Trim(res.Stdout, "x") != "" {
		t.Errorf("stdout 留了 %d 字节", len(res.Stdout))
	}
	if errText, ok := strings.CutSuffix(res.Stderr, "\n…"); !ok || len(errText) != MaxStderr || strings.Trim(errText, "y") != "" {
		t.Errorf("stderr 留了 %d 字节", len(res.Stderr))
	}
	if !res.Truncated || res.Exit != 3 {
		t.Errorf("Truncated=%v Exit=%d", res.Truncated, res.Exit)
	}
	small := Run(context.Background(), "/bin/sh", t.TempDir(), "cat", "abc", 30*time.Second, 1000)
	if small.Stdout != "abc" || small.Truncated || small.Exit != 0 {
		t.Errorf("小输出：%+v", small)
	}
}

// 命令退出了、留在后台的进程还占着 stdout / stderr（rc 文件里的 `agent &`）：按命令自己的退出码算，输出照收，不等那个进程。
func TestRunBackgroundChild(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		exit int
	}{{`sleep 5 & echo hi`, 0}, {`sleep 5 & echo hi; exit 3`, 3}} {
		start := time.Now()
		res := Run(context.Background(), "/bin/sh", t.TempDir(), tc.cmd, "", 30*time.Second, 1000)
		if res.Exit != tc.exit || res.Err != nil || res.Stdout != "hi\n" {
			t.Errorf("%s：%+v", tc.cmd, res)
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("%s：等了后台的进程 %v", tc.cmd, d)
		}
	}
}

// Missing 只在 shell 说找不到命令（退出码 127）时有，名字取 stderr 里最后一处“没找到”：login shell 的 rc 文件每次都打
// 一行“rbenv: command not found”时，命令自己出错（退出码 1）报的是它的错，不是缺 rbenv；真缺命令时报的是那条命令。
func TestRunMissing(t *testing.T) {
	rc := `echo "rbenv: command not found" >&2; `
	for _, tc := range []struct {
		name, cmd, want string
	}{
		{"命令自己出错", rc + `echo "syntax error" >&2; exit 1`, ""},
		{"zsh 那样的报错、退出码 1", rc + `echo "zsh:1: command not found: x" >&2; exit 1`, ""},
		{"真缺命令", rc + `no-such-formatter-xyz --flag`, "no-such-formatter-xyz"},
		{"zsh 那样的报错", `echo "zsh:1: command not found: gofumpt" >&2; exit 127`, "gofumpt"},
		{"fish 那样的报错", `echo "fish: Unknown command: ruff" >&2; exit 127`, "ruff"},
		{"127 但没认出", `exit 127`, "exit"},
	} {
		res := Run(context.Background(), "/bin/sh", t.TempDir(), tc.cmd, "", 30*time.Second, 1000)
		if res.Missing != tc.want {
			t.Errorf("%s：Missing=%q（退出码 %d，stderr %q），要 %q", tc.name, res.Missing, res.Exit, res.Stderr, tc.want)
		}
	}
}

// Quote / QuoteFor：以 '=' 或 '%' 开头的参数加引号（防 zsh EQUALS 与 fish 作业展开）；fish 单引号内转义 '\' 与 '\” 防注入。
func TestQuoteAndFish(t *testing.T) {
	for _, tc := range []struct{ in, posix, fish string }{
		{"plain.go", "plain.go", "plain.go"},
		{"=ls", "'=ls'", "'=ls'"},
		{"%self", "'%self'", "'%self'"},
		{"%1", "'%1'", "'%1'"},
		{"foo%bar", "foo%bar", "foo%bar"},
		{"a'b", `'a'\''b'`, `'a\'b'`},
		{`a\'$(id)`, `'a\'\''$(id)'`, `'a\\\'$(id)'`},
		{`trailing\`, `'trailing\'`, `'trailing\\'`},
		{"", "''", "''"},
		{"/tmp/a-b_c@1+2=3:4,5%", "/tmp/a-b_c@1+2=3:4,5%", "/tmp/a-b_c@1+2=3:4,5%"},
		{"/tmp/a b", "'/tmp/a b'", "'/tmp/a b'"},
		{"/tmp/$HOME", "'/tmp/$HOME'", "'/tmp/$HOME'"},
		{`/tmp/"q"`, `'/tmp/"q"'`, `'/tmp/"q"'`},
		{"/tmp/中文", "'/tmp/中文'", "'/tmp/中文'"},
		{"/tmp/*?[x]", "'/tmp/*?[x]'", "'/tmp/*?[x]'"},
	} {
		if got := Quote(tc.in); got != tc.posix {
			t.Errorf("Quote(%q) = %q，应为 %q", tc.in, got, tc.posix)
		}
		if got := QuoteFor("/opt/homebrew/bin/fish", tc.in); got != tc.fish {
			t.Errorf("QuoteFor(fish, %q) = %q，应为 %q", tc.in, got, tc.fish)
		}
		if got := QuoteFor("/bin/zsh", tc.in); got != tc.posix {
			t.Errorf("QuoteFor(zsh, %q) = %q，应为 %q", tc.in, got, tc.posix)
		}
	}
	// 在真实 /bin/sh 里跑一次带反斜杠和单引号的 Quote，确认输出原样、没有命令执行
	payload := `a\'$(echo PWNED)b`
	res := Run(context.Background(), "/bin/sh", t.TempDir(), "printf '%s' "+Quote(payload), "", 10*time.Second, 1000)
	if res.Exit != 0 || res.Stdout != payload {
		t.Errorf("sh 实测 Quote 失败：exit=%d out=%q (要 %q)", res.Exit, res.Stdout, payload)
	}
}

// 超时先发 SIGTERM（允许脚本优雅清理），不理会 SIGTERM 的随后会被 SIGKILL 杀掉。
func TestRunGracefulTermThenKill(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "got-term")
	// 捕获 SIGTERM 写标记文件后立即退出
	cmd := `trap 'echo ok > ` + Quote(marker) + `; exit 0' TERM; sleep 10`
	res := Run(context.Background(), "/bin/sh", dir, cmd, "", 200*time.Millisecond, 1000)
	if !res.Timeout && res.Exit != 0 {
		t.Fatalf("意外结果：%+v", res)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("超时前未收到 SIGTERM：%v", err)
	}

	// 忽略 SIGTERM 的子进程仍会在 killGrace 后被 SIGKILL 终止
	start := time.Now()
	res2 := Run(context.Background(), "/bin/sh", dir, `trap '' TERM; sleep 10`, "", 150*time.Millisecond, 1000)
	if !res2.Timeout {
		t.Errorf("忽略 SIGTERM 的命令应报 Timeout：%+v", res2)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("忽略 SIGTERM 的命令花了 %v 才结束", d)
	}
}

// TestNoLoginFlag：cmd / PowerShell / wsl 不加 -l（wsl -l 是列发行版就退出），带路径、带 .exe、大小写都认；
// bash、zsh、fish 这些照样加。
func TestNoLoginFlag(t *testing.T) {
	for _, s := range []string{"cmd", "CMD.EXE", `C:\Windows\System32\cmd.exe`, "pwsh", "powershell.exe",
		`C:\Program Files\PowerShell\7\pwsh.exe`, "wsl", "wsl.exe", `C:\Windows\System32\wsl.exe`} {
		if !NoLoginFlag(s) {
			t.Errorf("NoLoginFlag(%q) = false，要 true", s)
		}
	}
	for _, s := range []string{"bash", "/bin/zsh", `C:\Program Files\Git\bin\bash.exe`, "fish", "nu.exe", ""} {
		if NoLoginFlag(s) {
			t.Errorf("NoLoginFlag(%q) = true，要 false", s)
		}
	}
}
