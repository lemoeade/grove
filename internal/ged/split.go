package ged

// splitter 是并排时中间那道线：左边占多宽，按着拖没有，指针在不在线上。
type splitter struct {
	d     *Diff
	at    float32 // 左边占多宽（0 到 1，0 是一半）：拖中间那道线改，双击还原
	drag  bool    // 正按着拖中间那道线
	hover bool    // 指针在中间那道线上
}

// splitMin 是拖中间那道线时一边至少占多宽（比例）。
const splitMin = 0.15

// near 是 (x, y) 在并排时中间那道线上（左右各 3 pt 的热区）。折叠条横跨两边、上面不画这道线，字还正好在中间：那里归折叠条。
func (sp *splitter) near(x, y float32, g geom) bool {
	d := sp.d
	if d.unified || x < g.paneW[0]-3 || x > g.paneW[0]+4 {
		return false
	}
	i := d.vp.rowAt(y, g)
	return i < 0 || d.row(i).Kind != Fold
}

// input 管中间那道线：按住拖改两边的宽，双击还原成一半；指针在线上时记 hover（换成左右拖的指针）。
func (sp *splitter) input(ev InputEvent, g geom, inBar bool) (took, handled bool) {
	d := sp.d
	switch ev.Kind {
	case InputPointerDown:
		if ev.Button != 0 || inBar || d.vp.drag || !sp.near(ev.X, ev.Y, g) {
			return false, false
		}
		if ev.Clicks == 2 {
			sp.at, sp.drag = 0, false
		} else {
			sp.drag = true
		}
		return true, true
	case InputPointerMove:
		if sp.drag {
			if g.w > 1 {
				sp.at = min(max(ev.X/(g.w-1), splitMin), 1-splitMin)
			}
			return true, true
		}
		on := !inBar && !d.vp.drag && !d.selecting && !d.picking && sp.near(ev.X, ev.Y, g)
		if on != sp.hover {
			sp.hover = on
			return true, on
		}
		if on {
			return false, true
		}
	case InputPointerUp:
		if sp.drag {
			sp.drag = false
			return true, true
		}
	}
	return false, false
}
