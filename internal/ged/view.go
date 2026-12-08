package ged

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// Style 是 View 的样子，由界面那边按主题给（ged 不认 Grove 的主题）。
type Style struct {
	Code       *Theme   // 代码颜色、行号色、底色
	Font       wui.Font // 等宽字体（Family、Size）
	LineHeight float32  // 行高是字号的几倍，0 为 1.5

	AddedLine, DeletedLine wui.Color // 改了的整行的底
	AddedWord, DeletedWord wui.Color // 行里改了的字的底，叠在整行的底上
	AddedMark, DeletedMark wui.Color // 改了的行的行号和 + −
	PlainNumbers           bool      // 改了的行的行号也用 Code.LineNumber（VS Code 那样只有 + − 带颜色）
	Filler                 wui.Color // 对面多出的行在这边留的空：斜线
	FoldBack, FoldText     wui.Color // 折起来的一段
	FoldHover              wui.Color
	Divider                wui.Color // 两边中间的线
	Ruler                  wui.Color // 右边概览条的底

	UIFont    wui.Font           // 折叠条上的字
	FoldLabel func(n int) string // 折叠条上写什么（“12 行未修改”）
	// FoldScope 是折叠条上数字后面写的、下面那处改动在哪（VS Code 那样写所在的函数那一行）：old 是这段之后第一处改动
	// 在旧的一边的第几行（从 0 起；加的行算插在它后面那一行）。返回种类的小字（可空）和那一行的字，text 为空不写；nil 不写。
	FoldScope func(old int) (mark, text string)
	ScopeText wui.Color // FoldScope 那行字的颜色（0 时用 FoldText）
	Label     string    // 无障碍名
	Tab       int       // 制表符几格，0 为 4

	// HunkBar 往指针下（或刚跳到的）那处改动头一行的那排按钮里放东西，nil 不放；i 是第几处改动。按钮的无障碍名、
	// 悬停提示由界面那边给。按钮放在专门让出来的一条里（HunkBarW 宽：并排在两栏中间，统一在最左边），不盖字。
	HunkBar  func(c *wui.Context, bar wui.Element, i int, h Hunk)
	HunkBarW float32
	// Copy 接 ⌘C（编辑菜单的“复制”）复制选中的字；nil 不接。
	Copy func(text string)
	// Keys 在视图有键盘焦点时先拿到按下的键（界面那边接 J / K 跳改动这类），接了返回 true；没接的视图自己接
	// （↑ ↓ 翻页 Home End 滚动、Esc 取消选择）。
	Keys func(ev wui.InputEvent) bool
	// Lines / SetLines 是点行号选的行（行级暂存用）：哪边（0 旧、1 新）、第 start 到第 end 行（两头都算，从 0 起）。
	// 选中的行存在调用方那里（和 mygo 的 Diff 共用一份）。都给了才能选；没给时点行号和点正文一样是选字。
	Lines    func() (side, start, end int, ok bool)
	SetLines func(side, start, end int, ok bool)
	LineSel  wui.Color // 选中的行的底
	LineMark wui.Color // 选中的行左边的竖条
	// Buf 是就地编辑时新的一边的缓冲区（nil 只看）：新的一边能放光标、打字、删、粘贴、撤销，改的直接是它（见 edit.go）。
	// 给了 Buf 时新的一边的内容也要从它来。
	Buf *text.Buffer
	// Denied 在没给 Buf、光标（点过的地方）在新的一边时按了要打字的键时叫一声（界面说为什么改不了）；nil 不管。
	Denied func()
	// ReadOnly 是 Buf 只看不改（只读的文件、历史版本）：光标照样放、挪、选，查找、复制照样，打字、删、粘贴、撤销都不接。
	ReadOnly bool
	// Paste 接编辑菜单的“粘贴”：剪贴板里的字；nil 不接。
	Paste func() string
	// FindBar 往查找条（Diff.Find.Open 时在视图右上角）里放东西：输入框绑 Diff.Find.Text，每帧 Search().Set；
	// ↩ / ⇧↩ 调 Search().Step，Esc 调 Search().Close。nil 不画（也不涂找到的字）。
	FindBar func(c *wui.Context, bar wui.Element)
	// Wrap 是长行折到下一行显示（自动换行）：一行占几行高按两边折出来多的那边算，不横着滚。
	Wrap bool
	// Bindings 是就地编辑时改过的键（叠在 text.DefaultBindings 上，先查它；绑到 NoCommand 的键算拿走）。
	Bindings []text.Binding
	// Indent 是缩进一级打什么："tab"、空格数（"2"、"4"…），空为看文件里用的（见 keys.go 的 indentUnit）。
	Indent string
	// Whitespace 是画不画空白（空格画点、Tab 画箭头）：""（选中的字里）、"all"、"trailing"（行尾的）、"none"。
	Whitespace string
	// Sticky 是粘性滚动（见 sticky.go）：side 那边顶上吸了 k 行时紧挨着它们下面的是第 rowLine(k) 行，返回该吸的行
	// （从外到里，最多 max 行，像 VS Code 那样一行吸着、下一行再看它下面的）。nil 不吸。
	Sticky       func(side int, rowLine func(k int) int, max int) []int
	StickyShadow wui.Color // 吸着的行下面那道阴影（三像素渐淡）
	// Minimap 是单栏编辑器右边画缩略图（见 minimap.go，照 VS Code 的小地图）：每行按词的颜色画成细条，点、拖滚动。
	Minimap bool
	// Guides 是画缩进参考线（颜色是 Code.IndentGuide，就地编辑时光标那一块的是 ActiveIndentGuide，见 guides.go）。
	Guides bool
	// NoGutter 是单栏编辑器不要行号、折叠箭头那一列，也不能折（十六进制：偏移写在每行开头的字里）。
	NoGutter bool

	// 下面这些是单栏编辑器（editor.go）给界面那边留的口子。
	// Intercept 先拿到视图的每个输入（界面那边接多光标、补全列表这些），接了返回 true，视图就不管了。
	Intercept func(ev wui.InputEvent) bool
	// Fallback 做 ged 自己不做的编辑器命令（多光标、补全、跳到定义……：界面那边交给 mygo 的 State），做了返回 true。
	Fallback func(cmd editor.Command) bool
	// Changed 在视图接了一个输入以后调（光标挪了、字改了：界面那边同步给 mygo 的 State）。
	Changed func()
	// Hover 是指针在字上停稳了（HoverDelay）：第 line 行第 off 个字节；指针走了、按了键调 Hover(-1, 0)。nil 不接。
	Hover func(line, off int)
	// Definition 是 ⌘点了第 line 行第 off 个字节（跳到定义）。nil 不接（⌘点和点一样）。
	Definition func(line, off int)
	// NoWordOccur 是不涂光标下那个词的别处（搜索编辑器：底色是搜到的那几处；十六进制没有词）。选中的字的别处照涂。
	NoWordOccur bool
	// Changes 是行号右边那道改动的竖条（VS Code 的 dirty diff：加的绿、改的蓝，删的在下一行顶上画个红三角），
	// 按 Start 排好；颜色是 Code.Added / Modified / Deleted。
	Changes []Change
	// GutterClick 是点了第 line 行的行号那块（不在折叠箭头上）：接了返回 true（界面那边开改动的就地卡）。nil 不接。
	GutterClick func(line int) bool
	// LineMarks 给第 line 行上要涂底色的几段字（搜索编辑器里搜到的每一处）；只问画出来的行，返回的切片只用到下一次调用。nil 没有。
	LineMarks func(line int) []Mark
	// LineFill 给第 line 行整行的底色和行号左边竖条的颜色（冲突块：我的、共同祖先、他们的，<<<<<<< 那行一道红条）；
	// 零值不画。只问画出来的行。nil 没有。
	LineFill func(line int) (back, bar wui.Color)
	// Squiggles 是字下面的波浪线（诊断）。
	Squiggles []Squiggle
	// Notes 是画在行尾后面的淡字（行内 blame），颜色 NoteColor；不占位置，光标、选择碰不到它。
	Notes     []Note
	NoteHover func(line int) // 指针在第 line 行的 Notes 上停稳了（HoverDelay）；走了和 Hover 一样报 Hover(-1, 0)。nil 不接
	NoteColor wui.Color
	// Brackets 是括号按层上色（VS Code 的 bracket pair colorization）用的几种颜色，一层一种、轮着用；
	// 字符串、注释里的括号不算。空的不上色。
	Brackets []wui.Color
}

// Note 是第 Line 行行尾后面的一段淡字（开头的空格算隔开的距离）。
type Note struct {
	Line int
	Text string
}

// Change 是单栏编辑器里一处跟 HEAD 不一样的行：第 Start 到 End 行（不含 End，从 0 起）。Kind 是 ChangeDeleted 时
// Start == End，删的那几行原来在第 Start 行前面。
type Change struct{ Start, End, Kind int }

// Change 的种类。
const (
	ChangeAdded = iota
	ChangeModified
	ChangeDeleted
)

// Squiggle 是从 Range 的 A 到 B 那段字下面的波浪线；A、B 一样时画到那个词的末尾（至少一个字）。
// Mark 是单栏编辑器一行里第 Start 到 End 个字节的底色（Style.LineMarks）。
type Mark struct {
	Start, End int
	Color      wui.Color
}

type Squiggle struct {
	Range
	Color wui.Color
}

// Range 是单栏编辑器里的一段选择：从第 AL 行第 AO 个字节到光标那头第 BL 行第 BO 个字节（行从 0 起）。
type Range struct{ AL, AO, BL, BO int }

// HoverDelay 是指针停多久算停稳了（Style.Hover）。
const HoverDelay = 500 * time.Millisecond

// Context 是改动上下各留几行不折。
const Context = 3

// Diff 是 Grove 自己画的 diff / 编辑器视图。按层分成三块（嵌入，三块的字段数各自算）：
//   - diffLayer：比的是什么——两边的行、对齐出来的行、分词状态，加上没改的长段怎么折（Collapse）、改动和在它们之间跳
//     （HunkNav）、单栏编辑器的折叠（folder）；
//   - viewCore：怎么画、怎么滚——布局缓存（layoutCache）、滚动（Viewport）、自动换行（wrapState）、指针停稳（dwell）、
//     小地图（minimap）、粘性滚动（sticky）、缩进参考线（guides）、分栏（splitter）、右键菜单（ContextMenu）；
//   - editLayer：怎么改——就地编辑、光标和选区、选行，加上查找（Search）、涂别处一样的字（occurs）、撤销分组（undoLog）、
//     和弦（keymap）。
//
// 一组自成一体的状态和用它的方法是一个有名字的小类型，作为字段挂在它那一层上（不嵌入），反指回 Diff 拿别的状态；
// 导出的（Viewport、Search、HunkNav、Collapse、ContextMenu）由 Diff 上同名的方法交出去。方法挂在它只用得到的那一层或
// 小类型上；跨层的才挂在 Diff 上。
type Diff struct {
	diffLayer
	viewCore
	editLayer
}

// diffLayer 是 Diff 比的内容：两边的行和由它们算出来的行、分词，加上怎么折（coll、fold）和改动（nav）。
type diffLayer struct {
	plain   bool   // 单栏的文件编辑器（editor.go）：没有旧的一边
	bare    bool   // 单栏、这一帧给了 Style.NoGutter：没有行号那一列，不能折
	fold    folder // 单栏编辑器的折叠（fold.go）
	lines   [2][]string
	lang    *editor.Language
	aligned []Row
	rows    []Row
	coll    Collapse          // 没改的长段怎么折（collapse.go）
	trim    bool              // 忽略行首行尾空白（SetIgnoreTrim）
	unified bool              // 统一的一栏（不是并排）
	nav     HunkNav           // 改动和在它们之间跳（hunks.go）
	pairs   [2]map[int]int    // 配成对（Changed）的行：旧行号 → 新行号、新行号 → 旧行号（统一视图里找行里改了的字）
	words   map[int][2][]Span // Changed 行按旧行号
	tokState
}

// viewCore 是 Diff 怎么画、怎么滚：大小、行高、指针，加上布局缓存、滚动、自动换行、指针停稳、小地图、粘性滚动、
// 参考线、分栏、右键菜单这些各管各的小类型。
type viewCore struct {
	wrap     wrapState // 自动换行（wrap.go）
	dwell    dwell     // 指针在字上停稳（dwell.go）
	style    Style     // 上一次 View 的样子按值存放（避免 View 逃逸 600B 到堆；是否已设看 cache.hasStyle）
	key      any
	guide    guides      // 这一帧的缩进参考线
	sticky   sticky      // 粘性滚动（sticky.go）
	cache    layoutCache // 排好的行（layout.go）
	vp       Viewport    // 滚到哪、滚轮滑着、拖滚动条（viewport.go）
	ScrollY  float32
	scrollX  [2]float32 // 两边横着滚到的，夹完总一样（Viewport.clamp）
	w, h     float32    // 上一帧的大小（本地坐标），输入按它换算
	box      wui.Rect   // 上一帧画在哪（画的坐标）
	lh       float32
	hover    int         // 指针在第几行（rows 的下标），-1 不在
	hoverZ   int         // 指针在折叠条的哪个箭头上（foldZone）
	onBar    bool        // 指针在滚动条上（竖的概览条或横的）
	mm       minimap     // 小地图（minimap.go）
	barBox   wui.Rect    // 改动上那排按钮在哪（本地坐标；大小是上一帧量的）：按在上面的归按钮
	split    splitter    // 并排时中间那道线（split.go）
	gutter   bool        // 指针在行号上（能选行时）
	textLeft [2]float32  // 两边正文从哪开始（画的坐标，上一帧的），给测试用
	menu     ContextMenu // 右键菜单（menu.go）
}

// setStyle 把本帧样式按值写进 viewCore 并标记已设置。
func (d *viewCore) setStyle(s Style) {
	d.style = s
	d.cache.hasStyle = true
}

// hasStyle 返回 viewCore.style 是否已设置过。
func (d *viewCore) hasStyle() bool {
	return d.cache.hasStyle || d.style.Code != nil || d.style.Buf != nil || d.style.Tab > 0 || d.style.Wrap
}

// wrapState 是自动换行（wrap.go）。
type wrapState struct {
	d          *Diff
	on         bool       // 这一帧 Style.Wrap
	wrapW      [2]float32 // 两边折行的宽（layouts 是按它排的）
	tops       lineSums   // rows 的每一行占几个“屏幕行”和前缀和（top(i) 是第 i 行从第几个屏幕行开始）；不换行时不用
	etops      lineSums   // 同 tops，但每行都按估的折行数（RowOf / LineAtRow 用）：滚动时新排出来的行不会让它变
	hasEdit    bool       // edit 是否有效（按值存放，避免 &wrapEdit{} 堆逃逸）
	edit       wrapEdit   // 单栏刚改了字（update / applyPlainEdit 记下、refold 用掉）：tops 只换改了的几行
	etopsDirty bool       // 行、宽、字体变了：etops 要重算（新排的行和估的不一样时不算）
	topsDirty  bool       // 行变了、宽变了、新排的行和估的行数不一样：tops 要重算
	wrapAt     int        // 开关换行前顶上的那行（rows 的下标），下一帧滚回它；-1 没有
}

// editLayer 是 Diff 怎么改：就地编辑、光标和选区、选行，加上查找条（Find、search）、涂别处一样的字（occ）、
// 撤销分组（hist）和和弦（keys）。
type editLayer struct {
	Find   Find   // 查找条（调用方画，输入框绑 Find.Text）
	search Search // 按查找条找到的几处（find.go）
	occ    occurs // 涂别处一样的字（occur.go）
	multiState
	selecting bool // 正按着拖选
	side      int  // 上次按在哪边（⌘A 全选那边，← → 横着滚那边）
	focus     bool // 按下了：下一帧把键盘焦点给视图
	picking   bool // 正按着在行号上拖着选行
	anchor    int  // 选行的起点（⇧ 点、拖动从这算），-1 没有
	lsel      lineSel
	// 就地编辑（edit.go）
	editable     bool         // 这一帧给了 Style.Buf、没有 ReadOnly（能改）
	buf          *text.Buffer // 就是那个 Style.Buf（查找条上的替换用）
	focused      bool         // 这一帧视图有键盘焦点（没有时不画光标）
	brk          [2]pos       // 光标挨着的括号和配对的那个（新的一边），brkOK 时画框
	brkOK        bool
	compose      string   // 输入法正拼着的字（还没进缓冲区，画在光标处）
	composeCaret int      // 拼着的字里光标在第几个字（rune）
	goalX        float32  // 上下挪光标时横着想停在哪（正文里的 x），-1 没有
	reveal       bool     // 下一帧把光标滚进视图
	keyed        bool     // 上一个输入是键盘（键、字、命令），不是指针、滚轮：光标因它滚进视图时上下多留几行余量（revealCaret）
	caretBox     wui.Rect // 上一帧光标画在哪（本地坐标），输入法的候选框跟着
	hist         undoLog  // 撤销分组（undo.go）
	keys         keymap   // 按了一半的和弦（keys.go）
}

// findTop 是查找条离视图顶多远。
const findTop = 6

// pos 是一边里的一个位置：第 line 行（从 0 起）第 off 个字节前。
type pos struct{ line, off int }

func (p pos) less(q pos) bool { return p.line < q.line || p.line == q.line && p.off < q.off }

// lineSel 是这一帧选中的行（Style.Lines 给的）。
type lineSel struct {
	side, a, b int
	ok         bool
}

func (l lineSel) has(side, line int) bool {
	return l.ok && l.side == side && line >= l.a && line <= l.b
}

// selection 是一边（side）里选中的字，从 a 到 b（拖的起点和现在的点，不一定 a 在前）。按原文的行算：
// 拖过折叠条时折起来的行也算在里面，展开、折起不影响它。
type selection struct {
	side int
	a, b pos
}

func (s selection) span() (pos, pos) {
	if s.b.less(s.a) {
		return s.b, s.a
	}
	return s.a, s.b
}

func (s selection) empty() bool { return s.a == s.b }

type lineKey struct{ side, line int }

// NewDiff 建一个空的 Diff。
func NewDiff() *Diff {
	d := &Diff{}
	d.coll.open, d.hover, d.nav.cur, d.vp.want, d.side, d.anchor, d.goalX, d.wrap.wrapAt, d.search.cur = map[int]Reveal{}, -1, -1, -1, 1, -1, -1, -1, -1
	d.linesVer, d.unitVer, d.refoldVer = 1, 1, 1
	d.wrap.d, d.cache.d, d.vp.d, d.fold.d, d.hist.d, d.search.d, d.occ.d, d.mm.d, d.sticky.d, d.guide.d, d.menu.d, d.split.d, d.dwell.d, d.nav.d, d.coll.d = d, d, d, d, d, d, d, d, d, d, d, d, d, d, d
	return d
}

// diffSpan 返回 before 变成 now 时最小改动区间：从 first 起旧的 del 行换成了新的 add 行。
func diffSpan(before, now []string) (first, del, add int) {
	first = firstDiff(before, now)
	q := 0
	for q < len(before)-first && q < len(now)-first && before[len(before)-1-q] == now[len(now)-1-q] {
		q++
	}
	return first, len(before) - first - q, len(now) - first - q
}

// normalizeCursors 在内容或折叠变动后把所有副光标夹到有效范围（clamp 为真时）并去重合并。
func normalizeCursors(d *Diff, clamp bool) {
	if len(d.extra) == 0 {
		return
	}
	all := make([]selection, 0, len(d.extra)+1)
	for _, e := range d.extra {
		if clamp {
			e = selection{side: 1, a: d.clampPos(e.a), b: d.clampPos(e.b)}
		}
		all = append(all, e)
	}
	all = append(all, d.sel)
	all, prim := sortSels(all, len(all)-1)
	d.sel = all[prim]
	d.extra = append(append(d.extra[:0], all[:prim]...), all[prim+1:]...)
	if len(d.extra) == 0 {
		d.extra = nil
	}
}

// Set 换上两边的内容：key 和上次一样就什么都不做（调用方拿两边的版本号当 key），不一样才调 load，
// 内容变了才重新对齐，返回重新对齐了没有。滚动位置留着；只有新的一边变了时（就地编辑、文件标签里改了）
// 折叠的展开、选中的字、光标也留着，不然折叠的展开状态清掉（就地编辑的光标还留着）。
func (d *Diff) Set(key any, load func() (old, new []string), lang *editor.Language) bool {
	if d.aligned != nil && d.key == key && d.lang == lang {
		return false
	}
	if d.lang != lang {
		d.aligned = nil // 换了语言：排好的字、分词状态、小地图、括号与折叠缓存都得重来
		d.mm.lines = nil
		d.cache.clearBrk()
		d.fold.clearCanCache()
	}
	d.key, d.lang = key, lang
	old, new := load()
	return d.update(old, new)
}

// applyPlainEdit 在单栏编辑器就地改完 d.lines[1]（[at, at+del) 换成 [at, at+add)）后直接做增量同步：
// 跳过整篇 sameLines / firstDiff / 后缀扫描，按增量分词收敛结果只作废脏行的排版与小地图缓存，
// 并增量更新自动换行、折叠与查找结果。
func applyPlainEdit(d *Diff, at, del, add int) {
	d.linesVer++
	if at <= 2000 {
		d.unitVer++
	}
	d.cache.clearBrk()
	d.fold.clearCanCache()
	d.wrap.hasEdit, d.wrap.edit = true, wrapEdit{at: at, del: del, add: add}
	converged, dirtyEnd := d.syncEditTokens(1, at, del, add)
	if len(d.states[0]) > at+1 {
		d.states[0], d.depths[0] = d.states[0][:at+1], d.depths[0][:at+1]
	}
	if converged {
		d.cache.applyEdit(1, at, del, add, dirtyEnd)
		d.mm.applyEdit(at, del, add, dirtyEnd)
	} else {
		d.cache.dropFrom(at)
		d.mm.dropFrom(at)
	}
	if d.sel.side == 1 {
		d.sel.a, d.sel.b = d.clampPos(d.sel.a), d.clampPos(d.sel.b)
	}
	normalizeCursors(d, true)
	d.fold.shiftRange(at, del, add)
	d.refold()
	if d.search.q != "" {
		d.search.applyPlainEdit(at, del, add)
	}
}

// update 换上两边的行，变了才重新对齐。旧的一边没变时留着折叠的展开、旧的一边排好的字、选中的字（夹到新的行里）。
func (d *Diff) update(old, new []string) bool {
	keep := d.aligned != nil && sameLines(old, d.lines[0])
	beforeNew := d.lines[1]
	if d.plain { // 单栏：只有一份行，内容变了也是同一个文件
		keep = d.aligned != nil
		if keep && sameLines(new, beforeNew) {
			return false
		}
		d.lines = [2][]string{new, new}
	}
	if keep && !d.plain && sameLines(new, beforeNew) {
		return false
	}
	if !d.plain {
		d.lines = [2][]string{old, new}
	}
	d.linesVer++
	d.align()
	d.cache.clearBrk()
	d.fold.clearCanCache()
	if keep && d.plain { // 单栏：增量同步分词状态，按收敛结果精确作废缓存
		first, del, add := diffSpan(beforeNew, new)
		if first <= 2000 {
			d.unitVer++
		}
		d.wrap.hasEdit, d.wrap.edit = true, wrapEdit{at: first, del: del, add: add}
		converged, dirtyEnd := d.syncEditTokens(1, first, del, add)
		if len(d.states[0]) > first+1 {
			d.states[0], d.depths[0] = d.states[0][:first+1], d.depths[0][:first+1]
		}
		if converged {
			d.cache.applyEdit(1, first, del, add, dirtyEnd)
			d.mm.applyEdit(first, del, add, dirtyEnd)
		} else {
			d.cache.dropFrom(first)
			d.mm.dropFrom(first)
		}
		if d.sel.side == 1 {
			d.sel.a, d.sel.b = d.clampPos(d.sel.a), d.clampPos(d.sel.b)
		}
		normalizeCursors(d, true)
		d.fold.shiftRange(first, del, add)
		d.refold()
		if d.search.q != "" {
			d.search.applyPlainEdit(first, del, add)
		}
		return true
	}
	if keep { // Diff 就地编辑新的一边：旧边完全不动，新边同样走增量分词收敛
		first, del, add := diffSpan(beforeNew, new)
		if first <= 2000 {
			d.unitVer++
		}
		converged, dirtyEnd := d.syncEditTokens(1, first, del, add)
		if converged {
			d.cache.applyEdit(1, first, del, add, dirtyEnd)
		} else {
			d.cache.dropSideFrom(1, first)
		}
		d.nav.clamp()
		if d.sel.side == 1 {
			d.sel.a, d.sel.b = d.clampPos(d.sel.a), d.clampPos(d.sel.b)
		}
		normalizeCursors(d, true)
	} else {
		d.unitVer++
		d.coll.reset()
		d.states, d.depths = [2][]uint64{}, [2][]int32{}
		d.cache.reset()
		d.mm.lines = nil
		d.nav.cur = -1
		if d.buf == nil || d.sel.side != 1 {
			d.sel, d.extra, d.selecting = selection{}, nil, false
		} else { // 就地编辑着、旧的一边变了（暂存了一块、提交了）：光标留着
			d.sel.a, d.sel.b = d.clampPos(d.sel.a), d.clampPos(d.sel.b)
			normalizeCursors(d, true)
		}
	}
	if d.plain {
		d.fold.shift(beforeNew, new)
	}
	d.refold()
	if d.search.q != "" { // 内容变了：重找，当前那处留着（夹到新的个数里）
		d.search.run()
		d.search.cur = min(d.search.cur, len(d.search.matches)-1)
	}
	return true
}

// align 按 lines、trim 重新对齐，跟着重算改动、配对的行、行里改了的字。
func (d *diffLayer) align() {
	if d.plain { // 单栏两边是同一份行，对齐了就是每行对自己：不存，空的（不是 nil）只说内容已经换上了
		d.aligned = []Row{}
		d.words, d.nav.list, d.pairs = map[int][2][]Span{}, nil, [2]map[int]int{{}, {}}
		return
	}
	d.aligned = linediff.AlignTrim(d.lines[0], d.lines[1], d.trim)
	d.words = map[int][2][]Span{}
	d.nav.list = linediff.Hunks(d.aligned)
	d.pairs = [2]map[int]int{{}, {}}
	for _, r := range d.aligned {
		if r.Kind == Changed {
			d.pairs[0][r.Old], d.pairs[1][r.New] = r.New, r.Old
		}
	}
}

// SetIgnoreTrim 开、关“忽略行首行尾空白”：只改了缩进、行尾空格的行不算改动（VS Code 的 ignoreTrimWhitespace）。
// 变了就重新对齐：折叠的展开清掉，滚动位置、选中的字留着，当前那处改动夹到新的个数里。
func (d *Diff) SetIgnoreTrim(on bool) {
	if d.trim == on {
		return
	}
	d.trim = on
	if d.aligned == nil {
		return
	}
	d.align()
	d.coll.reset()
	d.nav.clamp()
	d.refold()
	if d.search.q != "" {
		d.search.run()
		d.search.cur = min(d.search.cur, len(d.search.matches)-1)
	}
}

// IgnoreTrim 是现在忽不忽略行首行尾空白。
func (d *diffLayer) IgnoreTrim() bool { return d.trim }

// SetUnified 换成统一的一栏（on：每处改动先列删的、再列加的，左边两列行号）或并排。滚动位置留着，选中的字、行照旧。
func (d *Diff) SetUnified(on bool) {
	if d.unified != on {
		d.unified = on
		d.refold()
	}
}

// Unified 是现在是不是统一的一栏。
func (d *diffLayer) Unified() bool { return d.unified }

// refold 按怎么折（coll）、unified 重排显示的行，跟着重算行和改动的对应。
func (d *Diff) refold() {
	d.refoldVer++
	if d.plain { // 单栏没有改动（nav 不存），没折起来时 rows 也不存（row(i) 就是第 i 行）
		flat := d.rows == nil
		d.rows = d.fold.rows()
		if d.wrap.hasEdit && flat && d.rows == nil { // 改了字、前后都没折：只换改了的那几行
			d.wrap.edited(d.wrap.edit)
		} else {
			d.wrap.topsDirty, d.wrap.etopsDirty = true, true
		}
		d.wrap.hasEdit = false
		d.nav.index()
		return
	}
	d.rows = d.coll.rows(d.aligned)
	if d.unified {
		d.rows = linediff.Unified(d.rows)
	}
	d.wrap.topsDirty, d.wrap.etopsDirty = true, true
	d.nav.index()
}

// rowSide 是统一视图里 row 的字是哪边的：删掉的行是旧的，别的（没改的、加的、折叠）按新的。
func rowSide(r Row) int {
	if r.Kind == Deleted {
		return 0
	}
	return 1
}

// Rows 是现在显示的行（折过的；单栏没折起来时现拼一份，给测试）。
func (d *diffLayer) Rows() []Row {
	if d.rows == nil && d.plain {
		rows := make([]Row, d.nrows())
		for i := range rows {
			rows[i] = d.row(i)
		}
		return rows
	}
	return d.rows
}

// row 是显示的第 i 行：单栏没折起来时 rows 不存，第 i 行就是第 i 行。
func (d *diffLayer) row(i int) Row {
	if d.rows == nil && d.plain {
		return Row{Kind: Same, Old: i, New: i}
	}
	return d.rows[i]
}

// nrows 是显示的行数。
func (d *diffLayer) nrows() int {
	if d.rows == nil && d.plain {
		return len(d.lines[1])
	}
	return len(d.rows)
}

// Selected 是选中的字（没选是 ""）。行尾的 \r 不算。
func (d *Diff) Selected() string { return d.textOf(d.sel) }

// textOf 是 c 选中的字（没选是 ""）。行尾的 \r 不算。单行选区直接切原串零分配。
func (d *diffLayer) textOf(c selection) string {
	if c.empty() {
		return ""
	}
	a, b := c.span()
	lines := d.lines[c.side]
	if a.line == b.line {
		if a.line < 0 || a.line >= len(lines) {
			return ""
		}
		t := strings.TrimSuffix(lines[a.line], "\r")
		s := min(a.off, len(t))
		e := min(b.off, len(t))
		return t[s:max(s, e)]
	}
	var out strings.Builder
	for l := a.line; l <= b.line && l < len(lines); l++ {
		t := strings.TrimSuffix(lines[l], "\r")
		s, e := 0, len(t)
		if l == a.line {
			s = min(a.off, e)
		}
		if l == b.line {
			e = min(b.off, e)
		}
		out.WriteString(t[s:max(s, e)])
		if l < b.line {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// Select 选中 side 那边从 (l0, o0) 到 (l1, o1) 的字（行号从 0 起，o 是字节）。
func (d *editLayer) Select(side, l0, o0, l1, o1 int) {
	d.sel = selection{side: side, a: pos{l0, o0}, b: pos{l1, o1}}
}

// SelectAll 选中 side 那边的全部。
func (d *Diff) SelectAll(side int) {
	lines := d.lines[side]
	if len(lines) == 0 {
		d.sel = selection{}
		return
	}
	last := len(lines) - 1
	d.Select(side, 0, 0, last, len(strings.TrimSuffix(lines[last], "\r")))
}

// GoToLine 跳到新的一边第 line 行（从 0 起，夹到范围里；新的一边是空的时按旧的一边）：在折起来的段里时展开那段，
// 滚到离顶上三行，选择收成那一行行首（就地编辑时光标在那），键盘给视图。
func (d *Diff) GoToLine(line int) {
	side := 1
	if len(d.lines[1]) == 0 {
		side = 0
	}
	n := len(d.lines[side])
	if n == 0 {
		return
	}
	line = min(max(line, 0), n-1)
	i := d.rowOfLine(side, line)
	if i < 0 {
		return
	}
	d.nav.pick(i)
	p := pos{line: line}
	d.sel, d.extra, d.side, d.focus, d.goalX = selection{side: side, a: p, b: p}, nil, side, true, -1
	d.vp.want = i
}

// LineCount 是新的一边有几行（新的一边是空的时旧的一边）：跳行时给的范围。
func (d *diffLayer) LineCount() int {
	if n := len(d.lines[1]); n > 0 {
		return n
	}
	return len(d.lines[0])
}

// Bounds 是上一帧视图画在哪（窗口里的坐标，测试按它点）。
func (d *viewCore) Bounds() wui.Rect { return d.box }

// RowHeight 是上一帧的行高（还没画过是 0）。
func (d *viewCore) RowHeight() float32 { return d.lh }

// Split 是并排时左边占多宽（0 是一半）。给测试用。
func (d *viewCore) Split() float32 { return d.split.at }

// LineX 是 side 那边正文从哪开始（画的坐标，上一帧的）；往左是行号，按在上面是选行。给测试用。
func (d *viewCore) LineX(side int) float32 { return d.textLeft[side] }

// ScrollX 是 side 那边横着滚了多远。给测试用。
func (d *viewCore) ScrollX(side int) float32 { return d.scrollX[side] }

// FoldArrowX 是 rows[i] 那条折叠上 dir 那个箭头的中间在窗口里的 x（新的一边那格）；没有那个箭头时 ok 是 false。给测试用。
func (d *Diff) FoldArrowX(i, dir int) (x float32, ok bool) {
	if !d.hasStyle() {
		return 0, false
	}
	g := d.geomNow(&d.style)
	arrows, n := d.foldArrows(i, g)
	for _, a := range arrows[:n] {
		if a.dir == dir {
			return d.box.X + g.paneX[1] + a.x + a.w/2, true
		}
	}
	return 0, false
}

func (d *diffLayer) wordsOf(r Row) [2][]Span {
	if w, ok := d.words[r.Old]; ok {
		return w
	}
	// 超长压缩行先按 lineMax 在字符边界截断再算词级 diff，避免在单行上花 O(L^2)；同时限制缓存大小。
	if len(d.words) > 2000 {
		for k := range d.words {
			if k < r.Old-500 || k > r.Old+500 {
				delete(d.words, k)
				if len(d.words) <= 1000 {
					break
				}
			}
		}
		if len(d.words) > 2000 {
			clear(d.words)
		}
	}
	o, n := linediff.Words(clean(d.lines[0][r.Old]), clean(d.lines[1][r.New]))
	w := [2][]Span{o, n}
	d.words[r.Old] = w
	return w
}

// codeToken 报这种词里的括号算不算数：字符串、注释、正则里的不算。
func codeToken(k editor.TokenKind) bool {
	switch k {
	case editor.TokenString, editor.TokenEscape, editor.TokenComment, editor.TokenRegexp:
		return false
	}
	return true
}

// lineMax 是一行最多排多少字节：再长的（压缩过的 JS）后面看不到也没关系，排它太慢。
const lineMax = 4000

// runeFloor 把字节偏移 off 向下夹到 s 的合法 UTF-8 字符起点。
func runeFloor(s string, off int) int {
	off = min(max(off, 0), len(s))
	for off > 0 && off < len(s) && !utf8.RuneStart(s[off]) {
		off--
	}
	return off
}

func clean(s string) string {
	s = strings.TrimSuffix(s, "\r")
	if len(s) > lineMax {
		s = s[:runeFloor(s, lineMax)]
	}
	return s
}

func utf16Len(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

func (s *Style) tabSize() int {
	if s != nil && s.Tab > 0 {
		return s.Tab
	}
	return 4
}

func (s *Style) lineHeight() float32 {
	if s.LineHeight > 0 {
		return s.LineHeight
	}
	return 1.5
}

// canPick 是能不能点行号选行。
func (s *Style) canPick() bool { return s.Lines != nil && s.SetLines != nil }

// geom 是这一帧的版面（本地坐标，左上角是 0, 0）。
type geom struct {
	w, h      float32
	lh        float32
	act       float32 // 放改动按钮的那一条多宽（Style.HunkBarW），在新的一边（统一视图那一栏）左边
	paneX     [2]float32
	paneW     [2]float32
	numR      float32 // 行号右边对齐到格子里的哪（统一视图：旧的行号）
	numR2     float32 // 统一视图：新的行号右边对齐到哪（并排时和 numR 一样）
	markX     float32 // + − 的位置
	textX     float32 // 正文从格子里的哪开始
	content   float32 // 全部行多高
	ruler     wui.Rect
	mm        wui.Rect // 小地图（没有时 W 为 0），在概览条左边
	right     float32  // 右边让出多宽：概览条，有小地图时再加它
	asc       float32
	desc      float32
	cw        float32    // 一个数字多宽
	squiggles []Squiggle // 排好序的诊断波浪线（prepMarks 填充）
	sqMax     []int      // squiggles[0..i] 的前缀最大 BL，供 paintSquiggles 二分跳查
	notes     []Note     // 排好序的行尾淡字（prepMarks 填充）
}

// paneAt 返回本地坐标 x 落在哪一栏（0 左、1 右）；放改动按钮的那一条算右边的行号。
func (g geom) paneAt(x float32) int {
	if x >= g.paneX[1]-g.act {
		return 1
	}
	return 0
}

// inGutter 是 x 在不在那边的行号、+ − 上（正文左边）。
func (g geom) inGutter(x float32) bool {
	side := g.paneAt(x)
	return x-g.paneX[side] < g.textX-4
}

const rulerW = 14

func (d *Diff) geom(s *Style, w, h, scale float32) geom {
	size := s.Font.Size
	if size <= 0 {
		size = 13
	}
	scale = max(scale, 1)
	g := geom{w: w, h: h}
	g.lh = float32(math.Round(float64(size*s.lineHeight()*scale))) / scale
	digits := digitCount(max(len(d.lines[0]), len(d.lines[1]), 1))
	fi := fontInfo(s.Font)
	cw := fi.w
	g.cw = cw
	g.numR = 10 + float32(digits)*cw
	g.numR2 = g.numR
	if d.unified { // 两列行号：旧的、新的
		g.numR2 = g.numR + 8 + float32(digits)*cw
	}
	g.markX = g.numR2 + 8
	g.textX = g.markX + cw + 8
	if d.bare { // 没有行号那一列：字前面留一点空
		g.numR, g.numR2, g.markX, g.textX = 0, 0, 0, 8
	} else if d.plain { // 一列行号，后面是折叠箭头那一格
		g.numR = plainNumbersW(len(d.lines[1]), cw)
		g.numR2, g.markX = g.numR, g.numR
		g.textX = g.numR + 4 + foldGutterW + 6
	}
	if !d.plain {
		g.act = s.HunkBarW
	}
	if d.unified { // 一栏：两边的“格子”是同一个
		g.paneX = [2]float32{g.act, g.act}
		g.paneW = [2]float32{w - g.act, w - g.act}
	} else {
		left := (w - 1 - g.act) / 2 // 两栏一样宽
		if d.split.at > 0 {
			left = min((w-1)*max(d.split.at, splitMin), (w-1)*(1-splitMin)-g.act)
		}
		g.paneW[0] = float32(math.Floor(float64(max(left, 0))))
		g.paneX[1] = g.paneW[0] + 1 + g.act
		g.paneW[1] = w - g.paneX[1]
	}
	g.right = rulerW
	if d.plain && s.Minimap && w >= minimapMinW {
		g.mm = wui.Rect{X: w - rulerW - minimapW, W: minimapW, H: h}
		g.right += minimapW
	}
	if d.wrap.on {
		d.wrap.setWidth(g)
	}
	g.content = float32(d.wrap.top(d.nrows())) * g.lh
	g.ruler = wui.Rect{X: w - rulerW, Y: 0, W: rulerW, H: h}
	g.asc, g.desc = fi.m.Ascent, fi.m.Descent
	return g
}

func (d *Diff) geomNow(s *Style) geom {
	g := d.geom(s, d.w, d.h, 1)
	if d.lh > 0 {
		g.lh = d.lh
		g.content = float32(d.wrap.top(d.nrows())) * g.lh
	}
	return g
}

var widthCache sync.Map // wui.Font → *fontWidth（含数字宽与字体度量，避免每帧调 CoreText Metrics）

type fontWidth struct {
	f wui.Font
	w float32
	m wui.FontMetrics
}

// lastWidth 是 fontInfo 上一次问的字体和缓存条目（无锁 O(1) 快路）。
var lastWidth atomic.Pointer[fontWidth]

func fontInfo(f wui.Font) *fontWidth {
	if l := lastWidth.Load(); l != nil && l.f == f {
		return l
	}
	if v, ok := widthCache.Load(f); ok {
		fw := v.(*fontWidth)
		lastWidth.Store(fw)
		return fw
	}
	w := float32(7.8)
	if gs := wui.Shape("0", f); len(gs) > 0 {
		w = gs[0].Advance
	}
	fw := &fontWidth{f: f, w: w, m: f.Metrics()}
	widthCache.Store(f, fw)
	lastWidth.Store(fw)
	return fw
}

func charWidth(f wui.Font) float32           { return fontInfo(f).w }
func fontMetrics(f wui.Font) wui.FontMetrics { return fontInfo(f).m }

// tail 是最后一行下面还能滚出来多少：照 VS Code 的 scrollBeyondLastLine，单栏编辑器和 Diff（并排、统一）都能把最后一行
// 滚到顶上；一屏放得下的不滚，只留三行。恢复的标签滚回原来的顶、跳到文件末尾的定义、跳到最后一处改动都靠它。
func (d *diffLayer) tail(g geom) float32 {
	if g.content > g.h {
		return max(g.lh*3, g.h-g.lh)
	}
	return g.lh * 3
}

// lineOf 是一行在 side 那边是第几行（Fold 行是折起来的第一行），没有是 -1。
func lineOf(r Row, side int) int {
	if side == 0 {
		return r.Old
	}
	return r.New
}

// View 建 Diff 的视图（并排，或 SetUnified 后统一的一栏）：自己管滚动（竖着、横着都是两边一起走），
// 只排、只画看得见的行。点折叠条展开那一段。
func View(c *wui.Context, key any, d *Diff, s Style) wui.Element {
	if d.hover >= d.nrows() {
		d.hover = -1
	}
	if d.nav.cur >= len(d.nav.list) {
		d.nav.cur = -1
	}
	d.setStyle(s)
	st := &d.style
	d.wrap.set(st.Wrap)
	d.editable, d.buf = st.Buf != nil && !st.ReadOnly, st.Buf
	if d.bare = d.plain && st.NoGutter; d.bare {
		d.fold.unfoldAll()
	}
	if !d.editable {
		d.compose = ""
	}
	d.vp.still = c.Preferences().ReduceMotion
	d.vp.step(c)
	if d.w > 0 { // 跳到哪处在建视图时就滚过去：改动上那排按钮按滚好的位置摆（还没画过的等画的时候）
		g := d.geomNow(st)
		d.vp.apply(g)
		d.revealCaret(g, st)
		d.search.scroll(g, st)
		d.vp.clamp(g)
	}
	el := wui.Box(c.Key(key)).Grow(1).MinHeight(0).MinWidth(0).Clip().Background(st.Code.Background).Label(st.Label).
		Focusable().FocusRing(false)
	if d.focus {
		d.focus = false
		el.Focus(wui.FocusOptions{PreventScroll: true})
	}
	if d.focused = el.Focused(); !d.focused {
		d.keys.cancel() // 按了和弦的第一个键以后焦点走了：回来时不再等第二个键
	}
	if _, ok := d.caret(st); ok { // 就地编辑、有光标：收字和输入法（候选框在光标处）
		el.TextCaret(d.caretBox)
	}
	if !el.Hovered() && !d.vp.drag && d.vp.hdrag == 0 && !d.split.drag && !d.mm.drag { // 指针走了（没有“离开”事件，问 Hovered）
		d.hover, d.onBar, d.vp.hover, d.split.hover, d.mm.on = -1, false, 0, false, false
		d.sticky.hover, d.fold.hover = stickyHit{}, false
	}
	switch {
	case d.mm.on || d.mm.drag:
		el.Cursor(wui.CursorDefault)
	case d.split.hover || d.split.drag:
		el.Cursor(wui.CursorResizeEW)
	case d.vp.hover > 0 && !d.selecting && !d.picking || d.vp.hdrag > 0:
		el.Cursor(wui.CursorDefault)
	case d.hover >= 0 && d.row(d.hover).Kind == Fold && !d.onBar:
		el.Cursor(wui.CursorPointer)
	case d.gutter && !d.selecting || d.picking:
		el.Cursor(wui.CursorDefault)
	case d.hover >= 0 && !d.onBar || d.selecting:
		el.Cursor(wui.CursorText)
	}
	el.Draw(func(p *wui.Painter, r wui.Rect) {
		st := &d.style
		g := d.geom(st, r.W, r.H, p.Scale())
		d.w, d.h, d.lh, d.box = r.W, r.H, g.lh, r
		d.textLeft = [2]float32{r.X + g.paneX[0] + g.textX, r.X + g.paneX[1] + g.textX}
		d.vp.apply(g)
		d.revealCaret(g, st)
		d.search.scroll(g, st)
		d.vp.clamp(g)
		p.Clip(r, 0, func() { d.paint(p, r, g, st) }) // 最后一行露一半时别画到下面那栏上
	})
	el.HandleInput(func(ev wui.InputEvent) bool {
		st := &d.style
		if st.Intercept != nil && st.Intercept(ev) {
			return true
		}
		took := d.input(ev, st)
		if took && st.Changed != nil {
			st.Changed()
		}
		return took
	})
	d.dwell.tick(c, el.Hovered(), st)
	cur := ""
	if d.plain && d.sel.b.line < len(d.lines[1]) {
		cur = clean(d.lines[1][d.sel.b.line])
	}
	d.occ.tick(c, st, cur)
	size, fsize := d.barBox, d.search.box
	d.barBox, d.search.box = wui.Rect{}, wui.Rect{}
	findOpen := d.Find.Open && st.FindBar != nil
	if findOpen {
		el.Children(func() {
			bar := wui.Row(c).Key("find bar").Absolute().Right(rulerW + 10).Top(findTop).Cursor(wui.CursorDefault)
			d.style.FindBar(c, bar)
			if b := bar.Bounds(); b.W > 0 {
				fsize = b
			} else if fsize.W == 0 {
				fsize = wui.Rect{W: 300, H: 32}
			}
			d.search.box = wui.Rect{X: d.w - rulerW - 10 - fsize.W, Y: findTop, W: fsize.W, H: fsize.H}
		})
	}
	if i := d.nav.bar(); i >= 0 && st.HunkBar != nil {
		el.Children(func() {
			g := d.geomNow(st)
			left, top := g.paneX[1]-g.act, d.nav.top(i)+(d.lh-size.H)/2
			if size.H == 0 {
				top = d.nav.top(i)
			}
			if findOpen && left+g.act > d.search.box.X { // 窄得查找条盖过来了：放到它下面
				top = max(top, findTop+fsize.H+4)
			}
			bar := wui.Row(c).Key("hunk bar").Absolute().Left(left).Top(top).Width(g.act).Justify(wui.Center).
				Cursor(wui.CursorDefault).KeepFocus()
			d.style.HunkBar(c, bar, i, d.nav.list[i])
			// Bounds 是上一帧的（跳了一处改动后位置就不对了），只拿它的大小，位置按这一帧摆的算；还没量过先当 80 × 一行
			if b := bar.Bounds(); b.W > 0 {
				size = b
			} else if size.W == 0 {
				size = wui.Rect{W: g.act, H: d.lh}
			}
			d.barBox = wui.Rect{X: left, Y: top, W: size.W, H: size.H}
		})
	}
	return el
}
