package ui

import (
	"cmp"
	"slices"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
)

// tabView 是主区自己按标签记的状态，挂在标签上（docs.Ext，标签关了一起丢；app 和 docs 不看）：图片视图的缩放和滚动、
// 解码好的位图、SVG 预览，和裁剪后台标签用的先后。编辑器、Diff、Markdown 预览各有自己的一份。
type tabView struct {
	seen    uint64 // 第几轮还显示着（trimBackgroundTabs）；0 是从没显示过
	trimmed bool   // 缓存已经丢了，再显示时重来

	img imgView   // 图片视图（图片、SVG 预览、图片 diff）的缩放和滚动
	bm  [3]bitmap // 解码好的位图：0 是图片标签的，1、2 是图片 diff 的旧、新
	svg svgCache

	list *wui.ScrollState // 重构预览左边的列表滚到哪（files）
}

// tabViewKey 是 tabView 挂在标签上的钥匙。
func tabViewKey() docs.ExtKey[tabView] { return docs.ExtKey[tabView]{Name: "ui.tabView"} }

// viewOf 是 d 在主区的状态，没有就建一个。
func viewOf(d *docs.Doc) *tabView {
	v := docs.Ext(d, tabViewKey())
	if v.img.zoom == nil {
		v.img = newImgView()
	}
	return v
}

// files 是重构预览左边的文件列表滚到哪。
func (v *tabView) files() *wui.ScrollState {
	if v.list == nil {
		v.list = wui.NewScrollState()
	}
	return v.list
}

// warmTabs 是主区最多给几个标签留着缓存；更久没显示的隐藏标签丢掉排好的字、小地图和解码好的位图。
const warmTabs = 6

// trimBackgroundTabs 记下现在显示着的标签（shown），只给最近显示过的 warmTabs 个留着缓存，别的丢掉。
func trimBackgroundTabs(all, shown []*docs.Doc) {
	var last uint64
	var warm []*tabView
	for _, d := range all {
		v := docs.ExtIf(d, tabViewKey())
		if v == nil || d.IsTerm() {
			continue
		}
		last = max(last, v.seen)
		if !v.trimmed && v.seen > 0 {
			warm = append(warm, v)
		}
	}
	for _, d := range shown {
		v := viewOf(d)
		if (v.seen == 0 || v.trimmed) && !d.IsTerm() {
			warm = append(warm, v)
		}
		v.seen, v.trimmed = last+1, false
	}
	if len(warm) <= warmTabs {
		return
	}
	slices.SortFunc(warm, func(a, b *tabView) int { return cmp.Compare(b.seen, a.seen) })
	oldest := warm[warmTabs-1].seen
	for _, d := range all {
		if v := docs.ExtIf(d, tabViewKey()); v != nil && !v.trimmed && v.seen > 0 && v.seen < oldest && !d.IsTerm() {
			v.trim(d)
		}
	}
}

// trim 丢掉隐藏标签的缓存；滚到哪、选中、折叠、缩放和 docs.Image.Data 留着，再显示时照着重来。
func (v *tabView) trim(d *docs.Doc) {
	v.bm, v.svg, v.trimmed = [3]bitmap{}, svgCache{}, true
	trimEditor(d)
	mdTrim(d)
	d.TrimPreviewSource()
}

// imgView 是图片视图的缩放和滚动，按标签记、不进会话。zoom 为 0 是适应（大的缩到放得下，小的照原大小），别的是倍数
// （1 = 100%）；shown 是画布上现在画的倍数（适应时也有），状态栏写它；scroll 是两块画布（图片 diff 有左右两块）各自滚到哪。
type imgView struct {
	zoom, shown *wui.Signal[float32]
	scroll      [2]*wui.ScrollState
}

func newImgView() imgView {
	return imgView{wui.NewSignal[float32](0), wui.NewSignal[float32](0), [2]*wui.ScrollState{wui.NewScrollState(), wui.NewScrollState()}}
}

// bitmap 是一张 docs.Image 解码好的位图（换了图才重新解码）；err 是解不出来的说明。
type bitmap struct {
	of  *docs.Image
	bm  *wui.Bitmap
	err string
}

// bitmapOf 是 d 的第 slot 张图（img）的位图：第一次画时解码，图头认得、后面坏了的解不出来，返回说明。
func bitmapOf(d *docs.Doc, slot int, img *docs.Image) (*wui.Bitmap, string) {
	if img == nil {
		return nil, ""
	}
	b := &viewOf(d).bm[slot]
	if b.of != img {
		b.of, b.bm, b.err = img, nil, ""
		if err := docs.TooManyPixels(img.W, img.H); err != nil {
			b.err = err.Error() // 太大的不解码：解码就是在主线程上分配宽×高×4 字节
		} else if bm, err := wui.DecodeBitmap(img.Data); err != nil {
			b.err = err.Error()
		} else {
			b.bm = bm
		}
	}
	return b.bm, b.err
}

// svgCache 是 SVG 预览按哪份源码解析的结果（PreviewSource 缓冲区没变时给的是同一个字符串）。
type svgCache struct {
	img     *wui.SVG
	err     string
	missing []string
	src     string
	done    bool
}

// svgMissing 是 src 里用到的、mygo 的 SVG 解析画不出来的元素（text、foreignObject、image，可带 xx: 前缀），
// 按第一次出现的顺序、不重复。
func svgMissing(src string) []string {
	var out []string
	for i := 0; i < len(src); i++ {
		if src[i] != '<' {
			continue
		}
		j := i + 1
		for j < len(src) && (src[j] == '_' || src[j] == '.' || src[j] == '-' || src[j] >= '0' && src[j] <= '9' || src[j]|0x20 >= 'a' && src[j]|0x20 <= 'z') {
			j++
		}
		name := src[i+1 : j]
		if j < len(src) && src[j] == ':' && name != "" { // 前缀
			k := j + 1
			for k < len(src) && (src[k]|0x20 >= 'a' && src[k]|0x20 <= 'z') {
				k++
			}
			name, j = src[j+1:k], k
		}
		if j >= len(src) || !(src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r' || src[j] == '\f' || src[j] == '\v' || src[j] == '/' || src[j] == '>') {
			continue
		}
		for _, t := range [...]string{"text", "foreignObject", "image"} {
			if name == t && !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// svgParsed 是 SVG 预览按缓冲区现在的文字解析的结果（缓冲区变了才重新解析）：img 是最近一次解析成功的那张
// （这一版解析失败时留着上一张），errText 是这一版的错（"" 为成功），missing 是里面 mygo 画不出来的元素（text、foreignObject、image）。
func svgParsed(d *docs.Doc) (img *wui.SVG, errText string, missing []string) {
	if d.Buf == nil {
		return nil, "", nil
	}
	s := &viewOf(d).svg
	if src := d.PreviewSource(); !s.done || src != s.src {
		s.src, s.done, s.err = src, true, ""
		if g, err := wui.ParseSVG([]byte(src)); err != nil {
			s.err = err.Error()
		} else {
			s.img = g
		}
		s.missing = svgMissing(src)
	}
	return s.img, s.err, s.missing
}
