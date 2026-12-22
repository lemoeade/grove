package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// 撤销文件操作都在临时仓库上测；废纸篓换成 fakeTrash。

// undoApp 是读好文件列表的临时仓库，废纸篓换成测试自己的目录。
func undoApp(t *testing.T) (string, *App, *Repo, func(string, func() bool), func() []string) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	trash, moved := fakeTrash(t)
	a.W.Host.Trash = trash
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return idle(r)() && hasFile(r, "a.txt") })
	return root, a, r, wait, moved
}

func TestUndoRename(t *testing.T) {
	root, a, r, wait, _ := undoApp(t)
	u := a.Ed().OpenFile(r, "u.txt", true)
	wait("读好", func() bool { return u.Buf != nil })
	if a.Tree().CanUndoFile() || Find("tree.undo").Enabled(a) {
		t.Fatal("还没操作就能撤销")
	}

	a.Tree().StartRename(r, "u.txt", false)
	a.Ws.Tree.Edit.Name = "v.txt"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没改成：%q", a.Ws.Tree.Edit.Err)
	}
	if a.Tree().FileUndoLabel() != "重命名 u.txt → v.txt" || !Find("tree.undo").Enabled(a) {
		t.Fatalf("没记下：%q", a.Tree().FileUndoLabel())
	}
	// 输入名字时 ⌘Z 归输入框
	a.Tree().StartNew(r, "", false)
	if a.Tree().CanUndoFile() {
		t.Fatal("输入名字时也能撤销")
	}
	a.Tree().CancelEdit()

	a.Tree().UndoFile()
	if !testutil.Exists(filepath.Join(root, "u.txt")) || testutil.Exists(filepath.Join(root, "v.txt")) {
		t.Fatal("没改回去")
	}
	if u.Rel != "u.txt" || a.Ws.saying.Text != "已撤销：重命名 u.txt → v.txt" || len(a.Ws.Tree.Undo) != 0 {
		t.Fatalf("标签 %q，toast %q，栈 %d", u.Rel, a.Ws.saying.Text, len(a.Ws.Tree.Undo))
	}
	if e := a.W.Output[len(a.W.Output)-1]; e.Title != "重命名 v.txt → u.txt" || e.Failed {
		t.Errorf("输出栏：%+v", e)
	}
	wait("树里换回来", func() bool { return idle(r)() && hasFile(r, "u.txt") && !hasFile(r, "v.txt") })

	// 封顶 20 条，丢最老的；移除仓库时那个仓库的条目丢掉
	for i := range 25 {
		a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"x"}, Label: string(rune('a' + i))})
	}
	if len(a.Ws.Tree.Undo) != undoCap || a.Ws.Tree.Undo[0].Label != "f" || a.Tree().FileUndoLabel() != "y" {
		t.Fatalf("封顶：%d %q", len(a.Ws.Tree.Undo), a.Ws.Tree.Undo[0].Label)
	}
	a.Repos().removeRepo(r)
	if len(a.Ws.Tree.Undo) != 0 {
		t.Fatalf("移除仓库后还有 %d 条", len(a.Ws.Tree.Undo))
	}
}

func TestUndoMove(t *testing.T) {
	root, a, r, wait, _ := undoApp(t)
	os.MkdirAll(filepath.Join(root, "dst"), 0o755)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "m.go"), []byte("package m\n"), 0o644)
	a.Tree().LoadFiles(r)
	m := a.Ed().OpenFile(r, "src/m.go", true)
	wait("读好", func() bool { return idle(r)() && hasFile(r, "src/m.go") && m.Buf != nil })

	a.Tree().MoveTree(TreeDrag{Repo: r, Paths: []string{"u.txt", "src", "README.md"}}, r, "dst")
	a.Win().Accept()
	a.Win().Cancel()
	if !testutil.Exists(filepath.Join(root, "dst", "src", "m.go")) || m.Rel != "dst/src/m.go" {
		t.Fatal("没移过去")
	}
	if a.Tree().FileUndoLabel() != "移动 3 项 → dst" {
		t.Fatalf("撤销说明：%q", a.Tree().FileUndoLabel())
	}

	// 命令面板里的灰字写要撤的是什么
	a.Palette().OpenPalette(">撤销上次文件")
	a.Palette().UpdatePalette()
	if it := a.Ws.Palette.Items; len(it) == 0 || it[0].Detail != "文件 · 移动 3 项 → dst" || it[0].Off {
		t.Fatalf("命令面板：%+v", it)
	}
	a.Palette().ClosePalette()

	a.Tree().UndoFile()
	for _, p := range []string{"u.txt", "src/m.go", "README.md"} {
		if !testutil.Exists(filepath.Join(root, p)) {
			t.Errorf("%s 没回来", p)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(root, "dst")); len(ents) != 0 || m.Rel != "src/m.go" {
		t.Fatalf("dst 里还有 %d 项，标签 %q", len(ents), m.Rel)
	}
	if a.Ws.saying.Text != "已撤销：移动 3 项 → dst" {
		t.Errorf("toast %q", a.Ws.saying.Text)
	}

	// 一项的写名字；只拖了一个干净文件也记
	a.Tree().MoveTree(TreeDrag{Repo: r, Paths: []string{"u.txt"}}, r, "dst")
	if a.Tree().FileUndoLabel() != "移动 u.txt → dst" {
		t.Fatalf("一项：%q", a.Tree().FileUndoLabel())
	}
	a.Tree().UndoFile()
	if !testutil.Exists(filepath.Join(root, "u.txt")) {
		t.Fatal("一项没回来")
	}
	wait("树里", func() bool { return idle(r)() && hasFile(r, "u.txt") && hasFile(r, "src/m.go") })
}

func TestUndoCreateEmpty(t *testing.T) {
	root, a, r, wait, moved := undoApp(t)

	// 带子目录新建：撤销时缺的上级目录一起拿走，不问
	a.Tree().StartNew(r, "", false)
	a.Ws.Tree.Edit.Name = "notes/deep/todo.md"
	if !a.Tree().CommitEdit() {
		t.Fatalf("没建成：%q", a.Ws.Tree.Edit.Err)
	}
	if a.Tree().FileUndoLabel() != "新建文件 notes/deep/todo.md" || !slices.Equal(a.Ws.Tree.Undo[0].To, []string{"notes"}) {
		t.Fatalf("记的：%+v", a.Ws.Tree.Undo)
	}
	// 新建文件夹
	a.Tree().StartNew(r, "", true)
	a.Ws.Tree.Edit.Name = "empty"
	if !a.Tree().CommitEdit() {
		t.Fatalf("文件夹没建成：%q", a.Ws.Tree.Edit.Err)
	}

	a.Tree().UndoFile()
	if a.Win().Confirming() != nil {
		t.Fatalf("空目录也问了：%+v", a.Win().Confirming())
	}
	wait("empty 进废纸篓", func() bool { return len(moved()) == 1 })
	if got := moved(); got[0] != filepath.Join(root, "empty") || a.Ws.saying.Text != "已撤销：新建文件夹 empty" {
		t.Fatalf("废纸篓 %v，toast %q", got, a.Ws.saying.Text)
	}

	a.Tree().UndoFile()
	if a.Win().Confirming() != nil {
		t.Fatalf("空文件也问了：%+v", a.Win().Confirming())
	}
	wait("notes 进废纸篓", func() bool { return len(moved()) == 2 && !testutil.Exists(filepath.Join(root, "notes")) })
	wait("树里没了", func() bool { return idle(r)() && !hasFile(r, "notes/deep/todo.md") })
	if slices.ContainsFunc(a.Ws.Editor.Docs, func(d *docs.Doc) bool { return d.Rel == "notes/deep/todo.md" }) {
		t.Error("没改过的标签还开着")
	}
}

func TestUndoCreateDirty(t *testing.T) {
	root, a, r, wait, moved := undoApp(t)

	// 复制进来的本来就不空：先问，取消就什么都不动、条目留着
	out := t.TempDir()
	os.WriteFile(filepath.Join(out, "z.txt"), []byte("z\n"), 0o644)
	os.WriteFile(filepath.Join(out, "y.txt"), nil, 0o644)
	a.Tree().DropFiles([]string{filepath.Join(out, "z.txt"), filepath.Join(out, "y.txt")}, r, "")
	a.Win().Accept()
	a.Win().Cancel()
	wait("复制好", func() bool { return idle(r)() && hasFile(r, "z.txt") && len(a.Ws.Tree.Undo) == 1 })
	if a.Tree().FileUndoLabel() != "复制 2 项 → 仓库根目录" {
		t.Fatalf("撤销说明：%q", a.Tree().FileUndoLabel())
	}
	a.Tree().UndoFile()
	if a.Win().Confirming() == nil || a.Win().Confirming().Title != "撤销“复制 2 项 → 仓库根目录”？" || a.Win().Confirming().Button != "移到废纸篓" ||
		a.Win().Confirming().Message != "撤销新建会把 z.txt、y.txt 移到废纸篓（可以在废纸篓找回）" {
		t.Fatalf("没先问：%+v", a.Win().Confirming())
	}
	a.Win().Cancel()
	if len(a.Ws.Tree.Undo) != 1 || len(moved()) != 0 {
		t.Fatal("取消了还是动了")
	}
	a.Tree().UndoFile()
	a.Win().Accept()
	a.Win().Cancel()
	wait("进废纸篓", func() bool { return len(moved()) == 2 })
	if testutil.Exists(filepath.Join(root, "z.txt")) || testutil.Exists(filepath.Join(root, "y.txt")) || len(a.Ws.Tree.Undo) != 0 {
		t.Fatal("没拿走")
	}

	// 新建后在编辑器里写了没保存：也问（磁盘上是空的，但标签里有字）
	a.Tree().StartNew(r, "", false)
	a.Ws.Tree.Edit.Name = "w.md"
	a.Tree().CommitEdit()
	w := a.Ed().OpenFile(r, "w.md", true)
	wait("读好", func() bool { return w.Buf != nil })
	w.Buf.Set("写了\n")
	a.Tree().UndoFile()
	if a.Win().Confirming() == nil || !strings.Contains(a.Win().Confirming().Message, "w.md") {
		t.Fatalf("写了没保存的没问：%+v", a.Win().Confirming())
	}
}

func TestUndoStale(t *testing.T) {
	root, a, r, wait, moved := undoApp(t)

	// 重命名之后又有了原来的名字：不撤，说一声，条目丢掉
	a.Tree().StartRename(r, "u.txt", false)
	a.Ws.Tree.Edit.Name = "v.txt"
	a.Tree().CommitEdit()
	os.WriteFile(filepath.Join(root, "u.txt"), []byte("新的\n"), 0o644)
	a.Tree().UndoFile()
	if a.Ws.saying.Text != "u.txt 已经变了，不能撤销" || len(a.Ws.Tree.Undo) != 0 || !testutil.Exists(filepath.Join(root, "v.txt")) {
		t.Fatalf("toast %q，栈 %d", a.Ws.saying.Text, len(a.Ws.Tree.Undo))
	}

	// 新建的已经不在了
	a.Tree().StartNew(r, "", false)
	a.Ws.Tree.Edit.Name = "gone.txt"
	a.Tree().CommitEdit()
	os.Remove(filepath.Join(root, "gone.txt"))
	a.Tree().UndoFile()
	if a.Ws.saying.Text != "gone.txt 已经变了，不能撤销" || len(a.Ws.Tree.Undo) != 0 || a.Win().Confirming() != nil || len(moved()) != 0 {
		t.Fatalf("toast %q，栈 %d", a.Ws.saying.Text, len(a.Ws.Tree.Undo))
	}
	wait("树里", func() bool { return idle(r)() && hasFile(r, "v.txt") })
}

// fileundo.go：UndoFile 确认期间 Undo 栈被清空或栈顶换了另一条操作时，回调不 panic 也不误删/误弹。
func TestUndoFileStackChangedWhileAsking(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("nonempty.txt", "hello\n")
	alpha.Write("second.txt", "world\n")

	a, _ := newTestApp(t, ws)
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

	// 7a. 确认期间栈被清空：回调不得 panic，也不调用 Trash
	a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"nonempty.txt"}, Label: "新建 nonempty.txt"})
	a.Tree().UndoFile()
	if a.Win().Confirming() == nil {
		t.Fatal("非空文件撤销应弹确认框")
	}
	fn1 := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Tree().dropRepo(r) // 栈已空
	fn1()                // 不得 panic

	// 7b. 确认期间栈顶压入了另一条操作：旧回调不得弹出新条目
	a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"nonempty.txt"}, Label: "第一条"})
	a.Tree().UndoFile()
	fn2 := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"second.txt"}, Label: "第二条"})
	fn2()
	if len(a.Ws.Tree.Undo) != 2 || a.Ws.Tree.Undo[1].Label != "第二条" {
		t.Fatalf("旧撤销回调误弹了栈顶：%+v", a.Ws.Tree.Undo)
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	n := len(trashed)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("失效回调不应触发废纸篓：%v", trashed)
	}
}
