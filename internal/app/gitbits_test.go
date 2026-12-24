package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// pickGit 像列表那样把 Git 栏的选中换成第 i 行（单击、方向键）。
func pickGit(a *App, i int, how GitPick) {
	k := rowKey(a.Git().GitRows(), i)
	a.Ws.Git.Chosen.Clear()
	a.Ws.Git.Chosen.Add(k)
	a.Git().PickGitRow(k, how)
}

// gitRow 是 Git 栏里第一个 match 的行，没有为 -1。
func gitRow(a *App, match func(ChangeRow) bool) int {
	return slices.IndexFunc(a.Git().GitRows(), match)
}

// 贮藏展开看文件：展开时先是"读取中…"，读完一个文件一行（未跟踪的接在后面）；单击文件在预览 Diff 里看、
// 选中跟着它；键盘走到贮藏上只停住，回车展开 / 收起；空的贮藏写一句；这条贮藏没了（丢弃）就收起来。
func TestStashExpand(t *testing.T) {
	repo := testutil.NewRepo(t, "stash")
	repo.Write("a.txt", "1\n2\n")
	repo.Commit("base")
	repo.Write("a.txt", "1\n二\n")
	repo.Write("new.txt", "n\n")
	repo.Git("stash", "push", "-q", "-u", "-m", "两个文件")
	repo.Write("a.txt", "x\n")
	repo.Git("add", "a.txt")
	repo.Write("a.txt", "1\n2\n") // 暂存了改动、工作区又改回去：贮藏的工作区和 HEAD 一样
	repo.Git("stash", "push", "-q", "-m", "空的")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	showGroups(a)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	if len(r.Extra.Stashes) != 2 {
		t.Fatalf("贮藏 %+v", r.Extra.Stashes)
	}
	a.Git().ToggleGitRepo(r)
	a.Git().ToggleGitGroup(r, GroupStash)
	two := r.Extra.Stashes[1]
	stashRow := func(s git.Stash) int {
		return gitRow(a, func(cr ChangeRow) bool { return cr.Kind == RowStash && cr.Stash.Hash == s.Hash })
	}
	i := stashRow(two)
	if i < 0 {
		t.Fatalf("没有贮藏行: %+v", a.Git().GitRows())
	}

	// 键盘走上来：只停住、不展开
	pickGit(a, i, PickKeys)
	if len(PanelOf(r).StashOpen) != 0 || a.Git().GitSelRow() != i {
		t.Fatalf("键盘走到贮藏上不该展开: open %v sel %d", PanelOf(r).StashOpen, a.Git().GitSelRow())
	}
	a.Git().syncChangeSel()
	if a.Git().GitSelRow() != i {
		t.Errorf("选中应停在贮藏上: %d", a.Git().GitSelRow())
	}
	// 回车展开：先是"读取中…"
	a.Git().PickGitRow(a.Git().GitSel(), PickEnter)
	if !PanelOf(r).StashOpen[two.Hash] || !stashLoading(r, two.Hash) {
		t.Fatalf("回车应展开: %v", PanelOf(r).StashOpen)
	}
	if rows := a.Git().GitRows(); rows[i+1].Kind != RowNote || rows[i+1].Title != "读取中…" {
		t.Errorf("读的时候: %+v", rows[i+1])
	}
	wait("读贮藏的文件", stashRead(r, two.Hash))
	rows := a.Git().GitRows()
	var paths []string
	for _, cr := range rows[i+1:] {
		if cr.Kind != RowStashFile {
			break
		}
		paths = append(paths, cr.Change.Path)
	}
	if !slices.Equal(paths, []string{"a.txt", "new.txt"}) {
		t.Fatalf("贮藏下面的文件: %q", paths)
	}
	if a.Git().GitSelRow() != i {
		t.Errorf("展开后选中还应在贮藏上: %d", a.Git().GitSelRow())
	}
	// 再回车：收起 / 展开
	a.Git().PickGitRow(a.Git().GitSel(), PickEnter)
	if PanelOf(r).StashOpen[two.Hash] {
		t.Fatal("展开着的贮藏上，回车没收起")
	}
	a.Git().PickGitRow(a.Git().GitSel(), PickEnter)
	wait("再展开", stashRead(r, two.Hash))

	// 单击贮藏里的文件：预览 Diff（InCommit，和贮藏时的 HEAD 比），选中跟着它
	pickGit(a, i+2, PickClick)
	d := a.Ed().CurrentDoc()
	if d == nil || d.Kind != docs.Diff || d.Change.Kind != git.InCommit || d.Change.Path != "new.txt" || d.Pinned {
		t.Fatalf("应在预览里看 new.txt: %+v", d)
	}
	a.Git().syncChangeSel()
	if a.Git().GitSelRow() != i+2 {
		t.Errorf("选中应跟着贮藏里的文件: %d", a.Git().GitSelRow())
	}

	// 空的贮藏：再展开另一条（先开的那条还开着），写一句
	empty := r.Extra.Stashes[0]
	a.Git().ToggleStash(r, empty)
	wait("读空的贮藏", stashRead(r, empty.Hash))
	j := stashRow(empty)
	if rows := a.Git().GitRows(); rows[j+1].Kind != RowNote || rows[j+1].Title != "这条贮藏是空的" {
		t.Errorf("空的贮藏: %+v", rows[j+1])
	}
	if !PanelOf(r).StashOpen[two.Hash] || gitRow(a, func(cr ChangeRow) bool { return cr.Kind == RowStashFile && cr.Change.Path == "new.txt" }) < 0 {
		t.Errorf("展开另一条不该收起先开的: %v", PanelOf(r).StashOpen)
	}
	// 键在一个仓库段里不重：几条说明（没有未提交的变更、这条贮藏是空的；两条同时在读时两句"读取中…"）
	uniq := func(what string) {
		keys := map[any]bool{}
		for _, cr := range a.Git().GitRows() {
			if keys[cr.Key()] {
				t.Errorf("%s: 重复的键 %+v", what, cr.Key())
			}
			keys[cr.Key()] = true
		}
	}
	uniq("读完")
	read := PanelOf(r).StashFiles
	PanelOf(r).StashFiles = nil
	PanelOf(r).ver++
	if n := len(slices.DeleteFunc(slices.Clone(a.Git().GitRows()), func(cr ChangeRow) bool { return cr.Title != "读取中…" })); n != 2 {
		t.Errorf("两条都在读应各有一句读取中…: %d", n)
	}
	uniq("都在读")
	PanelOf(r).StashFiles = read
	PanelOf(r).ver++
	// 收起再展开：读过的不再读，文件马上就在
	a.Git().ToggleStash(r, two)
	a.Git().ToggleStash(r, two)
	if stashLoading(r, two.Hash) || gitRow(a, func(cr ChangeRow) bool { return cr.Kind == RowStashFile && cr.Change.Path == "new.txt" }) < 0 {
		t.Error("再展开读过的贮藏应马上有文件")
	}

	// 丢掉展开着的那条：重读后收起
	repo.Git("stash", "drop", "-q", "stash@{0}")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", func() bool { return idle(r)() && len(r.Extra.Stashes) == 1 })
	if PanelOf(r).StashOpen[empty.Hash] || PanelOf(r).StashFiles[empty.Hash] != nil || !PanelOf(r).StashOpen[two.Hash] {
		t.Errorf("丢掉的应收起、别的还开着: %v", PanelOf(r).StashOpen)
	}
	// 剩下那条再点一次收起
	a.Git().ToggleStash(r, two)
	if len(PanelOf(r).StashOpen) != 0 || gitRow(a, func(cr ChangeRow) bool { return cr.Kind == RowStashFile }) >= 0 {
		t.Error("再点应收起")
	}
}

// 比较两个提交：起点标在晚的提交上也按时间早的在前（同一时间的照点的顺序）；比较段在"未提交的改动"下面，
// 读完一个文件一行（Commit 是终点、Parent 是起点）；点文件开 Diff，和提交自己的同一个文件是两个标签；收起时选中落回标题；× 清掉。
func TestCompareCommits(t *testing.T) {
	repo := testutil.NewRepo(t, "cmp")
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	repo.Write("a.txt", "1\n2\n")
	repo.Write("b.txt", "b\n")
	repo.CommitAt("A", t0)
	repo.Write("a.txt", "1\n二\n")
	repo.CommitAt("B", t0.Add(time.Hour))
	repo.Write("a.txt", "1\n二\n3\n")
	repo.Write("c.txt", "c\n")
	repo.Git("rm", "-q", "b.txt")
	repo.CommitAt("C", t0.Add(time.Hour)) // 和 B 同一时间
	a, r, wait := dailyApp(t, repo)
	a.Hist().SetHistAll(true)
	a.Hist().LoadHistory(r, true)
	h := HistOf(r)
	wait("历史", func() bool { return h.Loaded && !h.Loading })
	if len(h.Commits) != 3 {
		t.Fatalf("提交 %+v", h.Commits)
	}
	cC, cB, cA := h.Commits[0], h.Commits[1], h.Commits[2]

	a.Hist().MarkCompareFrom(r, cC)
	if h.CompareFrom == nil || h.CompareFrom.Hash != cC.Hash || !strings.Contains(a.Ws.saying.Text, cC.Short) {
		t.Fatalf("起点 %+v toast %q", h.CompareFrom, a.Ws.saying.Text)
	}
	h.Sel = commitKey(r, 0) // 选着 C
	a.Hist().CompareCommits(r, cC, cA)
	if a.W.Lay.HistAll {
		t.Error("比较时应换到当前仓库视图")
	}
	cp := h.Compare
	if cp == nil || cp.From.Hash != cA.Hash || cp.To.Hash != cC.Hash || !cp.Loading || !cp.Open {
		t.Fatalf("比较 %+v", cp)
	}
	if rows := HistRows(r); rows[0].Kind != HistCompare || h.Sel != commitKey(r, 0) {
		t.Errorf("读的时候: 行 %v 选中 %v", rows, h.Sel)
	}
	wait("比较", func() bool { return !cp.Loading })
	var paths []string
	for _, f := range cp.Files {
		paths = append(paths, string(f.Code)+" "+f.Path)
		if f.Commit != cC.Hash || f.Parent != cA.Hash || !f.Range || f.Kind != git.InCommit {
			t.Errorf("比较的文件 %+v", f)
		}
	}
	if !slices.Equal(paths, []string{"M a.txt", "D b.txt", "A c.txt"}) {
		t.Fatalf("A → C 改了: %q", paths)
	}
	if f := cp.Files[0]; f.Add != 2 || f.Del != 1 {
		t.Errorf("a.txt 的行数 +%d −%d", f.Add, f.Del)
	}
	rows := HistRows(r)
	if len(rows) != 1+3+1+3 || rows[1].Kind != HistCompareFile || rows[1].Path != "a.txt" || rows[5] != commitKey(r, 0) || h.Sel != rows[5] {
		t.Fatalf("读完: 行 %v 选中 %v", rows, h.Sel)
	}

	// 点比较里的 a.txt：预览 Diff；再展开 C 点它自己的 a.txt：是另一个标签
	a.Hist().Pick(ListHistory, r, rows[1])
	d := a.Ed().CurrentDoc()
	if d == nil || d.Kind != docs.Diff || !d.Change.Range || d.Key().Parent != cA.Hash || d.Where() != "a.txt @ "+cA.Short+" → "+cC.Short {
		t.Fatalf("比较的 Diff %+v", d)
	}
	a.Ed().OpenDiff(r, cp.Files[0], true)
	a.Hist().Pick(ListHistory, r, rows[5])
	a.Hist().ToggleCommit(r, cC.Hash)
	wait("C 的文件", func() bool { return len(h.Exp.files[cC.Hash]) > 0 })
	a.Ed().OpenDiff(r, h.Exp.files[cC.Hash][0], true)
	var keys []docs.Key
	for _, d := range a.Ed().AllDocs() {
		if d.Kind == docs.Diff {
			keys = append(keys, d.Key())
		}
	}
	if len(keys) != 2 || keys[0] == keys[1] || keys[1].Parent != cB.Hash {
		t.Errorf("比较的和提交自己的 a.txt 应是两个标签: %+v", keys)
	}

	// 选着比较里的文件时收起：落在标题上；标题只是选中，不切
	h.Sel, a.Ws.Hist.AllSel = rows[3], commitKey(r, 1)
	a.Hist().ToggleCompare(r)
	if cp.Open || h.Sel != rows[0] || a.Ws.Hist.AllSel != commitKey(r, 1) {
		t.Errorf("收起后 open %v 选中 %v、%v", cp.Open, h.Sel, a.Ws.Hist.AllSel)
	}
	a.Hist().Pick(ListHistory, r, rows[0])
	if cp.Open {
		t.Error("方向键走到标题上不该展开")
	}
	a.Hist().ToggleCompare(r)

	// 同一时间的照点的顺序
	a.Hist().CompareCommits(r, cC, cB)
	if c := h.Compare; c.From.Hash != cC.Hash || c.To.Hash != cB.Hash {
		t.Errorf("同一时间应照点的顺序: %s → %s", c.From.Short, c.To.Short)
	}
	if h.Sel != HistRows(r)[0] {
		t.Errorf("换一次比较，选着比较段的应落在标题上: %v", h.Sel)
	}
	wait("比较 C → B", func() bool { return !h.Compare.Loading })
	if fs := h.Compare.Files; len(fs) != 3 || fs[0].Path != "a.txt" || fs[0].Add != 0 || fs[0].Del != 1 || fs[1].Code != 'A' {
		t.Errorf("C → B: %+v", fs)
	}

	// × 清掉；起点留着
	h.Sel = HistRows(r)[2]
	a.Hist().ClearCompare(r)
	if h.Compare != nil || h.Sel != (HistKey{}) || len(HistRows(r)) != 1+3+len(h.Exp.files[cC.Hash]) || h.CompareFrom == nil {
		t.Errorf("清掉后 compare %v 选中 %v 行 %v", h.Compare, h.Sel, HistRows(r))
	}

	// 读不了：弹错、不留比较段
	a.Hist().CompareCommits(r, git.Commit{Hash: strings.Repeat("0", 40), Short: "0000000"}, cC)
	wait("比较失败", func() bool { return a.Win().Alerting() != nil })
	if h.Compare != nil || !strings.Contains(a.Win().AlertShown().Title, "比较提交失败") {
		t.Errorf("失败后 compare %v alert %q", h.Compare, a.Win().AlertShown().Title)
	}
}

// chooseGitRows 像列表那样选中 Git 栏里这些路径的变更行（⌘点）：光标停在最后一个上。
func chooseGitRows(t *testing.T, a *App, paths ...string) {
	t.Helper()
	rows := a.Git().GitRows()
	a.Ws.Git.Chosen.Clear()
	for _, p := range paths {
		i := rowIndex(t, rows, p)
		a.Ws.Git.Chosen.Add(rows[i].Key())
		a.Ws.Git.Sel = rows[i].Key()
	}
}

func changePaths(rows []ChangeRow) []string {
	out := make([]string, len(rows))
	for i, cr := range rows {
		out[i] = cr.Repo.Name + ":" + cr.Change.Path
	}
	return out
}

// Git 栏多选：选中的变更按显示顺序、只算变更行；选了好几行时点击不预览，
// 重读状态不打断多选，换了标签、Esc 就收回到当前标签那一行；右键选中里的一行作用于全部，没选中的只对它。
func TestChosenChanges(t *testing.T) {
	a, wait, alpha, beta, _, _ := threeApp(t)
	rows := a.Git().GitRows()
	note := rowIndex(t, rows, "notes.md")
	pickGit(a, note, PickClick) // 先单击 notes.md：预览，选中就是它
	if len(a.Ws.Editor.Docs) != 1 || a.Ws.Git.Chosen.Len() != 1 || !a.Ws.Git.Chosen.Has(rows[note].Key()) {
		t.Fatalf("单击后 docs %d chosen %d", len(a.Ws.Editor.Docs), a.Ws.Git.Chosen.Len())
	}
	preview := a.Ed().CurrentDoc()

	chooseGitRows(t, a, "beta.go", "alpha.txt", "notes.md")
	group := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowGroup })
	a.Ws.Git.Chosen.Add(rows[group].Key()) // ⇧点一段会把分组标题也选上
	a.Git().PickGitRow(a.Git().GitSel(), PickClick)
	if len(a.Ws.Editor.Docs) != 1 || a.Ed().CurrentDoc() != preview {
		t.Fatalf("多选时点击预览了: %d 个标签", len(a.Ws.Editor.Docs))
	}
	if got := changePaths(a.Git().ChosenChanges()); !slices.Equal(got, []string{"alpha:alpha.txt", "alpha:notes.md", "beta:beta.go"}) {
		t.Fatalf("ChosenChanges %v", got)
	}
	if got := a.Git().MenuChanges(rows[rowIndex(t, rows, "alpha.txt")]); len(got) != 3 {
		t.Errorf("右键选中里的一行作用于 %d 项", len(got))
	}
	a.Repos().RefreshRepo(alpha, WhyManual)
	a.Repos().RefreshRepo(beta, WhyManual)
	wait("重读", func() bool { return idle(alpha)() && idle(beta)() })
	if a.Ws.Git.Chosen.Len() != 4 || len(a.Git().ChosenChanges()) != 3 {
		t.Fatalf("重读状态后多选只剩 %d", a.Ws.Git.Chosen.Len())
	}
	a.Git().ClearGitChosen()
	if a.Ws.Git.Chosen.Len() != 1 || !a.Ws.Git.Chosen.Has(rows[note].Key()) || a.Git().GitSelRow() != note {
		t.Fatalf("Esc 后 chosen %d sel %d（应回到 %d）", a.Ws.Git.Chosen.Len(), a.Git().GitSelRow(), note)
	}

	// ⌘点把光标那行取消了：不预览
	chooseGitRows(t, a, "alpha.txt")
	a.Git().PickGitRow(rows[rowIndex(t, rows, "beta.go")].Key(), PickClick)
	if a.Ed().CurrentDoc() != preview || !a.Ws.Git.multi {
		t.Errorf("取消光标那行后预览了")
	}
	if got := a.Git().MenuChanges(rows[rowIndex(t, rows, "alpha.txt")]); len(got) != 1 {
		t.Errorf("只选了一行时右键应只对它")
	}
	// 换了标签：多选收回到当前标签那一行
	chooseGitRows(t, a, "alpha.txt", "beta.go")
	a.Git().PickGitRow(a.Git().GitSel(), PickClick)
	a.Ed().OpenFile(alpha, "alpha.txt", true)
	wait("文件", func() bool { return !a.Ed().CurrentDoc().Loading })
	if a.Ws.Git.Chosen.Len() != 0 || a.Git().GitSelRow() != -1 {
		t.Errorf("换了标签后还选着 %d 行（sel %d）", a.Ws.Git.Chosen.Len(), a.Git().GitSelRow())
	}

	// 键盘走到段头、提交框上跳到下一个能停的（分组标题能停）：选中跟过去
	head := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowRepo && cr.Repo == beta })
	a.Ws.Git.Sel = rows[note].Key()
	pickGit(a, head, PickKeys)
	g := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowGroup && cr.Repo == beta })
	if a.Git().GitSelRow() != g || !a.Ws.Git.Chosen.Has(rows[g].Key()) || a.Ws.Git.Chosen.Len() != 1 {
		t.Errorf("键盘跳过段头后 sel %d chosen %d（分组标题在 %d）", a.Git().GitSelRow(), a.Ws.Git.Chosen.Len(), g)
	}
}

// 多选暂存：跨仓库，每个仓库一条 git add，未跟踪的也加。
func TestStageChosen(t *testing.T) {
	a, wait, alpha, beta, _, _ := threeApp(t)
	chooseGitRows(t, a, "alpha.txt", "notes.md", "beta.go")
	a.Git().StageChanges(a.Git().ChosenChanges())
	wait("暂存", func() bool { return idle(alpha)() && idle(beta)() })
	if alpha.Status.Staged != 2 || alpha.Status.Unstaged+alpha.Status.Untracked != 0 || beta.Status.Staged != 1 {
		t.Fatalf("暂存后 alpha %+v beta %+v", alpha.Status, beta.Status)
	}
	if got := outputsFor(a, "alpha"); len(got) != 1 || got[0] != "$ git add -A -- alpha.txt notes.md" {
		t.Errorf("alpha 的输出 %q", got)
	}
}

// 多选取消暂存：已暂存的一个仓库一条 git restore --staged；没暂存的不动。
func TestUnstageChosen(t *testing.T) {
	a, wait, alpha, beta, _, roots := threeApp(t)
	roots[0].Git("add", "alpha.txt")
	roots[1].Git("add", "beta.go")
	a.Repos().RefreshRepo(alpha, WhyManual)
	a.Repos().RefreshRepo(beta, WhyManual)
	wait("重读", func() bool { return idle(alpha)() && idle(beta)() })
	chooseGitRows(t, a, "alpha.txt", "notes.md", "beta.go")
	rows := a.Git().ChosenChanges()
	if n := CountChanges(rows, CanUnstage); n != 2 {
		t.Fatalf("能取消暂存的 %d 项", n)
	}
	a.Git().UnstageChanges(rows)
	wait("取消暂存", func() bool { return idle(alpha)() && idle(beta)() })
	if alpha.Status.Staged+beta.Status.Staged != 0 || alpha.Status.Unstaged != 1 || alpha.Status.Untracked != 1 || beta.Status.Unstaged != 1 {
		t.Fatalf("取消暂存后 alpha %+v beta %+v", alpha.Status, beta.Status)
	}
}

// 取消暂存一个已暂存的重命名：原路径的删除一起取消，不留"删了 a、b 没跟踪"的一半；没选中的重命名不动。
func TestUnstageRename(t *testing.T) {
	a, wait, _, beta, _, roots := threeApp(t)
	roots[1].Write("other.go", "package other\n")
	roots[1].Commit("other")
	roots[1].Git("mv", "beta.go", "renamed.go")
	roots[1].Git("mv", "other.go", "kept.go")
	a.Repos().RefreshRepo(beta, WhyManual)
	wait("重读", idle(beta))
	chooseGitRows(t, a, "renamed.go")
	rows := a.Git().ChosenChanges()
	if len(rows) != 1 || rows[0].Change.Code != 'R' || rows[0].Change.Orig != "beta.go" {
		t.Fatalf("选中的 %+v", rows)
	}
	a.Git().UnstageChanges(rows)
	wait("取消暂存", idle(beta))
	if got := testutil.GitOut(t, roots[1].Root, "status", "--porcelain"); got != "D beta.go\nR  other.go -> kept.go\n?? renamed.go" {
		t.Fatalf("取消暂存后\n%s", got)
	}
}

// 名字里有 [ ] * ? 的文件（Next.js 的 app/[id]/page.tsx）不当通配：暂存、取消暂存、丢弃、删除、从贮藏里取一个，
// 通配会匹配上的另一个文件（ab.txt、i.txt）都不动。
func TestGlobCharsInPaths(t *testing.T) {
	repo := testutil.NewRepo(t, "glob")
	repo.Write("[id].txt", "1\n")
	repo.Write("i.txt", "1\n")
	repo.Commit("base")
	repo.Write("[id].txt", "贮藏的\n")
	repo.Write("i.txt", "贮藏的\n")
	repo.Git("stash", "push", "-q")
	repo.Write("[id].txt", "2\n")
	repo.Write("i.txt", "2\n")
	repo.Write("a[b].txt", "new\n")
	repo.Write("ab.txt", "new\n")
	a, r, wait := dailyApp(t, repo)
	porcelain := func() string { return repo.Git("--literal-pathspecs", "status", "--porcelain") }
	row := func(p string) ChangeRow {
		ch, ok := r.Status.ChangeAt(p)
		if !ok {
			t.Fatalf("没有 %s：%+v", p, r.Status.Changes)
		}
		return ChangeRow{Kind: RowChange, Repo: r, Change: ch}
	}
	files, err := git.StashFiles(t.Context(), repo.Root, r.Extra.Stashes[0])
	if err != nil || len(files) != 2 || files[0].Path != "[id].txt" {
		t.Fatalf("贮藏的文件 %+v %v", files, err)
	}
	for _, c := range []struct {
		what string
		do   func()
		want string // git status --porcelain
	}{
		{"暂存", func() { a.Git().StageChanges([]ChangeRow{row("[id].txt")}) }, "M  [id].txt\n M i.txt\n?? a[b].txt\n?? ab.txt"},
		{"全暂存", func() { repo.Git("add", "-A") }, "M  [id].txt\nA  a[b].txt\nA  ab.txt\nM  i.txt"},
		{"取消暂存", func() { a.Ops().Unstage(r, "[id].txt", "a[b].txt") }, " M [id].txt\nA  ab.txt\nM  i.txt\n?? a[b].txt"},
		{"全取消暂存", func() { repo.Git("reset", "-q") }, " M [id].txt\n M i.txt\n?? a[b].txt\n?? ab.txt"},
		{"应用贮藏里的一个", func() { a.Git().ApplyStashFiles(r, files[:1]); a.Win().Accept() }, " M [id].txt\n M i.txt\n?? a[b].txt\n?? ab.txt"},
		{"丢弃", func() { a.Ops().Discard(r, row("[id].txt").Change); a.Win().Accept() }, " M i.txt\n?? a[b].txt\n?? ab.txt"},
		{"删除", func() { a.Ops().Discard(r, row("a[b].txt").Change); a.Win().Accept() }, " M i.txt\n?? ab.txt"},
		{"再改一遍", func() { repo.Write("[id].txt", "3\n"); repo.Write("a[b].txt", "new\n") }, " M [id].txt\n M i.txt\n?? a[b].txt\n?? ab.txt"},
		{"多选丢弃", func() { a.Git().DiscardChanges([]ChangeRow{row("[id].txt"), row("a[b].txt")}); a.Win().Accept() }, " M i.txt\n?? ab.txt"},
	} {
		c.do()
		a.Repos().RefreshRepo(r, WhyManual)
		wait(c.what, idle(r))
		if a.Win().Alerting() != nil {
			t.Fatalf("%s: %s", c.what, a.Win().AlertShown().Msg)
		}
		if got := porcelain(); got != strings.TrimSpace(c.want) {
			t.Errorf("%s 后\n%s\n该是\n%s", c.what, got, c.want)
		}
	}
	if got := testutil.ReadFile(t, repo.Root+"/i.txt"); got != "2\n" {
		t.Errorf("i.txt 该还是手上的：%q", got)
	}
	if got := outputsFor(a, "glob"); len(got) == 0 || got[0] != "$ git add -A -- [id].txt" {
		t.Errorf("输出栏 %q", got)
	}
}

// 多选丢弃：只问一次，然后每个仓库一条 restore、一条 clean；已暂存的不动。
func TestDiscardChosen(t *testing.T) {
	a, wait, alpha, beta, _, roots := threeApp(t)
	roots[1].Write("staged.go", "package beta\n")
	roots[1].Git("add", "staged.go")
	a.Repos().RefreshRepo(beta, WhyManual)
	wait("重读", idle(beta))
	chooseGitRows(t, a, "alpha.txt", "notes.md", "beta.go", "staged.go")
	a.Git().DiscardChanges(a.Git().ChosenChanges())
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "丢弃 2 项未暂存的改动、删除 1 个未跟踪的文件？" {
		t.Fatalf("问 %+v", a.Win().Confirming())
	}
	if want := "  alpha.txt\n  notes.md\n  beta.go\n"; !strings.HasPrefix(a.Win().Confirming().Message, want) {
		t.Errorf("问的内容 %q", a.Win().Confirming().Message)
	}
	a.Win().Accept()
	wait("丢弃", func() bool { return idle(alpha)() && idle(beta)() })
	if a.Win().Confirming() != nil {
		t.Errorf("又问了一次: %+v", a.Win().Confirming())
	}
	if alpha.Status.Count != 0 || beta.Status.Count != 1 || beta.Status.Staged != 1 {
		t.Fatalf("丢弃后 alpha %+v beta %+v", alpha.Status, beta.Status)
	}
	if got := testutil.ReadFile(t, roots[0].Root+"/alpha.txt"); got != "一\n二\n三\n" {
		t.Errorf("alpha.txt 没恢复: %q", got)
	}
	if got := outputsFor(a, "alpha"); !slices.Equal(got, []string{"$ git restore -- alpha.txt", "$ git clean -fdq -- notes.md"}) {
		t.Errorf("alpha 的输出 %q", got)
	}
}

// 未跟踪的里面有单独的 Git 仓库：git clean 跳过它、照样算成功，得说出来；别的文件照删。
func TestDiscardNestedRepo(t *testing.T) {
	repo := testutil.NewRepo(t, "outer")
	repo.Write("a.txt", "一\n")
	repo.Commit("first")
	inner := func(rel string) {
		repo.Write(rel+"/f.txt", "里面的\n")
		repo.Git("init", "-q", rel)
	}
	inner("lone")
	inner("pkg/dep")
	repo.Write("pkg/x.txt", "跟着删的\n")
	a, r, wait := dailyApp(t, repo)
	rows := slices.DeleteFunc(slices.Clone(a.Git().GitRows()), func(cr ChangeRow) bool { return cr.Kind != RowChange })
	if len(rows) != 2 {
		t.Fatalf("该有两项：%+v", rows)
	}
	kept := func(what, names string) {
		t.Helper()
		a.Win().Accept()
		wait(what, idle(r))
		if al := a.Win().Alerting(); al == nil || !strings.Contains(a.Win().AlertShown().Msg, names+" 是单独的 Git 仓库") {
			t.Fatalf("%s：没说 %s 没删：%+v", what, names, al)
		}
		a.Win().Dismiss(a.Win().Alerting())
	}
	a.Git().DiscardRows(rows[:1])
	kept("删一个", "lone/")
	a.Git().DiscardRows(rows)
	kept("一起删", "lone/、pkg/dep/")
	for _, f := range []string{"lone/f.txt", "pkg/dep/f.txt"} {
		testutil.ReadFile(t, filepath.Join(repo.Root, f))
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "pkg/x.txt")); !os.IsNotExist(err) {
		t.Errorf("pkg/x.txt 还在：%v", err)
	}
}

// 多选回车：都开成固定的 Diff（多于 OpenAsk 个先问），之后多选还在。
func TestOpenDiffsChosen(t *testing.T) {
	a, wait, alpha, _, _, roots := threeApp(t)
	chooseGitRows(t, a, "alpha.txt", "notes.md", "beta.go")
	a.Git().PickGitRow(a.Git().GitSel(), PickEnter)
	if len(a.Ws.Editor.Docs) != 3 || slices.ContainsFunc(a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Kind != docs.Diff || !d.Pinned }) {
		t.Fatalf("回车后的标签 %v", titlesOf(a.Ws.Editor.Docs))
	}
	if a.Ed().CurrentDoc().Change.Path != "beta.go" || a.Ws.Current().Name != "beta" {
		t.Errorf("当前标签 %s，当前仓库 %s", a.Ed().CurrentDoc().Change.Path, a.Ws.Current().Name)
	}
	if a.Ws.Git.Chosen.Len() != 3 || !a.Ws.Git.multi {
		t.Errorf("开完后多选只剩 %d", a.Ws.Git.Chosen.Len())
	}
	a.Git().syncChangeSel()
	if a.Ws.Git.Chosen.Len() != 3 {
		t.Errorf("再对一次后多选只剩 %d", a.Ws.Git.Chosen.Len())
	}

	for i := range OpenAsk + 1 { // 放在仓库根上：未跟踪的目录在 git status 里只是一行
		roots[0].Write("many-"+string(rune('a'+i))+".txt", "x\n")
	}
	a.Repos().RefreshRepo(alpha, WhyManual)
	wait("重读", idle(alpha))
	a.Ws.Git.Chosen.Clear()
	for _, cr := range a.Git().GitRows() {
		if cr.Kind == RowChange && cr.Repo == alpha {
			a.Ws.Git.Chosen.Add(cr.Key())
		}
	}
	a.Git().PickGitRow(a.Git().GitSel(), PickEnter)
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "打开 23 个 Diff？" {
		t.Fatalf("多于 %d 个时问 %+v", OpenAsk, a.Win().Confirming())
	}
}

// 右栏看标签的历史：从"所有仓库"切到"当前仓库"、右栏打开，从标签的提交往前读，提交图照画；
// HEAD 是标签的提交、改动数不算；在 Git 栏里点一项改动不回去（那是工作树历史的规矩）；
// 标签挪了跟着重读，再选一次同一个标签、× 或标签删了都回到自己的历史。
func TestRefHistoryTag(t *testing.T) {
	repo := testutil.NewRepo(t, "tagged")
	repo.Write("a.txt", "1\n")
	repo.Commit("c1")
	c1 := repo.Git("rev-parse", "HEAD")
	repo.Git("tag", "v1")
	repo.Write("a.txt", "2\n")
	repo.Commit("c2")
	c2 := repo.Git("rev-parse", "HEAD")
	repo.Write("a.txt", "3\n")
	a, r, wait := dailyApp(t, repo)
	if len(r.Tags) != 1 || r.Tags[0].Name != "v1" {
		t.Fatalf("标签 %+v", r.Tags)
	}
	a.W.Lay.HistAll, a.W.Lay.RightBar = true, false
	h := HistOf(r)
	loaded := func() bool { return h.Loaded && !h.Loading }

	a.Hist().ShowTagHistory(r, r.Tags[0])
	if a.W.Lay.HistAll || !a.W.Lay.RightBar || h.At.Kind != RefTag || h.At.Name != "v1" || h.At.Ref != c1 || h.At.Path != "" {
		t.Fatalf("选标签后：all=%v right=%v %v %q %q %q", a.W.Lay.HistAll, a.W.Lay.RightBar, h.At.Kind, h.At.Name, h.At.Ref, h.At.Path)
	}
	wait("标签的历史", loaded)
	if len(h.Commits) != 1 || h.Commits[0].Subject != "c1" || !h.HasGraph() || RefHead(r) != c1 || RefDirty(r) != -1 || !HistOf(r).ViewingTag("v1") {
		t.Fatalf("标签的历史：%+v head=%q dirty=%d", h.Commits, RefHead(r), RefDirty(r))
	}

	pickGit(a, gitRow(a, func(cr ChangeRow) bool { return cr.Kind == RowChange }), PickKeys)
	if h.At.Kind != RefTag {
		t.Errorf("点一项改动不该回到自己的历史：%v", h.At.Kind)
	}

	repo.Git("tag", "-f", "v1", c2)
	a.Repos().RefreshRepo(r, WhyManual)
	wait("标签挪了", func() bool { return idle(r)() && loaded() && h.At.Ref == c2 && len(h.Commits) == 2 })

	a.Hist().ShowTagHistory(r, r.Tags[0])
	wait("再选一次回去", loaded)
	if h.At.Kind != RefNone || h.At.Ref != "" || h.At.Name != "" || len(h.Commits) != 2 || HistOf(r).ViewingTag("v1") {
		t.Errorf("再选一次之后：%v %q %+v", h.At.Kind, h.At.Ref, h.Commits)
	}

	a.Hist().ShowTagHistory(r, r.Tags[0])
	a.Hist().ClearRefHistory(r)
	if h.At.Kind != RefNone || h.At.Ref != "" {
		t.Errorf("× 之后：%v %q", h.At.Kind, h.At.Ref)
	}

	a.Hist().ShowTagHistory(r, r.Tags[0])
	repo.Git("tag", "-d", "v1")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("标签删了", func() bool { return idle(r)() && loaded() && h.At.Kind == RefNone && len(h.Commits) == 2 })
}

// 多选丢弃和“丢弃所有未暂存的改动”里的子模块：检出的提交变了的检出回记录的提交；只有里面改动 / 未跟踪文件的
// 不算进 N 项、单说一句、什么都不动；全是这种时不问，只提示。
func TestDiscardSubs(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	lib := testutil.NewRepo(t, "lib")
	lib.Write("a.txt", "a\n")
	lib.Commit("a")
	lib.Write("a.txt", "b\n")
	lib.Commit("b")
	m := testutil.NewRepo(t, "main")
	m.Write("README.md", "main\n")
	m.Commit("初始")
	for _, p := range []string{"s/c", "s/m", "s/u"} {
		m.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", lib.Root, p)
	}
	m.Commit("加子模块")
	m.Write("s/m/a.txt", "改了\n")
	m.Write("s/u/new.txt", "新\n")
	a, r, wait := dailyApp(t, m)

	inner := "其中 2 个子模块只有里面的改动，这里不动（到子模块自己的仓库里丢弃）"
	for _, way := range []struct {
		name    string
		discard func(all ...string)
		names   string // 问的内容先列的文件名
	}{
		{"多选", func(all ...string) { chooseGitRows(t, a, all...); a.Git().DiscardChanges(a.Git().ChosenChanges()) }, "  README.md\n  c\n"},
		{"全部", func(...string) { a.Ops().DiscardAll(r) }, ""},
	} {
		m.In(filepath.Join(m.Root, "s/c")).Git("checkout", "-q", "HEAD~1")
		m.Write("README.md", "改了\n")
		refresh(a, r, wait)
		ran := len(outputsFor(a, "main"))
		way.discard("README.md", "s/c", "s/m", "s/u")
		c := a.Win().Confirming()
		if c == nil || c.Title != "丢弃 2 项未暂存的改动？" {
			t.Fatalf("%s：问 %+v", way.name, c)
		}
		if !strings.HasPrefix(c.Message, way.names) || !strings.Contains(c.Message, "其中 1 个是子模块") || !strings.HasSuffix(c.Message, "\n"+inner) {
			t.Errorf("%s：问的内容 %q", way.name, c.Message)
		}
		a.Win().Accept()
		wait("丢弃", func() bool { return idle(r)() && len(outputsFor(a, "main")) == ran+2 })
		if got := outputsFor(a, "main")[ran:]; !slices.Equal(got, []string{"$ git restore -- README.md", "$ git submodule update -- s/c"}) {
			t.Errorf("%s：输出 %q", way.name, got)
		}
		refresh(a, r, wait)
		subs := map[string]string{}
		for _, ch := range r.Status.Changes {
			subs[ch.Path] = ch.Sub
		}
		if len(subs) != 2 || subs["s/m"] != ".M." || subs["s/u"] != "..U" {
			t.Fatalf("%s：丢弃后还剩 %q", way.name, subs)
		}

		a.Ws.saying = Saying{}
		way.discard("s/m", "s/u")
		if a.Win().Confirming() != nil || a.Ws.saying.Text != inner {
			t.Fatalf("%s：全是里面改动的子模块：confirm=%v toast=%q", way.name, a.Win().Confirming() != nil, a.Ws.saying.Text)
		}
	}
}

// git add -N 加进来的新文件，暂存区里是空的：恢复成那样内容就没了。单个、多选丢弃的是删掉它（问的也是删除）；
// “丢弃所有未暂存的改动”和没跟踪的一样不动它。
func TestDiscardIntentToAdd(t *testing.T) {
	m := testutil.NewRepo(t, "ita")
	m.Write("a.txt", "a\n")
	m.Commit("初始")
	for _, p := range []string{"a.txt", "[n]1.txt", "n1.txt", "n2.txt"} {
		m.Write(p, "新写的\n")
	}
	m.Git("add", "-N", ".")
	a, r, wait := dailyApp(t, m)
	step := func(title, left string) {
		t.Helper()
		confirm(t, a, wait, title)
		wait("丢弃", idle(r))
		refresh(a, r, wait)
		if got := strings.Join(strings.Fields(m.Git("status", "--porcelain")), " "); got != left {
			t.Fatalf("%s后剩 %q，应为 %q", title, got, left)
		}
	}
	a.Ops().DiscardAll(r)
	added := "其中 3 个是 git add -N 加进来的新文件，这里不动（要删就单独丢弃）"
	if c := a.Win().Confirming(); c == nil || !strings.HasSuffix(c.Message, "\n"+added) {
		t.Fatalf("问 %+v", c)
	}
	step("丢弃 1 项未暂存的改动？", "A [n]1.txt A n1.txt A n2.txt")
	a.Ws.saying = Saying{}
	a.Ops().DiscardAll(r)
	if a.Win().Confirming() != nil || a.Ws.saying.Text != added {
		t.Fatalf("只剩新文件：confirm=%v toast=%q", a.Win().Confirming() != nil, a.Ws.saying.Text)
	}
	for _, p := range []string{"[n]1.txt", "n1.txt", "n2.txt"} {
		if got := testutil.ReadFile(t, filepath.Join(m.Root, p)); got != "新写的\n" {
			t.Errorf("%s 的内容 %q", p, got)
		}
	}
	ch, _ := r.ChangeOf("[n]1.txt")
	a.Ops().Discard(r, ch)
	step("删除未跟踪的 [n]1.txt？", "A n1.txt A n2.txt")
	m.Write("a.txt", "又改了\n")
	m.Write("u.txt", "没跟踪\n")
	refresh(a, r, wait)
	chooseGitRows(t, a, "a.txt", "n1.txt", "n2.txt", "u.txt")
	a.Git().DiscardChanges(a.Git().ChosenChanges())
	step("丢弃 1 项未暂存的改动、删除 3 个未跟踪的文件？", "")

	// 套着的仓库也能 add -N 进来：它同子模块，git rm 不认，一起选中的新文件照样删
	dep := m.In(filepath.Join(m.Root, "dep"))
	m.Git("init", "-q", "dep")
	dep.Write("x.txt", "x\n")
	dep.Commit("dep")
	m.Write("n3.txt", "新写的\n")
	m.Git("add", "-N", "dep", "n3.txt")
	refresh(a, r, wait)
	chooseGitRows(t, a, "dep", "n3.txt")
	a.Git().DiscardChanges(a.Git().ChosenChanges())
	step("删除 1 个未跟踪的文件？", "A dep")
}

// 没暂存的改名（mv 之后 add -N 新名字）：新名字在暂存区里是空的，恢复它文件就空了。丢弃是改回去：旧名字恢复出来、新的删掉；
// 单个、多选、全部都一样。status.renames=copies 认出来的复制只删新的，原来那个上没提交的改动不动。
func TestDiscardUnstagedRename(t *testing.T) {
	body := strings.Join(testutil.DemoLines(), "\n") + "\n"
	m := testutil.NewRepo(t, "mv")
	m.Write("[o]ld.txt", body)
	m.Write("old.txt", "不相干\n")
	m.Write("src.txt", "源 "+body)
	m.Commit("初始")
	m.Git("config", "status.renames", "copies")
	a, r, wait := dailyApp(t, m)
	for _, way := range []struct {
		name, title string
		do          func()
	}{
		{"一个", "丢弃 new.txt 的改动？", func() { ch, _ := r.ChangeOf("new.txt"); a.Ops().Discard(r, ch) }},
		{"多选", "丢弃 1 项未暂存的改动？", func() { chooseGitRows(t, a, "new.txt"); a.Git().DiscardChanges(a.Git().ChosenChanges()) }},
		{"全部", "丢弃 1 项未暂存的改动？", func() { a.Ops().DiscardAll(r) }},
	} {
		if err := os.Rename(filepath.Join(m.Root, "[o]ld.txt"), filepath.Join(m.Root, "new.txt")); err != nil {
			t.Fatal(err)
		}
		m.Write("new.txt", body+"加一行\n")
		m.Git("add", "-N", "new.txt")
		refresh(a, r, wait)
		if ch, _ := r.ChangeOf("new.txt"); ch.Code != 'R' || ch.Orig != "[o]ld.txt" {
			t.Fatalf("%s：要一项改名：%+v", way.name, r.Status.Changes)
		}
		way.do()
		confirm(t, a, wait, way.title)
		wait("丢弃", idle(r))
		if got := m.Git("--literal-pathspecs", "status", "--porcelain"); got != "" || testutil.ReadFile(t, filepath.Join(m.Root, "[o]ld.txt")) != body {
			t.Fatalf("%s：丢弃后\n%s", way.name, got)
		}
	}

	m.Write("src.txt", "源 "+body+"改了源\n")
	m.Write("copy.txt", "源 "+body)
	m.Git("add", "-N", "copy.txt")
	refresh(a, r, wait)
	ch, _ := r.ChangeOf("copy.txt")
	if ch.Code != 'C' {
		t.Fatalf("要一项复制：%+v", r.Status.Changes)
	}
	a.Ops().Discard(r, ch)
	confirm(t, a, wait, "删除未跟踪的 copy.txt？")
	wait("丢弃", idle(r))
	if got := m.Git("status", "--porcelain"); got != "M src.txt" {
		t.Errorf("丢弃复制后\n%s", got)
	}
}

// “丢弃所有未暂存的改动”只丢问的时候列着的那些：问着的时候（终端、agent）才改的文件不在问的 N 项里，不动。
// 停在冲突上时照样能丢别的，冲突的文件不动。
func TestDiscardAllOnlyAsked(t *testing.T) {
	repo := testutil.ConflictRepo(t, "merge", "x.txt", "1\n", "ours\n", "theirs\n")
	repo.Write("asked.txt", "1\n")
	repo.Write("later.txt", "1\n")
	repo.Git("add", "asked.txt", "later.txt")
	repo.Write("asked.txt", "2\n")
	a, r, wait := dailyApp(t, repo)
	if r.Status.Conflicts == 0 || r.Status.Unstaged != 1 {
		t.Fatalf("状态 %+v", r.Status)
	}
	marked := testutil.ReadFile(t, repo.Root+"/x.txt")
	a.Ops().DiscardAll(r)
	repo.Write("later.txt", "问着的时候改的\n")
	a.Win().Accept()
	wait("丢弃", idle(r))
	if a.Win().Alerting() != nil {
		t.Fatalf("有冲突时丢弃失败：%s", a.Win().AlertShown().Msg)
	}
	if got := testutil.ReadFile(t, repo.Root+"/asked.txt"); got != "1\n" {
		t.Errorf("asked.txt 没恢复: %q", got)
	}
	if got := testutil.ReadFile(t, repo.Root+"/later.txt"); got != "问着的时候改的\n" {
		t.Errorf("没问到的 later.txt 丢了: %q", got)
	}
	if got := testutil.ReadFile(t, repo.Root+"/x.txt"); got != marked || r.Status.Conflicts == 0 {
		t.Errorf("冲突的文件动了: %q", got)
	}
}

// stashRead 是这条贮藏的文件读完了。
func stashRead(r *Repo, hash string) func() bool {
	return func() bool { _, ok := PanelOf(r).StashFiles[hash]; return ok }
}

// stashLoading 是这条贮藏展开着、文件还在读。
func stashLoading(r *Repo, hash string) bool {
	_, ok := PanelOf(r).StashFiles[hash]
	return PanelOf(r).StashOpen[hash] && !ok
}

// 选中按行的键记：上面的行多了、少了，暂存键管的还是原来那一行；它那一组收起来时谁也不是，展开又是它。
func TestGitSelKeepsRow(t *testing.T) {
	a, _, alpha, beta, _, _ := threeApp(t)
	at := func(p string) int { return rowIndex(t, a.Git().GitRows(), p) }
	pickGit(a, at("beta.go"), PickKeys)
	was := a.Git().GitSelRow()
	a.Git().ToggleGitRepo(alpha)
	if now := a.Git().GitSelRow(); now >= was || now != at("beta.go") {
		t.Fatalf("上面的仓库收起后选中在第 %d 行，beta.go 在第 %d 行", now, at("beta.go"))
	}
	if got := changePaths(a.Git().KeyChanges()); !slices.Equal(got, []string{"beta:beta.go"}) {
		t.Errorf("暂存键管的是 %v", got)
	}
	PanelOf(beta).Fold = FoldClosed
	PanelOf(beta).ver++
	if i := a.Git().GitSelRow(); i != -1 || len(a.Git().KeyChanges()) != 0 {
		t.Errorf("收起来了还选着第 %d 行", i)
	}
	PanelOf(beta).unfold()
	if a.Git().GitSelRow() != at("beta.go") {
		t.Errorf("展开后选中在第 %d 行", a.Git().GitSelRow())
	}
}
