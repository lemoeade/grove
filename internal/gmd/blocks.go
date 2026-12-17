package gmd

import (
	"iter"
	"slices"
	"strconv"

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

// Slugs 是每个标题的 #名字，从上到下：见 Slugs。
func (b Blocks) Slugs() []string {
	if b.st == nil || b.st.doc == nil {
		return nil
	}
	return Slugs(b.st.doc)
}

// Heading 是从上到下第 n 个标题（Slugs 里的第 n 个）。
func (b Blocks) Heading(n int) (Block, bool) {
	if b.st == nil || b.st.doc == nil {
		return Block{}, false
	}
	hs := headings(b.st.doc)
	if n < 0 || n >= len(hs) {
		return Block{}, false
	}
	r := b.st.rowOfBlock(b.st.root, hs[n])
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

// HeadingNo 是这一块是视图里从上到下第几个标题（从 0 起），不是标题是 -1。
func (b Block) HeadingNo() int {
	if b.r.key.kind != parser.Heading {
		return -1
	}
	return slices.Index(headings(b.st.doc), b.r.i)
}

// headings 是 d 里的标题各是第几块，从上到下；引用、列表里的也算。
func headings(d *parser.Document) []int {
	var out []int
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind == parser.Heading {
			out = append(out, i)
		}
	}
	return out
}

// Slugs 是 d 里每个标题的 #名字，从上到下。照 GitHub：重复的依次接 -1、-2…，接出来的已经有了就再往后数。
func Slugs(d *parser.Document) []string {
	var out []string
	times := map[string]int{} // 用过的名字 → 从它接出来几个
	for _, i := range headings(d) {
		name := markdown.Slug(parser.PlainText(d.Inlines(i)))
		slug := name
		for _, used := times[slug]; used; _, used = times[slug] {
			times[name]++
			slug = name + "-" + strconv.Itoa(times[name])
		}
		times[slug] = 0
		out = append(out, slug)
	}
	return out
}
