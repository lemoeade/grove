package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 普通文件夹（不是 Git 仓库）和一个仓库放在同一个工作区：文件树直接列目录，Git 栏只有段头、不能展开，
// 历史不读、"所有仓库"跳过它，git 命令不能用（git init 除外），搜索也搜它；监听照样报文件变化，
// git init 之后重读就成了仓库。git init 只在 t.TempDir() 里跑。
func TestPlainFolder(t *testing.T) {
	g := testutil.NewRepo(t, "g")
	g.Write("README.md", "仓库\n")
	g.Commit("一")
	dir := filepath.Join(t.TempDir(), "notes")
	for _, f := range []string{"a.txt", "sub/b.go", "node_modules/m/i.js", ".cache/z"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("needle "+f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws := testutil.NamedWorkspace(t, "混合", g.Root, dir)
	a, wait := newTestApp(t, ws)
	defer a.Close()
	a.Start()
	gr, r := a.Ws.Repos[0], a.Ws.Repos[1]
	wait("两个都读完", func() bool { return idle(gr)() && idle(r)() && r.Watching() && gr.Watching() })
	if !r.Plain || r.Err != nil || gr.Plain || r.Status.Count != 0 || r.Branches != nil {
		t.Fatalf("plain=%v err=%v 仓库 plain=%v status=%+v", r.Plain, r.Err, gr.Plain, r.Status)
	}

	// 文件树：直接列目录，node_modules 和点开头的目录列着但不往里走（见 TestPlainDotDirs）
	a.Tree().ToggleRepo(r)
	wait("文件树", func() bool { return FilesOf(r).Loaded && !FilesOf(r).Loading })
	if FilesOf(r).Err != nil || !slices.Equal(FilesOf(r).Paths, []string{"a.txt", "sub/b.go"}) {
		t.Fatalf("文件：%v %v", FilesOf(r).Paths, FilesOf(r).Err)
	}

	// Git 栏：只有段头；展开 / 收起都不动它
	rows := a.Git().GitRows()
	if n := len(slices.DeleteFunc(slices.Clone(rows), func(row ChangeRow) bool { return row.Repo != r })); n != 1 || a.Git().GitOpen(r) {
		t.Errorf("普通文件夹在 Git 栏里有 %d 行，open=%v", n, a.Git().GitOpen(r))
	}
	a.Git().ToggleGitRepo(r)
	a.Git().SetAllGitOpen(false)
	if PanelOf(r).Fold != FoldAuto || a.Git().GitOpen(r) || a.Git().GitOpen(gr) || a.Git().AllGitOpen() {
		t.Errorf("fold=%d open=%v 仓库 open=%v all=%v", PanelOf(r).Fold, a.Git().GitOpen(r), a.Git().GitOpen(gr), a.Git().AllGitOpen())
	}
	a.Git().SetAllGitOpen(true)
	if PanelOf(r).Fold != FoldAuto || !a.Git().AllGitOpen() {
		t.Errorf("全部展开后 fold=%d all=%v", PanelOf(r).Fold, a.Git().AllGitOpen())
	}

	// 历史：不读；"所有仓库"只排仓库的提交
	a.Hist().EnsureHistory(r)
	if HistOf(r).Loading || HistOf(r).Loaded {
		t.Error("普通文件夹读了历史")
	}
	a.Hist().EnsureAllHistory()
	wait("仓库的历史", func() bool { return HistOf(gr).Loaded && !HistOf(gr).Loading })
	if !a.Hist().AllHistDone() || AllHistShown(a.Hist().AllHistRows()) != 1 {
		t.Errorf("所有仓库：done=%v 提交 %d", a.Hist().AllHistDone(), AllHistShown(a.Hist().AllHistRows()))
	}

	// 命令：当前是普通文件夹时 git 命令都不能用（刷新、运行 git 命令、全部抓取除外）
	a.UseRepo(r)
	for id, want := range map[string]bool{"git.fetch": false, "git.pull": false, "git.push": false, "git.stageAll": false,
		"git.newBranch": false, "git.stash": false, "git.refresh": true, "git.command": true, "git.fetchAll": true} {
		if got := a.CanRun(Find(id)); got != want {
			t.Errorf("%s 能用 = %v，要 %v", id, got, want)
		}
	}
	a.Palette().RunCommand(r, "git status")
	if a.Ws.saying.Text != "当前文件夹不是 Git 仓库" || r.Running() != nil || len(r.Ops.Queue) != 0 {
		t.Errorf("git status：toast %q", a.Ws.saying.Text)
	}
	a.UseRepo(gr)
	if !a.CanRun(Find("git.newBranch")) { // 抓取要有远程（FetchWhy），这里看新建分支
		t.Error("切回仓库后新建分支还是不能用")
	}

	// 搜索：普通文件夹也搜（列目录）
	a.Ws.Search.Query.Text = "needle"
	a.Search().SearchNow()
	wait("搜完", func() bool { return !a.Ws.Search.Running })
	var hits []string
	for _, m := range a.Ws.Search.Res.Matches {
		if m.Root == r.Root {
			hits = append(hits, m.Path)
		}
	}
	if a.Ws.Search.Res.Err != nil || !slices.Equal(hits, []string{"a.txt", "sub/b.go"}) {
		t.Errorf("搜到 %v（%v）", hits, a.Ws.Search.Res.Err)
	}

	// 监听：新建的文件进文件树
	os.WriteFile(filepath.Join(dir, "sub", "c.md"), []byte("新\n"), 0o644)
	wait("新文件进文件树", func() bool { return FilesOf(r).Loaded && slices.Contains(FilesOf(r).Paths, "sub/c.md") })

	// git init（命令面板里唯一能跑的）：跑完重读就成了仓库，文件树换成 ls-files、监听重开
	a.Palette().RunCommand(r, "init")
	wait("成了仓库", func() bool {
		return idle(r)() && !r.Plain && r.Status.Untracked > 0 && r.Watching() && FilesOf(r).Loaded && !FilesOf(r).Loading
	})
	if !slices.Contains(FilesOf(r).Paths, "a.txt") || !a.Git().GitOpen(r) {
		t.Errorf("git init 之后：文件 %v open=%v", FilesOf(r).Paths, a.Git().GitOpen(r))
	}
	a.UseRepo(r)
	if !a.CanRun(Find("git.stageAll")) {
		t.Error("git init 之后暂存全部还不能用")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
}

// 普通文件夹里点开头的目录、node_modules 当被忽略的目录列（不管"显示被忽略的文件"）：树里有、收着、灰显，
// 里面的不在 Paths 里（⌘P 搜不到），展开时读一层；.git 不列；根下新建的点目录监听到了也进树。
func TestPlainDotDirs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "py")
	for _, f := range []string{"main.py", ".coverage", ".venv/bin/python", ".venv/pyvenv.cfg", ".pytest_cache/README.md",
		"node_modules/m/i.js", ".git/HEAD", ".DS_Store"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.Remove(filepath.Join(dir, ".git", "HEAD")) // 空的 .git 目录：git 不认它是仓库，Walk 也不列
	ws := testutil.NamedWorkspace(t, "py", dir)
	a, wait := newTestApp(t, ws)
	defer a.Close()
	a.Start()
	r := a.Ws.Repos[0]
	wait("读完", func() bool { return idle(r)() && r.Watching() })
	if !r.Plain {
		t.Fatal("不是普通文件夹")
	}
	if !TreeOf(r).Expanded { // 只有一个仓库时本来就展开着
		a.Tree().ToggleRepo(r)
	}
	wait("文件树", func() bool { return FilesOf(r).Loaded && !FilesOf(r).Loading })
	if !slices.Equal(FilesOf(r).Paths, []string{".coverage", "main.py"}) {
		t.Fatalf("文件：%v %v", FilesOf(r).Paths, FilesOf(r).Err)
	}
	row := func(p string) (TreeRow, bool) {
		for _, row := range a.Tree().TreeRows() {
			if row.Repo == r && !row.Root && row.Path == p {
				return row, true
			}
		}
		return TreeRow{}, false
	}
	for _, p := range []string{".pytest_cache", ".venv", "node_modules"} {
		if row, ok := row(p); !ok || !row.Dir || row.Open || !row.Ignored {
			t.Errorf("%s：有 %v、目录 %v、展开 %v、灰显 %v", p, ok, row.Dir, row.Open, row.Ignored)
		}
	}
	for _, p := range []string{".git", ".DS_Store", ".venv/pyvenv.cfg"} {
		if _, ok := row(p); ok {
			t.Errorf("树里有 %s", p)
		}
	}

	// 展开 .venv：读到里面一层
	a.Tree().ToggleDir(r, ".venv")
	if row, ok := row(".venv/bin"); !ok || !row.Dir || !row.Ignored {
		t.Errorf(".venv/bin：%v %+v", ok, row)
	}
	if row, ok := row(".venv/pyvenv.cfg"); !ok || !row.Ignored {
		t.Errorf(".venv/pyvenv.cfg：%v %+v", ok, row)
	}

	// ⌘P：搜不到 .venv 里的
	p := &a.Ws.Palette
	a.Palette().OpenPalette("pyvenv")
	a.Palette().UpdatePalette()
	if got := itemTexts(p.Items); slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "pyvenv") }) {
		t.Errorf("⌘P 搜到了 .venv 里的：%v", got)
	}
	a.Palette().ClosePalette()

	// 根下新建 .cache/、删掉 .pytest_cache/：树跟着变
	if err := os.Mkdir(filepath.Join(dir, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, ".pytest_cache")); err != nil {
		t.Fatal(err)
	}
	wait("新的点目录进树", func() bool {
		c, ok := row(".cache")
		_, old := row(".pytest_cache")
		return ok && c.Ignored && !old
	})
}
