package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// compareLoaded 是比较标签读完了（DiffModel 或一句说明）。
func compareLoaded(d *docs.Doc) func() bool {
	return func() bool { return !d.Loading && (d.DiffModel != nil || d.Info != "") }
}

// TestCompareFiles：选一个再和另一个比较开成只读的 Compare 标签（标题、左边的仓库、改动处数），同样两边再开切到同一个；
// 同名的带上一级目录；仓库外的文件也能比；二进制、目录只给一句说明；磁盘上改了跟着重读；没有"下一个文件"、
// 关了不进 ⇧⌘T、不记进会话；"在编辑器中打开"开左边的文件。
func TestCompareFiles(t *testing.T) {
	r0 := testutil.NewRepo(t, "cmp")
	r0.Write("a.go", "package a\n\nfunc A() int { return 1 }\n")
	r0.Write("b.go", "package a\n\nfunc A() int { return 2 }\n\nfunc B() {}\n")
	r0.Write("one/x.go", "package one\n")
	r0.Write("two/x.go", "package two\n")
	r0.Write("bin.dat", "a\x00b")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]

	a.Tree().SelectForCompare(r, "a.go")
	if a.Tree().CanCompareWithSel(r, "a.go") || !a.Tree().CanCompareWithSel(r, "b.go") || a.Tree().CompareSelName() != "a.go" {
		t.Fatalf("选了 a.go：和自己 %v、和 b.go %v、名字 %q", a.Tree().CanCompareWithSel(r, "a.go"), a.Tree().CanCompareWithSel(r, "b.go"), a.Tree().CompareSelName())
	}
	d := a.Tree().CompareWithSel(r, "b.go")
	if a.Ws.Tree.CompareSel != "" {
		t.Error("比较完已选的应该清掉")
	}
	if d == nil || d.Kind != docs.Compare || d.Title != "a.go ↔ b.go" || d.Root != r.Root || d.Rel != "a.go" || !d.Pinned {
		t.Fatalf("比较标签 %+v", d)
	}
	wait("读两边", compareLoaded(d))
	if d.DiffModel == nil {
		t.Fatalf("没读出 diff：%q", d.Info)
	}
	if added, deleted := d.DiffModel.Stats(); added != 3 || deleted != 1 {
		t.Errorf("+%d −%d，想要 +3 −1", added, deleted)
	}
	if _, n, _ := HunkPos(d); n == 0 || !onDiffTab(a) || a.Ops().StepFile(1) {
		t.Errorf("比较标签：%d 处改动、onDiffTab %v、StepFile 不该动", n, onDiffTab(a))
	}
	if again := a.Tree().CompareFiles(filepath.Join(r.Root, "a.go"), filepath.Join(r.Root, "b.go")); again != d || len(a.Ws.Editor.Docs) != 1 {
		t.Errorf("同样两边应该切到开着的那个：%p / %p，%d 个标签", again, d, len(a.Ws.Editor.Docs))
	}
	if _, ok := sessionTab(d); ok {
		t.Error("比较标签不该记进会话")
	}

	// 磁盘上改了右边：syncDocs 重读
	r0.Write("b.go", "package a\n\nfunc A() int { return 1 }\n")
	a.Ed().syncDocs(r, true)
	wait("重读", func() bool {
		if d.DiffModel == nil {
			return false
		}
		added, deleted := d.DiffModel.Stats()
		return added == 0 && deleted == 0
	})

	same := a.Tree().CompareFiles(filepath.Join(r.Root, "one/x.go"), filepath.Join(r.Root, "two/x.go"))
	if same.Title != "one/x.go ↔ two/x.go" {
		t.Errorf("同名的标题 %q", same.Title)
	}
	out := filepath.Join(t.TempDir(), "outside.go")
	os.WriteFile(out, []byte("package a\n"), 0o644)
	ext := a.Tree().CompareFiles(out, filepath.Join(r.Root, "a.go"))
	wait("仓库外的", compareLoaded(ext))
	if ext.Root != "" || ext.DiffModel == nil || !compareTouches(ext, r) {
		t.Errorf("仓库外的左边：Root %q、DiffModel %v", ext.Root, ext.DiffModel != nil)
	}
	bin := a.Tree().CompareFiles(filepath.Join(r.Root, "a.go"), filepath.Join(r.Root, "bin.dat"))
	wait("二进制", compareLoaded(bin))
	if bin.Info != "二进制文件，不显示 diff" {
		t.Errorf("二进制：%q", bin.Info)
	}
	dir := a.Tree().CompareFiles(filepath.Join(r.Root, "a.go"), filepath.Join(r.Root, "one"))
	wait("目录", compareLoaded(dir))
	if !strings.Contains(dir.Info, "是目录") {
		t.Errorf("目录：%q", dir.Info)
	}

	n := len(a.Ws.Editor.closed)
	a.Ed().RemoveDoc(dir)
	if len(a.Ws.Editor.closed) != n {
		t.Error("关掉的比较标签不该进 ⇧⌘T")
	}
	a.Ed().SelectDoc(slices.Index(a.Ws.Editor.Docs, d))
	if f := a.Tree().CompareLeft(d); f == nil || f.Kind != docs.File || f.Rel != "a.go" {
		t.Errorf("在编辑器中打开左边：%+v", f)
	}
	a.Ed().SelectDoc(slices.Index(a.Ws.Editor.Docs, ext))
	if f := a.Tree().CompareLeft(ext); f == nil || f.Abs != out {
		t.Errorf("仓库外的左边：%+v", f)
	}
}

// 比较着的文件在应用里改了名（或所在的目录改了名）：标签跟到新路径，两边照样读得出，‹ 也回得去；
// 选了等着比较的那个也跟着。
func TestCompareFollowsRename(t *testing.T) {
	root, a, r, wait, _ := undoApp(t)
	os.MkdirAll(filepath.Join(root, "one"), 0o755)
	os.WriteFile(filepath.Join(root, "one", "x.txt"), []byte("x\n"), 0o644)
	a.Tree().LoadFiles(r)
	wait("读文件列表", func() bool { return hasFile(r, "one/x.txt") })
	d := a.Tree().CompareFiles(filepath.Join(root, "one", "x.txt"), filepath.Join(root, "u.txt"))
	wait("读两边", compareLoaded(d))
	other := a.Ed().OpenFile(r, "a.txt", true)
	a.Tree().SelectForCompare(r, "u.txt")
	for _, mv := range [][2]string{{"u.txt", "v.txt"}, {"one", "two"}} {
		a.Tree().StartRename(r, mv[0], mv[0] == "one")
		a.Ws.Tree.Edit.Name = mv[1]
		if !a.Tree().CommitEdit() {
			t.Fatalf("%s 没改成：%q", mv[0], a.Ws.Tree.Edit.Err)
		}
		wait("改好", func() bool { return idle(r)() && !FilesOf(r).Loading && !d.Loading })
	}
	if d.Title != "x.txt ↔ v.txt" || d.Rel != "two/x.txt" || CompareRight(d) != filepath.Join(root, "v.txt") {
		t.Errorf("标签 %q，左 %q，右 %q", d.Title, d.Rel, CompareRight(d))
	}
	a.Ed().syncDocs(r, true)
	wait("重读", compareLoaded(d))
	if d.Info != "" || d.DiffModel == nil {
		t.Errorf("读不出了：%q", d.Info)
	}
	if a.Ed().CurrentDoc() != other {
		t.Fatalf("当前标签 %q", a.Ed().CurrentDoc().Title)
	}
	if a.Ed().Back(); a.Ed().CurrentDoc() != d {
		t.Errorf("‹ 没回到比较标签：%q", a.Ed().CurrentDoc().Title)
	}
	if n := a.Tree().CompareSelName(); n != "v.txt" || a.Tree().CanCompareWithSel(r, "v.txt") {
		t.Errorf("已选的是 %q", n)
	}
}

// TestCompareClipboard：剪贴板空着只提示；和剪贴板比的标题是“a.go ↔ 剪贴板”，同一个文件再比换成新的文字；
// 命令"比较当前文件与已选项目"只在选过别的文件、当前是文件标签时能用，已选的在左。
func TestCompareClipboard(t *testing.T) {
	r0 := testutil.NewRepo(t, "clip")
	r0.Write("a.go", "one\ntwo\n")
	r0.Write("b.go", "uno\n")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	clip := ""
	a.W.Proc.ReadClipboard = func() string { return clip }

	if d := a.Tree().CompareClipboard(r, "a.go"); d != nil || a.Ws.saying.Text != "剪贴板是空的" || len(a.Ws.Editor.Docs) != 0 {
		t.Fatalf("剪贴板空着：%v、%q", d, a.Ws.saying.Text)
	}
	clip = "one\nthree\n"
	d := a.Tree().CompareClipboard(r, "a.go")
	if d == nil || d.Title != "a.go ↔ 剪贴板" || d.Compare.Right != "" {
		t.Fatalf("和剪贴板比 %+v", d)
	}
	wait("读", compareLoaded(d))
	if d.DiffModel == nil || d.DiffModel.New.String() != clip {
		t.Fatalf("右边应是剪贴板：%v %q", d.DiffModel != nil, d.Info)
	}
	clip = "one\ntwo\n"
	if again := a.Tree().CompareClipboard(r, "a.go"); again != d || len(a.Ws.Editor.Docs) != 1 {
		t.Fatalf("同一个文件再和剪贴板比应是同一个标签")
	}
	wait("换成新的剪贴板", func() bool { return d.DiffModel != nil && d.DiffModel.New.String() == clip })

	f := a.Ed().OpenFile(r, "a.go", true)
	wait("读 a.go", func() bool { return f.Buf != nil })
	if a.Tree().CanCompareCurrent() || a.CanRun(Find("diff.compareWithSel")) {
		t.Error("没选过不该能比较当前文件")
	}
	a.Tree().SelectForCompare(r, "a.go")
	if a.Tree().CanCompareCurrent() {
		t.Error("选的就是当前文件，不该能比")
	}
	a.Tree().SelectForCompare(r, "b.go")
	a.Exec("diff.compareWithSel")
	cd := a.Ed().CurrentDoc()
	if cd.Kind != docs.Compare || cd.Title != "b.go ↔ a.go" || a.Ws.Tree.CompareSel != "" {
		t.Fatalf("比较当前文件与已选项目：%q、已选 %v", cd.Title, a.Ws.Tree.CompareSel)
	}
}
