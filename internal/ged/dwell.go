package ged

import (
	"strings"
	"time"

	wui "github.com/egoist/mygo/ui"
)

// dwell 是指针在字上停稳（单栏编辑器报 Style.Hover 用）：停在哪个字上、停到的时候、报过没有。
type dwell struct {
	d     *Diff
	at    pos       // 指针停在哪个字上（on 时）
	on    bool      // 指针在字上
	note  bool      // 停的是 at 那一行行尾的淡字（Style.Notes）
	since time.Time // 指针停到 at 的时候
	sent  bool      // 这次停稳已经报过 Style.Hover 了
}

// track 记指针停在哪个字上（Style.Hover）：换了字重新计时，出了正文（行号、过了行尾、概览条）算走了。
// 直接复用调用方传入的 g 与已缓存的 l.w 判断是否越过行尾，不再经过 CharBox → geomNow → Font.Metrics。
func (dw *dwell) track(x, y float32, i int, inBar bool, g geom, s *Style) {
	d := dw.d
	on := d.plain && !inBar && i >= 0 && x >= g.paneX[1]+g.textX && !d.selecting && len(d.lines[1]) > 0
	var p pos
	note := false
	if on {
		p = d.posAt(x, y, 1, g, s)
		if p.line < 0 || p.line >= len(d.lines[1]) {
			on = false
		} else if note = dw.onNote(x, y, p.line, g, s); note {
			p.off = 0 // 在淡字上挪来挪去不重新计时
		} else if !d.wrap.on {
			l := d.cache.line(1, p.line, s)
			endX := g.paneX[1] + g.textX - d.scrollX[1] + l.w
			if x > endX+g.cw/2 {
				on = false // 过了行尾
			}
		}
	}
	if !on {
		dw.end(s)
		return
	}
	if note != dw.note {
		dw.end(s) // 字和淡字之间挪：原来的提示先收
	}
	if !dw.on || p != dw.at {
		dw.on, dw.at, dw.note, dw.since = true, p, note, time.Time{}
		dw.sent = false
	}
}

// onNote 是 (x, y) 在第 line 行行尾的淡字上（Style.NoteHover 接着才算；淡字开头的空格不算）。
func (dw *dwell) onNote(x, y float32, line int, g geom, s *Style) bool {
	if s.NoteHover == nil {
		return false
	}
	d := dw.d
	for _, n := range s.Notes {
		if n.Line != line || n.Text == "" {
			continue
		}
		b, ok := d.CharBox(line, int(d.cache.line(1, line, s).srcLen))
		if !ok || y < b.Y || y >= b.Y+b.H {
			return false
		}
		pad := float32(len(n.Text)-len(strings.TrimLeft(n.Text, " "))) * g.cw
		return x >= b.X+pad && x < b.X+glyphsW(d.cache.shapeCached(n.Text, s.Font))
	}
	return false
}

// end 是指针走了、按了键：停稳过的报一声 Hover(-1, 0)。
func (dw *dwell) end(s *Style) {
	if !dw.on {
		return
	}
	dw.on = false
	if dw.sent && s.Hover != nil {
		dw.sent = false
		s.Hover(-1, 0)
	}
}

// tick 每帧看指针停够了没有（够了报 Style.Hover，不够排一帧到点再看）。
func (dw *dwell) tick(c *wui.Context, hovered bool, s *Style) {
	if s.Hover == nil && s.NoteHover == nil {
		return
	}
	if !hovered {
		dw.end(s)
		return
	}
	if !dw.on || dw.sent {
		return
	}
	now := c.Now()
	if dw.since.IsZero() {
		dw.since = now
	}
	if wait := HoverDelay - now.Sub(dw.since); wait > 0 {
		c.After(wait)
		return
	}
	dw.sent = true
	switch {
	case dw.note && s.NoteHover != nil:
		s.NoteHover(dw.at.line)
	case !dw.note && s.Hover != nil:
		s.Hover(dw.at.line, dw.at.off)
	}
}
