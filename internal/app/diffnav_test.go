package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// manyLines 是 n 行，每行末尾写着它是第几行；changed 里的那几行（从 0 起）改过。
func manyLines(n int, changed ...int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("line " + strconv.Itoa(i))
		for _, c := range changed {
			if c == i {
				b.WriteString(" changed")
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// 一处处改动走到头接着去下一个文件（J），往回是上一个文件的最后一处（K）：跨仓库，没有文字可看的文件也停一下，键盘跟着过去，
// Git 栏滚到那一行；整串的两头、比较两个文件时停在原处，说一声。
func TestHunkWalk(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("alpha.txt", manyLines(40))
	alpha.Write("bin.dat", "a\x00b")
	alpha.Commit("长一点")
	alpha.Write("alpha.txt", manyLines(40, 3, 30))
	alpha.Write("bin.dat", "a\x00c")
	alpha.Write("notes2.md", "未跟踪\n") // notes.md 刚才一起提交了
	a, wait := newTestApp(t, ws)
	a.Repos().RefreshAll(WhyOpen)
	for _, r := range a.Ws.Repos {
		wait("读 "+r.Name, idle(r))
	}
	r := a.Ws.Repos[0]
	loaded := func() bool { return !a.Ed().CurrentDoc().Loading }
	step := func(dir int, want string) *docs.Doc {
		t.Helper()
		a.Ops().GoToHunk(a.Ed().CurrentDoc(), dir)
		wait("读 "+want, loaded)
		d := a.Ed().CurrentDoc()
		if d.Change.Path != want {
			t.Fatalf("该在 %s，在 %s", want, d.Change.Path)
		}
		return d
	}

	a.Ed().OpenDiff(r, git.Change{Kind: git.Unstaged, Code: 'M', Path: "alpha.txt"}, false)
	d := a.Ed().CurrentDoc()
	wait("读 alpha.txt", loaded)
	m := d.DiffModel
	d.Loading, d.DiffModel = true, nil // 还没读出来：不知道里面有几处，不走
	a.Ops().GoToHunk(d, 1)
	if a.Ed().CurrentDoc() != d || a.Ops().CanGoToHunk(d, 1) {
		t.Error("没读出来就走了")
	}
	d.Loading, d.DiffModel = false, m
	if cur, n, inside := HunkPos(d); cur != 0 || n != 2 || !inside {
		t.Fatalf("打开该在第 1 处：%d / %d %v", cur, n, inside)
	}
	if a.Ops().CanGoToHunk(d, -1) {
		t.Error("整串的第一处：上一处该灰")
	}
	a.Ops().GoToHunk(d, -1)
	if a.Ed().CurrentDoc() != d || a.Ws.saying.Text != "已经是第一处改动" {
		t.Errorf("该停在原处：%q", a.Ws.saying.Text)
	}
	step(1, "alpha.txt")
	if cur, _, _ := HunkPos(d); cur != 1 {
		t.Fatalf("该在第 2 处：%d", cur)
	}
	if !a.Ops().CanGoToHunk(d, 1) {
		t.Error("后面还有文件：下一处该能点")
	}

	a.Win().TakeFocus(FocusEditor)
	step(1, "bin.dat")
	if !a.Win().TakeFocus(FocusEditor) {
		t.Error("键盘没跟过去")
	}
	if req, ok := a.Win().TakeListReq(ListChanges, false); !ok || req.Op != ScrollIntoView || req.Row != a.Git().GitSelRow() || a.Git().GitRows()[req.Row].Change.Path != "bin.dat" {
		t.Errorf("Git 栏该滚到 bin.dat：%+v %v", req, ok)
	}
	step(1, "notes2.md")
	d = step(1, "beta.go") // 另一个仓库
	if line, ok := d.TakeHunkFocus(); !ok || line != 3 {
		t.Errorf("该停在第一处：第 %d 行 %v", line, ok)
	}
	if a.Ops().CanGoToHunk(d, 1) {
		t.Error("整串的最后一处：下一处该灰")
	}
	a.Ops().GoToHunk(d, 1)
	if a.Ed().CurrentDoc() != d || a.Ws.saying.Text != "已经是最后一处改动" {
		t.Errorf("该停在原处：%q", a.Ws.saying.Text)
	}
	step(-1, "notes2.md")
	step(-1, "bin.dat")
	d = step(-1, "alpha.txt")
	if line, ok := d.TakeHunkFocus(); !ok || line != 31 {
		t.Errorf("往回该停在最后一处：第 %d 行 %v", line, ok)
	}

	// ⌥J 换到开着的文件：停在上次看的地方，不跳
	a.Ops().StepFile(1)
	wait("读", loaded)
	a.Ops().StepFile(-1)
	wait("读", loaded)
	if d = a.Ed().CurrentDoc(); d.HunkEnd != 0 {
		t.Error("⌥J 不该当成一处处走过来的")
	}
}

// 某次提交的文件还没读过时也能走，读完了再去；历史里选着这个文件的话，选中跟着走、滚出来。
func TestHunkWalkCommit(t *testing.T) {
	r0 := testutil.NewRepo(t, "r")
	r0.Write("a.txt", "a\n")
	r0.Commit("一")
	r0.Write("a.txt", "a2\n")
	r0.Write("b.txt", "b\n")
	r0.Write("c.txt", "c\n")
	r0.Commit("二")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshAll(WhyOpen)
	wait("读状态", idle(r))
	top, base := r0.Git("rev-parse", "HEAD"), r0.Git("rev-parse", "HEAD~1")
	cur := func() *docs.Doc { return a.Ed().CurrentDoc() }
	a.Ed().OpenDiff(r, git.Change{Kind: git.InCommit, Commit: top, Parent: base, Path: "a.txt", Code: 'M'}, false)
	wait("读 a.txt", func() bool { return !cur().Loading })
	if !a.Ops().CanGoToHunk(cur(), 1) {
		t.Error("还没读过那次提交的文件：当还有")
	}
	a.Ops().GoToHunk(cur(), 1)
	wait("读完再走", func() bool { return cur().Change.Path == "b.txt" && !cur().Loading })
	if cur().HunkEnd != 1 || !a.Win().TakeFocus(FocusEditor) {
		t.Error("读完再走的也该停在第一处、带上键盘")
	}

	a.Hist().LoadHistory(r, true)
	wait("历史", func() bool { return len(HistOf(r).Commits) == 2 })
	a.Hist().ToggleCommit(r, top)
	wait("展开", func() bool { return len(a.Hist().RowFiles(HistKey{Kind: HistFile, Repo: r, Hash: top})) == 3 })
	a.Hist().Pick(ListHistory, r, HistKey{Kind: HistFile, Repo: r, Hash: top, Path: "b.txt"})
	wait("读 b.txt", func() bool { return !cur().Loading })
	a.Ops().GoToHunk(cur(), 1)
	k := a.Hist().Picked(ListHistory, r)
	if cur().Change.Path != "c.txt" || k.Path != "c.txt" {
		t.Errorf("在 %s，历史里选着 %s", cur().Change.Path, k.Path)
	}
	if req, ok := a.Win().TakeListReq(ListHistory, false); !ok || HistRows(r)[req.Row] != k {
		t.Errorf("历史该滚到 c.txt：%+v %v", req, ok)
	}
	wait("读 c.txt", func() bool { return !cur().Loading })
	if a.Ops().CanGoToHunk(cur(), 1) {
		t.Error("那次提交的最后一个文件：下一处该灰")
	}
}
