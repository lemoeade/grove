package ui

import (
	wui "github.com/egoist/mygo/ui"
	"slices"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// tabView 是 ui 自己按标签记的部件状态，挂在标签上（docs.Ext，标签关了一起丢；app 和 docs 不看）：
// 画它的 ged、侧栏大纲的展开、图片视图的缩放和解码好的位图、SVG 预览、Markdown 预览、变基向导的列表。
type tabView struct {
	diff *ged.Diff // Grove 自己的 Diff（并排、统一、就地编辑）：滚动、折叠、排好的字，gedDiff 建
	// ed 是 Grove 自己画的单栏编辑器（ged.NewEditor），文件标签用它画时 gedFile 建；光标和选中的字和编辑模型两边对齐：
	// edSel 是上次对齐时模型的选择（模型的和它不一样就是 App 那边挪过光标），edRange 是上次对齐时 ged 的（ged 的变了才往模型推）
	ed      *ged.Diff
	edSel   []text.Selection
	edRange []ged.Range
	edOut   bool // 指针离开了悬停的那个字：提示上一帧也没被指着就关
	// gedFocus 是 Diff 下一帧滚到哪处改动：新文件第 gedFocus-1 行所在（或它后面）的那处；-1 是刚跳到的那处
	// （还没有就第一处）；0 不滚。ToHunk 时定下、画 ged 时用掉
	gedFocus int
	eatText  bool // 编辑器刚接了 ⇧⌥F：macOS 随后送进来的、⌥ 打出的那段字（Ï）吞掉（docKeys）

	// 侧栏大纲的展开和选中（键是 outline.Flat.Key）；outlineSeen 是见过的有子项的符号（新出现的默认展开），
	// outlineSyms 是展开状态对过的那棵树，outlineCur 是上一帧光标所在的符号（变了才跟着选中、滚到）
	outlineSt   wui.OutlineState[string]
	outlineSeen map[string]bool
	outlineSyms *outline.Tree
	outlineCur  string
	outlineSel  int // 选中的行（-1 没选）；outlineSeen 为 nil 时还没建过，从 -1 起

	img imgView   // 图片视图（图片、SVG 预览、图片 diff）的缩放和滚动
	bm  [3]bitmap // 解码好的位图：0 是图片标签的，1、2 是图片 diff 的旧、新
	svg svgCache

	md         *mdView // Markdown 预览（mdpreview.go）
	rebaseList wui.ListState
}

// tabViewKey 是 tabView 挂在标签上的钥匙。
func tabViewKey() docs.ExtKey[tabView] { return docs.ExtKey[tabView]{Name: "ui.tabView"} }

// viewOf 是 d 在界面上的部件状态，没有就建一个。
func viewOf(d *docs.Doc) *tabView { return docs.Ext(d, tabViewKey()) }

// imgView 是图片视图的缩放和滚动，按标签记、不进会话。zoom 为 0 是适应（大的缩到放得下，小的照原大小），
// 别的是倍数（1 = 100%）；shown 是上一帧实际画的倍数（适应时也有），状态栏和工具栏的百分比用它。
// scroll2 是图片 diff 右边那张的滚动，pane 是两块画布上一帧的样子（每帧写，缩放时按它算不动的那一点）。
type imgView struct {
	Zoom, Shown     float32
	Scroll, Scroll2 wui.ScrollState
	Pane            [2]imgPane
	pix, pixOf      [2]*wui.Bitmap
	// Drag 是正在拖着看的那块画布（Side 为 1 / 2，0 为没在拖）和按下时指针在画布里的位置、那时的滚动
	Drag struct {
		Side         int
		X, Y, SX, SY float32
	}
	Focus int // 刚按下、下一帧要拿键盘的画布（1 / 2，0 为没有；输入回调里不能 Focus）
}

// imgPane 是一块画布：W × H 是画布（能滚的那块）多大，IW × IH 是图本来多大。
type imgPane struct{ W, H, IW, IH float32 }

// Pixelated 是 bm（第 side 块画布上的）按像素格画的那份：mygo 的 Pixelated 是位图上的开关、没有关掉的办法，
// 这里用位图的浅拷贝（共用解码好的像素和纹理）打开它，原来那份照旧平滑。
func (v *imgView) Pixelated(side int, bm *wui.Bitmap) *wui.Bitmap {
	if v.pixOf[side] != bm {
		cp := *bm
		v.pix[side], v.pixOf[side] = cp.Pixelated(), bm
	}
	return v.pix[side]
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
