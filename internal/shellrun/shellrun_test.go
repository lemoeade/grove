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
