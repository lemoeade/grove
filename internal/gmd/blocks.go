package gmd

import (
	"iter"
	"sort"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Blocks 是一个视图最外面那一层的块：预览拿它和源码对行（同步滚动、跳转、双击回到源码）。
type Blocks struct{ st *viewState }

// Block 是其中一块。能比较：源码改了、这一块还在就还是它。
type Block struct {
	st *viewState
	r  *blockRow
}

// ViewBlocks 和 View 一样，另外给出它的块。
func ViewBlocks[V wui.StringValue](src V, o *Options) (wui.Element, Blocks) {
	st := newStateWith(o)
	return st.view(stringReader(src)), Blocks{st}
}

// Here 是正在建的那一块（在 Options.Block、CodeBlock 这些钩子里调）。
func Here() Block {
	if building == nil {
		return Block{}
	}
	return Block{building, building.cur}
}

// All 是现在的块，从上到下。脚注不算：它们排在文末，和源码不是一个顺序。
func (b Blocks) All() iter.Seq[Block] {
	return func(yield func(Block) bool) {
		if b.st == nil {
			return
		}
		for _, r := range b.st.root.kids.Peek() {
			if !yield(Block{b.st, r}) {
				return
			}
		}
	}
}

// At 是管着源码里偏移 off 的那一块：从它开头到下一块开头之前。在第一块前面的算第一块，一块也没有时 ok 为 false。
func (b Blocks) At(off int) (Block, bool) {
	if b.st == nil {
		return Block{}, false
	}
	rows := b.st.root.kids.Peek()
	if len(rows) == 0 {
		return Block{}, false
	}
	i := sort.Search(len(rows), func(i int) bool { return rows[i].key.start > off }) - 1
	return Block{b.st, rows[max(i, 0)]}, true
}

// Heading 是 slug 为 name 的标题（GitHub 的算法）。
func (b Blocks) Heading(name string) (Block, bool) {
	if b.st == nil {
		return Block{}, false
	}
	i := b.st.headingNamed(name)
	if i < 0 {
		return Block{}, false
	}
	r := b.st.rowOfBlock(b.st.root, i)
	return Block{b.st, r}, r != nil
}

// Span 是这一块管着的源码：从它的开头到下一块的开头，最后一块到文末（last）。在绑定里读会跟着源码走。
func (b Block) Span() (start, next int, last bool) {
	b.st.synced.Get()
	d := b.st.doc
	start = b.r.key.start
	if b.r.i < d.Len() {
		if n := d.Block(b.r.i).Next; n < d.Len() {
			return start, d.Block(n).Start, false
		}
	}
	return start, len(d.Source()), true
}

// Element 是画着这一块的元素，Bounds 是它上次排版以后在窗口里的框（还没排过是空的）。
func (b Block) Element() wui.Element { return b.r.el }

func (b Block) Bounds() wui.Rect {
	if !b.r.el.Valid() {
		return wui.Rect{}
	}
	return b.r.el.Bounds()
}

// Slug 是标题的 #名字，不是标题为空。
func (b Block) Slug() string {
	if b.r.key.kind != parser.Heading {
		return ""
	}
	return markdown.Slug(parser.PlainText(b.st.doc.Inlines(b.r.i)))
}
