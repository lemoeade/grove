package ui

import (
	"reflect"
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/uikit"
)

// 侧栏的文件树分几个文件：这里是整页、列表、键盘和选中；行在 treerow.go，行的提示在 treetip.go，拖放在 treedrop.go，
// 顶上的吸顶栈在 treesticky.go，上面那段"打开的编辑器"在 openeditors.go。

// filesView 是侧栏的文件模式：一棵树，每个仓库是根节点，下面是它的文件；底部筛选框筛所有仓库。
// 单击预览、双击 / 回车固定打开，改过的文件带状态字母，含改动的目录带个点。
// 头部那排按钮指针进了侧栏才画（tools，VS Code 也是）；不画时留一样高的空，行不跳；读着状态的转圈一直画。
func (t *fileTree) filesView() {
	wui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		when(func() bool { return t.win.Settings().ShowOpenEditors }, t.openEditors)
		when(func() bool { return t.wsp.OneRepo() == nil }, t.filesHeader) // 只有一个仓库时按钮在它那一行上（repoLine）
		cloneRows(t.wsp.NetView(), t.ops.CancelClone)
		when(func() bool { return len(t.wsp.Repos) > 0 }, func() {
			t.view()
			t.treeFilter()
		}, func() {
			remake(func() bool { return len(t.wsp.Hidden) > 0 }, func(bool) { noRepos(t.wsp.WsPath, t.wsp.Hidden, t.repos, t.app, t.ops) })
		})
	})
}

// filesHeader 是"仓库"那一行：标题和右边的按钮。
func (t *fileTree) filesHeader() {
	row := wui.Row().Style(style.Padding(0, 8, 2, 14), style.Gap(2), style.Align(style.Center), style.NoShrink(true))
	narrow := narrower(row, func() float32 { return treeToolsW })
	row.Children(func() {
		wui.Text(i18n.T("仓库")).Style(style.FontSize(capFont), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Grow(1))
		wui.Show(t.tools, func() { t.headTools(false, narrow) }, func() {
			wui.Box().Style(style.Width(0), style.Height(toolSize), style.NoShrink(true))
			when(func() bool { return anyReading(t.wsp) }, func() { spinnerIn(toolSize, iconTool) })
		})
	})
}

// 文件树头上那一行（"仓库"，或只有一个仓库时它那一行）窄到多少让出地方，先保名字。侧栏默认 280 宽，最窄 160。
const (
	treeToolsW = 268 // 比这窄：那排按钮只留新建文件，别的收进"更多"
	treeNoteW  = 230 // 比这窄：名字后面的标签和出错的字也不画（悬停提示里有）；画着时按钮要多让出 treeNote 才摆得开
	treeNote   = 70
)

// narrower 是 el 现在比 w 窄；还没排过不算。
func narrower(el wui.Element, w func() float32) *wui.Memo[bool] {
	size := el.Size()
	return wui.NewMemo(func() bool { got := size.Get().Width; return got > 0 && got < w() })
}

// headTools 是文件树的那排按钮：在"仓库"那一行上；只有一个仓库时在它那一行上（inRow），小一号。
// narrow 时只画新建文件和"更多"，别的在菜单里。读着状态时刷新那里转圈，narrow 时转圈在"更多"左边。
func (t *fileTree) headTools(inRow bool, narrow *wui.Memo[bool]) {
	place := func(ic *wui.SVG, tip string, off func() bool, fn func()) wui.Element {
		if inRow {
			return squareButton(ic, tip, tip, rowToolSize, iconRow, off, fn)
		}
		return toolButton(ic, tip, off, fn)
	}
	spin := func() {
		if inRow {
			spinnerIn(rowToolSize, iconRow)
		} else {
			spinnerIn(toolSize, iconTool)
		}
	}
	type tool struct {
		icon     *wui.SVG
		name, id string // id 是它的命令：快捷键照它写；没有命令的为空
		off      func() bool
		run      func()
	}
	exec := func(ic *wui.SVG, name, id string) tool { return tool{ic, name, id, nil, func() { t.app.Exec(id) }} }
	button := func(v tool) {
		tip := v.name
		if v.id != "" {
			tip = app.Tip(v.name, v.id)
		}
		place(v.icon, tip, v.off, v.run)
	}
	newFile := exec(iconFilePlus, i18n.T("新建文件…"), "file.new")
	refresh := exec(iconRefresh, i18n.T("重新读取所有仓库的 git 状态"), "git.refresh")
	rest := func() (ts []tool) { // 新建文件和刷新中间的几个
		if len(t.wsp.Repos) > 0 {
			ts = append(ts, exec(iconFolderPlus, i18n.T("新建文件夹…"), "file.newFolder"))
		}
		if t.wsp.WsPath != "" { // 空工作区没有可以加进去的工作区文件
			ts = append(ts, tool{iconPlus, i18n.T("添加仓库…"), "repo.add", nil, t.repos.ChooseRepoDir})
		}
		return append(ts, tool{iconLocate, i18n.T("定位当前文件"), "file.revealCurrent", func() bool { return !t.tree.CanRevealCurrent() }, t.tree.RevealCurrent},
			tool{iconCollapseAll, i18n.T("收起所有目录"), "", nil, t.tree.CollapseAll})
	}
	has := func() bool { return len(t.wsp.Repos) > 0 }
	reading := func() bool { return anyReading(t.wsp) }
	when(has, func() { button(newFile) })
	wui.Show(narrow.Get, func() {
		when(reading, spin)
		menuButton(place(iconMore, i18n.T("更多"), nil, func() {}), func(m menu) {
			for _, v := range append(rest(), refresh) {
				it := m.Item(v.name)
				if v.id != "" {
					it = shortcut(it, v.id)
				}
				it.Disabled(v.off != nil && v.off()).Do(v.run)
			}
		})
	}, func() {
		remake(has, func(bool) {
			for _, v := range rest() {
				button(v)
			}
		})
		when(reading, spin, func() { button(refresh) })
	})
}

// treeFilter 是底下的筛选框。
func (t *fileTree) treeFilter() {
	wui.Box().Style(style.Padding(6, 8, 0, 8), style.NoShrink(true), style.BorderColor(style.Palette.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		searchBox(bound(t.tree.FilterInput, func() { t.tree.SetFilter(*t.tree.FilterInput()) }), i18n.T("筛选文件"), i18n.T("筛选文件")).OnSubmit(t.tree.OpenFirstMatch).
			Tooltip(app.Tip(i18n.T("按名字筛选所有仓库的文件；跨仓库模糊找文件用快速打开"), "file.quickOpen")).
			Style(style.Width(style.Fill))
	})
}

// fileTree 是侧栏的文件模式：要调的应用模块，和行、拖放、吸顶栈几处一起看的东西。
type fileTree struct {
	win   *app.Window
	wsp   *app.Workspace
	app   fileTreeActs
	ed    app.EdMod
	ops   app.OpsMod
	repos app.ReposMod
	term  app.TermMod
	tree  app.TreeMod
	focus app.WinMod
	menus *ctxMenus
	tools func() bool // 画不画头部那排按钮：指针进了侧栏才出来

	list     *wui.ListElement[treeItem, app.FileKey]
	lk       *listLook
	scroll   *uikit.SideScroll
	sel      *wui.Signal[app.FileKey] // 光标那行的键（列表的），跟着应用的 Tree.Sel
	mounted  map[app.FileKey]wui.ListRow
	what     *wui.Memo[treeWhat]
	rows     []app.TreeRow // what 说的这一版的行
	guides   *wui.Memo[treeGuides]
	press    treePress
	pins     *stickyPins
	dragging *wui.Signal[bool] // 正拖着树里的行
	// 量到的目录 / 文件行、仓库行的高，还没画过是 0
	rowH, rootH float32
}

// treeItem 是列表的一项：行的键和它的名字（读屏念、打字跳行）。
type treeItem struct {
	key   app.FileKey
	label string
}

// treeWhat 是整棵树画成什么样由什么定：第几版的行，在不在筛选，按不按状态给名字上色。没变，哪一行都不用重看。
type treeWhat struct {
	rows      int
	filtering bool
	plain     bool
}

// treePress 是树上最近一次按下：选中的行要等真的按着拖才拖得走，单击和双击、点和回车在这里分。
type treePress struct {
	down    bool // 还按着
	chosen  bool // 按下之前这一行就选中了
	twice   bool // 双击的第二下：打开过了，松开时不再当单击
	dragged bool // 拖着选了别的行：松开时不打开
}

// view 建列表、吸顶栈，没有匹配的文件时是一句话。
func (t *fileTree) view() {
	t.mounted = map[app.FileKey]wui.ListRow{}
	t.what = read(func() treeWhat {
		return treeWhat{rows: t.tree.TreeRowsVersion(), filtering: t.tree.Filtering(), plain: t.win.Settings().TreeNoStatusColors}
	})
	items := wui.NewMemoFunc(func() []treeItem {
		t.what.Get()
		t.rows = t.tree.TreeRows()
		out := make([]treeItem, len(t.rows))
		for i, tr := range t.rows {
			out[i] = treeItem{tr.Key(), t.label(tr)}
		}
		return out
	}, slices.Equal)
	wui.Show(func() bool { return len(items.Get()) == 0 && t.what.Get().filtering }, func() {
		message(iconSearch, i18n.T("没有匹配的文件"), "", style.Palette.TextMuted)
	}, func() {
		t.listView(items)
	})
	when(t.tree.TreeTruncated, func() {
		wui.Text(i18n.Tf("匹配太多，只显示前 %d 个", files.FilterCap)).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), style.Padding(4, 12), style.NoShrink(true))
	})
}

// label 是一行的名字。
func (t *fileTree) label(tr app.TreeRow) string {
	switch e := t.wsp.Tree.Edit; {
	case tr.Edit && e != nil:
		return e.Label()
	case tr.Root:
		return i18n.Tf("%s（仓库）", tr.Repo.Name) // 名字在前：打字跳到仓库行
	case tr.Note != "":
		return tr.Note
	}
	return tr.FindLabel() // 合并行念 "internal / ui"；去掉开头的点，打 git 跳到 .gitignore
}

func (t *fileTree) listView(items *wui.Memo[[]treeItem]) {
	ws := wsOf(t.win, t.wsp)
	ws.tree = t
	wui.OnCleanup(func() {
		if ws.tree == t {
			ws.tree = nil
		}
	})
	t.scroll = &uikit.SideScroll{S: ws.scroll(app.ListFiles)}
	t.sel = wui.NewSignal(t.keyAt(t.wsp.Tree.Sel))
	t.guides = read(t.guidesNow)
	t.dragging = wui.NewSignal(false)
	t.lk = newListLook(t.win.Settings())
	chosen := t.tree.TreeSelection()

	c := wui.Current()
	box := wui.Themed(func() *wui.Theme { // 吸顶栈叠在列表上面；行的提示比别处出得早一点
		th := *c.Theme()
		th.TooltipDelay = treeTipDelay
		return &th
	}).Style(style.Background(style.Transparent), style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip))
	box.Children(func() {
		t.list = wui.List(items, func(it treeItem) app.FileKey { return it.key }, t.row)
		// 右键不改选中：没选中的那行的菜单只对它（MenuRows），原来的多选留着
		t.list.SelectMany(chosen).Select(t.sel).DragSelect().MenuKeepsSelection().RowLabel(func(it treeItem) string { return it.label })
		lookList(t.lk, t.list, true).Style(style.Grow(1), style.MinHeight(0), style.PaddingY(treeListPad))
		t.pins = t.stickyStack()
	})
	t.scroll.Attach(box, t.list.Element, t.rowHeight)
	ctxMenu(t.list.Element, t.blankMenu)
	t.list.OnClick(t.tree.ClearTreeSel) // 点在行下面的空白处
	t.list.OnActivate(t.activate)
	t.keys()

	// 光标两边对着走：用户点、按键挪的写回 Tree.Sel；应用自己挪的（显示到某个文件、行增减了）下一次跳时给列表。
	mods := wui.Current().Modifiers
	t.list.OnChange(func() {
		t.takeSel()
		t.tree.TreeListChanged(mods()) // ⇧点时锚点可能是应用记的
	})
	wui.Watch(t.sel.Get, func(_, _ app.FileKey) { t.takeSel() })
	onBeat(func() {
		t.sel.Set(t.keyAt(t.wsp.Tree.Sel))
		t.tree.NoteTreeFocus(t.list.Focused())
	})
	listReqs(t.focus.TakeListReq, app.ListFiles, t.list)
	takeFocus(t.list.Element, func() bool { return t.focus.TakeFocus(app.FocusFiles) })
}

// treeListPad 是列表上下的留白。
const treeListPad = 2

// keyAt 是第 i 行的键，没有那一行是零值（哪一行也不是）。
func (t *fileTree) keyAt(i int) app.FileKey {
	if tr, ok := t.tree.TreeRowAt(i); ok {
		return tr.Key()
	}
	return app.FileKey{}
}

// takeSel 把列表的光标写回应用。
func (t *fileTree) takeSel() {
	k, at := t.sel.Peek(), t.app.ListSel(app.ListFiles, nil)
	if t.keyAt(*at) != k {
		*at = t.index(k)
	}
}

// index 是键为 k 的那一行现在的行号，没有是 -1。
func (t *fileTree) index(k app.FileKey) int {
	rows := t.tree.TreeRows()
	if r, ok := t.mounted[k]; ok {
		if i := wui.Untrack(r.Index); i < len(rows) && rows[i].Key() == k {
			return i
		}
	}
	return slices.IndexFunc(rows, func(tr app.TreeRow) bool { return tr.Key() == k })
}

// activate 是双击或回车：文件固定打开，子模块打开，回车在目录 / 仓库行上展开收起。目录 / 仓库行不认双击
// （VS Code、Zed 也是）：每一下单击都展开 / 收起，双击就是切两次。
func (t *fileTree) activate(it treeItem) {
	if tr, ok := t.tree.TreeRowAt(t.index(it.key)); ok && !(t.press.down && tr.Dir) {
		t.press.twice = t.press.down
		t.tree.ClickTreeRow(true, false)
	}
}

// keys 登记键盘在文件树上时的键。从注册表读（keybindings.json 改过的跟着变）；⏎ 是列表自己的（activate），
// tree.open 改成别的键时两个都能用。正在输入名字时都归输入框。
func (t *fileTree) keys() {
	on := func(id string, fn func()) {
		if mods, key, ok := app.KeyOf(id); ok {
			t.onKey(mods, key, fn)
		}
	}
	on("tree.expand", t.tree.TreeRight)
	on("tree.collapse", t.tree.TreeLeft)
	on("tree.open", func() { t.tree.ClickTreeRow(true, false) })
	on("tree.rename", t.tree.RenameChosen)
	on("tree.trash", t.tree.TrashChosen)
	on("tree.openSide", t.tree.OpenSideChosen)
	on("tree.quickLook", t.tree.QuickLookChosen)
	on("tree.duplicate", t.tree.DuplicateChosen) // 有菜单栏时 ⌘D 先是终端分屏，RunKey 分派到 tree.duplicate
	edit := map[string]func(){"tree.copy": t.tree.CopyChosen, "tree.paste": t.tree.PasteChosen, "tree.undoKey": func() { t.tree.UndoFile() }}
	for id, fn := range edit {
		on(id, fn)
	}
	t.onKey(wui.Cmd, wui.KeyA, t.tree.ChooseAllTree)
	t.list.OnKey(func(ev wui.KeyEvent) bool {
		if ev.Mods != 0 || ev.Key != wui.KeyEscape || t.wsp.Tree.Edit != nil || t.wsp.Tree.Chosen.PeekLen() < 2 {
			return false
		}
		t.tree.ClearTreeChosen()
		return true
	})
	// 菜单栏"编辑"的拷贝 / 粘贴 / 全选 / 撤销只在窗口里有这个键的快捷键时才亮着：键盘在树上时登记一份，
	// 选了那一项（窗口里按 ⌘C 也是它先接走）照样落到上面那几个。
	editing := read(func() bool { return t.wsp.Tree.Edit != nil })
	wui.Show(func() bool { return t.list.Focused() && !editing.Get() }, func() {
		for id, fn := range edit {
			if mods, key, ok := app.KeyOf(id); ok {
				wui.Shortcut(mods, key, fn)
			}
		}
		wui.Shortcut(wui.Cmd, wui.KeyA, t.tree.ChooseAllTree)
	})
}

// onKey 在键盘在文件树上、没在输入名字时接 mods+key。
func (t *fileTree) onKey(mods wui.Modifiers, key wui.Key, fn func()) {
	t.list.OnKey(func(ev wui.KeyEvent) bool {
		if ev.Mods != mods || ev.Key != key || t.wsp.Tree.Edit != nil {
			return false
		}
		fn()
		return true
	})
}

// blankMenu 是文件树空白处的右键菜单。
func (t *fileTree) blankMenu(m menu) {
	act := t.tree
	m.Item(i18n.T("显示被忽略的文件")).Checked(t.win.Settings().ShowIgnored).Do(act.ToggleShowIgnored)
	m.Item(i18n.T("收起所有目录")).Do(act.CollapseAll)
	m.Item(i18n.T("展开所有仓库有改动的目录")).Disabled(!slices.ContainsFunc(t.wsp.Repos, app.HasChanges)).Do(act.ExpandAllChanged)
	m.Separator()
	undo := i18n.T("撤销上次文件操作")
	if l := act.FileUndoLabel(); l != "" {
		undo = i18n.Tf("撤销：%s", l)
	}
	shortcut(m.Item(undo), "tree.undoKey").Disabled(!act.CanUndoFile()).Do(func() { act.UndoFile() })
}

// rowMenu 是 tr 那一行的右键菜单，seg 是右键的那一段（合并行里的一段，或者整行就是 tr.Row）。选了好几行、右键的是
// 其中一行时对选中的全部；右键没选中的行不改选中（VS Code 也是），菜单只对它。pinned 是吸顶栈里的那一行：只对它自己。
func (t *fileTree) rowMenu(m menu, tr app.TreeRow, seg files.Row, pinned bool) {
	if !pinned {
		if rows := t.tree.MenuRows(tr); len(rows) > 1 {
			t.menus.chosenMenu(m, tr.At(seg), rows)
			return
		}
	}
	if tr.Root {
		t.menus.repoMenu(m, tr.Repo, true)
		return
	}
	t.menus.fileMenu(m, tr.Repo, seg)
}

// treeRowVM 是画一行要的：应用给的那一行，加上树的设置。
type treeRowVM struct {
	app.TreeRow
	link      string // 符号链接指到哪（悬停说），不是链接是空的
	filtering bool
	plain     bool // 不按 git 状态给名字上色
}

func (v *treeRowVM) same(w *treeRowVM) bool {
	if v.Repo != w.Repo {
		return false
	}
	a, b := *v, *w
	a.TreeRow, b.TreeRow = a.TreeRow.Shape(), b.TreeRow.Shape()
	return reflect.DeepEqual(a, b)
}

// rowVM 跟着键为 k 的那一行，index 是它现在的行号（绑定里读）。行刚增减、行号还没跟上的那一下留着原来的。
func (t *fileTree) rowVM(k app.FileKey, index func() int) *wui.Memo[*treeRowVM] {
	last := &treeRowVM{}
	return wui.NewMemoFunc(func() *treeRowVM {
		w, i := t.what.Get(), index()
		if i < 0 || i >= len(t.rows) || t.rows[i].Key() != k {
			return last
		}
		v := &treeRowVM{TreeRow: t.rows[i], filtering: w.filtering, plain: w.plain}
		if !v.Root && v.Note == "" && !v.Edit {
			if l, ok := app.FilesOf(v.Repo).Link(v.Path); ok {
				v.link = app.LinkTip(l)
			}
		}
		last = v
		return v
	}, (*treeRowVM).same)
}

// treeGuides 是画缩进参考线要的：画不画（设置开着、没在筛选），选中那行的上一级（那一级的线用淡字色）。
type treeGuides struct {
	on     bool
	repo   *app.Repo
	parent string // 选中行的上一级目录（仓库内路径，"" 是仓库根）
	level  int    // 上一级的深度（0 是仓库行），-1 为没有选中行
}

func (t *fileTree) guidesNow() treeGuides {
	g := treeGuides{on: !t.win.Settings().TreeNoGuides && !t.tree.Filtering(), level: -1}
	if tr, ok := t.tree.TreeRowAt(t.wsp.Tree.Sel); ok && !tr.Root && tr.Note == "" && !tr.Edit {
		top := tr.Path
		if len(tr.Chain) > 0 {
			top = tr.Chain[0]
		}
		g.repo, g.parent, g.level = tr.Repo, files.DirOf(top), tr.Depth-1
	}
	return g
}

// lit 是 tr 那一行上哪一级的线要亮着（选中行的上一级），没有是 -1。
func (g treeGuides) lit(tr app.TreeRow) int {
	if g.repo == tr.Repo && (g.parent == "" || files.Under(tr.Path, g.parent) && tr.Path != g.parent) {
		return g.level
	}
	return -1
}
