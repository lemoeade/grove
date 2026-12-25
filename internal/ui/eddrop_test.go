package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// inEditor 是 d 的编辑器里第 line 行（从 0 数）第 off 个字节前面那一点，窗口坐标。
func inEditor(t *testing.T, d *docs.Doc, line, off int) wui.Point {
	t.Helper()
	g := edViewOf(d).ed
	at, ok := g.CharBox(line, off)
	if !ok {
		t.Fatalf("%s 的 %d:%d 没画着", uitest.Rel(d), line, off)
	}
	b := g.Bounds()
	return wui.Point{X: b.X + at.X + 1, Y: b.Y + at.Y + at.H/2}
}

// 选中的字拖到旁边那组的编辑器里是复制，两边都对；键盘跟过去，在那边撤销一次就没了。
func TestDragTextBetweenGroups(t *testing.T) {
	repo := testutil.NewRepo(t, "drag")
	repo.Write("left.txt", "one two\n")
	repo.Write("right.txt", "three\nfour\n")
	repo.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	r := uitest.Repos(a)[0]
	left := a.Ed().OpenFile(r, "left.txt", true)
	right := a.Ed().OpenFileSide(r, "right.txt")
	shown := func(d *docs.Doc) bool {
		return uitest.Ready(d) && d.UsingEd() && edViewOf(d).ed.Bounds().H > 0
	}
	wait("两边都画好", func() bool { tt.Frame(); return shown(left) && shown(right) })

	uitest.Select(left, 0, 3)
	tt.Frame()
	from, to := inEditor(t, left, 0, 1), inEditor(t, right, 1, 2)
	tt.Press(from.X, from.Y)
	tt.Move(from.X+10, from.Y)
	tt.Move(to.X, to.Y)
	tt.Release(to.X, to.Y)
	tt.Frame()
	if l, r := uitest.Text(left), uitest.Text(right); l != "one two\n" || r != "three\nfooneur\n" {
		t.Fatalf("拖过去：左 %q 右 %q", l, r)
	}
	wait("键盘跟过去", func() bool { tt.Frame(); return edViewOf(right).ed.Focused() && a.Ed().CurrentDoc() == right })
	if got := uitest.Selected(right); got != "one" {
		t.Errorf("放下的字该选着：%q", got)
	}
	tt.Command("undo")
	tt.Frame()
	if got := uitest.Text(right); got != "three\nfour\n" {
		t.Errorf("撤销一次：%q", got)
	}
}

// 别的应用拖来的文字落在松手的地方，不是光标那里；拖在上面时那里画着光标，走了就没有。问不到指针在哪时插在光标处。
func TestDropTextWhereReleased(t *testing.T) {
	a, tt, d, _, _ := openGedFile(t)
	uitest.Select(d, 0, 0)
	tt.Frame()
	at := inEditor(t, d, 7, 0)
	uitest.SetPointer(a, at, true)
	data := transfer.TextData("// 拖来的")

	pixel := func() any { return tt.Image().RGBAAt(int(at.X)-1, int(at.Y)) }
	before := pixel()
	if !tt.DragData(at, data, transfer.Copy) {
		t.Fatal("编辑器不接文字")
	}
	tt.Advance(3 * dropPoll)
	if pixel() == before {
		t.Error("拖在上面时没画要放在哪")
	}
	tt.DragDataOut()
	tt.Advance(3 * dropPoll)
	if pixel() != before {
		t.Error("拖走了还画着")
	}

	if op := tt.DropData(at, data, transfer.Copy); op != transfer.Copy {
		t.Fatalf("没接住：%v", op)
	}
	tt.Frame()
	if got := uitest.Line(d, 7); got != "}// 拖来的" && got != "// 拖来的}" {
		t.Fatalf("第 8 行是 %q，全文 %q", got, uitest.Text(d))
	}
	tt.Command("undo")
	tt.Frame()
	if got := uitest.Text(d); got != gedFileSrc {
		t.Fatalf("撤销一次：%q", got)
	}

	uitest.SetPointer(a, wui.Point{}, false)
	uitest.Select(d, 0, 0)
	tt.Frame()
	tt.DropData(at, data, transfer.Copy)
	tt.Frame()
	if got := uitest.Line(d, 0); got != "// 拖来的package demo" {
		t.Errorf("问不到指针在哪：%q", got)
	}
}

// 同一个文件开在两组里：从一份拖到另一份是挪过去，两份都跟着变，撤销一次两边都回来。
func TestDragTextBetweenCopies(t *testing.T) {
	a, tt, d, _, wait := openGedFile(t)
	a.Exec("view.openInOtherGroup")
	other := a.Ed().CurrentDoc()
	if other == d {
		t.Fatal("没开出另一份")
	}
	wait("两份都画好", func() bool {
		tt.Frame()
		return other.UsingEd() && edViewOf(other).ed.Bounds().H > 0 && edViewOf(d).ed.Bounds().H > 0
	})
	at := strings.Index(gedFileSrc, "foobar")
	uitest.Select(d, at, at+len("foobar"))
	tt.Frame()
	from, to := inEditor(t, d, 2, len("func fo")), inEditor(t, other, 0, 0)
	tt.Press(from.X, from.Y)
	tt.Move(from.X+10, from.Y)
	tt.Move(to.X, to.Y)
	tt.Release(to.X, to.Y)
	tt.Frame()
	want := "foobar" + strings.Replace(gedFileSrc, "foobar", "", 1)
	if got := uitest.Text(d); got != want {
		t.Fatalf("挪过去：%q", got)
	}
	for _, v := range []*docs.Doc{d, other} {
		g := edViewOf(v).ed
		g.Select(1, 0, 0, 0, len("foobarpackage demo"))
		if got := g.Selected(); got != "foobarpackage demo" {
			t.Errorf("一份没跟着变：%q", got)
		}
	}
	tt.Command("undo")
	tt.Frame()
	if got := uitest.Text(d); got != gedFileSrc {
		t.Errorf("撤销一次：%q", got)
	}
}

// 没选字时 ⌘C 拿的是整行，粘在另一个标签里放在当前行上面；从别的应用来的同样的字插在光标处。
func TestCopyLineToAnotherTab(t *testing.T) {
	a, tt, d, file, wait := openGedFile(t)
	uitest.Select(d, 3, 3)
	tt.Frame()
	tt.Command("copy")
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "note.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	note := a.Ed().OpenFile(uitest.Repos(a)[0], "note.txt", true)
	a.Win().RequestFocus(app.FocusEditor)
	wait("note.txt", func() bool {
		tt.Frame()
		return uitest.Ready(note) && note.UsingEd() && edViewOf(note).ed.Focused()
	})
	uitest.Select(note, 5, 5)
	tt.Frame()
	tt.Command("paste")
	tt.Frame()
	if got := uitest.Text(note); got != "one\npackage demo\ntwo\n" {
		t.Errorf("整行该放在当前行上面：%q", got)
	}
	tt.Command("undo")
	app.System.CopyText("package demo") // 别的应用复制的
	uitest.Select(note, 5, 5)
	tt.Frame()
	tt.Command("paste")
	tt.Frame()
	if got := uitest.Text(note); got != "one\ntpackage demowo\n" {
		t.Errorf("别处来的插在光标处：%q", got)
	}
}

// 设置里的三个开关（回车接着写、补结束标签、粘贴对齐缩进）改了当场就管用。
func TestTypingSwitches(t *testing.T) {
	keep := app.System.ReadClipboard
	app.System.ReadClipboard = func() string { return "a()\nb()\n" }
	t.Cleanup(func() { app.System.ReadClipboard = keep })
	repo := testutil.NewRepo(t, "typing")
	repo.Write("a.go", "package a\n\n// note\nfunc f() {\n\tif x {\n\t\t\n\t}\n}\n")
	repo.Write("a.html", "<p\n")
	repo.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	open := func(rel string) *docs.Doc {
		t.Helper()
		d := a.Ed().OpenFile(uitest.Repos(a)[0], rel, true)
		a.Win().RequestFocus(app.FocusEditor)
		wait(rel, func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() && edViewOf(d).ed.Focused() })
		return d
	}
	for _, c := range []struct {
		key, file, after string // 开关；光标在 file 里 after 后面
		do               func()
		on, off          string // 开着、关着时变成什么（只看有没有这一段）
	}{
		{"noContinueLines", "a.go", "// note", func() { tt.Key(0, wui.KeyEnter) }, "// note\n// \n", "// note\n\nfunc"},
		{"noCloseTags", "a.html", "<p", func() { tt.Type(">") }, "<p></p>\n", "<p>\n"},
		{"noPasteIndent", "a.go", "if x {\n\t\t", func() { tt.Command("paste") }, "\t\ta()\n\t\tb()\n", "\t\ta()\nb()\n"},
	} {
		d := open(c.file)
		was := uitest.Text(d)
		for _, off := range []bool{false, true} {
			workspace.Toggle(c.key).Set(uitest.Settings(a), !off) // 开关说的是“开着”
			at := strings.Index(was, c.after) + len(c.after)
			uitest.Select(d, at, at)
			tt.Frame()
			c.do()
			tt.Frame()
			want := c.on
			if off {
				want = c.off
			}
			if got := uitest.Text(d); !strings.Contains(got, want) {
				t.Errorf("%s 关着 %v：%q 里没有 %q", c.key, off, got, want)
			}
			for k := 0; k < 5 && uitest.Text(d) != was; k++ {
				tt.Command("undo")
				tt.Frame()
			}
			if got := uitest.Text(d); got != was {
				t.Fatalf("%s：撤销不回去：%q", c.key, got)
			}
		}
	}
}
