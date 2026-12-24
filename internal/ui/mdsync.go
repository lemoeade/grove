package ui

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Markdown 预览和源码之间的对应（照 VS Code 的 markdown 预览）：
//   - 每个顶层块对着源码哪几行、在窗口里的框（mdView.laidBlocks）；
//   - 并排预览两边同步：编辑器顶上那一行（带小数）换算成块里的位置滚过去；指针在预览上滚它时反算回行号滚编辑器，
//     一边拖着另一边走之后 mdSyncQuiet 之内另一边的变化不往回传；
//   - 源文件光标所在的块左边一道竖条（markEditorSelection）；
//   - 双击预览回到源码那一行（doubleClickToSwitchToEditor）；
//   - 标题左边悬停出 🔗：点了复制这个标题的链接、滚到它（GitHub 的样子）。

const (
	mdSyncQuiet  = 200 * time.Millisecond // 一边拖着另一边走之后，多久之内另一边的变化不往回传
	mdCaretGap   = 14                     // 光标竖条在块左边多远（VS Code 是 -12px 加 3px 的边）
	mdCaretBar   = 3
	mdLinkGutter = 28 // 标题左边放 🔗 的那一条
)

// mdSync 是 mdView 里跳转、并排同步的那些（照 VS Code 的 scroll-sync：按源码行在块里按比例对齐，两边谁被滚了另一边跟过去）。
type mdSync struct {
	pending string    // 打字时新来的源码：停下来 mdSettle 才换上
	blocks  []mdBlock // 排着的顶层块，用之前现量（laidBlocks）
	tries   int       // 跳转等了几帧
	srcTop  float64   // 上次看源文件编辑器时顶上那一行（带小数）；变了预览跟过去
	srcSeen bool      // srcTop 记过了
	edQuiet time.Time // 编辑器是预览拖过去的：到这时之前编辑器的变化不往回传（不然两边来回拉）
	pvQuiet time.Time // 预览是编辑器拖过去的：到这时之前预览的变化不往回传
	rest    float64   // ⇧⌘V 从源码带过来停下的地方；restIn 是滚到了、下一帧排好了再量它，-1 是没有
	restIn  int
	section int     // 读到第几节（大纲里的第几个），滚到另一节才让大纲和标题栏的路径重读（reading）
	peek    *mdPeek // 预看着（命令面板里敲行号、挑标题）
}

// mdPeek 是命令面板里预看着一行：from 是预看以前顶上那一行，done 是收掉了、还没滚去选定的地方。
type mdPeek struct {
	from float64
	done bool
}

// mdBlock 是预览里一个顶层块：源码的第 line 行到第 next 行之前（从 0 起），r 是它在窗口里的框（没排出来的高是 0）。
type mdBlock struct {
	line, next int
	r          wui.Rect
}

// laidBlocks 量一遍排着的段里的顶层块，从上到下。
func (v *mdView) laidBlocks() []mdBlock {
	out := v.blocks[:0]
	for _, ch := range v.chunks.Peek() {
		if !ch.laidOut() {
			continue
		}
		for b := range ch.blocks.All() {
			line, next := v.blockLines(ch, b)
			out = append(out, mdBlock{line: line, next: next, r: b.Bounds()})
		}
	}
	return out
}

// blockLines 是 ch 里的块 b 对着源码哪几行：到下一块的第一行，一段的最后一块到下一段的第一行，全文的最后一块到文末。
func (v *mdView) blockLines(ch *mdChunk, b gmd.Block) (line, next int) {
	start, end, last := b.Span()
	at, to := ch.at.Get(), ch.end.Get()
	line = v.lineOf(at + start)
	switch {
	case !last:
		next = v.lineOf(at + end)
	case to >= 0:
		next = v.lineOf(to)
	default:
		next = len(v.lines)
	}
	return line, max(next, line+1)
}

// track 在预览的滚动容器上接指针：在不在上面（滚它时编辑器才跟），按在哪里（右键菜单看），双击回到源码那一行。
func (m *mdPane) track(el wui.Element) {
	el.OnHover(func(in bool) { m.over = in })
	el.ObserveInput(func(ev wui.InputEvent) {
		m.copy.seen(el, ev)
		if ev.Kind != wui.InputPointerDown {
			return
		}
		r := el.Bounds()
		m.press = wui.Point{X: r.X + ev.X, Y: r.Y + ev.Y}
		if ev.Button != 0 || ev.Clicks != 2 {
			return
		}
		if L, ok := m.sourceLine(m.press.Y); ok {
			m.h.c.Post(m.h.act(func() { m.ed.RevealSource(m.d, L) })) // 等这一下点完再换标签
		}
	})
}

// lineAt 现量一遍再算，见 mdView.lineAt。
func (m *mdPane) lineAt(y float32) (float64, bool) {
	m.v.blocks = m.v.laidBlocks()
	return m.v.lineAt(y)
}

// sourceLine 是窗口坐标 y 那里的字在源码的哪一行（从 0 起）。块管到下一块的顶，后面的空行也在里面：按在一行字的
// 下半边，按比例会算到空行上，退回到有字的那行。
func (m *mdPane) sourceLine(y float32) (int, bool) {
	at, ok := m.lineAt(y)
	L := int(at)
	for ok && L > 0 && m.v.blankLine(L) {
		L--
	}
	return L, ok
}

// blankLine 是源码第 i 行没有字。
func (v *mdView) blankLine(i int) bool {
	if i >= len(v.lines) || v.prep == nil {
		return true
	}
	end := len(v.prep.Src)
	if i+1 < len(v.lines) {
		end = v.lines[i+1]
	}
	return strings.TrimSpace(v.prep.Src[v.lines[i]:end]) == ""
}

// followEditor 跟着源文件的编辑器滚：顶上那一行变了，预览把它在块里按比例滚到顶上。
// 源文件的编辑器看不见（预览拖进了同一组、源文件在显示就地预览）时不跟：它不排版，TopLine 停在最后画的那一帧，
// 预览一滚、过了安静期就被拉回那儿。再看得见的第一次只记下来，不跟。
func (m *mdPane) followEditor() {
	v := m.v
	if !m.side() {
		return
	}
	if !m.ed.EditorShown(v.src) {
		v.srcSeen = false
		return
	}
	L, ok := v.src.TopLine()
	if !ok {
		return
	}
	now := m.h.c.Now()
	if v.srcSeen && math.Abs(L-v.srcTop) > 1e-3 && now.After(v.edQuiet) && !m.win.Settings().NoPreviewSync {
		m.d.SeekLine(L)
		v.tries = 0
		v.pvQuiet = now.Add(mdSyncQuiet)
	}
	v.srcTop, v.srcSeen = L, true
}

// TopLine 见 docs.PreviewView。
func (m *mdPane) TopLine() (float64, bool) {
	switch {
	case m.v.peek != nil:
		return m.v.peek.from, true
	case m.d.AnchorLine > 0: // 还没滚到
		return m.d.AnchorLine - 1, true
	case !m.view.Valid():
		return 0, false
	case wui.Untrack(m.v.scroll.Y) < 1: // 顶上还有一点留白，front matter 前面的行也算
		return 0, true
	}
	return m.lineAt(m.view.Bounds().Y)
}

// mdReadIn 是 ReadingLine 看顶上往下多少：标题露在顶上这么近的地方，读的就是它这一节了。
const mdReadIn = 16

// ReadingLine 见 docs.PreviewView。
func (m *mdPane) ReadingLine() (int, bool) {
	top, ok := m.TopLine()
	if !ok || m.v.peek != nil || m.d.AnchorLine > 0 {
		return int(top), ok
	}
	if line, seen := m.lineAt(m.view.Bounds().Y + mdReadIn); seen {
		return max(int(line), int(top)), true
	}
	return int(top), true
}

// reading 在就地预览滚了以后：读到另一节了，大纲和标题栏的路径跟过去。
func (m *mdPane) reading() {
	line, ok := m.ReadingLine()
	if !ok {
		return
	}
	tree, _ := m.d.StickyOutline(m.h.c.Now())
	if i := tree.Around(line); i != m.v.section {
		m.v.section = i
		m.h.changed()
	}
}

// mdMovedBy 是预览顶上差了多少行算滚过了：滚回去对齐到像素，差一点不算。
const mdMovedBy = 0.5

// Moved 见 docs.PreviewView。
func (m *mdPane) Moved() bool {
	if m.d.AnchorLine > 0 && m.v.peek == nil {
		return !m.d.FromSource()
	}
	top, ok := m.TopLine()
	return ok && m.v.restIn == 0 && math.Abs(top-m.v.rest) > mdMovedBy
}

// Peek 预看源码第 line 行所在的块，露在命令面板下面。
func (m *mdPane) Peek(line int) {
	if m.v.peek == nil {
		top, _ := m.TopLine()
		m.v.peek = &mdPeek{from: top}
	}
	m.d.SeekLine(float64(line))
}

// PeekEnd 收掉预看；back 是滚回原处，不滚回的马上要去别处，去之前 TopLine 还是原处（‹ › 记的是那里）。
func (m *mdPane) PeekEnd(back bool) {
	pk := m.v.peek
	if pk == nil {
		return
	}
	pk.done = true
	if back {
		m.d.SeekLine(pk.from)
	}
}

// covered 是预看时视图顶上被命令面板盖着多高，见 gedFindView.covered。
func (m *mdPane) covered() float32 {
	if m.v.peek == nil || m.v.peek.done {
		return 0
	}
	return paletteOver(m.h, m.view.Bounds())
}

// leadEditor 在预览滚了以后：是用户在预览上滚的，编辑器跟过去。
func (m *mdPane) leadEditor() {
	v, now := m.v, m.h.c.Now()
	if !m.over || !now.After(v.pvQuiet) || m.d.AnchorLine != 0 || m.win.Settings().NoEditorSync {
		return
	}
	L, ok := m.lineAt(m.view.Bounds().Y)
	if !ok {
		return
	}
	v.src.ScrollToFrac(L)
	v.srcTop = L
	v.edQuiet = now.Add(mdSyncQuiet)
	m.h.changed()
	if m.quiet != nil {
		m.quiet()
	}
	// 编辑器停下来的地方和 L 差一点（到底了、对齐到像素）：安静期里记下来，不然下次一跳预览被拉过去
	m.quiet = m.h.c.After(mdSyncQuiet*3/4, func() {
		m.quiet = nil
		m.h.changed()
	})
}

// lineAt 是预览里窗口坐标 y 那里对着源码的哪一行（带小数）。照 VS Code：一块的顶到下一块的顶（连着中间的空当）
// 对着这块的第一行到下一块的第一行（连着块后面的空行），中间按源文件编辑器的屏幕行摊匀（v.row / v.unrow）——
// 这样编辑器匀速滚，不管折不折行，预览在一块里也匀速走。不挨着的块（中间有没排出来的）之间算下面那块的第一行，
// 过了最后一块算最后一块的最后一行。
func (v *mdView) lineAt(y float32) (float64, bool) {
	last := -1
	for i, b := range v.blocks {
		if b.r.H <= 0 {
			continue
		}
		if y < b.r.Y {
			return float64(b.line), true
		}
		last = i
		if end := v.spanEnd(v.blocks, i); y < end {
			r0, r1 := v.row(float64(b.line)), v.row(float64(b.next))
			return v.unrow(r0 + float64((y-b.r.Y)/(end-b.r.Y))*(r1-r0)), true
		}
	}
	if last >= 0 { // 过了最后一块
		b := v.blocks[last]
		return float64(max(b.next-1, b.line)), true
	}
	return 0, false
}

// spanEnd 是 bs 里第 i 块管到的地方的底（窗口坐标）：下一块（从它的 next 行起的）排出来了是它的顶，不然是第 i 块自己的底。
// 两个框是同一次排版量出来的，滚着时也一起动。bs 按行排（一帧里按文档的顺序放的），下一块只往后找、过了 next 就停：
// 一般就是紧挨着的那块。lineAt 每帧对每块都要问，从头找是 n² 次。
func (v *mdView) spanEnd(bs []mdBlock, i int) float32 {
	b := bs[i]
	end := b.r.Y + b.r.H
	for _, n := range bs[i+1:] {
		if n.line > b.next {
			break
		}
		if n.line == b.next && n.r.H > 0 {
			return max(n.r.Y, end)
		}
	}
	return end
}

// row、unrow 把源码的行（带小数）换成源文件编辑器的屏幕行、再换回来：折行的行占几行、折起来的不占。
// 就地预览、源文件还没排过时一行一个屏幕行。
func (v *mdView) row(line float64) float64 {
	if v.src == nil {
		return line
	}
	return v.src.RowOf(line)
}

func (v *mdView) unrow(r float64) float64 {
	if v.src == nil {
		return r
	}
	return v.src.LineAtRow(r)
}

// marks 在 ch 的顶层块 b 上放记号：并排预览里源文件光标在它里面时左边一道竖条，标题（能链接的）悬停时左边一个 🔗。
func (e *mdEnv) marks(ch *mdChunk, b gmd.Block, heading bool) {
	if e.caret != nil {
		wui.Show(func() bool {
			caret := e.caret.Get()
			line, next := e.v.blockLines(ch, b)
			return line <= caret && caret < next
		}, func() {
			wui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(-mdCaretGap), style.Width(mdCaretBar), style.Background(gray(theme(), grayNow))).
				IgnoreInput(true).AccessHidden(true)
		})
	}
	if heading {
		e.headingLink(ch, b)
	}
}

// headingLink 在标题左边留一条：指针在标题上或这一条上时出一个 🔗，点了复制这个标题的链接（仓库里的路径#slug）并滚到它。
func (m *mdPane) headingLink(ch *mdChunk, b gmd.Block) {
	over := wui.NewSignal(false)
	b.Element().OnHover(func(in bool) { over.Set(in) })
	gutter := wui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(-mdLinkGutter), style.Width(mdLinkGutter), style.Justify(style.Center))
	gutter.Children(func() {
		wui.Show(over, func() {
			rowButton(iconLink, i18n.T("复制标题链接"), i18n.T("复制这个标题的链接，并滚到它"), func() {
				slugs, n := ch.headings(), b.HeadingNo() // 点的时候才看：前面多了、少了同名的标题，编号会变
				if n < 0 || n >= len(slugs) {
					return
				}
				slug := slugs[n]
				m.win.Proc.CopyText(mdHeadingLink(m.d, slug))
				m.acts.Say(i18n.T("已复制标题链接"))
				m.d.SeekHeading(slug, false)
			})
		})
	})
}

// mdHeadingLink 是标题的链接：仓库里的文件写仓库里的相对路径，别的写绝对路径，后面接 #slug。
func mdHeadingLink(d *docs.Doc, slug string) string {
	path := d.Rel
	if d.Root == "" || path == "" {
		path = d.Abs
	}
	return path + "#" + slug
}
