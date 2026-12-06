package search

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/lemoeade/grove/internal/textenc"
)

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
				t.Errorf("Find 命中 %d 处，要 %d 处（pre1=%q fold=%v）", got, tc.want, m.pre1.lit, m.pre1.fold)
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
	// 对 U+0130 'İ' / U+0131 'ı'，带预筛与关闭预筛的 regexp2 必须完全一致
	for _, body := range []string{"x\u0130tem9\n", "x\u0131tem9\n"} {
		q := Query{Text: `(?<=x)item\d+`, Regexp: true}
		m, err := Compile(q)
		if err != nil {
			t.Fatal(err)
		}
		ref := *m
		ref.pre1, ref.pre2 = preLit{}, preLit{}
		if got, want := m.Find([]byte(body)), ref.Find([]byte(body)); !reflect.DeepEqual(got, want) {
			t.Errorf("regexp2 %q 预筛不一致：got=%+v want=%+v", body, got, want)
		}
	}
}

// TestPrefilterTextAnchorsAndMultiline 验证 \A、\z、(?-m)^、(?-m)$、(?s).、\s 与跨行否定字符类
// 不会错误启用单行切片，保证与未预筛 RE2 结果完全一致。
func TestPrefilterTextAnchorsAndMultiline(t *testing.T) {
	cases := []struct {
		name       string
		q          Query
		data       string
		singleLine bool
		wantLines  []int
	}{
		{"\\A 仅匹配首行", Query{Text: `\Afoo\d+`, Regexp: true}, "foo1\nfoo2\n", false, []int{0}},
		{"\\A 首行不中则全不中", Query{Text: `\Afoo\d+`, Regexp: true}, "bar\nfoo2\n", false, nil},
		{"\\z 仅匹配末行", Query{Text: `foo\d+\z`, Regexp: true}, "foo1\nfoo2", false, []int{1}},
		{"(?-m)^ 仅匹配文首", Query{Text: `(?-m)^foo\d+`, Regexp: true}, "bar\nfoo1\n", false, nil},
		{"(?-m)$ 仅匹配文尾", Query{Text: `(?-m)foo\d+$`, Regexp: true}, "foo1\nfoo2", false, []int{1}},
		{"(?s) 点号跨行", Query{Text: `(?s)foo.*bar`, Regexp: true}, "foo1\nbar2\n", false, []int{0}},
		{"\\s 跨行空白", Query{Text: `foo\s+bar`, Regexp: true}, "foo\nbar\n", false, []int{0}},
		{"否定字符类跨行", Query{Text: `foo[^x]+bar`, Regexp: true}, "foo\nbar\n", false, []int{0}},
		{"普通单行点号允许按行预筛", Query{Text: `foo.+bar`, Regexp: true}, "foo\nbar\nfoo123bar\n", true, []int{2}},
		{"多行字面搜索", Query{Text: "alpha\nbeta"}, "alpha\r\nbeta\n", false, []int{0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Compile(tc.q)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if m.reSingleLine != tc.singleLine {
				t.Errorf("reSingleLine = %v，要 %v", m.reSingleLine, tc.singleLine)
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

// TestPrefilterRegexp2Lookaround 验证 regexp2 预筛提取的准确性与保守性（不漏报、不误解析转义/标志/分支）。
func TestPrefilterRegexp2Lookaround(t *testing.T) {
	// 正向检查：确定能提取预筛字面的常见环视模式
	m, err := Compile(Query{Text: `(?=handler7)handler7\d+`, Regexp: true})
	if err != nil || !m.Advanced() {
		t.Fatalf("Compile: err=%v adv=%v", err, m.Advanced())
	}
	if string(m.pre1.lit) != "handler7" || !m.pre1.fold {
		t.Errorf("(?=handler7)handler7\\d+ pre1 = %q fold=%v，要 handler7 true", m.pre1.lit, m.pre1.fold)
	}

	// 保守性检查：各类 tricky 表达式必须 0 漏报
	cases := []struct {
		name  string
		q     Query
		data  string
		wantN int
	}{
		{"顶层分支放弃预筛", Query{Text: `foo(?=bar)|baz`, Regexp: true}, "only baz here\n", 1},
		{"(?x) 忽略空白放弃预筛", Query{Text: `(?x)foo bar(?=1)`, Regexp: true}, "foobar1\n", 1},
		{"内联 (?i) 切换折叠", Query{Text: `foo(?i)bar(?=1)`, Regexp: true, CaseSensitive: true}, "fooBAR1\n", 1},
		{"可选字符 ?", Query{Text: `ab?c(?=1)`, Regexp: true}, "ac1 abc1\n", 2},
		{"零次以上 *", Query{Text: `ab*c(?=1)`, Regexp: true}, "ac1 abbc1\n", 2},
		{"花括号 {0,2}", Query{Text: `ab{0,2}c(?=1)`, Regexp: true}, "ac1 abbc1\n", 2},
		{"一次以上 +", Query{Text: `ab+c(?=1)`, Regexp: true}, "abbc1\n", 1},
		{"命名反向引用 \\k<x>", Query{Text: `(?<x>bar)\k<x>`, Regexp: true}, "barbar\n", 1},
		{"后顾提取后续字面", Query{Text: `(?<=prefix)val\d+`, Regexp: true}, "prefixval9 other\n", 1},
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

// TestPrefilterOracleEquivalence 把优化后的 Matcher（含文件/行级预筛）与关闭预筛的基准 Matcher 逐字段比对，
// 覆盖 BOM、CRLF、同行多处命中、^/$/\b/\B、全词、分支公共字面、截断上限与混合编码。
func TestPrefilterOracleEquivalence(t *testing.T) {
	corpus := strings.Join([]string{
		"\xef\xbb\xbffunc handler5(x int) { handler5(1); handler15(2) }",
		"fooBar fooBaz FooBAR\r",
		"inner in inner in in",
		"\t  indented handler25(a)  \t ",
		"afoo foo bar foo foo",
		"prefix \u212ailo1 \u017fearch2 \u0130tem3",
		"end line without newline handler95(z)",
	}, "\n")
	data := []byte(corpus)

	queries := []Query{
		{Text: `handler\d+5\(`, Regexp: true},
		{Text: `handler\d+5\(`, Regexp: true, CaseSensitive: true},
		{Text: `^func handler\d+\(`, Regexp: true},
		{Text: `\bfoo\w*`, Regexp: true},
		{Text: `\Bbar`, Regexp: true},
		{Text: `in`, Regexp: true, WholeWord: true},
		{Text: `fooBar|fooBaz`, Regexp: true},
		{Text: `fooBar|fooBaz`, Regexp: true, CaseSensitive: true},
		{Text: `(handler)\d+(5\()`, Regexp: true},
		{Text: `handler\d+5\(`, Regexp: true, Limit: 2},
		{Text: `(?=handler)handler\d+5\(`, Regexp: true},
		{Text: `kilo\d+|search\d+`, Regexp: true},
	}

	for _, q := range queries {
		opt, err := Compile(q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		ref := *opt
		ref.pre1, ref.pre2 = preLit{}, preLit{}
		ref.reSingleLine = false

		lim := 50
		if q.Limit > 0 {
			lim = q.Limit
		}
		got, err1 := opt.file(data, lim)
		want, err2 := ref.file(data, lim)
		if err1 != nil || err2 != nil {
			t.Fatalf("%+v: err1=%v err2=%v", q, err1, err2)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%+v 不一致:\n got=%+v\nwant=%+v", q, got, want)
		}
	}
}

// TestPrefilterEncodings 验证带预筛的正则搜索在 GB18030 / UTF-16LE / UTF-16BE / UTF-16 无 BOM / UTF-8 BOM 上均零漏报。
func TestPrefilterEncodings(t *testing.T) {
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

// TestPreviewEquivalenceAndSingleAlloc 验证新 preview 与旧逻辑逐字节一致，且快慢路径均仅分配 1 次。
func TestPreviewEquivalenceAndSingleAlloc(t *testing.T) {
	refPreview := func(line []byte, s, e int) (string, int) {
		if n := len(line); n > 0 && line[n-1] == '\r' && e < n {
			line = line[:n-1]
		}
		from, to := RuneFloor(line, max(0, s-previewBefore)), RuneCeil(line, min(len(line), e+previewAfter))
		cut := from > 0
		for from < s && (line[from] == ' ' || line[from] == '\t') {
			from++
		}
		text := strings.ReplaceAll(string(line[from:to]), "\t", " ")
		keep := min(e-from, len(text))
		text = text[:keep] + strings.TrimRight(text[keep:], " \r")
		pre := s - from
		if cut {
			text, pre = "…"+text, pre+len("…")
		}
		if to < len(line) {
			text += "…"
		}
		return text, pre
	}

	cases := []struct {
		line string
		s, e int
	}{
		{"plain line with needle here", 16, 22},
		{"\t  leading spaces needle \t \r", 18, 24},
		{"a\tb\tneedle\tc\t  ", 4, 10},
		{"abc  ", 2, 5},
		{"abc \r", 0, 5},
		{strings.Repeat("x", 100) + "\tneedle\t" + strings.Repeat("y", 250), 101, 107},
		{strings.Repeat("甲", 40) + "needle" + strings.Repeat("乙", 100), 120, 126},
		{strings.Repeat("a", 80) + "hit   " + strings.Repeat("b", 220), 80, 83},
		{"hit" + strings.Repeat(" ", 250) + "tail", 0, 3},
	}
	for _, tc := range cases {
		b := []byte(tc.line)
		gotP, gotC := preview(b, tc.s, tc.e)
		wantP, wantC := refPreview(b, tc.s, tc.e)
		if gotP != wantP || gotC != wantC {
			t.Errorf("preview(%q, %d, %d) = (%q, %d)，要 (%q, %d)", tc.line, tc.s, tc.e, gotP, gotC, wantP, wantC)
		}
	}

	fastLine := []byte("  func handler7(w http.ResponseWriter) { return }  ")
	if n := testing.AllocsPerRun(50, func() {
		_, _ = preview(fastLine, 7, 15)
	}); n > 1 {
		t.Errorf("preview 快路径分配了 %v 次，要 <= 1", n)
	}
	tabCutLine := []byte(strings.Repeat("x", 80) + "\thandler7\t" + strings.Repeat("y", 250))
	if n := testing.AllocsPerRun(50, func() {
		_, _ = preview(tabCutLine, 81, 89)
	}); n > 1 {
		t.Errorf("preview 含制表符/省略号路径分配了 %v 次，要 <= 1", n)
	}
}
