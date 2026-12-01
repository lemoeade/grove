package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 丢弃这一块：补丁在问之前按问的那一块算好。问着的时候 diff 重读了（文件头上多了几行，Raw 换了），
// 点"丢弃"丢的还是问的那一块（git apply 按上下文挪到新位置），不会按旧行号在新内容上丢掉别的行。
func TestDiscardHunkAfterReread(t *testing.T) {
	repo := testutil.NewRepo(t, "hunk")
	lines := testutil.DemoLines()
	repo.Write("h.txt", strings.Join(lines, "\n")+"\n")
	repo.Commit("初始提交")
	lines[2], lines[29] = "第 3 行（改过）", "第 30 行（改过）"
	repo.Write("h.txt", strings.Join(lines, "\n")+"\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "h.txt"}, true)
	d := a.Ed().CurrentDoc()
	wait("diff", func() bool { return d.DiffModel != nil && len(d.DiffModel.Hunks()) == 2 })
	h := d.DiffModel.Hunks()[1]

	a.Ops().DiscardHunk(d, h)
	if q := a.Win().Confirming(); q == nil || !q.Danger {
		t.Fatalf("没先问：%+v", q)
	}
	// 问着的时候：别处在文件头上加了 5 行，diff 重读了
	moved := append(slices.Clone([]string{"甲", "乙", "丙", "丁", "戊"}), lines...)
	repo.Write("h.txt", strings.Join(moved, "\n")+"\n")
	d.Raw[1] = []byte(strings.Join(moved, "\n") + "\n")
	a.Win().Accept()
	wait("丢弃", idle(r))
	want := slices.Clone(moved)
	want[5+29] = "第 30 行"
	if got := readFile(t, repo.Root, "h.txt"); got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("丢的不是问的那一块:\n%s", got)
	}
}
