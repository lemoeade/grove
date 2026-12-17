package langclient

import (
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// identAt：词中间、紧挨着词尾都算；`pkg.Name` 带限定词；数字、空白不算。
func TestIdentAt(t *testing.T) {
	b := text.NewBuffer("x := util.Parse(42) + café_1\n")
	for _, c := range []struct {
		off        int
		word, qual string
	}{
		{0, "x", ""},
		{1, "x", ""}, // 词尾
		{12, "Parse", "util"},
		{5, "util", ""},
		{17, "", ""}, // 42
		{3, "", ""},  // ":="
		{24, "café_1", ""},
	} {
		w, _, q := identAt(b, c.off)
		if w != c.word || q != c.qual {
			t.Errorf("identAt(%d) = %q %q，应为 %q %q", c.off, w, q, c.word, c.qual)
		}
	}
}
