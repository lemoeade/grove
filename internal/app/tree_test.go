package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/watch"
	"github.com/lemoeade/grove/internal/workspace"
)

// selPath 是文件树光标那行的仓库和路径（没有为 nil, ""）。
func selPath(a *App) (*Repo, string) {
	row, ok := a.Tree().TreeRowAt(a.Ws.Tree.Sel)
	if !ok {
		return nil, ""
	}
	return row.Repo, row.Path
}

func TestFollowCurrent(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	other := testutil.NewRepo(t, "other")
	other.Write("docs/guide.md", "# guide\n")
	other.Write("a.txt", "other a\n")
	other.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, root, other.Root))
	r, o := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return FilesOf(r).Loaded })
	frame := func() bool { return a.Tree().FollowCurrent() }
	docIdx := func(rr *Repo, rel string) int {
		return slices.IndexFunc(a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Root == rr.Root && d.Rel == rel })
	}

	// 从别处打开另一个仓库的文件：树展开那个仓库（还没读，读到再选）；当前仓库、侧栏模式都不变
	a.Ed().OpenFile(o, "docs/guide.md", true)
	if !frame() {
		t.Fatal("换了当前标签，树应该跟")
	}
	wait("读第二个仓库并选中", func() bool { rr, p := selPath(a); return rr == o && p == "docs/guide.md" })
	if a.Ws.Current() != r || a.W.Lay.SidebarMode != workspace.ModeFiles || !TreeOf(o).Expanded {
		t.Fatalf("跟随不该换当前仓库 %v / 模式 %s / 展开 %v", a.Ws.Current().Name, a.W.Lay.SidebarMode, TreeOf(o).Expanded)
	}
	// 同一个标签不再跟：收起目录后不会又被展开
	a.Tree().ToggleDir(o, "docs")
	if frame() || FilesOf(o).Open["docs"] {
		t.Fatal("同一个标签又跟了一遍")
	}

	// 文件树自己打开的：光标已经在那行，不再动
	i := slices.IndexFunc(a.Tree().TreeRows(), func(row TreeRow) bool { return row.Repo == r && row.Path == "u.txt" })
	a.Ws.Tree.Sel = i
	a.Tree().chooseOnly(i)
	a.Tree().ClickTreeRow(false, false)
	if d := a.Ed().CurrentDoc(); d == nil || d.Rel != "u.txt" {
		t.Fatalf("点了 u.txt 打开的是 %+v", d)
	}
	ver := FilesOf(r).Version
	if frame() || a.Ws.Tree.Sel != i || FilesOf(r).Version != ver {
		t.Fatal("树自己打开的文件不该再跟")
	}

	// 筛选时不跟，清掉筛选后跟一次
	a.Tree().SetFilter("guide")
	a.Ed().SelectDoc(docIdx(o, "docs/guide.md"))
	if frame() {
		t.Fatal("筛选时不该跟")
	}
	a.Tree().SetFilter("")
	if !frame() {
		t.Fatal("清掉筛选后应该跟一次")
	}
	if rr, p := selPath(a); rr != o || p != "docs/guide.md" || !FilesOf(o).Open["docs"] {
		t.Fatalf("清掉筛选后选中 %v %q", rr, p)
	}

	// 侧栏在 Git 模式时不跟，切回文件模式跟一次
	a.Ed().ShowSidebar(workspace.ModeGit)
	a.Ed().SelectDoc(docIdx(r, "a.txt"))
	if a.Ed().CurrentDoc() == nil || a.Ed().CurrentDoc().Rel != "a.txt" {
		a.Ed().OpenFile(r, "a.txt", true)
	}
	if frame() {
		t.Fatal("Git 模式时不该跟")
	}
	a.Ed().ShowSidebar(workspace.ModeFiles)
	if !frame() {
		t.Fatal("切回文件模式应该跟一次")
	}
	if rr, p := selPath(a); rr != r || p != "a.txt" {
		t.Fatalf("切回文件模式后选中 %v %q", rr, p)
	}

	// 设置关掉：不跟；正在输入名字、正在拖也不跟
	a.W.Shared.Settings.TreeNoFollow = true
	a.Ed().SelectDoc(docIdx(o, "docs/guide.md"))
	if frame() {
		t.Fatal("关了跟随还在跟")
	}
	a.W.Shared.Settings.TreeNoFollow = false
	a.Ws.Tree.dragging = true
	if frame() {
		t.Fatal("拖的时候不该跟")
	}
	a.Ws.Tree.dragging = false
	if !frame() {
		t.Fatal("打开跟随、不拖了，应该跟上当前标签")
	}

	// 定位当前文件：不管设置，清掉筛选
	a.W.Shared.Settings.TreeNoFollow = true
	a.Ed().SelectDoc(docIdx(r, "a.txt"))
	a.Tree().SetFilter("nothing")
	a.Tree().RevealCurrent()
	if rr, p := selPath(a); a.Ws.Tree.Filter != "" || rr != r || p != "a.txt" {
		t.Fatalf("定位当前文件后筛选 %q，选中 %v %q", a.Ws.Tree.Filter, rr, p)
	}
	a.W.Shared.Settings.TreeNoFollow = false
	if frame() {
		t.Fatal("定位过的标签不该再跟")
	}
}

// 没提交的改动的 Diff 对着工作区里的那个文件：文件树照样跟、能定位；提交里的和删掉的文件的不跟，也没有"定位当前文件"。
func TestFollowDiff(t *testing.T) {
	r0 := testutil.NewRepo(t, "diffs")
	r0.Write("docs/a.txt", "一\n")
	r0.Write("gone.txt", "没了\n")
	r0.Commit("初始")
	r0.Write("docs/a.txt", "二\n")
	os.Remove(filepath.Join(r0.Root, "gone.txt"))
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return FilesOf(r).Loaded })
	for _, c := range []struct {
		ch   git.Change
		want bool
	}{
		{git.Change{Kind: git.InCommit, Code: 'A', Path: "docs/a.txt", Commit: r0.Git("rev-parse", "HEAD")}, false},
		{git.Change{Kind: git.Unstaged, Code: 'D', Path: "gone.txt"}, false},
		{git.Change{Kind: git.Unstaged, Code: 'M', Path: "docs/a.txt"}, true},
	} {
		a.Ed().OpenDiff(r, c.ch, true)
		if got := a.Tree().FollowCurrent(); got != c.want || a.Tree().CanRevealCurrent() != c.want {
			t.Errorf("%c %s（%v）：跟随 %v、能定位 %v，应是 %v", c.ch.Code, c.ch.Path, c.ch.Kind, got, a.Tree().CanRevealCurrent(), c.want)
		}
	}
	if rr, p := selPath(a); rr != r || p != "docs/a.txt" {
		t.Errorf("跟到了 %v %q，该是 docs/a.txt", rr, p)
	}
}

// treeNames 是仓库 r 那段行的名字（合并行用 " / " 连起来），带深度。
func treeNames(a *App, r *Repo) []string {
	var out []string
	for _, row := range a.Tree().TreeRows() {
		if row.Repo != r || row.Root || row.Note != "" {
			continue
		}
		name := row.Label()
		if row.Edit {
			name = "[输入框]"
		}
		out = append(out, strings.Repeat("  ", row.Depth-1)+name)
	}
	return out
}

func TestCompactTree(t *testing.T) {
	repo := testutil.NewRepo(t, "proj")
	repo.Write("internal/ui/view.go", "package ui\n")
	repo.Write("lib/one/two/three.go", "package two\n")
	repo.Write("docs/x.md", "x\n")
	repo.Write("docs/sub/y.md", "y\n")
	repo.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return hasFile(r, "docs/x.md") })
	want := func(what string, names ...string) {
		t.Helper()
		if got := treeNames(a, r); !slices.Equal(got, names) {
			t.Fatalf("%s：%q", what, got)
		}
	}
	want("合并只有一个子目录的目录", "docs", "internal / ui", "lib / one / two")

	// 点中间那段的箭头：整行展开（每一层都展开）
	a.Tree().ToggleDir(r, "internal")
	want("展开合并行", "docs", "internal / ui", "  view.go", "lib / one / two")
	if !FilesOf(r).Open["internal"] || !FilesOf(r).Open["internal/ui"] {
		t.Fatal("展开合并行应该每一层都展开")
	}
	// 点这一行：收起只收最深那段
	i := slices.IndexFunc(a.Tree().TreeRows(), func(row TreeRow) bool { return row.Path == "internal/ui" })
	a.Ws.Tree.Sel = i
	a.Tree().chooseOnly(i)
	a.Tree().ClickTreeRow(false, false)
	if !FilesOf(r).Open["internal"] || FilesOf(r).Open["internal/ui"] {
		t.Fatalf("收起合并行：%v", FilesOf(r).Open)
	}
	// → 展开、← 收起
	a.Tree().TreeRight()
	if !FilesOf(r).Open["internal/ui"] {
		t.Fatal("→ 没展开合并行")
	}
	a.Tree().TreeLeft()
	if FilesOf(r).Open["internal/ui"] {
		t.Fatal("← 没收起合并行")
	}

	// 显示中间那段：选中合并行
	a.Tree().Reveal(r, "lib/one")
	if row, _ := a.Tree().TreeRowAt(a.Ws.Tree.Sel); row.Path != "lib/one/two" || len(row.Chain) != 3 {
		t.Fatalf("显示 lib/one 选中 %+v", row.Row)
	}

	// 在中间那段新建：输入框对着的目录自己一行；取消后合回去、选中合并行
	a.Tree().StartNew(r, "lib/one", false)
	want("在 lib/one 新建", "docs", "internal / ui", "lib", "  one", "    [输入框]", "    two")
	a.Tree().CancelEdit()
	if row, _ := a.Tree().TreeRowAt(a.Ws.Tree.Sel); row.Path != "lib/one/two" {
		t.Fatalf("取消新建后选中 %+v", row.Row)
	}

	// 中间那层多了文件：拆开
	repo.Write("lib/one/readme.md", "r\n")
	a.Tree().LoadFiles(r)
	wait("重读", func() bool { return hasFile(r, "lib/one/readme.md") })
	FilesOf(r).SetOpen("lib/one/two", false)
	want("lib/one 有了文件", "docs", "internal / ui", "lib / one", "  two", "  readme.md")

	// 设置关掉：一层一行
	a.W.Shared.Settings.TreeNoCompact = true
	a.Prefs().SettingsChanged()
	FilesOf(r).CollapseAll()
	want("关掉合并", "docs", "internal", "lib")
}

// 空目录：整棵读之后后台找空目录放进树，被 .gitignore 忽略的不放；目录里有了文件再整棵读，
// 就不再算找到的空目录。增量刷新时冒出来的见 TestTreeIncremental。全在临时仓库上。
func TestEmptyDirsInTree(t *testing.T) {
	r0 := testutil.NewRepo(t, "empty")
	r0.Write(".gitignore", "build/\n*.tmp\n")
	r0.Write("src/a.go", "package src\n")
	r0.Commit("初始")
	for _, d := range []string{"empty/dir", "build/x", "src/cache.tmp", "src/keep"} {
		if err := os.MkdirAll(filepath.Join(r0.Root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	wait("空目录放进树", func() bool {
		return idle(r)() && !FilesOf(r).Loading && FilesOf(r).Dir("empty/dir") != nil && FilesOf(r).Dir("src/keep") != nil
	})
	for _, d := range []string{"build/x", "src/cache.tmp"} {
		if FilesOf(r).Extra[d] {
			t.Errorf("被忽略的 %s 当成空目录放进来了", d)
		}
	}
	r0.Write("empty/dir/f.txt", "f\n")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("不空了", func() bool { return idle(r)() && hasFile(r, "empty/dir/f.txt") && !FilesOf(r).Extra["empty/dir"] })
	if !FilesOf(r).Extra["src/keep"] {
		t.Error("还空着的 src/keep 掉了")
	}
}

// TestTreeRowParent 验证多仓库嵌套目录下 TreeRow.Parent 链与 TreeLeft 一致（含紧凑、非紧凑、筛选和新建输入框）。
func TestTreeRowParent(t *testing.T) {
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

// 磁盘上拆开写的名字（e + U+0301，老 Mac 上建的、解压出来的常见），git 在 macOS 上报成合起来的 é：同一个目录里别的文件变了，
// 增量刷新不能把它从树里去掉；新来的、在拆开写的目录里的也认得出；从访达、终端来的拆开写的路径和文件树里点的是同一个标签。
func TestTreeDecomposedNames(t *testing.T) {
	const nfd, nfc = "cafe\u0301", "caf\u00e9"
	r0 := testutil.NewRepo(t, "norm")
	r0.Write("a.txt", "a\n")
	r0.Write("sub/"+nfd+".txt", "x\n")
	r0.Write("dir-"+nfd+"/y.txt", "y\n")
	r0.Commit("初始")
	if !strings.Contains(testutil.GitOut(t, r0.Root, "-c", "core.quotepath=false", "ls-files"), nfc) {
		t.Skip("git 在这里照原样报名字（core.precomposeunicode）")
	}
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	wait("读文件树", func() bool { return idle(r)() && FilesOf(r).Loaded })
	changed := func(dir, want string) {
		t.Helper()
		a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{dir}})
		wait(want, func() bool { return idle(r)() && hasFile(r, want) })
	}
	r0.Write("sub/new.txt", "n\n")
	changed("sub", "sub/new.txt")
	if !hasFile(r, "sub/"+nfc+".txt") {
		t.Errorf("旁边的文件变了，它从树里没了：%+q", FilesOf(r).Paths)
	}
	r0.Write("sub/2"+nfd+".txt", "n\n")
	changed("sub", "sub/2"+nfc+".txt")
	r0.Write("dir-"+nfd+"/new.txt", "n\n")
	changed("dir-"+nfd, "dir-"+nfc+"/new.txt")

	d := a.Ed().OpenFile(r, "sub/"+nfc+".txt", true)
	p := filepath.Join(r.Root, "sub", nfd+".txt")
	if got := a.Ed().OpenPath(p); got != d {
		t.Errorf("OpenPath 另开了 %+q", got.Rel)
	}
	if !a.MD().OpenLink(r.Root, p) || a.Ed().CurrentDoc() != d {
		t.Errorf("OpenLink 另开了 %+q", a.Ed().CurrentDoc().Rel)
	}
	wait("读完", func() bool { return !d.Loading })
}

// 拆开写的目录（磁盘上）里有空目录、从访达拖来的文件名是拆开写的：从磁盘读来的名字和 git 报的合起来的是同一个，
// 树里只有一份。大仓库的空目录是展开到哪层读哪层，一样。
func TestTreeDecomposedOnce(t *testing.T) {
	const nfd, nfc = "cafe\u0301", "caf\u00e9"
	if files.GitName(nfd) != nfc {
		t.Skip("git 在这里照原样报名字")
	}
	for _, big := range []bool{false, true} {
		t.Run(fmt.Sprintf("大仓库=%t", big), func(t *testing.T) {
			if big {
				old := files.MaxEmptyScan
				files.MaxEmptyScan = 0
				t.Cleanup(func() { files.MaxEmptyScan = old })
			}
			r0 := testutil.NewRepo(t, "norm")
			r0.Write("dir-"+nfd+"/y.txt", "y\n")
			r0.Commit("初始")
			os.MkdirAll(filepath.Join(r0.Root, "dir-"+nfd, "empty"), 0o755)
			a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
			r := a.Ws.Repos[0]
			a.Repos().RefreshRepo(r, WhyManual)
			a.Tree().EnsureFiles(r)
			wait("读文件树", func() bool { return idle(r)() && FilesOf(r).Loaded })
			TreeOf(r).Expanded = true
			FilesOf(r).SetOpen("dir-"+nfc, true)
			wait("找到空目录", func() bool {
				a.Tree().TreeRows() // 大仓库的画行时才读
				return FilesOf(r).Dir("dir-"+nfc+"/empty") != nil || FilesOf(r).Dir("dir-"+nfd) != nil
			})

			if FilesOf(r).Dir("dir-"+nfd) != nil {
				t.Fatalf("目录列了两份：%v", FilesOf(r).Extra)
			}

			src := filepath.Join(t.TempDir(), "new-"+nfd+".txt")
			os.WriteFile(src, []byte("x\n"), 0o644)
			a.Tree().DropFiles([]string{src}, r, "dir-"+nfc)
			a.Win().Accept()
			wait("复制好", func() bool { return idle(r)() && hasFile(r, "dir-"+nfc+"/new-"+nfc+".txt") })
			if n := len(FilesOf(r).Paths); n != 2 {
				t.Errorf("复制进来的列了两份：%+q", FilesOf(r).Paths)
			}

			// 监听到的增量刷新：删掉文件，空了的目录留着
			os.Remove(filepath.Join(r0.Root, "dir-"+nfd, "y.txt"))
			os.Remove(filepath.Join(r0.Root, "dir-"+nfd, "new-"+nfd+".txt"))
			os.Remove(filepath.Join(r0.Root, "dir-"+nfd, "empty"))
			a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{"dir-" + nfc}})
			var got []string
			wait("只剩空了的目录", func() bool {
				got = nil
				for _, row := range a.Tree().TreeRows() {
					if row.Path != "" {
						got = append(got, row.Path)
					}
				}
				return idle(r)() && !FilesOf(r).Loading && !FilesOf(r).Has("dir-"+nfc+"/y.txt") && len(got) > 0
			})
			if len(got) != 1 || got[0] != "dir-"+nfc {
				t.Errorf("树里是 %+q", got)
			}
		})
	}
}
