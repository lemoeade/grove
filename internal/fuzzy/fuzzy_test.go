package fuzzy

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func nameAt(s string) int { return strings.LastIndexByte(s, '/') + 1 }

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		q, s string
		ok   bool
		hits []int
	}{
		{"", "a.go", true, nil},
		{"ago", "a.go", true, []int{0, 2, 3}},
		{"A GO", "a.go", true, []int{0, 2, 3}},
		{"xyz", "a.go", false, nil},
		{"goa", "a.go", false, nil},
		// 名字里能匹配完就只在名字里找
		{"app", "internal/app/app.go", true, []int{13, 14, 15}},
		// 名字里不够，才跨到目录
		{"iapp", "internal/app/app.go", true, []int{0, 9, 10, 11}},
		// 往回找最短的一段：命中挤在一起
		{"ab", "a_x_a_b", true, []int{4, 6}},
		{"快捷", "docs/快捷键.md", true, []int{5, 8}},
	} {
		p := New(c.q)
		_, hits, ok := p.Match(c.s, nameAt(c.s))
		if ok != c.ok || !slices.Equal(hits, c.hits) {
			t.Errorf("%q in %q: ok=%v hits=%v，想要 %v %v", c.q, c.s, ok, hits, c.ok, c.hits)
		}
	}
}

// rank 按分数从高到低排 list 里匹配 q 的项。
func rank(q string, list []string) []string {
	p := New(q)
	type hit struct {
		s     string
		score int
	}
	var hs []hit
	for _, s := range list {
		if sc, _, ok := p.Match(s, nameAt(s)); ok {
			hs = append(hs, hit{s, sc})
		}
	}
	slices.SortStableFunc(hs, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return len(a.s) - len(b.s)
	})
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = h.s
	}
	return out
}

func TestRanking(t *testing.T) {
	files := []string{
		"internal/app/domain.go",
		"docs/main-notes.md",
		"cmd/workbench/main.go",
		"internal/search/search_test.go",
		"internal/search/search.go",
		"internal/ui/search.go",
		"internal/app/app.go",
		"internal/app/app_test.go",
		"README.md",
		"docs/架构.md",
		"internal/app/commands.go",
	}
	for _, c := range []struct{ q, first string }{
		{"main", "cmd/workbench/main.go"},      // 文件名就是它（去掉扩展名）比名字里带它、目录里有它的靠前
		{"search.go", "internal/ui/search.go"}, // 一样好时短的靠前
		{"isearch", "internal/search/search.go"},
		{"searchsearch", "internal/search/search.go"},
		{"appgo", "internal/app/app.go"},
		{"readme", "README.md"},
		{"架构", "docs/架构.md"},
		{"cmds", "internal/app/commands.go"},
	} {
		got := rank(c.q, files)
		if len(got) == 0 || got[0] != c.first {
			t.Errorf("%q 排第一的是 %v，想要 %q", c.q, got, c.first)
		}
	}
	if got := rank("zzz", files); len(got) != 0 {
		t.Errorf("zzz 不该匹配：%v", got)
	}
}

// MatchPath：仓库根下的文件（name 为 0）也算命中在文件名里，不比子目录里同名的吃亏；有目录的和 Match 一样。
func TestMatchPath(t *testing.T) {
	p := New("guide")
	root, _, ok1 := p.MatchPath("guide.md", 0)
	sub, _, ok2 := p.MatchPath("docs/guide.md", 5)
	if !ok1 || !ok2 || root < sub {
		t.Errorf("根下的 guide.md %d，docs/guide.md %d：根下的不该分低（一样时调用方让短的靠前）", root, sub)
	}
	if plain, _, _ := p.Match("guide.md", 0); plain >= root {
		t.Errorf("Match 给根下的 %d，MatchPath %d：MatchPath 该加上文件名的分", plain, root)
	}
	if sc, h, ok := p.Match("docs/guide.md", 5); !ok {
		t.Error("Match 没匹配")
	} else if sc2, h2, _ := p.MatchPath("docs/guide.md", 5); sc2 != sc || !slices.Equal(h, h2) {
		t.Errorf("有目录的 MatchPath %d %v，Match %d %v", sc2, h2, sc, h)
	}
	if _, _, ok := p.MatchPath("gide.md", 0); ok {
		t.Error("gide 不该匹配 guide")
	}
	if sc, h, ok := New(" ").MatchPath("a", 0); !ok || sc != 0 || h != nil {
		t.Error("空查询什么都匹配")
	}
	// ScorePath 的分和 MatchPath 一样，不分配
	for _, c := range []struct {
		q, s string
		name int
	}{{"guide", "guide.md", 0}, {"guide", "docs/guide.md", 5}, {"dg", "docs/guide.md", 5}, {"xyz", "docs/guide.md", 5}, {"文件", "中文/文件树.md", 7}} {
		p := New(c.q)
		want, _, wok := p.MatchPath(c.s, c.name)
		if got, ok := p.ScorePath(c.s, c.name); got != want || ok != wok {
			t.Errorf("%q in %q：ScorePath %d %v，MatchPath %d %v", c.q, c.s, got, ok, want, wok)
		}
		if n := testing.AllocsPerRun(10, func() { p.ScorePath(c.s, c.name) }); n != 0 {
			t.Errorf("%q in %q：ScorePath 分配了 %v 次", c.q, c.s, n)
		}
	}
}

func BenchmarkMatch(b *testing.B) {
	var files []string
	for i := range 15000 {
		files = append(files, "internal/pkg"+strings.Repeat("x", i%7)+"/sub/file_"+strings.Repeat("y", i%13)+".go")
	}
	p := New("pkgsubfy")
	b.ResetTimer()
	for range b.N {
		for _, f := range files {
			p.Match(f, nameAt(f))
		}
	}
}

func BenchmarkScorePath(b *testing.B) {
	var files []string
	for i := range 15000 {
		files = append(files, "internal/pkg"+strings.Repeat("x", i%7)+"/sub/file_"+strings.Repeat("y", i%13)+".go")
	}
	p := New("pkgsubfy")
	var sink int
	b.ResetTimer()
	for range b.N {
		for _, f := range files {
			if sc, ok := p.ScorePath(f, nameAt(f)); ok {
				sink += sc
			}
		}
	}
	_ = sink
}

func BenchmarkScorePathMiss(b *testing.B) {
	var files []string
	for i := range 15000 {
		if i%100 == 0 {
			files = append(files, "internal/pkg"+strings.Repeat("x", i%7)+"/sub/file_z"+strings.Repeat("y", i%13)+".go")
		} else {
			files = append(files, "internal/pkg"+strings.Repeat("x", i%7)+"/sub/file_"+strings.Repeat("y", i%13)+".go")
		}
	}
	p := New("pkgsubfz")
	var sink int
	b.ResetTimer()
	for range b.N {
		for _, f := range files {
			if sc, ok := p.ScorePath(f, nameAt(f)); ok {
				sink += sc
			}
		}
	}
	_ = sink
}

func BenchmarkScorePathBytes(b *testing.B) {
	var files []string
	for i := range 15000 {
		files = append(files, "internal/pkg"+strings.Repeat("x", i%7)+"/sub/file_"+strings.Repeat("y", i%13)+".go")
	}
	p := New("pkgsubfy")
	prefix := "repo-a/"
	var buf []byte
	var sink int
	b.ResetTimer()
	for range b.N {
		for _, f := range files {
			buf = append(buf[:0], prefix...)
			buf = append(buf, f...)
			if sc, ok := p.ScorePathBytes(buf, len(prefix)+nameAt(f)); ok {
				sink += sc
			}
		}
	}
	_ = sink
}

// 路径里有非法 UTF-8 字节、查询里有 U+FFFD：range 把那个字节当 3 字节的 U+FFFD，以前 end 越过结尾，match 切片 panic。
func TestMatchInvalidUTF8(t *testing.T) {
	for _, s := range []string{"a\xff", "dir/a\xff", "\xff"} {
		p := New("a�")
		if s == "\xff" {
			p = New("�")
		}
		hits := make([]int, len(p.runes))
		_, ok := p.match(s, 0, hits)
		if !ok {
			t.Errorf("%q 应匹配上", s)
		}
	}
}

// M52：macOS 上的文件名常是 NFD（é 存成 e + U+0301），键盘打出来的查询是 NFC：两边都按 NFC 比。
// 命中的位置是原来那个字符串里的（合成的 é 算在 e 上），反过来（NFD 的查询、NFC 的文件名）也找得到。
func TestMatchNFD(t *testing.T) {
	nfd, nfc := "src/café.swift", "src/café.swift"
	for _, c := range []struct{ q, s string }{{"café", nfd}, {"café", nfc}, {"café", nfc}, {"éswift", nfd}} {
		sc, hits, ok := New(c.q).MatchPath(c.s, 4)
		if !ok {
			t.Errorf("%q 没匹配上 %q", c.q, c.s)
			continue
		}
		if got, ok := New(c.q).ScorePath(c.s, 4); !ok || got != sc {
			t.Errorf("%q in %q：ScorePath %d，MatchPath %d", c.q, c.s, got, sc)
		}
		for i, h := range hits {
			if h < 4 || h >= len(c.s) || i > 0 && h <= hits[i-1] || !utf8.RuneStart(c.s[h]) {
				t.Errorf("%q in %q：命中 %v 不在原来的字符串里", c.q, c.s, hits)
				break
			}
		}
	}
	// 文件名开头的位置跟着换：NFD 的文件名和 NFC 的一样算命中在文件名里
	a, _, _ := New("café").MatchPath(nfd, 4)
	b, _, _ := New("café").MatchPath(nfc, 4)
	if a != b {
		t.Errorf("NFD 的 %d，NFC 的 %d：分该一样", a, b)
	}
	if _, hits, _ := New("éş").MatchPath("éş.txt", 0); !slices.Equal(hits, []int{0, 3}) {
		t.Errorf("命中 %v，要 [0 3]", hits)
	}
	// 全 ASCII 的查询还是逐字比，不分配
	p := New("cafe")
	if n := testing.AllocsPerRun(10, func() { p.ScorePath(nfd, 4) }); n != 0 {
		t.Errorf("ASCII 查询分配了 %v 次", n)
	}
}

// ASCII 快路径和通用 Unicode 路径打分、命中位置完全一致，且未命中 / ScorePath 零分配。
func TestASCIIFastPathEquivalenceAndZeroAlloc(t *testing.T) {
	queries := []string{
		"readme", "README", "mycomp", "mc", "fb", "a1b2", "a.go", "foo-bar_baz",
		"v2", "idx", "s_t", "[id]", "@pkg", "sub/a", "zzz", "go.mod",
	}
	targets := []string{
		"README.md",
		"src/MyComponent.tsx",
		"src/a1_b2/FooBar.go",
		"pkg/foo-bar_baz.v2.txt",
		"app/[id]/index.ts",
		"packages/@pkg/sub/a.go",
		"go.mod",
		"UPPER_CASE/FILE_NAME.GO",
		"no/match/here.txt",
	}
	for _, q := range queries {
		p := New(q)
		// 强制走通用 Unicode 路径的对照 Pattern
		slow := p
		slow.wide = true
		var dst []int
		for _, s := range targets {
			name := nameAt(s)
			for _, pathMode := range []bool{false, true} {
				var sc1, sc2 int
				var h1, h2 []int
				var ok1, ok2 bool
				if pathMode {
					sc1, h1, ok1 = p.MatchPath(s, name)
					sc2, h2, ok2 = slow.MatchPath(s, name)
					if scs, oks := p.ScorePath(s, name); oks != ok2 || scs != sc2 {
						t.Errorf("ScorePath q=%q s=%q：(%d,%v) 想要 (%d,%v)", q, s, scs, oks, sc2, ok2)
					}
					if scb, okb := p.ScorePathBytes([]byte(s), name); okb != ok2 || scb != sc2 {
						t.Errorf("ScorePathBytes q=%q s=%q：(%d,%v) 想要 (%d,%v)", q, s, scb, okb, sc2, ok2)
					}
				} else {
					sc1, h1, ok1 = p.Match(s, name)
					sc2, h2, ok2 = slow.Match(s, name)
					if scs, oks := p.Score(s, name); oks != ok2 || scs != sc2 {
						t.Errorf("Score q=%q s=%q：(%d,%v) 想要 (%d,%v)", q, s, scs, oks, sc2, ok2)
					}
					scm, hm, okm := p.MatchInto(s, name, dst[:0])
					if okm != ok2 || scm != sc2 || !slices.Equal(hm, h2) {
						t.Errorf("MatchInto q=%q s=%q：(%d,%v,%v) 想要 (%d,%v,%v)", q, s, scm, hm, okm, sc2, h2, ok2)
					}
					if cap(hm) > cap(dst) {
						dst = hm
					}
				}
				if ok1 != ok2 || sc1 != sc2 || !slices.Equal(h1, h2) {
					t.Errorf("q=%q s=%q path=%v：快路径=(%d,%v,%v) 通用=(%d,%v,%v)",
						q, s, pathMode, sc1, h1, ok1, sc2, h2, ok2)
				}
			}
		}
	}
	// 未命中时 Match / MatchPath 零分配（延迟分配 hits）
	miss := New("zzq")
	for _, s := range []string{"src/MyComponent.tsx", "UPPER_CASE/FILE_NAME.GO", "docs/架构.md"} {
		name := nameAt(s)
		if n := testing.AllocsPerRun(20, func() {
			if _, _, ok := miss.Match(s, name); ok {
				t.Fatal("不该命中")
			}
		}); n != 0 {
			t.Errorf("Match 未命中 %q 分配了 %v 次", s, n)
		}
		if n := testing.AllocsPerRun(20, func() {
			if _, _, ok := miss.MatchPath(s, name); ok {
				t.Fatal("不该命中")
			}
		}); n != 0 {
			t.Errorf("MatchPath 未命中 %q 分配了 %v 次", s, n)
		}
	}
	// 大写 ASCII 文件名上 ScorePath 零分配（不再 strings.ToLower 分配）
	for _, c := range []struct {
		q, s string
	}{
		{"readme", "README.md"},
		{"mycomp", "src/MyComponent.tsx"},
		{"file_name", "UPPER_CASE/FILE_NAME.GO"},
		{"foobar", "src/a1_b2/FooBar.go"},
	} {
		p := New(c.q)
		name := nameAt(c.s)
		if n := testing.AllocsPerRun(20, func() {
			if _, ok := p.ScorePath(c.s, name); !ok {
				t.Fatal("应该命中")
			}
		}); n != 0 {
			t.Errorf("ScorePath(%q, %q) 分配了 %v 次", c.q, c.s, n)
		}
		if n := testing.AllocsPerRun(20, func() {
			if _, ok := p.Score(c.s, name); !ok {
				t.Fatal("应该命中")
			}
		}); n != 0 {
			t.Errorf("Score(%q, %q) 分配了 %v 次", c.q, c.s, n)
		}
		bs := []byte(c.s)
		if n := testing.AllocsPerRun(20, func() {
			if _, ok := p.ScorePathBytes(bs, name); !ok {
				t.Fatal("应该命中")
			}
		}); n != 0 {
			t.Errorf("ScorePathBytes(%q, %q) 分配了 %v 次", c.q, c.s, n)
		}
		dst := make([]int, 0, 16)
		if n := testing.AllocsPerRun(20, func() {
			var ok bool
			if _, dst, ok = p.MatchInto(c.s, name, dst[:0]); !ok {
				t.Fatal("应该命中")
			}
		}); n != 0 {
			t.Errorf("MatchInto(%q, %q) 分配了 %v 次", c.q, c.s, n)
		}
	}
}

// 验证 256 字节无分支 charClass 词界表在所有 128×128 ASCII 字节对上与 boundary 完全一致。
func TestBoundaryASCIIExhaustive(t *testing.T) {
	for a := range 128 {
		for b := range 128 {
			if got, want := boundaryASCII(byte(a), byte(b)), boundary(rune(a), rune(b)); got != want {
				t.Fatalf("boundaryASCII(%q, %q) = %v, want %v", byte(a), byte(b), got, want)
			}
		}
	}
}

// 验证 ASCII 快路径与 Unicode 通用路径在特殊边界（单字、点文件、双点、非斜杠 name、Kelvin 符号 K、NFD、空查询等）完全等价。
func TestScoreAndMatchEdgeCases(t *testing.T) {
	queries := []string{"", "a", "k", "ak", "ab", ".foo", "a.", "file", "cafe", "café", "文件"}
	targets := []string{
		"",
		"a",
		"a.",
		"a..",
		".foo",
		".foo.bar",
		"k/K",
		"k/aK",
		"k/a.K",
		"k/K.go",
		"ab/cd/ef",
		"ab/中",
		"a/b/中",
		"中文/ab.go",
		"src/café.swift",
		"src/CAFÉ.swift",
		"中文/文件树.md",
	}
	for _, q := range queries {
		p := New(q)
		dst := make([]int, 0, 16)
		for _, s := range targets {
			names := []int{-1, 0, nameAt(s), len(s)}
			if len(s) > 2 {
				names = append(names, 2)
			}
			for _, name := range names {
				// 非路径模式：与通用 Unicode 路径（不改 p.wide，保持 toNFC 语义）逐项对照
				scM, hM, okM := p.Match(s, name)
				var scU int
				var hU []int
				var okU bool
				if !p.Empty() {
					scU, hU, okU = p.matchUnicode(s, name, false, nil)
				} else {
					okU = true
				}
				if okM != okU || scM != scU || !slices.Equal(hM, hU) {
					t.Errorf("Match q=%q s=%q name=%d: got=(%d,%v,%v) want=(%d,%v,%v)", q, s, name, scM, hM, okM, scU, hU, okU)
				}
				scS, okS := p.Score(s, name)
				if okS != okU || scS != scU {
					t.Errorf("Score q=%q s=%q name=%d: got=(%d,%v) want=(%d,%v)", q, s, name, scS, okS, scU, okU)
				}
				if !p.Empty() {
					if scSU, okSU := p.scoreUnicode(s, name, false); okSU != okU || scSU != scU {
						t.Errorf("scoreUnicode q=%q s=%q name=%d: got=(%d,%v) want=(%d,%v)", q, s, name, scSU, okSU, scU, okU)
					}
				}
				scI, hI, okI := p.MatchInto(s, name, dst[:0])
				if okI != okU || scI != scU || !slices.Equal(hI, hU) {
					t.Errorf("MatchInto q=%q s=%q name=%d: got=(%d,%v,%v) want=(%d,%v,%v)", q, s, name, scI, hI, okI, scU, hU, okU)
				}
				// 路径模式
				scMP, hMP, okMP := p.MatchPath(s, name)
				var scUP int
				var hUP []int
				var okUP bool
				if !p.Empty() {
					scUP, hUP, okUP = p.matchUnicode(s, name, true, nil)
				} else {
					okUP = true
				}
				if okMP != okUP || scMP != scUP || !slices.Equal(hMP, hUP) {
					t.Errorf("MatchPath q=%q s=%q name=%d: got=(%d,%v,%v) want=(%d,%v,%v)", q, s, name, scMP, hMP, okMP, scUP, hUP, okUP)
				}
				scSP, okSP := p.ScorePath(s, name)
				if okSP != okUP || scSP != scUP {
					t.Errorf("ScorePath q=%q s=%q name=%d: got=(%d,%v) want=(%d,%v)", q, s, name, scSP, okSP, scUP, okUP)
				}
				scSB, okSB := p.ScorePathBytes([]byte(s), name)
				if okSB != okUP || scSB != scUP {
					t.Errorf("ScorePathBytes q=%q s=%q name=%d: got=(%d,%v) want=(%d,%v)", q, s, name, scSB, okSB, scUP, okUP)
				}
			}
		}
	}
	// 空切片与 nil 切片的 ScorePathBytes
	if sc, ok := New("a").ScorePathBytes(nil, 0); ok || sc != 0 {
		t.Errorf("nil ScorePathBytes = (%d, %v)", sc, ok)
	}
	if sc, ok := New("").ScorePathBytes(nil, 0); !ok || sc != 0 {
		t.Errorf("empty query ScorePathBytes = (%d, %v)", sc, ok)
	}
}
