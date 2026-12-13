package ui

import (
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
)

// maxSticky 是吸顶栈最多几层：仓库 + 两级目录，再深只留最近的两级。
const maxSticky = 3

// stickyPins 是列表顶上叠着的吸顶栈：最上面那行看得见的行的祖先（仓库行、展开的目录行，合并行算一层），
// 滚过去了的从上往下叠着，每层一行高；点一层滚到那一行，右键是它的菜单，箭头收起它。一个仓库 / 目录的最后一行上来时把它那层
// 顶出去。筛选时不钉；不在键盘的走法里（键盘走列表里真的行），光标刚走到的那行被哪层盖住时那层和下面的都不画（yields）。
//
// 它是叠在列表上的一个 Placer：列表每次摆行（滚动、行变了）都让它跟着再摆一次（List.Keep），和行在同一帧里，滚多快都不脱节。
// 层的位置只从列表刚摆好的行算。
type stickyPins struct {
	t      *fileTree
	box    wui.Element   // 整个盖着列表，自己不接指针
	slots  []*stickySlot // 第 k 层画在第 k 格里，外层的在上面；过渡时多一层
	layers []stickyLayer // 现在画着的
	yield  stickyYield
}

// stickySlot 是吸顶栈里的一格：what 变了重做里面的，搬家只是重摆。
type stickySlot struct {
	el     wui.Element
	what   *wui.Signal[app.FileKey]
	index  *wui.Signal[int] // 那一行的行号
	shadow *wui.Signal[bool]
}

// stickyYield 记着给光标那行让位让到哪了。
type stickyYield struct {
	sel      app.FileKey
	landed   bool    // 那行落进列表了
	y        float32 // 落下时在列表里的 y
	scrolled bool    // 之后滚开了：不再让
}

// stickyLayer 是吸顶栈的一层：第 i 行（仓库行或展开的目录行），画在列表顶往下 y 处，高 h。
type stickyLayer struct {
	i    int
	y, h float32
}

// stickyStack 在列表上面叠吸顶栈。
func (t *fileTree) stickyStack() *stickyPins {
	p := &stickyPins{t: t}
	p.box = wui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).PassThrough(true).Placer(p)
	p.slots = make([]*stickySlot, maxSticky+1)
	p.box.Children(func() {
		for k := len(p.slots) - 1; k >= 0; k-- { // 深的先画：被顶出去的那层滑到上一层底下
			p.slots[k] = p.slot(k)
		}
	})
	t.list.Keep(func() []int {
		p.box.Relayout()
		return nil
	})
	again := func() { p.box.Relayout() }
	wui.Watch(t.sel.Get, func(_, _ app.FileKey) { again() })
	wui.Watch(t.what.Get, func(_, _ treeWhat) { again() })
	return p
}

// slot 建第 k 格。
func (p *stickyPins) slot(k int) *stickySlot {
	s := &stickySlot{what: wui.NewSignal(app.FileKey{}), index: wui.NewSignal(-1), shadow: wui.NewSignal(false)}
	t, th := p.t, theme()
	bg := cardBg(th)
	if vscode() { // VS Code 的侧栏是平的 #F8F8F8，吸顶栈和它一色，只靠底下的阴影分开
		bg = vsSide(th)
	}
	s.el = wui.Box().Style(style.Padding(0, sidePadX(), 0, sidePadX()), style.Background(bg), style.Dynamic(func() style.Attr {
		if !s.shadow.Get() {
			return style.Attr{}
		}
		// 和编辑器的粘性滚动一样是柔和的阴影、不画硬边线：被顶住一半的那行读起来是从栈底下滚过去的。
		// 往上、往两边的那点被上面的层和列表的 Clip 盖住
		return stickyShadow(th)
	}))
	s.el.Children(func() {
		wui.DynamicOn(s.what.Get, func(key app.FileKey) {
			if key == (app.FileKey{}) {
				return
			}
			vm := t.rowVM(key, s.index.Get)
			wui.DynamicOn(vm.Get, func(v *treeRowVM) {
				if v.Repo != nil {
					p.pin(k, v)
				}
			})
		})
	})
	s.el.OnScroll(func(ev wui.ScrollEvent) bool { return t.list.ScrollBy(ev.DY) }) // 触控板在它上面滚的也是列表
	return s
}

// pin 画第 k 格里钉着的那一行：和列表里的一样，不画参考线。
func (p *stickyPins) pin(k int, v *treeRowVM) {
	t := p.t
	var el wui.Element
	if v.Root {
		el = t.repoLine(v.TreeRow, false, nil).Label(i18n.Tf("%s（仓库，钉在顶上）", v.Repo.Name))
	} else {
		el = wui.Row().Style(style.MinHeight(treeRowH()), style.Padding(3, 8, 3, treeIndent(v.Depth)), style.Gap(treeGap), style.Align(style.Center)).
			Label(i18n.Tf("%s（钉在顶上）", v.Label()))
		el.Children(func() {
			t.dirLine(v, nil, func(m menu, seg files.Row) { t.rowMenu(m, v.TreeRow, seg, true) })
		})
	}
	el.Style(style.Cursor(style.CursorPointer))
	ctxMenu(el, func(m menu) { t.rowMenu(m, v.TreeRow, v.Row, true) })
	el.OnClick(func() {
		if k < len(p.layers) {
			t.list.ScrollTo(p.target(p.layers[k]), style.Start)
		}
	})
}

// ContentSize 是零：它叠在列表上，不占地方。
func (p *stickyPins) ContentSize() (w, h float32) { return 0, 0 }

// Place 按列表刚摆好的行算每层在哪。哪一格换了内容，这一帧里再摆一次：新的内容这时才排得了版。
func (p *stickyPins) Place(w, _ float32) {
	g := p.geometry()
	p.layers = p.layers[:0]
	if g.rows != nil {
		p.layers = p.uncover(g, stickyLayers(g))
	}
	low := 0 // 底边最低的那层（一样低的取外面的，它画在上面）往下投阴影
	for k, l := range p.layers {
		if l.y+l.h > p.layers[low].y+p.layers[low].h {
			low = k
		}
	}
	changed := false
	for k, s := range p.slots {
		var key app.FileKey
		i, y, h := -1, float32(0), float32(0)
		if k < len(p.layers) {
			l := p.layers[k]
			key, i, y, h = g.rows[l.i].Key(), l.i, l.y, l.h
		}
		if s.what.Peek() != key || s.index.Peek() != i {
			changed = true
		}
		s.index.Set(i)
		s.what.Set(key)
		s.shadow.Set(h > 0 && k == low)
		if h > 0 {
			s.el.Place(0, y, w, h)
		} else {
			s.el.Place(0, -1, 0, 0)
		}
	}
	if changed {
		p.box.Relayout()
	}
}

// stickyGeom 是算吸顶栈要的：行，和列表刚摆好的每一行在哪（列表顶往下算）。
type stickyGeom struct {
	rows        []app.TreeRow // nil 是不钉
	at          func(i int) (y, h float32, ok bool)
	first, last int     // 看得见的第一行、最后一行
	rowH, rootH float32 // 目录 / 文件行、仓库行的高
}

// geometry 看一遍列表刚摆好的行。
func (p *stickyPins) geometry() stickyGeom {
	t := p.t
	rows, top := t.rows, p.box.Bounds().Y
	first, end := t.list.Visible()
	end = min(end, len(rows))
	if t.what.Peek().filtering || first < 0 || first >= end {
		return stickyGeom{}
	}
	g := stickyGeom{rows: rows, first: first, last: end - 1}
	g.at = func(i int) (float32, float32, bool) {
		if i < 0 || i >= len(rows) {
			return 0, 0, false
		}
		r, ok := t.mounted[rows[i].Key()]
		if !ok {
			return 0, 0, false
		}
		b := r.Element().Bounds()
		return b.Y - top, b.H, b.H > 0
	}
	for i := first; i < end; i++ {
		if tr := rows[i]; tr.Edit || tr.Note != "" {
			continue
		} else if _, h, ok := g.at(i); ok && tr.Root {
			t.rootH = h
		} else if ok {
			t.rowH = h
		}
	}
	g.rowH, g.rootH = t.rowHeight(), t.rootH
	if g.rootH <= 0 { // 一打开就滚在中间、仓库行还没画过：先按行高算，钉着的那层画出来就量到了
		g.rootH = g.rowH
		if s := p.slots[0]; s.index.Peek() >= 0 && s.index.Peek() < len(rows) && rows[s.index.Peek()].Root {
			_, h := s.el.MeasureWithin(p.box.Bounds().W, 1e30)
			t.rootH, g.rootH = h, h
		}
	}
	return g
}

// rowHeight 是目录 / 文件行多高：量到的，还没画过时是估计的。
func (t *fileTree) rowHeight() float32 {
	if t.rowH > 0 {
		return t.rowH
	}
	return treeRowH()
}

// uncover 去掉盖着光标那行（↑ 走上去滚到顶的）的层和它下面的，让光标那行看得见。整行都在列表上面的（列表多建的那两行）
// 看不见，不用让。
func (p *stickyPins) uncover(g stickyGeom, layers []stickyLayer) []stickyLayer {
	sel := p.t.index(p.t.sel.Peek())
	y, h, ok := g.at(sel)
	if !p.yields(g, sel) || !ok || y+h <= 0.5 {
		return layers
	}
	for k, l := range layers {
		if sel > l.i && y < l.y+l.h-0.5 {
			return layers[:k]
		}
	}
	return layers
}

// yields 是吸顶栈这一帧还给不给光标那行（第 sel 行）让位。让位是为了光标刚走到的行（↑ 走到顶、跟随当前文件）：光标换了行就让，
// 那行落进列表之后又滚动（滚轮、触控板、拖滚动条、点吸顶层）就不让了，不然滚过选中的行时整个栈跟着没了。
// 落进列表之前的滚动是列表跟着光标滚的，不算。
func (p *stickyPins) yields(g stickyGeom, sel int) bool {
	v := &p.yield
	if key := p.t.sel.Peek(); key != v.sel {
		*v = stickyYield{sel: key}
	}
	y, h, ok := g.at(sel)
	switch {
	case !v.landed:
		v.landed, v.y = ok && y >= -0.5 && y+h <= p.box.Bounds().H+0.5, y
	case !ok || abs32(y-v.y) > 0.5:
		v.scrolled = true
	}
	return !v.scrolled
}

// target 是点吸顶栈的层 l 时滚到顶上的那行：仓库行就是它自己（滚到顶上它就不钉了）；
// 目录行往前数上面几层那么高的行，让它落在上面几层底下、正好露出来（行高是量到的，落得低一点也不要紧）。
func (p *stickyPins) target(l stickyLayer) int {
	t := p.t
	i, above := l.i, float32(0)
	for i > 0 && above < l.y-0.5 {
		i--
		if t.rows[i].Root {
			above += max(t.rootH, t.rowHeight())
		} else {
			above += t.rowHeight()
		}
	}
	return i
}

// stickyShadow 是吸顶栈底下的阴影：浅色同编辑器的粘性滚动（shadowLow）；深色底本来就暗，黑 12% 看不出来，加深到 45%。
func stickyShadow(t *wui.Theme) style.Attr {
	if t.Dark {
		return shadow(0, 2, 6, 0, style.RGBA(0, 0, 0, 0.45))
	}
	return shadowLow()
}

// stickyLayers 算吸顶栈。栈满（仓库 + 两级目录）时见 stickyFull；没满时和 VS Code 的一样：列表顶往下、栈底下那条线上的那行，
// 它的祖先里比栈的最后一层深一级的那个叠上去，再看新的栈底下那行，直到那行不在栈的最后一层里面；那一行本身是展开的目录、
// 顶已经滑到线上面了也叠上去（它停在那儿）。每层被它那棵子树后面的第一行往上顶；整层被顶进列表上面的留白、或滑到上一层底下了就到此为止。
func stickyLayers(g stickyGeom) []stickyLayer {
	if full := stickyFull(g); full != nil {
		return full
	}
	rows, last := g.rows, g.last
	var layers []stickyLayer
	bottom := func() float32 {
		if len(layers) == 0 {
			return 0
		}
		l := layers[len(layers)-1]
		return l.y + l.h
	}
	// push 把第 i 行叠到栈底下，它的子树后面那行上来时顶着它；整层被顶进列表上面的留白、或滑到上一层底下了就不叠，报 false
	push := func(i int) bool {
		l, floor := stickyLayer{i: i, y: bottom(), h: g.rowH}, float32(treeListPad)
		if rows[i].Root {
			l.h = g.rootH
		}
		if len(layers) > 0 {
			floor = bottom()
		}
		if end := subtreeEndLimit(rows, i, last); end <= last {
			if y, _, ok := g.at(end); ok {
				l.y = min(l.y, y-l.h)
			}
		}
		if l.y+l.h <= floor+0.5 {
			return false
		}
		layers = append(layers, l)
		return true
	}
	for len(layers) < maxSticky { // 满了的 stickyFull 已经接走
		line := bottom()
		j := g.firstBelow(line)
		if j < 0 {
			break
		}
		chain := ancestors(rows, j)
		if y, _, _ := g.at(j); opened(rows[j]) && y < line-0.5 {
			chain = append(chain, j)
		}
		at := 0
		if n := len(layers); n > 0 {
			if at = slices.Index(chain, layers[n-1].i) + 1; at == 0 {
				break // 那行不在栈的最后一层里面了（最后一层正被顶着往外走）
			}
		}
		if at >= len(chain) || !push(chain[at]) {
			break
		}
	}
	return layers
}

// firstBelow 是看得见的行里第一行下沿过了 line的。
func (g stickyGeom) firstBelow(line float32) int {
	for i := g.first; i <= g.last; i++ {
		if y, h, ok := g.at(i); ok && y+h > line+0.5 {
			return i
		}
	}
	return -1
}

// stickyFull 是栈满时的吸顶栈（不满、或仓库行还没滚上去报 nil）。栈满时底在 L（仓库那层 + 两行），看两条线：L 往上一行那条线上的行 p、
// L 那条线上的行 r。停稳的栈是 p 的上下文（它的祖先，p 是展开的目录就连它自己）截成仓库 + 最近的两级，再往外的目录接着往仓库那层后面排；
// r 从 L 往上滑一行的这段里，从 p 的上下文的样子按比例变成 r 的上下文的样子：两边都有的几层挪到新位置（往里走一级时整列往上，
// 退出来时整列往下、退回来的祖先从仓库那层后面滑出来）；退出去的几层收到"两边都有的最深那层"底下（还在最深那格的原地被盖住，
// 别的和 VS Code 一样被 r 顶上去）；r 是展开的目录时先不钉，真的那行看得见，滑到位了它就是 p、钉在那儿。
// 一行接一行都是这样接上的，所以哪一帧都不跳；过渡时被盖着的那层、从仓库那层后面露出来的一截加起来可能有四层，但整个栈不过三行高。
func stickyFull(g stickyGeom) []stickyLayer {
	rows, rowH, top := g.rows, g.rowH, g.rootH
	L := top + 2*rowH
	// ctx 是第 i 行的上下文：它的祖先；它自己是展开的、有子行的目录（仓库）而且顶过了 line 也算上
	ctx := func(i int, line float32) []int {
		c := ancestors(rows, i)
		if y, _, _ := g.at(i); opened(rows[i]) && hasChild(rows, i) && y < line+0.5 {
			c = append(c, i)
		}
		return c
	}
	p := g.firstBelow(L - rowH)
	if p < 0 {
		return nil
	}
	f := ctx(p, L-rowH)
	if len(f) < maxSticky || !rows[f[0]].Root {
		return nil
	}
	if y, _, ok := g.at(f[0]); ok && y >= -0.5 {
		return nil // 仓库行还没滚上去：一层都不钉
	}
	// 停稳的栈里第 k 层（k >= 1）的 y：仓库在 0，最近的两级目录在仓库底下两格，再往外的接着往上排（被仓库那层盖着）
	slotY := func(n, k int) float32 {
		return top + float32(k-max(1, n-2))*rowH
	}
	to, t := f, float32(0)
	if r := g.firstBelow(L); r >= 0 && r != p {
		to = ctx(r, L)
		y, _, _ := g.at(r)
		t = min(max((L-y)/(rowH-0.5), 0), 1)
	}
	common := 0
	for common < len(f) && common < len(to) && f[common] == to[common] {
		common++
	}
	if common < 2 { // 退到只剩仓库（或到了别的仓库）：接着的不满的栈里还留着最外那级目录，顶在仓库底下
		to, common = f[:2], 2
	}
	floor := max(slotY(len(to), common-1), top)
	out := make([]stickyLayer, 1, maxSticky+1)
	out[0] = stickyLayer{i: f[0], y: 0, h: top}
	for k := 1; k < len(f); k++ {
		from := slotY(len(f), k)
		end := min(from, floor) // 退出去的收到两边都有的最深那层底下
		if k < common {
			end = slotY(len(to), k)
		}
		if y := from + (end-from)*t; y+rowH > top+0.5 { // 整个在仓库那层后面的不画
			out = append(out, stickyLayer{i: f[k], y: y, h: rowH})
		}
	}
	return out
}

// ancestors 是第 i 行的祖先（仓库行、目录行），从外到里：优先顺着 TreeRow.Parent O(深度) 向上跳，
// 未预填 Parent 的手工测试行再退回按深度向前找；中间碰上不是目录的就当没有。
func ancestors(rows []app.TreeRow, i int) []int {
	if rows[i].Root || rows[i].Depth <= 0 {
		return nil
	}
	out := make([]int, 0, rows[i].Depth)
	for d := rows[i].Depth; !rows[i].Root && d > 0; {
		j := rows[i].Parent
		if j < 0 || j >= i || rows[j].Repo != rows[i].Repo || rows[j].Depth != d-1 {
			j = i - 1
			for j >= 0 && rows[j].Repo == rows[i].Repo && rows[j].Depth >= d {
				j--
			}
		}
		if j < 0 || rows[j].Repo != rows[i].Repo || rows[j].Depth != d-1 || !rows[j].Root && !rows[j].Dir {
			return nil
		}
		out = append(out, j)
		i, d = j, d-1
	}
	slices.Reverse(out)
	return out
}

// hasChild 是第 i 行（仓库或目录）后面紧跟着是不是它的子行（O(1)，替代整棵子树扫描）。
func hasChild(rows []app.TreeRow, i int) bool {
	j := i + 1
	return j < len(rows) && rows[j].Repo == rows[i].Repo && !rows[j].Root && rows[j].Depth > rows[i].Depth
}

// subtreeEndLimit 找第 i 行子树后面的第一行，超过 limit 即止步（避免大仓库吸顶每帧扫完数万行）。
func subtreeEndLimit(rows []app.TreeRow, i, limit int) int {
	stop := min(len(rows), limit+1)
	j := i + 1
	for j < stop && rows[j].Repo == rows[i].Repo && !rows[j].Root && rows[j].Depth > rows[i].Depth {
		j++
	}
	return j
}

// opened 报 tr 是不是展开着的仓库或目录。
func opened(tr app.TreeRow) bool { return (tr.Root || tr.Dir) && tr.Open }
