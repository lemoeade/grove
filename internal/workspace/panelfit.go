package workspace

// 面板（侧栏、底栏、放在右边的终端、右栏）的大小范围，和按窗口收面板（Fit）。

// 面板拖条的范围：窗口很大时最多这么大，再小不下去；state.json 里超出的换回默认（Clamp）
const (
	SidebarMinW, SidebarMaxW = 160, 800
	BottomMinH, BottomMaxH   = 80, 1200
	TermMinW, TermMaxW       = 240, 1200
	RightMinW, RightMaxW     = 200, 900
)

// PanelRoom 是各个拖条最多能拖到多大（Fit 算的；面板没开的是它自己的最大值）。
type PanelRoom struct{ Side, Bottom, Term, Right float32 }

// Fit 按窗口里能给面板的地方收开着的面板：row 是一排（侧栏、右边的终端、右栏）加起来最多多宽，col 是底栏最多多高；
// termRight 是终端放在右边（底栏整个在主区右边，和侧栏、右栏排成一排）。收的是记着的大小本身，
// 所以窗口缩小之后再放大，面板不会自己变回去。大小是 0（还没换成默认的）的面板按它的最小值算。
func (st *Panels) Fit(row, col float32, termRight bool) PanelRoom {
	room := PanelRoom{Side: SidebarMaxW, Bottom: BottomMaxH, Term: TermMaxW, Right: RightMaxW}
	var spans []panelSpan
	var at []*float32
	add := func(on bool, v *float32, lo, hi float32, out *float32) {
		if on {
			spans = append(spans, panelSpan{v, lo, hi})
			at = append(at, out)
		}
	}
	add(st.Sidebar, &st.SidebarW, SidebarMinW, SidebarMaxW, &room.Side)
	add(st.BottomBar && termRight, &st.TermW, TermMinW, TermMaxW, &room.Term)
	add(st.RightBar, &st.RightW, RightMinW, RightMaxW, &room.Right)
	for i, hi := range fitSpans(row, spans) {
		*at[i] = hi
	}
	if st.BottomBar && !termRight {
		room.Bottom = fitSpans(col, []panelSpan{{&st.BottomH, BottomMinH, BottomMaxH}})[0]
	}
	return room
}

// panelSpan 是一排里的一个面板：v 是它记着的大小，lo / hi 是拖条的范围。
type panelSpan struct {
	v      *float32
	lo, hi float32
}

// fitSpans 让 spans 加起来不超过 room：超了的话每个按它比 lo 大出的那部分等比例收，都收到 lo 了还超就整个按比例收，
// 返回每个拖条现在最多能拖到多大（room 减去别的面板，不超过 hi、不小于 lo）。
func fitSpans(room float32, spans []panelSpan) []float32 {
	var sum, slack float32
	for _, s := range spans {
		*s.v = min(max(*s.v, s.lo), s.hi)
		sum += *s.v
		slack += *s.v - s.lo
	}
	if over := sum - room; over > 0 && slack > 0 {
		k := min(1, over/slack)
		sum = 0
		for _, s := range spans {
			*s.v -= (*s.v - s.lo) * k
			sum += *s.v
		}
	}
	// 都收到 lo 了还放不下（窗口最小、界面放大到 250% 以上时侧栏 + 右栏的最小值就比一排宽）：再按比例收到 lo 以下，
	// 不然编辑区被挤没、右栏伸出窗口外。这时拖条不能再往大拖（上限就是现在的大小）。
	if sum > room && sum > 0 {
		k := max(room, 0) / sum
		his := make([]float32, len(spans))
		for i, s := range spans {
			*s.v *= k
			his[i] = *s.v
		}
		return his
	}
	his := make([]float32, len(spans))
	for i, s := range spans {
		his[i] = min(s.hi, max(s.lo, room-(sum-*s.v)))
	}
	return his
}
