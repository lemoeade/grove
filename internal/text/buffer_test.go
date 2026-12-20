package text

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
)

// nil *Buffer 和零值 &Buffer{} 的所有只读方法都安全返回空结果，不 panic。
func TestNilBufferReadSafe(t *testing.T) {
	for _, b := range []*Buffer{nil, {}} {
		if got := b.LineEnding(); got != "\n" {
			t.Errorf("LineEnding() = %q，要 %q", got, "\n")
		}
		if got := b.String(); got != "" {
			t.Errorf("String() = %q", got)
		}
		if got := b.Len(); got != 0 {
			t.Errorf("Len() = %d", got)
		}
		if got := b.LineCount(); got != 1 {
			t.Errorf("LineCount() = %d", got)
		}
		if got := b.Line(0); got != "" {
			t.Errorf("Line(0) = %q", got)
		}
		if got := b.Slice(0, 0); got != "" {
			t.Errorf("Slice(0,0) = %q", got)
		}
		if got := b.Pos(0); got != (Pos{}) {
			t.Errorf("Pos(0) = %+v", got)
		}
		if got := b.Offset(Pos{}); got != 0 {
			t.Errorf("Offset(0) = %d", got)
		}
		if got := b.Version(); got != 0 {
			t.Errorf("Version() = %d", got)
		}
		if got := b.Language(); got != nil {
			t.Errorf("Language() = %v", got)
		}
		if got := b.LanguageName(); got != "" {
			t.Errorf("LanguageName() = %q", got)
		}
		if b.Modified() || b.CanUndo() || b.CanRedo() {
			t.Errorf("Modified/CanUndo/CanRedo 应都为 false")
		}
		var out bytes.Buffer
		if n, err := b.WriteTo(&out); n != 0 || err != nil || out.Len() != 0 {
			t.Errorf("WriteTo = %d, %v, %q", n, err, out.String())
		}
		snap := b.Snapshot()
		if snap.Len() != 0 || snap.String() != "" {
			t.Errorf("Snapshot = %d %q", snap.Len(), snap.String())
		}
		if lines := Lines(b); !slices.Equal(lines, []string{""}) {
			t.Errorf("Lines(nil) = %q", lines)
		}
	}
}

// textenc 里换行的定义就是编辑器缓冲区的读法：生成的文字（\n、\r\n、单独的 \r、空行、没有最后的换行混着）建成缓冲区，
// 里面的文字和 textenc.LF 的一样，缓冲区的 LineEnding（这个文件用哪种换行，状态栏显示的）和 textenc.LineEnding 的一样。
func TestBreaksLikeTextenc(t *testing.T) {
	texts := testutil.BreakTexts(5000)
	for _, s := range texts {
		checkBreaks(t, s)
	}
	t.Logf("比了 %d 段", len(texts))
}

func FuzzBreaksLikeTextenc(f *testing.F) {
	for _, s := range []string{"", "a\r\nb\rc\n", "\r\r\n\n\r", "中\r\n文", "a\rb\nc\nd\r\ne\r\n", "a\nb\rc\rd\r\ne\r\n"} {
		f.Add(s)
	}
	f.Fuzz(checkBreaks)
}

// checkBreaks 比 s 建成的缓冲区和 textenc 对 s 的说法。
func checkBreaks(t *testing.T, s string) {
	b := NewBuffer(s)
	if got, want := textenc.LF(s), b.String(); got != want {
		t.Fatalf("%q：textenc.LF 是 %q，缓冲区里是 %q", s, got, want)
	}
	if got, want := textenc.LineEnding(s), b.LineEnding(); got != want {
		t.Fatalf("%q：textenc.LineEnding 是 %q，缓冲区的是 %q", s, got, want)
	}
}

// 换行都是一种的文件（\n、\r\n 或单独的 \r）里，编辑器给新换行的就是 textenc.LineEnding 说的那种：缓冲区里改一处再写出来，
// 和在原文上直接拼、新换行写成文件那一种的一样。没打开的文件（全部替换、语言服务器的改动）照 LineEnding 写，所以这样的文件
// 开着改和没开着改写出的字节一样。换行混着的文件里缓冲区跟的是被拆开的那一行，不在这里比。
func TestNewBreaksInUniformFile(t *testing.T) {
	texts := testutil.BreakTexts(1500)
	start := func(s string, at int) int { // 不落在一个字的中间
		for at > 0 && at < len(s) && !utf8.RuneStart(s[at]) {
			at--
		}
		return at
	}
	n := 0
	for i, s := range texts {
		lf, ins := textenc.LF(s), textenc.LF(texts[(i*7+3)%len(texts)])
		a, m := start(lf, len(lf)/3), start(lf, len(lf)/2)
		for _, eol := range []string{"\n", "\r\n", "\r"} {
			file := strings.ReplaceAll(lf, "\n", eol)
			if !strings.Contains(lf, "\n") {
				eol = "\n" // 只有一行的文件没有换行可照
			}
			if got := textenc.LineEnding(file); got != eol {
				t.Fatalf("%q：textenc.LineEnding 是 %q，要 %q", file, got, eol)
			}
			for _, e := range []Edit{{Text: ins}, {Start: m, End: m, Text: ins}, {Start: a, End: m, Text: ins}, {Start: a, End: len(lf), Text: ins}} {
				b := NewBuffer(file)
				b.Edit(e)
				var got strings.Builder
				if _, err := b.WriteTo(&got); err != nil {
					t.Fatal(err)
				}
				if want := strings.ReplaceAll(lf[:e.Start]+ins+lf[e.End:], "\n", eol); got.String() != want {
					t.Fatalf("%q 改 %+v：缓冲区写出 %q，照文件的换行是 %q", file, e, got.String(), want)
				}
				n++
			}
		}
	}
	t.Logf("比了 %d 处改动", n)
}
