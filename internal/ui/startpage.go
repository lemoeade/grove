package ui

import (
	"path"
	"slices"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

const (
	startChangesMax = 5 // 每个仓库最多列几个有改动的文件
	startRecentMax  = 8 // 最近打开最多列几个
)

type startCmd struct {
	id string
	ic *wui.SVG
}

// startCommands 是起始页最上面那几行，都是命令：名字、快捷键、能不能用照命令表。
var startCommands = []startCmd{
	{"file.quickOpen", iconFiles},
	{"view.search", iconSearch},
	{"file.new", iconFilePlus},
	{"file.open", iconFilePen},
	{"file.openFolder", iconFolder},
	{"view.bottom", iconTerminal},
}

// emptyCommands 是空工作区的主区里那几种打开的办法，也是命令。
var emptyCommands = []startCmd{
	{"file.openFolder", iconFolder},
	{"file.openWsFile", iconLayers},
	{"file.open", iconFilePen},
	{"repo.clone", iconPull},
}

// startItem 是起始页上能点的一行，也是它的键，只认是哪一行：会变的（状态字母、还有几个、快捷键）画的时候现读，
// 不放进来，不然刷新一次整行重做，键盘就不在上面了。
type startItem struct {
	kind  startKind
	r     *app.Repo
	group git.Kind // 有改动的文件在哪一组：同一个文件可以既有暂存又有未暂存的改动
	rel   string   // 文件；命令的 id；最近的工作区的路径
}

type startKind uint8

const (
	startNone startKind = iota
	startChange
	startMore
	startFileRow
	startCommand
	startSpace
)

// startPage 是没打开文件时编辑区的起始页。顶上工作区名和所有仓库的总况；下面三块：打开、搜索、新建这几个命令（右边是快捷键）、
// 最近打开的文件（点了打开）、有改动的文件（按仓库，每个仓库最多 5 个，点了开 Diff）。后两块没东西就不出。
//
// 行是按钮：Tab 进来，↑↓ 在行间走（到头停住），⏎ / 空格打开。
func startPage(win *app.Window, wsp *app.Workspace, actApp areaActs, actEd app.EdMod, actPalette app.PaletteMod) {
	when(func() bool { return winOf(win).bareStart }, func() { wui.Box().Style(s.Grow(1)) }, func() {
		p := &startView{set: win.Settings, wsp: wsp, app: actApp, ed: actEd, ids: startCommands, focus: wui.NewSignal(startItem{})}
		p.cmds = readList(func() []startItem { return startCommandsOf(win.Lay.BottomBar) })
		p.recent = readList(func() []startItem { return startRecentOf(actPalette.RecentFiles()) })
		p.changes = readList(func() []startItem { return startChangesOf(wsp.Repos) })
		p.page()
	})
}

// emptyPage 是空工作区（第一次用、⇧⌘N 新开的窗口，或最近的都打不开了）的主区，和起始页一个样子：几种打开的办法、最近的工作区。
// 整个窗口只有这里写"没有打开的工作区"。磁盘上找不到的工作区也列着，灰的，写着在哪：硬盘接回来就能点。
// 正在克隆时换成它的进度（clonePage）：克隆好了就在这里打开。
func emptyPage(net *app.NetJobs, actApp areaActs, actSpace app.SpaceMod, actOps app.OpsMod) {
	when(func() bool { return len(net.Clones) > 0 }, func() { clonePage(net, actOps.CancelClone) }, func() { openPage(actApp, actSpace) })
}

// openPage 是空工作区的主区里那一栏：几种打开的办法、最近的工作区。
func openPage(actApp areaActs, actSpace app.SpaceMod) {
	p := &startView{app: actApp, space: actSpace, ids: emptyCommands, focus: wui.NewSignal(startItem{})}
	p.cmds = readList(func() (out []startItem) {
		for _, c := range emptyCommands {
			out = append(out, startItem{kind: startCommand, rel: c.id})
		}
		return out
	})
	p.recent = readList(func() (out []startItem) {
		for _, w := range actSpace.RecentWorkspaces() {
			out = append(out, startItem{kind: startSpace, rel: w.Path})
		}
		return out
	})
	p.changes = readList(func() []startItem { return nil })
	p.frame(func() {
		wui.Text(i18n.T("没有打开的工作区")).Style(s.FontSize(headFont), s.FontWeight(600), s.SingleLine(true))
		startSection(i18n.T("打开"), p.cmds, func() { p.rows(p.cmds) })
		startSection(i18n.T("最近的工作区"), p.recent, func() { p.rows(p.recent) })
		wui.Text(i18n.T("也可以把文件夹拖进来")).Style(s.FontSize(noteFont), s.TextColor(faintInk(theme())))
	})
}

// startView 是一张起始页：三块各有哪些行，和键盘在哪一行上。
type startView struct {
	set                   func() *workspace.Settings
	wsp                   *app.Workspace
	app                   areaActs
	ed                    app.EdMod
	space                 app.SpaceMod // 空工作区的才有
	ids                   []startCmd
	cmds, recent, changes *wui.Memo[[]startItem]
	focus                 *wui.Signal[startItem]
}

// many 是工作区里不止一个仓库：只有一个时不写它的名字（标题栏上有）。
func (p *startView) many() bool { return len(p.wsp.Repos) > 1 }

func (p *startView) page() {
	muted := theme().TextMuted
	p.frame(func() {
		wui.Column().Style(s.Gap(4)).Children(func() {
			wui.Text(read(p.wsp.WsName)).Style(s.FontSize(headFont), s.FontWeight(600), s.SingleLine(true))
			wui.Text(read(func() string { return reposSummary(p.wsp.Repos).line() })).Style(s.FontSize(noteFont), s.TextColor(muted), s.SingleLine(true))
		})
		startSection(i18n.T("开始"), p.cmds, func() { p.rows(p.cmds) })
		startSection(i18n.T("最近打开"), p.recent, func() { p.rows(p.recent) })
		startSection(i18n.T("有改动的文件"), p.changes, p.changesOfRepos)
	})
}

// frame 是页的样子：居中的一栏，能滚，↑↓ 在行间走。
func (p *startView) frame(body func()) {
	page := wui.ScrollView().Style(s.Grow(1), s.MinHeight(0))
	page.OnShortcut(0, wui.KeyDown, func() { p.step(1) }).OnShortcut(0, wui.KeyUp, func() { p.step(-1) })
	page.Children(func() {
		wui.Row().Style(s.Justify(s.Center), s.Padding(24)).Children(func() {
			wui.Column().Style(s.Gap(24), s.MaxWidth(620), s.Grow(1), s.MinWidth(0)).Children(body)
		})
	})
}

// step 把键盘往下（d 为 1）或往上挪一行；还不在哪一行上时到第一行。
func (p *startView) step(d int) {
	all := slices.Concat(p.cmds.Peek(), p.recent.Peek(), p.changes.Peek())
	if len(all) == 0 {
		return
	}
	i := slices.Index(all, p.focus.Peek())
	p.focus.Set(all[min(max(i+d, 0), len(all)-1)])
}

// startSection 是起始页的一块：灰的小标题，下面一块圆角底，里面是 body 画的行；没有行时整块不出。
func startSection(title string, items *wui.Memo[[]startItem], body func()) {
	wui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		t := theme()
		wui.Column().Style(s.Gap(6)).Children(func() {
			wui.Text(title).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(t.TextMuted))
			groupCard().Style(s.Padding(4)).Children(body)
		})
	})
}

// startCommandsOf 是最上面那几行；底栏开着时不列"底栏"（那时点它是关掉）。
func startCommandsOf(bottom bool) (out []startItem) {
	for _, c := range startCommands {
		if c.id == "view.bottom" && bottom {
			continue
		}
		out = append(out, startItem{kind: startCommand, rel: c.id})
	}
	return out
}

func startChangesOf(repos []*app.Repo) (out []startItem) {
	for _, r := range repos {
		if !r.Loaded || r.Err != nil || r.Status.Count == 0 {
			continue
		}
		chs := r.Status.Changes
		for _, ch := range chs[:min(startChangesMax, len(chs))] {
			out = append(out, startItem{kind: startChange, r: r, group: ch.Kind, rel: ch.Path})
		}
		if len(chs) > startChangesMax {
			out = append(out, startItem{kind: startMore, r: r})
		}
	}
	return out
}

func startRecentOf(recent []app.RecentFile) (out []startItem) {
	for _, f := range recent[:min(startRecentMax, len(recent))] {
		out = append(out, startItem{kind: startFileRow, r: f.Repo, rel: f.Rel})
	}
	return out
}

// changesOfRepos 是"有改动的文件"里的：一个仓库一行标题（名字、分支、总况），下面是它的文件。工作区只有一个仓库时不写标题：
// 名字、分支标题栏上有，总况就在页顶上。
func (p *startView) changesOfRepos() {
	t := theme()
	small := s.Of(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true))
	repos := wui.NewMemoFunc(func() (out []*app.Repo) {
		for _, it := range p.changes.Get() {
			if !slices.Contains(out, it.r) {
				out = append(out, it.r)
			}
		}
		return out
	}, slices.Equal)
	wui.For(repos, func(r *app.Repo) *app.Repo { return r }, func(r *app.Repo) {
		when(p.many, func() {
			wui.Row().Style(s.Height(sideHeadH), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
				wui.Text(read(func() string { return r.Name })).Style(s.FontSize(bodyFont), s.FontWeight(600), s.SingleLine(true))
				wui.Icon(iconBranch).Style(s.FontSize(iconInline), s.TextColor(t.TextMuted))
				wui.Text(read(r.HeadName)).Style(small, s.Ellipsis("…"), s.MinWidth(0))
				wui.Spacer()
				wui.Text(read(func() string { return changeSummary(r.Status) })).Style(small)
			})
		})
		p.rows(wui.NewMemoFunc(func() (out []startItem) {
			for _, it := range p.changes.Get() {
				if it.r == r {
					out = append(out, it)
				}
			}
			return out
		}, slices.Equal))
	})
}

// rows 画一块里能点的行：高 28，悬停淡底、有键盘时深一点的底，点了 / ⏎ 打开。
func (p *startView) rows(items *wui.Memo[[]startItem]) {
	t := theme()
	wui.For(items, func(it startItem) startItem { return it }, func(it startItem) {
		b := wui.ButtonBase().FocusBind(p.focus, it)
		b.Label(read(func() string { return p.label(it) })).OnClick(func() { p.open(it) })
		b.Style(s.Height(stripHeight), s.Padding(0, 8), s.Gap(8), s.Radius(ctlRadius), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			if b.Focused() {
				return s.Background(gray(t, grayOn))
			}
			return s.Hover(s.Background(gray(t, grayRow)))
		}))
		b.Children(func() { p.row(it) })
	})
}

// label 是一行在辅助功能和测试里的名字。
func (p *startView) label(it startItem) string {
	switch it.kind {
	case startMore:
		return i18n.Tn("还有 %d 个…", len(it.r.Status.Changes)-startChangesMax)
	case startCommand:
		return i18n.T(app.Find(it.rel).Title)
	case startSpace:
		return i18n.Tf("打开工作区 %s", app.WsName(it.rel))
	}
	return repo.Path(p.wsp.Repos, it.r.Name, it.rel)
}

// startChangeOf 是有改动的文件那一行现在的改动；列表刚换掉时可能已经没有了。
func startChangeOf(it startItem) (git.Change, bool) {
	for _, ch := range it.r.Status.Changes {
		if ch.Path == it.rel && ch.Kind == it.group {
			return ch, true
		}
	}
	return git.Change{}, false
}

func (p *startView) open(it startItem) {
	switch it.kind {
	case startChange:
		if ch, ok := startChangeOf(it); ok {
			p.app.UseRepo(it.r)
			p.ed.OpenDiff(it.r, ch, true)
		}
	case startMore:
		p.app.UseRepo(it.r)
		p.ed.ShowSidebar(workspace.ModeGit)
	case startFileRow:
		p.ed.OpenFile(it.r, it.rel, true)
	case startCommand:
		p.app.Exec(it.rel)
	case startSpace:
		if !p.gone(it) {
			p.space.OpenWorkspace(it.rel)
		}
	}
}

// gone 是最近的工作区那一行现在磁盘上找不到。
func (p *startView) gone(it startItem) bool {
	return slices.Contains(p.space.RecentWorkspaces(), app.RecentWorkspace{Path: it.rel, Gone: true})
}

func (p *startView) row(it startItem) {
	t := theme()
	small := s.Of(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true))
	switch it.kind {
	case startChange:
		p.indent()
		remake(func() git.Change { ch, _ := startChangeOf(it); return ch }, func(ch git.Change) {
			if ch.Path == "" { // 列表马上换掉这一行
				return
			}
			changeLabel(p.set(), ch, nil, bodyFont, changeName(p.set, ch.Code, nil))
			codeLetter(ch.Code, nil)
		})
	case startMore:
		p.indent()
		wui.Text(read(func() string { return p.label(it) })).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted))
	case startFileRow:
		startFile(p.set(), it.rel)
		when(p.many, func() { wui.Text(it.r.Name).Style(small, s.NoShrink(true)) })
	case startCommand:
		startGlyph(p.ids[slices.IndexFunc(p.ids, func(c startCmd) bool { return c.id == it.rel })].ic)
		wui.Text(p.label(it)).Style(s.FontSize(bodyFont), s.SingleLine(true), s.NoShrink(true))
		wui.Spacer()
		wui.Text(read(func() string { return app.KeyText(it.rel) })).Style(small)
	case startSpace:
		gone := read(func() bool { return p.gone(it) })
		startGlyph(spaceIcon(it.rel))
		wui.Text(app.WsName(it.rel)).Style(s.FontSize(bodyFont), s.SingleLine(true), s.NoShrink(true), s.Dynamic(func() s.Attr {
			if gone.Get() {
				return s.TextColor(offInk(t))
			}
			return s.TextColor(t.Text)
		}))
		wui.Text(read(func() string {
			if p.gone(it) {
				return i18n.Tf("找不到 %s", files.Tilde(it.rel))
			}
			return app.WsDir(it.rel)
		})).Style(small, oneLine())
		wui.Spacer()
	}
}

// startGlyph 是一行前面的图标，占的地方和文件图标一样宽，字对齐。
func startGlyph(ic *wui.SVG) {
	wui.Row().Style(s.Width(iconTool), s.NoShrink(true), s.Justify(s.Center)).Children(func() {
		wui.Icon(ic).Style(s.FontSize(iconRow), s.TextColor(theme().TextMuted))
	})
}

// spaceIcon 是工作区 p 的图标：工作区文件，或者就是一个文件夹。
func spaceIcon(p string) *wui.SVG {
	if path.Ext(p) == ".code-workspace" {
		return iconLayers
	}
	return iconFolder
}

// indent 是有改动的文件前面空的那一格：写着仓库标题时，文件比标题缩进一点。
func (p *startView) indent() {
	when(p.many, func() { wui.Box().Style(s.Width(14), s.NoShrink(true)) })
}

// startFile 是"最近的文件"里的一行：图标、文件名，后面灰的目录。
func startFile(set *workspace.Settings, rel string) {
	fileGlyphSize(set, rel, nil, false, iconTool).Style(s.NoShrink(true))
	wui.Text(path.Base(rel)).Style(s.FontSize(bodyFont), s.SingleLine(true), s.NoShrink(true))
	if dir := path.Dir(rel); dir != "." {
		wui.Text(dir).Style(s.FontSize(noteFont), s.TextColor(theme().TextMuted), oneLine())
	}
	wui.Spacer()
}
