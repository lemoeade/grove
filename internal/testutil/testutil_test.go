package testutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// 临时仓库的形状是界面测试的前提：两个提交在 main、feature 多一个，a.txt 改了、u.txt 未跟踪。
func TestTempRepo(t *testing.T) {
	root, ws := TempRepo(t)
	if got := GitOut(t, root, "branch", "--show-current"); got != "main" {
		t.Errorf("当前分支 %q，要 main", got)
	}
	if got := GitOut(t, root, "rev-list", "--count", "main"); got != "2" {
		t.Errorf("main 上 %s 个提交，要 2", got)
	}
	if got := GitOut(t, root, "rev-list", "--count", "feature"); got != "3" {
		t.Errorf("feature 上 %s 个提交，要 3", got)
	}
	// GitOut 去掉了首尾空白，第一行开头的空格（未暂存的 " M"）也在内。
	st := GitOut(t, root, "status", "--porcelain")
	if !strings.Contains(st, "M a.txt") || !strings.Contains(st, "?? u.txt") {
		t.Errorf("status 不对:\n%s", st)
	}
	data, err := os.ReadFile(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), filepath.ToSlash(root)) {
		t.Errorf("工作区文件里没有仓库根: %s", data)
	}
}

// 第二次起照记下的写出来的仓库：和第一次搭的一样，各是各的，索引对得上磁盘（diff-files 不重读内容，对不上会多列文件）。
func TestTemplated(t *testing.T) {
	first, _ := TempRepo(t)
	again, _ := TempRepo(t)
	for _, args := range [][]string{{"status", "--porcelain"}, {"log", "--all", "--format=%H %D"}, {"diff-files", "--name-only"}, {"config", "--local", "--list"}, {"fsck"}} {
		if a, b := GitOut(t, first, args...), GitOut(t, again, args...); a != b {
			t.Errorf("git %v：第一次 %q，第二次 %q", args, a, b)
		}
	}
	(&Repo{t: t, Root: again}).Commit("只在第二个里")
	if third, _ := TempRepo(t); GitOut(t, first, "rev-parse", "HEAD") != GitOut(t, third, "rev-parse", "HEAD") {
		t.Error("第二个里的提交跑到别处了")
	}
}

// 一下接上的提交和一条条提交的一样：信息、时间、每个都改了文件，工作区干净；仓库里还没有提交、已经有了都行。
func TestCommitsAt(t *testing.T) {
	r := NewRepo(t, "at")
	at := func(i int) (string, time.Time) {
		return fmt.Sprintf("第 %d 个", i), time.Date(2025, 3, 1+i, 9, 0, 0, 0, time.UTC)
	}
	r.CommitsAt("a.txt", 2, at)
	r.CommitsAt("a.txt", 3, func(i int) (string, time.Time) { return at(i + 2) })
	want := "第 4 个 2025-03-05\n第 3 个 2025-03-04\n第 2 个 2025-03-03\n第 1 个 2025-03-02\n第 0 个 2025-03-01"
	if got := r.Git("log", "--format=%s %as", "--", "a.txt"); got != want {
		t.Errorf("历史:\n%s\n要:\n%s", got, want)
	}
	if st, now := r.Git("status", "--porcelain"), ReadFile(t, filepath.Join(r.Root, "a.txt")); st != "" || now != "第 4 个\n" {
		t.Errorf("工作区 %q，a.txt %q", st, now)
	}
}

// 临时仓库里的 git 命令返回了就没有它起的进程还在仓库里：git commit 默认起一个脱离出去的 git maintenance，
// 比 commit 晚退。记仓库的 readTree 紧接着列目录，列到 .git/objects/maintenance.lock 再去读，它已经被删了
// （CI 上见过三次）。第一次搭的和照记下的写出来的都一样。
func TestNoBackgroundGit(t *testing.T) {
	demo, _ := TempRepo(t)
	alpha, _, gamma, _ := ThreeRepos(t)
	for _, r := range []*Repo{NewRepo(t, "new"), {t: t, Root: demo}, alpha, gamma} {
		trace := filepath.Join(t.TempDir(), "trace")
		r.Write("x.txt", "x\n")
		r.Git("add", "-A")
		r.gitWith([]string{"GIT_TRACE2_EVENT=" + trace}, "commit", "-q", "-m", "x")
		data, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"name":"commit"`) {
			t.Fatalf("git 的记录里没有这次 commit：\n%s", data)
		}
		if strings.Contains(string(data), "maintenance") {
			t.Errorf("%s 里的 commit 起了 git maintenance：\n%s", filepath.Base(r.Root), data)
		}
	}
}

// 回调可以从别的 goroutine 排进来，Drain 在调用方 goroutine 上按顺序跑完。
func TestQueue(t *testing.T) {
	q := NewQueue()
	var got []int
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.Post(func() { got = append(got, i) })
		}()
	}
	wg.Wait()
	q.Drain()
	if len(got) != 10 {
		t.Fatalf("跑了 %d 个回调，要 10", len(got))
	}
}

// 从 git hook 里跑测试时 GIT_DIR / GIT_INDEX_FILE 设着：临时仓库上的 init / add / commit 还是落在临时仓库上，
// 指着的那个仓库一个提交也不多。localEnv 盖住本机 git rev-parse --local-env-vars 列的每一个。
func TestGitIgnoresLocalEnv(t *testing.T) {
	decoy := NewRepo(t, "decoy")
	decoy.Write("d.txt", "d\n")
	decoy.Commit("decoy")
	before := GitOut(t, decoy.Root, "rev-parse", "HEAD")
	gitDir := filepath.Join(decoy.Root, ".git")
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(gitDir, "index"))
	t.Setenv("GIT_WORK_TREE", decoy.Root)
	r := NewRepo(t, "real")
	r.Write("r.txt", "r\n")
	r.Commit("real")
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_INDEX_FILE")
	os.Unsetenv("GIT_WORK_TREE")
	if got := GitOut(t, decoy.Root, "rev-parse", "HEAD"); got != before {
		t.Errorf("GIT_DIR 指着的仓库被写了：HEAD %s → %s", before, got)
	}
	if got := GitOut(t, r.Root, "log", "--format=%s"); got != "real" {
		t.Errorf("临时仓库的历史 %q，要 real", got)
	}

	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range strings.Fields(string(out)) {
		if !slices.Contains(localEnv, k) {
			t.Errorf("localEnv 少了 %s", k)
		}
	}
}
