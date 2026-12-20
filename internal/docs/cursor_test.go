package docs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// 状态栏的行列：列按字数（中文一个字算一列，Tab 算一个），选中的字数按 rune（跨行的换行算一个），几处选区。
func TestCursorInfo(t *testing.T) {
	d := &Doc{Kind: File, Document: &Document{Title: "a.txt", Buf: text.NewBuffer("中文\tab\n第二行\n")}}
	at := len("中文\ta")
	d.Select(at, at)
	if line, col, sels, chars := d.CursorInfo(); line != 1 || col != 5 || sels != 1 || chars != 0 {
		t.Errorf("光标：%d %d %d %d", line, col, sels, chars)
	}
	d.Select(len("中"), len("中文\tab\n第"))
	if line, col, sels, chars := d.CursorInfo(); line != 2 || col != 2 || sels != 1 || chars != 6 {
		t.Errorf("跨行选中：%d %d %d %d", line, col, sels, chars)
	}
	d.SetSelections(text.Selection{Anchor: 0, Head: len("中")}, text.Selection{Anchor: at, Head: at})
	if line, col, sels, chars := d.CursorInfo(); line != 1 || col != 5 || sels != 2 || chars != 1 {
		t.Errorf("两处：%d %d %d %d", line, col, sels, chars)
	}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "x"}) // 内容变了重算
	if _, col, _, _ := d.CursorInfo(); col != 6 {
		t.Errorf("改了以后列 %d", col)
	}
}

// 换了缓冲区（大文件重读、用别的编码重新打开）：新的缓冲区版本也从 0 起，光标的字节位置没变、前面的字变了，行列要重算。
func TestCursorInfoNewBuffer(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "a.txt")
	read := func(d *Doc, s string) {
		if err := os.WriteFile(abs, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if !d.ApplyFile(d.Start(), ReadFileText(abs, "", "", true, "")) {
			t.Fatal("ApplyFile 丢了结果")
		}
	}
	d := NewPath(abs)
	read(d, "éé x\n第二行\n")
	d.Select(5, 5)
	if line, col, _, _ := d.CursorInfo(); line != 1 || col != 4 {
		t.Fatalf("光标在 éé 和空格后面：%d 行 %d 列", line, col)
	}
	buf := d.Buf
	read(d, "abcd x\n第二行\n")
	if d.Buf == buf || d.Buf.Version() != buf.Version() || d.Caret() != 5 {
		t.Fatalf("该是新的缓冲区、同一个版本号、光标还在第 5 个字节：%v %d %d", d.Buf != buf, d.Buf.Version(), d.Caret())
	}
	if line, col, _, _ := d.CursorInfo(); line != 1 || col != 6 {
		t.Errorf("换了缓冲区后光标在 abcd 和空格后面，是 %d 行 %d 列，应是 1 行 6 列", line, col)
	}
}

// 缩进换算：Tab 对齐到 size 的整数倍，凑不满一格的留成空格。
func TestReindent(t *testing.T) {
	for _, c := range []struct {
		lead   string
		size   int
		toTabs bool
		want   string
	}{
		{"\t", 4, false, "    "},
		{"  \t", 4, false, "    "},
		{"\t  ", 2, false, "    "},
		{"      ", 4, true, "\t  "},
		{"    \t", 4, true, "\t\t"},
		{"\t", 8, true, "\t"},
	} {
		if got := Reindent(c.lead, c.size, c.toTabs); got != c.want {
			t.Errorf("Reindent(%q, %d, %v) = %q，应为 %q", c.lead, c.size, c.toTabs, got, c.want)
		}
	}
}

// 换行：换成 CRLF 算改过（mygo 的 SetLineEnding 不动版本），换回来不算，混着的统一了算；大文件选语言也走后台高亮。
func TestEOLAndLang(t *testing.T) {
	d := &Doc{Kind: File, Document: &Document{Title: "a.txt", Buf: text.NewBuffer("a\nb\n")}}
	d.SetEOL("\r\n")
	if !d.Modified() || d.Buf.LineEnding() != "\r\n" {
		t.Fatal("换成 CRLF 应算改过")
	}
	d.SetEOL("\n")
	if d.Modified() {
		t.Fatal("换回 LF 不算改过")
	}
	// 混着换行的文件：多数行是 CRLF，选 CRLF 也把那一行 LF 换过来，算改过
	m := &Doc{Kind: File, Document: &Document{Title: "m.txt", Buf: text.NewBuffer("a\r\nb\nc\r\n")}}
	if m.Buf.LineEnding() != "\r\n" || m.Modified() {
		t.Fatal("混着换行的文件刚打开")
	}
	m.SetEOL("\r\n")
	if !m.Modified() {
		t.Fatal("混着换行的文件统一成 CRLF 应算改过")
	}
	d.Big = true
	d.SetLang("Go")
	if l := d.Buf.Language(); l == nil || l.Name != "Go" {
		t.Errorf("大文件选 Go：%+v", l)
	}
	d.SetLang("没有这种语言")
	if d.Lang != "" || d.Buf.Language() != nil {
		t.Errorf("不认识的语言回到按文件名：%q", d.Lang)
	}
}
