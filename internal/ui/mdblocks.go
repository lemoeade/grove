package ui

import (
	"strings"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/mdprep"
)

// 这个文件是预览里 mygo 不画、或画得不像 GitHub 的几种块：front matter 卡片、跨块的 <details> / <div align>（mdprep 换成的围栏）、
// 只有图片（或包着图片的链接）的 Markdown 段落、图片错误提示与代码里的路径链接。

// codeBlock 是 CodeBlock 钩子：mdprep 的围栏画成卡片、折叠块，别的照 mygo 的。
func (e *mdEnv) codeBlock(c *wui.Context, b *gmd.CodeBlockView) {
	hasLine := e.hasCodeLine
	e.hasCodeLine = false
	if b.Language == mdprep.Lang {
		var r *mdprep.Region
		if hasLine && e.codeIdx == b.Index {
			r = e.prep.RegionAt(b.Info, b.Code(), e.codeLine)
		} else {
			r = e.prep.Region(b.Info, b.Code())
		}
		if r != nil {
			switch r.Kind {
			case mdprep.FrontMatter:
				mdFrontMatter(c, e, r)
			default:
				e.container(c, r)
			}
			return
		}
	}
	gmd.DefaultCodeBlock(c, b)
}

type mdOpenKey struct{}

// mdFrontMatter 是文件开头的元数据：一张淡底的卡片，标题行点了收起；读出了键值的一行一项，没读出的照原样等宽显示。
func mdFrontMatter(c *wui.Context, e *mdEnv, r *mdprep.Region) {
	th := e.th
	em := func(v float32) float32 { return mdEm(th, v) }
	box := wui.Column(c).AlignSelf(wui.Stretch).Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).
		Radius(th.CodeBlockRadius).Clip().FontSize(em(0.86))
	box.Role(wui.RoleGroup).Label(i18n.T("元数据"))
	open := wui.Local(box, mdOpenKey{}, func() bool { return len(r.Meta) <= 12 })
	box.Children(func() {
		p := wui.CollapsibleBase(c, open)
		p.Trigger.AlignSelf(wui.Stretch).AlignItems(wui.Center).Gap(6).Padding(em(0.45), em(0.85)).Cursor(wui.CursorPointer).
			Label(i18n.T("元数据"))
		p.Trigger.Children(func() {
			ic := iconChevronRight
			if *open {
				ic = iconChevron
			}
			wui.Icon(c, ic).FontSize(iconInline).TextColor(th.Muted)
			wui.Text(c, i18n.T("元数据")).TextColor(th.Muted).FontWeight(600).Unselectable()
			n := strings.ToUpper(r.Format)
			if len(r.Meta) > 0 {
				n = i18n.Tn("%s · %d 项", n, len(r.Meta))
			}
			wui.Text(c, n).TextColor(th.Muted.Alpha(0.75)).Unselectable()
		})
		p.Panel(func() {
			body := wui.Column(c).AlignSelf(wui.Stretch).Padding(0, em(0.85), em(0.6)).Gap(em(0.3))
			body.Children(func() {
				if len(r.Meta) == 0 {
					wui.Text(c, strings.TrimRight(r.Code, "\n")).Font(th.CodeFont).TextColor(th.Text).Selectable()
					return
				}
				for _, kv := range r.Meta {
					wui.Row(c).AlignSelf(wui.Stretch).Gap(em(0.8)).AlignItems(wui.Start).Children(func() {
						wui.Text(c, kv.Key).Font(th.CodeFont).TextColor(th.Muted).Width(em(9)).Shrink(0).Ellipsis("…").SingleLine()
						wui.Text(c, kv.Value).TextColor(th.Text).Grow(1).MinWidth(0)
					})
				}
			})
		})
	})
}

// container 是跨块的 HTML 容器：<details> 折叠块（标题取 <summary>，带 open 的一开始展开），<div align> 等按 align 对齐，
// <blockquote> 是引用；开标签块的元数据由 mdprep.Region.ParsedContainer 在解析期预计算，零正则零分配读取。
func (e *mdEnv) container(c *wui.Context, r *mdprep.Region) {
	th := e.th
	em := func(v float32) float32 { return mdEm(th, v) }
	alignStr, summary, openAttr, headHTML := r.ParsedContainer()
	var align wui.Align
	switch alignStr {
	case "center":
		align = wui.Center
	case "right":
		align = wui.End
	}
	if e.depth >= mdMaxDepth {
		wui.Text(c, r.Open+r.Body+"</"+r.Tag+">").Font(th.CodeFont).FontSize(em(th.CodeSize)).TextColor(th.Muted).Selectable()
		return
	}
	switch r.Tag {
	case "details":
		if summary == "" {
			summary = mdStringsFor(winOf(e.win)).Details
		}
		e.detailsBlock(c, summary, openAttr, func(body wui.Element) {
			e.containerBody(c, body, headHTML, r.Body, align)
		})
	case "blockquote":
		q := wui.Column(c).AlignSelf(wui.Stretch).BorderStartWidth(th.QuoteBarWidth).BorderColor(th.QuoteBar).
			PaddingStart(em(0.85)).TextColor(th.QuoteText)
		e.containerBody(c, q, headHTML, r.Body, align)
	default:
		e.containerBody(c, wui.Column(c).AlignSelf(wui.Stretch), headHTML, r.Body, align)
	}
}

// detailsBlock 画跨块 mdprep <details> 折叠卡片。
func (e *mdEnv) detailsBlock(c *wui.Context, summary string, open0 bool, panel func(body wui.Element)) {
	th := e.th
	em := func(v float32) float32 { return mdEm(th, v) }
	box := wui.Column(c).AlignSelf(wui.Stretch).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip()
	box.Role(wui.RoleGroup).Label(summary)
	isOpen := wui.Local(box, mdOpenKey{}, func() bool { return open0 })
	box.Children(func() {
		p := wui.CollapsibleBase(c, isOpen)
		p.Trigger.AlignSelf(wui.Stretch).AlignItems(wui.Center).Gap(em(0.4)).Padding(em(0.45), em(0.75)).
			Cursor(wui.CursorPointer).Label(summary)
		if *isOpen {
			p.Trigger.BorderWidth(0, 0, 1, 0).BorderColor(th.CodeBlockBorder)
		}
		if p.Trigger.Hovered() {
			p.Trigger.Background(th.CodeBackground)
		}
		p.Trigger.Children(func() {
			ic := iconChevronRight
			if *isOpen {
				ic = iconChevron
			}
			wui.Icon(c, ic).FontSize(iconInline).TextColor(th.Muted)
			wui.Text(c, summary).FontWeight(th.StrongWeight).Grow(1).MinWidth(0)
		})
		p.Panel(func() {
			panel(wui.Column(c).AlignSelf(wui.Stretch).Padding(em(0.7), em(0.9)))
		})
	})
}

type mdHeadKey struct{}

type mdHeadCache struct {
	raw   string
	align wui.Align
	src   string
}

// containerBody 画容器里的：开标签那个块里剩下的 HTML（一行 <img> 之类）交给 gmd.HTMLView 在前，
// 正文的 Markdown 在后，按 align 对齐。
func (e *mdEnv) containerBody(c *wui.Context, el wui.Element, head, body string, align wui.Align) {
	mdAlign(el, align)
	el.Children(func() {
		if head != "" && e.o != nil {
			headSrc := head
			if align == wui.Center || align == wui.End {
				hc := *wui.Local(el, mdHeadKey{}, func() *mdHeadCache { return &mdHeadCache{} })
				if hc.raw != head || hc.align != align {
					a := "center"
					if align == wui.End {
						a = "right"
					}
					hc.raw, hc.align = head, align
					hc.src = `<div align="` + a + `">` + head + `</div>`
				}
				headSrc = hc.src
			}
			e.o.HTMLView(c, headSrc)
		}
		e.nested(c, wui.Column(c).AlignSelf(wui.Stretch), body, align)
	})
}

// mdAlign 让 el 里的字和块按 a 对齐（居中的 README 头）。
func mdAlign(el wui.Element, a wui.Align) {
	if a == wui.Center || a == wui.End {
		el.TextAlign(a).AlignItems(a)
	}
}

// mdImageError 把图片加载错误转成占位块上的悬停提示文案（传给 gmd.Options.ImageError 与 mdImage 共用）。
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

// mdImages 是一排图片：放不下折行，按 e.align 对齐。
func mdImages(c *wui.Context, e *mdEnv, items []mdImg) {
	th := e.th
	row := wui.Row(c).Wrap().Gap(mdEm(th, 0.3)).AlignSelf(wui.Stretch).AlignItems(wui.Center)
	if e.align == wui.Center || e.align == wui.End {
		row.Justify(e.align)
	}
	row.Children(func() {
		for _, it := range items {
			mdImage(c, e, it)
		}
	})
}

// mdImage 是一张图片：读好了按本来的大小、最宽一栏宽；没好时是写着说明的一小块；包在链接里的点了开链接。
func mdImage(c *wui.Context, e *mdEnv, it mdImg) {
	th := e.th
	d := e.d
	img, ok := e.md.PreviewImage(d, it.src)
	var box wui.Element
	if ok && img.Err == nil && img.Src != nil && img.W > 0 && img.H > 0 {
		w, h := img.W, img.H
		src := img.Src
		box = wui.Box(c).MaxWidthPercent(100).Width(w).AspectRatio(w / h).Shrink(1)
		if h >= 48 && w >= 48 {
			box.Radius(mdEm(th, 0.3)).Clip()
		}
		box.Role(wui.RoleImage).Label(it.alt).Draw(func(p *wui.Painter, rc wui.Rect) { p.Image(src, rc, wui.FillBox) })
	} else {
		label := it.alt
		if label == "" {
			label = mdStringsFor(winOf(e.win)).Image
		}
		box = wui.Row(c).Padding(mdEm(th, 0.3), mdEm(th, 0.6)).Radius(mdEm(th, 0.3)).Background(th.CodeBackground).
			Role(wui.RoleImage).Label(it.alt)
		box.Children(func() { wui.Text(c, label).TextColor(th.Muted).FontSize(mdEm(th, 0.8)).SingleLine() })
		if ok && img.Err != nil {
			if tip := mdImageError(img.Err); tip != "" {
				box.Tooltip(tip)
			}
		}
	}
	switch {
	case it.href != "":
		box.Cursor(wui.CursorPointer).Description(it.href)
		if it.title != "" || box.Hovered() {
			box.Tooltip(strings.TrimSpace(it.title + "\n" + it.href))
		}
		if box.Clicked() {
			e.md.MarkdownLink(d, it.href)
		}
	case it.title != "":
		box.Tooltip(it.title)
	}
}

// codeLink 是 CodeLink 钩子：`src/app.go`、`docs/guide.md:12` 这种行内代码，相对文件所在目录或仓库根找得到就成链接。
// 找不找得到要看磁盘，交给 app（MDMod.CodeLink：后台看、记在标签上）；这里只先认出像不像路径。
func (e *mdEnv) codeLink(code string) (string, bool) {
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
	return e.md.CodeLink(e.d, code, p)
}
