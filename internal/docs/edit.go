package docs

import "github.com/lemoeade/grove/internal/text"

// 文件标签有两种编辑器：mygo 的（St 画）和 Grove 自己画的 ged 单栏编辑器（Ed，ui/gedfile.go）。用 ged 时 St 还在：
// 光标、选中的字、缓冲区和它对齐着，App 照旧问 St 的光标、调 St.GoTo、St.Select；只有要看界面的（看得见哪几行、
// 滚动、查找条、补全列表、悬停提示、编辑器命令）走下面这几个，画的是 ged 时问 ged。

// UsingEd 是上一帧画的是 ged 的单栏编辑器。
func (d *Doc) UsingEd() bool { return d.EdOn && d.Ed != nil }

// VisibleLines 是上一帧看得见的第一行和最后一行（从 0 起），还没画过是 0, 0。
func (d *Doc) VisibleLines() (first, last int) {
	if d.UsingEd() {
		return d.Ed.VisibleLines()
	}
	return d.St.VisibleLines()
}

// TopLine 是上一帧顶上那一行（从 0 起），ged 带小数（滚上去了几分之几），mygo 的编辑器是整数；还没画过 ok 为 false。
func (d *Doc) TopLine() (float64, bool) {
	if d.UsingEd() {
		return d.Ed.TopLine()
	}
	first, last := d.St.VisibleLines()
	return float64(first), last > 0
}

// RowOf 是第 line 行（可带小数）从编辑器的第几个屏幕行起（折行的行占几行、折起来的不占）；mygo 的编辑器一行一个屏幕行。
func (d *Doc) RowOf(line float64) float64 {
	if d.UsingEd() {
		return d.Ed.RowOf(line)
	}
	return line
}

// LineAtRow 是 RowOf 反过来：编辑器的第 v 个屏幕行（带小数）对着第几行（带小数）。
func (d *Doc) LineAtRow(v float64) float64 {
	if d.UsingEd() {
		return d.Ed.LineAtRow(v)
	}
	return v
}

// ScrollToFrac 把第 line 行（可带小数）滚到顶上；mygo 的编辑器只认整行。
func (d *Doc) ScrollToFrac(line float64) {
	if d.UsingEd() {
		d.Ed.ScrollToLineFrac(line)
		return
	}
	d.St.ScrollTo(int(line))
}

// ScrollTo 把第 line 行滚到顶上。
func (d *Doc) ScrollTo(line int) {
	if d.UsingEd() {
		d.Ed.ScrollToLine(line)
		return
	}
	d.St.ScrollTo(line)
}

// Run 在编辑器里执行一个编辑器命令（菜单、命令面板来的），做了返回 true。ged 自己不做的它交给 St（见 ui/gedfile.go）。
func (d *Doc) Run(cmd text.Command) bool {
	if d.UsingEd() {
		return d.Ed.Command(cmd)
	}
	return d.St.Run(cmd)
}

// Completions 是 ged 编辑器上的补全列表：从缓冲区第 Start 个字节到光标是正在打的词，Items 是给的候选
// （按打的字筛，见 ui/gedfile.go），Sel 是选中第几个（筛过的里面）。
type Completions struct {
	Start int
	Items []text.Completion
	Sel   int
}

// ShowCompletions 开补全列表（和 State.ShowCompletions 一样）：从 start 到光标的字被选中的那项换掉。
func (d *Doc) ShowCompletions(start int, items []text.Completion) {
	if d.UsingEd() {
		d.EdCompl = &Completions{Start: start, Items: items}
		return
	}
	d.St.ShowCompletions(start, items)
}

// Tip 是编辑器上的悬停提示：对着缓冲区 [Start, End) 那几个字，Code 是声明（等宽字画），Body 是下面画的
// （界面认得的数据：app.HoverTip、app.SigTip；nil 只有声明）。
type Tip struct {
	Start, End int
	Code       string
	Body       any
	// Keyboard 是跟着打字出来的（签名帮助）：指针离开编辑器不关，Esc、光标出了调用才关
	Keyboard bool
}

// ShowTip 开悬停提示 t：ged 上挂在 EdTip；mygo 的编辑器等界面下一次画它时交给 State.ShowHover（TakeStTip）。
func (d *Doc) ShowTip(t *Tip) {
	if d.UsingEd() {
		d.EdTip = t
		return
	}
	d.stTip = t
}

// TakeStTip 拿走等着交给 mygo 编辑器的悬停提示（没有为 nil）。
func (d *Doc) TakeStTip() *Tip {
	t := d.stTip
	d.stTip = nil
	return t
}

// EditorFocused 是编辑器上一帧有键盘焦点（ged 的或 mygo 的，看这一帧用的哪个）。
func (d *Doc) EditorFocused() bool {
	if d.UsingEd() {
		return d.Ed.Focused()
	}
	return d.St.Focused()
}
