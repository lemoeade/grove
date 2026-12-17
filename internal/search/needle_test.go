package search

import (
	"context"
	"os"
	"path/filepath"
	"regexp/syntax"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/lemoeade/grove/internal/textenc"
)

// 正则里一定要有的字面。
func TestRequired(t *testing.T) {
	for _, c := range []struct {
		expr string
		want []string // 不区分大小写的前面带 ~
	}{
		{`handler\d+5\(`, []string{"handler", "5("}},
		{`(?i)Handler\d+5\(`, []string{"~handler", "~5("}},
		{`(foo)+(bar)?(baz){2,}(qux){0,3}`, []string{"foo", "baz"}},
		{`fooBar|fooBaz`, []string{"fooBa"}}, // 语法树把公共前缀提出来了
		{`foo|bar`, nil},
		{`(?i)desk`, []string{"~de"}}, // k、s 还配非 ASCII 的 K、ſ
		{`a中b`, []string{"a", "b"}},
		{`\w+\s*`, nil},
	} {
		tree, err := syntax.Parse(c.expr, syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range required(tree) {
			mark := ""
			if n.fold {
				mark = "~"
			}
			got = append(got, mark+string(n.text))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s：%q，要 %q", c.expr, got, c.want)
		}
	}
}

// TestPrefilterUnicodeFoldSoundness 验证 RE2（SimpleFold: k/K, s/ſ）和 regexp2（ToLower: k/K, s/ſ, i/İ）
// 在不区分大小写预筛下对特殊 Unicode 折叠字符零漏报。
func TestPrefilterUnicodeFoldSoundness(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		q    Query
		body string
		want int
	}{
		{"RE2 折叠 k→K", Query{Text: `kilo\d+`, Regexp: true}, "prefix \u212ailo42 suffix\n", 1},
		{"RE2 折叠单字 k→K", Query{Text: `k\d+`, Regexp: true}, "\u212a9\n", 1},
		{"RE2 折叠 s→ſ", Query{Text: `search\d+`, Regexp: true}, "prefix \u017fearch7 suffix\n", 1},
		{"RE2 折叠单字 s→ſ", Query{Text: `s\d+`, Regexp: true}, "\u017f7\n", 1},
		{"RE2 折叠 ks→Kſ", Query{Text: `ks`, Regexp: true}, "\u212a\u017f\n", 1},
		{"RE2 区分大小写不折叠 K", Query{Text: `kilo\d+`, Regexp: true, CaseSensitive: true}, "\u212ailo42\n", 0},
		{"regexp2 折叠 k→K", Query{Text: `(?=.)kilo\d+`, Regexp: true}, "\u212ailo42\n", 1},
		{"regexp2 折叠 s→ſ", Query{Text: `(?=.)search\d+`, Regexp: true}, "\u017fearch7\n", 1},
		{"非 ASCII 混合字面不区分大小写", Query{Text: "中文kilo"}, "中文\u212ailo\n", 1},
		{"RE2 跨行的 \\n 配 \\r\\n", Query{Text: `foo\nbar`, Regexp: true}, "FOO\r\nbar\r\n", 1},
		{"RE2 自己写了 \\r", Query{Text: `foo\r\nbar`, Regexp: true}, "FOO\r\nbar\r\nfoo\nbar", 1},
		{"regexp2 跨行的 \\n 配 \\r\\n", Query{Text: `(?=.)foo\nbar`, Regexp: true}, "FOO\r\nbar\r\n", 1},
		{"regexp2 自己写了 \\r", Query{Text: `(?=.)foo\r\nbar`, Regexp: true}, "FOO\r\nbar\r\nfoo\nbar", 1},
		{"regexp2 八进制转义的数字不当字面", Query{Text: `(?=\t)\011foo`, Regexp: true}, "a\tfoo\n", 1},
		{"regexp2 反向引用的数字不当字面", Query{Text: `(?=.)(o)\1foo`, Regexp: true}, "ooofoo\n", 1},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fn := filepath.Join(dir, "f"+string(rune('a'+i))+".txt")
			if err := os.WriteFile(fn, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			m, err := Compile(tc.q)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if got := len(m.Find([]byte(tc.body))); got != tc.want {
				t.Errorf("Find 命中 %d 处，要 %d 处", got, tc.want)
			}
			res := Search(context.Background(), []Root{{Name: "r", Dir: dir, Files: []string{filepath.Base(fn)}}}, tc.q)
			if res.Err != nil {
				t.Fatalf("Search: %v", res.Err)
			}
			if len(res.Matches) != tc.want {
				t.Errorf("Search 命中 %d 处，要 %d 处", len(res.Matches), tc.want)
			}
		})
	}
}

// \A、\z、(?-m)^、(?-m)$ 看的是整个文件，(?s).、\s 和否定字符类能跨行。
func TestTextAnchorsAndMultiline(t *testing.T) {
	cases := []struct {
		name      string
		q         Query
		data      string
		wantLines []int
	}{
		{"\\A 仅匹配首行", Query{Text: `\Afoo\d+`, Regexp: true}, "foo1\nfoo2\n", []int{0}},
		{"\\A 首行不中则全不中", Query{Text: `\Afoo\d+`, Regexp: true}, "bar\nfoo2\n", nil},
		{"\\z 仅匹配末行", Query{Text: `foo\d+\z`, Regexp: true}, "foo1\nfoo2", []int{1}},
		{"(?-m)^ 仅匹配文首", Query{Text: `(?-m)^foo\d+`, Regexp: true}, "bar\nfoo1\n", nil},
		{"(?-m)$ 仅匹配文尾", Query{Text: `(?-m)foo\d+$`, Regexp: true}, "foo1\nfoo2", []int{1}},
		{"(?s) 点号跨行", Query{Text: `(?s)foo.*bar`, Regexp: true}, "foo1\nbar2\n", []int{0}},
		{"\\s 跨行空白", Query{Text: `foo\s+bar`, Regexp: true}, "foo\nbar\n", []int{0}},
		{"否定字符类跨行", Query{Text: `foo[^x]+bar`, Regexp: true}, "foo\nbar\n", []int{0}},
		{"点号不跨行", Query{Text: `foo.+bar`, Regexp: true}, "foo\nbar\nfoo123bar\n", []int{2}},
		{"多行字面搜索", Query{Text: "alpha\nbeta"}, "alpha\r\nbeta\n", []int{0}},
		{"单独的 \\r 也是换行，行号和编辑器里一样", Query{Text: "foo"}, "foo\rfoo\r\nfoo\n", []int{0, 1, 2}},
		{"单独的 \\r 也是换行：正则", Query{Text: `foo$`, Regexp: true}, "foo\rfoo\r\nfoo\n", []int{0, 1, 2}},
		{"表达式自己要 \\r 的照原样配", Query{Text: `\r\r`, Regexp: true}, "foo\r\rfoo\n", []int{0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Compile(tc.q)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			ms := m.Find([]byte(tc.data))
			var got []int
			for _, x := range ms {
				got = append(got, x.Line)
			}
			if !slices.Equal(got, tc.wantLines) {
				t.Errorf("命中行 %v，要 %v", got, tc.wantLines)
			}
		})
	}
}

// 高级正则里的分支、内联标志、量词、转义。
func TestRegexp2Syntax(t *testing.T) {
	cases := []struct {
		name  string
		q     Query
		data  string
		wantN int
	}{
		{"顶层分支", Query{Text: `foo(?=bar)|baz`, Regexp: true}, "only baz here\n", 1},
		{"(?x) 忽略空白", Query{Text: `(?x)foo bar(?=1)`, Regexp: true}, "foobar1\n", 1},
		{"内联 (?i) 切换折叠", Query{Text: `foo(?i)bar(?=1)`, Regexp: true, CaseSensitive: true}, "fooBAR1\n", 1},
		{"可选字符 ?", Query{Text: `ab?c(?=1)`, Regexp: true}, "ac1 abc1\n", 2},
		{"零次以上 *", Query{Text: `ab*c(?=1)`, Regexp: true}, "ac1 abbc1\n", 2},
		{"花括号 {0,2}", Query{Text: `ab{0,2}c(?=1)`, Regexp: true}, "ac1 abbc1\n", 2},
		{"一次以上 +", Query{Text: `ab+c(?=1)`, Regexp: true}, "abbc1\n", 1},
		{"命名反向引用 \\k<x>", Query{Text: `(?<x>bar)\k<x>`, Regexp: true}, "barbar\n", 1},
		{"后顾", Query{Text: `(?<=prefix)val\d+`, Regexp: true}, "prefixval9 other\n", 1},
		{"后向引用前面没有字面", Query{Text: `(\w+)Zz\1`, Regexp: true}, "abZZab\n", 1},
		{"字符类含右括号与竖线", Query{Text: `[]|]foo(?=1)`, Regexp: true}, "|foo1 ]foo1\n", 2},
	}
	dir := t.TempDir()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fn := filepath.Join(dir, "adv"+string(rune('a'+i))+".txt")
			if err := os.WriteFile(fn, []byte(tc.data), 0o644); err != nil {
				t.Fatal(err)
			}
			res := Search(context.Background(), []Root{{Name: "r", Dir: dir, Files: []string{filepath.Base(fn)}}}, tc.q)
			if res.Err != nil {
				t.Fatalf("Search: %v", res.Err)
			}
			if len(res.Matches) != tc.wantN {
				t.Errorf("命中 %d 处，要 %d 处", len(res.Matches), tc.wantN)
			}
		})
	}
}

// 正则在 GB18030、UTF-16、带 BOM 的 UTF-8 文件里一样搜得到。
func TestRegexpEncodings(t *testing.T) {
	dir := t.TempDir()
	gb, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("第一行\r\n中文 handler15(ok)\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"gb.txt":   gb,
		"u16l.txt": textenc.Encode("中文 handler15(ok)\n", textenc.UTF16LE),
		"u16b.txt": textenc.Encode("中文 handler15(ok)\n", textenc.UTF16BE),
		"bom.txt":  []byte("\xef\xbb\xbfhandler15(ok)\n"),
	}
	var names []string
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	for _, q := range []Query{
		{Text: `handler\d+5\(`, Regexp: true},
		{Text: `(?=handler)handler15\(`, Regexp: true},
	} {
		res := Search(context.Background(), []Root{{Name: "r", Dir: dir, Files: names}}, q)
		if res.Err != nil {
			t.Fatalf("%+v: %v", q, res.Err)
		}
		if len(res.Matches) != len(files) {
			t.Errorf("%+v 命中 %d 处（%v），要 %d 处", q, len(res.Matches), where(res.Matches), len(files))
		}
	}
}

// 预览：去开头和匹配后面的空白、制表符换成空格、两头截断在字边界上。
func TestPreview(t *testing.T) {
	for _, c := range []struct {
		line string
		s, e int
		want string
		at   int
	}{
		{"plain line with needle here", 16, 22, "plain line with needle here", 16},
		{"\t  leading spaces needle \t \r", 18, 24, "leading spaces needle", 15},
		{"a\tb\tneedle\tc\t  ", 4, 10, "a b needle c", 4},
		{"abc  ", 2, 5, "abc  ", 2},
		{"abc \r", 0, 5, "abc \r", 0},
		{strings.Repeat("x", 100) + "\tneedle\t" + strings.Repeat("y", 250), 101, 107,
			"…" + strings.Repeat("x", 59) + " needle " + strings.Repeat("y", 199) + "…", len("…") + 60},
		{strings.Repeat("甲", 40) + "needle" + strings.Repeat("乙", 100), 120, 126,
			"…" + strings.Repeat("甲", 20) + "needle" + strings.Repeat("乙", 67) + "…", len("…") + 60},
		{"hit" + strings.Repeat(" ", 250) + "tail", 0, 3, "hit…", 0},
	} {
		if got, at := preview([]byte(c.line), c.s, c.e); got != c.want || at != c.at {
			t.Errorf("preview(%q, %d, %d) = %q @%d，要 %q @%d", c.line, c.s, c.e, got, at, c.want, c.at)
		}
	}
}
