package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 选中的文件名加起来超过一条命令的参数上限（macOS 1 MB，一万来个文件就到了）：暂存、取消暂存、从贮藏里取、丢弃和删除、
// 硬重置前数会盖掉的文件都照样做得了。文件少、名字长，免得测试建上万个文件。
func TestManyPaths(t *testing.T) {
	const n = 1250 // 每个 890 字节
	repo := testutil.NewRepo(t, "many")
	dir := strings.Repeat(strings.Repeat("d", 230)+"/", 3)
	name := func(kind string, i int) string {
		return fmt.Sprintf("%s%s%04d%s", dir, kind, i, strings.Repeat("x", 190))
	}
	write := func(kind, text string) {
		for i := range n {
			repo.Write(name(kind, i), text)
		}
	}
	write("a", "1\n")
	repo.Commit("base")
	base := commitNamed(t, repo.Root, "base")
	write("a", "2\n")
	repo.Git("stash", "push", "-q")
	write("a", "3\n")
	write("new", "new\n")
	a, r, wait := dailyApp(t, repo)
	if r.Status.Unstaged != n || r.Status.Untracked != n {
		t.Fatalf("改了 %d，未跟踪 %d", r.Status.Unstaged, r.Status.Untracked)
	}
	rows := func() (out []ChangeRow) {
		for _, ch := range r.Status.Changes {
			out = append(out, ChangeRow{Kind: RowChange, Repo: r, Change: ch})
		}
		return out
	}
	done := func(what string) {
		t.Helper()
		wait(what, idle(r))
		if a.Win().Alerting() != nil {
			t.Fatalf("%s：%.300s", what, a.Win().AlertShown().Msg)
		}
	}

	a.Git().StageChanges(rows())
	done("暂存")
	if r.Status.Staged != 2*n {
		t.Fatalf("暂存了 %d", r.Status.Staged)
	}
	a.Git().UnstageChanges(rows())
	done("取消暂存")
	if r.Status.Staged != 0 || r.Status.Count != 2*n {
		t.Fatalf("还暂存着 %d，一共 %d", r.Status.Staged, r.Status.Count)
	}
	files, err := git.StashFiles(t.Context(), repo.Root, r.Extra.Stashes[0])
	if err != nil {
		t.Fatal(err)
	}
	a.Git().ApplyStashFiles(r, files)
	a.Win().Accept()
	done("应用贮藏里的文件")
	if got := readFile(t, repo.Root, name("a", n-1)); got != "2\n" {
		t.Fatalf("没从贮藏里取出来：%q", got)
	}
	a.Git().DiscardChanges(rows())
	a.Win().Accept()
	done("丢弃")
	if r.Status.Count != 0 {
		t.Fatalf("还有 %d 项", r.Status.Count)
	}

	repo.Git("rm", "-q", "-r", "--cached", ".")
	repo.Write(".gitignore", "*\n")
	repo.Git("add", "-f", ".gitignore")
	repo.Git("commit", "-q", "-m", "不跟踪了")
	write("a", "3\n")
	refresh(a, r, wait)
	a.Ops().ResetTo(r, base, ResetHard)
	wait("数完", func() bool { return a.Win().Confirming() != nil || a.Win().Alerting() != nil })
	if a.Win().Alerting() != nil {
		t.Fatalf("数会盖掉的文件：%.300s", a.Win().AlertShown().Msg)
	}
	if !strings.Contains(a.Win().Confirming().Message, fmt.Sprintf("%d 个没跟踪的文件", n)) {
		t.Errorf("问话 %.300q", a.Win().Confirming().Message)
	}
}
