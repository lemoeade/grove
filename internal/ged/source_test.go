package ged

import (
	"fmt"
	"slices"
	"strings"
	"testing"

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

// TestSetBufferTyping：打字以后 key 跟上缓冲区的版本，下一帧 SetBuffer 不再重取；别处改了缓冲区才重取。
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

// 行是缓冲区那几块字的切片：和一行行取的一样，跨块的行、空行、结尾的换行、\r\n 都对。
func TestLinesOf(t *testing.T) {
	long := strings.Repeat("x", 5000)
	var many strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&many, "line %d %s\n", i, strings.Repeat("y", i%37))
	}
	for _, src := range []string{"", "a", "a\n", "\n\n", "a\r\nb\r\n", long, long + "\n" + long, many.String(), many.String() + "tail"} {
		b := text.NewBuffer(src)
		want := make([]string, b.LineCount())
		for i := range want {
			want[i] = b.Line(i)
		}
		if got := text.Lines(b); !slices.Equal(got, want) {
			t.Errorf("text.Lines(%d 字节)：%d 行，要 %d 行", len(src), len(got), len(want))
		}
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
