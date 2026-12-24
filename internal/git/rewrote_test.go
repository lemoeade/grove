package git_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// Rewrote 说改写过了就会亮出"强制推送…"，说错了会推掉别人的提交。随机走提交、修改、退回、变基、推送、别人推送、抓取、拉取，
// 每步和记下来的比：说改写过时，远端多出来的每个提交都在这个分支上待过；远端停在这个分支待过的地方、两边又都有新的，就该说改写过。
func TestRewroteRandom(t *testing.T) {
	var said, quiet atomic.Int32 // 说改写过的步数；两边都有新的、可远端有别人的步数
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(4) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				rewroteRandom(t, rand.New(rand.NewPCG(seed, 9)), &said, &quiet)
			})
		}
	})
	if said.Load() < 5 || quiet.Load() < 5 {
		t.Errorf("没走全，换几个种子：说改写过 %d 次，两边都有别人的 %d 次", said.Load(), quiet.Load())
	}
}

func rewroteRandom(t *testing.T, rng *rand.Rand, said, quiet *atomic.Int32) {
	ctx, repo, n := context.Background(), testutil.NewRepo(t, "rw"), 0
	commit := func(who string) {
		n++
		repo.Write(fmt.Sprintf("%s%d.txt", who, n), "x\n")
		repo.Commit(fmt.Sprintf("%s %d", who, n))
	}
	commit("base")
	repo.Git("init", "-q", "--bare", "-b", "main", filepath.Join(repo.Root, ".git", "origin.git"))
	repo.Git("remote", "add", "origin", filepath.Join(repo.Root, ".git", "origin.git"))
	repo.Git("push", "-q", "-u", "origin", "main")
	list := func(args ...string) []string {
		return strings.Fields(repo.Git(append([]string{"rev-list"}, args...)...))
	}

	tips, held := map[string]bool{}, map[string]bool{} // 分支停过的地方；在分支上待过的提交
	for step := range 45 {
		what := ""
		switch depth := len(list("HEAD")); rng.IntN(9) {
		case 0, 1:
			what = "提交"
			commit("mine")
		case 2:
			what = "修改提交"
			n++
			repo.Git("commit", "-q", "--amend", "-m", fmt.Sprintf("amended %d", n))
		case 3:
			if depth > 2 {
				what = "退回一个"
				repo.Git("reset", "-q", "--hard", "HEAD~1")
			}
		case 4:
			what = "推送" // 不能快进的远端不收，什么都不变
			if len(list("HEAD..origin/main")) == 0 {
				repo.Git("push", "-q", "origin", "main")
			}
		case 5:
			what = "强制推送"
			repo.Git("push", "-q", "--force", "origin", "main")
		case 6:
			what = "别人推送" // 在远端的最后一个提交上接着做，不经过本地的 main
			repo.Git("switch", "-q", "--detach", "origin/main")
			commit("others")
			repo.Git("push", "-q", "origin", "HEAD:main")
			repo.Git("switch", "-q", "main")
		case 7:
			if len(list("origin/main..HEAD")) == 0 {
				what = "快进"
				repo.Git("merge", "-q", "--ff-only", "origin/main")
			}
		case 8:
			what = "变基到远端"
			repo.Git("rebase", "-q", "origin/main")
		}
		tip := repo.Git("rev-parse", "HEAD")
		tips[tip] = true
		for _, h := range list("HEAD") {
			held[h] = true
		}
		up, behind := repo.Git("rev-parse", "origin/main"), list("HEAD..origin/main")
		both := len(behind) > 0 && len(list("origin/main..HEAD")) > 0
		got := git.Rewrote(ctx, repo.Root)
		if got {
			said.Add(1)
			if i := slices.IndexFunc(behind, func(h string) bool { return !held[h] }); i >= 0 {
				t.Fatalf("第 %d 步 %s 以后：说改写过了，可远端有没见过的 %s", step, what, repo.Git("log", "-1", "--format=%h %s", behind[i]))
			}
		} else if both {
			quiet.Add(1)
		}
		if want := both && tips[up]; got != want {
			t.Fatalf("第 %d 步 %s 以后：改写过 %v，要 %v", step, what, got, want)
		}
		if x, err := git.ReadRefresh(ctx, repo.Root, true, nil); err != nil || x.Extra.Rewrote != got {
			t.Fatalf("第 %d 步 %s 以后：重读状态得到 %v（%v），现看是 %v", step, what, x.Extra.Rewrote, err, got)
		}
	}
}
