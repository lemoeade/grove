package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/workspace"
)

// outlineState 是一个标签的大纲的展开和选中（挂在标签上，键是 outline.Flat.Key）。
type outlineState struct {
	open *wui.Set[string]
	sel  *wui.Signal[string] // 选中的符号，空为没选
	seen map[string]bool     // 见过的有子项的符号：新出现的默认展开，用户收起过的不动
	syms *outline.Tree       // 展开状态对过的那棵树
	cur  string              // 上次光标所在的符号，变了才跟着选中、滚到
}

func outlineExtKey() docs.ExtKey[outlineState] { return docs.ExtKey[outlineState]{Name: "ui.outline"} }

func outlineOf(d *docs.Doc) *outlineState {
	st := docs.Ext(d, outlineExtKey())
	if st.open == nil {
		st.open, st.sel, st.seen = wui.NewSet[string](), wui.NewSignal(""), map[string]bool{}
	}
	return st
}

// follow 让展开和选中跟上新的树 tree 和光标所在的行；真为光标换了符号（选中了它，或者它最近的看得见的祖先）。
func (st *outlineState) follow(d *docs.Doc, tree *outline.Tree) bool {
	if st.syms != tree { // 重新解析过
		for k := range tree.Kids {
			if !st.seen[k] {
				st.seen[k] = true
				st.open.Add(k)
			}
		}
		st.syms = tree
	}
	i, cur := -1, ""
	if p, ok := d.Cursor(); ok {
		if i = tree.At(p.Line); i >= 0 {
			cur = tree.Flat[i].Key
		}
	}
	if cur == st.cur {
		return false
	}
	st.cur = cur
	if i >= 0 {
		cur = tree.Flat[visibleSymbol(tree, st.open.PeekHas, i)].Key
	}
	st.sel.Set(cur)
	return true
}

// row 是符号 k 在列表里的行号，收着看不见的是 -1。
func (st *outlineState) row(tree *outline.Tree, k string) int {
	n := 0
	var walk func(keys []string) bool
	walk = func(keys []string) bool {
		for _, key := range keys {
			if key == k {
				return true
			}
			n++
			if st.open.PeekHas(key) && walk(tree.Kids[key]) {
				return true
			}
		}
		return false
	}
	if !walk(tree.Roots) {
		return -1
	}
	return n
}

// outlineView 是侧栏的大纲模式：当前标签的文件的符号树（internal/outline）。单击跳到那一行、键盘回到编辑器，
// 方向键挪选中时编辑器跟着滚过去、回车跳过去；光标所在的符号选中并滚到眼前（收着的选最近的展开着的祖先）。
// 展开状态按标签记，新出现的有子项的符号默认展开。只有这一页开着时才解析大纲。
func outlineView(set *workspace.Settings, actEd app.EdMod, actWin app.WinMod) {
	// what 是这一页画什么：哪个标签、哪棵树，或者没有树时的那句话
	type what struct {
		d         *docs.Doc
		tree      *outline.Tree
		title     string
		msg, hint string
		wait      bool // 在读文件，够久了（转圈）
	}
	h := hook()
	now := read(func() what {
		d := actEd.CurrentDoc()
		if d != nil && d.IsDiffView() {
			d = nil
		}
		if src := app.PreviewSource(d); src != nil { // 旁边的预览：大纲是源文件的
			d = src
		}
		if d == nil {
			return what{msg: i18n.T("没有打开的文件")}
		}
		w := what{d: d, title: d.Title}
		// 和粘性滚动一样：大的、解析慢的文件改着时先用旧的那棵，停手再解析（不在主线程上每个键整篇解析）
		tree, wait := d.StickyOutline(h.c.Now())
		if wait > 0 {
			h.wakeIn(wait)
		}
		switch {
		case d.Loading:
			w.wait = d.SlowLoad
		case d.Buf == nil || !outline.Supported(d.Name()):
			w.msg, w.hint = i18n.Tf("%s 没有大纲", d.Title), i18n.T("支持 Markdown、Go、Python、JS / TS、Rust、C / C++、Java、Kotlin、Swift、C#、Shell 和 YAML")
		case d.Buf.Len() > outline.MaxBytes:
			w.msg = i18n.T("文件太大，没有大纲")
		case tree == nil || len(tree.Flat) == 0:
			w.msg = i18n.T("没有符号")
		default:
			w.tree = tree
		}
		return w
	})
	tree := func() *outline.Tree { return now.Get().tree }
	wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		wui.Row().Style(s.Padding(0, 8, 2, 14), s.Gap(6), s.Align(s.Center), s.NoShrink(true), s.MinHeight(24)).Children(func() {
			wui.Text(i18n.T("大纲")).Style(s.FontSize(sideTitle()), s.FontWeight(600), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			wui.Text(func() string { return now.Get().title }).Style(s.FontSize(sideSub), s.TextColor(s.Palette.TextMuted.Alpha(0.8)), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1))
			wui.Show(func() bool { t := tree(); return t != nil && len(t.Kids) > 0 }, func() {
				iconButton(iconExpandAll, i18n.T("展开所有符号"), func() {
					w := now.Peek()
					for k := range w.tree.Kids {
						outlineOf(w.d).open.Add(k)
					}
				})
				iconButton(iconCollapseAll, i18n.T("收起所有符号"), func() { outlineOf(now.Peek().d).open.Clear() })
			})
		})
		type page struct {
			d         *docs.Doc // 有树时是哪个标签：树换了（改了字）不重做列表
			msg, hint string
			wait      bool
		}
		wui.DynamicOn(func() page {
			w := now.Get()
			p := page{msg: w.msg, hint: w.hint, wait: w.wait}
			if w.tree != nil {
				p.d = w.d
			}
			return p
		}, func(p page) {
			switch {
			case p.d != nil:
				outlineTree(set, actEd, actWin, p.d, tree)
			case p.msg != "":
				message(iconOutline, p.msg, p.hint, s.Palette.TextMuted)
			case p.wait:
				loading()
			}
		})
	})
}

// outlineTree 是标签 d 的大纲的树，键是 outline.Flat.Key。tree 换到别的标签、没有树时是 nil（这一块马上就拆）。
func outlineTree(set *workspace.Settings, actEd app.EdMod, actWin app.WinMod, d *docs.Doc, tree func() *outline.Tree) {
	st := outlineOf(d)
	cur := tree()
	get := func() *outline.Tree { // 最近一棵不是 nil 的
		if t := tree(); t != nil {
			cur = t
		}
		return cur
	}
	st.follow(d, cur)
	jump := func(k string, focus bool) {
		i, ok := wui.Untrack(get).ByKey[k]
		if !ok {
			return
		}
		line := cur.Flat[i].Line
		switch pv := actEd.CurrentDoc(); {
		case pv != nil && pv != d: // 旁边的预览：预览滚过去，源文件的光标也挪过去
			pv.SeekLine(line)
			d.JumpTo(docs.Jump{Line: line})
		case d.Preview && d.CanPreview() && !docs.IsSVG(d.Name()): // 显示着预览：预览滚到那一节，键盘不回（看不见的）编辑器
			actEd.JumpHere(docs.Jump{Line: line})
			d.SeekLine(line)
		default:
			actEd.JumpHere(docs.Jump{Line: line})
			if focus {
				actWin.RequestFocus(app.FocusEditor)
			}
		}
	}
	lk := newListLook(set, sideRowRadius())
	list := wui.Tree(func() []string { return get().Roots }, func(k string) string { return k }, func(k string) []string { return get().Kids[k] }, func(k string, r wui.TreeRow) {
		r.Element().Style(s.Cursor(s.CursorPointer)).OnClick(func() { jump(k, true) })
		lk.row(r.ListRow, func() {
			outlineRow(wui.NewMemo(func() symbolVM {
				t := get()
				f := &t.Flat[t.ByKey[k]]
				return symbolVM{f.Kind, f.Name, f.Detail}
			}), lk.on(r.ListRow))
		})
	}).Expanded(st.open).Select(st.sel).RowLabel(func(k string) string { return symbolLabel(&cur.Flat[cur.ByKey[k]]) }).OnActivate(func(k string) { jump(k, true) })
	lookList(lk, list.ListElement, true).Style(s.Grow(1), s.MinHeight(0), s.PaddingX(sidePadX()), s.PaddingY(2))
	wui.Show(func() bool { return get().More != "" }, func() {
		wui.Text(func() string { return get().More }).Style(s.FontSize(sideSub), s.TextColor(s.Palette.TextMuted), s.Padding(4, 12), s.NoShrink(true))
	})

	following := false
	onBeat(func() {
		following = true
		if st.follow(d, wui.Untrack(get)) {
			if i := st.row(cur, st.sel.Peek()); i >= 0 {
				list.ScrollTo(i, 0)
			}
		}
		following = false
	})
	wui.Watch(st.sel.Get, func(k, old string) { // 方向键挪的：编辑器跟着滚过去，键盘留在这里
		if !following && k != old && list.FocusWithin() {
			jump(k, false)
		}
	})
}

// visibleSymbol 是第 i 个符号自己（祖先都展开着时）或者它最近的看得见的祖先。
func visibleSymbol(tree *outline.Tree, open func(k string) bool, i int) int {
	var chain []int // 从 i 到顶层
	for j := i; j >= 0; j = tree.Flat[j].Parent {
		chain = append(chain, j)
	}
	v := chain[len(chain)-1]
	for n := len(chain) - 2; n >= 0 && open(tree.Flat[v].Key); n-- {
		v = chain[n]
	}
	return v
}

// symbolVM 是大纲一行上写的。
type symbolVM struct {
	kind         outline.Kind
	name, detail string
}

// outlineRow 画大纲的一行：种类的小字、名字、灰着的说明。
func outlineRow(f *wui.Memo[symbolVM], on func() bool) {
	t := theme()
	glyph := func() s.Attr { return onAccentText(on, symbolColor(t, f.Get().kind, t.TextMuted)) } // 种类的小字是次级色，VS Code 风格按种类上色
	wui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0), s.Grow(1)).Children(func() {
		wui.Text(func() string { return symbolGlyph(f.Get().kind) }).Style(s.FontSize(sideSub), s.FontWeight(600), s.Dynamic(glyph), s.Width(13), s.NoShrink(true))
		wui.Text(func() string { return f.Get().name }).Style(s.FontSize(sideFont()), onAccentText(on, t.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		wui.Show(func() bool { return f.Get().detail != "" }, func() {
			wui.Text(func() string { return f.Get().detail }).Style(s.FontSize(sideSub), onColor(on, t.TextMuted, t.AccentText.Alpha(0.75)), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		})
	})
}

// symbolGlyph 是符号种类的小字：# 标题、ƒ 函数和方法、T 类型、C 类、• 常量和变量、§ 一组。
func symbolGlyph(k outline.Kind) string {
	switch k {
	case outline.Heading:
		return "#"
	case outline.Func, outline.Method:
		return "ƒ"
	case outline.Type:
		return "T"
	case outline.Class:
		return "C"
	case outline.Section:
		return "§"
	}
	return "•"
}

// symbolColor 是种类小字的颜色。VS Code 风格照 VS Code 的符号图标（symbolIcon.*Foreground 的默认）：类橙、函数和方法紫、
// 变量蓝，标题、类型、常量、一组是灰的（VS Code 里这几样跟着前景色，这里用次级色）；Grove 风格都是 muted。
func symbolColor(t *wui.Theme, k outline.Kind, muted s.Color) s.Color {
	if !vscode() {
		return muted
	}
	switch k {
	case outline.Class:
		return pick(t, s.Hex("#d67e00"), s.Hex("#ee9d28"))
	case outline.Func, outline.Method:
		return pick(t, s.Hex("#652d90"), s.Hex("#b180d7"))
	case outline.Var:
		return pick(t, s.Hex("#007acc"), s.Hex("#75beff"))
	}
	return muted
}

// symbolLabel 是读屏念的：名字加上 Detail。
func symbolLabel(f *outline.Flat) string {
	if f.Detail == "" {
		return f.Name
	}
	return f.Name + " " + f.Detail
}
