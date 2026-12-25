package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 回到上次改动的地方：只认光标所在的改动，跟着别处的改动挪，标签关了再打开，‹ 退得回来。
func TestGoToLastEdit(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.WriteFile(filepath.Join(root, "long.txt"), []byte("一\n二\n三\n四\n五\n六\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Current()
	open := func(rel string) *docs.Doc {
		t.Helper()
		d := a.Ed().OpenFile(r, rel, true)
		wait("读完 "+rel, func() bool { return !d.Loading })
		a.BeginFrame()
		return d
	}
	at := func(d *docs.Doc, line, col int) {
		t.Helper()
		if cur := a.Ed().CurrentDoc(); cur != d || d.CaretPos() != (text.Pos{Line: line, Col: col}) {
			t.Fatalf("要在 %s 的 %d:%d，在 %v 的 %v", d.Rel, line, col, cur.Rel, d.CaretPos())
		}
	}
	cmd := Find("nav.lastEdit")
	long := open("long.txt")
	if cmd.Enabled(a) {
		t.Fatal("还没改过，不该能按")
	}

	// 改了第四行，去别处看，再回来
	long.GoTo(text.Pos{Line: 3, Col: len("四")})
	long.Insert("改")
	a.BeginFrame()
	long.GoTo(text.Pos{})
	a.BeginFrame()
	readme := open("README.md")
	a.Exec("nav.lastEdit")
	at(long, 3, len("四改"))
	a.Exec("nav.back")
	if a.Ed().CurrentDoc() != readme {
		t.Fatal("‹ 该回到 README")
	}

	// 上面多了两行（不在光标那里：不算新的改动），位置跟着挪
	long.GoTo(text.Pos{Line: 5})
	a.Ed().SelectDoc(0)
	a.BeginFrame()
	long.Buf.Edit(text.Edit{Text: "甲\n乙\n"})
	a.BeginFrame()
	a.Exec("nav.lastEdit")
	at(long, 5, len("四改"))

	// 关了标签：文件存在的话再打开，跳到那里
	if err := a.Ed().WriteDoc(long, false); err != nil {
		t.Fatal(err)
	}
	a.Ed().RemoveDoc(long)
	if l := a.Ws.Editor.last; !l.at.Zero() || l.buf != nil {
		t.Fatal("关了的标签还拉着它的文字")
	}
	if !cmd.Enabled(a) {
		t.Fatal("标签关了也该能回去")
	}
	a.Exec("nav.lastEdit")
	again := a.Ed().CurrentDoc()
	if again == long || again.Rel != "long.txt" {
		t.Fatalf("该重新打开 long.txt，是 %v", again)
	}
	wait("读完", func() bool { return !again.Loading })
	at(again, 5, len("四改"))

	// 磁盘上变了重新读的不算改动；改了名跟着走
	a.BeginFrame()
	a.Ed().SelectDoc(a.Ed().docIndex(readme))
	a.Ed().filesMoved(r, "long.txt", "短.txt")
	a.Exec("nav.lastEdit")
	if d := a.Ed().CurrentDoc(); d != again || d.Rel != "短.txt" {
		t.Fatalf("改了名该还是它：%v", d.Rel)
	}
	a.Ed().RemoveDoc(again)
	if l := a.Ws.Editor.last; l.rel != "短.txt" || l.key.Path != "短.txt" {
		t.Fatalf("改了名：%q %q", l.rel, l.key.Path)
	}
}

// 重新读进来的文字不算改动，光标正在变了的那处也一样。
func TestLastEditNotReload(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Current(), "a.txt", true)
	wait("读完", func() bool { return !d.Loading })
	a.BeginFrame()
	d.GoTo(text.Pos{})
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("全新的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Ed().readDoc(d, true)
	wait("重新读", func() bool { return !d.Loading && d.Buf.String() == "全新的\n" })
	a.BeginFrame()
	if a.Ed().CanGoToLastEdit() {
		t.Fatal("重新读了文件不算改动")
	}
	d.Insert("字")
	a.BeginFrame()
	if !a.Ed().CanGoToLastEdit() {
		t.Fatal("打字算改动")
	}
}
