package shellrun

import (
	"context"
	"strings"
	"testing"
	"time"
)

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
