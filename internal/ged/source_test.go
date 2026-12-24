package ged

import (
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

func init() { verifyLines = true } // ged 的测试里每次拼行都和缓冲区比一遍

// TestEditedLines：改一行里、跨行换、插进换行、删掉换行，行换得和缓冲区一样，并排时旧的一边不动。
func TestEditedLines(t *testing.T) {
	src := "alpha\nbeta\ngamma\ndelta"
	cases := []struct {
		a, b pos
		text string
		want []string
	}{
		{pos{1, 1}, pos{1, 3}, "X", []string{"alpha", "bXa", "gamma", "delta"}},
		{pos{1, 2}, pos{2, 2}, "", []string{"alpha", "bemma", "delta"}},
		{pos{0, 5}, pos{0, 5}, "\nnew", []string{"alpha", "new", "beta", "gamma", "delta"}},
		{pos{0, 5}, pos{1, 0}, "", []string{"alphabeta", "gamma", "delta"}},
		{pos{3, 5}, pos{3, 5}, "\n", []string{"alpha", "beta", "gamma", "delta", ""}},
	}
	for _, c := range cases {
		old, buf := text.NewBuffer(src), text.NewBuffer(src)
		ed, diff := NewEditor(), NewDiff()
		ed.SetBuffer(buf, nil)
		diff.SetBuffers(old, buf, nil)
		ed.replace(&Style{Buf: buf}, c.a, c.b, c.text, editOther)
		if !slices.Equal(ed.Lines(), c.want) {
			t.Errorf("编辑器 %v-%v 换成 %q：%q，要 %q", c.a, c.b, c.text, ed.Lines(), c.want)
		}
		buf = text.NewBuffer(src)
		diff.SetBuffers(old, buf, nil)
		diff.replace(&Style{Buf: buf}, c.a, c.b, c.text, editOther)
		if !slices.Equal(diff.Lines(), c.want) || !slices.Equal(diff.lines[0], strings.Split(src, "\n")) {
			t.Errorf("Diff %v-%v 换成 %q：%q / %q，要 %q", c.a, c.b, c.text, diff.lines[0], diff.Lines(), c.want)
		}
	}
}

// TestSetBufferTyping：打字以后行已经跟上了缓冲区，下一帧 SetBuffer 什么都不做；别处改了缓冲区才跟。
// CRLF 的文件拼出来的也和缓冲区一样（verifyLines）。
func TestSetBufferTyping(t *testing.T) {
	for _, src := range []string{"one\ntwo\nthree", "one\r\ntwo\r\nthree"} {
		buf := text.NewBuffer(src)
		d := NewEditor()
		if !d.SetBuffer(buf, nil) {
			t.Fatal("first SetBuffer did not load")
		}
		s := &Style{Buf: buf}
		d.sel = selection{side: 1, a: pos{1, 3}, b: pos{1, 3}}
		d.typeText(s, "!", editTyping)
		d.typeText(s, "\nx", editOther)
		if got := d.Lines(); !slices.Equal(got, []string{"one", "two!", "x", "three"}) {
			t.Fatalf("lines after typing = %q", got)
		}
		if d.SetBuffer(buf, nil) {
			t.Fatal("SetBuffer reloaded after ged's own edit")
		}
		buf.Edit(text.Edit{Start: 0, End: 3, Text: "ONE"})
		if !d.SetBuffer(buf, nil) || d.Lines()[0] != "ONE" {
			t.Fatalf("SetBuffer missed an outside edit: %q", d.Lines())
		}
	}
}

// 一次改几处（保存时去行尾空白、格式化）：几处中间没动的都留着——折叠、几个光标、排好的行。
func TestOutsideEditManyPlaces(t *testing.T) {
	buf := text.NewBuffer(strings.Join(goSrc, "\n"))
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("main.go"))
	d.buf, d.editable = buf, true
	st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Size: 13}, Buf: buf}
	d.fold.fold(7)
	d.setCursors([]selection{{side: 1, a: pos{3, 3}, b: pos{3, 3}}, {side: 1, a: pos{7, 5}, b: pos{7, 9}}}, 1)
	for i := range d.lines[1] {
		d.cache.line(1, i, &st)
	}
	kept := d.cache.peek(1, 7)
	end := buf.Len()
	buf.Edit(text.Edit{Start: 0, Text: "// top\n\n"}, text.Edit{Start: end, Text: "\n    c"})
	d.SetBuffer(buf, d.lang)
	if !slices.Equal(d.Folded(), []int{9}) {
		t.Errorf("中间那段的折叠成了 %v，要在第 9 行", d.Folded())
	}
	if want := []Range{{5, 3, 5, 3}, {9, 5, 9, 9}}; !slices.Equal(d.Selections(), want) {
		t.Errorf("光标在 %v，要 %v", d.Selections(), want)
	}
	if kept == nil || d.cache.peek(1, 9) != kept {
		t.Error("中间没动的行重新排了")
	}
	buf.Undo()
	d.SetBuffer(buf, d.lang)
	if !slices.Equal(d.Folded(), []int{7}) || !slices.Equal(d.Lines(), goSrc) {
		t.Errorf("撤销以后折着 %v，%q", d.Folded(), d.Lines())
	}
	// 在折着的那行前面回车：折叠跟着挪
	d.replace(&st, pos{7, 0}, pos{7, 0}, "\n", editOther)
	if !slices.Equal(d.Folded(), []int{8}) {
		t.Errorf("折着的那行往下推了一行，折着 %v", d.Folded())
	}
}

// 就地编辑的 Diff 旁边，同一个缓冲区在别处改了（文件标签里打字、重新读了文件）：光标、多出来的光标跟着原来那个字走，
// 不是停在原来的行号上（接着打的字会落到别的行）。
func TestCaretFollowsOutsideEdit(t *testing.T) {
	old, buf := text.NewBuffer("a\nb\nc"), text.NewBuffer("a\nbcd\nefg")
	d := NewDiff()
	d.SetBuffers(old, buf, nil)
	d.buf, d.editable = buf, true
	d.setCursors([]selection{{side: 1, a: pos{1, 2}, b: pos{1, 2}}, {side: 1, a: pos{2, 1}, b: pos{2, 3}}}, 1)
	edit := func(start, end int, ins string) {
		buf.Edit(text.Edit{Start: start, End: end, Text: ins})
		d.SetBuffers(old, buf, nil)
	}
	check := func(want string) {
		t.Helper()
		if got := cursorsText(d); got != want {
			t.Errorf("得到 %q，要 %q", got, want)
		}
	}
	edit(0, 0, "x\ny\n")
	check("x\ny\na\nbc|d\ne^fg|")
	edit(0, 6, "") // 连着光标那一行的开头一起删
	check("bc|d\ne^fg|")
	edit(len("bcd\nefg"), len("bcd\nefg"), "\nz") // 在后面改：不动
	check("bc|d\ne^fg|\nz")

	empty := text.NewBuffer("")
	d.SetBuffers(old, empty, nil)
	empty.Edit(text.Edit{Text: "hello\nworld"})
	d.SetBuffers(old, empty, nil)
	if d.sel.b != (pos{}) {
		t.Errorf("空的换上内容以后光标在 %v，要在开头", d.sel.b)
	}
}
