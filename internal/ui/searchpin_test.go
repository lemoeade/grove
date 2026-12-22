package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"

	wui "github.com/egoist/mygo/ui"
)

// 搜索结果往下滚时，当前文件的那一行钉在列表顶上：下一个文件的行上来时把它顶出去，点它滚回那个文件，点三角收起它；
// ↑ 走到顶上的那一处露在它底下，不被盖住。
func TestSearchPin(t *testing.T) {
	r := testutil.NewRepo(t, "pins")
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		r.Write(f, strings.Repeat("needle\n", 40))
	}
	r.Commit("init")
	a, tt, wait := newUI(t, testutil.Workspace(t, r.Root), "")
	a.Ed().ShowSidebar(workspace.ModeSearch)
	tt.Frame()
	mustClick(t, tt, "搜索文字")
	tt.Type("needle")
	wait("搜完", func() bool { return uitest.SearchDone(a) && len(uitest.SearchRows(a)) == 123 })
	tt.Frame()

	const pinned = "结果文件 %s（钉在顶上）"
	pin := func(f string) (wui.Rect, bool) { return tt.Find(fmt.Sprintf(pinned, f)) }
	row := func(name string) wui.Rect {
		t.Helper()
		b, ok := tt.Find(name)
		if !ok {
			t.Fatalf("没有 %q：%q", name, tt.Texts())
		}
		return b
	}
	head := row("结果文件 a.txt")
	top := head.Y - 2 // 列表的顶：上面留白 2
	scroll := func(dy float32) {
		tt.Scroll(100, top+200, 0, dy)
		tt.Move(900, 500)
		tt.Frame()
		tt.Frame()
	}
	at := func(f string, y float32) {
		t.Helper()
		if b, ok := pin(f); !ok || abs32(b.Y-y) > 0.5 || b.H != treeRowH || b.X != head.X || b.W != head.W {
			t.Fatalf("%s 应钉在 %.1f（宽 %.1f）：%v %+v", f, y, head.W, ok, b)
		}
	}
	none := func() {
		t.Helper()
		for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
			if b, ok := pin(f); ok {
				t.Fatalf("不该钉着 %s：%+v", f, b)
			}
		}
	}
	none()
	scroll(2) // 文件行正好在顶上：就是它自己
	none()
	scroll(5)
	at("a.txt", top)
	scroll(300)
	at("a.txt", top)

	// 下一个文件的行上来：顶着它走，到顶了换成自己
	for b := row("结果 a.txt:40:1"); b.Y > top+treeRowH; b = row("结果 a.txt:40:1") {
		scroll(min(100, b.Y-top-treeRowH))
	}
	scroll(treeRowH + 10) // a.txt 的最后一处剩 12 高
	at("a.txt", top-10)
	if b := row("结果文件 b.txt"); abs32(b.Y-(top+12)) > 0.5 {
		t.Fatalf("b.txt 的行在 %.1f，应紧跟着钉着的 %.1f", b.Y, top+12)
	}
	scroll(12)
	none()
	scroll(50)
	at("b.txt", top)

	// 点它：滚回那个文件的第一行
	b, _ := pin("b.txt")
	tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	tt.Frame()
	tt.Frame()
	if b := row("结果文件 b.txt"); b.Y < top-0.5 || b.Y > top+2.5 { // 列表自己留 2
		t.Fatalf("点了以后 b.txt 的行在 %.1f，应在列表顶上（%.1f）", b.Y, top)
	}
	if len(uitest.SearchRows(a)) != 123 {
		t.Fatal("点钉着的那一行不该收起文件")
	}

	// 点三角：收起，它的行还看得见
	scroll(200)
	at("b.txt", top)
	mustClick(t, tt, "收起 b.txt")
	tt.Frame()
	tt.Frame()
	if n := len(uitest.SearchRows(a)); n != 83 {
		t.Fatalf("点三角以后 %d 行，应是 83", n)
	}
	if b := row("结果文件 b.txt"); b.Y < top-0.5 {
		t.Fatalf("收起以后 b.txt 的行在 %.1f，列表的顶在 %.1f", b.Y, top)
	}

	// 键盘往上走：光标那一行不被钉着的盖住
	mustClickRow(t, tt, "结果 c.txt:3:1")
	scroll(400)
	mustClickRow(t, tt, "结果 c.txt:30:1")
	for n := 29; n > 5; n-- {
		tt.Key(0, wui.KeyUp)
		tt.Frame()
		tt.Frame()
		if b := row(fmt.Sprintf("结果 c.txt:%d:1", n)); b.Y < top+treeRowH-0.5 {
			t.Fatalf("↑ 到第 %d 行时它在 %.1f，钉着的那一行到 %.1f", n, b.Y, top+treeRowH)
		}
	}
	at("c.txt", top)
}
