package app

import (
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是输行号、挑符号时的预看：编辑器跟着面板里选着的那一项滚过去、标出那一行（docs.Doc.Peek），光标、选中的字、
// ‹ › 都不动。回车才真的跳；Esc、点外面、换了找法都滚回去。

// palettePeek 是正预看着的；d 为 nil 是没在预看。
type palettePeek struct {
	d    *docs.Doc
	line int
	back int // 预看以前光标在第几行（从 0 起）；那时光标不在眼前为 -1
}

// syncPeek 让编辑器跟上面板选着的那一项。面板开着时每帧调。
func (pa PaletteMod) syncPeek() {
	p := pa.st()
	d, line := pa.peekAt()
	if d == p.peek.d && (d == nil || line == p.peek.line) {
		return
	}
	back := -1
	if d != nil {
		back = pa.peekBack(d)
	}
	if p.peek.d != d {
		pa.endPeek(true)
	}
	if d != nil {
		p.peek = palettePeek{d: d, line: line, back: back}
		d.Peek(line)
	}
}

// peekAt 是现在该预看哪个标签的第几行（从 0 起），没有为 nil：":行号"，和 "@" 里选着的符号——刚打开、没敲字也没挪过
// 选中时不算，那是光标所在的符号，本来就在这儿。
func (pa PaletteMod) peekAt() (*docs.Doc, int) {
	p := pa.st()
	if p.Mode() != PaletteNormal || p.Sel < 0 || p.Sel >= len(p.Items) {
		return nil, 0
	}
	q := p.query()
	switch it := &p.Items[p.Sel]; {
	case it.Kind == ItemLine, it.Kind == ItemSymbol && q[:1] == "@" && (p.moved || strings.TrimSpace(q) != "@"):
		return pa.a.Ed().CurrentDoc(), it.jump.Line
	}
	return nil, 0
}

// peekBack 是 d 预看以前光标在第几行，那时不在眼前（或没有光标）为 -1。
func (pa PaletteMod) peekBack(d *docs.Doc) int {
	if pk := pa.st().peek; pk.d == d {
		return pk.back
	}
	c, ok := d.Cursor()
	if d.Previewing() {
		return -1 // 光标在看不见的源码里
	}
	if first, last := d.VisibleLines(); !ok || c.Line < first || c.Line > last {
		return -1
	}
	return c.Line
}

// endPeek 收掉预看；back 是滚回原处，不滚回就是留在那里（马上要跳过去）。
func (pa PaletteMod) endPeek(back bool) {
	if pk := &pa.st().peek; pk.d != nil {
		pk.d.PeekEnd(back)
		*pk = palettePeek{}
	}
}

// peekNote 是跳到第 line 行（写成 at）的那一项下面的说明：编辑器已经滚过去了，回车、Esc 各是什么。
func (pa PaletteMod) peekNote(d *docs.Doc, line int, at string) string {
	if !d.CanPeek() {
		return ""
	}
	if d.Previewing() { // 预览滚过去了；要去的是源码的一行
		return i18n.Tf("%s · 回车切到源码，Esc 回到原处", at)
	}
	switch back := pa.peekBack(d); back {
	case line:
		return ""
	case -1:
		return i18n.Tf("%s · 回车留在这里，Esc 回到原处", at)
	default:
		return i18n.Tf("%s · 回车留在这里，Esc 回到第 %d 行", at, back+1)
	}
}
