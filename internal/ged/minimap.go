package ged

import (
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 小地图：单栏编辑器右边、概览条左边的一条缩略图（照 VS Code 的 minimap）。每行 mmLH 高，每个字 mmCW 宽，
// 按词的颜色画成细条（空白不画）；整个文件比小地图高时它跟着编辑器按比例滚（编辑器滚到底它也到底）。
// 当前一屏的那块（滑块）一直淡淡地画着，指针在上面时深一档；按在滑块上拖着滚，按在别处先把滑块挪到指针下、接着拖。
const (
	minimapW    = 100  // 多宽（VS Code 默认一行最多画 120 个字，常见的宽差不多这么多）
	minimapMinW = 480  // 编辑器比这窄就不画
	mmLH        = 2    // 一行多高
	mmCW        = 1    // 一个字多宽（VS Code 的 minimap.scale 1）
	mmPad       = 2    // 左边空多少
	mmCacheCap  = 4096 // 小地图缓存条目上限（超出按视口距离淘汰远离 ±600 行的条目）
)

// minimap 是小地图：指针在不在上面、拖着滑块没有，和每行细条的缓存。
type minimap struct {
	d        *Diff
	on, drag bool
	off      float32 // 拖的时候指针离滑块顶多远
	lines    map[int]mmLine
}

// dropFrom 扔掉第 first 行及之后的小地图缓存，避免编辑或缩行后继续钉住旧行字符串。
func (mm *minimap) dropFrom(first int) {
	if len(mm.lines) == 0 {
		return
	}
	if first <= 0 {
		mm.lines = nil
		return
	}
	for k := range mm.lines {
		if k >= first {
			delete(mm.lines, k)
		}
	}
}

// applyEdit 在增量分词收敛后精确作废脏行并平移下方小地图缓存键：
// delta == 0 时只删 [at, dirtyEnd)（单行编辑 O(1) 不遍历 map）；
// delta != 0 时删 [at, dirtyEnd-delta) 并把 >= dirtyEnd-delta 的键平移 delta。
func (mm *minimap) applyEdit(at, del, add, dirtyEnd int) {
	if len(mm.lines) == 0 {
		return
	}
	delta := add - del
	if delta == 0 {
		if dirtyEnd-at <= 64 {
			for line := at; line < dirtyEnd; line++ {
				delete(mm.lines, line)
			}
			return
		}
		for k := range mm.lines {
			if k >= at && k < dirtyEnd {
				delete(mm.lines, k)
			}
		}
		return
	}
	oldCleanStart := dirtyEnd - delta
	type moved struct {
		k int
		v mmLine
	}
	var shift []moved
	for k, v := range mm.lines {
		if k >= at && k < oldCleanStart {
			delete(mm.lines, k)
		} else if k >= oldCleanStart {
			delete(mm.lines, k)
			shift = append(shift, moved{k + delta, v})
		}
	}
	for _, m := range shift {
		mm.lines[m.k] = m.v
	}
}

type mmLine struct {
	src   string
	state uint64
	runs  []mmRun
}

type mmRun struct {
	c0, c1 float32 // 从第几格到第几格（Tab 展开后）
	col    style.Color
}

// scroll 是小地图自己滚了多少；连同末尾可多滚出来的 tail 一起算，滚到文件末尾时滑块正好贴住小地图底边。
func (mm *minimap) scroll(g geom) float32 {
	d := mm.d
	total := (g.content + d.tail(g)) * mmLH / g.lh
	most := g.content - g.h + d.tail(g)
	if total <= g.h || most <= 0 {
		return 0
	}
	return min(max(d.ScrollY/most, 0), 1) * (total - g.h)
}

// k 是滑块顶跟着编辑器滚多快：滑块顶 = ScrollY × mmK。
func (mm *minimap) k(g geom) float32 {
	d := mm.d
	r := mmLH / g.lh
	total := (g.content + d.tail(g)) * r
	most := g.content - g.h + d.tail(g)
	if total <= g.h || most <= 0 {
		return r
	}
	return r - (total-g.h)/most
}

func (mm *minimap) slider(g geom) (top, h float32) {
	d := mm.d
	r := mmLH / g.lh
	h = min(g.h*r, g.h)
	top = d.ScrollY*r - mm.scroll(g)
	top = min(max(top, 0), max(0, g.h-h))
	return top, h
}

// runs 是第 line 行在小地图上的细条；按行的字和行首的分词状态缓存（超限按视口距离部分淘汰，留住 ±600 行）。
func (mm *minimap) runs(line int, s *Style) []mmRun {
	d := mm.d
	src := clean(d.lines[1][line])
	st, _, ready := d.stateNow(1, line)
	tk := ready && d.lang != nil && d.lang.Tokenizer != nil
	if c, ok := mm.lines[line]; ok && ready && c.src == src && c.state == st {
		return c.runs
	}
	if mm.lines == nil {
		mm.lines = make(map[int]mmLine, 256)
	} else if len(mm.lines) > mmCacheCap {
		for ek := range mm.lines {
			if ek < line-600 || ek > line+600 {
				delete(mm.lines, ek)
				if len(mm.lines) <= mmCacheCap/2 {
					break
				}
			}
		}
		if len(mm.lines) > mmCacheCap/2 {
			for ek := range mm.lines {
				if ek < line-200 || ek > line+200 {
					delete(mm.lines, ek)
					if len(mm.lines) <= mmCacheCap/2 {
						break
					}
				}
			}
		}
	}
	ct := s.Code
	var runs []mmRun
	if len(src) > 0 {
		var ts []editor.Token
		if tk {
			ts, _ = d.lang.Tokenizer.Tokenize(src, st, d.toks[:0])
			d.toks = ts
		}
		tab := s.tabSize()
		maxCols := int(float32(minimapW-mmPad) / mmCW)
		col, ti := 0, 0
		defaultCol := ct.Text.Alpha(0.75)
		curTokIdx := -1
		curTokCol := defaultCol
		for i := 0; i < len(src) && col < maxCols; {
			ch := src[i]
			w := 1
			if ch >= 0x80 {
				_, w = utf8.DecodeRuneInString(src[i:])
			}
			switch ch {
			case '\t':
				col += tab - col%tab
			case ' ':
				col++
			default:
				for ti < len(ts) && ts[ti].End <= i {
					ti++
				}
				c := defaultCol
				if ti < len(ts) {
					if ti != curTokIdx {
						curTokIdx = ti
						curTokCol = ct.TokenColor(ts[ti].Kind).Alpha(0.75)
					}
					c = curTokCol
				}
				if n := len(runs); n > 0 && runs[n-1].c1 == float32(col) && runs[n-1].col == c {
					runs[n-1].c1++
				} else {
					runs = append(runs, mmRun{float32(col), float32(col + 1), c})
				}
				col++
			}
			i += w
		}
	}
	if ready {
		mm.lines[line] = mmLine{src, st, runs}
	}
	return runs
}

func (mm *minimap) paint(p *wui.Painter, r wui.Rect, g geom, s *Style) {
	d := mm.d
	if g.mm.W == 0 || g.lh <= 0 {
		return
	}
	box := wui.Rect{X: r.X + g.mm.X, Y: r.Y, W: g.mm.W, H: r.H}
	p.Fill(box, s.Code.Background, 0)
	scroll := mm.scroll(g)
	right := box.X + box.W
	first := d.wrap.rowIndex(max(0, int(scroll/mmLH)))
	curTop := d.wrap.top(first)
	wrapOn := d.wrap.on
	nrows := d.nrows()
	for i := first; i < nrows; i++ {
		y := box.Y + float32(curTop)*mmLH - scroll
		if y >= box.Y+box.H {
			break
		}
		if wrapOn {
			curTop += int(d.wrap.tops.n[i])
		} else {
			curTop++
		}
		row := d.row(i)
		if row.Kind == Fold || row.New < 0 || row.New >= len(d.lines[1]) {
			continue
		}
		for _, ru := range mm.runs(row.New, s) {
			x := box.X + mmPad + ru.c0*mmCW
			if x >= right {
				break
			}
			p.Fill(wui.Rect{X: x, Y: y, W: min((ru.c1-ru.c0)*mmCW, right-x), H: mmLH - 0.5}, ru.col, 0)
		}
	}
	// 滑块一直画（照 VS Code 的 minimap.showSlider: always），不然看不出这一屏在文件的哪儿；指针在上面深一档，拖着再深一档
	top, h := mm.slider(g)
	a := float32(0.12)
	switch {
	case mm.drag:
		a = 0.3
	case mm.on:
		a = 0.2
	}
	p.Fill(wui.Rect{X: box.X, Y: box.Y + top, W: box.W, H: h}, style.RGBA(121, 121, 121, a), 0)
}

// input 管小地图上的按、拖、悬停；滚轮照常滚编辑器（不在这接）。
func (mm *minimap) input(ev InputEvent, g geom) (took, handled bool) {
	d := mm.d
	if g.mm.W == 0 {
		mm.on, mm.drag = false, false
		return false, false
	}
	in := ev.X >= g.mm.X && ev.X < g.mm.X+g.mm.W && ev.Y >= 0 && ev.Y < g.h
	switch ev.Kind {
	case InputPointerDown:
		if !in {
			return false, false
		}
		if ev.Button != 0 {
			return true, true // 右键在小地图上不开编辑器的菜单
		}
		top, h := mm.slider(g)
		if ev.Y < top || ev.Y >= top+h { // 按在滑块外：滑块的中间挪到指针下（小地图自己也跟着滚，所以按滑块算）
			if k := mm.k(g); k > 0 {
				d.ScrollY = (ev.Y - h/2) / k
			}
			d.vp.clamp(g)
			top, _ = mm.slider(g)
		}
		mm.off = ev.Y - top
		mm.drag, mm.on = true, true
		return true, true
	case InputPointerMove:
		if mm.drag {
			if k := mm.k(g); k > 0 {
				d.ScrollY = (ev.Y - mm.off) / k
			}
			d.vp.clamp(g)
			return true, true
		}
		if in {
			changed := !mm.on || d.hover != -1 || d.fold.hover
			mm.on, d.hover, d.fold.hover = true, -1, false
			return changed, true
		}
		mm.on = false
	case InputPointerUp:
		if mm.drag {
			mm.drag = false
			return true, true
		}
	}
	return false, false
}

// Minimap 是小地图在本地坐标里的位置（没有时 W 为 0）。给测试用。
func (d *Diff) Minimap() wui.Rect {
	if !d.hasStyle() || d.w <= 0 {
		return wui.Rect{}
	}
	return d.geomNow(&d.style).mm
}
