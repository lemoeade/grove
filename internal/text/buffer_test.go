package text

import (
	"bytes"
	"slices"
	"testing"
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
