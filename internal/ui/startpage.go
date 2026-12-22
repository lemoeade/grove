package ui

import (
	"path"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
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

// startItem 是起始页上能点的一行，也是它的键，只认是哪一行：会变的（状态字母、还有几个、快捷键）画的时候现读，
// 不放进来，不然刷新一次整行重做，键盘就不在上面了。
type startItem struct {
	kind  startKind
	r     *app.Repo
	group git.Kind // 有改动的文件在哪一组：同一个文件可以既有暂存又有未暂存的改动
	rel   string   // 文件；命令的 id
}

type startKind uint8

const (
	startNone startKind = iota
	startChange
	startMore
	startFileRow
	startCommand
)

// startPage 是没打开文件时编辑区的起始页。顶上工作区名和所有仓库的总况；下面三块：打开、搜索、新建这几个命令（右边是快捷键）、
// 最近打开的文件（点了打开）、有改动的文件（按仓库，每个仓库最多 5 个，点了开 Diff）。后两块没东西就不出。
//
// 行是按钮：Tab 进来，↑↓ 在行间走（到头停住），⏎ / 空格打开。
func startPage(win *app.Window, wsp *app.Workspace, actApp areaActs, actEd app.EdMod, actPalette app.PaletteMod) {
	when(func() bool { return winOf(win).bareStart }, func() { wui.Box().Style(s.Grow(1)) }, func() {
		p := &startView{set: win.Settings(), wsp: wsp, app: actApp, ed: actEd, focus: wui.NewSignal(startItem{})}
		p.cmds = readList(func() []startItem { return startCommandsOf(win.Lay.BottomBar) })
		p.recent = readList(func() []startItem { return startRecentOf(win.Shared.Recent, actPalette.RepoOfPath) })
		p.changes = readList(func() []startItem { return startChangesOf(wsp.Repos) })
		p.page()
	})
}

// startView 是一张起始页：三块各有哪些行，和键盘在哪一行上。
type startView struct {
	set                   *workspace.Settings
	wsp                   *app.Workspace
	app                   areaActs
	ed                    app.EdMod
	cmds, recent, changes *wui.Memo[[]startItem]
	focus                 *wui.Signal[startItem]
}

func (p *startView) page() {
	muted := theme().TextMuted
	page := wui.ScrollView().Style(s.Grow(1), s.MinHeight(0))
	page.OnShortcut(0, wui.KeyDown, func() { p.step(1) }).OnShortcut(0, wui.KeyUp, func() { p.step(-1) })
	page.Children(func() {
		wui.Row().Style(s.Justify(s.Center), s.Padding(36, 32, 28)).Children(func() {
			wui.Column().Style(s.Gap(22), s.MaxWidth(620), s.Grow(1), s.MinWidth(0)).Children(func() {
				wui.Column().Style(s.Gap(4)).Children(func() {
					wui.Text(read(p.wsp.WsName)).Style(s.FontSize(headFont), s.FontWeight(650), s.SingleLine(true))
					wui.Text(read(func() string { return reposSummary(p.wsp.Repos).line() })).Style(s.FontSize(noteFont), s.TextColor(muted), s.SingleLine(true))
				})
				startSection(i18n.T("开始"), p.cmds, func() { p.rows(p.cmds) })
				startSection(i18n.T("最近打开"), p.recent, func() { p.rows(p.recent) })
				startSection(i18n.T("有改动的文件"), p.changes, p.changesOfRepos)
			})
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
			wui.Text(title).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(t.TextMuted), s.Padding(0, 4))
			wui.Column().Style(s.Radius(cardRadius), s.Padding(4), s.Background(toolFill(t, 0.035)), s.BorderWidth(1), s.BorderColor(t.Border.Alpha(0.55))).Children(body)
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

func startRecentOf(recent []string, repoOfPath func(abs string) (*app.Repo, string)) (out []startItem) {
	for _, abs := range recent {
		if r, rel := repoOfPath(abs); r != nil {
			if out = append(out, startItem{kind: startFileRow, r: r, rel: rel}); len(out) == startRecentMax {
				break
			}
		}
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
		when(func() bool { return len(p.wsp.Repos) > 1 }, func() {
			wui.Row().Style(s.Height(26), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
				wui.Text(read(func() string { return r.Name })).Style(s.FontSize(bodyFont), s.FontWeight(600), s.SingleLine(true))
				wui.Icon(iconBranch).Style(s.FontSize(iconInline), s.TextColor(t.TextMuted))
				wui.Text(read(func() string { return r.Status.Branch })).Style(small, s.Ellipsis("…"), s.MinWidth(0))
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
		b.Style(s.Height(28), s.Padding(0, 8), s.Gap(8), s.Radius(ctlRadius), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			if b.Focused() {
				return s.Background(toolFill(t, 0.1))
			}
			return s.Hover(s.Background(toolFill(t, 0.07)))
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
	}
}

func (p *startView) row(it startItem) {
	t := theme()
	small := s.Of(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true))
	switch it.kind {
	case startChange:
		p.indent()
		startFile(p.set, it.rel)
		remake(func() byte { ch, _ := startChangeOf(it); return ch.Code }, func(code byte) { codeLetter(code, nil) })
	case startMore:
		p.indent()
		wui.Text(read(func() string { return p.label(it) })).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted))
	case startFileRow:
		startFile(p.set, it.rel)
		wui.Text(it.r.Name).Style(small, s.NoShrink(true))
	case startCommand:
		i := slices.IndexFunc(startCommands, func(c startCmd) bool { return c.id == it.rel })
		wui.Icon(startCommands[i].ic).Style(s.FontSize(iconRow), s.TextColor(t.TextMuted), s.NoShrink(true))
		wui.Text(p.label(it)).Style(s.FontSize(bodyFont), s.SingleLine(true), s.NoShrink(true))
		wui.Spacer()
		wui.Text(read(func() string { return app.KeyText(it.rel) })).Style(small)
	}
}

// indent 是有改动的文件前面空的那一格：写着仓库标题时，文件比标题缩进一点。
func (p *startView) indent() {
	when(func() bool { return len(p.wsp.Repos) > 1 }, func() { wui.Box().Style(s.Width(14), s.NoShrink(true)) })
}

// startFile 是一行里的文件：图标、文件名，后面灰的目录。
func startFile(set *workspace.Settings, rel string) {
	clean := strings.TrimSuffix(rel, "/") // 未跟踪的目录是 "store/"：名字写 "store/"，目录是它上面那层
	name := path.Base(clean)
	if clean != rel {
		folderGlyph(set, []string{name}, false, false, nil).Style(s.NoShrink(true))
		name += "/"
	} else {
		fileGlyph(set, rel, nil).Style(s.NoShrink(true))
	}
	wui.Text(name).Style(s.FontSize(bodyFont), s.SingleLine(true), s.NoShrink(true))
	if dir := path.Dir(clean); dir != "." {
		wui.Text(dir).Style(s.FontSize(noteFont), s.TextColor(theme().TextMuted), oneLine())
	}
	wui.Spacer()
}
