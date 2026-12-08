package ui

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// tabView 是 ui 自己按标签记的部件状态，挂在标签上（docs.Ext，标签关了一起丢；app 和 docs 不看）：
// 画它的 ged、侧栏大纲的展开、图片视图的缩放和解码好的位图、SVG 预览、Markdown 预览、变基向导的列表。
type tabView struct {
	diff     *ged.Diff   // Grove 自己的 Diff（并排、统一、就地编辑）：滚动、折叠、排好的字，gedDiff 建
	diffView gedDiffView // 复用给 DiffModel.Attach 的适配器（含 Hunks 转换缓存，避免每帧重复拷贝）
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

	// 后台标签缓存裁剪：记录最近可见的帧号和是否已释放排字 / 小地图 / 位图缓存
	lastFrame uint64
	trimmed   bool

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

	// 补全列表缓存：同一组补全项且缓冲区版本与光标未变时不再每帧全表重筛
	complOf    any
	complVer   uint64
	complCur   int
	complItems int
	complList  []text.Completion

	// 装订线改动竖条与诊断波浪线缓存：缓冲、基准、诊断与主题未变时零分配复用
	chgKey  edChgKey
	chgList []ged.Change
	sqKey   edSqKey
	sqDiags []text.Diagnostic
	sqList  []ged.Squiggle

	// 标签显示/关闭无障碍文案、状态栏行列/大小文案与稳定编辑器回调缓存
	lblLang       string
	lblTitle      string
	tabLabel      string
	closeLabel    string
	posValid      bool
	posLine       int
	posCol        int
	posSels       int
	posChars      int
	posLang       string
	posText       string
	posTight      string
	sizeValid     bool
	sizeBytes     int64
	sizeText      string
	cbWin         *app.Window
	cbEd          *ged.Diff
	cbPaste       func() string
	cbCopy        func(string)
	cbFindBar     func(*wui.Context, wui.Element)
	cbFallback    func(text.Command) bool
	cbHover       func(int, int)
	cbNote        func(int)
	cbGutter      func(int) bool
	cbDef         func(int, int)
	cbSticky      func(int, time.Time) (*outline.Tree, time.Duration)
	cbAccept      func(text.Completion)
	cbCancelCompl func()
	cbKeys        func(wui.InputEvent) bool
	cbIntercept   func(wui.InputEvent) bool
	cbChanged     func()
	cbMenuBuild   func(*wui.Menu)
	cbPop         *app.Popups
	cbKeysIn      func(wui.InputEvent) bool
	cbComplList   []text.Completion
	cbTyped       bool
	cbTrig        bool
}

// statusPos 返回缓存后的状态栏光标位置文案（完整与紧凑两种），坐标与语言未变时零分配。
func (v *tabView) statusPos(line, col, sels, chars int) (pos, tight string) {
	lang := i18n.Lang()
	if v.posValid && v.posLine == line && v.posCol == col && v.posSels == sels && v.posChars == chars && v.posLang == lang {
		return v.posText, v.posTight
	}
	pos = i18n.Tf("行 %d，列 %d", line, col)
	switch {
	case sels > 1:
		pos += i18n.Tf("（%d 处选中）", sels)
	case chars > 0:
		pos += i18n.Tn("（选中 %d 字）", chars)
	}
	tight = fmt.Sprintf("%d:%d", line, col)
	v.posValid, v.posLine, v.posCol, v.posSels, v.posChars, v.posLang = true, line, col, sels, chars, lang
	v.posText, v.posTight = pos, tight
	return pos, tight
}

// statusSize 返回缓存后的文件大小文案，字节数未变时零分配。
func (v *tabView) statusSize(n int64) string {
	if v.sizeValid && v.sizeBytes == n {
		return v.sizeText
	}
	v.sizeValid, v.sizeBytes, v.sizeText = true, n, docs.HumanSize(n)
	return v.sizeText
}

type edChgKey struct {
	buf, base       *text.Buffer
	bufVer, baseVer uint64
	ptr             *text.DiffHunk
	n               int
}

type edSqKey struct {
	buf  *text.Buffer
	ver  uint64
	cols [4]wui.Color
}

// warmTabs 是主区最多保留热缓存的最近标签数；更早的隐藏标签释放排字、小地图与解码位图缓存。
const warmTabs = 6

// touch 记下标签在第 seq 帧被画过（仍处于活跃热缓存）。
func (v *tabView) touch(seq uint64) { v.lastFrame, v.trimmed = seq, false }

// hasCache 报标签上有没有可释放的编辑器、Diff、解码位图、SVG 或 Markdown 预览重缓存。
func (v *tabView) hasCache() bool {
	return v.ed != nil || v.diff != nil || v.bm[0].bm != nil || v.bm[1].bm != nil || v.bm[2].bm != nil ||
		(v.md != nil && (v.md.prep != nil || v.md.raw != "" || v.md.css != "" || len(v.md.chunks) > 0 || len(v.md.linkStats) > 0)) ||
		v.svg.img != nil || v.svg.src != ""
}

// trimCaches 释放隐藏标签的重缓存（保留滚动位置、选区、折叠、查找、缩放、Markdown 列表滚动状态与 docs.Image.Data）。
func (v *tabView) trimCaches(d *docs.Doc) {
	ged.TrimCaches(v.ed)
	ged.TrimCaches(v.diff)
	v.bm = [3]bitmap{}
	v.img.pix, v.img.pixOf, v.img.sized = [2]*wui.Bitmap{}, [2]*wui.Bitmap{}, [2]bool{}
	v.svg = svgCache{}
	if m := v.md; m != nil {
		// 释放预处理树、分段、样式表与块探针切片，保留滚动状态 m.list
		m.raw, m.pending = "", ""
		m.prep, m.cssPrep = nil, nil
		m.lines = nil
		m.chunks = nil
		m.css = ""
		m.blocks, m.prev = nil, nil
		m.linkStats = nil
		m.env.prep, m.env.cur, m.env.css = nil, "", ""
	}
	if d != nil {
		d.TrimPreviewSource()
	}
	v.chgKey, v.chgList = edChgKey{}, nil
	v.sqKey, v.sqDiags, v.sqList = edSqKey{}, nil, nil
	v.diffView.hunksPtr, v.diffView.hunksLen, v.diffView.hunks = nil, 0, nil
	v.trimmed = true
}

const (
	mdIdleTrimAge      = 2 * time.Minute  // 无 Markdown 预览活跃时回收超过这么久未使用的图片 / 渲染器缓存
	mdIdleTrimInterval = 30 * time.Second // 空闲裁剪的节流间隔，避免非预览帧每帧加锁检查
)

// trimBackgroundTabs 在画完所有编辑器组后，保留最近可见的 warmTabs 个热标签，释放其余隐藏标签的重缓存；
// 同时当本帧没有任何 Markdown 预览可见时，按节流周期回收空闲的图片与渲染器缓存。
func trimBackgroundTabs(win *winState, all []*docs.Doc, actMD app.MDMod, now time.Time) {
	if win.mdActiveFrame != win.frameSeq && (win.mdIdleTrimAt.IsZero() || now.Sub(win.mdIdleTrimAt) >= mdIdleTrimInterval) {
		win.mdIdleTrimAt = now
		actMD.TrimIdleImages(mdIdleTrimAge)
		actMD.TrimIdleRender(mdIdleTrimAge)
	}
	if len(all) <= warmTabs {
		return
	}
	seq := win.frameSeq
	warm := 0
	for _, d := range all {
		if v := docs.ExtIf(d, tabViewKey()); v != nil && !v.trimmed && v.hasCache() {
			warm++
		}
	}
	if warm <= warmTabs {
		return
	}
	type entry struct {
		d    *docs.Doc
		v    *tabView
		last uint64
	}
	list := make([]entry, 0, warm)
	for _, d := range all {
		if v := docs.ExtIf(d, tabViewKey()); v != nil && !v.trimmed && v.hasCache() {
			list = append(list, entry{d: d, v: v, last: v.lastFrame})
		}
	}
	slices.SortFunc(list, func(a, b entry) int { return cmp.Compare(b.last, a.last) })
	for _, e := range list[warmTabs:] {
		if e.last < seq {
			e.v.trimCaches(e.d)
		}
	}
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
	sized           [2]bool // 已为 0 宽/高请求过一次下一帧，避免分栏缩成 0 时无限 Invalidate 死循环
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
