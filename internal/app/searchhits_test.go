package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// found 是 d 里涂出来的几处，写成"行:列-列"。
func found(a *App, d *docs.Doc) string {
	var out []string
	for _, f := range a.Search().Found(d) {
		out = append(out, fmt.Sprintf("%d:%d-%d", f.A.Line, f.A.Col, f.B.Col))
	}
	return strings.Join(out, " ")
}

// 搜索页开着时，结果里的几处在打开的文件里涂出来：跟着字挪，改掉的、排除的不涂，撤销了又涂；离开搜索页就没了。
func TestFoundInEditor(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "foo\nbar foo foo\n")
	r.Write("b.txt", "nothing\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	repo, s := a.Ws.Current(), &a.Ws.Search.SearchState
	d, b := a.Ed().OpenFile(repo, "a.txt", true), a.Ed().OpenFile(repo, "b.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && b.Buf != nil })
	want := func(when, w string) {
		t.Helper()
		if got := found(a, d); got != w {
			t.Errorf("%s：涂 %q，要 %q", when, got, w)
		}
	}
	a.Ed().ShowSidebar(workspace.ModeSearch)
	want("还没搜", "")
	s.Query.Text = "foo"
	a.Search().SearchNow()
	wait("搜", func() bool { return s.Done && !s.Running })
	want("搜完", "0:0-3 1:4-7 1:8-11")
	if got := found(a, b); got != "" {
		t.Errorf("没有结果的文件涂了 %q", got)
	}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "new\n"})
	want("上面加了一行", "1:0-3 2:4-7 2:8-11")
	d.Buf.Edit(text.Edit{Start: 5, End: 6, Text: "0"}) // f0o
	want("改掉第一处", "2:4-7 2:8-11")
	d.Buf.Undo()
	want("撤销", "1:0-3 2:4-7 2:8-11")
	dismissHit(s, 1)
	want("排除一处", "1:0-3 2:8-11")
	a.Search().UndoDismiss()
	want("放回来", "1:0-3 2:4-7 2:8-11")
	if j := a.Search().hitNow(1); j != (docs.Jump{Line: 2, Col: 4, Len: 3}) {
		t.Errorf("点开第二处跳到 %+v", j)
	}
	a.Ed().ShowSidebar(workspace.ModeFiles)
	want("离开搜索页", "")
	a.Ed().ShowSidebar(workspace.ModeSearch)
	want("回来", "1:0-3 2:4-7 2:8-11")
	d.Buf.Edit(text.Edit{Start: 0, End: 4, Text: "one\ntwo\n"}) // 有没保存的改动时重新搜：结果是磁盘上的，照样对得上
	gen := s.Searches()
	a.Search().SearchNow()
	wait("重新搜", func() bool { return s.Searches() > gen && s.Done && !s.Running })
	want("没保存时搜", "2:0-3 3:4-7 3:8-11")
	s.Query.Text = ""
	a.Search().SearchNow()
	want("清空", "")
}

// F4 / ⇧F4 一处一处走：跨文件，走到头绕回来，从光标数；跳过排除的；列表跟着选中；没有结果时说一声。
func TestStepResult(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "foo\nbar foo foo\n")
	r.Write("b.txt", "x foo\n")
	r.Write("c.txt", "foo\n")
	r.Write("other.txt", "nothing\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	repo, s := a.Ws.Current(), &a.Ws.Search.SearchState
	at := func() string {
		d := a.Ed().CurrentDoc()
		wait("读文件", func() bool { return d.Buf != nil })
		sel := d.Selection()
		p, row := d.Buf.Pos(sel.Start()), "没选"
		if c, ok := s.CurRow(); ok {
			m := s.Res.Matches[c.Match]
			if row = fmt.Sprintf("%s:%d", m.Path, m.Line); c.File {
				row = m.Path
			}
		}
		return fmt.Sprintf("%s:%d:%d+%d %s", d.Rel, p.Line, p.Col, sel.End()-sel.Start(), row)
	}
	step := func(dir int, want string) {
		t.Helper()
		if a.Search().StepResult(dir); at() != want {
			t.Fatalf("StepResult(%d)：到了 %s，要 %s", dir, at(), want)
		}
	}
	a.Ed().OpenFile(repo, "other.txt", true)
	wait("读文件", func() bool { return a.Ed().CurrentDoc().Buf != nil })
	a.Search().StepResult(1) // 还没搜：不动
	if got := at(); got != "other.txt:0:0+0 没选" {
		t.Fatalf("没有结果时到了 %s", got)
	}
	s.Query.Text = "foo"
	a.Search().SearchNow()
	wait("搜", func() bool { return s.Done && !s.Running })

	step(1, "a.txt:0:0+3 a.txt:0")
	step(1, "a.txt:1:4+3 a.txt:1")
	step(1, "a.txt:1:8+3 a.txt:1")
	step(1, "b.txt:0:2+3 b.txt:0")
	step(1, "c.txt:0:0+3 c.txt:0")
	step(1, "a.txt:0:0+3 a.txt:0") // 绕回来
	step(-1, "c.txt:0:0+3 c.txt:0")
	step(-1, "b.txt:0:2+3 b.txt:0")
	step(-1, "a.txt:1:8+3 a.txt:1")

	a.BeginFrame()
	d := a.Ed().CurrentDoc() // 从光标数，没保存的改动里跟着字挪
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "new\n"})
	d.SetSelections(text.Selection{})
	step(1, "a.txt:1:0+3 a.txt:0")
	d.SetSelections(text.Selection{Anchor: 4, Head: 4}) // 停在一处开头：先是它自己
	step(1, "a.txt:1:0+3 a.txt:0")
	dismissHit(s, 1) // 排除的跳过
	step(1, "a.txt:2:8+3 a.txt:1")

	a.Search().ToggleSearchFile(s.rowOf(3)) // b.txt 收着：列表停在它那一行
	step(1, "b.txt:0:2+3 b.txt")
	a.Ed().OpenFile(repo, "other.txt", true) // 不在结果里的文件：从列表选中的往后
	step(1, "b.txt:0:2+3 b.txt")
	step(1, "c.txt:0:0+3 c.txt:0")
	a.Ed().OpenFile(repo, "other.txt", true)
	step(-1, "b.txt:0:2+3 b.txt")
}

// 连着按 F4：文件还没读好时接着上一步数，不跳过它剩下的几处。
func TestStepResultWhileLoading(t *testing.T) {
	r := testutil.NewRepo(t, "demo")
	r.Write("a.txt", "foo\nfoo\nfoo\n")
	r.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	s := &a.Ws.Search.SearchState
	s.Query.Text = "foo"
	a.Search().SearchNow()
	wait("搜", func() bool { return s.Done && !s.Running })
	a.Search().StepResult(1)
	a.Search().StepResult(1)
	d := a.Ed().CurrentDoc()
	wait("读文件", func() bool { return d.Buf != nil })
	if p := d.Buf.Pos(d.Selection().Start()); p.Line != 1 {
		t.Errorf("按两下到了第 %d 行，要 1", p.Line)
	}
}
