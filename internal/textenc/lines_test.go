package textenc

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// BOM 就是 U+FEFF 的 UTF-8；BOMLen 只认开头完整的三个字节，string、[]byte 和以它们为底的类型都行。
func TestBOMLen(t *testing.T) {
	if BOM != "\ufeff" {
		t.Fatalf("BOM = %q", BOM)
	}
	type raw []byte
	for s, want := range map[string]int{"": 0, "\xef": 0, "\xef\xbb": 0, BOM: 3, BOM + "a": 3, BOM + BOM: 3, "a" + BOM: 0, "\xef\xbb\xbe": 0} {
		if got := BOMLen(s); got != want {
			t.Errorf("BOMLen(%q) = %d，要 %d", s, got, want)
		}
		if got := BOMLen([]byte(s)); got != want {
			t.Errorf("BOMLen([]byte(%q)) = %d，要 %d", s, got, want)
		}
		if got := BOMLen(raw(s)); got != want {
			t.Errorf("BOMLen(raw(%q)) = %d，要 %d", s, got, want)
		}
	}
}

// LF：\r\n、单独的 \r 各是一个换行；和以前各处抄的两次 ReplaceAll 是同一条规则（生成的文字上逐个比）；没有 \r 的原样、不分配。
func TestLF(t *testing.T) {
	for s, want := range map[string]string{"": "", "a": "a", "a\r\nb": "a\nb", "a\rb": "a\nb", "\r\r\n": "\n\n", "\n\r": "\n\n",
		"a\r": "a\n", "\r\n\r\n": "\n\n", "中\r文\r\n": "中\n文\n"} {
		if got := LF(s); got != want {
			t.Errorf("LF(%q) = %q，要 %q", s, got, want)
		}
	}
	texts := testutil.BreakTexts(2000)
	for _, s := range texts {
		if got, want := LF(s), strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"); got != want {
			t.Fatalf("LF(%q) = %q，要 %q", s, got, want)
		}
	}
	plain := strings.Repeat("没有回车的一行\n", 100)
	if got := LF(plain); got != plain || testing.AllocsPerRun(10, func() { LF(plain) }) != 0 {
		t.Error("没有 \\r 的应原样返回、不分配")
	}
	t.Logf("比了 %d 段", len(texts))
}
