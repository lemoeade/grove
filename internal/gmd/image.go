package gmd

import (
	"reflect"
	"slices"
	"sync"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// imageEntry 是 LoadImage 在读或读好的一张图。
type imageEntry struct {
	mu  sync.Mutex
	src wui.ImageSource
	err error
	// done 在读完以后动一下：画着它的地方跟着换。只在主线程上用。
	done *wui.Signal[bool]
}

// loadSlots 是 LoadImage 同时读几张（所有视图共用）：一页几百张图不一起读、一起解。
var loadSlots = make(chan struct{}, 4)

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

// Picture 是 url 那张图（Options.Image 或 LoadImage 读的），建元素的时候调。
func (o *Options) Picture(url string) *Picture {
	c := wui.Current()
	return NewPicture(PictureSource{
		Get: func() (wui.ImageSource, float32, float32, error, bool) {
			src, err, ok := o.image(c, url)
			w, h := imageSize(src)
			return src, w, h, err, ok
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

// image 取 url 的图：先问 Options.Image（调用方管缓存），没给就第一次用的时候在后台 LoadImage；ok 为 false 是还在读。
func (o *Options) image(c *wui.Context, url string) (src wui.ImageSource, err error, ok bool) {
	switch {
	case url == "":
		return nil, nil, false
	case o.Image != nil:
		return o.Image(url)
	case o.LoadImage == nil:
		return nil, nil, false
	}
	v, loaded := o.images.Load(url)
	if !loaded {
		v, loaded = o.images.LoadOrStore(url, &imageEntry{done: wui.NewSignal(false)})
	}
	e := v.(*imageEntry)
	if !loaded {
		load := o.LoadImage
		go func() {
			src, err := func() (wui.ImageSource, error) {
				loadSlots <- struct{}{}
				defer func() { <-loadSlots }()
				return load(url)
			}()
			e.mu.Lock()
			e.src, e.err = src, err
			e.mu.Unlock()
			c.Post(func() { e.done.Set(true) })
		}()
	}
	done := e.done.Get()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.src, e.err, done
}

// imageSize 是图本来的大小（不知道是 0）。
func imageSize(src wui.ImageSource) (w, h float32) {
	switch im := src.(type) {
	case *wui.Bitmap:
		iw, ih := im.Size()
		return float32(iw), float32(ih)
	case *wui.SVG:
		return im.Size()
	}
	return 0, 0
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
					st.imagePlaceholder(ref.alt, ref.title, im.Err, em(th, 0.5), em(th, 0.75), em(th, 0.875))
					return
				}
				img := pic.Box(ref.alt).Style(s.Radius(em(th, 0.3)), s.Overflow(s.Clip), s.Width(im.W), s.MaxWidth(s.Percent(100)))
				if im.W > 0 && im.H > 0 {
					img.Style(s.AspectRatio(im.W / im.H))
				}
				if ref.title != "" {
					img.Tooltip(ref.title)
				}
			})
		})
	})
}

// imagePlaceholder 画还没读好、读不出来的图：它的说明，读不出来的悬停说为什么。
func (st *viewState) imagePlaceholder(alt, title string, err error, padY, padX, size float32) wui.Element {
	th := &st.th
	label := alt
	if label == "" {
		label = st.o.Strings.or(st.o.Strings.Image, "Image")
	}
	ph := wui.Row().Style(s.Padding(padY, padX), s.Radius(em(th, 0.3)), s.Background(th.CodeBackground)).Role(wui.RoleImage).Label(alt)
	ph.Children(func() { wui.Text(label).Style(s.TextColor(th.Muted), s.FontSize(size)) })
	if err != nil && st.o.ImageError != nil {
		if tip := st.o.ImageError(err); tip != "" {
			ph.Tooltip(tip)
		}
	} else if title != "" {
		ph.Tooltip(title)
	}
	return ph
}
