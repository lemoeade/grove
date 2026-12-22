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

// 用户的 git 配置改了 git log 的输出（log.showSignature 在哈希前面多印验签结果，i18n.logOutputEncoding 换了编码）时，
// 历史和上一次提交的信息照样读得对。
func TestLogIgnoresUserConfig(t *testing.T) {
	t.Parallel()
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("没有 ssh-keygen，签不了名")
	}
	key := filepath.Join(t.TempDir(), "key")
	if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	r := testutil.NewRepo(t, "signed")
	r.Git("config", "gpg.format", "ssh")
	r.Git("config", "user.signingkey", key+".pub")
	r.Git("config", "log.showSignature", "true")
	r.Git("config", "i18n.logOutputEncoding", "GBK")
	r.Git("commit", "-q", "-S", "--allow-empty", "-m", "签了名的")
	head := r.Git("rev-parse", "HEAD")
	cs, err := Log(context.Background(), r.Root, 0, 10, LogQuery{})
	if err != nil || len(cs) != 1 || cs[0].Hash != head || cs[0].Subject != "签了名的" {
		t.Errorf("历史 %+v %v", cs, err)
	}
	if h, msg := LastMessage(r.Root); h != head || msg != "签了名的" {
		t.Errorf("上一次提交 %q %q", h, msg)
	}
}

// 用户的 git 配置改了 git log 列哪些提交、引用怎么写时，历史照样读得对：log.decorate=full 把 main 写成 refs/heads/main，
// log.showRoot=false 让 --follow 跟丢加进这个文件的根提交，log.follow 让没要跟重命名的单个文件也跟（翻页对不上）。
func TestLogIgnoresLogConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := testutil.NewRepo(t, "logcfg")
	r.Write("a.txt", "1\n2\n3\n4\n")
	r.Commit("加 a")
	r.Git("mv", "a.txt", "b.txt")
	r.Git("commit", "-q", "-m", "改名")
	r.Write("b.txt", "1\n2\n3\n4\n5\n")
	r.Commit("改 b")
	subjects := func(q LogQuery) string {
		cs, _, err := LogNext(ctx, r.Root, 0, 10, q, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(cs) > 0 && !slices.Equal(cs[0].Refs, []string{"main"}) {
			t.Errorf("引用 %q", cs[0].Refs)
		}
		var ss []string
		for _, c := range cs {
			ss = append(ss, c.Subject)
		}
		return strings.Join(ss, " ")
	}
	for _, kv := range []string{"log.decorate=full", "log.showRoot=false", "log.follow=true"} {
		k, v, _ := strings.Cut(kv, "=")
		r.Git("config", k, v)
		if got := subjects(LogQuery{Path: "b.txt", Follow: true}); got != "改 b 改名 加 a" {
			t.Errorf("%s 跟着重命名：%s", kv, got)
		}
		if got := subjects(LogQuery{Path: "b.txt"}); got != "改 b 改名" {
			t.Errorf("%s 不跟重命名：%s", kv, got)
		}
		r.Git("config", "--unset", k)
	}
}
