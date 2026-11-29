package ged

import (
	"fmt"
	"github.com/lemoeade/grove/internal/text"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func init() { verifySplice = true } // ged 的测试里每次拼行都和缓冲区比一遍

// TestSpliceLines：改一行里、跨行换、插进换行、删掉换行，拼出来的和整篇重取的一样，没改的行是同一个 string。
func TestSpliceLines(t *testing.T) {
	lines := []string{"alpha", "beta", "gamma", "delta"}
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
		got := spliceLines(lines, c.a, c.b, c.text)
		if !slices.Equal(got, c.want) {
			t.Errorf("splice %v-%v %q = %q, want %q", c.a, c.b, c.text, got, c.want)
		}
	}
	if !slices.Equal(lines, []string{"alpha", "beta", "gamma", "delta"}) {
		t.Fatalf("splice changed its input: %q", lines)
	}
}

// TestSetBufferTyping：打字以后 key 跟上缓冲区的版本，下一帧 SetBuffer 不再重取；别处改了缓冲区才重取。
// CRLF 的文件拼出来的也和缓冲区一样（verifySplice）。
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
		buf.Edit(editor.Edit{Start: 0, End: 3, Text: "ONE"})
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
		if got := linesOf(b); !slices.Equal(got, want) {
			t.Errorf("linesOf(%d 字节)：%d 行，要 %d 行", len(src), len(got), len(want))
		}
	}
}
