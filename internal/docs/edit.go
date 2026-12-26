package docs

import (
	"time"

	"github.com/lemoeade/grove/internal/text"
)

// 文件标签的编辑器是 Grove 自己画的 ged 单栏编辑器（ui/gedfile.go，交来的是 EditorView）。光标、选中的字在编辑模型里（editing.go），
// 和 ged 每帧对齐；要看界面的（看得见哪几行、滚动、查找条、补全列表、悬停提示、编辑器命令）走下面这几个，问 ged。
// 还没画过（刚打开、不起界面的测试）时这些没有界面可问：看得见的行是 0, 0，滚动不做，命令只做不要界面的（Exec）。

// Finder 是部件上的查找条（Diff 和单栏编辑器都有）。
type Finder interface {
	CanEdit() bool
	OpenFind()
	OpenReplace()
	FindStep(dir int) bool // 跳到下一处（1）/ 上一处（-1）
	FindShown() bool       // 查找条开着、有要找的字
}

// Peeker 预看一行：滚过去、标出来，光标和选择不动（命令面板里敲行号、挑符号时）。
type Peeker interface {
	Peek(line int)     // 从 0 起；Diff 是新的一边的行
	PeekEnd(back bool) // 收掉；back 是滚回预看以前的地方
}

// EditorView 是界面画这个标签用的单栏编辑器（ui 给 ged 包一层，每帧画之前 SetEditorView）。
type EditorView interface {
	Finder
	Peeker
	VisibleLines() (first, last int)
	TopLine() (line float64, ok bool)
	RowOf(line float64) float64
	LineAtRow(v float64) float64
	ScrollToLineFrac(line float64)
	ScrollToLine(line int)
	Command(cmd text.Command) bool
	Focused() bool
	FoldImports() bool
	Chord() text.Binding
	ChordKey(stroke text.Binding) bool
	CancelChord() bool
}

// SetEditorView 是界面每帧画编辑器之前：画它的部件。
func (d *Doc) SetEditorView(v EditorView) { d.edView = v }

// EditorView 是上一帧画这个标签的单栏编辑器；还没画过为 nil。
func (d *Doc) EditorView() EditorView { return d.edView }

// UsingEd 是上一帧画的是单栏编辑器。
func (d *Doc) UsingEd() bool { return d.edView != nil }

// VisibleLines 是上一帧看得见的第一行和最后一行（从 0 起），还没画过是 0, 0。
func (d *Doc) VisibleLines() (first, last int) {
	if d.UsingEd() {
		return d.edView.VisibleLines()
	}
	return 0, 0
}

// TopLine 是上一帧顶上那一行（从 0 起，带小数：滚上去了几分之几）；还没画过 ok 为 false。
func (d *Doc) TopLine() (float64, bool) {
	if d.UsingEd() {
		return d.edView.TopLine()
	}
	return 0, false
}

// RowOf 是第 line 行（可带小数）从编辑器的第几个屏幕行起（折行的行占几行、折起来的不占）；没画过一行一个屏幕行。
func (d *Doc) RowOf(line float64) float64 {
	if d.UsingEd() {
		return d.edView.RowOf(line)
	}
	return line
}

// LineAtRow 是 RowOf 反过来：编辑器的第 v 个屏幕行（带小数）对着第几行（带小数）。
func (d *Doc) LineAtRow(v float64) float64 {
	if d.UsingEd() {
		return d.edView.LineAtRow(v)
	}
	return v
}

// ScrollToFrac 把第 line 行（可带小数）滚到顶上。
func (d *Doc) ScrollToFrac(line float64) {
	if d.UsingEd() {
		d.edView.ScrollToLineFrac(line)
	}
}

// ScrollTo 把第 line 行滚到顶上。
func (d *Doc) ScrollTo(line int) {
	if d.UsingEd() {
		d.edView.ScrollToLine(line)
	}
}

// peeker 是画着这个标签的部件：预览、Diff，或者编辑器；还没画过为 nil。
func (d *Doc) peeker() Peeker {
	switch {
	case d.pvView != nil && (d.Previewing() || d.Kind == MDPreview):
		return d.pvView
	case d.UsingGed():
		return d.DiffModel.View
	case d.UsingEd() && !d.Previewing():
		return d.edView
	}
	return nil
}

// CanPeek 是画过了，能预看。
func (d *Doc) CanPeek() bool { return d.peeker() != nil }

// Peek 预看第 line 行（从 0 起，Diff 是新的一边的）：滚过去、标出来，光标不动。没画过的不做。
func (d *Doc) Peek(line int) {
	if v := d.peeker(); v != nil {
		v.Peek(line)
	}
}

// PeekEnd 收掉预看；back 是滚回预看以前的地方。
func (d *Doc) PeekEnd(back bool) {
	if v := d.peeker(); v != nil {
		v.PeekEnd(back)
	}
}

// Run 在编辑器里执行一个编辑器命令（菜单、命令面板来的），做了返回 true；还没画过只做不要界面的（Exec）。
func (d *Doc) Run(cmd text.Command) bool {
	if d.UsingEd() {
		return d.edView.Command(cmd)
	}
	return d.Exec(cmd)
}

// Completions 是 ged 编辑器上的补全列表：从缓冲区第 Start 个字节到光标是正在打的词，Items 是给的候选
// （按打的字筛，见 ui/edcompl.go），Sel 是选中第几个（筛过的里面）。
type Completions struct {
	Start int
	Items []text.Completion
	Sel   int
	Extra int // Items 最后这么多项是垫在语言服务器给的后面、按名字找来的词：大小写对上了也不排到它们前面
}

// Step 把选中在 n 项里挪 by 项，两头绕回。
func (c *Completions) Step(by, n int) { c.Sel = ((c.Sel+by)%n + n) % n }

// Page 把选中在 n 项里挪 by 项（翻页），到头停住，不绕回。
func (c *Completions) Page(by, n int) { c.Sel = max(0, min(c.Sel+by, n-1)) }

// Pick 选中第 i 项。
func (c *Completions) Pick(i int) { c.Sel = i }

// Clamp 让选中不超过 n 项的最后一项（列表变短了）。
func (c *Completions) Clamp(n int) { c.Sel = min(c.Sel, n-1) }

// Tip 是编辑器上的悬停提示：对着缓冲区 [Start, End) 那几个字，Code 是声明（等宽字画），Body 是下面画的
// （界面认得的数据：langclient.HoverTip、langclient.SigTip；nil 只有声明）。
type Tip struct {
	Start, End int
	Code       string
	Body       any
	// Keyboard 是跟着打字出来的（签名帮助）：指针离开编辑器不关，Esc、光标出了调用才关
	Keyboard bool
}

// EditorFocused 是编辑器上一帧有键盘焦点。
func (d *Doc) EditorFocused() bool { return d.UsingEd() && d.edView.Focused() }

// Chord 是编辑器（Diff）正等着第二个键的那个和弦的第一个键（⌘K）；没在等时 Key 为 0。
func (d *Doc) Chord() text.Binding {
	if v := d.chords(); v != nil {
		return v.Chord()
	}
	return text.Binding{}
}

// ChordKey 把 stroke（只看 Mods 和 Key）交给编辑器（Diff）当和弦的第二个键，返回接了没有。
func (d *Doc) ChordKey(stroke text.Binding) bool {
	v := d.chords()
	return v != nil && v.ChordKey(stroke)
}

// CancelChord 不等和弦的第二个键了（它归窗口的命令，app/chords.go）。返回刚才是不是真在等：键盘已经不在这个视图里的不算。
func (d *Doc) CancelChord() bool {
	v := d.chords()
	return v != nil && v.CancelChord()
}

type chorder interface {
	Chord() text.Binding
	ChordKey(stroke text.Binding) bool
	CancelChord() bool
}

// chords 是认和弦的那个视图：单栏编辑器，或画着这个标签的 Diff，或没有文字的 Diff 的卡片；都没有是 nil。
func (d *Doc) chords() chorder {
	switch {
	case d.UsingEd():
		return d.edView
	case d.card != nil && d.card.keys.On:
		return d.card
	case d.IsDiffView() && d.DiffModel != nil && d.DiffModel.View != nil:
		return d.DiffModel.View
	}
	return nil
}

// cardKeys 是没有文字的 Diff（图片、子模块、改动已经不在了的）按了一半的和弦：没有视图认键，键盘在标签的卡片上。
type cardKeys struct {
	keys     text.Keymap
	bindings []text.Binding
	run      func(cmd text.Command) bool
}

// CardKey 把卡片上按下的键 stroke 按 bindings（叠在默认键上）查成 Diff 的命令交给 run，返回接了没有。和 Diff 的视图一个规矩：
// 和弦的第一个键记下来（Chord 写着），第二个键从这里或 ChordKey 来。
func (d *Doc) CardKey(stroke text.Binding, bindings []text.Binding, run func(cmd text.Command) bool) bool {
	if d.card == nil {
		d.card = &cardKeys{}
	}
	d.card.bindings, d.card.run = bindings, run
	switch cmd := d.card.keys.Lookup(stroke.Mods, stroke.Key, bindings, false); {
	case cmd == text.ChordPending || cmd == text.ChordDropped:
		return true
	case cmd == text.NextHunk || cmd == text.PreviousHunk || text.ForDiff(cmd):
		return run(cmd)
	}
	return false
}

// CardTick 等卡片上那个和弦的第二个键等到 now；返回还要等多久（0 是没在等）。
func (d *Doc) CardTick(now time.Time) time.Duration {
	if d.card == nil {
		return 0
	}
	return d.card.keys.Tick(now)
}

func (c *cardKeys) Chord() text.Binding { return c.keys.Pending() }

func (c *cardKeys) CancelChord() bool {
	on := c.keys.On
	c.keys.Cancel()
	return on
}

func (c *cardKeys) ChordKey(stroke text.Binding) bool {
	c.keys.Cancel()
	cmd := c.keys.Second(stroke.Mods, stroke.Key, c.bindings, false)
	return cmd != text.NoCommand && c.run(cmd)
}
