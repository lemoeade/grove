package gmd

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 这个文件是一段字（段落、标题、单元格、HTML 的一段行内内容）怎么变成元素：建的时候记成能比较的 span，
// 变了才给信号新的一份、重做里面的字；外面的 RichText 一直留着，选区不丢。

// look 是一截字的样子；零值的照外面的。它能用 == 比（mygo 的 style.Attr 打成包以后不能），所以一直留到画的时候才换。
type look struct {
	font                  string
	size                  float32
	weight                int
	italic, strike, under bool
	color, bg             Color
	radius, padX, padY    float32
	spacing               float32
	shift                 float32 // 离开基线多少，往上是正的
}

func (l *look) attr() s.Attr {
	var at []s.Attr
	if l.font != "" {
		at = append(at, s.Font(l.font))
	}
	if l.size > 0 {
		at = append(at, s.FontSize(l.size))
	}
	if l.weight > 0 {
		at = append(at, s.FontWeight(l.weight))
	}
	if l.italic {
		at = append(at, s.Italic(true))
	}
	if l.strike {
		at = append(at, s.Strikethrough(true))
	}
	if l.under {
		at = append(at, s.Underline(true))
	}
	if l.color.A > 0 {
		at = append(at, s.TextColor(l.color))
	}
	if l.bg.A > 0 {
		at = append(at, s.Background(l.bg), s.Radius(l.radius))
		if l.padX > 0 || l.padY > 0 {
			at = append(at, s.Padding(l.padY, l.padX))
		}
	}
	if l.spacing != 0 {
		at = append(at, s.LetterSpacing(l.spacing))
	}
	if l.shift != 0 {
		at = append(at, s.BaselineShift(l.shift))
	}
	return s.Of(at...)
}

// span 是一截样子一样的字。
type span struct {
	text string
	look
}

func uiSpans(list []span) []wui.Span {
	out := make([]wui.Span, len(list))
	for k := range list {
		out[k] = wui.Span{Text: list[k].text, Style: list[k].attr()}
	}
	return out
}

// object 是字里的一块（行内公式、HTML 里的小色块）：占段落的一个字（第 rune 个，U+FFFC），自己画；
// src、end 是它在源码里的位置，复制时换回源码。
type object struct {
	rune, src, end int
	w, h, depth    float32 // h 在基线上面，depth 在下面
	draw           func(p *wui.Painter, r wui.Rect)
}

// linkTo 是一个链接去哪：dest 是地址；note 不空的是脚注的引用。auto 是地址就写在字里（不再用悬停提示说一遍）。
type linkTo struct {
	dest, title, note string
	auto              bool
}

// piece 是一段字里连着的几截，或者一块 object；id 不是 -1 的是链接，同一个链接的 id 一样。
type piece struct {
	id    int
	to    linkTo
	spans []span
	obj   *object
}

func samePieces(a, b []piece) bool {
	return slices.EqualFunc(a, b, func(a, b piece) bool {
		// object 怎么画比不出来：有它的一律当变了
		return a.id == b.id && a.to == b.to && a.obj == nil && b.obj == nil && slices.Equal(a.spans, b.spans)
	})
}

// makePieces 在 RichText 里做出 ps 的元素。
func (st *viewState) makePieces(ps []piece) {
	if len(ps) == 0 {
		wui.Text("")
	}
	for k := range ps {
		pc := &ps[k]
		var el wui.Element
		if o := pc.obj; o != nil {
			el = wui.Box().Style(s.Width(o.w), s.Height(o.h+o.depth), s.NoShrink(true), s.BaselineShift(-o.depth))
			if o.draw != nil {
				el.Draw(o.draw)
			}
		} else {
			el = wui.Spans(uiSpans(pc.spans))
			if pc.id != -1 {
				var b strings.Builder
				for k := range pc.spans {
					b.WriteString(pc.spans[k].text)
				}
				el.Label(b.String())
			}
		}
		if pc.id != -1 {
			st.link(el, pc.to)
		}
	}
}

// link 让 el（段落里的一截字或一块）成为链接。下划线平时就有（spans.go、css 的 UA 表）：默认的强调色和正文是一个颜色，
// 光靠颜色看不出是链接；作者的 HTML 去掉了的，悬停时再画。
func (st *viewState) link(el wui.Element, to linkTo) {
	el.Style(s.TextColor(st.th.Link), s.Cursor(s.CursorPointer), s.Hover(s.Underline(true)))
	el.OnClick(func() { st.follow(to) })
	st.linkTips(el, to)
}

// follow 是点了链接：脚注滚过去；别的先给 OnLink，没有的话 #标题 滚过去、认得的地址用浏览器开。
func (st *viewState) follow(to linkTo) {
	switch {
	case to.note != "":
		if i, ok := st.doc.Footnote(to.note); ok {
			st.scrollToBlock(i)
		}
	case st.o.OnLink != nil:
		st.o.OnLink(to.dest)
	case len(to.dest) > 0 && to.dest[0] == '#':
		st.scrollToBlock(st.headingNamed(to.dest[1:]))
	case linkAllowed(to.dest):
		st.c.OpenURL(to.dest)
	}
}

// linkTips 给链接挂右键菜单和悬停：标题或地址，有 Options.Preview 时是它画的卡。
func (st *viewState) linkTips(el wui.Element, to linkTo) {
	if to.note != "" {
		return
	}
	outside := to.dest != "" && to.dest[0] != '#'
	if outside && st.o.LinkMenu != nil {
		el.ContextMenu(func(m *wui.Menu) {
			if menu := st.o.LinkMenu; menu != nil {
				menu(m, to.dest)
			}
		})
	}
	tip := to.title
	if tip == "" && !to.auto && outside {
		tip = to.dest
	}
	if st.o.Preview == nil || to.dest == "" {
		if tip != "" {
			el.Tooltip(tip)
		}
		return
	}
	wui.TooltipBase(el, tip, func(card wui.Element) {
		if pv := st.o.Preview; pv != nil {
			if fill := pv(to.dest); fill != nil {
				fill(card)
			}
		}
	})
}

// slot 是位置定了、里面的元素可能换的一格（图片读好前是占位、读好了是图）：记着给它的样式，换了元素照样给上。
type slot struct {
	el    wui.Element
	live  bool
	attrs []s.Attr
}

func fixed(el wui.Element) *slot { return &slot{el: el} }

// Style 给格子里的元素加样式，和 Element.Style 一样后给的算数。
func (sl *slot) Style(attrs ...s.Attr) *slot {
	if sl.live {
		sl.attrs = append(sl.attrs, attrs...)
	}
	if sl.el.Valid() {
		sl.el.Style(attrs...)
	}
	return sl
}

// changing 是一格：key 变了就用 make 重做里面的元素。
func changing[K comparable](key func() K, make func(K) wui.Element) *slot {
	sl := &slot{live: true}
	wui.DynamicOn(key, func(k K) {
		sl.el = make(k)
		sl.el.Style(sl.attrs...)
	})
	return sl
}
