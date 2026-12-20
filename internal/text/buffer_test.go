package text

import (
	"bytes"
	"slices"
	"testing"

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
// 里面的文字和 textenc.LF 的一样。
func TestBreaksLikeTextenc(t *testing.T) {
	texts := testutil.BreakTexts(5000)
	for _, s := range texts {
		checkBreaks(t, s)
	}
	t.Logf("比了 %d 段", len(texts))
}

func FuzzBreaksLikeTextenc(f *testing.F) {
	for _, s := range []string{"", "a\r\nb\rc\n", "\r\r\n\n\r", "中\r\n文"} {
		f.Add(s)
	}
	f.Fuzz(checkBreaks)
}

// checkBreaks 比 s 建成的缓冲区和 textenc 对 s 的说法。
func checkBreaks(t *testing.T, s string) {
	if got, want := textenc.LF(s), NewBuffer(s).String(); got != want {
		t.Fatalf("%q：textenc.LF 是 %q，缓冲区里是 %q", s, got, want)
	}
}
