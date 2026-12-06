package app

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestHardeningPass2bSplitNode 验证通用 SplitNode[T] 的 Leaves / Count / Find / Cut / First / Share（含 NaN/Inf）及 TermTab.PaneCount。
func TestHardeningPass2bSplitNode(t *testing.T) {
	var nilNode *SplitNode[int]
	if nilNode.Count() != 0 || nilNode.Leaves() != nil || nilNode.Find(1) != nil || nilNode.Cut(1) != nil || nilNode.First() != 0 {
		t.Fatal("nil SplitNode 方法应安全返回零值")
	}

	g1, g2, g3 := &Group{sel: -1}, &Group{sel: -1}, &Group{sel: -1}
	root := &EdNode{
		Row:   true,
		Ratio: 0.4,
		A:     &EdNode{Leaf: g1},
		B: &EdNode{
			Row:   false,
			Ratio: 0.6,
			A:     &EdNode{Leaf: g2},
			B:     &EdNode{Leaf: g3},
		},
	}

	if got := root.Count(); got != 3 {
		t.Fatalf("Count = %d，期望 3", got)
	}
	if got := root.Leaves(); !slices.Equal(got, []*Group{g1, g2, g3}) {
		t.Fatalf("Leaves = %v，期望 [g1 g2 g3]", got)
	}
	if root.First() != g1 {
		t.Fatalf("First = %v，期望 g1", root.First())
	}
	if root.Find(g2) != root.B.A || root.Find(nil) != nil || root.Find(&Group{}) != nil {
		t.Fatal("Find 未准确找到或误匹配了不存在 / nil 叶子")
	}
	if root.Cut(nil) != nil {
		t.Fatal("Cut(nil) 不应改动内部节点")
	}

	// Share 夹住 NaN / Inf / 越界值
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0, 1, -1, 2} {
		n := &EdNode{Ratio: bad}
		if got := *n.Share(); got != 0.5 {
			t.Errorf("Share(%v) = %v，期望 0.5", bad, got)
		}
	}
	valid := &EdNode{Ratio: 0.35}
	if got := *valid.Share(); got != 0.35 {
		t.Errorf("合法 Share = %v，期望 0.35", got)
	}

	// Cut 拿掉 g2 后 B 被 g3 顶替，再拿掉 g1 后 root 变成唯一叶子 g3，继续 Cut 返回 nil
	if s := root.Cut(g2); s == nil || s.Leaf != g3 || root.Count() != 2 || !slices.Equal(root.Leaves(), []*Group{g1, g3}) {
		t.Fatalf("Cut(g2) 后不对：count=%d leaves=%v", root.Count(), root.Leaves())
	}
	if s := root.Cut(g1); s == nil || s.Leaf != g3 || root.Count() != 1 || root.First() != g3 {
		t.Fatalf("Cut(g1) 后不对：count=%d first=%v", root.Count(), root.First())
	}
	if root.Cut(g3) != nil {
		t.Fatal("唯一叶子 Cut 应返回 nil")
	}

	// TermTab.PaneCount 零分配且与 Panes() 数量一致
	p1, p2 := &TermPane{ID: 1}, &TermPane{ID: 2}
	tab := &TermTab{Root: &TermNode{Row: true, Ratio: 0.5, A: &TermNode{Leaf: p1}, B: &TermNode{Leaf: p2}}}
	if tab.PaneCount() != 2 || len(tab.Panes()) != 2 {
		t.Fatalf("PaneCount=%d len(Panes)=%d", tab.PaneCount(), len(tab.Panes()))
	}
	if !testutil.Race {
		if allocs := testing.AllocsPerRun(20, func() { _ = tab.PaneCount() }); allocs != 0 {
			t.Errorf("TermTab.PaneCount 应零分配，实际 %.1f", allocs)
		}
	}
}

// TestHardeningPass2bNewBranchRefDialog 验证 Ops().OpenNewBranch 复用 RefDialog{Kind: DlgNewBranch} 的打开、取消与提交。
func TestHardeningPass2bNewBranchRefDialog(t *testing.T) {
	// 空工作区不打开
	empty := Blank()
	empty.Ops().OpenNewBranch(nil, "")
	if empty.Ops().RefDlg() != nil {
		t.Fatal("空工作区不应打开新建分支对话框")
	}

	_, _, _, ws := testutil.ThreeRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return alpha.Loaded && beta.Loaded })

	// 通过命令 git.newBranch 打开（nil 仓库落到当前仓库 alpha）
	a.Exec("git.newBranch")
	d := a.Ops().RefDlg()
	if d == nil || d.Kind != DlgNewBranch || d.Repo != alpha || d.From != "" {
		t.Fatalf("git.newBranch 打开不对：%+v", d)
	}

	// 取消关闭
	a.Win().Dismiss(d)
	if a.Ops().RefDlg() != nil {
		t.Fatal("Dismiss 后 RefDlg 应为 nil")
	}

	// 指定仓库 beta 和起点提交，填写名字并提交创建分支
	a.Hist().EnsureHistory(beta)
	wait("beta 历史读完", func() bool { return HistOf(beta).Loaded && len(HistOf(beta).Commits) > 0 })
	from := HistOf(beta).Commits[0].Short
	a.Ops().OpenNewBranch(beta, from)
	d = a.Ops().RefDlg()
	if d == nil || d.Kind != DlgNewBranch || d.Repo != beta || d.From != from {
		t.Fatalf("指定仓库 / 起点打开不对：%+v", d)
	}
	*d.Inputs().Name = "feat-refdlg"
	a.Win().Dismiss(d)
	a.Ops().CreateBranch(d.Repo, d.Name, d.From)
	wait("beta 切到新分支", func() bool { return idle(beta)() && beta.Status.Branch == "feat-refdlg" })
	if alpha.Status.Branch == "feat-refdlg" {
		t.Fatal("新建分支只应作用于 beta，不应影响 alpha")
	}
}

// TestHardeningPass2bOpenDialogHelper 验证共享 openDialog 的取消、错误和选中回调（覆盖 ChooseFiles / chooseWorkspace）。
func TestHardeningPass2bOpenDialogHelper(t *testing.T) {
	r := testutil.NewRepo(t, "dlg")
	r.Write("hello.txt", "hi\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)

	// Host.OpenDialog 为 nil 时安全无操作
	a.W.Host.OpenDialog = nil
	a.Ed().ChooseFiles()

	// mygo.ErrCanceled 静默返回，不弹错
	done := make(chan struct{}, 1)
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		done <- struct{}{}
		return nil, mygo.ErrCanceled
	}
	a.Ed().ChooseFiles()
	<-done
	wait("等待队列排空", func() bool { return true })
	if a.Win().Alerting() != nil {
		t.Fatalf("ErrCanceled 不应弹错：%+v", a.Win().Alerting())
	}

	// 其他错误经 a.Fail 报告
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		return nil, errors.New("打开面板失败")
	}
	a.Ed().ChooseFiles()
	wait("弹错", func() bool { return a.Win().Alerting() != nil })
	a.Win().Dismiss(a.Win().Alerting())

	// 选中文件后正常打开
	p := filepath.Join(r.Root, "hello.txt")
	a.W.Host.OpenDialog = func(o mygo.OpenDialogOptions) ([]string, error) {
		if !o.Multiple {
			return nil, errors.New("ChooseFiles 应允许多选")
		}
		return []string{p}, nil
	}
	a.Ed().ChooseFiles()
	wait("打开 hello.txt", func() bool { d := a.Ed().CurrentDoc(); return d != nil && d.Rel == "hello.txt" })

	// 面板开着时换了工作区：静默放弃，不弹 "context canceled"（提示框换工作区也留着）
	opened, release := make(chan struct{}), make(chan struct{})
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		close(opened)
		<-release
		return []string{p}, nil
	}
	a.Ed().ChooseFiles()
	<-opened
	r2 := testutil.NewRepo(t, "dlg2")
	r2.Write("x.txt", "x\n")
	r2.Commit("init")
	a.Space().OpenWorkspace(testutil.Workspace(t, r2.Root))
	close(release)
	wait("换好工作区", func() bool { return len(a.Ws.Repos) == 1 && a.Ws.Repos[0].Root == r2.Root && a.Ws.Repos[0].Loaded })
	wait("等待队列排空", func() bool { return true })
	if al := a.Win().Alerting(); al != nil {
		t.Fatalf("换了工作区不该弹错：%+v", al)
	}
}

// TestHardeningPass2bCloseDocsAndViewMarksCap 验证 CloseOthers / CloseAllEditors 行为差异与 EditorState.views 上限（<= 256）。
func TestHardeningPass2bCloseDocsAndViewMarksCap(t *testing.T) {
	r := testutil.NewRepo(t, "ed")
	r.Write("a.txt", "a\n")
	r.Write("b.txt", "b\n")
	r.Write("c.txt", "c\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	da := a.Ed().OpenFile(rp, "a.txt", true)
	db := a.Ed().OpenFile(rp, "b.txt", true)
	dc := a.Ed().OpenFile(rp, "c.txt", true)
	wait("读完三个文件", func() bool { return da.Buf != nil && db.Buf != nil && dc.Buf != nil })

	// 拆分成两组：左组 [a, b]，右组 [c]
	a.Ed().SplitEditor(true)
	if !a.Ed().Split() || len(a.Ed().Groups()) != 2 {
		t.Fatalf("拆分失败：groups=%d", len(a.Ed().Groups()))
	}
	// 焦点回左组，CloseOthers(da) 只关左组里除 da 外的（db），不动右组的 dc
	a.Ed().FocusGroup(a.Ed().GroupOf(da))
	a.Ed().CloseOthers(da)
	if len(a.Ed().AllDocs()) != 2 || a.Ed().GroupOf(da) == nil || a.Ed().GroupOf(dc) == nil || a.Ed().GroupOf(db) != nil {
		t.Fatalf("CloseOthers 应只关当前组：docs=%d", len(a.Ed().AllDocs()))
	}

	// 标记 da 为已修改，CloseAllEditors 应关掉所有组里未修改的（dc），留着 da 并提示
	da.Buf.Set("modified\n")
	a.Ed().CloseAllEditors()
	if len(a.Ed().AllDocs()) != 1 || a.Ed().AllDocs()[0] != da || a.Ws.Toast == "" {
		t.Fatalf("CloseAllEditors 结果不对：docs=%v toast=%q", a.Ed().AllDocs(), a.Ws.Toast)
	}
}

type stubEdView struct {
	docs.EditorView
	first, last int
}

func (s stubEdView) VisibleLines() (int, int) { return s.first, s.last }

// TestHardeningPass2bViewMarksEviction 直接通过 noteView 逻辑验证 views 严格受 maxViewMarks(=256) 限制且淘汰最旧项。
func TestHardeningPass2bViewMarksEviction(t *testing.T) {
	a := Blank()
	makeDrawnDoc := func(i int) *docs.Doc {
		d := docs.NewPath(fmt.Sprintf("/tmp/evict_%03d.go", i))
		d.Buf = text.NewBuffer("line0\nline1\nline2\nline3\n")
		d.SetEditorView(stubEdView{first: 1, last: 3})
		off := d.Buf.Offset(text.Pos{Line: 2, Col: 1})
		d.SetSelections(text.Selection{Anchor: off, Head: off})
		return d
	}
	d0 := makeDrawnDoc(0)
	d1 := makeDrawnDoc(1)
	a.Ed().noteView(d0)
	a.Ed().noteView(d1)
	// 再次 noteView(d0) 把 d0 刷新到最新（顺序：[d1, d0]）；再加 maxViewMarks-1 个不同文件（总数 257），只应淘汰最旧的 d1、保住 d0
	a.Ed().noteView(d0)
	for i := 2; i < maxViewMarks+1; i++ {
		a.Ed().noteView(makeDrawnDoc(i))
	}
	if got := len(a.Ws.Editor.views); got != maxViewMarks {
		t.Fatalf("EditorState.views 长度 = %d，期望上限 %d", got, maxViewMarks)
	}
	if got := len(a.Ws.Editor.viewOrder); got != len(a.Ws.Editor.views) {
		t.Fatalf("viewOrder(%d) 与 views(%d) 不同步", got, len(a.Ws.Editor.views))
	}
	if _, ok := a.Ws.Editor.views[d1.Key()]; ok {
		t.Fatal("最旧的 d1 应已被淘汰")
	}
	if _, ok := a.Ws.Editor.views[d0.Key()]; !ok {
		t.Fatal("被刷新过的 d0 应保留在缓存里")
	}
	// resumeView 恢复并删掉记录
	d0New := docs.NewPath(d0.Abs)
	a.Ed().resumeView(d0New)
	if d0New.Top != 1 {
		t.Fatalf("resumeView 未恢复 Top=1：实际 %d", d0New.Top)
	}
	if _, ok := a.Ws.Editor.views[d0.Key()]; ok {
		t.Fatal("resumeView 后应删除已恢复的记录")
	}
	// 再连续灌入大量不同文件，始终不超过 maxViewMarks
	for i := maxViewMarks + 1; i < maxViewMarks+100; i++ {
		a.Ed().noteView(makeDrawnDoc(i))
	}
	if got := len(a.Ws.Editor.views); got > maxViewMarks || len(a.Ws.Editor.viewOrder) != got {
		t.Fatalf("连续写入后仍应受限：views=%d order=%d cap=%d", got, len(a.Ws.Editor.viewOrder), maxViewMarks)
	}
}

// TestHardeningPass2bGitRowsCacheAndWtPerf 验证 GitRows 缓存命中（零分配）、各类变更时失效、原地删除防护、WtGroupTop 零分配与 NeedsYou 顺序。
func TestHardeningPass2bGitRowsCacheAndWtPerf(t *testing.T) {
	m := testutil.NewRepo(t, "alpha")
	m.Write("a.txt", "1\n")
	m.Commit("初始")
	m.Write("a.txt", "2\n")
	m.Git("stash", "push", "-q", "-m", "s1")
	m.Write("u.txt", "untracked\n")
	featDir := filepath.Join(filepath.Dir(m.Root), "alpha-feat")
	m.Git("worktree", "add", "-q", "-b", "feat", featDir)
	m.In(featDir).Write("f.txt", "feat\n")
	m.In(featDir).Commit("feat commit")

	r2 := testutil.NewRepo(t, "beta")
	r2.Write("b.txt", "1\n")
	r2.Commit("init")

	a, wait := newTestApp(t, testutil.Workspace(t, m.Root, r2.Root))
	t.Cleanup(a.Close)
	showGroups(a)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return idle(alpha)() && idle(beta)() })

	// 1. 连续两次调用 GitRows 命中缓存（同一底层数组，零分配）
	rows1 := a.Git().GitRows()
	rows2 := a.Git().GitRows()
	if len(rows1) == 0 || &rows1[0] != &rows2[0] {
		t.Fatalf("GitRows 未命中缓存：len=%d", len(rows1))
	}
	if !testutil.Race {
		if allocs := testing.AllocsPerRun(50, func() { _ = a.Git().GitRows() }); allocs != 0 {
			t.Errorf("GitRows 缓存命中应零分配，实际 %.1f", allocs)
		}
		if allocs := testing.AllocsPerRun(50, func() { _, _ = a.Git().WtGroupTop(alpha) }); allocs != 0 {
			t.Errorf("WtGroupTop 应零分配，实际 %.1f", allocs)
		}
	}

	// 2. 暂存 / 取消暂存失效
	a.Ops().Stage(alpha, "u.txt")
	wait("暂存完", func() bool { return idle(alpha)() && alpha.Status.Staged == 1 })
	rows3 := a.Git().GitRows()
	if &rows3[0] == &rows1[0] || !slices.ContainsFunc(rows3, func(cr ChangeRow) bool { return cr.Kind == RowGroup && cr.Group == GroupStaged }) {
		t.Fatal("暂存后 GitRows 缓存未刷新")
	}
	a.Ops().Unstage(alpha, "u.txt")
	wait("取消暂存完", func() bool { return idle(alpha)() && alpha.Status.Staged == 0 })
	rows4 := a.Git().GitRows()
	if slices.ContainsFunc(rows4, func(cr ChangeRow) bool { return cr.Kind == RowGroup && cr.Group == GroupStaged }) {
		t.Fatal("取消暂存后 GitRows 缓存未刷新")
	}

	// 3. 分组折叠 / 仓库段折叠失效
	a.Git().ToggleGitGroup(alpha, GroupUnstaged)
	rows5 := a.Git().GitRows()
	if len(rows5) >= len(rows4) {
		t.Fatalf("收起分组后行数未减少：%d -> %d", len(rows4), len(rows5))
	}
	a.Git().ToggleGitGroup(alpha, GroupUnstaged)
	a.Git().ToggleGitRepo(alpha)
	rows6 := a.Git().GitRows()
	if len(rows6) != 2 { // 只有两个 RowRepo
		t.Fatalf("收起 alpha 后应只剩 2 个段头，实际 %d", len(rows6))
	}
	a.Git().ToggleGitRepo(alpha)

	// 4. 工作树展开 & 状态变化失效
	a.Git().ToggleWorktrees(alpha)
	wait("算工作树状态", func() bool { return alpha.Wt.Info != nil && !alpha.Wt.Loading })
	rowsWt := a.Git().GitRows()
	if !slices.ContainsFunc(rowsWt, func(cr ChangeRow) bool { return cr.Kind == RowWorktree }) {
		t.Fatal("展开工作树后 GitRows 未包含工作树行")
	}
	// NeedsYou 未排序扫描也能按 合并 / 等待 分组并保持主工作树优先
	ns := a.Git().NeedsYou()
	if len(ns) != 1 || ns[0].State != WtMergeable || ns[0].Wt.Branch != "feat" {
		t.Fatalf("NeedsYou 不对：%+v", ns)
	}
	// 改工作树状态（直接改 Info）应让缓存失效
	alpha.Wt.Info[ns[0].Wt.Path] = &WtInfo{Dirty: 1, Ahead: 1}
	rowsWt2 := a.Git().GitRows()
	if &rowsWt2[0] == &rowsWt[0] {
		t.Fatal("工作树状态变化后 GitRows 缓存未失效")
	}

	// 5. 贮藏展开失效
	a.Git().ToggleGitGroup(alpha, GroupStash)
	rowsStash := a.Git().GitRows()
	if !slices.ContainsFunc(rowsStash, func(cr ChangeRow) bool { return cr.Kind == RowStash }) {
		t.Fatal("展开贮藏组后 GitRows 未列出贮藏")
	}
	a.Git().ToggleStash(alpha, alpha.Extra.Stashes[0])
	wait("读贮藏文件", func() bool { return !PanelOf(alpha).StashLoading(alpha.Extra.Stashes[0].Hash) })
	rowsStashFiles := a.Git().GitRows()
	if !slices.ContainsFunc(rowsStashFiles, func(cr ChangeRow) bool { return cr.Kind == RowStashFile }) {
		t.Fatal("展开贮藏后 GitRows 未列出贮藏文件")
	}

	// 6. 切换语言失效
	oldLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(oldLang) })
	i18n.Set("en")
	rowsEn := a.Git().GitRows()
	if &rowsEn[0] == &rowsStashFiles[0] {
		t.Fatal("切换语言后 GitRows 缓存未刷新")
	}

	// 7. 调用方原地 slices.DeleteFunc 后下次 GitRows 自愈、不崩溃
	_ = slices.DeleteFunc(rowsEn, func(cr ChangeRow) bool { return cr.Kind != RowRepo })
	rowsHealed := a.Git().GitRows()
	for i, cr := range rowsHealed {
		if cr.Repo == nil {
			t.Fatalf("自愈后第 %d 行 Repo 为 nil", i)
		}
		_ = cr.Key()
	}
}

// TestHardeningPass2bTreeRowParent 验证多仓库嵌套目录下 TreeRow.Parent 链与 TreeLeft 一致（含紧凑、非紧凑、筛选和新建输入框）。
func TestHardeningPass2bTreeRowParent(t *testing.T) {
	r1 := testutil.NewRepo(t, "alpha")
	r1.Write("pkg/sub/deep/a.go", "package deep\n")
	r1.Write("pkg/other.go", "package pkg\n")
	r1.Write("root.txt", "root\n")
	r1.Commit("init")

	r2 := testutil.NewRepo(t, "beta")
	r2.Write("src/app/main.go", "package main\n")
	r2.Write("src/app/util.go", "package main\n")
	r2.Commit("init")

	a, wait := newTestApp(t, testutil.Workspace(t, r1.Root, r2.Root))
	t.Cleanup(a.Close)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Tree().expandRepo(alpha)
	a.Tree().expandRepo(beta)
	a.Tree().EnsureFiles(alpha)
	a.Tree().EnsureFiles(beta)
	wait("文件树读完", func() bool { return FilesOf(alpha).Loaded && FilesOf(beta).Loaded })

	FilesOf(alpha).Reveal("pkg/sub/deep/a.go")
	FilesOf(beta).Reveal("src/app/main.go")

	checkParents := func(label string, rows []TreeRow) {
		t.Helper()
		for i, tr := range rows {
			if tr.Root {
				if tr.Parent != -1 {
					t.Fatalf("%s: 仓库根行 %d (%s) Parent = %d，期望 -1", label, i, tr.Name, tr.Parent)
				}
				continue
			}
			// 线性回溯参照实现
			want := -1
			for j := i - 1; j >= 0; j-- {
				if rows[j].Repo == tr.Repo && rows[j].Depth < tr.Depth && (rows[j].Root || rows[j].Dir) {
					want = j
					break
				}
			}
			if tr.Parent != want {
				t.Fatalf("%s: 第 %d 行 (%s depth=%d) Parent = %d，期望 %d", label, i, tr.Path, tr.Depth, tr.Parent, want)
			}
		}
	}

	// 1. 紧凑模式
	rowsCompact := a.Tree().TreeRows()
	checkParents("紧凑模式", rowsCompact)

	// 沿着最深文件 a.go 的 Parent 链走到仓库根 alpha
	idxA := slices.IndexFunc(rowsCompact, func(tr TreeRow) bool { return tr.Repo == alpha && tr.Path == "pkg/sub/deep/a.go" })
	if idxA < 0 {
		t.Fatal("未找到 pkg/sub/deep/a.go")
	}
	var chain []string
	for cur := rowsCompact[idxA].Parent; cur >= 0; cur = rowsCompact[cur].Parent {
		if rowsCompact[cur].Root {
			chain = append(chain, "ROOT:"+rowsCompact[cur].Repo.Name)
		} else {
			chain = append(chain, rowsCompact[cur].Path)
		}
	}
	if want := []string{"pkg/sub/deep", "pkg", "ROOT:alpha"}; !slices.Equal(chain, want) {
		t.Fatalf("紧凑模式祖先链 = %v，期望 %v", chain, want)
	}

	// 2. 非紧凑模式
	a.W.Shared.Settings.TreeNoCompact = true
	a.Tree().rowsChanged()
	rowsFull := a.Tree().TreeRows()
	checkParents("非紧凑模式", rowsFull)

	// 3. 新建输入框插入后 Parent 下标不偏移
	a.Tree().StartNew(alpha, "pkg", false)
	rowsEdit := a.Tree().TreeRows()
	checkParents("新建输入框模式", rowsEdit)
	a.Tree().CancelEdit()

	// 4. 筛选模式
	a.Tree().SetFilter("main")
	rowsFilter := a.Tree().TreeRows()
	checkParents("筛选模式", rowsFilter)
	a.Tree().SetFilter("")

	// 5. TreeLeft 借助 Parent 跳回上一级目录
	rowsAfter := a.Tree().TreeRows()
	idxMain := slices.IndexFunc(rowsAfter, func(tr TreeRow) bool { return tr.Repo == beta && tr.Path == "src/app/main.go" })
	if idxMain < 0 {
		t.Fatal("未找到 beta/src/app/main.go")
	}
	a.Ws.Tree.Sel = idxMain
	a.Tree().TreeLeft()
	if a.Ws.Tree.Sel != rowsAfter[idxMain].Parent {
		t.Fatalf("TreeLeft 落到 %d，期望 Parent=%d", a.Ws.Tree.Sel, rowsAfter[idxMain].Parent)
	}
}

// TestHardeningPass2bAllHistRowsWithShown 验证 AllHistRowsWithShown 缓存的提交计数与 AllHistShown 一致。
func TestHardeningPass2bAllHistRowsWithShown(t *testing.T) {
	r1 := testutil.NewRepo(t, "one")
	r1.Write("a.txt", "1\n")
	r1.Commit("c1")
	r1.Write("a.txt", "2\n")
	r1.Commit("c2")

	r2 := testutil.NewRepo(t, "two")
	r2.Write("b.txt", "1\n")
	r2.Commit("c3")

	a, wait := newTestApp(t, testutil.Workspace(t, r1.Root, r2.Root))
	t.Cleanup(a.Close)
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return a.Ws.Repos[0].Loaded && a.Ws.Repos[1].Loaded })
	a.Hist().EnsureAllHistory()
	wait("历史读完", func() bool { return HistOf(a.Ws.Repos[0]).Loaded && HistOf(a.Ws.Repos[1]).Loaded })

	rows1, shown1 := a.Hist().AllHistRowsWithShown()
	if shown1 != 3 || shown1 != AllHistShown(rows1) {
		t.Fatalf("AllHistRowsWithShown = %d，AllHistShown = %d，期望 3", shown1, AllHistShown(rows1))
	}
	rows2, shown2 := a.Hist().AllHistRowsWithShown()
	if shown2 != shown1 || &rows2[0] != &rows1[0] {
		t.Fatal("AllHistRowsWithShown 二次调用应命中缓存并返回一致计数")
	}
}

// TestHardeningPass2bMenuSignatureZeroAlloc 验证 menuSignature 在勾选项、语言、终端配置、快捷键变更时变化，且零堆分配。
func TestHardeningPass2bMenuSignatureZeroAlloc(t *testing.T) {
	a := Blank()
	a.Ws.Repos = []*Repo{repo.New("/tmp/r1")}
	a.W.Shared.RecentWs = []string{"/tmp/ws1"}
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fish", Shell: "/bin/sh", Args: []string{"-l"}}}

	s0 := a.menuSignature()

	// 勾选项变化
	a.W.Lay.Sidebar = !a.W.Lay.Sidebar
	s1 := a.menuSignature()
	if s1 == s0 {
		t.Fatal("勾选项（侧栏开关）变化后 menuSignature 未变")
	}

	// 语言变化
	oldLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(oldLang) })
	i18n.Set("en")
	s2 := a.menuSignature()
	if s2 == s1 {
		t.Fatal("语言变化后 menuSignature 未变")
	}
	i18n.Set(oldLang)

	// 终端配置变化（包括 Args）
	a.W.Shared.Settings.TermProfiles[0].Args = []string{"-i"}
	s3 := a.menuSignature()
	if s3 == s1 {
		t.Fatal("终端配置参数变化后 menuSignature 未变")
	}

	// 快捷键录键状态变化
	a.Prefs().SetKeyRecording(true)
	s4 := a.menuSignature()
	if s4 == s3 {
		t.Fatal("快捷键录制状态变化后 menuSignature 未变")
	}
	a.Prefs().SetKeyRecording(false)

	// 零堆分配验证
	if !testutil.Race {
		if allocs := testing.AllocsPerRun(50, func() { _ = a.menuSignature() }); allocs != 0 {
			t.Errorf("menuSignature 应零堆分配，实际 %.1f", allocs)
		}
	}
}
