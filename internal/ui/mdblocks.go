package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/mdprep"
)

// 这个文件是预览里 mygo 不画、或画得不像 GitHub 的几种块：front matter 卡片、跨块的 <details> / <div align>（mdprep 换成的围栏）、
// 只有图片（或包着图片的链接）的 Markdown 段落、图片错误提示与代码里的路径链接。

const mdMaxDepth = 6 // <details> 套 <details>…最多套几层（再深的照源码显示）

// mdEnv 是一个 gmd 视图（不分段的整篇、大文件的一段、<details> 里的正文、表格的单元格）的选项和它的钩子要用的。
type mdEnv struct {
	*mdPane
	o     *gmd.Options
	prep  func() *mdprep.Doc // 视图画的源码是从哪份整理结果来的；钩子里现取
	chunk *mdChunk           // 顶层的那段，嵌套的是 nil
	depth int
	align style.Alignment // 外面的 <div align> / <p align>：图片一行靠哪边
	textW float32         // 字最宽排到多少（gmd.Options.TextWidth）：<details>、引用里的扣掉它们的边
}

// env 建一个视图的选项。在建这个视图的地方调：它跟着的那些（全文的 <style>、渲染器、网上图片的开关）和视图一起没。
func (m *mdPane) env(prep func() *mdprep.Doc, depth int, align style.Alignment, textW float32) *mdEnv {
	e := &mdEnv{mdPane: m, prep: prep, depth: depth, align: align, textW: textW}
	o := &gmd.Options{
		Theme: m.th, Strings: m.strings, ShareSelection: true, TextWidth: textW, Backdrop: editorBg(theme()),
		Image: m.md.ImageSource(m.d), ImageVer: m.h.pulse.Follow, ImageError: mdImageError,
		OnLink:   m.openLink,
		LinkMenu: m.linkMenu,
		Preview:  m.linkTip,
		CodeLink: m.codeLink, CodeLinkVer: m.linkVer.Get,
		CodeBlock: e.codeBlock, Block: e.block,
		Original: func(md string) string { return prep().Restore(md) },
	}
	e.o = o
	m.renderHooks(o)
	type asked struct {
		css    string
		macros string
		rend   mdRend
		remote bool
		dir    string // 图片相对它：改名、换了源文件
	}
	first := true
	wui.Watch(func() asked {
		return asked{e.css(m.v.css.Get()), m.v.macros.Get(), m.rend.Get(), m.remote.Get(), m.dir.Get()}
	}, func(now, _ asked) {
		o.CSS = now.css
		if !first {
			o.Refresh()
		}
		first = false
	})
	return e
}

// css 是视图的样式表：全文的，加上外面的对齐（HTML 块里的字也要居中）。
func (e *mdEnv) css(doc string) string {
	a := mdAlignName(e.align)
	if a == "" {
		return doc
	}
	return "body{text-align:" + a + "}\n" + doc
}

// mdAlignName 是 a 在 HTML 里怎么写；靠左的（默认）为空。
func mdAlignName(a style.Alignment) string {
	switch a {
	case style.Center:
		return "center"
	case style.End:
		return "right"
	}
	return ""
}

func (e *mdEnv) em(v float32) float32 { return mdEm(e.th, v) }

// block 是 Block 钩子：顶层的块放上光标竖条、标题链接，再接手只有图片的段落、带图片的表格。
func (e *mdEnv) block(doc *parser.Document, i int) bool {
	b := doc.Block(i)
	if e.chunk != nil && b.Parent == 0 {
		linked := b.Kind == parser.Heading && markdown.Slug(parser.PlainText(doc.Inlines(i))) != "" // 只有标点、emoji 的没有名字
		e.marks(e.chunk, gmd.Here(), linked)
	}
	switch b.Kind {
	case parser.Paragraph:
		if items := mdImageItems(doc, i); items != nil {
			e.images(items)
			return true
		}
	case parser.Table:
		if tableHasImage(doc, i) {
			e.imageTable(doc, i)
			return true
		}
	}
	return false
}

// codeBlock 是 CodeBlock 钩子：mdprep 的围栏画成卡片、折叠块，别的照 gmd 的。
func (e *mdEnv) codeBlock(b *gmd.CodeBlockView) {
	if b.Language != mdprep.Lang {
		gmd.DefaultCodeBlock(b)
		return
	}
	// 这一段现在是什么：源码变了跟着变。整理结果换了（开标签改了，围栏里面的字没变）由 rev 告诉
	region := func() mdprep.Region {
		code := b.Code()
		e.v.rev.Get()
		if r := e.prep().Region(b.Info, code); r != nil {
			return *r
		}
		return mdprep.Region{Kind: mdNoRegion}
	}
	later := gmd.Later()
	open := map[mdprep.Kind]*wui.Signal[bool]{} // 卡片、折叠块开没开：改了里面的字、换了标题，重做也留着
	wui.DynamicOn(func() mdprep.Kind { return region().Kind }, func(k mdprep.Kind) {
		later(func() {
			switch k {
			case mdNoRegion: // 源码里自己写的 ```grove-region
				gmd.DefaultCodeBlock(b)
			case mdprep.FrontMatter:
				e.frontMatter(region, open)
			default:
				e.container(region, open)
			}
		})
	})
}

const mdNoRegion = ^mdprep.Kind(0)

// openState 是 open 里 k 那一种的开关，没有时从 first 起。
func openState(open map[mdprep.Kind]*wui.Signal[bool], k mdprep.Kind, first func() bool) *wui.Signal[bool] {
	if open[k] == nil {
		open[k] = wui.NewSignal(wui.Untrack(first))
	}
	return open[k]
}

// frontMatter 是文件开头的元数据：平时只有一行（是什么格式、几项），点了展开；读出了键值的一行一项，没读出的照原样等宽显示。
func (e *mdEnv) frontMatter(region func() mdprep.Region, open map[mdprep.Kind]*wui.Signal[bool]) {
	th := e.th
	isOpen := openState(open, mdprep.FrontMatter, func() bool { return false })
	card := wui.Column().Style(style.AlignSelf(style.Stretch), style.MaxWidth(e.textW), style.Background(th.CodeBlockBackground), style.BorderWidth(1), style.BorderColor(th.CodeBlockBorder),
		style.Radius(th.CodeBlockRadius), style.Overflow(style.Clip), style.FontSize(e.em(0.86)))
	card.Role(wui.RoleGroup).Label(i18n.T("元数据")).Children(func() {
		p := wui.CollapsibleBase(isOpen)
		p.Trigger.Style(style.AlignSelf(style.Stretch), style.Align(style.Center), style.Gap(6), style.Padding(e.em(0.45), e.em(0.85)), style.Cursor(style.CursorPointer)).
			Label(i18n.T("元数据"))
		p.Trigger.Children(func() {
			e.chevron(isOpen)
			wui.Text(i18n.T("元数据")).Style(style.TextColor(th.Muted), style.FontWeight(600)).Unselectable()
			wui.Text(func() string {
				r := region()
				n := strings.ToUpper(r.Format)
				if len(r.Meta) > 0 {
					n = i18n.Tn("%s · %d 项", n, len(r.Meta))
				}
				return n
			}).Style(style.TextColor(faintInk(theme()))).Unselectable()
		})
		p.Panel(func(body wui.Element) {
			body.Style(style.AlignSelf(style.Stretch), style.Padding(0, e.em(0.85), e.em(0.6)))
			wui.DynamicOn(func() string { return region().Code }, func(code string) {
				meta := wui.Untrack(func() []mdprep.KV { return region().Meta })
				if len(meta) == 0 {
					wui.Text(strings.TrimRight(code, "\n")).Style(style.Font(th.CodeFont), style.TextColor(th.Text)).Selectable()
					return
				}
				// 名字一栏照最长的那个，太长的截断；值占剩下的
				wui.Box().Style(style.AlignSelf(style.Stretch), style.Columns(style.Tracks(style.FitContent(), style.Fr(1))),
					style.GapY(e.em(0.3)), style.GapX(e.em(1.2)), style.Align(style.Start)).Children(func() {
					for _, kv := range meta {
						wui.Text(kv.Key).Style(style.Font(th.CodeFont), style.TextColor(th.Muted), style.MaxWidth(e.em(18)), style.SingleLine(true), style.Ellipsis("…"))
						wui.Text(kv.Value).Style(style.TextColor(th.Text), style.MinWidth(0))
					}
				})
			})
		})
	})
}

// chevron 是折叠块标题前面的箭头。
func (e *mdEnv) chevron(open *wui.Signal[bool]) {
	wui.Icon(func() *wui.SVG {
		if open.Get() {
			return iconChevron
		}
		return iconChevronRight
	}).Style(style.FontSize(iconInline), style.TextColor(e.th.Muted))
}

// mdBoxOf 是跨块的 HTML 容器的开标签写的。
type mdBoxOf struct {
	tag, summary string
	align        style.Alignment
	open         bool
	head         string // 开标签那个块里剩下的 HTML（一行 <img> 之类）
}

func mdBoxFrom(r *mdprep.Region) mdBoxOf {
	o := r.Opener()
	b := mdBoxOf{tag: r.Tag, summary: o.Summary, open: o.Open, head: o.HTML}
	switch o.Align {
	case "center":
		b.align = style.Center
	case "right":
		b.align = style.End
	}
	return b
}

// container 是跨块的 HTML 容器：<details> 折叠块（标题取 <summary>，带 open 的一开始展开），<div align> 等按 align 对齐，
// <blockquote> 是引用。开标签改了重做，里面的字改了只改里面。
func (e *mdEnv) container(region func() mdprep.Region, open map[mdprep.Kind]*wui.Signal[bool]) {
	th := e.th
	if e.depth >= mdMaxDepth {
		wui.Text(func() string { r := region(); return r.Before + r.Open + r.Body + "</" + r.Tag + ">" }).
			Style(style.Font(th.CodeFont), style.FontSize(e.em(th.CodeSize)), style.TextColor(th.Muted)).Selectable()
		return
	}
	body := func() string { return e.prep().WithDefs(region().Body) }
	wui.DynamicOn(func() string { return region().Before }, func(before string) {
		if before != "" {
			e.o.HTMLView(before)
		}
	})
	later := gmd.Later()
	wui.DynamicOn(func() mdBoxOf { r := region(); return mdBoxFrom(&r) }, func(b mdBoxOf) {
		later(func() {
			switch b.tag {
			case "details":
				if b.summary == "" {
					b.summary = e.strings.Details
				}
				isOpen := openState(open, mdprep.Container, func() bool { return b.open })
				e.details(b.summary, isOpen, func(panel wui.Element) { e.containerBody(panel, b, body, 2*e.em(mdDetailsPad)+2) })
			case "blockquote":
				e.containerBody(wui.Column().Style(style.AlignSelf(style.Stretch), style.BorderWidth(0, 0, 0, th.QuoteBarWidth), style.BorderColor(th.QuoteBar),
					style.PaddingLeft(e.em(0.85)), style.TextColor(th.QuoteText)), b, body, th.QuoteBarWidth+e.em(0.85))
			default:
				e.containerBody(wui.Column().Style(style.AlignSelf(style.Stretch)), b, body, 0)
			}
		})
	})
}

const mdDetailsPad = 0.9 // <details> 展开以后左右的空白，em

// details 画跨块 <details> 的折叠卡片，和字一样宽。
func (e *mdEnv) details(summary string, open *wui.Signal[bool], panel func(body wui.Element)) {
	th := e.th
	card := wui.Column().Style(style.AlignSelf(style.Stretch), style.MaxWidth(e.textW), style.BorderWidth(1), style.BorderColor(th.CodeBlockBorder), style.Radius(th.CodeBlockRadius), style.Overflow(style.Clip))
	later := gmd.Later()
	card.Role(wui.RoleGroup).Label(summary).Children(func() {
		p := wui.CollapsibleBase(open)
		p.Trigger.Style(style.AlignSelf(style.Stretch), style.Align(style.Center), style.Gap(e.em(0.4)), style.Padding(e.em(0.45), e.em(0.75)),
			style.Cursor(style.CursorPointer), style.Hover(style.Background(th.CodeBackground)), style.Dynamic(func() style.Attr {
				if !open.Get() {
					return style.Attr{}
				}
				return style.Of(style.BorderWidth(0, 0, 1, 0), style.BorderColor(th.CodeBlockBorder))
			})).Label(summary)
		p.Trigger.Children(func() {
			e.chevron(open)
			wui.Text(summary).Style(style.FontWeight(th.StrongWeight), style.Grow(1), style.MinWidth(0))
		})
		p.Panel(func(wui.Element) {
			later(func() {
				panel(wui.Column().Style(style.AlignSelf(style.Stretch), style.Padding(e.em(0.7), e.em(mdDetailsPad))))
			})
		})
	})
}

// containerBody 画容器里的：开标签那个块里剩下的 HTML 在前，正文的 Markdown 在后，按 b.align 对齐；inset 是容器自己的边占了多宽。
func (e *mdEnv) containerBody(el wui.Element, b mdBoxOf, body func() string, inset float32) {
	a := mdAlignName(b.align)
	if a != "" {
		el.Style(style.TextAlign(b.align), style.Align(b.align), style.MaxWidth(e.textW)) // 居中是在字的那一栏里居中，图片也是
	}
	el.Children(func() {
		if b.head != "" {
			head := b.head
			if a != "" {
				head = `<div align="` + a + `">` + head + `</div>`
			}
			e.o.HTMLView(head)
		}
		wui.Column().Style(style.AlignSelf(style.Stretch)).Children(func() { e.nested(body, b.align, e.textW-inset) })
	})
}

// nested 画一段嵌套的 Markdown（<details> 的正文、<div align> 里的内容），和外面共用选区。
func (e *mdEnv) nested(body func() string, align style.Alignment, textW float32) {
	var prep *mdprep.Doc
	text := wui.NewMemo(body)
	src := wui.NewMemo(func() string { // 正文变了才重新整理
		prep = prep.Next(text.Get())
		return prep.Src
	})
	n := e.env(func() *mdprep.Doc { return prep }, e.depth+1, align, textW)
	_, bs := gmd.ViewBlocks(src, n.o)
	e.keepNested(bs)
}

// mdImageError 把图片加载错误转成占位块上的悬停提示文案（gmd 的图和 image 共用）。
func mdImageError(err error) string {
	switch {
	case app.RemoteImagesOff(err):
		return i18n.T("设置里关了网上的图片")
	case err != nil:
		return i18n.Tf("读不出图片：%v", err)
	}
	return ""
}

// mdImg 是一排图片里的一张。
type mdImg struct {
	src, alt, title, href string
}

// mdImageItems 是第 i 段的图片：段落里只有图片、包着图片的链接和空白时给出，不然 nil。
func mdImageItems(doc *parser.Document, i int) []mdImg {
	in := doc.Inlines(i)
	var items []mdImg
	space := func(n *parser.Inline) bool {
		switch n.Kind {
		case parser.SoftBreak, parser.LineBreak:
			return true
		case parser.Text:
			return strings.TrimSpace(n.Text) == ""
		case parser.HTML:
			return mdIsBr(n.Text)
		}
		return false
	}
	img := func(k int, href string) mdImg {
		n := &in[k]
		return mdImg{src: n.Dest, title: n.Title, alt: parser.PlainText(in[k+1 : n.Next]), href: href}
	}
	for k := 0; k < len(in); k = in[k].Next {
		n := &in[k]
		switch {
		case n.Kind == parser.Image:
			if n.Pending {
				return nil
			}
			items = append(items, img(k, ""))
		case n.Kind == parser.Link:
			got := false
			for j := k + 1; j < n.Next; j = in[j].Next {
				switch {
				case in[j].Kind == parser.Image:
					items, got = append(items, img(j, n.Dest)), true
				case !space(&in[j]):
					return nil
				}
			}
			if !got {
				return nil
			}
		case !space(n):
			return nil
		}
	}
	return items
}

func mdIsBr(s string) bool {
	s = strings.ToLower(strings.ReplaceAll(s, " ", ""))
	return s == "<br>" || s == "<br/>"
}

// images 是一排图片：放不下折行，按 e.align 对齐。
func (e *mdEnv) images(items []mdImg) {
	row := wui.Row().Style(style.Wrap(true), style.Gap(e.em(0.3)), style.AlignSelf(style.Stretch), style.Align(style.Center))
	if e.align == style.Center || e.align == style.End {
		row.Style(style.Justify(e.align))
	}
	row.Children(func() {
		for _, it := range items {
			e.image(it)
		}
	})
}

// image 是一张图片：读好了按本来的大小、最宽一栏宽；没好时是写着说明的一小块；包在链接里的点了开链接。
func (e *mdEnv) image(it mdImg) {
	th := e.th
	pic := e.o.Picture(it.src)
	wui.DynamicOn(pic.Look, func(im gmd.PictureLook) {
		var box wui.Element
		tip := it.title
		if im.W > 0 && im.H > 0 {
			box = pic.Box(it.alt).Style(style.MaxWidth(style.Percent(100)), style.Width(im.W), style.AspectRatio(im.W/im.H), style.Shrink(1))
			if im.H >= 48 && im.W >= 48 {
				box.Style(style.Radius(e.em(0.3)), style.Overflow(style.Clip))
			}
		} else {
			label := it.alt
			if label == "" {
				label = e.strings.Image
			}
			box = wui.Row().Style(style.Padding(e.em(0.3), e.em(0.6)), style.Radius(e.em(0.3)), style.Background(th.CodeBackground)).Role(wui.RoleImage).Label(it.alt)
			box.Children(func() {
				wui.Text(label).Style(style.TextColor(th.Muted), style.FontSize(e.em(0.8)), style.SingleLine(true))
			})
			if it.href == "" && it.title == "" {
				tip = mdImageError(im.Err)
			}
		}
		if it.href != "" {
			tip = strings.TrimSpace(it.title + "\n" + it.href)
			box.Style(style.Cursor(style.CursorPointer)).Description(it.href).OnClick(func() { e.openLink(it.href) })
		}
		if tip != "" {
			box.Tooltip(tip)
		}
	})
}

// openLink 开预览里点的链接。
func (m *mdPane) openLink(u string) {
	m.md.MarkdownLink(m.d, u)
	m.h.changed()
}

// codeLink 是 CodeLink 钩子：`src/app.go`、`docs/guide.md:12` 这种行内代码，相对文件所在目录或仓库根找得到就成链接。
// 找不找得到要看磁盘，交给 app（MDMod.CodeLink：后台看、记在标签上）；这里只先认出像不像路径。
func (m *mdPane) codeLink(code string) (string, bool) {
	if len(code) < 3 || len(code) > 200 || strings.ContainsAny(code, " \t\n<>\"'`|*?") || !strings.ContainsAny(code, "./") ||
		strings.Contains(code, "://") || strings.HasPrefix(code, "-") {
		return "", false
	}
	p := code
	if i := strings.IndexByte(p, ':'); i > 0 {
		p = p[:i]
	}
	if strings.HasSuffix(p, ".") || !strings.ContainsAny(p, "/") && !strings.Contains(strings.TrimPrefix(p, "."), ".") {
		return "", false
	}
	return m.md.CodeLink(m.d, code, p)
}
