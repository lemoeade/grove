package app

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 关窗口时存下标签（顺序、固定没有、光标、滚动、当前哪个）、当前仓库和展开的仓库 / 目录，
// 同一个工作区再打开时放回去；磁盘上没了的文件跳过，Diff 标签也记（见 TestSessionGitTabs），"最近打开"不被打乱。
func TestSessionRestore(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	two := testutil.NewRepo(t, "two")
	two.Write("docs/guide.md", "# 指南\n")
	two.Commit("加文档")
	ws := testutil.Workspace(t, root, two.Root)
	stateDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "out.txt")
	os.WriteFile(outside, []byte("外面的\n"), 0o644)

	a, wait := newTestAppIn(t, ws, stateDir)
	r1, r2 := a.Ws.Repos[0], a.Ws.Repos[1]
	at := a.Ed().OpenFile(r1, "a.txt", true)
	a.Ed().OpenFile(r1, "README.md", false)
	a.Ed().OpenFile(r1, "u.txt", true)
	a.Ed().OpenDiff(r1, git.Change{Kind: git.Unstaged, Path: "a.txt"}, true)
	a.Ed().OpenPath(outside)
	wait("读完", func() bool {
		return !slices.ContainsFunc(a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Loading })
	})
	at.JumpTo(docs.Jump{Line: 30, Col: 4})
	at.Top = 22 // 没画过编辑器：按记着的存
	a.Ed().SelectDoc(slices.Index(a.Ws.Editor.Docs, at))
	a.Ws.Selected = 1
	TreeOf(r1).Expanded, TreeOf(r2).Expanded = false, true
	FilesOf(r2).SetOpen("docs", true)
	a.W.Shared.Recent = []string{"/x/last.go"}
	a.Flush()
	a.Close()
	os.Remove(filepath.Join(root, "u.txt"))

	st, err := loadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions[ws]
	if s == nil || len(s.Tabs) != 5 || s.Active != 0 || s.Repo != two.Root ||
		!slices.Equal(s.Open, []string{two.Root}) || !slices.Equal(s.Dirs[two.Root], []string{"docs"}) {
		t.Fatalf("存的是 %+v", s)
	}
	if got := s.Tabs[0]; got != (workspace.Tab{Path: at.Abs, Pinned: true, Line: 30, Col: 4, Top: 22}) {
		t.Fatalf("a.txt 存成 %+v", got)
	}

	// 同一个工作区再打开：New 放回展开状态，Start 里的 restoreTabs 放回标签
	b, wait := newTestAppIn(t, ws, stateDir)
	if b.Ws.Current().Root != two.Root || TreeOf(b.Ws.Repos[0]).Expanded || !TreeOf(b.Ws.Repos[1]).Expanded || !FilesOf(b.Ws.Repos[1]).Open["docs"] {
		t.Fatalf("展开状态：当前 %s，%v %v %v", b.Ws.Current().Name, TreeOf(b.Ws.Repos[0]).Expanded, TreeOf(b.Ws.Repos[1]).Expanded, FilesOf(b.Ws.Repos[1]).Open)
	}
	b.Space().restoreTabs()
	t.Cleanup(b.Close)
	var titles []string
	for _, d := range b.Ws.Editor.Docs {
		titles = append(titles, d.FullTitle())
	}
	if !slices.Equal(titles, []string{"a.txt", "README.md", "a.txt · 未暂存", "out.txt"}) {
		t.Fatalf("标签 %v（u.txt 没了要跳过）", titles)
	}
	ba := b.Ws.Editor.Docs[0]
	if b.Ed().CurrentDoc() != ba || !ba.Pinned || b.Ws.Editor.Docs[1].Pinned || !b.Ws.Editor.Docs[2].Pinned || !b.Ws.Editor.Docs[3].Pinned || ba.Top != 22 {
		t.Fatalf("当前 %v，固定 %v %v %v %v，Top %d", b.Ed().CurrentDoc().Title, ba.Pinned, b.Ws.Editor.Docs[1].Pinned, b.Ws.Editor.Docs[2].Pinned, b.Ws.Editor.Docs[3].Pinned, ba.Top)
	}
	wait("读完", func() bool {
		return !slices.ContainsFunc(b.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Loading })
	})
	if p, _ := ba.Cursor(); p != (text.Pos{Line: 30, Col: 4}) {
		t.Fatalf("光标 %+v", p)
	}
	if !slices.Equal(b.W.Shared.Recent, []string{"/x/last.go"}) {
		t.Fatalf("最近打开被打乱了：%v", b.W.Shared.Recent)
	}
	if b.Ed().CanBack() {
		t.Fatal("重开的标签不该进 ‹ › 的历史")
	}

	// 没有记录的工作区：照旧只展开当前仓库
	c, _ := newTestApp(t, testutil.Workspace(t, root, two.Root))
	if !TreeOf(c.Ws.Repos[0]).Expanded || TreeOf(c.Ws.Repos[1]).Expanded || len(c.Ws.Editor.Docs) != 0 {
		t.Fatal("没有记录时应只展开第一个仓库")
	}
}

// 历史版本和 Diff 标签按 SHA 记进会话（Path 写仓库根，老版本看到是目录就跳过），重开时 Key 一样、分组一样、
// 历史版本的光标回到原处；提交被清理掉了的标签留着、换成一句说明，下次不再记；仓库不在了、不是仓库的跳过；
// 终端输出、变基向导不记。
func TestSessionGitTabs(t *testing.T) {
	r := testutil.NewRepo(t, "one")
	r.Write("a.go", "package a\n\nfunc A() {}\n")
	r.Commit("一")
	c1 := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	r.Write("a.go", "package a\n\n// A 是 A。\nfunc A() {}\n\nfunc B() {}\n")
	r.Commit("二")
	c2 := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	r.Write("b.txt", "b\n")
	r.Commit("三")
	c3 := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	r.Git("switch", "-q", "-c", "tmp")
	r.Write("gone.txt", "会被清理掉\n")
	r.Commit("临时")
	c4 := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	r.Git("switch", "-q", "main")
	r.Write("a.go", "package a\n\nfunc A() { /* 改了 */ }\n")
	plain := t.TempDir() // 不是仓库的文件夹
	ws := testutil.Workspace(t, r.Root, plain)
	stateDir := t.TempDir()

	a, wait := newTestAppIn(t, ws, stateDir)
	repo := a.Ws.Repos[0]
	ver := a.Ed().OpenVersion(repo, git.Change{Kind: git.InCommit, Path: "a.go", Code: 'M', Commit: c2, Parent: c1})
	inCommit := a.Ed().OpenDiff(repo, git.Change{Kind: git.InCommit, Path: "a.go", Code: 'M', Commit: c2, Parent: c1}, true)
	rng := a.Ed().OpenDiff(repo, git.Change{Kind: git.InCommit, Path: "b.txt", Code: 'A', Commit: c3, Parent: c1, Range: true}, false)
	unstaged := a.Ed().OpenDiff(repo, git.Change{Kind: git.Unstaged, Path: "a.go", Code: 'M'}, true)
	goneVer := a.Ed().OpenVersion(repo, git.Change{Kind: git.InCommit, Path: "gone.txt", Code: 'A', Commit: c4, Parent: c3})
	term := docs.NewTermText(r.Root, 1, "终端 · one · 终端 1")
	a.Ed().addDoc(term, true)
	wait("读完", func() bool {
		return !slices.ContainsFunc(a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Loading })
	})
	ver.JumpTo(docs.Jump{Line: 3, Col: 5})
	a.Ed().SplitDoc(ver, SideRight)
	if !a.Ed().Split() || a.Ed().GroupOf(ver) == a.Ed().GroupOf(inCommit) {
		t.Fatal("历史版本没分到右边")
	}
	keys := map[docs.Key]bool{}
	for _, d := range []*docs.Doc{ver, inCommit, rng, unstaged, goneVer} {
		keys[d.Key()] = true
	}
	a.Flush()
	a.Close()

	st, err := loadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions[ws]
	if s == nil || len(s.Tabs) != 5 || s.Layout == nil {
		t.Fatalf("存的是 %+v", s)
	}
	for _, tab := range s.Tabs {
		// 老版本：Path 是绝对路径（不删、下标不错位），os.Stat 是目录（跳过）
		if fi, err := os.Stat(tab.Path); tab.Kind == "" || !filepath.IsAbs(tab.Path) || err != nil || !fi.IsDir() || tab.Repo != r.Root {
			t.Fatalf("%+v：老版本读不过去", tab)
		}
	}
	vt := s.Tabs[slices.IndexFunc(s.Tabs, func(tab workspace.Tab) bool { return tab.Kind == workspace.TabVersion && tab.Change.Commit == c2 })]
	if *vt.Change != (workspace.TabChange{Kind: "commit", Path: "a.go", Code: "M", Commit: c2, Parent: c1}) || vt.Line != 3 || vt.Col != 5 || !vt.Pinned {
		t.Fatalf("历史版本存成 %+v %+v", vt, vt.Change)
	}
	dt := s.Tabs[slices.IndexFunc(s.Tabs, func(tab workspace.Tab) bool { return tab.Kind == workspace.TabDiff && tab.Change.Range })]
	if *dt.Change != (workspace.TabChange{Kind: "commit", Path: "b.txt", Code: "A", Commit: c3, Parent: c1, Range: true}) || dt.Pinned || dt.Line != 0 || dt.Top != 0 {
		t.Fatalf("比较两个提交的 Diff 存成 %+v %+v", dt, dt.Change)
	}
	if testing.Verbose() {
		for _, tab := range []workspace.Tab{vt, s.Tabs[slices.IndexFunc(s.Tabs, func(tab workspace.Tab) bool {
			return tab.Kind == workspace.TabDiff && tab.Change.Kind == "commit" && !tab.Change.Range
		})]} {
			j, _ := json.MarshalIndent(tab, "", "  ")
			t.Logf("%s", j)
		}
	}

	// 提交 c4 被清理掉、加一个不在的仓库和一个不是仓库的文件夹的标签，再打开
	r.Git("branch", "-q", "-D", "tmp")
	r.Git("reflog", "expire", "--expire=now", "--all")
	r.Git("gc", "-q", "--prune=now")
	s.Tabs = append(s.Tabs,
		workspace.Tab{Path: "/nowhere", Kind: workspace.TabVersion, Repo: "/nowhere", Change: &workspace.TabChange{Kind: "commit", Path: "a.go", Commit: c2}},
		workspace.Tab{Path: plain, Kind: workspace.TabDiff, Repo: plain, Change: &workspace.TabChange{Kind: "unstaged", Path: "x"}},
		workspace.Tab{Path: r.Root, Kind: workspace.TabDiff, Repo: r.Root, Change: &workspace.TabChange{Kind: "什么", Path: "a.go"}})
	if err := workspace.SaveState(stateDir, st); err != nil {
		t.Fatal(err)
	}
	b, wait := newTestAppIn(t, ws, stateDir)
	b.Space().restoreTabs()
	t.Cleanup(b.Close)
	if len(b.Ed().AllDocs()) != 5 || !b.Ed().Split() {
		t.Fatalf("重开了 %d 个，分组 %v", len(b.Ed().AllDocs()), b.Ed().Split())
	}
	wait("读完", func() bool {
		return !slices.ContainsFunc(b.Ed().AllDocs(), func(d *docs.Doc) bool { return d.Loading })
	})
	var bver, bgone, bcommit *docs.Doc
	for _, d := range b.Ed().AllDocs() {
		if !keys[d.Key()] {
			t.Fatalf("多出来 %v", d.Key())
		}
		switch d.Key() {
		case ver.Key():
			bver = d
		case goneVer.Key():
			bgone = d
		case inCommit.Key():
			bcommit = d
		}
	}
	if p, _ := bver.Cursor(); p != (text.Pos{Line: 3, Col: 5}) || b.Ed().GroupOf(bver) == b.Ed().GroupOf(bcommit) || bver.Info != "" {
		t.Fatalf("历史版本光标 %+v，和提交里的 Diff 同组 %v，%q", p, b.Ed().GroupOf(bver) == b.Ed().GroupOf(bcommit), bver.Info)
	}
	if bcommit.DiffModel == nil || bcommit.Gone {
		t.Fatalf("提交里的 Diff 没读出来：%q", bcommit.Info)
	}
	if !bgone.Gone || bgone.Info != docs.CommitGoneNote(c4) || !strings.Contains(bgone.Info, git.Short(c4)) {
		t.Fatalf("提交没了：Gone %v，%q", bgone.Gone, bgone.Info)
	}
	if _, ok := sessionTab(bgone); ok {
		t.Fatal("提交没了的标签下次不该再记")
	}
	if _, ok := sessionTab(term); ok {
		t.Fatal("终端输出的标签不该记")
	}

	// ⇧⌘T 重开提交没了的标签也是那句；提交里的 Diff 也一样
	b.Ed().CloseDoc(bgone)
	b.Ed().ReopenClosed()
	again := b.Ed().CurrentDoc()
	wait("重开读完", func() bool { return !again.Loading })
	if again.Key() != goneVer.Key() || again.Info != docs.CommitGoneNote(c4) {
		t.Fatalf("⇧⌘T 重开：%v %q", again.Key(), again.Info)
	}
	gd := b.Ed().OpenDiff(b.Ws.Repos[0], git.Change{Kind: git.InCommit, Path: "gone.txt", Code: 'A', Commit: c4, Parent: c3}, true)
	wait("Diff 读完", func() bool { return !gd.Loading })
	if !gd.Gone || gd.Info != docs.CommitGoneNote(c4) || gd.DiffModel != nil {
		t.Fatalf("提交没了的 Diff：Gone %v，%q", gd.Gone, gd.Info)
	}
	if got := b.Space().session(); len(got.Tabs) != 4 {
		t.Fatalf("下次记 %d 个（提交没了的两个不记）", len(got.Tabs))
	}
}

// TestSessionLayoutRatioAndDepth 验证 EdNode/TermNode.Share 挡住 NaN/Inf，
// 且 restoreLayout 限制递归深度并规范化非法 Ratio。
func TestSessionLayoutRatioAndDepth(t *testing.T) {
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0, 1, -0.5, 2} {
		en := &EdNode{Ratio: bad}
		if got := *en.Share(); got != 0.5 {
			t.Errorf("EdNode.Share(%v) = %v，期望 0.5", bad, got)
		}
		tn := &TermNode{Ratio: bad}
		if got := *tn.Share(); got != 0.5 {
			t.Errorf("TermNode.Share(%v) = %v，期望 0.5", bad, got)
		}
	}

	a := Blank()
	d1 := docs.NewPath("/tmp/a.go")
	d2 := docs.NewPath("/tmp/b.go")
	a.Ed().addDoc(d1, true)
	a.Ed().addDoc(d2, true)

	// 含 NaN Ratio 的两列布局应被修正为 0.5，不让 NaN 进入拆分树
	nanLay := &workspace.Layout{
		Row:   true,
		Ratio: float32(math.NaN()),
		A:     &workspace.Layout{Tabs: []int{0}, Focus: true},
		B:     &workspace.Layout{Tabs: []int{1}},
	}
	a.Ed().restoreLayout(nanLay, []*docs.Doc{d1, d2})
	if r := a.Ed().Editors().Ratio; math.IsNaN(float64(r)) || r != 0.5 {
		t.Fatalf("restoreLayout(NaN) Ratio = %v，期望 0.5", r)
	}

	// 100 层恶意嵌套布局不能栈溢出，且所有标签都保留
	a2 := Blank()
	d3 := docs.NewPath("/tmp/c.go")
	d4 := docs.NewPath("/tmp/d.go")
	a2.Ed().addDoc(d3, true)
	a2.Ed().addDoc(d4, true)
	deep := &workspace.Layout{Tabs: []int{0, 1}, Focus: true}
	for range 100 {
		deep = &workspace.Layout{Row: true, Ratio: 0.5, A: deep, B: &workspace.Layout{}}
	}
	a2.Ed().restoreLayout(deep, []*docs.Doc{d3, d4})
	if got := len(a2.Ed().AllDocs()); got != 2 {
		t.Fatalf("深嵌套 restoreLayout 后标签数 = %d，期望 2", got)
	}
}
