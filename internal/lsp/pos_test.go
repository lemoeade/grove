package lsp

import (
	"strings"
	"testing"
	"unicode/utf8"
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
