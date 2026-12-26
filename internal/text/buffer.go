package text

import (
	"io"

	"github.com/egoist/mygo/ui/editor"
)

// Buffer 是一份可以改、能撤销的文字（换行一律存成 \n，写出时按原来的换行写回）。
// 现在底下是 mygo 的 editor.Buffer：Buffer 只包一层指针，方法一一转过去，不另存、不复制正文；
// 换成 Grove 自己的缓冲区时只改这个文件。nil 的 *Buffer 读起来是空文字。
type Buffer struct {
	b   *editor.Buffer
	log journal // 最近改了哪几处（Snapshot.Since）
}

// NewBuffer 建一个内容是 s 的缓冲区（s 就是“存过的”那份）。
func NewBuffer(s string) *Buffer {
	b := &Buffer{b: editor.NewBuffer(s)}
	b.log.from = b.b.Version()
	b.b.OnEdit(b.log.note)
	return b
}

// none 是 nil 的 *Buffer 读起来的那份空文字。
var none = editor.NewBuffer("")

// eb 是读底下的哪个 mygo 缓冲区：b 是 nil（或零值）时是 none，mygo 自己只有一半的读方法认 nil。
func (b *Buffer) eb() *editor.Buffer {
	if b == nil || b.b == nil {
		return none
	}
	return b.b
}

// LineEnding 是多数行用的换行（\r\n、\r 或 \n）。
func (b *Buffer) LineEnding() string { return b.eb().LineEnding() }

// SetLineEnding 把每一行的换行都换成 ending（不算一步撤销；之后到存盘前算改过）。
func (b *Buffer) SetLineEnding(ending string) { b.b.SetLineEnding(ending) }

// Snapshot 是现在这一版文字，之后缓冲区再改它也不变，哪个 goroutine 都能读。
func (b *Buffer) Snapshot() Snapshot { return Snapshot{b.eb().Snapshot(), b} }

// String 是全文。
func (b *Buffer) String() string { return b.eb().String() }

// WriteTo 把全文写到 w，每行用它自己的换行。
func (b *Buffer) WriteTo(w io.Writer) (int64, error) { return b.eb().WriteTo(w) }

// Len 是全文的字节数。
func (b *Buffer) Len() int { return b.eb().Len() }

// LineCount 是行数（换行数加一）。
func (b *Buffer) LineCount() int { return b.eb().LineCount() }

// Line 是第 i 行（不带换行）。
func (b *Buffer) Line(i int) string { return b.eb().Line(i) }

// Slice 是 [start, end) 这几个字节。
func (b *Buffer) Slice(start, end int) string { return b.eb().Slice(start, end) }

// Pos 是字节偏移 offset 的行列。
func (b *Buffer) Pos(offset int) Pos { return Pos(b.eb().Pos(offset)) }

// Offset 是 p 的字节偏移（列超出那行时取行尾）。
func (b *Buffer) Offset(p Pos) int { return b.eb().Offset(editor.Pos(p)) }

// Version 每改一次文字就变。
func (b *Buffer) Version() uint64 { return b.eb().Version() }

// Language 是缓冲区的语言，纯文本是 nil。
func (b *Buffer) Language() *Language { return b.eb().Language() }

// LanguageName 是缓冲区语言的名字（"Go"、"Markdown"……），纯文本是 ""。
func (b *Buffer) LanguageName() string { return LanguageName(b.Language()) }

// SetLanguage 设语言（高亮、注释、括号、缩进跟着它）；nil 是纯文本。
func (b *Buffer) SetLanguage(l *Language) { b.b.SetLanguage(l) }

// Modified 是文字（或换行）和存过的那份不一样。
func (b *Buffer) Modified() bool { return b.eb().Modified() }

// MarkSaved 把现在的文字记成存过的。
func (b *Buffer) MarkSaved() { b.b.MarkSaved() }

// Reset 换掉全文并清空撤销记录（像重新读了文件），也记成存过的。
func (b *Buffer) Reset(s string) { b.b.Reset(s) }

// Set 把全文换成 s，一步撤销。
func (b *Buffer) Set(s string) { b.b.Set(s) }

// SetRaw 和 Set 一样把全文换成 s，每行的换行也照 s 里的（Set 让新换行跟着原来那几行的）。
func (b *Buffer) SetRaw(s string) {
	b.b.EditWithLineEndings(mygoEdits([]Edit{{Start: 0, End: b.Len(), Text: s}})...)
}

// Edit 按改动前的偏移一次改几处，一步撤销。
func (b *Buffer) Edit(edits ...Edit) { b.b.Edit(mygoEdits(edits)...) }

// EditJoined 和 Edit 一样改，但并进上一次改动的那步撤销；那步已经撤销过、重做过就另起一步。
func (b *Buffer) EditJoined(edits ...Edit) { b.b.EditJoined(mygoEdits(edits)...) }

// CanUndo、CanRedo 是还有没有可撤销、可重做的一步。
func (b *Buffer) CanUndo() bool { return b.eb().CanUndo() }
func (b *Buffer) CanRedo() bool { return b.eb().CanRedo() }

// Undo 撤销一步，没有可撤的返回 false。
func (b *Buffer) Undo() bool { return b.b.Undo() }

// Redo 重做一步，没有可重做的返回 false。
func (b *Buffer) Redo() bool { return b.b.Redo() }

// Snapshot 是缓冲区某一版的文字，不会再变；哪个 goroutine 都能读。零值是空文字。
type Snapshot struct {
	s editor.Snapshot
	b *Buffer // 哪个缓冲区的
}

// Zero 是这份快照是零值，不是哪个缓冲区的。
func (s Snapshot) Zero() bool { return s.b == nil }

// Is 是这份快照就是缓冲区 b 现在的样子。
func (s Snapshot) Is(b *Buffer) bool { return s.b == b && s.Version() == b.Version() }

// Version 是这份快照对着的缓冲区版本。
func (s Snapshot) Version() uint64 { return s.s.Version() }

// Len、LineCount、String 是字节数、行数、全文。
func (s Snapshot) Len() int       { return s.s.Len() }
func (s Snapshot) LineCount() int { return s.s.LineCount() }
func (s Snapshot) String() string { return s.s.String() }

// Line 是第 i 行（不带换行）。
func (s Snapshot) Line(i int) string { return s.s.Line(i) }

// LineStart、LineEnd 是第 i 行开头、结尾（换行之前）的字节。
func (s Snapshot) LineStart(i int) int { return s.s.LineStart(i) }
func (s Snapshot) LineEnd(i int) int   { return s.s.LineEnd(i) }

// LineOf 是字节 offset 所在的行。
func (s Snapshot) LineOf(offset int) int { return s.s.LineOf(offset) }

// Slice 是 [start, end) 这几个字节。
func (s Snapshot) Slice(start, end int) string { return s.s.Slice(start, end) }

// Chunks 一块块把 [start, end) 交给 fn（不复制），fn 返回 false 就停。
func (s Snapshot) Chunks(start, end int, fn func(text string) bool) { s.s.Chunks(start, end, fn) }

// WriteTo 把全文写到 w，每行用它自己的换行。
func (s Snapshot) WriteTo(w io.Writer) (int64, error) { return s.s.WriteTo(w) }

// LanguageName 是语言的名字，nil（纯文本）是 ""。
func LanguageName(l *Language) string {
	if l == nil {
		return ""
	}
	return l.Name
}

// LanguageIndent 是语言的文件惯用的缩进：宽度（0 为没说）、是不是用 Tab；l 是 nil 时 ok 为 false。
func LanguageIndent(l *Language) (size int, tabs, ok bool) {
	if l == nil {
		return 0, false, false
	}
	return l.TabSize, l.HardTabs, true
}
