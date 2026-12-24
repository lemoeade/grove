package ged

// 预看一行：命令面板里敲行号、挑符号时，视图滚过去、那一行垫一层底色，光标、选择、折着的段都不动。PeekEnd 收掉：
// 不去了就滚回预看以前的地方，要去就留在这儿等着放光标（SetSelection、GoToLine 看得见的不再滚）。

type peek struct {
	on    bool
	side  int
	line  int     // 标着的那行；折在里面的是露着的那个头
	want  bool    // 下一帧滚到让它露出来
	cover float32 // 视图顶上多高被面板盖着
	from  float32 // 预看以前滚到哪
}

// peekRoom 是面板底下至少要露出几行，才让开它；窗口矮得露不出这么多就当没有面板。
const peekRoom = 5

// Peek 预看第 line 行（新的一边，从 0 起，夹到范围里；新的一边是空的时按旧的一边）；cover 是视图顶上多高被别的盖着。
func (vp *Viewport) Peek(line int, cover float32) {
	d := vp.d
	side := 1
	if len(d.lines[1]) == 0 {
		side = 0
	}
	line = max(min(line, len(d.lines[side])-1), 0)
	if d.plain {
		if head, hidden := d.fold.hiddenBy(line); hidden {
			line = head
		}
	}
	from := d.ScrollY
	if vp.peek.on {
		from = vp.peek.from
	}
	vp.glide = glide{}
	vp.peek = peek{on: true, side: side, line: line, want: true, cover: cover, from: from}
}

// PeekEnd 收掉预看；back 是滚回预看以前的地方。
func (vp *Viewport) PeekEnd(back bool) {
	if vp.peek.on && back {
		vp.d.ScrollY = vp.peek.from
	}
	vp.peek = peek{}
}

// showPeek 让预看的那行露出来：已经看得见的不滚；要滚的放在没被盖着的那一截的上三分之一，后面的内容多露几行。
func (vp *Viewport) showPeek(g geom, s *Style) {
	d := vp.d
	if !vp.peek.want || g.lh <= 0 || g.h <= 0 || d.nrows() == 0 {
		return
	}
	vp.peek.want = false
	i := min(d.diffSearch(vp.peek.side, vp.peek.line), d.nrows()-1)
	if d.plain {
		i = d.plainRow(vp.peek.line)
	}
	if i < 0 {
		return
	}
	cover := vp.peek.cover
	if g.h-cover < peekRoom*g.lh {
		cover = 0
	}
	y := float32(d.wrap.top(i)) * g.lh
	stuck := float32(len(d.sticky.want(vp.peek.side, g, s))) * g.lh
	if y >= d.ScrollY+max(cover, stuck) && y+g.lh <= d.ScrollY+g.h {
		return
	}
	g.content = float32(d.wrap.top(d.nrows())) * g.lh
	d.ScrollY = max(0, y-cover-(g.h-cover)/3)
	vp.clamp(g)
}

// peeked 是这一格是预看着的那行。
func (c *cell) peeked() bool {
	pk := &c.d.vp.peek
	return pk.on && c.line == pk.line && c.side == pk.side
}
