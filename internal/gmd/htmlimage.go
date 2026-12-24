package gmd

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	ui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/css"
)

// pictureImg 是 <picture> 里的 <img>，没有是 nil。
func pictureImg(h *hnode) *hnode {
	if k := slices.IndexFunc(h.kids, func(k *hnode) bool { return k.tag == "img" }); k >= 0 {
		return h.kids[k]
	}
	return nil
}

// picture 画 <picture>：按明暗选 <source>，没有合适的就是 <img> 自己的图。
func (r *hctx) picture(h *hnode) *slot {
	img := pictureImg(h)
	if img == nil {
		return fixed(ui.Box())
	}
	for _, k := range h.kids {
		if k.tag == "source" && mediaMatches(k.attr("media"), r.hs.dark) && decodable(k.attr("type")) {
			if url := firstSrcsetURL(k.attr("srcset")); url != "" {
				return r.img(img, url)
			}
		}
	}
	return r.img(img, "")
}

// mediaMatches 判断 <source media> 是否匹配当前明暗主题；别的条件都算不匹配。
func mediaMatches(media string, dark bool) bool {
	m := strings.ToLower(strings.Join(strings.Fields(media), ""))
	switch {
	case m == "":
		return true
	case strings.Contains(m, "prefers-color-scheme:dark"):
		return dark
	case strings.Contains(m, "prefers-color-scheme:light"):
		return !dark
	}
	return false
}

// decodable 是 <source type> 写的格式解得开（没写也算）：解不开的（AVIF、JPEG XL）让给后面的。
func decodable(mime string) bool {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "", "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/svg+xml":
		return true
	}
	return false
}

// firstSrcsetURL 取 srcset 的第一个地址（"a.png 1x, a@2x.png 2x" → "a.png"）：到空白为止，里面可以有逗号。
func firstSrcsetURL(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return strings.TrimRight(f[0], ",")
	}
	return ""
}

// img 画 <img>（url 不空的画 url）：没读好、读不出来显示 alt 占位。
func (r *hctx) img(h *hnode, url string) *slot {
	st, th := r.st, &r.st.th
	if url == "" {
		url = cmp.Or(strings.TrimSpace(h.attr("src")), firstSrcsetURL(h.attr("srcset")))
	}
	alt, title := h.attr("alt"), h.attr("title")
	pic := st.o.Picture(url)
	return changing(pic.Look, func(im PictureLook) ui.Element {
		if !im.OK || im.Err != nil {
			return st.o.ImageNote(th, ImageNote{URL: url, Alt: alt, Title: title, Err: im.Err, Size: r.fontSize(h.st) * 0.875})
		}
		img := pic.Box(alt)
		r.imageLook(img, h, im.W, im.H)
		if title != "" {
			img.Tooltip(title)
		}
		st.o.drawn(img, url)
		return img
	})
}

// imageLook 给读好了的 <img> 上大小和圆角，原图大 iw × ih（不知道是 0）。照 width / height（属性或 CSS）或原大小，
// 最宽和容器一样；没写圆角、边长都不小于 48 的补一点圆角。
func (r *hctx) imageLook(img ui.Element, h *hnode, iw, ih float32) {
	th := &r.st.th
	w, hh := r.imgSide(h, "width"), r.imgSide(h, "height")
	img.Style(style.MaxWidth(style.Percent(100)))
	// 两边都写了就照写的（可以不成比例）；只写了一边的另一边照原图的比例，都没写的是原大小。
	if known := iw > 0 && ih > 0; known && !(w.ok && hh.ok) {
		img.Style(style.AspectRatio(iw / ih))
		if hh.ok {
			// 宽在这里照比例算好：只给 AspectRatio 的话，排版量宽时用的还是原图的宽，图就扁了
			w = imgSide{v: clampPosDim(hh.v * iw / ih), ok: true}
		} else if !w.ok {
			w = imgSide{v: iw, ok: true}
		}
	}
	if w.pct {
		img.Style(style.Width(style.Percent(w.v)))
	} else if w.ok {
		img.Style(style.Width(w.v))
	}
	if hh.ok {
		img.Style(style.Height(hh.v))
	}
	if h.get("border-top-left-radius") != "" {
		width := w.v
		if w.pct {
			width = 0
		}
		if v := r.radii(h.st, width)[0]; v > 0 {
			img.Style(style.Radius(v), style.Overflow(style.Clip))
		}
		return
	}
	// 画出来多大：百分数的宽不知道，当原来的大小
	if w.ok && !w.pct {
		if !hh.ok && iw > 0 {
			ih *= w.v / iw
		}
		iw = w.v
	}
	if hh.ok {
		ih = hh.v
	}
	if iw >= 48 && ih >= 48 {
		img.Style(style.Radius(em(th, 0.3)), style.Overflow(style.Clip))
	}
}

// imgSide 是 <img> 的宽或高：px（em、rem 换好了）或者对着容器的百分数。
type imgSide struct {
	v   float32
	pct bool // v 是百分之几，排版时对着容器的宽算（只有宽会是）
	ok  bool // 没写、auto、读不出是 false：照原大小
}

// imgSide 读 <img> 的一边：先看 CSS（width= / height= 属性也在里面，css.Presentational 换的），再看属性里的数。
// 百分数的高对着父元素写明的高算成 px；父元素的高没写明的跟 auto 一样（CSS 2.1 §10.5）。vw / vh 预览没有视口可对，当没写。
func (r *hctx) imgSide(h *hnode, p string) imgSide {
	l, ok := css.ParseLength(h.get(p))
	if ok && l.U == css.Percent {
		if p == "width" {
			return imgSide{v: l.V, pct: true, ok: validDim(l.V)}
		}
		parent := h.parent
		if parent != nil && parent.tag == "picture" && !sized(parent.st, "height") {
			parent = parent.parent
		}
		if parent == nil || !validDim(l.V) {
			return imgSide{}
		}
		ph, ok := r.contentHeight(parent)
		v := l.V * ph / 100
		return imgSide{v: v, ok: ok && validDim(v)}
	}
	if ok && l.U != css.Auto && l.U != css.Vw && l.U != css.Vh {
		v, ok := r.fixedPx(h.st, p)
		return imgSide{v: v, ok: ok}
	}
	v, ok := num(strings.TrimSuffix(h.attr(p), "px"))
	return imgSide{v: v, ok: ok && validDim(v)}
}

// contentHeight 是 h 写明的高（内容盒，px）。
func (r *hctx) contentHeight(h *hnode) (float32, bool) {
	s := h.st
	v, ok := r.fixedPx(s, "height")
	if s.Get("box-sizing") == "border-box" {
		p, b := r.padding(s), r.borders(s).w
		v = max(v-p[0]-p[2]-b[0]-b[2], 0)
	}
	return v, ok
}
