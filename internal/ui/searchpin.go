package ui

import (
	"sort"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// searchPin 是搜索结果顶上钉着的文件行：一个文件的结果滚过去了一截，它的那一行停在列表顶上，下一个文件的行上来时把它顶出去。
// 和列表里的那一行一样有处数、悬停的按钮和右键菜单；点它滚回那个文件，点三角收起它。
//
// 和文件树的吸顶栈（stickyPins）一样是叠在列表上的一个 Placer，跟着列表摆行再摆一次。结果列表只有一层、行都一样高，
// 所以只要看顶上那一行在哪。
type searchPin struct {
	row    searchRow
	lk     *listLook
	list   *wui.ListElement[searchItem, app.SearchKey]
	items  *wui.Memo[[]searchItem]
	starts *[]int                        // 文件行都在第几行
	sel    *wui.Signal[app.SearchKey]    // 列表的光标
	box    wui.Element                   // 整个盖着列表，自己不接指针
	el     wui.Element                   // 钉着的那一行
	what   *wui.Signal[searchItem]       // 钉着哪个文件；没有是零值
	rows   map[app.SearchKey]wui.ListRow // 建着的行（searchRow.build 记的）
	show   app.SearchKey                 // 下一次跳时要露出来的行；没有是零值
}

// attach 建钉着的那一行。建在列表后面（画在它上面）、listReqs 后面（应用请求的滚动先做，再让光标那行露出来）。
func (p *searchPin) attach() {
	p.what = wui.NewSignal(searchItem{})
	p.box = wui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Placer(p)
	th := theme()
	p.box.Children(func() {
		p.el = wui.Box().Style(s.Background(sideBg(th)), shadowLow(th)).Children(func() {
			wui.DynamicOn(p.what.Get, func(it searchItem) {
				if it.File {
					p.build(it)
				}
			})
		})
		p.el.OnScroll(func(ev wui.ScrollEvent) bool { return p.list.ScrollBy(ev.DY) }) // 触控板在它上面滚的也是列表
	})
	p.list.Keep(func() []int {
		p.box.Relayout()
		return nil
	})
	wui.Watch(p.sel.Get, func(k, _ app.SearchKey) { p.show = k })
	onBeat(p.uncover)
}

// build 画钉着的文件 it。
func (p *searchPin) build(it searchItem) {
	hover := wui.NewSignal(false)
	el := p.row.file(p.lk, it, nil, hover, func() {
		p.row.act.ToggleSearchFile(p.at(it))
		p.show = it.key() // 收起来以后它在上面看不见的地方
	})
	el.Label(i18n.Tf("%s（钉在顶上）", p.row.label(it))).Style(s.Cursor(s.CursorPointer)).OnHover(hover.Set)
	ctxMenu(el, func(m menu) { p.row.fileMenu(m, it) })
	el.OnClick(func() { p.list.ScrollTo(p.at(it), s.Start) })
}

// at 是文件 it 的那一行在第几行；没有了是 -1。
func (p *searchPin) at(it searchItem) int {
	items, k := p.items.Peek(), it.key()
	for _, i := range *p.starts {
		if items[i].key() == k {
			return i
		}
	}
	return -1
}

// uncover 让光标刚走到的行、刚收起的文件露出来，一处露在钉着的那一行底下：列表只管把光标那行滚进来，↑ 走到顶上的正好被盖住。
func (p *searchPin) uncover() {
	k := p.show
	if k == (app.SearchKey{}) {
		return
	}
	p.show = app.SearchKey{}
	items := p.items.Peek()
	for i := range items {
		if items[i].key() != k {
			continue
		}
		if items[i].File {
			p.list.Reveal(i, 0, treeRowH)
		} else {
			p.list.Reveal(i, -treeRowH, 2*treeRowH)
		}
		return
	}
}

// ContentSize 是零：它叠在列表上，不占地方。
func (p *searchPin) ContentSize() (w, h float32) { return 0, 0 }

// Place 按列表刚摆好的行算钉着哪个文件、在哪。换了文件时这一帧里再摆一次：新的内容这时才排得了版。
func (p *searchPin) Place(w, _ float32) {
	it, y := p.pinned()
	if p.what.Peek() != it {
		p.what.Set(it)
		p.box.Relayout()
	}
	if it.File {
		p.el.Place(0, y, w, treeRowH)
	} else {
		p.el.Place(0, -1, 0, 0)
	}
}

// pinned 是现在钉着的文件和它在列表顶往下多少；不用钉是零值：顶上那一行就是整个看得见的文件行，或收着的。
func (p *searchPin) pinned() (searchItem, float32) {
	items := p.items.Peek()
	first, _ := p.list.Visible()
	if first < 0 || first >= len(items) {
		return searchItem{}, 0
	}
	r, ok := p.rows[items[first].key()]
	if !ok {
		return searchItem{}, 0
	}
	y := r.Element().Bounds().Y - p.box.Bounds().Y
	if top := items[first]; top.File && (y >= 0 || !top.Open) {
		return searchItem{}, 0
	}
	k := sort.SearchInts(*p.starts, first+1) - 1
	if k < 0 {
		return searchItem{}, 0
	}
	if first+1 < len(items) && items[first+1].File { // 下一个文件上来了：顶着它走
		return items[(*p.starts)[k]], min(0, y)
	}
	return items[(*p.starts)[k]], 0
}

var _ wui.Placer = (*searchPin)(nil)
