package ged

import wui "github.com/egoist/mygo/ui"

// 右键菜单：菜单本身由调用方通过 mygo 原生 ContextMenu（PopoverMenus）呈现，视图只记按在哪（Spot），
// 再给几个菜单项要用的动作（Run 编辑菜单的命令、SpotLine 按在的那一行的字、FileLine 跳到文件的哪一行）。
// 右键按下或按 ⇧F10 / 菜单键时视图记下 Spot（右键按在选区外时同步挪动选区/光标），然后不吞事件，交由 mygo 打开 ContextMenu。

// Spot 是右键按在哪。
type Spot struct {
	Side int // 0 旧的一边、1 新的一边
	Line int // 那边第几行（从 0 起）；按在折叠条上、那边是空的（对面多出的行）时 -1
	Hunk int // 第几处改动；不在改动上 -1
	New  int // 跳到文件时去新的一边第几行：那一行有新的一边就是它，不然是它下面最近的一行新的
	Fold int // 按在折叠条上时是第几行（rows 的下标，给 ExpandMore），不然 -1
}

// ContextMenu 是视图这边的右键菜单状态：记录上一次右键（或 ⇧F10 / 菜单键）对着哪。
type ContextMenu struct {
	d    *Diff
	spot Spot // 上一次右键（或 KeySpot）记下的位置
	none bool // 上一次右键按在滚动条、小地图上
}

// ContextMenu 是视图的右键菜单（按在哪、键盘开菜单时对着哪）。
func (d *Diff) ContextMenu() *ContextMenu { return &d.menu }

// Spot 是上一次右键（或 KeySpot）记下的位置。
func (cm *ContextMenu) Spot() Spot { return cm.spot }

// None 是上一次右键按在滚动条、小地图上：那里没有菜单。mygo 1.0 里右键吞不掉，
// 外面往 ContextMenu 里放菜单项以前先问它，为真时一项都不放（空菜单不弹）。
func (cm *ContextMenu) None() bool { return cm.none }

// input 在右键按下（或 ⇧F10 / 菜单键）时记下位置并更新选区/光标，然后返回 took=false、handled=true
// 让外层输入回调直接返回 false，使 mygo 继续派发给元素上挂的 ContextMenu。
// 按在右侧滚动条 / 小地图区域上的右键不打开菜单（None）。
func (cm *ContextMenu) input(ev InputEvent, g geom, s *Style) (took, handled bool) {
	switch ev.Kind {
	case InputPointerDown:
		if !(ev.Button == 1 || ev.Button == 0 && ev.Mods&wui.Ctrl != 0) {
			return false, false
		}
		if cm.none = ev.X >= g.w-g.right; cm.none {
			return true, true
		}
		cm.at(ev, g, s)
		if s.Changed != nil {
			s.Changed()
		}
		return false, true
	case InputKeyDown:
		if ev.Key == wui.KeyContextMenu && ev.Mods == 0 || ev.Key == wui.KeyF10 && ev.Mods == wui.Shift {
			sp, _, _ := cm.KeySpot()
			cm.none = false
			cm.SetSpot(sp)
			return false, true
		}
	}
	return false, false
}

// at 记下右键按在哪；按在正文上、不在选中的字里时选择挪到那里（只看时是取消选择，就地编辑时放光标），
// VS Code 也是这样：右键菜单对着的总是指针下的东西。
func (cm *ContextMenu) at(ev InputEvent, g geom, s *Style) {
	d := cm.d
	d.focus = true
	d.goalX = -1
	d.hist.cut()
	side := g.paneAt(ev.X)
	i := d.vp.rowAt(ev.Y, g)
	if d.unified && i >= 0 {
		side = rowSide(d.row(i))
	}
	cm.spot = Spot{Side: side, Line: -1, Hunk: -1, New: d.newLineFrom(i), Fold: -1}
	if i >= 0 && d.row(i).Kind == Fold {
		cm.spot.Fold = i
	}
	if i < 0 || d.row(i).Kind == Fold {
		return
	}
	d.side = side
	cm.spot.Hunk = d.nav.pick(i)
	line := lineOf(d.row(i), side)
	cm.spot.Line = line
	if line < 0 || g.inGutter(ev.X) {
		return
	}
	p := d.posAt(ev.X, ev.Y, side, g, s)
	if !d.sel.empty() && d.sel.side == side {
		if a, b := d.sel.span(); !p.less(a) && !b.less(p) {
			return
		}
	}
	d.sel, d.extra = selection{side: side, a: p, b: p}, nil
}

// newLineFrom 是 rows[i] 往下第一行新的一边的行号（rows[i] 自己有就是它）；到底了是最后一行。
func (d *diffLayer) newLineFrom(i int) int {
	for k := max(i, 0); k < d.nrows(); k++ {
		r := d.row(k)
		if r.Kind == Fold {
			continue
		}
		if r.New >= 0 {
			return r.New
		}
	}
	return max(len(d.lines[1])-1, 0)
}

// KeySpot 是键盘开菜单（⇧F10 / 菜单键）时对着哪：就地编辑有光标时按光标，不然按选中的字的头、当前那处改动、视口顶上那一行；
// x、y 是菜单开在哪（本地坐标，那一行下面、正文的左边）。不改状态：调用方开菜单时再 SetSpot。
func (cm *ContextMenu) KeySpot() (sp Spot, x, y float32) {
	d := cm.d
	side, line := d.side, -1
	switch {
	case d.buf != nil && d.sel.side == 1:
		side, line = 1, d.sel.b.line
	case !d.sel.empty():
		a, _ := d.sel.span()
		side, line = d.sel.side, a.line
	}
	i := -1
	if line >= 0 {
		// KeySpot 必须只读：用 O(log N) diffRow 定位，不展开折叠段
		i = d.diffRow(side, line)
	}
	if i < 0 {
		i = d.nav.curRow()
	}
	if i < 0 && d.lh > 0 {
		i = d.wrap.rowIndex(int(d.ScrollY / d.lh))
	}
	side = min(max(side, 0), 1)
	if i < 0 || i >= d.nrows() {
		return Spot{Side: side, Line: -1, Hunk: -1, Fold: -1}, d.textLeft[side] - d.box.X, d.lh
	}
	if d.unified {
		side = rowSide(d.row(i))
	}
	sp = Spot{Side: side, Line: lineOf(d.row(i), side), Hunk: d.nav.at(i), New: d.newLineFrom(i), Fold: -1}
	if d.row(i).Kind == Fold {
		sp.Line, sp.Fold = -1, i
	}
	y = float32(d.wrap.top(i+1))*d.lh - d.ScrollY
	return sp, d.textLeft[side] - d.box.X, min(max(y, d.lh), max(d.h-d.lh, d.lh))
}

// SetSpot 定菜单对着哪（键盘开菜单时用 KeySpot 给的）。
func (cm *ContextMenu) SetSpot(sp Spot) { cm.spot = sp }

// SpotLine 是 Spot 那一行的字（没有那一行时 ok 为 false）。
func (cm *ContextMenu) SpotLine() (string, bool) {
	d := cm.d
	sp := cm.spot
	if sp.Line < 0 || sp.Side < 0 || sp.Side > 1 || sp.Line >= len(d.lines[sp.Side]) {
		return "", false
	}
	return clean(d.lines[sp.Side][sp.Line]), true
}

// Run 执行编辑菜单的命令（"copy" "cut" "paste" "selectAll" "undo" "redo"），和菜单栏的一样；没接返回 false。
func (d *Diff) Run(cmd string) bool {
	if d.w <= 0 {
		return false
	}
	d.focus = true
	return d.input(InputEvent{Kind: InputCommand, Text: cmd}, &d.style)
}

// CanEdit 是这一帧能就地编辑（给了 Style.Buf）。
func (d *editLayer) CanEdit() bool { return d.editable }

// HasSelection 是选着字（不是光标）。
func (d *editLayer) HasSelection() bool { return !d.sel.empty() }

// CanCopy 是复制得到东西：选了字，或者有光标（复制它所在的整行）。
func (d *Diff) CanCopy() bool {
	_, ok := d.caret(&d.style)
	return ok || d.picked()
}

// FoldSize 是 rows[i] 那条折叠折了几行（不是折叠是 0）。
func (d *diffLayer) FoldSize(i int) int {
	if i < 0 || i >= d.nrows() || d.row(i).Kind != Fold {
		return 0
	}
	return d.row(i).N
}
