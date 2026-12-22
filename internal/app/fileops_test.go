package app

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/watch"
)

// 文件操作都在临时仓库上测；废纸篓换成测试自己的目录。

// fakeTrash 把东西挪进测试的临时目录，记下挪了什么。挪是在后台 goroutine 里，测试那边读记录要加锁：
// 文件监视先看到东西没了、wait 先读，和这边 append 之间没有 Go 能认的先后（-race 抓到过）。
func fakeTrash(t *testing.T) (func(string) error, func() []string) {
	dir := t.TempDir()
	var mu sync.Mutex
	var got []string
	return func(p string) error {
			err := os.Rename(p, filepath.Join(dir, filepath.Base(p)))
			mu.Lock() // 挪完才记：测试等的是记下了几笔，等到时文件得已经不在
			got = append(got, p)
			mu.Unlock()
			return err
		}, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(got)
		}
}

func TestNewFileAndFolder(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return idle(r)() && hasFile(r, "a.txt") })

	// 名字不行：输入框留着，下面说为什么，什么都没建
	a.Tree().StartNew(r, "", false)
	if a.Ws.Tree.Edit == nil || a.Ws.Tree.Edit.Kind != EditNewFile {
		t.Fatalf("没开输入框：%+v", a.Ws.Tree.Edit)
	}
	rows := a.Tree().TreeRows()
	if a.Ws.Tree.Sel < 0 || !rows[a.Ws.Tree.Sel].Edit || rows[a.Ws.Tree.Sel-1].Repo != r || !rows[a.Ws.Tree.Sel-1].Root {
		t.Fatalf("输入框不在仓库行下面：sel=%d", a.Ws.Tree.Sel)
	}
	for name, want := range map[string]string{
		"":          "要有名字",
		"  ":        "要有名字",
		"../x.txt":  "路径里不能有空的、. 或 .. 这样的一段",
		"a//b":      "路径里不能有空的、. 或 .. 这样的一段",
		".git/x":    "不能用 .git 这个名字",
		"a.txt":     "已经有 a.txt 了",
		"README.md": "已经有 README.md 了",
		`a\b`:       `名字里不能有 \ 或 NUL`,
	} {
		a.Ws.Tree.Edit.Name, a.Ws.Tree.Edit.Err = name, ""
		if a.Tree().CommitEdit() || a.Ws.Tree.Edit == nil || a.Ws.Tree.Edit.Err != want {
			t.Errorf("名字 %q：Err = %q，应为 %q", name, a.Ws.Tree.Edit.Err, want)
		}
	}
	a.Tree().CancelEdit()
	if a.Ws.Tree.Edit != nil || slicesHasEdit(a.Tree().TreeRows()) {
		t.Fatal("取消后输入框还在")
	}
	if a.Ws.Tree.Sel < 0 || !a.Tree().TreeRows()[a.Ws.Tree.Sel].Root {
		t.Fatalf("取消后没选回仓库行：%d", a.Ws.Tree.Sel)
	}

	// 新建文件，带子目录：上级目录一起建，文件打开在标签里，树里选中它
	a.Tree().StartNew(r, "", false)
	a.Ws.Tree.Edit.Name = "notes/todo.md"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没建成：%q", a.Ws.Tree.Edit.Err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "notes", "todo.md")); err != nil || len(b) != 0 {
		t.Fatalf("新文件 %q %v", b, err)
	}
	d := a.Ed().CurrentDoc()
	if d == nil || d.Rel != "notes/todo.md" || !d.Pinned || !a.Win().WantsFocus(FocusEditor) {
		t.Fatalf("新文件没打开：%+v", d)
	}
	wait("树里有新文件并选中", func() bool {
		row, ok := a.Tree().TreeRowAt(a.Ws.Tree.Sel)
		return idle(r)() && hasFile(r, "notes/todo.md") && ok && row.Path == "notes/todo.md"
	})
	if r.Status.Untracked != 2 {
		t.Fatalf("未跟踪 %d", r.Status.Untracked)
	}
	if e := a.W.Output[len(a.W.Output)-1]; e.Title != "新建文件 notes/todo.md" || e.Failed {
		t.Fatalf("输出栏 %+v", e)
	}

	// 新建文件夹（空的，git ls-files 列不出来）：在选中的目录下面建，树里看得到、展开着
	a.Tree().StartNew(r, "notes", true)
	rows = a.Tree().TreeRows()
	if !rows[a.Ws.Tree.Sel].Edit || rows[a.Ws.Tree.Sel-1].Path != "notes" || rows[a.Ws.Tree.Sel].Depth != rows[a.Ws.Tree.Sel-1].Depth+1 {
		t.Fatalf("输入框不在 notes 下面：%+v", rows[a.Ws.Tree.Sel])
	}
	a.Ws.Tree.Edit.Name = "drafts"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没建成：%q", a.Ws.Tree.Edit.Err)
	}
	if fi, err := os.Stat(filepath.Join(root, "notes", "drafts")); err != nil || !fi.IsDir() {
		t.Fatalf("文件夹 %v", err)
	}
	wait("树里有空文件夹", func() bool {
		row, ok := a.Tree().TreeRowAt(a.Ws.Tree.Sel)
		return !FilesOf(r).Loading && FilesOf(r).Dir("notes/drafts") != nil && ok && row.Dir && row.Path == "notes/drafts"
	})
	// 外面删了它，再读一遍就不在树里了
	os.Remove(filepath.Join(root, "notes", "drafts"))
	a.Tree().LoadFiles(r)
	wait("重读文件列表", func() bool { return !FilesOf(r).Loading })
	if FilesOf(r).Dir("notes/drafts") != nil || FilesOf(r).Extra["notes/drafts"] {
		t.Fatal("删掉的空文件夹还在树里")
	}
}

// 敲的名字和树里的写法不一样：目录 docs 敲成了 DOCS（不分大小写的卷），é 是拆开写的（贴来的）。
// 文件树、标签、撤销记的都是 git 报的那个名字，不多出一份。
func TestNewFileSpelledAsListed(t *testing.T) {
	root, a, r, wait, moved := undoApp(t)
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "x.md"), []byte("x\n"), 0o644)
	a.Tree().LoadFiles(r)
	wait("读文件列表", func() bool { return hasFile(r, "docs/x.md") })
	if !testutil.Exists(filepath.Join(root, "DOCS")) || !testutil.Exists(filepath.Join(root, "docs")) {
		t.Skip("这个卷分大小写")
	}
	const nfd, nfc = "cafe\u0301", "caf\u00e9"
	if files.GitName(nfd) != nfc {
		t.Skip("git 在这里照原样报名字")
	}
	a.Tree().StartNew(r, "", false)
	a.Ws.Tree.Edit.Name = "DOCS/" + nfd + ".md"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没建成：%q", a.Ws.Tree.Edit.Err)
	}
	const want = "docs/" + nfc + ".md"
	if d := a.Ed().CurrentDoc(); d.Rel != want {
		t.Errorf("标签 %+q，应为 %+q", d.Rel, want)
	}
	wait("树里有新文件", func() bool { return idle(r)() && hasFile(r, want) })
	if n := len(FilesOf(r).Paths); n != 5 || FilesOf(r).Dir("DOCS") != nil {
		t.Errorf("树里多了：%+q", FilesOf(r).Paths)
	}
	if ch, ok := r.ChangeOf(want); !ok || ch.Kind != git.Untracked {
		t.Errorf("状态对不上：%+v", r.Status.Changes)
	}

	// 重命名成拆开写的
	a.Tree().StartRename(r, "u.txt", false)
	a.Ws.Tree.Edit.Name = "r" + nfd + ".txt"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没改成：%q", a.Ws.Tree.Edit.Err)
	}
	wait("树里换了名字", func() bool { return idle(r)() && hasFile(r, "r"+nfc+".txt") })
	if n := len(FilesOf(r).Paths); n != 5 {
		t.Errorf("树里多了：%+q", FilesOf(r).Paths)
	}
	a.Tree().UndoFile()
	wait("改回来", func() bool { return idle(r)() && hasFile(r, "u.txt") && !hasFile(r, "r"+nfc+".txt") })

	// 撤销新建只拿走那个文件，docs 还在
	a.Tree().UndoFile()
	wait("撤了新建", func() bool { return len(moved()) == 1 && idle(r)() && !hasFile(r, want) })
	if !hasFile(r, "docs/x.md") {
		t.Errorf("docs 也没了：%q", moved())
	}
}

func slicesHasEdit(rows []TreeRow) bool {
	for _, row := range rows {
		if row.Edit {
			return true
		}
	}
	return false
}

// ⌘N 建在哪：文件树有焦点时按选中的行，否则当前标签的文件所在目录，再不然仓库根。
func TestFileOpTarget(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	TreeOf(r).Expanded = true
	a.Ws.Tree.cache.ver++
	wait("读文件列表", func() bool { return hasFile(r, "a.txt") })
	if got, dir := a.Tree().FileOpTarget(); got != r || dir != "" {
		t.Fatalf("什么都没选：%v %q", got, dir)
	}
	os.MkdirAll(filepath.Join(r.Root, "src", "x"), 0o755)
	os.WriteFile(filepath.Join(r.Root, "src", "x", "m.go"), []byte("package x\n"), 0o644)
	a.Tree().LoadFiles(r)
	wait("重读", func() bool { return hasFile(r, "src/x/m.go") })
	a.Ed().OpenFile(r, "src/x/m.go", true)
	if _, dir := a.Tree().FileOpTarget(); dir != "src/x" {
		t.Fatalf("当前标签的目录：%q", dir)
	}
	a.Tree().Reveal(r, "src")
	a.Ws.Tree.focused = true
	if _, dir := a.Tree().FileOpTarget(); dir != "src/x" {
		t.Fatalf("树里选中的合并行 src / x（键盘按最深那段）：%q", dir)
	}
	a.W.Shared.Settings.TreeNoCompact = true
	a.Prefs().SettingsChanged()
	a.Tree().Reveal(r, "src")
	if _, dir := a.Tree().FileOpTarget(); dir != "src" {
		t.Fatalf("树里选中的目录：%q", dir)
	}
	a.Tree().Reveal(r, "README.md")
	if _, dir := a.Tree().FileOpTarget(); dir != "" {
		t.Fatalf("树里选中的顶层文件：%q", dir)
	}
	a.Ws.Tree.focused = false
	if _, dir := a.Tree().FileOpTarget(); dir != "src/x" {
		t.Fatalf("树没焦点时用当前标签：%q", dir)
	}
}

func TestRename(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "m.go"), []byte("package m\n"), 0o644)
	a.Tree().LoadFiles(r)
	d := a.Ed().OpenFile(r, "a.txt", true)
	m := a.Ed().OpenFile(r, "src/m.go", true)
	wait("读好", func() bool { return idle(r)() && hasFile(r, "src/m.go") && d.Buf != nil && m.Buf != nil })
	d.Buf.Set("没保存的\n" + d.Buf.String())
	FilesOf(r).SetOpen("src", true)

	// 文件：一开始选中扩展名之前那段；改了名，打开着的标签跟着换，没保存的改动留着
	a.Tree().StartRename(r, "a.txt", false)
	if a.Ws.Tree.Edit.Name != "a.txt" || a.Ws.Tree.Edit.Stem() != 1 {
		t.Fatalf("输入框 %q stem=%d", a.Ws.Tree.Edit.Name, a.Ws.Tree.Edit.Stem())
	}
	rows := a.Tree().TreeRows()
	if row := rows[a.Ws.Tree.Sel]; !row.Edit || row.Path != "a.txt" {
		t.Fatalf("重命名的行 %+v", row)
	}
	a.Ws.Tree.Edit.Name = "README.md"
	if a.Tree().CommitEdit() || a.Ws.Tree.Edit.Err != "已经有 README.md 了" {
		t.Fatalf("改成已有的名字：%q", a.Ws.Tree.Edit.Err)
	}
	a.Ws.Tree.Edit.Name = "sub/b.txt"
	if a.Tree().CommitEdit() || a.Ws.Tree.Edit.Err != "名字里不能有 /" {
		t.Fatalf("名字里带 /：%q", a.Ws.Tree.Edit.Err)
	}
	a.Ws.Tree.Edit.Name = "b.md"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没改成：%q", a.Ws.Tree.Edit.Err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("旧文件还在")
	}
	if d.Rel != "b.md" || d.Title != "b.md" || d.Abs != filepath.Join(root, "b.md") || !d.Modified() {
		t.Fatalf("标签没跟上：%+v modified=%v", d.Key(), d.Modified())
	}
	if err := a.Ed().WriteDoc(d, true); err != nil || !strings.HasPrefix(testutil.ReadFile(t, filepath.Join(root, "b.md")), "没保存的\n") {
		t.Fatalf("存到新路径：%v", err)
	}
	wait("树里换成新名字", func() bool { return idle(r)() && hasFile(r, "b.md") && !hasFile(r, "a.txt") })

	// 只改大小写（同一个文件）可以
	a.Tree().StartRename(r, "b.md", false)
	a.Ws.Tree.Edit.Name = "B.md"
	if !a.Tree().CommitEdit() {
		t.Fatalf("只改大小写：%q", a.Ws.Tree.Edit.Err)
	}
	// 没改名字就是取消
	a.Tree().StartRename(r, "B.md", false)
	if a.Tree().CommitEdit() || a.Ws.Tree.Edit != nil {
		t.Fatal("没改名字也做了")
	}
	// 名字前后带空格的，没改就回车也是取消：不能替用户把空格去掉
	if err := os.WriteFile(filepath.Join(root, " 空格 .txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Tree().StartRename(r, " 空格 .txt", false)
	a.Ws.Tree.Edit.Name = " 空格 .txt"
	if a.Tree().CommitEdit() || a.Ws.Tree.Edit != nil || testutil.ReadFile(t, filepath.Join(root, " 空格 .txt")) != "x\n" {
		t.Fatal("没改带空格的名字也做了")
	}
	// 硬链接的两个名字是同一个文件，系统的 rename 什么都不做：要当成已经有了，不能说改成了
	if err := os.Link(filepath.Join(root, "B.md"), filepath.Join(root, "hard.md")); err != nil {
		t.Fatal(err)
	}
	if err := a.Tree().rename(r, "B.md", "hard.md"); err == nil || err.Error() != "已经有 hard.md 了" || d.Rel != "B.md" {
		t.Fatalf("改成硬链接的另一个名字：%v，标签 %q", err, d.Rel)
	}
	if err := a.Tree().rename(r, "B.md", "b.md"); err != nil || d.Rel != "b.md" {
		t.Fatalf("有硬链接的只改大小写：%v，标签 %q", err, d.Rel)
	}
	if err := a.Tree().rename(r, "b.md", "B.md"); err != nil {
		t.Fatal(err)
	}

	// 目录：里面打开着的标签和展开状态都跟着换
	a.Tree().StartRename(r, "src", true)
	if a.Ws.Tree.Edit.Stem() != 3 {
		t.Fatalf("目录一开始全选：%d", a.Ws.Tree.Edit.Stem())
	}
	a.Ws.Tree.Edit.Name = "lib"
	if !a.Tree().CommitEdit() {
		t.Fatalf("目录没改成：%q", a.Ws.Tree.Edit.Err)
	}
	if m.Rel != "lib/m.go" || m.Abs != filepath.Join(root, "lib", "m.go") || !FilesOf(r).Open["lib"] || FilesOf(r).Open["src"] {
		t.Fatalf("目录改名后：%q open=%v", m.Rel, FilesOf(r).Open)
	}
	wait("树里换成 lib", func() bool {
		row, ok := a.Tree().TreeRowAt(a.Ws.Tree.Sel)
		return idle(r)() && hasFile(r, "lib/m.go") && ok && row.Dir && row.Path == "lib"
	})

	// 关掉以后改了名的：⇧⌘T 打开的是新名字，不是一个读不到的旧路径
	a.Ed().CloseDoc(m)
	if err := a.Tree().rename(r, "lib", "pkg"); err != nil {
		t.Fatal(err)
	}
	a.Ed().ReopenClosed()
	again := a.Ed().CurrentDoc()
	wait("重新打开", func() bool { return !again.Loading })
	if again.Rel != "pkg/m.go" || again.Buf == nil || again.Info != "" {
		t.Fatalf("⇧⌘T 打开了 %q：%q", again.Rel, again.Info)
	}
}

// 改名（这里改的是所在的目录）之后，按路径记着的都跟着：‹ 回得到它、⌃Tab 还是上一个用过的、
// 快速打开的最近打开里是新名字、被顶掉的预览标签再点开时回到看过的那一行。
func TestRenameKeepsPlace(t *testing.T) {
	root, a, r, wait, _ := undoApp(t)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "m.go"), []byte("package src\n"), 0o644)
	a.Tree().LoadFiles(r)
	wait("读文件列表", func() bool { return hasFile(r, "src/m.go") })
	for _, p := range []string{"u.txt", "src/m.go", "a.txt"} {
		d := a.Ed().OpenFile(r, p, true)
		wait("读好 "+p, func() bool { return d.Buf != nil })
	}
	m := a.Ws.Editor.Docs[1]
	seen, stale := docs.NewFile(root, "src/seen.go").Key(), docs.NewFile(root, "lib/seen.go").Key()
	a.Ws.Editor.views, a.Ws.Editor.viewOrder = map[docs.Key]viewMark{seen: {top: 7}, stale: {top: 3}}, []docs.Key{seen, stale}

	a.Tree().StartRename(r, "src", true)
	a.Ws.Tree.Edit.Name = "lib"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没改成：%q", a.Ws.Tree.Edit.Err)
	}
	wait("改好", func() bool { return idle(r)() && hasFile(r, "lib/m.go") })

	if got := a.Ed().TabsByUse(); !slices.Equal(got, []int{2, 1, 0}) {
		t.Errorf("⌃Tab 的顺序 %v，应为 a.txt、lib/m.go、u.txt", got)
	}
	var recent []string
	for _, it := range a.Palette().recentItems() {
		recent = append(recent, it.path)
	}
	if want := []string{"lib/m.go", "u.txt"}; !slices.Equal(recent, want) {
		t.Errorf("最近打开 %q，应为 %q", recent, want)
	}
	d := docs.NewFile(root, "lib/seen.go")
	if a.Ed().resumeView(d); d.Top != 7 {
		t.Errorf("没回到看过的那一行：%d", d.Top)
	}
	if len(a.Ws.Editor.views)+len(a.Ws.Editor.viewOrder) != 0 {
		t.Errorf("用过的还留着：%v %v", a.Ws.Editor.views, a.Ws.Editor.viewOrder)
	}
	if a.Ed().Back(); a.Ed().CurrentDoc() != m {
		t.Errorf("‹ 回到了 %q", a.Ed().CurrentDoc().Rel)
	}
}

// 正在输入名字时那一行没了：重命名的文件、新建的目标目录在外面删了，仓库从列表移走了。输入框跟着收起来，
// 不然界面上什么都没有，树上的 F2、⌘⌫、撤销却一直当还在输入。文件还在的，重读列表不收。
func TestEditRowGone(t *testing.T) {
	root, a, r, wait, _ := undoApp(t)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "m.go"), []byte("package src\n"), 0o644)
	reload := func() {
		a.Tree().LoadFiles(r)
		wait("读文件列表", func() bool { return idle(r)() && !FilesOf(r).Loading })
	}
	reload()

	a.Tree().StartRename(r, "u.txt", false)
	reload()
	if a.Ws.Tree.Edit == nil {
		t.Fatal("文件还在，重读列表把输入框收了")
	}
	os.Remove(filepath.Join(root, "u.txt"))
	reload()
	if a.Ws.Tree.Edit != nil || !a.Win().WantsFocus(FocusFiles) {
		t.Errorf("重命名的文件删了：%+v", a.Ws.Tree.Edit)
	}

	a.Tree().StartNew(r, "src", false)
	os.RemoveAll(filepath.Join(root, "src"))
	a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{"src"}})
	wait("监听到了", func() bool { return idle(r)() && !FilesOf(r).Loading && FilesOf(r).Dir("src") == nil })
	if a.Ws.Tree.Edit != nil {
		t.Errorf("目标目录删了：%+v", a.Ws.Tree.Edit)
	}

	a.Tree().StartRename(r, "a.txt", false)
	a.Repos().removeRepo(r)
	if a.Ws.Tree.Edit != nil {
		t.Errorf("仓库移走了：%+v", a.Ws.Tree.Edit)
	}
}

func TestTrashAsksFirst(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	trash, moved := fakeTrash(t)
	a.W.Host.Trash = trash
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "x.md"), []byte("x\n"), 0o644)
	os.WriteFile(filepath.Join(root, "docs", "y.md"), []byte("y\n"), 0o644)
	a.Tree().LoadFiles(r)
	x := a.Ed().OpenFile(r, "docs/x.md", true)
	y := a.Ed().OpenFile(r, "docs/y.md", true)
	u := a.Ed().OpenFile(r, "u.txt", true)
	wait("读好", func() bool {
		return idle(r)() && hasFile(r, "docs/x.md") && x.Buf != nil && y.Buf != nil && u.Buf != nil
	})
	y.Buf.Set("改了\n" + y.Buf.String())

	// 先问；取消就什么都不做
	a.Tree().TrashPath(r, "u.txt", false)
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "把文件“u.txt”移到废纸篓？" || a.Win().Confirming().Button != "移到废纸篓" {
		t.Fatalf("没先确认：%+v", a.Win().Confirming())
	}
	a.Win().Cancel()
	if len(moved()) != 0 {
		t.Fatal("没确认就挪了")
	}

	a.Tree().TrashPath(r, "u.txt", false)
	a.Win().Accept()
	wait("挪走 u.txt", func() bool { return idle(r)() && !hasFile(r, "u.txt") && len(moved()) == 1 })
	if got := moved(); got[0] != filepath.Join(root, "u.txt") || slices.Contains(a.Ws.Editor.Docs, u) {
		t.Fatalf("废纸篓 %v，标签还在=%v", got, slices.Contains(a.Ws.Editor.Docs, u))
	}

	// 目录：说明里提到没保存的标签；没改过的关掉，改了的留着
	a.Tree().TrashPath(r, "docs", true)
	if !strings.Contains(a.Win().Confirming().Message, "有 1 个打开的标签改了没保存") || a.Win().Confirming().Title != "把文件夹“docs”移到废纸篓？" {
		t.Fatalf("目录的确认：%+v", a.Win().Confirming())
	}
	a.Win().Accept()
	wait("挪走 docs", func() bool { return idle(r)() && !hasFile(r, "docs/x.md") && len(moved()) == 2 })
	if slices.Contains(a.Ws.Editor.Docs, x) || !slices.Contains(a.Ws.Editor.Docs, y) {
		t.Fatalf("标签：x 在=%v y 在=%v", slices.Contains(a.Ws.Editor.Docs, x), slices.Contains(a.Ws.Editor.Docs, y))
	}
	if r.Status.Untracked != 0 {
		t.Fatalf("未跟踪 %d", r.Status.Untracked)
	}

	// 挪不动：弹错误、输出栏记一条失败
	a.W.Host.Trash = func(string) error { return os.ErrPermission }
	a.Tree().TrashPath(r, "README.md", false)
	a.Win().Accept()
	wait("失败提示", func() bool { return a.Win().Alerting() != nil })
	if e := a.W.Output[len(a.W.Output)-1]; !e.Failed || e.Title != "移到废纸篓 README.md" {
		t.Fatalf("输出栏 %+v", e)
	}
}

// fileops.go：rename 拦截源父目录符号链接与 .git、保留仓库内叶子符号链接改名；trashAll 拦截父目录符号链接与 .git。
func TestRenameAndTrashPaths(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(alpha.Root, "esc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(alpha.Root, "leaf_link")); err != nil {
		t.Fatal(err)
	}

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	var trashed []string
	var mu sync.Mutex
	a.W.Host.Trash = func(p string) error {
		mu.Lock()
		trashed = append(trashed, p)
		mu.Unlock()
		return nil
	}

	// 5a. rename 源路径经过指向仓库外的父符号链接：拒绝
	if err := a.Tree().rename(r, "esc/secret.txt", "stolen.txt"); err == nil {
		t.Fatal("rename 源父符号链接越界应被拒绝")
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("仓库外文件不应被移动：%v", err)
	}

	// 5b. rename 源路径含 .GIT：拒绝
	if err := a.Tree().rename(r, ".GIT/config", "stolen_cfg"); err == nil {
		t.Fatal("rename .GIT 源路径应被拒绝")
	}

	// 5c. 仓库内的叶子符号链接本身仍允许改名，且不移动目标文件
	if err := a.Tree().rename(r, "leaf_link", "leaf_link2"); err != nil {
		t.Fatalf("仓库内叶子符号链接改名失败：%v", err)
	}
	if fi, err := os.Lstat(filepath.Join(alpha.Root, "leaf_link2")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("改名后应仍是符号链接：%v %v", fi, err)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("叶子符号链接改名不应动目标：%v", err)
	}

	// 5d. trashAll 拦截父符号链接越界与 .git
	a.Tree().trashAll([]treeItem{{r, "esc/secret.txt"}})
	wait("trashAll 拒绝越界", func() bool { return a.Win().Alerting() != nil })
	a.Win().Dismiss(a.Win().Alerting())
	a.Tree().trashAll([]treeItem{{r, ".GIT/config"}})
	wait("trashAll 拒绝 .GIT", func() bool { return a.Win().Alerting() != nil })
	a.Win().Dismiss(a.Win().Alerting())
	mu.Lock()
	nTrashed := len(trashed)
	mu.Unlock()
	if nTrashed != 0 {
		t.Fatalf("越界/.GIT 不应调用 Host.Trash：%v", trashed)
	}

	// 5e. TrashPath 确认回调在仓库已移除（r.Gone()）后不再执行
	a.Tree().TrashPath(r, "alpha.txt", false)
	fn := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Repos().removeRepo(r)
	fn()
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	nTrashed = len(trashed)
	mu.Unlock()
	if nTrashed != 0 {
		t.Fatalf("仓库已移除后 TrashPath 回调不应调用 Host.Trash：%v", trashed)
	}
}

// fileops / treedrag / localhist：符号链接逃逸拦截、.git 拦截、循环符号链接复制拦截、
// 本地历史启动清理不产生数据竞争、本地历史恢复拦截符号链接祖先。
func TestFileOpsThroughSymlinks(t *testing.T) {
	r0 := testutil.NewRepo(t, "filesec")
	r0.Write("sub/a.txt", "v1\n")
	r0.Commit("init")
	outside := t.TempDir()
	_ = os.Symlink(outside, filepath.Join(r0.Root, "esc_dir"))
	_ = os.Symlink(filepath.Join(r0.Root, ".git"), filepath.Join(r0.Root, "git_link"))

	a, _ := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	// 7a. fileops.create：拦截穿过符号链接目录写到仓库外或 .git 内
	if err := a.Tree().create(r, "esc_dir/sub/pwn.txt", false); err == nil {
		t.Fatal("create 应拒绝穿过符号链接写到仓库外")
	}
	if _, err := os.Stat(filepath.Join(outside, "sub", "pwn.txt")); err == nil {
		t.Fatal("在仓库外创建了文件！")
	}
	if err := a.Tree().create(r, "git_link/hooks/pre-commit", false); err == nil {
		t.Fatal("create 应拒绝穿过符号链接写进 .git")
	}
	if _, err := os.Stat(filepath.Join(r0.Root, ".git", "hooks", "pre-commit")); err == nil {
		t.Fatal("在 .git/hooks 内创建了文件！")
	}

	// 7b. treedrag：拒绝拖放 .git / .GIT；copyIn 经 EvalSymlinks 拦截符号链接递归自复制；copyDir 拒绝嵌套 .git
	ext := t.TempDir()
	_ = os.MkdirAll(filepath.Join(ext, ".GIT"), 0o755)
	_ = os.WriteFile(filepath.Join(ext, ".GIT", "config"), []byte("x"), 0o644)
	a.Tree().DropFiles([]string{filepath.Join(ext, ".GIT")}, r, "")
	if a.Win().Confirming() != nil || !strings.Contains(a.Ws.saying.Text, ".git") {
		t.Fatalf("DropFiles 应拒绝 .GIT：confirm=%v toast=%q", a.Win().Confirming() != nil, a.Ws.saying.Text)
	}
	// 符号链接循环：src/loop -> src，copyIn(src, src/loop/copy) 必须识别出真实路径在 src 之内并立刻拒绝
	loopBase := t.TempDir()
	srcDir := filepath.Join(loopBase, "dir")
	_ = os.MkdirAll(srcDir, 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "f.txt"), []byte("hi"), 0o644)
	linkToSrc := filepath.Join(loopBase, "alias")
	_ = os.Symlink(srcDir, linkToSrc)
	if _, err := copyIn(srcDir, filepath.Join(linkToSrc, "nested")); err == nil || !strings.Contains(err.Error(), "不能复制到它自己里面") {
		t.Fatalf("经符号链接自复制未被拦截：%v", err)
	}
	// 嵌套 .git 的目录不允许复制
	// （先看完再动手：排在 .git 前面的 .DS_Store、.editorconfig 也不能先被复制过去、留下半个目录）
	nestedGit := filepath.Join(ext, "withgit")
	_ = os.MkdirAll(filepath.Join(nestedGit, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(nestedGit, ".editorconfig"), []byte("root = true\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(nestedGit, "a", "sub", ".git"), 0o755) // 深一层的子模块也算
	if _, err := copyIn(nestedGit, filepath.Join(r0.Root, "withgit")); err == nil || !strings.Contains(err.Error(), ".git") {
		t.Fatalf("包含 .git 的目录复制未被拦截：%v", err)
	}
	if _, err := os.Lstat(filepath.Join(r0.Root, "withgit")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("拦下的复制不该留下半个目录：%v", err)
	}
	_ = os.RemoveAll(filepath.Join(nestedGit, ".git"))
	if _, err := copyIn(nestedGit, filepath.Join(r0.Root, "withgit")); err == nil || !strings.Contains(err.Error(), "a/sub/.git") {
		t.Fatalf("深层 .git 应在动手前拦下并报出路径：%v", err)
	}
	if _, err := os.Lstat(filepath.Join(r0.Root, "withgit")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("深层 .git 拦下后不该留下半个目录：%v", err)
	}

	// 7c. localhist：RestoreLocal / RestoreDeleted 拒绝经被替换为符号链接的祖先目录写到仓库外
	s := a.Hist().LocalHist()
	targetAbs := filepath.Join(r0.Root, "sub", "a.txt")
	if _, _, err := s.Record(targetAbs, []byte("saved\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	e, _ := s.Load(targetAbs).Latest()
	_ = os.RemoveAll(filepath.Join(r0.Root, "sub"))
	_ = os.Symlink(outside, filepath.Join(r0.Root, "sub"))

	a.Hist().RestoreLocal(targetAbs, e)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "恢复失败" {
		t.Fatalf("RestoreLocal 应拒绝符号链接祖先：%v %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); err == nil {
		t.Fatal("RestoreLocal 穿过了符号链接写到仓库外！")
	}

	a.Hist().RestoreDeleted(targetAbs)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "恢复失败" {
		t.Fatalf("RestoreDeleted 应拒绝符号链接祖先：%v %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); err == nil {
		t.Fatal("RestoreDeleted 穿过了符号链接写到仓库外！")
	}

	// 7d. startLocalHistory：短 PruneDelay 下立刻 Close 不产生数据竞争或误操作已关闭窗口
	origDelay := PruneDelay
	PruneDelay = 15 * time.Millisecond
	t.Cleanup(func() { PruneDelay = origDelay })
	a2, _ := newTestAppIn(t, testutil.Workspace(t, r0.Root), t.TempDir())
	a2.Hist().startLocalHistory()
	a2.Close()
	time.Sleep(40 * time.Millisecond)

	// 7e. URL scheme parser edge case sanity
	if got := credScheme("Username for 'HTTPS://user@host.test': "); got != "https" {
		t.Fatalf("credScheme = %q", got)
	}
	if _, err := url.Parse("https://example.com"); err != nil {
		t.Fatal(err)
	}
}
