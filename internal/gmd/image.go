package gmd

import (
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

// shownImage 是一张图现在的样子：读好的图，或者错误；都空是还在读。
type shownImage struct {
	src wui.ImageSource
	err error
}

// image 是 url 的图与加载错误：先问 Options.Image（调用方管缓存），没给就第一次用的时候在后台 LoadImage。
// 在绑定里调：Refresh、读完了都会再跑一遍。
func (st *viewState) image(url string) shownImage {
	o := st.o
	if url == "" {
		return shownImage{}
	}
	if o.Image != nil {
		o.revision().Get()
		src, err, ok := o.Image(url)
		switch {
		case !ok:
			return shownImage{}
		case err != nil:
			return shownImage{err: err}
		}
		return shownImage{src: src}
	}
	if o.LoadImage == nil {
		return shownImage{}
	}
	v, loaded := o.images.Load(url)
	if !loaded {
		v, loaded = o.images.LoadOrStore(url, &imageEntry{done: wui.NewSignal(false)})
	}
	e := v.(*imageEntry)
	if !loaded {
		load, c := o.LoadImage, st.c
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
	e.done.Get()
	e.mu.Lock()
	defer e.mu.Unlock()
	return shownImage{e.src, e.err}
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
			wui.DynamicOn(func() shownImage { return st.image(ref.dest) }, func(im shownImage) {
				if im.src == nil {
					st.imagePlaceholder(ref.alt, ref.title, im.err, em(th, 0.5), em(th, 0.75), em(th, 0.875))
					return
				}
				img := wui.Image(func() wui.ImageSource { return im.src }).Style(s.Radius(em(th, 0.3)), s.MaxWidth(s.Percent(100))).Label(ref.alt)
				if w, h := imageSize(im.src); w > 0 && h > 0 {
					img.Style(s.Height(s.Auto), s.AspectRatio(w/h)) // ui.Image 自己带着原图的高：放开，窄了才不扁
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
