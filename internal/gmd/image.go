package gmd

import (
	"cmp"
	"errors"
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// PictureSource 是一张图从哪来。
type PictureSource struct {
	// Get 取图：w、h 是它本来的大小（DIP，不知道是 0），读不出来 err 不为空，还在读 ok 为 false。排版时问、画的时候再问，
	// 只在主线程上。
	Get func() (src wui.ImageSource, w, h float32, err error, ok bool)
	// Key 是要哪一张（能比较的值）：变了就算看不见也重问。
	Key func() any
	// Tick 可选：读一个信号，它变了是“可能读好了、换了”。给了它，看不见的图不再问（问了就算刚用过，缓存分不出哪些在看）。
	Tick func()
}

// Picture 是画在一处的一张图。元素只留着它的大小，像素画的时候才取：一页几十张截图，内存里只有缓存留着的那些，
// 挤掉了的滚回来再读，版面不跳。
type Picture struct {
	from PictureSource
	c    *wui.Context
	el   wui.Element
	// im 是读好过的样子，key 是那时的 Key；drawn 是画着的那张（sourceID），0 是画的时候没取到。
	im    PictureLook
	key   any
	drawn uintptr
	svg   *wui.SVG // 矢量的那张（不大，留着）
}

// PictureLook 是图现在的样子：读好了的大小，或者错误；OK 为 false 是还在读。
type PictureLook struct {
	W, H float32
	Err  error
	OK   bool
}

// NewPicture 是从 from 来的一张图，建元素的时候调。
func NewPicture(from PictureSource) *Picture { return &Picture{from: from, c: wui.Current()} }

// Picture 是 url 那张图（Options.Image 读的），建元素的时候调。
func (o *Options) Picture(url string) *Picture {
	return NewPicture(PictureSource{
		Get: func() (wui.ImageSource, float32, float32, error, bool) {
			if o.Image == nil || url == "" {
				return nil, 0, 0, errNoImages, true // 等也等不来
			}
			return o.Image(url)
		},
		Key:  func() any { return o.revision().Get() },
		Tick: o.ImageVer,
	})
}

// Look 是图现在的样子，在绑定里调。
func (p *Picture) Look() PictureLook {
	key := p.from.Key()
	if p.from.Tick != nil {
		p.from.Tick()
		if p.im.OK && p.im.Err == nil && key == p.key && !p.onScreen() {
			return p.im
		}
	}
	src, w, h, err, ok := p.from.Get()
	switch {
	case !ok && key == p.key: // 读好过的是缓存挤掉了在重读，先照原来的大小留着
	case !ok:
		p.im = PictureLook{}
	case err != nil:
		p.im = PictureLook{Err: err, OK: true}
	default:
		p.im = PictureLook{W: w, H: h, OK: true}
		p.svg, _ = src.(*wui.SVG)
		if p.el.Valid() && p.drawn != sourceID(src) {
			p.el.Repaint() // 画的时候没取到，或者换了一张
		}
	}
	p.key = key
	return p.im
}

// Box 是画这张图的元素，大小由调用方给。矢量的 currentColor 是主题的字色。
func (p *Picture) Box(alt string) wui.Element {
	p.drawn = 0
	p.el = wui.Box().Role(wui.RoleImage).Label(alt).Draw(func(pt *wui.Painter, r wui.Rect) {
		src, _, _, err, ok := p.from.Get()
		if !ok || err != nil || src == nil {
			p.drawn = 0
			return
		}
		p.drawn = sourceID(src)
		if _, ok := src.(*wui.SVG); !ok {
			pt.Image(src, r, wui.FillBox)
		}
	})
	p.el.Children(func() {
		// Painter.Image 把 currentColor 画成黑的，矢量的交给 wui.Image
		wui.DynamicOn(func() *wui.SVG { p.Look(); return p.svg }, func(svg *wui.SVG) {
			if svg != nil {
				wui.Image(svg).Fit(wui.FillBox).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0),
					s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.TextColor(s.Palette.Text))
			}
		})
	})
	return p.el
}

// onScreen 是图有没有在窗口里露出来。
func (p *Picture) onScreen() bool {
	if !p.el.Valid() {
		return false
	}
	r := p.el.Bounds()
	return r.H <= 0 || r.Y < p.c.Size().Peek().Height && r.Y+r.H > 0
}

// sourceID 认一张图，不留着它。
func sourceID(src wui.ImageSource) uintptr {
	if src == nil {
		return 0
	}
	return reflect.ValueOf(src).Pointer()
}

// imageRef 是只有图片的段落里的一张；n 是第几张（同一张图可以放两遍）。
type imageRef struct {
	n                int
	dest, alt, title string
}

// syncImages 让只有图片的段落跟着第 j 块。
func (st *viewState) syncImages(r *blockRow, j int) {
	in := st.doc.Inlines(j)
	var refs []imageRef
	for k := 0; k < len(in); k = in[k].Next {
		if n := &in[k]; n.Kind == parser.Image {
			refs = append(refs, imageRef{len(refs), n.Dest, parser.PlainText(in[k+1 : n.Next]), n.Title})
		}
	}
	if r.imgs == nil {
		r.imgs = wui.NewSignalFunc(refs, slices.Equal)
		return
	}
	r.imgs.Set(refs)
}

// images 画只有图片的段落：每张照原大小、最宽和视图一样，读好之前显示它的说明。
func (st *viewState) images(r *blockRow) {
	th := &st.th
	wui.Row().Style(s.Wrap(true), s.Gap(em(th, 0.5))).Children(func() {
		wui.For(r.imgs, func(ref imageRef) imageRef { return ref }, func(ref imageRef) {
			pic := st.o.Picture(ref.dest)
			wui.DynamicOn(pic.Look, func(im PictureLook) {
				if !im.OK || im.Err != nil {
					st.o.ImageNote(th, ImageNote{URL: ref.dest, Alt: ref.alt, Title: ref.title, Err: im.Err, Size: em(th, 0.875)})
					return
				}
				img := pic.Box(ref.alt).Style(s.Radius(em(th, 0.3)), s.Overflow(s.Clip), s.Width(im.W), s.MaxWidth(s.Percent(100)))
				if im.W > 0 && im.H > 0 {
					img.Style(s.AspectRatio(im.W / im.H))
				}
				if ref.title != "" {
					img.Tooltip(ref.title)
				}
				st.o.drawn(img, ref.dest)
			})
		})
	})
}

// drawn 告诉调用方画出了一张读好的图。
func (o *Options) drawn(el wui.Element, url string) {
	if o.OnImage != nil {
		o.OnImage(el, url)
	}
}

// ImageNote 是图还没有时占着它位置的一小块要写的：Err 是 nil 就是还在读。
type ImageNote struct {
	URL, Alt, Title string
	Err             error
	Size            float32 // 字号
}

// errNoImages 是没有地方取图：Options.Image 没给。
var errNoImages = errors.New("no images")

var brokenIcon = wui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"><path d="M5 2.5h7A1.5 1.5 0 0 1 13.5 4v7M13 13.4a1.5 1.5 0 0 1-1 .1H4A1.5 1.5 0 0 1 2.5 12V4c0-.4.1-.7.4-1"/><path d="M4 11.5l3-3.6 2.8 3.3"/><path d="M1.8 1.8l12.4 12.4"/></svg>`))

// ImageNote 画 n：正在读的转着圈，读不出来的是划掉的图片，后面是图的说明和为什么（Options.ImageError）。
// 预览里的图片都用它，Grove 自己排的那几处也是。
func (o *Options) ImageNote(th *markdown.Theme, n ImageNote) wui.Element {
	why := ""
	if n.Err != nil && o.ImageError != nil {
		why = o.ImageError(n.URL, n.Err)
	}
	name := cmp.Or(n.Alt, o.Strings.or(o.Strings.Image, "Image"))
	box := wui.Row().Style(s.Align(s.Center), s.Gap(n.Size*0.5), s.MaxWidth(s.Percent(100)), s.Padding(n.Size*0.35, n.Size*0.6),
		s.Radius(em(th, 0.3)), s.Background(th.CodeBackground), s.TextColor(th.Muted), s.FontSize(n.Size)).Role(wui.RoleImage).Label(name)
	box.Children(func() {
		if n.Err == nil {
			wui.Spinner().AccessHidden(true).Style(s.Width(n.Size), s.Height(n.Size), s.NoShrink(true))
		} else {
			wui.Icon(brokenIcon).AccessHidden(true).Style(s.FontSize(n.Size*1.1), s.NoShrink(true))
		}
		text := []wui.Span{{Text: name}}
		if why != "" { // 一段字：窄了接着往下折
			text = append(text, wui.Span{Text: "  " + why, Style: s.FontSize(n.Size * 0.875)})
		}
		wui.Spans(text).Style(s.MinWidth(0))
	})
	if why != "" {
		box.Description(why)
	}
	if n.Title != "" {
		box.Tooltip(n.Title)
	}
	return box
}
