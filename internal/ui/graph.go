package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
)

// 这个文件画右栏历史每行最左边的提交图：泳道算法在 internal/graph，读历史时就算好了（History.Graph），这里只按行画。
// 每行一个图格，撑满行高：上半截（行顶到节点）是上一行连下来的竖线，节点，下半截（节点到行底）是这一行连到下一行的线，
// 弯都在下半截：竖着出来，圆角转平，走到目标泳道，再圆角转竖（graphBend）。一格里画什么先算成一个能比较的
// graphCell（commitCell、passCell……，绑定里算），画的时候只照它画（graphBox），没变的行不重画。
// 分出岔的历史用泳道的颜色；只有一条线的历史（thin）线细而淡，节点是小灰点，只有 HEAD 用强调色（thinNode）。
// "所有仓库"那一页按时间合并几个仓库的历史，没有泳道，不画图；搜索结果、文件历史只画点（dotCell）。

// 图的几何，单位 DIP。
const (
	graphLane   = 12  // 泳道间距
	graphLeft   = 4   // 左边距
	graphRight  = 2   // 右边距
	graphMax    = 6   // 图格最多这么多条泳道宽；再多的照样画，被图格裁掉
	graphNodeR  = 3.2 // 节点半径
	graphRingR  = 5.5 // HEAD 外面那圈的半径
	graphRingW  = 1.4 // 圈（HEAD、合并提交）的线宽
	graphCoreR  = 2.6 // HEAD 圈里那个点的半径
	graphStroke = 1.5 // 线宽
	graphBendR  = 5.5 // 拐弯的圆角半径
	graphDash   = 2   // 虚线（"未提交的改动"）一段的长和空

	thinStroke  = 1.2  // 单线历史的线宽
	thinAlpha   = 0.38 // 单线历史的线有多淡
	thinNodeR   = 2.8  // 单线历史的节点半径
	thinGap     = 4.4  // 单线历史的线离节点圆心多远断开
	thinHeadGap = 6.5  // 同上，HEAD
)

// graphWidth 是 lanes 条泳道的图格宽（最多 graphMax 条）。
func graphWidth(lanes int) float32 {
	return graphLeft + float32(min(max(lanes, 1), graphMax))*graphLane + graphRight
}

// graphNodeY 是节点圆心离行顶：一个提交一行（histRowH）的正中，展开成卡片的行也照它。
func graphNodeY() float32 { return histRowH() / 2 }

// graphX 是泳道 lane 的中线离图格左边多远。
func graphX(lane int) float32 {
	return graphLeft + float32(lane)*graphLane + graphLane/2
}

// 泳道的颜色按泳道号循环，都是淡的：强调色（调淡一点，accentLane）打头，再灰绿、灰沙、灰紫、灰青、灰褐、灰蓝；不用红色。
// 和打头那条最像的一个（强调色是森绿时的灰绿）不用，免得头两条泳道分不开。
var (
	lightLanes = [...]style.Color{style.Hex("#7fa393"), style.Hex("#b79a73"), style.Hex("#9286a8"),
		style.Hex("#6f9aa0"), style.Hex("#a08c78"), style.Hex("#4e6e8e")}
	darkLanes = [...]style.Color{style.Hex("#86b09d"), style.Hex("#c9ab82"), style.Hex("#a79cc0"),
		style.Hex("#84b3b9"), style.Hex("#b8a38e"), style.Hex("#8fa9c6")}
)

// accentLane 是泳道 0 的颜色：强调色往次级字色挪一点（浅色）、往正文色挪一点（深色），和别的泳道一样不刺眼。
func accentLane(t *wui.Theme) style.Color {
	if t.Dark {
		return t.Accent.MixOklab(t.Text, 0.25)
	}
	return t.Accent.MixOklab(t.TextMuted, 0.2)
}

// laneSet 是一套泳道颜色：cols[:n]（accentLane 打头，最多 1 + 6 种）。定长数组，算一次不分配。
type laneSet struct {
	cols [1 + len(lightLanes)]style.Color
	n    int
}

// laneColors 是泳道的一套颜色：accentLane 打头，后面是 lightLanes / darkLanes 去掉和它最像的那个（够像才去掉）。
// 每次现算（几次颜色混合和距离，不分配），不记在包级变量里。
func laneColors(t *wui.Theme) laneSet {
	rest := lightLanes[:]
	if t.Dark {
		rest = darkLanes[:]
	}
	first := accentLane(t)
	near, best := -1, float32(60*60) // RGB 距离平方（对应 0–255 距离 60），省去每行开方
	for i, c := range rest {
		dr, dg, db := float32(c.R)-float32(first.R), float32(c.G)-float32(first.G), float32(c.B)-float32(first.B)
		if d := dr*dr + dg*dg + db*db; d < best {
			near, best = i, d
		}
	}
	var ls laneSet
	ls.cols[0], ls.n = first, 1
	for i, c := range rest {
		if i != near {
			ls.cols[ls.n] = c
			ls.n++
		}
	}
	return ls
}

// laneColor 是泳道 lane 的颜色；选中的行（实心的强调色底）上一律 AccentText。
func laneColor(t *wui.Theme, lane int, sel bool) style.Color {
	if sel {
		return t.AccentText
	}
	return laneColors(t).of(t, lane, sel)
}

// of 是这套颜色里泳道 lane 的颜色（同 laneColor；一行里画好几条线时先算一次 laneColors 再挨个取）。
func (ls laneSet) of(t *wui.Theme, lane int, sel bool) style.Color {
	if sel {
		return t.AccentText
	}
	return ls.cols[lane%ls.n]
}

// dirtyColor 是"未提交的改动"的虚线圈和连到 HEAD 的虚线：橙色（实心选中的行上 AccentText）。
func dirtyColor(t *wui.Theme, sel bool) style.Color {
	if sel {
		return t.AccentText
	}
	return t.Warning
}

// histHead 是右栏历史的 HEAD 和它上面未提交的改动数：平时是这个仓库的，看着一个工作树的历史时是那个工作树的
// （改动数没算出来是 -1），看着一个标签时是标签的提交（改动数 -1）。
func histHead(r *app.Repo) (head string, dirty int) {
	if app.HistOf(r).At.Kind != app.RefNone {
		return app.RefHead(r), app.RefDirty(r)
	}
	return r.Extra.Head, r.Status.Count
}

// dirtyLine 是"未提交的改动"连到 HEAD 的那条虚线：走 HEAD 的泳道，一直画到 HEAD 那一行（hi）的节点上。
// HEAD 上面的行（开着"所有分支"时别的分支更新的提交）在这条泳道上得都空着——没节点、没线——才画；
// 没改动、HEAD 没读到、泳道被占了都是 lane = -1。
func dirtyLine(r *app.Repo) dirtyTo {
	h := app.HistOf(r)
	head, n := histHead(r)
	if n <= 0 {
		return dirtyTo{-1, -1}
	}
	hi := h.HeadIndex(head)
	if hi < 0 {
		return dirtyTo{-1, -1}
	}
	lane := h.Graph[hi].Lane
	for _, row := range h.Graph[:hi] {
		if row.Lane == lane {
			return dirtyTo{-1, hi}
		}
		for _, e := range row.Edges {
			if e.From == lane || e.To == lane {
				return dirtyTo{-1, hi}
			}
		}
	}
	return dirtyTo{lane, hi}
}

// dashedLine 在图格里泳道 lane 上从 y0 到 y1 画一段虚线。
func dashedLine(p *wui.Painter, r wui.Rect, lane int, y0, y1 float32, col style.Color) {
	x := r.X + graphX(lane)
	var path wui.Path
	path.MoveTo(x, y0).LineTo(x, y1).Cap(wui.ButtCap).Dash(0, graphDash)
	p.StrokePath(&path, graphStroke, col)
}

// graphLine 画图格里泳道 lane 上从 y0 到 y1 的竖线；thin 是单线历史的细淡线。
func graphLine(p *wui.Painter, r wui.Rect, lane int, y0, y1 float32, col style.Color, thin bool) {
	w := float32(graphStroke)
	if thin {
		w, col = thinStroke, col.Alpha(thinAlpha)
	}
	x := r.X + graphX(lane)
	p.Line(x, y0, x, y1, w, col)
}

// graphBend 是拐弯的线：竖着出来，圆角转平，走到目标泳道，再圆角转竖。跨几条泳道都是同一个弯，不会变成斜线。
func graphBend(p *wui.Path, x0, y0, x1, y1 float32) {
	const k = 0.55 // 四分之一圆的三次曲线控制点
	dx, s := x1-x0, float32(1)
	if dx < 0 {
		dx, s = -dx, -1
	}
	ym := (y0 + y1) / 2
	r := min(graphBendR, dx/2, (y1-y0)/2)
	p.MoveTo(x0, y0).LineTo(x0, ym-r)
	p.CubeTo(x0, ym-r+r*k, x0+s*(r-r*k), ym, x0+s*r, ym)
	p.LineTo(x1-s*r, ym)
	p.CubeTo(x1-s*(r-r*k), ym, x1, ym+r-r*k, x1, ym+r)
	p.LineTo(x1, y1)
}

// nodeGap 是穿过节点的竖线离圆心多远断开。
func nodeGap(mark graphMark, thin bool) float32 {
	switch {
	case mark == markClock:
		return graphRingR + 1
	case thin && mark == markHead:
		return thinHeadGap
	case thin:
		return thinGap
	case mark == markHead:
		return graphRingR
	}
	return graphNodeR
}

// fillCircle 用圆角矩形画实心圆，避免每行构造 wui.Path + 4 段 CubeTo 分配。
func fillCircle(p *wui.Painter, x, y, r float32, col style.Color) {
	p.Fill(wui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, col, r)
}

// strokeCircle 按中线半径 r、线宽 w 画圆环（Painter.Stroke 向矩形内侧描边，外径为 r + w/2）。
func strokeCircle(p *wui.Painter, x, y, r, w float32, col style.Color) {
	out := r + w/2
	p.Border(wui.Rect{X: x - out, Y: y - out, W: 2 * out, H: 2 * out}, col, w, out)
}

// graphNode 画节点：实心点；合并提交空心；HEAD 是一道细圈里一个点。不描底色的边，行悬停、选中时点外面不会有一圈白晕；
// 空心的里面填底色，盖住从圆心出发的弯。
func graphNode(p *wui.Painter, x, y float32, col style.Color, mark graphMark) {
	bg := p.Theme().Background
	switch mark {
	case markHead:
		fillCircle(p, x, y, graphRingR, bg)
		strokeCircle(p, x, y, graphRingR, graphRingW, col)
		fillCircle(p, x, y, graphCoreR, col)
	case markMerge:
		r := float32(graphNodeR - 0.6)
		fillCircle(p, x, y, r, bg)
		strokeCircle(p, x, y, r, graphRingW, col)
	default:
		fillCircle(p, x, y, graphNodeR, col)
	}
}

// thinColor 是单线历史节点的颜色：普通提交淡灰，HEAD 强调色；实心选中的行上一律 AccentText。
func thinColor(t *wui.Theme, head, sel bool) style.Color {
	switch {
	case sel:
		return t.AccentText
	case head:
		return t.Accent
	}
	return t.TextMuted.Alpha(0.6)
}

// thinNode 画单线历史的节点：小灰点，合并提交空心，HEAD 是强调色的细圈。线在 nodeGap 就断开了，不用盖底色。
func thinNode(p *wui.Painter, x, y float32, mark graphMark, sel bool) {
	col := thinColor(p.Theme(), mark == markHead, sel)
	switch mark {
	case markHead:
		strokeCircle(p, x, y, graphRingR, graphRingW, col)
		fillCircle(p, x, y, graphCoreR, col)
	case markMerge:
		strokeCircle(p, x, y, thinNodeR, thinStroke, col)
	default:
		fillCircle(p, x, y, thinNodeR, col)
	}
}

// graphMark 是图格里的节点画成什么样。
type graphMark uint8

const (
	markNone  graphMark = iota
	markDot             // 普通提交
	markMerge           // 合并提交：空心
	markHead            // HEAD：外面一圈
	markDirty           // "未提交的改动"：虚线圈
	markClock           // 一条本地历史：小时钟
)

// graphSpan 是"未提交的改动"的虚线在这一格里画哪一段。
type graphSpan uint8

const (
	spanNone   graphSpan = iota
	spanAll              // 从行顶到行底，穿过去
	spanTop              // 从行顶到节点（HEAD 这一行）
	spanBottom           // 从节点到行底（"未提交的改动"那一行）
)

// laneMask 是几条泳道（第 n 位是泳道 n）。图格最多露出 graphMax 条多一点，再往右的不记。
type laneMask uint16

func (m laneMask) has(lane int) bool { return m&(1<<lane) != 0 }

// add 加上泳道 lane；露不出来的不加。
func (m *laneMask) add(lane int) {
	if lane <= graphMax {
		*m |= 1 << lane
	}
}

// graphCell 是一行的图格里画的东西。零值是空的一格。
type graphCell struct {
	up, down laneMask  // 从行顶下来到节点那么高的竖线，从节点那么高直着到行底的竖线
	bends    string    // 下半截拐弯的线，两个字节一条：从哪条泳道，到哪条泳道；排在它们后面的竖线也在这里，交叉处后面的压着前面的
	mark     graphMark // 节点，在泳道 lane 上
	lane     int
	dash     graphSpan // "未提交的改动"连到 HEAD 的虚线，在泳道 dashLane 上
	dashLane int
	thin     bool // 只有一条线的历史：细而淡
}

// dirtyTo 是 dirtyLine 的结果：虚线走哪条泳道（-1 是不画）、连到第几个提交（HEAD）。
type dirtyTo struct{ lane, head int }

// span 让虚线在这一格里画 sp 那一段；不画、露不出来时不变。
func (d dirtyTo) span(c *graphCell, sp graphSpan) {
	if d.lane >= 0 && d.lane <= graphMax {
		c.dash, c.dashLane = sp, d.lane
	}
}

// markOf 是提交 cm 的节点；head 是 HEAD 的哈希。
func markOf(cm git.Commit, head string) graphMark {
	switch {
	case head != "" && cm.Hash == head:
		return markHead
	case len(cm.Parents) > 1:
		return markMerge
	}
	return markDot
}

// commitCell 是提交行 ci 的图格。这一行在 HEAD 上面或就是 HEAD 时画 dirty 那条虚线（HEAD 这行只画上半截）。
func commitCell(h *app.History, ci int, head string, dirty dirtyTo) graphCell {
	row := h.Graph[ci]
	c := graphCell{mark: markOf(h.Commits[ci], head), lane: row.Lane, thin: h.GraphW <= 1}
	if ci > 0 { // 上一行的每条线落到这一行的泳道，竖着下来
		for _, e := range h.Graph[ci-1].Edges {
			c.up.add(e.To)
		}
	}
	for _, e := range row.Edges {
		switch {
		case e.From == e.To && c.bends == "":
			c.down.add(e.To)
		case min(e.From, e.To) <= graphMax:
			c.bends += string([]byte{byte(min(e.From, 255)), byte(min(e.To, 255))})
		}
	}
	switch {
	case ci < dirty.head:
		dirty.span(&c, spanAll)
	case ci == dirty.head:
		dirty.span(&c, spanTop)
	}
	return c
}

// passCell 是提交 ci 下面的东西（卡片、文件行、下一段的日期段头）的图格：这个提交连到下一个提交的线竖着穿过去
// （还在 HEAD 上面的话，虚线也穿过去）。ci < 0 是第一个提交上面。
func passCell(h *app.History, ci int, dirty dirtyTo) graphCell {
	c := graphCell{thin: h.GraphW <= 1}
	if ci >= 0 {
		for _, e := range h.Graph[ci].Edges {
			c.up.add(e.To)
		}
		c.down = c.up
	}
	if ci < dirty.head {
		dirty.span(&c, spanAll)
	}
	return c
}

// dotCell 是搜索结果、文件历史一行的图格：提交不连续，不画泳道，只在泳道 0 上一个单线历史的节点。
// 和上 / 下一个提交在完整历史里是父子（DotLinks）就从点连到行顶 / 行底。
func dotCell(h *app.History, ci int, head string) graphCell {
	c := graphCell{mark: markOf(h.Commits[ci], head), thin: true}
	up, down := h.DotLinks(ci)
	if up {
		c.up.add(0)
	}
	if down {
		c.down.add(0)
	}
	return c
}

// dotPassCell 是圆点模式下提交 ci 下面的东西的图格：它和下一个连着就一条竖线穿过去。
func dotPassCell(h *app.History, ci int) graphCell {
	c := graphCell{thin: true}
	if ci >= 0 {
		if _, down := h.DotLinks(ci); down {
			c.up.add(0)
			c.down.add(0)
		}
	}
	return c
}

// clockCell 是圆点模式下一条本地历史的图格：小时钟代替圆点；pass 时上下各一截竖线接到挨着的提交。
func clockCell(pass bool) graphCell {
	c := graphCell{mark: markClock, thin: true}
	if pass {
		c.up.add(0)
		c.down.add(0)
	}
	return c
}

// uncommittedCell 是"未提交的改动"那一行的图格：有改动、HEAD 读到了，就在 HEAD 的泳道上画一个虚线空心节点，
// dirtyLine 连得上再一条虚线到行底（下面的行接着画到 HEAD）。没改动只占宽度、和下面的提交对齐。
func uncommittedCell(r *app.Repo, dirty dirtyTo) graphCell {
	var c graphCell
	h := app.HistOf(r)
	if head, n := histHead(r); n > 0 {
		if i := h.HeadIndex(head); i >= 0 {
			c.mark, c.lane = markDirty, h.Graph[i].Lane
		}
	}
	dirty.span(&c, spanBottom)
	return c
}

// graphBox 是一行撑满行高的图格，宽 w；on 见 listLook.on。
func graphBox(w func() float32, cell *wui.Memo[graphCell], on func() bool) {
	type drawn struct {
		graphCell
		on bool
	}
	now := wui.NewMemo(func() drawn { return drawn{cell.Get(), on != nil && on()} })
	box := wui.Box().Style(style.Width(w), style.NoShrink(true)).Draw(func(p *wui.Painter, r wui.Rect) {
		v := now.Peek()
		p.Clip(r, 0, func() { v.draw(p, r, v.on) })
	})
	wui.Watch(now.Get, func(_, _ drawn) { box.Repaint() })
}

// draw 在 r 里画这一格；on 为真时在实心的强调色底上，颜色换成反白。
func (c graphCell) draw(p *wui.Painter, r wui.Rect, on bool) {
	t := p.Theme()
	ls := laneColors(t)
	ny, bottom := r.Y+graphNodeY(), r.Y+r.H
	gap := nodeGap(c.mark, c.thin)
	for lane := range graphMax + 1 {
		up, down, col := c.up.has(lane), c.down.has(lane), ls.of(t, lane, on)
		off := float32(0) // 落到节点的线到节点边上为止
		if c.mark != markNone && lane == c.lane {
			off = gap
		} else if up && down {
			graphLine(p, r, lane, r.Y, bottom, col, c.thin)
			continue
		}
		if up {
			graphLine(p, r, lane, r.Y, ny-off, col, c.thin)
		}
		if down {
			graphLine(p, r, lane, ny+off, bottom, col, c.thin)
		}
	}
	switch c.dash {
	case spanAll:
		dashedLine(p, r, c.dashLane, r.Y, bottom, dirtyColor(t, on))
	case spanTop:
		dashedLine(p, r, c.dashLane, r.Y, ny-gap, dirtyColor(t, on))
	}
	// 拐弯的从节点圆心（或这条泳道的中线）出发、到下一行那条泳道的行底；线算靠右那条泳道的（汇入主线的分支、合并进来的分支）
	for i := 0; i+1 < len(c.bends); i += 2 {
		from, to := int(c.bends[i]), int(c.bends[i+1])
		col := ls.of(t, max(from, to), on)
		if from == to {
			y := ny
			if from == c.lane {
				y += gap
			}
			graphLine(p, r, from, y, bottom, col, c.thin)
			continue
		}
		var path wui.Path
		graphBend(&path, r.X+graphX(from), ny, r.X+graphX(to), bottom)
		if max(from, to) < graphMax {
			p.StrokePath(&path, graphStroke, col)
			continue
		}
		// 伸出图格的线往外渐隐（极少：同时开着超过 graphMax 条泳道）
		angle := float32(90)
		if to < from {
			angle = 270
		}
		p.StrokePathGradient(&path, graphStroke, wui.LinearGradient{From: col, To: col.Alpha(0), Angle: angle})
	}
	if c.lane > graphMax {
		return
	}
	switch x := r.X + graphX(c.lane); {
	case c.mark == markNone:
	case c.mark == markDirty:
		var path wui.Path
		path.Circle(x, ny, graphNodeR-graphStroke/2)
		if c.dash == spanBottom {
			path.MoveTo(x, ny+graphNodeR).LineTo(x, bottom)
		}
		path.Cap(wui.ButtCap).Dash(0, graphDash)
		p.StrokePath(&path, graphStroke, dirtyColor(t, on))
	case c.mark == markClock:
		clockNode(p, x, ny, thinColor(t, false, on))
	case c.thin:
		thinNode(p, x, ny, c.mark, on)
	default:
		graphNode(p, x, ny, ls.of(t, c.lane, on), c.mark)
	}
}

// clockNode 是一条本地历史的节点：圈和两根针。
func clockNode(p *wui.Painter, x, y float32, col style.Color) {
	const rad = graphRingR - thinStroke/2
	var ring wui.Path
	ring.Circle(x, y, rad)
	p.StrokePath(&ring, thinStroke, col)
	p.Line(x, y, x, y-rad*0.6, thinStroke, col)
	p.Line(x, y, x+rad*0.5, y+rad*0.3, thinStroke, col)
}
