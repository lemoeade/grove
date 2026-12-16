package ui

import (
	"cmp"
	"math"
	"slices"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
)

// 图片标签和图片 diff 解码好的位图。
//
// 位图一个像素 4 字节，4800 万像素的照片是 195 MB，适应着看时 mygo 还要再存缩小一半、四分之一……的几级。所以大图平时只留
// 缩到窗口那么大的一张（small，十几 MB，适应时一个像素也不糊）；放大到它不够细了，才在后台解码原图（full），好了换上；
// 缩回去过一会儿、或者标签藏起来，原图就丢掉。
//
// 不用 Bitmap.ReleasePixels：窗口静下来 2 秒 mygo 就把显卡上的纹理也放掉，再画时得在主线程上重新解码，大图一动就卡一下。

const (
	// smallMin 是多少像素以上的图才留缩小的；再小的整张留着也就 32 MB。
	smallMin = 8_000_000
	// fullKeep 是用不着原图之后再留多久：来回缩放不用一遍遍解码。
	fullKeep = 5 * time.Second
	// hiddenBytes 是隐藏着的标签的位图加起来最多留多少字节（最近看过的先留），别的再显示时重新解码。
	hiddenBytes = 48 << 20
)

// bitmap 是一张 docs.Image 解码好的位图（换了图才重新解码）；err 是解不出来的说明。
type bitmap struct {
	of    *docs.Image
	small *wui.Bitmap // 缩到窗口那么大的；原图不够大时没有
	full  *wui.Bitmap // 原图；有 small 时只在放大着看的时候有
	w, h  int         // 原图多大（像素，按 EXIF 转正之后的）
	want  bool        // small 不够细，要画原图
	busy  bool        // 正在后台解码
	err   string
}

// picture 是画布上的一张图：src 是画哪张（没有图是 nil），w、h 是按多大算（原图的大小，src 可能是缩小的），
// small 是缩小的那张多少像素宽，0 是没有缩小的、一直画原图。
type picture struct {
	src   wui.ImageSource
	w, h  float32
	small int
}

// whole 是画的就是原图：放得很大时一个像素画成一个方块，缩小的那张不行。
func (pic picture) whole() bool {
	if pic.small == 0 {
		return true
	}
	bm, ok := pic.src.(*wui.Bitmap)
	if !ok {
		return false
	}
	w, _ := bm.Size()
	return w > pic.small
}

// vector 是矢量图（SVG 预览）：怎么放大都清楚。
func vector(g *wui.SVG) picture {
	if g == nil {
		return picture{}
	}
	w, h := wui.ImageSize(g)
	return picture{src: g, w: w, h: h}
}

// picture 是现在画哪张。
func (b *bitmap) picture() picture {
	if b.small == nil {
		if b.full == nil {
			return picture{}
		}
		return picture{src: b.full, w: float32(b.w), h: float32(b.h)}
	}
	pic := picture{src: b.small, w: float32(b.w), h: float32(b.h)}
	pic.small, _ = b.small.Size()
	if b.want && b.full != nil {
		pic.src = b.full
	}
	return pic
}

// bytes 是解码好的像素占多少。
func (b *bitmap) bytes() int {
	n := 0
	for _, bm := range []*wui.Bitmap{b.small, b.full} {
		if bm != nil {
			w, h := bm.Size()
			n += 4 * w * h
		}
	}
	return n
}

// bitmapOf 是 d 的第 slot 张图（img）的位图：第一次画时解码，图头认得、后面坏了的解不出来，err 里有说明。
// room 是窗口有多少像素，大图缩到放得进它那么大；零是不缩。
func bitmapOf(d *docs.Doc, slot int, img *docs.Image, room wui.Size) *bitmap {
	if img == nil {
		return &bitmap{}
	}
	b := &viewOf(d).bm[slot]
	if b.of == img {
		return b
	}
	*b = bitmap{of: img}
	if err := docs.TooManyPixels(img.W, img.H); err != nil {
		b.err = err.Error() // 太大的不解码：解码就是在主线程上分配宽×高×4 字节
		return b
	}
	side := smallSide(img.W, img.H, room)
	bm, err := app.DecodeBitmap(img.Data, side)
	if err != nil {
		b.err = err.Error()
		return b
	}
	if b.w, b.h = bm.Size(); side == 0 {
		b.full = bm
		return b
	}
	b.small = bm
	if (b.w-b.h)*(img.W-img.H) < 0 { // 图头写的是躺着的，按 EXIF 转正了
		b.w, b.h = img.H, img.W
	} else {
		b.w, b.h = img.W, img.H
	}
	return b
}

// smallSide 是 w×h 的图缩到放得进 room 时最长的那边多少像素；图不大、或者缩了也省不了多少时是 0（不缩）。
func smallSide(w, h int, room wui.Size) int {
	if w*h < smallMin || room.Width <= 0 || room.Height <= 0 {
		return 0
	}
	long, short := float64(max(w, h)), float64(min(w, h))
	rw, rh := float64(room.Width), float64(room.Height)
	// 照片常常躺着存、按 EXIF 转正了显示，图头看不出来：横竖都试，取大的
	r := max(min(rw/long, rh/short), min(rw/short, rh/long))
	if r*r > 0.7 {
		return 0
	}
	return int(math.Ceil(long * r))
}

// roomOf 是窗口内容有多少像素（界面缩放不影响：放大界面，内容的 DIP 少了，每个 DIP 的像素多了）。
func roomOf(c *wui.Context) wui.Size {
	size, k := c.Size().Peek(), density(c)
	return wui.Size{Width: size.Width * k, Height: size.Height * k}
}

// density 是内容里一个 DIP 有几个屏幕像素；在绑定里读，换了显示器、缩放了界面会跟着变。
func density(c *wui.Context) float32 { return c.Scale().Get() * c.Zoom() }

// detail 是一块画布要多细的图：more 是缩小的那张（small 像素宽）不够细，画出来是糊的；fit 是适应着看。
type detail struct {
	more, fit bool
	small     int
}

// detailOf 是把 pic 按 zoom 倍画、一个 DIP 是 density 个屏幕像素时要多细。
func detailOf(pic picture, zoom, density float32, fit bool) detail {
	more := pic.small > 0 && pic.w*zoom*density > float32(pic.small)*1.01 // 取整差的那一点不算
	return detail{more, fit, pic.small}
}

// sharpen 在画布要的粗细变了时换图：small 不够细就在后台解码——适应着看（窗口变大了）时重新缩一张，放大着看时要原图，
// 好了之前先画着 small；用不着原图了，过 fullKeep 丢掉。
func (h *winHook) sharpen(act app.MDMod, d *docs.Doc, slot int, to detail) {
	b := &viewOf(d).bm[slot]
	if b.small == nil {
		return
	}
	if b.want != to.more {
		b.want = to.more
		h.changed() // 原图还留着的话马上换
	}
	if !to.more {
		if b.full != nil {
			h.c.After(fullKeep, h.act(func() {
				if b.small != nil && !b.want {
					b.full = nil
				}
			}))
		}
		return
	}
	side := 0
	if to.fit {
		side = smallSide(b.of.W, b.of.H, roomOf(h.c))
	}
	if b.busy || side == 0 && b.full != nil {
		return
	}
	of := b.of
	b.busy = true
	act.DecodeImage(of.Data, side, func(bm *wui.Bitmap, err error) {
		if b.of != of {
			return // 标签的位图丢掉了，或者换了一张图
		}
		b.busy = false
		switch {
		case err != nil:
		case side != 0:
			b.small = bm // 大小变了，画布会再算一遍够不够细
		case b.want:
			b.full = bm
		}
	})
}

// trimPictures 收隐藏标签的位图：原图都丢，缩小的和小图按最近看过的先留，一共不超过 hiddenBytes。
func trimPictures(all, shown []*docs.Doc) {
	var hidden []*tabView
	for _, d := range all {
		if v := docs.ExtIf(d, tabViewKey()); v != nil && !slices.Contains(shown, d) {
			hidden = append(hidden, v)
		}
	}
	slices.SortStableFunc(hidden, func(a, b *tabView) int { return cmp.Compare(b.seen, a.seen) })
	total := 0
	for _, v := range hidden {
		n := 0
		for i := range v.bm {
			b := &v.bm[i]
			if b.small != nil {
				b.full, b.want = nil, false
			}
			n += b.bytes()
		}
		if total += n; n > 0 && total > hiddenBytes {
			v.bm = [3]bitmap{}
		}
	}
}
