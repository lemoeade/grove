package textenc

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// LineEnding：多数行的换行；和第一行的一样多取第一行的，别的一样多按 \n、\r\n、\r 的先后（同编辑器缓冲区，
// 生成的文字上的比对在 internal/text 的 TestBreaksLikeTextenc）。
func TestLineEnding(t *testing.T) {
	type raw []byte
	for s, want := range map[string]string{
		"": "\n", "abc": "\n", "a\nb": "\n", "a\r": "\r", "a\r\n": "\r\n", "\r\r\n": "\r", "\r\n\r": "\r\n",
		"a\nb\r\n": "\n", "a\r\nb\n": "\r\n", "a\rb\nc\r\n": "\r", // 和第一行的一样多
		"a\r\nb\r\nc\n": "\r\n", "a\nb\rc\r": "\r", "x\r\ny\rz\r": "\r",
		"a\rb\nc\nd\r\ne\r\n": "\n", "a\nb\rc\rd\r\ne\r\n": "\r\n", "a\r\nb\nc\nd\re\r": "\n", // 第一行的少，另两种一样多
	} {
		if got := LineEnding(s); got != want {
			t.Errorf("LineEnding(%q) = %q，要 %q", s, got, want)
		}
		if got := LineEnding([]byte(s)); got != want {
			t.Errorf("LineEnding([]byte(%q)) = %q，要 %q", s, got, want)
		}
		if got := LineEnding(raw(s)); got != want {
			t.Errorf("LineEnding(raw(%q)) = %q，要 %q", s, got, want)
		}
	}
	crlf := []byte(strings.Repeat("一行\r\n", 1000))
	if n := testing.AllocsPerRun(10, func() { LineEnding(crlf) }); n != 0 {
		t.Errorf("LineEnding([]byte) 分配了 %v 次", n)
	}
}

// BOM 和换行只在这个包里定义：别的非测试的 Go 文件里出现 BOM 的字面、或者两次 ReplaceAll（NewReplacer）把 \r\n
// 和单独的 \r 换成 \n 的老写法，就失败。
func TestOneDefinition(t *testing.T) {
	rules := []struct {
		re  *regexp.Regexp
		use string
	}{
		{regexp.MustCompile(`\\x(?i:ef)\\x(?i:bb)\\x(?i:bf)|"\\u(?i:feff)"|0x(?i:ef),\s*0x(?i:bb),\s*0x(?i:bf)`), "textenc.BOM / textenc.BOMLen"},
		{regexp.MustCompile(`"\\r\\n"[^"]{0,12}"\\n"[^"]{0,60}"\\r"[^"]{0,12}"\\n"`), "textenc.LF"},
	}
	root, self := filepath.Join("..", ".."), filepath.Join("..", "..", "internal", "textenc")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (path == self || d.Name() == "testdata" || path != root && strings.HasPrefix(d.Name(), ".")):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		src, err := os.ReadFile(path)
		for _, r := range rules {
			for _, at := range r.re.FindAllIndex(src, -1) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d：自己写了一份，用 %s", rel, 1+strings.Count(string(src[:at[0]]), "\n"), r.use)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
