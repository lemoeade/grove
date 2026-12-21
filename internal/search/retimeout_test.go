package search

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// RE2 找一处是线性的，但 `x[\s\S]*y|x` 在全是 x 的文件里每一处都扫到文件尾：256 KB 要 50 秒，中间停不下来。
// 一个文件超过 reTimeout 就跳过、记数（和高级正则一样），别的文件照搜；重读一个文件时超时的当没有。
func TestRegexpTimeLimit(t *testing.T) {
	defer func(d time.Duration) { reTimeout = d }(reTimeout)
	reTimeout = 200 * time.Millisecond
	dir := t.TempDir()
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("bad.txt", bytes.Repeat([]byte("x"), 256<<10))
	write("ok.txt", []byte("x and y\n"))
	root := Root{Name: "r", Dir: dir, Files: []string{"bad.txt", "ok.txt"}}
	q := Query{Text: `x[\s\S]*y|x`, Regexp: true, CaseSensitive: true}
	start := testutil.CPUTime(t)
	res := Search(context.Background(), []Root{root}, q)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.Advanced || res.TimedOut != 1 || res.Skipped != 1 || res.Searched != 1 || len(res.Matches) != 1 || res.Matches[0].Path != "ok.txt" {
		t.Fatalf("advanced=%v timedOut=%d skipped=%d searched=%d matches=%v", res.Advanced, res.TimedOut, res.Skipped, res.Searched, where(res.Matches))
	}
	if d := testutil.CPUTime(t) - start; d > testutil.Budget(2*time.Second) {
		t.Errorf("用了 %v 的 CPU 时间", d)
	}
	m, err := Compile(q)
	if err != nil {
		t.Fatal(err)
	}
	if ms := m.FindFile(filepath.Join(dir, "bad.txt"), MaxFileSize, new([]byte)); ms != nil {
		t.Errorf("超时的文件重读出了 %d 处", len(ms))
	}
}

// eachRE 先一次取 reProbe 处、多的再一处一处走：交出来的和标准库一次全取出来的一样（空的匹配、^、\b、跨行的都算上），
// emit 返回假就不再往下走。
func TestEachREMatchesFindAll(t *testing.T) {
	texts := []string{
		"",
		"x",
		strings.Repeat("x", 40),
		strings.Repeat("ab ", 30),
		strings.Repeat("foo bar\nbaz  qux\n", 12),
		strings.Repeat("a\n\nb\n", 10),
		strings.Repeat("好的 ok 好\n", 9),
		"no match here at all\n",
		strings.Repeat("\n", 30),
		strings.Repeat("ab q\n", 12), // 每行开头的 ab 只有第一行的配得上 \A[a-z]+：从后面的行首接着找会多出来
		strings.Repeat("a b\n\n\nq\n", 9) + strings.Repeat("word ", 40),
		strings.Repeat("word ", 40) + strings.Repeat("\nline one\nline two", 9),
	}
	exprs := []string{`x`, `x*`, `a?`, `\b`, `\B`, `(?m)^`, `(?m)$`, `(?m)^\w+`, `\w+`, `\s*`, `[\s\S]*?b`, `x[\s\S]*y|x`, `o\b`, `好`, `(?s).`, `.*`, `(?m)^$`,
		`^`, `\A\w+|\w+`, `(?:\A|\n)\w`, `\A[a-z]+|q`, `^[a-z]+|q`, `(?:^|x)ab`, `\n`, `\n+\w`, `(?m)\w+$\n?`, `(?m)^\b|\b$`, `(?s)\b.{1,7}\b`, `(?m)\B^|q`, `[^\n]*\n|b`}
	for _, expr := range exprs {
		m := &Matcher{}
		if err := m.compileRE(expr); err != nil {
			t.Fatal(err)
		}
		for _, text := range texts {
			data := []byte(text)
			want := m.re.FindAllIndex(data, -1)
			var got [][]int
			if err := m.eachRE(data, func(s, e int) bool { got = append(got, []int{s, e}); return true }); err != nil {
				t.Fatalf("%q 在 %q 上：%v", expr, text, err)
			}
			if !slices.EqualFunc(got, want, func(a, b []int) bool { return slices.Equal(a, b) }) {
				t.Errorf("%q 在 %q 上：\n得 %v\n要 %v", expr, text, got, want)
			}
			for _, stop := range []int{1, reProbe - 1, reProbe, reProbe + 1, reProbe + 5} {
				if stop > len(want) {
					continue
				}
				n := 0
				m.eachRE(data, func(int, int) bool { n++; return n < stop })
				if n != stop {
					t.Errorf("%q 在 %q 上：第 %d 处说了停，一共交了 %d 处", expr, text, stop, n)
				}
			}
		}
	}
}

// 回调里别的 panic 照样出去，不被 eachRE 吞掉。
func TestEachREKeepsOtherPanics(t *testing.T) {
	m := &Matcher{re: regexp.MustCompile(`x`)}
	if !hasBeginText(mustParse(t, `a|(b\A)+`)) || !hasBeginText(mustParse(t, `^a`)) || hasBeginText(mustParse(t, `(?m)^a\b$`)) {
		t.Error("hasBeginText 认错了")
	}
	defer func() {
		if r := recover(); fmt.Sprint(r) != "boom" {
			t.Fatalf("recover 到 %v", r)
		}
	}()
	n := 0
	m.eachRE(bytes.Repeat([]byte("x"), 3*reProbe), func(int, int) bool {
		if n++; n > reProbe+2 {
			panic("boom")
		}
		return true
	})
	t.Fatal("没有 panic")
}

func mustParse(t *testing.T, expr string) *syntax.Regexp {
	t.Helper()
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	return re
}
