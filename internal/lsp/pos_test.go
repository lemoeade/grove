package lsp

import (
	"math"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

func TestStringText(t *testing.T) {
	cases := []struct {
		s      string
		lines  int
		starts []int
		ends   []int
	}{
		{"", 1, []int{0}, []int{0}},
		{"a", 1, []int{0}, []int{1}},
		{"a\n", 2, []int{0, 2}, []int{1, 2}},
		{"ab\ncd\n\nef", 4, []int{0, 3, 6, 7}, []int{2, 5, 6, 9}},
	}
	for _, tc := range cases {
		tx := TextOf(tc.s)
		if tx.LineCount() != tc.lines {
			t.Fatalf("%q: LineCount = %d, want %d", tc.s, tx.LineCount(), tc.lines)
		}
		for i := range tc.starts {
			if tx.LineStart(i) != tc.starts[i] || tx.LineEnd(i) != tc.ends[i] {
				t.Fatalf("%q line %d: [%d,%d], want [%d,%d]", tc.s, i, tx.LineStart(i), tx.LineEnd(i), tc.starts[i], tc.ends[i])
			}
			for off := tc.starts[i]; off <= tc.ends[i]; off++ {
				if tx.LineOf(off) != i {
					t.Fatalf("%q: LineOf(%d) = %d, want %d", tc.s, off, tx.LineOf(off), i)
				}
			}
		}
	}
}

func TestPositions(t *testing.T) {
	type c struct {
		off   int
		utf16 Position
		utf8  Position
	}
	cases := []struct {
		name string
		text string
		pts  []c
	}{
		{"ASCII", "hello\nworld", []c{
			{0, Position{0, 0}, Position{0, 0}},
			{5, Position{0, 5}, Position{0, 5}},
			{6, Position{1, 0}, Position{1, 0}},
			{11, Position{1, 5}, Position{1, 5}},
		}},
		{"中日韩", "中文ab\n한국", []c{
			{3, Position{0, 1}, Position{0, 3}},
			{6, Position{0, 2}, Position{0, 6}},
			{8, Position{0, 4}, Position{0, 8}},
			{9, Position{1, 0}, Position{1, 0}},
			{15, Position{1, 2}, Position{1, 6}},
		}},
		{"emoji 代理对", "a😀b👍🏽\n", []c{
			{1, Position{0, 1}, Position{0, 1}},
			{5, Position{0, 3}, Position{0, 5}},
			{6, Position{0, 4}, Position{0, 6}},
			{10, Position{0, 6}, Position{0, 10}},
			{14, Position{0, 8}, Position{0, 14}},
			{15, Position{1, 0}, Position{1, 0}},
		}},
		{"U+FFFD 和坏字节", "�x\xffy", []c{
			{3, Position{0, 1}, Position{0, 3}},
			{4, Position{0, 2}, Position{0, 4}},
			{5, Position{0, 3}, Position{0, 5}},
			{6, Position{0, 4}, Position{0, 6}},
		}},
		{"最后一行没有换行", "ab\ncd", []c{
			{5, Position{1, 2}, Position{1, 2}},
		}},
		{"空行", "\n\n", []c{
			{1, Position{1, 0}, Position{1, 0}},
			{2, Position{2, 0}, Position{2, 0}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tx := TextOf(tc.text)
			for _, p := range tc.pts {
				if got := ToPos(tx, p.off, UTF16); got != p.utf16 {
					t.Errorf("ToPos(%d, utf-16) = %v, want %v", p.off, got, p.utf16)
				}
				if got := ToPos(tx, p.off, UTF8); got != p.utf8 {
					t.Errorf("ToPos(%d, utf-8) = %v, want %v", p.off, got, p.utf8)
				}
				if got := ToOff(tx, p.utf16, UTF16); got != p.off {
					t.Errorf("ToOff(%v, utf-16) = %d, want %d", p.utf16, got, p.off)
				}
				if got := ToOff(tx, p.utf8, UTF8); got != p.off {
					t.Errorf("ToOff(%v, utf-8) = %d, want %d", p.utf8, got, p.off)
				}
			}
		})
	}
}

func TestPositionClamp(t *testing.T) {
	tx := TextOf("a😀b\n中\nlast")
	cases := []struct {
		name string
		pos  Position
		enc  Encoding
		want int
	}{
		{"列超过行尾", Position{0, 100}, UTF16, 6},
		{"列超过行尾 utf-8", Position{1, 100}, UTF8, 10},
		{"最后一行列超过", Position{2, 99}, UTF16, 15},
		{"行超过末尾", Position{9, 0}, UTF16, 15},
		{"负的行", Position{-1, 3}, UTF16, 0},
		{"负的列", Position{1, -4}, UTF16, 7},
		{"代理对中间退到开头", Position{0, 2}, UTF16, 1},
		{"utf-8 多字节中间退到开头", Position{0, 3}, UTF8, 1},
		{"utf-8 中文中间", Position{1, 2}, UTF8, 7},
	}
	for _, tc := range cases {
		if got := ToOff(tx, tc.pos, tc.enc); got != tc.want {
			t.Errorf("%s: ToOff(%v, %s) = %d, want %d", tc.name, tc.pos, tc.enc, got, tc.want)
		}
	}
	if got := ToPos(tx, -5, UTF16); got != (Position{0, 0}) {
		t.Errorf("ToPos(-5) = %v", got)
	}
	if got := ToPos(tx, 1000, UTF16); got != (Position{2, 4}) {
		t.Errorf("ToPos(1000) = %v", got)
	}
}

func TestFileURI(t *testing.T) {
	cases := []struct {
		path string
		uri  DocumentURI
	}{
		{"/a/b.go", "file:///a/b.go"},
		{"/a b/c#d?.go", "file:///a%20b/c%23d%3F.go"},
		{"/仓库/文件.go", "file:///%E4%BB%93%E5%BA%93/%E6%96%87%E4%BB%B6.go"},
		{"/x/../y/./z.ts", "file:///y/z.ts"},
	}
	for _, tc := range cases {
		if got := FileURI(tc.path); got != tc.uri {
			t.Errorf("FileURI(%q) = %q, want %q", tc.path, got, tc.uri)
		}
		p, ok := FileURI(tc.path).Path()
		if want := cleanPath(tc.path); !ok || p != want {
			t.Errorf("Path(%q) = %q %v, want %q", FileURI(tc.path), p, ok, want)
		}
	}
	for _, u := range []DocumentURI{"untitled:Untitled-1", "https://example.com/a.go", "file://otherhost/a.go", "file:relative.go", "%%bad"} {
		if p, ok := u.Path(); ok {
			t.Errorf("Path(%q) = %q, want not ok", u, p)
		}
	}
	for _, u := range []DocumentURI{"file://localhost/a/b.go", "FILE:///a/b.go", "file:///a/b%2Ego"} {
		if p, ok := u.Path(); !ok || p != "/a/b.go" {
			t.Errorf("Path(%q) = %q %v", u, p, ok)
		}
	}
}

func cleanPath(p string) string {
	if p == "/x/../y/./z.ts" {
		return "/y/z.ts"
	}
	return p
}

// TestPosMapper：一份文本上连着换算很多位置（从前往后、从后往前、同一行里来回、越界）和每次从头换算一样；字符串、
// 带 CRLF 判断的磁盘内容、编辑器的快照给的结果一样，有坏字节时也是。
func TestPosMapper(t *testing.T) {
	// 1 字节 ASCII、2 字节 é、3 字节 CJK、4 字节 emoji / 修饰符、非法字节
	sample := "aé中😀b\n" +
		"👍🏽中文é😀x\n" +
		"\xe4abc\n" +
		"\xe4\xf0\x9f\x98\x80abc\n" +
		"\xf0\x9f\x98\x80a\n" +
		"end\xf0\x9f"
	ref := TextOf(sample)
	variants := []struct {
		name string
		tx   Text
	}{
		{"StringText", ref},
		{"contentText", newContentText(sample)},
		{"ropeSnapshot", text.NewBuffer(sample).Snapshot()},
	}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			for _, enc := range []Encoding{UTF8, UTF16} {
				// 1. ToPos 全偏移核对
				for off := 0; off <= len(sample); off++ {
					if off < len(sample) && !utf8.RuneStart(sample[off]) {
						continue
					}
					want := ToPos(ref, off, enc)
					if got := ToPos(v.tx, off, enc); got != want {
						t.Fatalf("%s ToPos(%d) = %v, want %v", enc, off, got, want)
					}
				}
				// 2. ToOff 与 PosMapper 顺序 + 逆序全核对
				pmFwd := NewPosMapper(v.tx, enc)
				pmRev := NewPosMapper(v.tx, enc)
				var all []Position
				for l := -1; l <= ref.LineCount()+1; l++ {
					for ch := -1; ch <= 25; ch++ {
						all = append(all, Position{Line: l, Character: ch})
					}
					all = append(all, Position{Line: l, Character: math.MaxInt})
				}
				for _, p := range all {
					wantOff := ToOff(ref, p, enc)
					wantLine := ref.LineOf(wantOff)
					wantCol := wantOff - ref.LineStart(wantLine)
					if got := ToOff(v.tx, p, enc); got != wantOff {
						t.Fatalf("%s ToOff(%v) = %d, want %d", enc, p, got, wantOff)
					}
					if got := pmFwd.ToOff(p); got != wantOff {
						t.Fatalf("%s PosMapper.ToOff(%v) = %d, want %d", enc, p, got, wantOff)
					}
					gotOff, gotLine, gotCol := pmFwd.ToOffLineCol(p)
					if gotOff != wantOff || gotLine != wantLine || gotCol != wantCol {
						t.Fatalf("%s PosMapper.ToOffLineCol(%v) = (%d,%d,%d), want (%d,%d,%d)",
							enc, p, gotOff, gotLine, gotCol, wantOff, wantLine, wantCol)
					}
				}
				for i := len(all) - 1; i >= 0; i-- {
					p := all[i]
					wantOff := ToOff(ref, p, enc)
					wantLine := ref.LineOf(wantOff)
					wantCol := wantOff - ref.LineStart(wantLine)
					gotOff, gotLine, gotCol := pmRev.ToOffLineCol(p)
					if gotOff != wantOff || gotLine != wantLine || gotCol != wantCol {
						t.Fatalf("%s 逆序 PosMapper(%v) = (%d,%d,%d), want (%d,%d,%d)",
							enc, p, gotOff, gotLine, gotCol, wantOff, wantLine, wantCol)
					}
				}
			}
		})
	}
}

// TestPosMapperLongLine：压成一行的文件里一批位置在行里来回跳（符号的范围和名字、换同一段的补全项、没排序的诊断）。
// UTF-16 的列要一个个字符数，往回跳的不能每个都从行首数起：1 MB 的一行上一远一近换 4000 对，从行首数要读 4 GB（好几秒），
// 该是几毫秒。结果和 column 从行首数的一样：落在代理对中间、坏字节、越界、负数都是。
func TestPosMapperLongLine(t *testing.T) {
	// 结果：1–4 字节的字符、肤色修饰符、坏字节混着的一行，列有随机跳的、有挨着上一个的
	line := strings.Repeat("ab中😀é\xe4x👍🏽\xf0\x9f", 400)
	doc := "头\n" + line + "\n尾"
	_, cols := column(line, math.MaxInt, UTF16)
	for name, tx := range map[string]Text{"StringText": TextOf(doc), "ropeSnapshot": text.NewBuffer(doc).Snapshot()} {
		m := NewPosMapper(tx, UTF16)
		rng := rand.New(rand.NewSource(3))
		ch := 0
		for i := range 1500 {
			if i%3 == 0 {
				ch = rng.Intn(cols+40) - 20
			} else {
				ch += rng.Intn(9) - 4
			}
			want, _ := column(line, ch, UTF16)
			off, ln, col := m.ToOffLineCol(Position{Line: 1, Character: ch})
			if off != len("头\n")+want || ln != 1 || col != want {
				t.Fatalf("%s 第 %d 个：第 %d 列换成 (%d,%d,%d)，该是行里第 %d 个字节", name, i, ch, off, ln, col, want)
			}
		}
		// 换一行再回来：上一行记下的不能用到这一行
		if off := m.ToOff(Position{Line: 2, Character: 1}); off != len(doc) {
			t.Fatalf("%s：换到最后一行是 %d，该是 %d", name, off, len(doc))
		}
		want, _ := column(line, cols-3, UTF16)
		if off := m.ToOff(Position{Line: 1, Character: cols - 3}); off != len("头\n")+want {
			t.Fatalf("%s：换回来是 %d，该是 %d", name, off, len("头\n")+want)
		}
	}

	// 花的工夫
	const n, pairs = 350000, 4000
	m := NewPosMapper(TextOf(strings.Repeat("中", n)), UTF16)
	start := testutil.CPUTime(t) // 不用墙上时间：机器忙时等核的那段会算进来
	for i := range pairs {
		far, near := n-1-i, i
		if off := m.ToOff(Position{Character: far}); off != 3*far {
			t.Fatalf("第 %d 列换成 %d，该是 %d", far, off, 3*far)
		}
		if off := m.ToOff(Position{Character: near}); off != 3*near {
			t.Fatalf("第 %d 列换成 %d，该是 %d", near, off, 3*near)
		}
	}
	el := testutil.CPUTime(t) - start
	t.Logf("1 MB 的一行上来回换 %d 对位置：%v", pairs, el)
	if budget := testutil.Budget(300 * time.Millisecond); el > budget {
		t.Fatalf("1 MB 的一行上来回换 %d 对位置花了 %v，超过预算 %v：往回跳的是不是又从行首数起了", pairs, el, budget)
	}
}

// TestFileURIASCII：路径里每个 ASCII 字符（含要转义的 %、?、#、空格）和 . ..、重复的 / 等换成 URI 再换回来都对得上。
func TestFileURIASCII(t *testing.T) {
	paths := []string{
		"/",
		"/a",
		"/a/b.go",
		"/a/b/",
		"/a//b",
		"/a/./b",
		"/a/../b",
		"/a/.",
		"/a/..",
		"/a/.env",
		"/a/..foo",
		"/a/node_modules/@types/node/index.d.ts",
		"/a/[id].ts",
		"/a/b?q=1#h",
		"/a/b%20c",
		"/a/b\\c",
	}
	for b := 1; b < 128; b++ {
		paths = append(paths, "/a/p"+string(rune(b))+"q.go")
	}
	for _, p := range paths {
		got := FileURI(p)
		if strings.ContainsAny(string(got), " ?#\x01\x7f") {
			t.Fatalf("FileURI(%q) = %q：有没转义的字符", p, got)
		}
		back, ok := got.Path()
		wantBack := filepath.Clean(p)
		if filepath.Separator == '/' {
			if !ok || back != wantBack {
				t.Fatalf("Path(%q) = %q %v, want %q", got, back, ok, wantBack)
			}
		}
	}
}
