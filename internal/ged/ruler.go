package ged

import (
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 概览标尺：滚动条那一条里，整个文件哪里有东西。Diff 画改动，旧的一边（删）占左半、新的一边（加）占右半；单栏编辑器
// 分三道，从左到右是跟 HEAD 不一样的行（Style.Changes）、查找条或侧栏的搜索（Style.Found）找到的、诊断（Style.Squiggles）。

// rulerRun 是概览标尺上一段连着的记号（y0 到 y1）。
type rulerRun struct{ y0, y1 float32 }

// rulerScale 把行换成概览标尺上的位置：第 i 行（rows 里的）在 y0 + top(i)·k，一行至少 least 高。
type rulerScale struct {
	d            *Diff
	y0, k, least float32
}

// add 把第 from 到第 to 行（不含）接到 runs 后面，挨着、叠着的并成一段：几万处也只剩几段。行按从小到大给。
func (sc rulerScale) add(runs []rulerRun, from, to int) []rulerRun {
	if from >= to {
		return runs
	}
	at := func(i int) float32 { return sc.y0 + float32(sc.d.wrap.top(i))*sc.k }
	r := rulerRun{at(from), max(at(to), at(to-1)+sc.least)}
	if n := len(runs); n > 0 && r.y0 <= runs[n-1].y1+0.5 {
		runs[n-1].y1 = max(runs[n-1].y1, r.y1)
		return runs
	}
	return append(runs, r)
}

// rulerRuns 是 Diff 的记号，旧的一边、新的一边各一串。一处改动里的行是连着的，按处算（不一行行看）。
func rulerRuns(d *Diff, y0, scale, least float32) (runs [2][]rulerRun) {
	sc := rulerScale{d, y0, scale, least}
	for k, h := range d.nav.list {
		row, del, ins := d.nav.row[k], h.OldEnd-h.OldStart, h.NewEnd-h.NewStart
		runs[0] = sc.add(runs[0], row, row+del)
		if d.unified { // 统一视图里加的列在删的后面
			row += del
		}
		runs[1] = sc.add(runs[1], row, row+ins)
	}
	return runs
}

// rulerLane 是单栏编辑器的一道：一种颜色一串，先来的颜色先画，后来的盖住它。
type rulerLane []rulerMarks

type rulerMarks struct {
	col  style.Color
	runs []rulerRun
}

// add 标上第 from 到第 to 行（不含，至少一行）；一种颜色的行按从小到大给。藏在折叠里的行算在露着的那一行上。
func (l *rulerLane) add(sc rulerScale, col style.Color, from, to int) {
	k := slices.IndexFunc(*l, func(m rulerMarks) bool { return m.col == col })
	if k < 0 {
		k = len(*l)
		*l = append(*l, rulerMarks{col: col})
	}
	row := func(line int) int {
		i, ok := sc.d.plainSearch(line)
		if !ok {
			i--
		}
		return min(max(i, 0), sc.d.nrows()-1)
	}
	m := &(*l)[k]
	m.runs = sc.add(m.runs, row(from), row(max(to-1, from))+1)
}

// plainRuler 是单栏编辑器的三道：改动、查找到的、诊断。
func (d *Diff) plainRuler(sc rulerScale, s *Style) (lanes [3]rulerLane) {
	for _, c := range s.Changes {
		lanes[0].add(sc, changeColor(s.Code, c.Kind), c.Start, c.End)
	}
	hit := s.Code.CurrentMatch // 正文里是淡底，窄窄一道上要看得见
	hit.A = 0xb0
	last := -1
	for _, i := range d.search.at[1] {
		if l := d.search.matches[i].line; l != last { // 一行里的几处只算一次
			lanes[1].add(sc, hit, l, l+1)
			last = l
		}
	}
	if len(d.search.at[1]) == 0 {
		for _, f := range d.found() {
			if f.AL != last {
				lanes[1].add(sc, hit, f.AL, f.BL+1)
				last = f.AL
			}
		}
	}
	for _, q := range s.Squiggles { // 一条诊断只标它开头那一行
		lanes[2].add(sc, q.Color, q.AL, q.AL+1)
	}
	return lanes
}

func (d *Diff) paintRuler(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	sb := d.vp.bar(g)
	if !sb.Scrolls() {
		return
	}
	rr := wui.Rect{X: r.X + g.ruler.X, Y: r.Y, W: rulerW, H: r.H}
	p.Fill(rr, s.Ruler, 0)
	k := g.lh * r.H / (g.content + d.tail(g))
	sc := rulerScale{d, r.Y, k, max(2, k)}
	fill := func(x, w float32, col style.Color, runs []rulerRun) {
		for _, ru := range runs {
			p.Fill(wui.Rect{X: rr.X + x, Y: ru.y0, W: w, H: ru.y1 - ru.y0}, col, 0)
		}
	}
	if d.plain {
		for i, lane := range d.plainRuler(sc, s) {
			for _, m := range lane {
				fill(1+4*float32(i), 4, m.col, m.runs)
			}
		}
	} else {
		runs := rulerRuns(d, sc.y0, sc.k, sc.least)
		fill(2, rulerW/2-2, s.DeletedMark, runs[0])
		fill(rulerW/2, rulerW/2-2, s.AddedMark, runs[1])
	}
	sb.Box = rr
	p.Scrollbar(sb, wui.ScrollbarState{Dragging: d.vp.drag, Hovered: d.onBar && d.vp.hover == 0})
}
