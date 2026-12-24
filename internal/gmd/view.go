package gmd

import (
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// View 画一篇 Markdown：一栏块，段落是带样式的字（RichText），链接是里面能点的一截。src 是字符串，或者给字符串的函数、信号。
// 视图建一次，之后跟着 src、窗口的主题和 Options.Refresh 走：每一块是一行 blockRow，留着它的元素、解析好的字、
// 代码的高亮、表格的列宽、HTML 排好的样式，变了哪一块就改哪一块的信号。
func View[V wui.StringValue](src V, o *Options) wui.Element {
	return newStateWith(o).view(stringReader(src))
}

// view 建这个视图的元素。
func (st *viewState) view(src func() string) wui.Element {
	o := st.o
	root := wui.Column()
	if !o.ShareSelection {
		copyMarkdown := func() { st.c.Clipboard().SetData(markdownData(st.copyMarkdown(root.SelectedTexts()))) }
		// 这两个要在 Selectable 前面给：选区不认的键、自己的菜单才留着
		root.OnKey(func(k wui.KeyEvent) bool {
			if k.Mods != wui.Cmd|wui.Shift || k.Key != wui.KeyC {
				return false
			}
			copyMarkdown()
			return true
		})
		root.ContextMenu(func(m *wui.Menu) {
			if o.Menu != nil {
				o.Menu(m)
			}
			m.EditItems()
			m.Item(o.Strings.or(o.Strings.CopyAsMarkdown, "Copy as Markdown")).Shortcut(wui.Cmd|wui.Shift, wui.KeyC).OnClick(copyMarkdown)
		})
		root.Selectable().CopyData(st.copyData)
	} else if outer := building; outer != nil && outer.cur != nil {
		n := &nestedView{st, outer.cur}
		outer.nested = append(outer.nested, n)
		wui.OnCleanup(func() { outer.nested = slices.DeleteFunc(outer.nested, func(x *nestedView) bool { return x == n }) })
	}
	st.setup()
	root.Style(st.rootLook())
	root.Children(func() {
		// 换了样子就整个重做：行（解析好的字、<details> 开没开）留着，元素照新的 th 再建一遍
		wui.DynamicOn(st.look.Get, func(uint64) {
			st.blocks(st.root)
			wui.Show(func() bool { return len(st.footnotes.kids.Get()) > 0 }, func() {
				th := &st.th
				rule := wui.Box().Style(s.Height(1), s.Background(th.Rule), s.Margin(em(th, 1.2), 0, em(th, 0.6), 0))
				if st.o.TextWidth > 0 {
					rule.Style(s.MaxWidth(st.o.TextWidth))
				}
				wui.For(st.footnotes.kids, rowKey, st.footnote)
			})
		})
	})
	st.follows(src, st.update)
	return root
}

var defaultOptions Options

// stringReader 是读一个 StringValue 的函数。
func stringReader[V wui.StringValue](v V) func() string {
	switch x := any(v).(type) {
	case func() string:
		return x
	case *wui.Signal[string]:
		return x.Get
	case *wui.Memo[string]:
		return x.Get
	case *wui.Async[string]:
		return x.Get
	}
	str := reflect.ValueOf(v).String()
	return func() string { return str }
}

// viewInput 是视图跟着走的：源码、选项的 Refresh 次数、CodeLink 的版本号、窗口的主题。
type viewInput struct {
	src     string
	rev     int
	linkVer uint64
	theme   wui.Theme
}

// follows 现在跑一遍 update，以后 src、选项、主题变了再跑。
func (st *viewState) follows(src func() string, update func(string)) {
	o := st.o
	wui.Watch(func() viewInput {
		in := viewInput{src: src(), rev: o.revision().Get(), theme: *st.c.Theme()}
		if o.CodeLinkVer != nil {
			in.linkVer = o.CodeLinkVer()
		}
		return in
	}, func(in, prev viewInput) {
		st.ask = in.rev != prev.rev || in.linkVer != prev.linkVer
		st.theme(&in.theme)
		update(in.src)
		st.look.Set(st.thRev)
	})
}

// viewState 是一个视图留着的。
type viewState struct {
	c     *wui.Context
	o     *Options
	doc   *parser.Document
	ext   parser.Extensions
	uiTh  wui.Theme
	th    markdown.Theme
	thRev uint64
	// look 是画着的是哪一版样子（thRev）。
	look *wui.Signal[uint64]
	// root 下面是正文各块的行，footnotes 下面是脚注的。
	root, footnotes *blockRow
	// gen 是第几篇：换了一篇，上一篇的行都不要。pass 是第几次同步：这次没见到的行去掉。
	gen, pass int
	// ask：这次同步要把问过 CodeLink、InlineMath、Block 的重新问一遍。
	ask   bool
	elems map[uint64]elemNote // 复制用：每个字的元素是哪一块的
	sheet *sheetCache         // 全文样式表：Options.CSS 和文档里所有 <style>
	// sheetPass 是哪一次同步收的 sheet。
	sheetPass int
	notes     map[string]int
	sb        spanBuilder
	// synced 在行跟上新的源码以后动一下：读块的位置的（Block.Span）跟着它。
	synced *wui.Signal[int]
	// nested 是建在这个视图的块里、和它共用选区的视图（复制成 Markdown 时按块排进来）；cur 是正在建的块
	nested []*nestedView
	cur    *blockRow
}

func newState() *viewState {
	return &viewState{look: wui.NewSignal(uint64(0)), synced: wui.NewSignal(0), root: newRow(blockKey{}), footnotes: newRow(blockKey{}), elems: map[uint64]elemNote{}}
}

// newStateWith 是当前窗口里照 o 画的一个新视图。
func newStateWith(o *Options) *viewState {
	if o == nil {
		o = &defaultOptions
	}
	st := newState()
	st.c, st.o = wui.Current(), o
	return st
}

// setup 在建元素之前把样子和解析器备好。
func (st *viewState) setup() {
	st.theme(wui.Untrack(st.c.Theme))
	st.look.Set(st.thRev)
	st.ext = st.o.Extensions
	if st.ext == 0 {
		st.ext = parser.Default
	}
	st.doc = parser.New(st.ext)
}

func (st *viewState) rootLook() s.Attr {
	return s.Dynamic(func() s.Attr {
		st.look.Get()
		th := &st.th
		at := s.Of(s.FontSize(th.FontSize), s.LineHeight(th.LineHeight), s.TextColor(th.Text))
		if th.Font != "" {
			at = s.Of(at, s.Font(th.Font))
		}
		return at
	})
}

type nestedView struct {
	st  *viewState
	row *blockRow
}

// building 是正在建块的视图：里面共用选区的视图找到它、把自己记进去。元素只在主线程上建。
var building *viewState

// making 用 fn 建 r 这一块里的元素。
func (st *viewState) making(r *blockRow, fn func()) {
	prev, cur := building, st.cur
	building, st.cur = st, r
	defer func() { building, st.cur = prev, cur }()
	fn()
}

// Later 记下正在建的是哪个视图的哪一块，给钩子里过后才建的东西用（<details> 展开时的正文）：用返回的函数建，
// 里面 ShareSelection 的视图才知道自己嵌在哪一块里，复制成 Markdown 时不漏。
func Later() func(build func()) {
	st := building
	if st == nil {
		return func(build func()) { build() }
	}
	r := st.cur
	return func(build func()) { st.making(r, build) }
}

type elemNote struct {
	row  *blockRow
	line int
}

// elemInfo 是一个字的元素在哪：第几块、代码块的话这一段从第几行起；-1 是段落的字；-2 是 HTML 块里的字；lineTitle 是提示块的标题。
type elemInfo struct {
	row         *blockRow
	block, line int
}

const (
	lineText = -1
	lineHTML = -2
	// lineTitle 是提示块（> [!NOTE]）的标题那一行字：视图自己写的，源码是这一块的第一行。
	lineTitle = -3
)

// note 记下 el 是 r 这一块的字；元素没了就忘掉。
func (st *viewState) note(el wui.Element, r *blockRow, line int) {
	if r == nil {
		return
	}
	id := el.ID()
	st.elems[id] = elemNote{r, line}
	wui.OnCleanup(func() { delete(st.elems, id) })
}

// theme 算窗口主题 t 下的样子；变了 thRev 加一。
func (st *viewState) theme(t *wui.Theme) {
	th := resolve(st.o.Theme, markdown.DefaultTheme(t))
	concrete(&th, t)
	if st.thRev == 0 || *t != st.uiTh || !sameTheme(&th, &st.th) {
		st.uiTh, st.th = *t, th
		st.thRev++
	}
}

// em 是 v 个 em 的 DIP。
func em(th *markdown.Theme, v float32) float32 { return v * th.FontSize }

// ---- 行：和解析出来的块对上

// blockKey 认一块：从哪开始、是什么。还是它就留着那一行，成了别的东西（段落下面加了一行 --- 变成标题）是新的一行。
type blockKey struct {
	gen, start int
	kind       parser.Kind
	level      int
	ordered    bool
	marker     byte
	header     bool
	alert      parser.Alert
	images     imagesKind
	info       string // 代码块围栏后面那一串
}

// imagesKind 是只有图片的段落：Markdown 的，还是 HTML 标签写的。
type imagesKind uint8

const (
	mdImages imagesKind = iota + 1
	htmlImages
)

// blockRow 是一块在视图里的一行：它的元素跟着这里的信号走。
type blockRow struct {
	key   blockKey
	outer *blockRow // 外面那一行，顶层的是 root
	// i 是它现在是第几块，pass 是上次见到它的那次同步。
	i, pass int
	top     *wui.Signal[float32] // 上面空多少
	el      wui.Element          // 画着它的元素，滚过去用

	// 段落、标题、单元格的字：照什么建的、建出来的。
	built      bool
	start, end int
	rev        uint32
	thRev      uint64
	base       spanStyle
	para       para
	pieces     *wui.Signal[[]piece]

	kids   *wui.Signal[[]*blockRow]
	kidMap map[blockKey]*blockRow

	number *wui.Signal[int]         // 列表项、脚注的号，表格的第几行、第几格
	task   *wui.Signal[parser.Task] // 列表项的勾选框
	width  *wui.Signal[float32]     // 列表标号的宽
	text   *wui.Signal[string]      // HTML、公式块的源码，任务项的字
	code   *codeState
	dims   *wui.Signal[tableDims]
	imgs   *wui.Signal[[]imageRef]
	html   *wui.Signal[*htmlState] // nil 是什么都不显示的 HTML
	opens  []*wui.Signal[bool]     // HTML 里的 <details> 开没开，按先后

	// ver 在 Options.Block 该再问一遍的时候动；seen 是上次问的时候块的样子。
	ver  *wui.Signal[int]
	seen [3]int
}

func newRow(k blockKey) *blockRow {
	return &blockRow{key: k, top: wui.NewSignal(float32(0)),
		kids: wui.NewSignalFunc[[]*blockRow](nil, slices.Equal), kidMap: map[blockKey]*blockRow{}}
}

func rowKey(r *blockRow) *blockRow { return r }

func (st *viewState) keyOf(i int) blockKey {
	b := st.doc.Block(i)
	k := blockKey{gen: st.gen, start: b.Start, kind: b.Kind, level: b.Level, ordered: b.Ordered, header: b.Header, alert: b.Alert}
	switch b.Kind {
	case parser.List:
		k.marker = b.Marker
	case parser.Paragraph:
		if in := st.doc.Inlines(i); imagesOnly(in) {
			k.images = mdImages
		} else if htmlImagesOnly(in) {
			k.images = htmlImages
		}
	case parser.CodeBlock:
		k.info = b.Info()
	case parser.TableCell:
		if b.End == b.Start {
			// 比表头短的行，缺的格子解析器补成空的，都从行尾开始：只看位置它们是同一个，一行里只认得出一格，
			// 其余的每次同步都当成新的重建。空的格子再记上是这一行的第几格。
			k.level = i - b.Parent
		}
	}
	return k
}

// update 换成 src：改过的那一段后面的行跟着挪，对得上的块留着元素。
func (st *viewState) update(src string) {
	if old := st.doc.Source(); src != old {
		p := commonPrefix(old, src)
		q := commonSuffix(old[p:], src[p:])
		if (p+q)*4 < min(len(old), len(src)) {
			st.gen++ // 差不多是另一篇了
		} else if len(old) != len(src) {
			from, by := len(old)-q, len(src)-len(old)
			if at := from + by; at > 0 && src[at-1] != '\n' {
				from++ // 改的是从 from 开始的那一块的开头（不是在它前面添了几行）：它没挪
			}
			shiftRows(st.root, from, by)
			shiftRows(st.footnotes, from, by)
		}
		st.doc.Set(src)
	}
	st.pass++
	st.sb.d, st.sb.th = st.doc, &st.th
	st.numberNotes()
	st.syncKids(st.root, 0, false, spanStyle{})
	st.syncFootnotes()
	st.synced.Update(func(n int) int { return n + 1 })
}

func commonPrefix(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func commonSuffix(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[len(a)-1-i] != b[len(b)-1-i] {
			return i
		}
	}
	return n
}

// shiftRows 把从 from 和它后面开始的行的位置挪 by：改了前面的一段，后面的块还是原来那些。
func shiftRows(r *blockRow, from, by int) {
	if len(r.kidMap) == 0 {
		return
	}
	next := make(map[blockKey]*blockRow, len(r.kidMap))
	for _, k := range r.kids.Peek() {
		if k.key.start >= from {
			k.key.start += by
		}
		next[k.key] = k
		shiftRows(k, from, by)
	}
	r.kidMap = next
}

// rowOf 是 r 下面第 j 块的行，没有就新建。
func (st *viewState) rowOf(r *blockRow, j int) *blockRow {
	k := st.keyOf(j)
	row := r.kidMap[k]
	if row == nil || row.pass == st.pass {
		row = newRow(k)
		row.outer = r
		r.kidMap[k] = row
	}
	row.i, row.pass = j, st.pass
	return row
}

// setKids 让 r 下面是 kids 这几行，别的去掉。
func (st *viewState) setKids(r *blockRow, kids []*blockRow) {
	for k, row := range r.kidMap {
		if row.pass != st.pass {
			delete(r.kidMap, k)
		}
	}
	r.kids.Set(kids)
}

// syncKids 让 r 下面的行跟着第 parent 块的子块，上下隔开；tight 是紧凑列表的项。
func (st *viewState) syncKids(r *blockRow, parent int, tight bool, base spanStyle) {
	d := st.doc
	th := &st.th
	var kids []*blockRow
	first := true
	prevHeading := 0
	for j := parent + 1; j < d.Block(parent).Next; j = d.Block(j).Next {
		b := d.Block(j)
		if b.Kind == parser.FootnoteDefinition || b.Kind == parser.Paragraph && d.LineCount(j) == 0 {
			continue // 脚注在文末；提示块（> [!NOTE]）那一行记号不显示
		}
		row := st.rowOf(r, j)
		kids = append(kids, row)
		st.syncRow(row, j, base)
		if b.Kind == parser.HTMLBlock && row.html.Peek() == nil {
			// 只有 <style>、注释的 HTML 块：不占地方，也不隔开上下（上面是标题时下一块还按标题的间距）。
			// 行还是有的：Block 钩子在里面放的东西（预览同步的探针）照常建。
			row.top.Set(0)
			continue
		}
		top := float32(0)
		if !first {
			top = em(th, th.BlockSpacing)
			if tight {
				top = em(th, th.ItemSpacing)
			}
			if prevHeading > 0 {
				top = em(th, th.Headings[prevHeading-1].Bottom)
			}
			if b.Kind == parser.Heading {
				top = max(top, em(th, th.Headings[b.Level-1].Top))
			}
		}
		row.top.Set(top)
		prevHeading = 0
		if b.Kind == parser.Heading {
			prevHeading = b.Level
		}
		first = false
	}
	st.setKids(r, kids)
}

// syncRow 让 r 跟着第 j 块。
func (st *viewState) syncRow(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	if st.o.Block != nil {
		d.Inlines(j)
		now := [3]int{b.End - b.Start, int(b.Revision()), b.Next - j}
		if r.ver == nil {
			r.ver, r.seen = wui.NewSignal(0), now
		} else if now != r.seen || st.ask {
			r.seen = now
			r.ver.Update(func(n int) int { return n + 1 })
		}
	}
	switch b.Kind {
	case parser.Paragraph:
		switch r.key.images {
		case mdImages:
			st.syncImages(r, j)
		case htmlImages:
			st.syncHTML(r, strings.TrimRight(d.Lines(j), "\n"))
		default:
			st.syncPara(r, j, base)
		}
	case parser.Heading:
		h := th.Headings[b.Level-1]
		base.weight, base.size, base.color = int(h.Weight), em(th, h.Size), h.Color
		st.syncPara(r, j, base)
	case parser.CodeBlock:
		st.syncCode(r, j)
	case parser.HTMLBlock:
		st.syncHTML(r, strings.TrimRight(d.Lines(j), "\n"))
	case parser.MathBlock:
		r.setText(strings.TrimRight(d.Lines(j), "\n"))
	case parser.Quote:
		if b.Alert == parser.NoAlert {
			base.color = th.QuoteText
		}
		st.syncKids(r, j, false, base)
	case parser.List:
		st.syncList(r, j, base)
	case parser.Table:
		st.syncTable(r, j, base)
	}
}

func (r *blockRow) setText(v string) {
	if r.text == nil {
		r.text = wui.NewSignal(v)
		return
	}
	r.text.Set(v)
}

func (r *blockRow) setNumber(n int) {
	if r.number == nil {
		r.number = wui.NewSignal(n)
		return
	}
	r.number.Set(n)
}

// syncPara 让第 j 块（段落、标题、单元格）的字跟着它，base 是外面的样式；没变就用上次的。
func (st *viewState) syncPara(r *blockRow, j int, base spanStyle) {
	b := st.doc.Block(j)
	st.doc.Inlines(j) // 先解析：Revision 才是新的
	if r.built && r.start == b.Start && r.end == b.End && r.rev == b.Revision() && r.thRev == st.thRev && r.base == base && !(st.ask && r.para.asks) {
		return
	}
	r.built, r.start, r.end, r.rev, r.thRev, r.base = true, b.Start, b.End, b.Revision(), st.thRev, base
	sb := &st.sb
	sb.block = j
	sb.notes = st.noteNumber
	sb.math = st.o.InlineMath
	sb.codeLink = st.o.CodeLink
	old := r.para
	sb.build(&r.para, base)
	switch p := &r.para; {
	case r.pieces == nil:
		r.pieces = wui.NewSignalFunc(p.pieces, nil)
	case samePieces(old.pieces, p.pieces):
		// 字没变（只是挪了位置）：元素留着，量好的宽也还算数
		p.pieces, p.width, p.minWidth, p.measured = old.pieces, old.width, old.minWidth, old.measured
	default:
		r.pieces.Set(p.pieces)
	}
}

// syncList 让列表的项跟着第 j 块。
func (st *viewState) syncList(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	var items []*blockRow
	n := b.Number
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		item := st.rowOf(r, k)
		item.setNumber(n)
		if item.task == nil {
			item.task, item.text = wui.NewSignal(parser.NoTask), wui.NewSignal("")
		}
		item.task.Set(d.Block(k).Task)
		if d.Block(k).Task != parser.NoTask && k+1 < d.Block(k).Next {
			item.text.Set(parser.PlainText(d.Inlines(k + 1)))
		}
		top := float32(0)
		if len(items) > 0 {
			top = em(th, th.BlockSpacing)
			if b.Tight {
				top = em(th, th.ItemSpacing)
			}
		}
		item.top.Set(top)
		st.syncKids(item, k, b.Tight, base)
		items = append(items, item)
		n++
	}
	st.setKids(r, items)
	width := em(th, th.ListIndent)
	if b.Ordered {
		last := b.Number + max(0, len(items)-1)
		width = max(width, st.measure([]span{{orderedMarker(last, b.Marker), look{font: th.Font, size: th.FontSize}}}, "tnum")+em(th, 0.5))
	}
	if r.width == nil {
		r.width = wui.NewSignal(width)
	}
	r.width.Set(width)
}

// measure 是 spans 排在一行里多宽；feature 是字体特性（等宽数字 tnum 比平常的宽）。
func (st *viewState) measure(spans []span, feature string) float32 {
	th := &st.th
	at := s.FontSize(th.FontSize)
	if feature != "" {
		at = s.Of(at, s.FontFeatures(feature))
	}
	if th.Font != "" {
		at = s.Of(at, s.Font(th.Font))
	}
	return st.c.ShapeRichText(uiSpans(spans), at, 0).Width
}

// ---- 画

func (st *viewState) blocks(r *blockRow) { wui.For(r.kids, rowKey, st.block) }

// block 画一块：先问 Options.Block。
func (st *viewState) block(r *blockRow) {
	r.el = wui.Column().Style(s.MarginTop(r.top), st.column(r))
	r.el.Children(func() {
		if st.o.Block == nil {
			st.making(r, func() { st.content(r) })
			return
		}
		claimed := wui.NewSignal(false).OwnedWrite()
		wui.Dynamic(func() {
			r.ver.Get()
			made := false
			st.making(r, func() { made = st.o.Block(st.doc, r.i) })
			claimed.Set(made)
		})
		// 钩子在前面放的东西有时有有时没有（跳转记号）；它没接手的时候视图自己的只建一次
		wui.Show(func() bool { return !claimed.Get() }, func() { st.making(r, func() { st.content(r) }) })
	})
}

// column 把 r 限在 Options.TextWidth 里。引用、列表自己不限，限的是里面的字：它们里面也有表格；代码块自己算（Fit）。
func (st *viewState) column(r *blockRow) s.Attr {
	w := st.o.TextWidth
	if w <= 0 {
		return s.Attr{}
	}
	switch r.key.kind {
	case parser.Quote, parser.List, parser.Table, parser.CodeBlock:
		return s.Attr{}
	case parser.Paragraph:
		if r.key.images != 0 {
			return s.Attr{}
		}
	case parser.HTMLBlock:
		return htmlColumn(r, func() float32 { return w - st.inset(r) })
	}
	return s.MaxWidth(func() float32 { return w - st.inset(r) })
}

// inset 是 r 外面的列表、引用把它往右缩了多少：里面的字和外面的段落排到同一条右边线。
func (st *viewState) inset(r *blockRow) float32 {
	th := &st.th
	in := float32(0)
	for p := r.outer; p != nil; p = p.outer {
		switch p.key.kind {
		case parser.List:
			if p.width != nil {
				in += p.width.Get()
			}
		case parser.Quote:
			in += quoteInset(th)
		}
	}
	return in
}

// quoteInset 是引用、提示块的竖条和它右边的空白一共多宽。
func quoteInset(th *Theme) float32 { return th.QuoteBarWidth + em(th, 0.85) }

// backdrop 是视图底下的颜色。
func (st *viewState) backdrop() Color {
	if st.o.Backdrop.A > 0 {
		return st.o.Backdrop
	}
	return st.uiTh.Background
}

// content 画块里的东西。
func (st *viewState) content(r *blockRow) {
	th := &st.th
	switch r.key.kind {
	case parser.Paragraph:
		switch r.key.images {
		case mdImages:
			st.images(r)
		case htmlImages:
			st.htmlContent(r)
		default:
			st.paragraph(r)
		}
	case parser.Heading:
		el := st.paragraph(r).Role(wui.RoleHeading).Level(r.key.level)
		if th.Headings[r.key.level-1].Rule {
			el.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(th.Rule), s.Padding(0, 0, em(th, 0.3), 0))
		}
	case parser.ThematicBreak:
		wui.Box().Style(s.Height(1), s.Background(th.Rule))
	case parser.CodeBlock:
		st.codeBlock(r)
	case parser.HTMLBlock:
		st.htmlContent(r)
	case parser.MathBlock:
		if st.o.Math != nil {
			wui.DynamicOn(r.text.Get, func(tex string) { st.making(r, func() { st.o.Math(tex) }) })
			return
		}
		wui.Column().Style(s.Overflow(s.ScrollX)).Children(func() {
			st.note(wui.Text(r.text).Style(s.Font(th.CodeFont), s.FontSize(em(th, th.CodeSize)), s.TextColor(th.Muted), s.NoWrap(true), s.Margin(0, s.AutoMargin)), r, 0)
		})
	case parser.Quote:
		if r.key.alert != parser.NoAlert {
			st.alert(r)
			return
		}
		wui.Column().Style(quoteBar(th, th.QuoteBar), s.TextColor(th.QuoteText)).Children(func() { st.blocks(r) })
	case parser.List:
		st.list(r)
	case parser.Table:
		st.table(r)
	}
}

func quoteBar(th *Theme, c Color) s.Attr {
	return s.Of(s.BorderWidth(0, 0, 0, th.QuoteBarWidth), s.BorderColor(c), s.PaddingLeft(quoteInset(th)-th.QuoteBarWidth))
}

// alert 是 GitHub 的提示块：竖条、图标和标题用它那一种的颜色，字照正文的颜色。
func (st *viewState) alert(r *blockRow) {
	th := &st.th
	a := r.key.alert
	color := th.Alerts[a-1]
	wui.Column().Style(quoteBar(th, color)).Children(func() {
		wui.Row().Style(s.Align(s.Center), s.Gap(em(th, 0.5)), s.TextColor(color)).Children(func() {
			if icon := alertIcon(a); icon != nil {
				wui.Icon(icon)
			}
			st.note(wui.Text(a.String()).Style(s.FontWeight(th.StrongWeight)), r, lineTitle)
		})
		st.blocks(r)
	})
}

// paragraph 画 r 的字：段落、标题或单元格。外面的 RichText 一直是它，里面的几截变了才重做。
func (st *viewState) paragraph(r *blockRow) wui.Element {
	el := wui.RichText(func() { wui.Dynamic(func() { st.makePieces(r.pieces.Get()) }) })
	st.note(el, r, lineText)
	return el
}

// list 画列表。
func (st *viewState) list(r *blockRow) {
	depth := 0
	for p := st.doc.Block(r.i).Parent; p > 0; p = st.doc.Block(p).Parent {
		if st.doc.Block(p).Kind == parser.List {
			depth++
		}
	}
	wui.Column().Role(wui.RoleList).Children(func() {
		wui.For(r.kids, rowKey, func(item *blockRow) {
			item.el = wui.Row().Role(wui.RoleListItem).Style(s.Align(s.Start), s.MarginTop(item.top))
			item.el.Children(func() {
				st.marker(r, item, depth)
				wui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { st.blocks(item) })
			})
		})
	})
}

// marker 画列表项前面的圆点、数字或勾选框（只读：Grove 的预览不改源码）。
func (st *viewState) marker(list, item *blockRow, depth int) {
	th := &st.th
	width := func(less float32) s.Attr { return s.Width(func() float32 { return list.width.Get() - less }) }
	wui.Row().Style(width(0), s.NoShrink(true)).Unselectable().Children(func() {
		wui.DynamicOn(item.task.Get, func(task parser.Task) {
			switch {
			case task != parser.NoTask:
				st.checkBox(task == parser.Checked).Label(item.text.Get)
			case list.key.ordered:
				wui.Text(func() string { return orderedMarker(item.number.Get(), list.key.marker) }).
					Style(s.TextColor(th.Muted), width(em(th, 0.4)), s.TextAlign(s.End), s.FontFeatures("tnum"))
			default:
				bullets := [...]string{"•", "◦", "▪"}
				wui.Text(bullets[min(depth, 2)]).Style(s.TextColor(th.Muted), width(em(th, 0.5)), s.TextAlign(s.Center))
			}
		})
	})
}

func (st *viewState) checkBox(checked bool) wui.Element {
	th := &st.th
	size := em(th, 0.95)
	lineH := th.FontSize * th.LineHeight * 1.2
	cb := wui.Box().Style(s.Width(size), s.Height(size), s.Radius(max(3, size/5)), s.Margin(max(0, (lineH-size)/2-1), 0, 0, 0)).
		Role(wui.RoleCheckBox).Checked(checked).ReadOnly(true)
	if !checked {
		return cb.Style(s.BorderWidth(1.5), s.BorderColor(th.Muted))
	}
	return cb.Style(s.Background(th.Checkbox)).Draw(func(p *wui.Painter, r wui.Rect) {
		path := &wui.Path{}
		path.MoveTo(r.X+r.W*0.25, r.Y+r.H*0.52)
		path.LineTo(r.X+r.W*0.43, r.Y+r.H*0.7)
		path.LineTo(r.X+r.W*0.76, r.Y+r.H*0.32)
		p.StrokePath(path, max(1.5, r.W/9), s.RGB(255, 255, 255))
	})
}

// numberNotes 按脚注定义的先后编号。
func (st *viewState) numberNotes() {
	clear(st.notes)
	n := 0
	for i := 1; i < st.doc.Len(); i++ {
		if b := st.doc.Block(i); b.Kind == parser.FootnoteDefinition {
			if st.notes == nil {
				st.notes = map[string]int{}
			}
			key := parser.NormalizeLabel(b.Label())
			if _, ok := st.notes[key]; !ok {
				n++
				st.notes[key] = n
			}
		}
	}
}

func (st *viewState) noteNumber(label string) int { return st.notes[parser.NormalizeLabel(label)] }

// syncFootnotes 让文末的脚注跟着它们的定义，按先后。
func (st *viewState) syncFootnotes() {
	d := st.doc
	th := &st.th
	var rows []*blockRow
	if len(st.notes) > 0 {
		base := spanStyle{color: th.Muted, size: em(th, 0.875)}
		for i := 1; i < d.Len(); i++ {
			b := d.Block(i)
			if b.Kind != parser.FootnoteDefinition {
				continue
			}
			row := st.rowOf(st.footnotes, i)
			row.setNumber(st.notes[parser.NormalizeLabel(b.Label())])
			st.syncKids(row, i, false, base)
			rows = append(rows, row)
		}
	}
	st.setKids(st.footnotes, rows)
}

// footnote 画一条脚注：它的号，然后是里面的块。
func (st *viewState) footnote(r *blockRow) {
	th := &st.th
	r.el = wui.Row().Style(s.Align(s.Baseline), s.Margin(em(th, 0.25), 0, 0, 0)).Children(func() {
		wui.Text(func() string { return orderedMarker(r.number.Get(), '.') }).
			Style(s.TextColor(th.Muted), s.FontSize(em(th, 0.875)), s.Width(em(th, 1.6)), s.NoShrink(true)).Unselectable()
		wui.Column().Style(s.Grow(1), s.MinWidth(0), s.TextColor(th.Muted)).Children(func() { st.blocks(r) })
	})
}

// scrollToBlock 把第 i 块滚进视图（-1 是没有这一块）。
func (st *viewState) scrollToBlock(i int) {
	if i < 0 {
		return
	}
	r := st.rowOfBlock(st.root, i)
	if r == nil {
		r = st.rowOfBlock(st.footnotes, i)
	}
	if r != nil && r.el.Valid() {
		r.el.ScrollIntoView(wui.ScrollIntoViewOptions{})
	}
}

// rowOfBlock 是 r 下面画着第 i 块的那一行，没有是 nil。
func (st *viewState) rowOfBlock(r *blockRow, i int) *blockRow {
	for _, k := range r.kids.Peek() {
		if k.i == i {
			return k
		}
		if k.i < i && i < st.doc.Block(k.i).Next {
			return st.rowOfBlock(k, i)
		}
	}
	return nil
}

// linkAllowed：没有 OnLink 时哪些链接直接开（wui.SafeToOpen 认的地址）。
func linkAllowed(dest string) bool {
	if strings.ContainsAny(dest, "\\\x00") || strings.HasPrefix(dest, "//") {
		return false
	}
	if i := strings.IndexAny(dest, ":/?#"); i < 0 || dest[i] != ':' {
		return false
	}
	return wui.SafeToOpen(dest)
}

// headingNamed 是 #name 指着的标题（见 Slugs），没有是 -1。
func (st *viewState) headingNamed(name string) int {
	if st.doc == nil {
		return -1
	}
	if n := slices.Index(Slugs(st.doc), strings.ToLower(name)); n >= 0 {
		return headings(st.doc)[n]
	}
	return -1
}

// orderedMarker 是有序列表或脚注的标号。
func orderedMarker(n int, marker byte) string { return strconv.Itoa(n) + string(rune(marker)) }

var imageTag = regexp.MustCompile(`(?i)^<(img|picture|source)\b`)

// htmlImagesOnly 判断段落是否只有 HTML 的图片（<img>、<picture>、包着它们的 <a> 等）与空白。
func htmlImagesOnly(in []parser.Inline) bool {
	images := false
	for k := 0; k < len(in); k = in[k].Next {
		switch n := &in[k]; n.Kind {
		case parser.HTML:
			images = images || imageTag.MatchString(n.Text)
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return images
}
