package ui

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 大图平时只留缩到窗口那么大的：适应时画它、状态栏和画布照原图的大小算；放大到不够细了后台解码原图换上（好之前先画着缩小的），
// 缩回去马上画缩小的、过 fullKeep 丢掉原图；放大着切走，原图也丢，切回来再要。
//
// 图取 3600×2400，比 smallMin 大一点就够：-race 下编码、解码 2400 万像素平时各要几秒，机器忙时等不到。
func TestBigImageKeepsSmall(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "big.png", 3600, 2400, color.RGBA{0, 128, 255, 255})
	a, tt, wait := newUI(t, ws, termState(t, false))
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "big.png", true)
	b := &viewOf(d).bm[0]
	wait("解码", func() bool { return b.small != nil })
	tt.Frame()
	tt.Frame()
	v := &viewOf(d).img
	fit := v.shown.Peek()
	w, _ := b.small.Size()
	if b.full != nil || b.want || w >= 3600 || b.bytes() > 3600*2400*4/2 {
		t.Fatalf("适应时：原图 %v、要原图 %v、缩小的 %d 宽、一共 %d 字节", b.full != nil, b.want, w, b.bytes())
	}
	p, _ := tt.Find(i18n.T("图片 big.png"))
	if want := min((p.W-2*imgPad)/3600, (p.H-2*imgPad)/2400); fit != want {
		t.Errorf("适应的倍数 %v，按原图算应是 %v", fit, want)
	}
	mustText(t, tt, "3600 × 2400")
	mustText(t, tt, zoomLabel(fit))

	mustClick(t, tt, "100%")
	if b.picture().src != wui.ImageSource(b.small) {
		t.Error("原图解码好之前该先画着缩小的")
	}
	wait("解码原图", func() bool { return b.full != nil })
	tt.Frame()
	if b.picture().src != wui.ImageSource(b.full) || !b.picture().whole() || v.shown.Peek() != 1 {
		t.Errorf("100%% 时该画原图：%+v，倍数 %v", b.picture(), v.shown.Peek())
	}

	mustClick(t, tt, i18n.T("适应"))
	tt.Frame()
	if b.picture().src != wui.ImageSource(b.small) || b.full == nil {
		t.Errorf("回到适应：画的是缩小的 %v，原图先留着 %v", b.picture().src == wui.ImageSource(b.small), b.full != nil)
	}
	tt.Advance(fullKeep + time.Second)
	if b.full != nil {
		t.Error("用不着原图了，过了 fullKeep 还留着")
	}

	mustClick(t, tt, "100%")
	wait("再解码原图", func() bool { return b.full != nil })
	a.Ed().OpenFile(r, "README.md", true)
	tt.Frame()
	if b.full != nil || b.small == nil {
		t.Errorf("切走后：原图 %v（该丢）、缩小的 %v（该留）", b.full != nil, b.small != nil)
	}
	a.Ed().OpenFile(r, "big.png", true)
	tt.Frame()
	if v.zoom.Peek() != 1 {
		t.Fatalf("切回来倍数成了 %v", v.zoom.Peek())
	}
	wait("切回来再要原图", func() bool { return b.full != nil && b.want })
}

// 窗口变大、适应时缩小的那张不够细了：按新的大小重新缩一张，不留原图。
func TestBigImageWindowGrows(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "big.png", 3600, 2400, color.RGBA{0, 128, 255, 255})
	a, tt, wait := newUI(t, ws, termState(t, false))
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "big.png", true)
	b := &viewOf(d).bm[0]
	wait("解码", func() bool { return b.small != nil })
	tt.Frame()
	was, _ := b.small.Size()
	tt.Resize(2400, 1600)
	tt.Frame()
	wait("重新缩", func() bool { w, _ := b.small.Size(); return w > was })
	tt.Frame()
	if b.full != nil || b.want || b.busy {
		t.Errorf("重新缩完：原图 %v、要原图 %v、还在解码 %v", b.full != nil, b.want, b.busy)
	}
}

// 隐藏标签的位图一共不超过 hiddenBytes，最近看过的先留；显示着的不动；放大着看的原图都丢。
func TestTrimPictures(t *testing.T) {
	pix := func(mb int) *wui.Bitmap { return wui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 512, 512*mb))) } // 512×512×4 是 1 MB
	tab := func(seen uint64, b bitmap) *docs.Doc {
		d := &docs.Doc{Kind: docs.File, Document: &docs.Document{}}
		v := viewOf(d)
		v.seen, v.bm[0] = seen, b
		return d
	}
	shown := tab(9, bitmap{small: pix(20), full: pix(90), want: true})
	last := tab(8, bitmap{small: pix(16), full: pix(90), want: true})
	plain := tab(7, bitmap{full: pix(30)})
	over := tab(6, bitmap{full: pix(10)})
	trimPictures([]*docs.Doc{over, plain, shown, last}, []*docs.Doc{shown})
	if b := viewOf(shown).bm[0]; b.full == nil || !b.want {
		t.Error("显示着的标签的原图不该丢")
	}
	if b := viewOf(last).bm[0]; b.full != nil || b.want || b.small == nil {
		t.Errorf("刚藏起来的：原图 %v、要原图 %v、缩小的 %v", b.full != nil, b.want, b.small != nil)
	}
	if viewOf(plain).bm[0].full == nil {
		t.Error("没有缩小的、总量没超：该留着")
	}
	if viewOf(over).bm[0].full != nil {
		t.Error("总量超过 hiddenBytes 了，最久没看的该丢")
	}
}

// 缩到多大：小图和省不了多少的不缩；别的放进窗口，横竖都试、取大的（照片会按 EXIF 转正，图头看不出来）。
func TestSmallSide(t *testing.T) {
	laptop, big := wui.Size{Width: 2880, Height: 1760}, wui.Size{Width: 5120, Height: 2880}
	for _, c := range []struct {
		w, h int
		room wui.Size
		want int
	}{
		{3000, 2000, laptop, 0}, // 600 万像素
		{5600, 3200, big, 0},    // 缩了也只省两成
		{8064, 6048, laptop, 2347},
		{12000, 1000, laptop, 2880},
		{6048, 8064, laptop, 2347},
	} {
		if got := smallSide(c.w, c.h, c.room); got != c.want {
			t.Errorf("%d×%d 在 %v 里缩到 %d，应是 %d", c.w, c.h, c.room, got, c.want)
		}
	}
	if got := smallSide(8064, 6048, wui.Size{}); got != 0 {
		t.Errorf("不知道窗口多大时不缩，得到 %d", got)
	}
}

// 按 EXIF 转正的照片：缩小了也照转正之后的大小算。
func TestBitmapOfTurned(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 4000, 3000)), nil); err != nil {
		t.Fatal(err)
	}
	// SOI 后面插一段 APP1：小端 TIFF，IFD 里一项 Orientation = 6（顺时针转 90°）
	tiff := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	seg := append([]byte("Exif\x00\x00"), tiff...)
	data := append([]byte{0xff, 0xd8, 0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(seg)+2))...)
	data = append(append(data, seg...), b.Bytes()[2:]...)
	d := &docs.Doc{Kind: docs.File, Document: &docs.Document{}}
	bm := bitmapOf(d, 0, &docs.Image{Data: data, W: 4000, H: 3000}, wui.Size{Width: 1600, Height: 1000})
	if bm.small == nil || bm.err != "" {
		t.Fatalf("没缩：%q", bm.err)
	}
	w, h := bm.small.Size()
	if got := fmt.Sprint(bm.w, "×", bm.h); got != "3000×4000" || w >= h {
		t.Errorf("转正后 %s，缩小的 %d×%d", got, w, h)
	}
}
