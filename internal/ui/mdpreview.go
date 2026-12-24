package ui

import (
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/mdprep"
)

// 这个文件是 Markdown 标签的预览（⇧⌘V）和旁边的预览标签（docs.MDPreview）：
//   - 源码先过 mdprep（front matter、跨块的 <details> / <div align> 换成带编号的围栏），围栏在 CodeBlock 钩子里画成卡片、折叠块；
//   - Block 钩子接手只有图片的段落、带图片的表格，放光标竖条、标题链接；HTML 块统一走 gmd 原生 HTML + CSS 排版；
//   - 打字时源码停下来 mdSettle 才重排（预览一直开在旁边时，每敲一个字整篇重排太费）；
//   - 大文件（mdChunkMin 以上、没有脚注）按顶层块分段放进虚拟列表，只排看得见的几段；改一处只换那一段的源码；
//   - 状态（mdView）挂在标签上：切回源码再切回来不重新整理，滚动位置也在。

const (
	mdSettle      = 150 * time.Millisecond // 源码停下来多久才重排
	mdChunkMin    = 32 << 10               // 整理后的源码超过这么多字节才分段
	mdChunkHead   = 512                    // 一段到这么多字节后遇到标题就另起一段
	mdChunkMax    = 4 << 10                // 一段到这么多字节后遇到哪个块都另起一段
	mdBottom      = 48                     // 一屏放得下时内容底下留的空白
	mdTop         = 24                     // 内容顶上的空白
	mdSide        = 24                     // 内容左右的空白
	mdTextW       = 900                    // 字最宽排到多少（gmd.Options.TextWidth）：一行太长，换行时找不到下一行
	mdSeekTries   = 8                      // 跳转等目标那一段排出来，最多等几帧
	mdIdleTrimAge = 2 * time.Minute        // 没有预览开着这么久以后，清一次图片和渲染结果的缓存
)

// mdView 是一个预览的状态，挂在标签上。
type mdView struct {
	src    *docs.Doc               // 源码从哪个标签来：就地预览是自己，旁边的预览是源标签
	raw    string                  // 正在显示的源码
	prep   *mdprep.Doc             // raw 整理的结果
	lines  []int                   // prep.Src 每行开头的偏移
	css    *wui.Signal[string]     // 全文的 <style>（HTML 块按它排，见 gmd.Options.CSS）
	macros *wui.Signal[string]     // 全文的公式里定义的宏（gmd.DocMacros）
	chunks *wui.Signal[[]*mdChunk] // 分段，至少一段
	big    *wui.Signal[bool]       // 大文件：分了段，用虚拟列表
	blank  *wui.Signal[bool]       // 空文件：没有可画的，写一句话
	rev    *wui.Signal[int]        // 换了一份整理结果、各段也跟上了（mdEnv.codeBlock）
	scroll *wui.ScrollState        //

	mdSync
}

// mdChunk 是预览的一段：几个相连的顶层块；不分段的整篇是一段。源码改了，没动的段还是原来那个。
type mdChunk struct {
	src   *wui.Signal[string] // 这段的源码，后面接上它用到的链接引用定义
	at    *wui.Signal[int]    // 在 prep.Src 里从哪起
	end   *wui.Signal[int]    // 到哪为止；-1 是一直到文末
	head  *wui.Signal[int]    // 第一块是标题时它的级别（定上边距）
	line  int                 // 第一行（从 0 起）
	slugs []string            // 分了段的：里面标题的 #名字，重复的按全文编号

	el     wui.Element // 排着的时候画它的元素和里面的块
	blocks gmd.Blocks
}

// laidOut 是这一段排出来了（Bounds 量得到）。
func (ch *mdChunk) laidOut() bool { return ch.el.Valid() && ch.el.Bounds().H > 0 }

// headings 是这一段里每个标题的 #名字，从上到下；没分段的整篇问画着它的视图。
func (ch *mdChunk) headings() []string {
	if ch.slugs != nil {
		return ch.slugs
	}
	return ch.blocks.Slugs()
}

func mdViewKey() docs.ExtKey[mdView] { return docs.ExtKey[mdView]{Name: "ui.mdView"} }

// mdViewOf 是 d 显示 src 的预览状态，没有就建一个；换了源文件（FollowSidePreview）从头来，滚动位置从新文件来。
func mdViewOf(d, src *docs.Doc) *mdView {
	v := docs.Ext(d, mdViewKey())
	if v.src != src {
		*v = mdView{
			src: src, css: wui.NewSignal(""), macros: wui.NewSignal(""), blank: wui.NewSignal(false), big: wui.NewSignal(false), rev: wui.NewSignal(0), scroll: wui.NewScrollState(),
			chunks: wui.NewSignalFunc([]*mdChunk(nil), slices.Equal),
		}
	}
	return v
}

// mdTrim 放掉隐藏着的预览整理好的源码，滚动位置留着；再显示时重新整理。
func mdTrim(d *docs.Doc) {
	v := docs.ExtIf(d, mdViewKey())
	if v == nil || v.src == nil {
		return
	}
	v.raw, v.prep, v.lines = "", nil, nil
	for _, ch := range v.chunks.Peek() {
		ch.src.Set("")
		ch.slugs = nil
	}
	v.src.TrimPreviewSource()
}

// mdPane 是画着的一个预览，它的钩子都从这里拿东西。
type mdPane struct {
	h     *winHook
	win   *app.Window
	ed    app.EdMod
	md    app.MDMod
	prefs app.PrefsMod
	acts  failSayActs
	focus app.WinMod
	mine  func() bool // 键盘归不归这一组（同 docContent 的 focused）
	d     *docs.Doc   // 预览所在的标签：链接、图片相对它的目录，跳转看它的 Anchor / AnchorLine
	v     *mdView

	th      *markdown.Theme
	strings gmd.Strings
	ink     mdInk
	rend    *wui.Memo[mdRend] // 渲染器（mdrender.go）
	linkVer *wui.Memo[uint64] // 行内代码里的路径查到哪一版了
	remote  *wui.Memo[bool]   // 设置里关了网上的图片
	dir     *wui.Memo[string] // 预览的文件在哪个目录
	caret   *wui.Memo[int]    // 源文件的光标在哪一行，没有是 -1；只有旁边的预览有

	view   wui.Element // 滚动的那个
	jump   func(k int) // 大文件：先把第 k 段滚到顶上
	nested []gmd.Blocks
	copy   mdCopy    // 大文件里复制（mdcopy.go）
	press  wui.Point // 指针最近按在窗口哪里：右键菜单是对着那里的（mdmenu.go）
	pics   mdPics    // 画出来的图片
	seeks  *wui.FrameLoop
	held   bool   // 上一个 view 收掉时带着键盘（keys）
	over   bool   // 指针在预览上
	cancel func() // 排着的重排
	quiet  func() // 排着的"编辑器跟过来以后再看一眼"
}

// markdownPreview 是 Markdown 的预览（focused 同 docContent）：靠左的一栏，字最宽 mdTextW，表格、图片、代码块用满标签（大文件是虚拟列表），点链接见 App.MarkdownLink。
func markdownPreview(win *app.Window, actApp failSayActs, actEd app.EdMod, actMD app.MDMod, actPrefs app.PrefsMod, actWin app.WinMod, d *docs.Doc, focused func() bool) {
	mdShown(win, actMD)
	pane := mdPane{win: win, acts: actApp, ed: actEd, md: actMD, prefs: actPrefs, focus: actWin, mine: focused, d: d}
	if !app.IsSidePreview(d) {
		pane.of(d).show()
		return
	}
	// 没锁定的跟着换到当前的 Markdown 标签；源文件的标签没了（关了、被预览标签顶掉了）的也是，换到下一个 Markdown 文件就又有内容
	h := hook()
	source := func() *docs.Doc {
		if s := app.PreviewSource(d); s != nil && actEd.GroupOf(s) != nil {
			return s
		}
		return nil
	}
	src := wui.NewSignal[*docs.Doc](nil)
	onBeat(func() {
		if actEd.FollowSidePreview(d) {
			h.changed() // 标签的标题跟着换了
		}
		src.Set(source())
	})
	wui.DynamicOn(src.Get, func(s *docs.Doc) {
		if s != nil {
			pane.of(s).show()
			return
		}
		remake(func() bool { return app.PreviewLocked(d) }, func(locked bool) {
			hint := i18n.T("打开一个 Markdown 文件，预览就跟过去")
			if locked {
				hint = app.KeyHint("view.markdownSidePreview", "在源文件上按 %s 再开旁边的预览", "在源文件上再开旁边的预览")
			}
			message(iconEye, i18n.T("源文件的标签关了"), hint)
		})
	})
}

// mdIdle 数着窗口里开着几个预览；一个也没有了过一阵清缓存。
type mdIdle struct {
	shown  int
	cancel func()
}

// mdShown 记下多开了一个预览，到它收掉为止；都收掉以后 mdIdleTrimAge 还没有再开，图片和渲染结果的缓存缩到空闲的大小。
func mdShown(win *app.Window, md app.MDMod) {
	idle, c := &winOf(win).mdIdle, wui.Current()
	idle.shown++
	if idle.cancel != nil {
		idle.cancel()
		idle.cancel = nil
	}
	wui.OnCleanup(func() {
		idle.shown--
		if idle.shown > 0 {
			return
		}
		idle.cancel = c.After(mdIdleTrimAge, func() {
			idle.cancel = nil
			md.TrimIdleImages(mdIdleTrimAge)
			md.TrimIdleRender(mdIdleTrimAge)
		})
	})
}

// of 是照 m（应用那几个和标签 d 填好了）画源文件 src 的预览。
func (base mdPane) of(src *docs.Doc) *mdPane {
	m := &base
	m.h, m.v, m.strings, m.ink = hook(), mdViewOf(m.d, src), mdStrings(), newMDInk(theme())
	m.rend = read(m.readRend)
	m.linkVer = read(func() uint64 { return m.md.CodeLinkVer(m.d) })
	m.remote = read(func() bool { return m.win.Settings().NoRemoteImages })
	m.dir = read(m.d.Dir)
	if m.d != src {
		m.caret = read(func() int {
			if p, ok := src.Cursor(); ok {
				return p.Line
			}
			return -1
		})
	}
	return m
}

// side 是旁边的预览：和源文件的编辑器对着滚。
func (m *mdPane) side() bool { return m.v.src != m.d }

// show 画预览：换上现在的源码，建视图，之后每次跳一下都看看源码、编辑器、跳转的请求有没有动。
func (m *mdPane) show() {
	v := m.v
	m.adopt()
	wui.OnCleanup(func() {
		for _, cancel := range []func(){m.cancel, m.quiet} {
			if cancel != nil {
				cancel()
			}
		}
	})
	type shape struct {
		blank     bool   // 一个字也没有
		big, rend bool   // 渲染器有了、没了整个重做：$…$ 认不认是解析的时候定的
		code      string // 代码的字体（设置里的编辑器字体）：换了重排
	}
	code := read(func() string { return m.md.EditorFont().Family })
	wui.DynamicOn(func() shape { return shape{v.blank.Get(), v.big.Get(), m.rend.Get().r != nil, code.Get()} }, func(s shape) {
		m.th = mdTheme(s.code)
		switch {
		case s.blank:
			m.blank()
		case s.big:
			m.list()
		default:
			m.page()
		}
	})
	v.peek = nil
	m.d.SetPreviewView(m)
	wui.OnCleanup(func() {
		if m.d.PreviewView() == docs.PreviewView(m) {
			m.d.SetPreviewView(nil)
		}
	})
	m.seeks = wui.OnFrame(func(wui.Frame) bool { return m.seek() })
	onBeat(func() {
		m.poll()
		m.followEditor()
		if m.seek() {
			m.seeks.Start()
		}
	})
	if !m.side() {
		wui.Watch(v.scroll.Y, func(_, _ float32) { m.reading() })
	} else {
		wui.Watch(v.scroll.Y, func(_, _ float32) { m.leadEditor() })
		// 头一帧排完，一起打开的编辑器也排出来了：记下它停在哪，以后滚了才知道
		wui.Watch(func() bool { return v.scroll.MaxY() > 0 }, func(_, _ bool) { m.followEditor() })
	}
}

// label 是预览给读屏的名字：就地的和旁边的一个写法。
func (m *mdPane) label() *wui.Memo[string] {
	return read(func() string { return i18n.Tf("预览 %s", m.d.Title) })
}

// blank 是空文件：说一声，不留一片白；写了字就换成 page。
func (m *mdPane) blank() {
	m.jump = func(int) {}
	m.view = wui.Column().Style(style.Grow(1), style.MinHeight(0)).Label(m.label())
	m.keys()
	m.view.Children(func() { message(iconFile, i18n.T("这个文件是空的"), "") })
}

// page 是不分段的整篇。
func (m *mdPane) page() {
	v := m.v
	m.jump = func(int) {}
	m.view = wui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).TrackScroll(v.scroll).Label(m.label())
	m.track(m.view)
	m.keys()
	view := m.view.Size()
	m.view.Children(func() {
		body := wui.Column().Style(style.AlignSelf(style.Stretch), style.NoShrink(true))
		var text wui.Element
		body.Children(func() { text = m.chunk(v.chunks.Peek()[0]) })
		size := text.Size()
		body.Style(style.Dynamic(func() style.Attr {
			viewH := view.Get().Height
			bottom := float32(mdBottom)
			if size.Get().Height+mdTop > viewH {
				bottom = m.tail(viewH)
			}
			return style.Padding(mdTop, mdSide, bottom)
		}))
	})
}

// list 是分了段的大文件：虚拟列表，一段一行。
func (m *mdPane) list() {
	v, th := m.v, m.th
	var view wui.Reader[wui.Size]
	list := wui.List(v.chunks, func(ch *mdChunk) *mdChunk { return ch }, func(ch *mdChunk, r wui.ListRow) {
		row := wui.Column().Style(style.AlignSelf(style.Stretch), style.Dynamic(func() style.Attr {
			i, top, bottom := r.Index(), mdEm(th, th.BlockSpacing), float32(0)
			if i == 0 {
				top = mdTop
			} else if head := ch.head.Get(); head > 0 {
				top = max(top, mdEm(th, th.Headings[head-1].Top))
			}
			if i == len(v.chunks.Get())-1 {
				bottom = m.tail(view.Get().Height)
			}
			return style.Padding(top, mdSide, bottom)
		}))
		row.Children(func() { m.chunk(ch) })
	}).EstimatedRowHeight(mdEm(th, 24))
	list.Style(style.Grow(1), style.MinHeight(0))
	m.view = m.copying(list.TrackScroll(v.scroll).Label(m.label()))
	view = m.view.Size()
	m.jump = func(k int) { list.ScrollTo(k, style.Start) }
	m.track(m.view)
	m.keys()
}

// keys 让滚动的那个拿键盘：⇧⌘V、链接、‹ › 打开预览以后空格、PgDn、⌘↓ 就能滚，不用先点一下。
func (m *mdPane) keys() {
	view := m.view.Focusable().FocusRing(false)
	takeFocus(view, func() bool { return m.mine() && m.focus.TakeFocus(app.FocusEditor) })
	if m.held { // 上一个视图带着键盘重做了（渲染器有了、换了字体、大小过了分段的门槛）
		m.held = false
		view.Focus()
	}
	wui.OnCleanup(func() { m.held = view.FocusWithin() })
}

// tail 是比视图高的内容底下留多少空白：照编辑器的 scrollBeyondLastLine（ged 的 Diff.tail），能把最后一块滚到顶上，
// 只露出它最后一点——跟着编辑器滚到文末时两边都停在最后一行，不是预览先到底、编辑器还往下走一大截。
// 一屏放得下的不加（加了反而能滚）。
func (m *mdPane) tail(viewH float32) float32 { return max(mdBottom, viewH-mdEm(m.th, 2)) }

// chunk 画一段。
func (m *mdPane) chunk(ch *mdChunk) wui.Element {
	e := m.env(func() *mdprep.Doc { return m.v.prep }, 0, 0, mdTextW)
	e.chunk = ch
	e.o.ShareSelection = m.v.big.Peek() // 分段的由列表管选区，一段接着一段
	el, bs := gmd.ViewBlocks(ch.src, e.o)
	ch.el, ch.blocks = el, bs
	wui.OnCleanup(func() {
		if ch.el == el {
			ch.el, ch.blocks = wui.Element{}, gmd.Blocks{}
		}
	})
	return el
}

// keepNested 记着开着的 <details> 这些里面的块：#标题 也在里面找。
func (m *mdPane) keepNested(bs gmd.Blocks) {
	m.nested = append(m.nested, bs)
	wui.OnCleanup(func() { m.nested = slices.DeleteFunc(m.nested, func(x gmd.Blocks) bool { return x == bs }) })
}

// poll 看源码动了没有：停下来 mdSettle 才换上。
func (m *mdPane) poll() {
	if m.v.src.PreviewSource() == m.v.raw {
		return
	}
	if m.cancel != nil {
		if m.v.src.PreviewSource() == m.v.pending {
			return
		}
		m.cancel()
	}
	m.v.pending = m.v.src.PreviewSource()
	m.cancel = m.h.c.After(mdSettle, func() {
		m.cancel, m.v.pending = nil, ""
		m.adopt()
		m.h.changed()
	})
}

// adopt 换上现在的源码。
func (m *mdPane) adopt() {
	v, src := m.v, m.v.src.PreviewSource()
	if v.prep != nil && src == v.raw {
		return
	}
	v.adopt(src)
	m.md.RecheckCodeLinks(m.d)                                            // 内容变了，行内代码里的路径重新看（新建的文件也认得出）
	m.h.c.Post(func() { v.rev.Update(func(n int) int { return n + 1 }) }) // 等各段的视图先跟上
}

// adopt 换上新的源码：整理、记下行首，大的分段，没动的段留着。
func (v *mdView) adopt(src string) {
	v.raw, v.prep = src, v.prep.Next(src)
	text := v.prep.Src
	v.lines = append(v.lines[:0], 0)
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			v.lines = append(v.lines, i+1)
		}
	}
	v.css.Set(gmd.DocCSS(text))
	v.macros.Set(gmd.DocMacros(src))
	parts := []mdPart{{src: text, end: -1}}
	big := len(text) > mdChunkMin && !v.prep.Footnotes
	if big {
		parts = mdSplit(v.prep)
	}
	v.chunks.Set(mdMatch(v.chunks.Peek(), parts, v.lineOf))
	v.big.Set(big)
	v.blank.Set(strings.TrimSpace(src) == "")
}

// lineOf 是 prep.Src 里偏移 off 在第几行（从 0 起）。
func (v *mdView) lineOf(off int) int { return sort.SearchInts(v.lines, off+1) - 1 }

// mdPart 是 mdSplit 分出来的一段，[start, end) 是在 prep.Src 里的偏移，最后一段的 end 是 -1。
type mdPart struct {
	start, end int
	src        string
	head       int
	slugs      []string
}

// mdSplit 把 prep.Src 按顶层块分段：一段到 mdChunkHead 后遇到标题、到 mdChunkMax 后遇到哪块都另起；段从块所在行的行首起。
func mdSplit(prep *mdprep.Doc) []mdPart {
	src := prep.Src
	doc := parser.New(parser.Default | parser.ExtDollarMath)
	doc.Set(src)
	slugs := gmd.Slugs(doc)
	var parts []mdPart
	cur := mdPart{head: -1}
	for j := range doc.Children(0) {
		b := doc.Block(j)
		ls := strings.LastIndexByte(src[:b.Start], '\n') + 1
		if ls > cur.start && (b.Kind == parser.Heading && ls-cur.start >= mdChunkHead || ls-cur.start >= mdChunkMax) {
			cur.end = ls
			parts = append(parts, cur)
			cur = mdPart{start: ls, head: -1}
		}
		if cur.head < 0 {
			cur.head = 0
			if b.Kind == parser.Heading {
				cur.head = b.Level
			}
		}
		for k := j; k < b.Next; k++ { // 引用、列表里的标题也跳得到
			if doc.Block(k).Kind == parser.Heading {
				cur.slugs, slugs = append(cur.slugs, slugs[0]), slugs[1:]
			}
		}
	}
	cur.end = len(src)
	parts = append(parts, cur)
	for i := range parts {
		p := &parts[i]
		p.head = max(p.head, 0)
		p.src = prep.WithDefs(src[p.start:p.end])
	}
	parts[len(parts)-1].end = -1
	return parts
}

// mdMatch 把新分的段对到原来的段上：头尾一样的还是原来那些，中间改了的按次序接着用，画着它们的视图只改变了的块。
func mdMatch(old []*mdChunk, parts []mdPart, lineOf func(int) int) []*mdChunk {
	same := func(i, j int) bool { return old[i].src.Peek() == parts[j].src }
	head := 0
	for head < min(len(old), len(parts)) && same(head, head) {
		head++
	}
	tail := 0
	for tail < min(len(old), len(parts))-head && same(len(old)-1-tail, len(parts)-1-tail) {
		tail++
	}
	out := make([]*mdChunk, len(parts))
	for j, p := range parts {
		i := j
		if j >= len(parts)-tail {
			i = j + len(old) - len(parts)
		} else if j >= len(old)-tail {
			i = -1 // 中间多出来的
		}
		ch := &mdChunk{}
		if i >= 0 {
			ch = old[i]
		} else {
			ch.src, ch.at, ch.end, ch.head = wui.NewSignal(""), wui.NewSignal(0), wui.NewSignal(0), wui.NewSignal(0)
		}
		if ch.src.Peek() != p.src {
			ch.src.Set(strings.Clone(p.src)) // 不留着整篇：改一处、换一份，没动的段会把旧的每一份都留住
		}
		ch.at.Set(p.start)
		ch.end.Set(p.end)
		ch.head.Set(p.head)
		ch.line, ch.slugs = lineOf(p.start), p.slugs
		out[j] = ch
	}
	return out
}

// seek 照 d.AnchorLine（大纲里点了一项、旁边的编辑器滚了）、d.Anchor（点了 #标题 的链接）把那一块滚到视图最上面；
// 没有这个标题就提示。目标还没排出来时先把它那一段滚进来，返回真：下一帧再来。
func (m *mdPane) seek() (again bool) {
	d, v := m.d, m.v
	if v.restIn > 0 { // 滚到了源码带过来的地方：排好了量一下停在哪一行
		if v.restIn--; v.restIn == 0 {
			v.rest, _ = m.TopLine()
		}
		again = true
	}
	if d.Anchor == "" && d.AnchorLine <= 0 {
		v.tries = 0
		return again
	}
	if v.tries++; v.tries > mdSeekTries { // 预览没在画（窗口太小、藏着）：不找了
		d.LineFound()
		d.HeadingFound()
		v.tries = 0
		return false
	}
	if d.AnchorLine > 0 {
		if m.seekLine() {
			if v.peek != nil && v.peek.done {
				v.peek = nil
			}
			if d.FromSource() {
				v.restIn = 2
			}
			d.LineFound()
			v.tries = 0
			again = again || v.restIn > 0
		} else {
			again = true
		}
	}
	if d.Anchor != "" {
		switch found, ok := m.seekHeading(d.Anchor); {
		case found:
			d.HeadingFound()
			v.tries = 0
		case !ok:
			m.acts.SayNot(i18n.Tf("没有叫 #%s 的标题", d.Anchor))
			d.HeadingFound()
			v.tries = 0
			m.h.changed()
		default:
			again = true
		}
	}
	return again
}

// seekLine 滚到第 d.AnchorLine 行；它那一段还没排出来返回假。
func (m *mdPane) seekLine() bool {
	v, chunks := m.v, m.v.chunks.Peek()
	L := m.d.AnchorLine - 1
	if L <= 0 && m.d == v.src { // 开头连着顶上的留白；旁边的预览跟着编辑器一帧一帧滚，不在最后一帧多跳这一截
		v.scroll.ScrollTo(0, 0)
		return true
	}
	k := max(sort.Search(len(chunks), func(i int) bool { return chunks[i].line > int(L) })-1, 0)
	ch := chunks[k]
	if !ch.laidOut() {
		m.jump(k)
		return false
	}
	v.blocks = v.laidBlocks()
	i := sort.Search(len(v.blocks), func(i int) bool { return v.blocks[i].line > int(L) }) - 1
	if i = max(i, 0); i < len(v.blocks) { // 一块也没有的（空文件）就算到了
		m.scrollTo(v.blocks[i].r.Y + v.offset(i, L) - m.covered())
	}
	return true
}

// offset 是第 i 块里第 L 行在它顶下面多远，和 lineAt 反过来：这块的第一行到下一块的第一行按屏幕行摊在这块的顶到下一块的顶上。
func (v *mdView) offset(i int, L float64) float32 {
	b := v.blocks[i]
	if b.r.H <= 0 || L <= float64(b.line) {
		return 0
	}
	r0, r1 := v.row(float64(b.line)), v.row(float64(b.next))
	if r1 <= r0 {
		return 0
	}
	return float32(min((v.row(L)-r0)/(r1-r0), 1)) * (v.spanEnd(v.blocks, i) - b.r.Y)
}

// seekHeading 滚到标题 #slug：found 是滚到了，ok 为 false 是没有这个标题。
func (m *mdPane) seekHeading(slug string) (found, ok bool) {
	chunks := m.v.chunks.Peek()
	for k, ch := range chunks {
		n := slices.Index(ch.headings(), slug)
		if n < 0 {
			continue
		}
		m.ed.NoteAnchor(m.d)
		if !ch.laidOut() {
			m.jump(k)
			return false, true
		}
		if b, ok := ch.blocks.Heading(n); ok {
			m.scrollTo(b.Bounds().Y)
			return true, true
		}
	}
	for _, bs := range m.nested {
		if b, ok := bs.Heading(slices.Index(bs.Slugs(), slug)); ok && b.Bounds().H > 0 {
			m.ed.NoteAnchor(m.d)
			m.scrollTo(b.Bounds().Y)
			return true, true
		}
	}
	return false, len(chunks) == 1 && !chunks[0].laidOut()
}

// scrollTo 把窗口坐标 y 那里滚到视图最上面。
func (m *mdPane) scrollTo(y float32) {
	st := m.v.scroll
	at := wui.Untrack(st.Y)
	if to := max(at+y-m.view.Bounds().Y, 0); abs32(to-at) >= 0.01 {
		st.ScrollTo(0, to)
	}
}

// linkTip 是 Preview 钩子（mdlinks.go）。
func (m *mdPane) linkTip(dest string) func(wui.Element) { return mdLinkPreview(m.d, os.Stat, dest) }
