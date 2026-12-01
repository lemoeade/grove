package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// Grove 从设着 GIT_DIR / GIT_INDEX_FILE / GIT_WORK_TREE 的环境里起来（git hook、测试）：读写命令还是落在 root 那个仓库上，
// 不落到变量指着的仓库上。localEnv 盖住本机 git rev-parse --local-env-vars 列的每一个。
func TestLocalEnvIgnored(t *testing.T) {
	decoy := testutil.NewRepo(t, "decoy")
	decoy.Write("d.txt", "d\n")
	decoy.Commit("decoy")
	before := decoy.Git("rev-parse", "HEAD")
	r := testutil.NewRepo(t, "real")
	r.Write("a.txt", "a\n")
	r.Commit("base")
	r.Write("a.txt", "b\n")
	gitDir := filepath.Join(decoy.Root, ".git")
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(gitDir, "index"))
	t.Setenv("GIT_WORK_TREE", decoy.Root)
	ctx := context.Background()
	if _, err := RunOp(ctx, r.Root, "", "commit", "-q", "-am", "second"); err != nil {
		t.Fatal(err)
	}
	out, err := RunCtx(ctx, r.Root, "log", "--format=%s")
	if err != nil {
		t.Fatal(err)
	}
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_INDEX_FILE")
	os.Unsetenv("GIT_WORK_TREE")
	if got := strings.TrimSpace(string(out)); got != "second\nbase" {
		t.Errorf("root 的历史 %q", got)
	}
	if got := decoy.Git("rev-parse", "HEAD"); got != before {
		t.Errorf("GIT_DIR 指着的仓库被写了：HEAD %s → %s", before, got)
	}

	vars, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range strings.Fields(string(vars)) {
		if !slices.Contains(localEnv, k) {
			t.Errorf("localEnv 少了 %s", k)
		}
	}
	if got := dropLocal([]string{"PATH=/bin", "GIT_DIR=/x", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c", "GIT_SSH_COMMAND=ssh"}); !slices.Equal(got, []string{"PATH=/bin", "GIT_SSH_COMMAND=ssh"}) {
		t.Errorf("dropLocal: %q", got)
	}
}
