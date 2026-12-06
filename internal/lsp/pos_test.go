package lsp

import (
	"math"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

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

func TestPositionRoundTrip(t *testing.T) {
	s := "package main\n\n// 注释 😀 �\tx\nfunc 中() { return \"👩‍👩‍👧\" }\n"
	tx := TextOf(s)
	for off := 0; off <= len(s); off++ {
		if off < len(s) && !utf8.RuneStart(s[off]) {
			continue
		}
		for _, enc := range []Encoding{UTF8, UTF16} {
			p := ToPos(tx, off, enc)
			if back := ToOff(tx, p, enc); back != off {
				t.Fatalf("%s: off %d → %v → %d", enc, off, p, back)
			}
		}
	}
}

func TestPositionLongLine(t *testing.T) {
	line := strings.Repeat("中", 50000)
	tx := TextOf("x\n" + line)
	p := ToPos(tx, tx.Len(), UTF16)
	if p != (Position{1, 50000}) {
		t.Fatalf("got %v", p)
	}
	if off := ToOff(tx, Position{1, 25000}, UTF16); off != 2+25000*3 {
		t.Fatalf("got %d", off)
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

// TestPositionChunkBoundaries 验证 2/3/4 字节 UTF-8 字符及非法字节跨块边界时，
// ToOff / ToPos / PosMapper 与整串结果完全一致（含逐字节分块、精准劈开多字节字符、非 chunker 与超长行 rope）。
func TestPositionChunkBoundaries(t *testing.T) {
	// 覆盖 1 字节 ASCII、2 字节 é、3 字节 CJK、4 字节 emoji/修饰符、U+FFFD 与非法字节序列
	sample := "aé中😀b\n" +
		"👍🏽中文é😀x\n" +
		"\xe4abc\n" +
		"\xe4\xf0\x9f\x98\x80abc\n" +
		"\xf0\x9f\x98\x80a\n" +
		"end\xf0\x9f"
	ref := TextOf(sample)

	chunkBy := func(s string, step int) []string {
		var out []string
		for i := 0; i < len(s); i += step {
			out = append(out, s[i:min(len(s), i+step)])
		}
		return out
	}

	// 构造专门把 2/3/4 字节字符精准劈在边界上的分块列表
	exactSplit := func() []string {
		// sample 开头："a"(1) + "é"(2) + "中"(3) + "😀"(4) + "b\n"(2) = 12 字节
		// 分别切在 é 中间(2)、中第1/2字节后(4,5)、😀第1/2/3字节后(7,8,9)
		cuts := []int{0, 2, 4, 5, 7, 8, 9, 12, 14, 15, 17, 19, 21, 24, 29, 31, 35, 36, 37, 38, len(sample)}
		var out []string
		for i := 1; i < len(cuts); i++ {
			if cuts[i] > cuts[i-1] && cuts[i] <= len(sample) {
				out = append(out, sample[cuts[i-1]:cuts[i]])
			}
		}
		if cuts[len(cuts)-1] < len(sample) {
			out = append(out, sample[cuts[len(cuts)-1]:])
		}
		return out
	}

	variants := []struct {
		name string
		tx   Text
	}{
		{"StringText", ref},
		{"chunk1", ropeOf(chunkBy(sample, 1))},
		{"chunk2", ropeOf(chunkBy(sample, 2))},
		{"chunk3", ropeOf(chunkBy(sample, 3))},
		{"chunk5", ropeOf(chunkBy(sample, 5))},
		{"exactSplit", ropeOf(exactSplit())},
		{"sliceOnly", sliceOnly{ref}},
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

// TestPosMapperRopeLongLine 验证真实 rope Snapshot 上跨 4 KB 叶子长行、跳行、缓存替换与 nil/空文本的正确性。
func TestPosMapperRopeLongLine(t *testing.T) {
	// nil 与空文本不 panic
	nilPM := NewPosMapper(nil, UTF16)
	if off, l, c := nilPM.ToOffLineCol(Position{Line: 0, Character: 5}); off != 0 || l != 0 || c != 0 {
		t.Fatalf("nil PosMapper = (%d,%d,%d)", off, l, c)
	}
	emptyPM := NewPosMapper(TextOf(""), UTF16)
	if off, l, c := emptyPM.ToOffLineCol(Position{Line: 3, Character: 5}); off != 0 || l != 0 || c != 0 {
		t.Fatalf("empty PosMapper = (%d,%d,%d)", off, l, c)
	}

	// 构造 40 行 + 第 20 行 >10 KB 混排 emoji/CJK 的 rope 文档（跨越多个 4 KB 叶子）
	var sb strings.Builder
	for line := range 40 {
		if line == 20 {
			for k := range 220 {
				sb.WriteString("é中😀ab")
				if k%7 == 0 {
					sb.WriteString("👍🏽")
				}
			}
			sb.WriteByte('\n')
		} else {
			sb.WriteString("line_中文_😀_tail\n")
		}
	}
	s := sb.String()
	ref := TextOf(s)
	snap := text.NewBuffer(s).Snapshot()

	for _, enc := range []Encoding{UTF8, UTF16} {
		pm := NewPosMapper(snap, enc)
		// 顺序推进 + 同行多点 + 跳行 + 回跳触发 16 槽缓存替换
		probes := []Position{
			{0, 0}, {0, 7}, {1, 5}, {3, 8}, {10, 4},
			{20, 1}, {20, 2}, {20, 3}, {20, 500}, {20, 501}, {20, 1200}, {20, 1201}, {20, 2000}, {20, 500}, {20, 0},
			{21, 6}, {22, 9}, {38, 10}, {39, 99}, {40, 0}, {45, 3},
			{0, 5}, {16, 5}, {32, 5}, {0, 8},
		}
		for _, p := range probes {
			wantOff := ToOff(ref, p, enc)
			wantLine := ref.LineOf(wantOff)
			wantCol := wantOff - ref.LineStart(wantLine)
			gotOff, gotLine, gotCol := pm.ToOffLineCol(p)
			if gotOff != wantOff || gotLine != wantLine || gotCol != wantCol {
				t.Fatalf("%s rope PosMapper(%v) = (%d,%d,%d), want (%d,%d,%d)",
					enc, p, gotOff, gotLine, gotCol, wantOff, wantLine, wantCol)
			}
		}
	}
}

// TestFileURIFastPathExhaustive 逐个 ASCII 字符及边界路径对比 FileURI/Path 快速路径与 net/url 基准实现。
func TestFileURIFastPathExhaustive(t *testing.T) {
	refFileURI := func(abs string) DocumentURI {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Clean(abs))}
		return DocumentURI(u.String())
	}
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
		want := refFileURI(p)
		if got != want {
			t.Fatalf("FileURI(%q) = %q, want %q", p, got, want)
		}
		back, ok := got.Path()
		wantBack := filepath.Clean(p)
		if filepath.Separator == '/' {
			if !ok || back != wantBack {
				t.Fatalf("Path(%q) = %q %v, want %q", got, back, ok, wantBack)
			}
		}
	}
	if filepath.Separator == '/' {
		u := DocumentURI("file:///Users/dev/work/grove/internal/lsp/pos.go")
		if allocs := testing.AllocsPerRun(100, func() {
			if p, ok := u.Path(); !ok || p != "/Users/dev/work/grove/internal/lsp/pos.go" {
				t.Fatalf("unexpected %q %v", p, ok)
			}
		}); allocs != 0 {
			t.Fatalf("干净 Unix file:// URI 的 Path() 应零分配，实际 %.1f", allocs)
		}
	}
}
