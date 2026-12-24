package ui

import (
	"cmp"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 标签种类（docs.Kind）决定的东西都在这里：内容用哪种视图、图标、标签条右端的按钮、状态栏那一条、diff 比的是哪两边、
// 内容上面按种类的那条说明。别的文件不问 d.Kind，用 docs 的 IsFile、IsTerm、TextTab 这些（docs/caps.go）；
// 加一种标签，ui 这边改的就是这个文件（internal/arch 的 kind-files 数着）。

func (m *area) contentOf(d *docs.Doc) contentKey {
	k := contentKey{d: d}
	switch {
	case d == nil && m.wsp.WsPath == "":
		k.view = viewNoWorkspace
	case d == nil && len(m.wsp.Repos) == 0:
		k.view = viewNoRepos
	case d == nil:
		k.view = viewStart
	case d.IsChangeDiff():
		k.view = diffViewOf(d)
	case d.Kind == docs.ReplacePreview:
		k.view = viewReplace
	case d.Kind == docs.RefactorPreview:
		k.view = viewRefactor
	case d.Kind == docs.Compare:
		k.view = viewCompare
	case d.Kind == docs.Rebase:
		k.view = viewRebase
	case d.Kind == docs.Term:
		k.view = viewTerm
	case d.Kind == docs.MDPreview:
		k.view = viewSource
	default:
		k.view = fileViewOf(d)
	}
	if k.view == viewText {
		k.readOnly = d.ReadOnly()
	} else if d != nil {
		k.info = d.Info
		if k.view == viewGone {
			k.info = app.GoneWhy(d)
		}
	}
	return k
}

// compared 说明 diff 比较的是哪两边：状态栏写的字和悬停提示。
type compared struct{ label, tip string }

// comparedOf 是标签 d 的那一项；写在两栏上面的（namesShown）这里不再写。看一次提交时宽的状态栏（full）接着写它的标题。
func comparedOf(repoOf func(d *docs.Doc) *app.Repo, d *docs.Doc, full bool) compared {
	if namesShown(d) {
		return compared{}
	}
	label, tip := compareLabel(d.Change)
	if ch := d.Change; d.Kind == docs.Diff && ch.Kind == git.InCommit && !ch.Range {
		if r := repoOf(d); r != nil {
			if title := app.CommitTitle(r, ch.Commit); title != "" {
				if tip = label + "\n" + title; full {
					label = git.Short(ch.Commit) + " · " + title
				}
			}
		}
	}
	switch d.Kind {
	case docs.ReplacePreview:
		label = i18n.T("现在 ↔ 替换后")
	case docs.RefactorPreview:
		label = i18n.T("现在 ↔ 重构后")
	case docs.Compare:
		right := app.CompareRight(d)
		label, tip = i18n.T("文件 ↔ 文件"), d.Abs+"\n↔ "+right
		if d.Snapshot != 0 {
			label = i18n.T("本地历史 ↔ 工作区")
		}
		if right == "" {
			label, tip = i18n.T("文件 ↔ 剪贴板"), d.Abs+"\n↔ "+i18n.T("剪贴板")
		}
	}
	tip = cmp.Or(tip, label)
	if d.Change.Kind == git.Conflict && d.Change.Code == 'S' {
		tip += "\n" + stagesTip(repoOf(d))
	}
	return compared{label, tip}
}

// docKindIcon 是标签种类的图标：Diff、比较、历史版本、终端、搜索、设置、替换 / 重构预览、变基、预览（Markdown、SVG，就地的和旁边的）各有一个；
// 文件为 nil（按名字上色，fileGlyph）。标签、打开的编辑器那一行和标题栏的面包屑用同一个。
func docKindIcon(d *docs.Doc) *wui.SVG {
	if d.Previewing() {
		return iconEye
	}
	switch d.Kind {
	case docs.Diff, docs.Compare:
		return iconDiff
	case docs.Version:
		return iconHistory
	case docs.TermText, docs.Term:
		return iconTerminal
	case docs.SearchDoc:
		return iconSearchDoc
	case docs.SettingsDoc:
		return iconSettings
	case docs.ReplacePreview, docs.RefactorPreview:
		return iconReplace
	case docs.Rebase:
		return iconRebase
	case docs.MDPreview:
		return iconEye
	}
	return nil
}

// docStateOf 是状态栏上标签的状态那一项：按标签种类写的（只读 · 终端输出、跟着源文件…），文件和 Diff 写存没存、能不能改
// （和 HEAD 比改没改，标签名的颜色和行号旁的条已经说了）。
func docStateOf(d *docs.Doc) docState {
	unsaved := docState{text: app.KeyHint("file.save", "未保存 · %s", "未保存"), warn: true}
	switch d.Kind {
	case docs.Version:
		return docState{text: i18n.Tf("只读 · 提交 %s", git.Short(d.Commit))}
	case docs.TermText:
		return docState{text: i18n.T("只读 · 终端输出")}
	case docs.SearchDoc:
		return docState{text: i18n.T("只读 · 搜索结果")}
	case docs.ReplacePreview:
		return docState{text: i18n.T("只读 · 没有写盘")}
	case docs.RefactorPreview:
		return docState{text: i18n.T("只读 · 按“应用改动”之前什么都没改")}
	case docs.MDPreview:
		return docState{text: app.KeyHint("view.markdownSidePreview", "跟着源文件 · %s 关掉", "跟着源文件")}
	case docs.Term: // 标签和面包屑上写着了
		return docState{}
	case docs.Rebase:
		return docState{text: i18n.Tf("交互式变基 · %s", app.RebaseSummary(d))}
	case docs.SettingsDoc:
		if d.Modified() {
			return docState{text: app.KeyHint("file.save", "没应用 · %s", "没应用"), warn: true}
		}
		return docState{text: i18n.T("和现在的设置一样")}
	}
	switch {
	case app.DiffDirty(d):
		return unsaved
	case d.DiffModel != nil && !app.DiffEditable(d): // 比的是哪两边，旁边那项（comparedOf）说了
		return docState{text: i18n.T("只读"), tip: app.DiffLocked(d)}
	case d.Locked: // 跳到仓库外的定义：硬性只读
		return docState{text: i18n.T("只读 · 不在工作区的仓库里"), tip: i18n.T("跳到定义时打开的仓库外的文件；只能看、接着跳，不能改")}
	case d.Modified():
		return unsaved
	}
	return docState{}
}

// barKey 是当前标签决定标签条右端有哪些按钮的那些：变了就重摆。按钮灰不灰、开不开自己跟着。
type barKey struct {
	d             *docs.Doc
	kind          docs.Kind
	r             *app.Repo
	canPreview    bool
	preview, side bool // 就地预览着、旁边开着预览
	dirty         bool // 有没保存的改动
	changed       bool // 文件有没提交的改动
	noFile        bool // Diff 里删掉的文件、子模块：没有文件可开
	lines         bool // diff 是一行行的：有上 / 下一处改动、并排 / 统一（图片、子模块、空文件、出错的没有）
}

// canOpen 是一行行的 diff 后面还有“在编辑器中打开”（openTools），中间要一道竖线。
func (k barKey) canOpen() bool {
	switch k.kind {
	case docs.Diff:
		return k.r != nil && !k.noFile
	case docs.ReplacePreview:
		return k.r != nil
	}
	return k.kind == docs.Compare
}

func (m *area) barOf(d *docs.Doc) barKey {
	if d == nil {
		return barKey{}
	}
	r := m.ed.RepoOf(d)
	return barKey{d: d, kind: d.Kind, r: r, canPreview: d.CanPreview(), preview: d.Preview, side: m.ed.SidePreviewOf(d) != nil,
		dirty: d.Modified() || app.DiffDirty(d), changed: d.IsFile() && r != nil && app.ChangedIn(r, d.Rel) != 0,
		noFile: d.Change.Code == 'D' || d.Change.Sub != "", lines: d.DiffModel != nil && !d.DiffEmpty() || d.IsDiffView() && d.Loading && !docs.IsImage(d.Name())}
}

// barTools 是标签条右端当前标签的动作：预览、保存、这种标签自己的（终端的分屏、Diff 的 diffTools），最后是看 diff、在编辑器打开。
// 点别的组的这些按钮先把键盘换到那组，打开的东西也落在那组。
func (m *area) barTools(g *app.Group, k barKey) {
	d := k.d
	in := func(fn func()) func() { return func() { m.ed.FocusGroup(g); fn() } }
	m.previewTools(k, in)
	if k.dirty {
		iconButton(iconSave, app.Tip(i18n.T("保存（写回磁盘）"), "file.save"), func() { m.ed.Save(d) })
	}
	if k.kind == docs.Term {
		paneTools(m.term, func() (*app.Repo, *app.TermTab) { return m.term.TermTabOf(d) })
		iconButton(iconBottombar, i18n.T("挪回底栏"), func() { m.term.MoveTermToBottom(d) })
	}
	if k.lines {
		m.diffTools(d, in, k.canOpen())
	}
	m.openTools(k, in)
}

// previewTools 是 Markdown、SVG 的预览按钮。照 VS Code 的编辑器标题栏：Markdown 只放“在旁边打开预览”，就地预览（⇧⌘V）走快捷键和
// 菜单，已经在就地预览里时留一个回源码的按钮；SVG 没有旁边的预览，放就地预览的。
func (m *area) previewTools(k barKey, in func(func()) func()) {
	switch {
	case k.kind == docs.MDPreview:
		iconButton(iconCode, app.Tip(i18n.T("关掉旁边的预览，回到源文件"), "view.markdownSidePreview"), in(m.ed.ToggleSidePreview))
	case !k.canPreview:
	case k.preview:
		iconButton(iconCode, app.Tip(i18n.T("显示源码"), "view.markdownPreview"), in(m.md.TogglePreview))
	case docs.IsSVG(k.d.Name()):
		iconButton(iconEye, app.Tip(i18n.T("SVG 预览"), "view.markdownPreview"), in(m.md.TogglePreview))
	case !k.d.IsFile(): // 历史版本没有源文件可跟
	case k.side:
		iconButton(iconColumns, app.Tip(i18n.T("关掉旁边的预览"), "view.markdownSidePreview"), in(m.ed.ToggleSidePreview))
	default:
		iconButton(iconColumns, app.Tip(i18n.T("在旁边打开预览（左右并排，跟着编辑器滚）"), "view.markdownSidePreview"), in(m.ed.ToggleSidePreview))
	}
}

// openTools 是从这个标签去别处的按钮：文件去看 diff；Diff、比较、替换预览去编辑器里打开那个文件（或那个版本）。
func (m *area) openTools(k barKey, in func(func()) func()) {
	d, r := k.d, k.r
	diff, here := d.IsChangeDiff(), i18n.T("在编辑器中打开")
	switch {
	case k.changed:
		iconButton(iconDiff, i18n.T("查看它的 diff"), in(func() { m.ed.ShowDiffFor(r, d.Rel) }))
	case diff && d.Change.Work != "" && !k.noFile: // 审查工作树时没提交的：开它磁盘上的那个文件
		iconButton(iconFile, here, in(func() { m.ed.OpenPath(workPath(d.Change)) }))
	case diff && r != nil && d.Change.Kind == git.InCommit && !k.noFile:
		iconButton(iconFile, i18n.T("在编辑器里查看此版本"), in(func() { m.ed.OpenVersion(r, d.Change) }))
	case diff && r != nil && !k.noFile, k.kind == docs.ReplacePreview && r != nil:
		iconButton(iconFile, here, in(func() { m.ed.OpenFile(r, d.Rel, true) }))
	case k.kind == docs.Compare && d.Snapshot != 0: // 本地历史 ↔ 工作区
		iconButton(iconUndo, i18n.T("恢复到这一份"), in(func() { m.hist.RestoreSnapshot(d) }))
		iconButton(iconFile, here, in(func() { m.ed.OpenPath(app.CompareRight(d)) }))
	case k.kind == docs.Compare:
		iconButton(iconFile, i18n.T("在编辑器中打开左边的文件"), in(func() { m.tree.CompareLeft(d) }))
	}
}

// kindBar 是生成的文本标签内容上面的那一条：它是什么、从哪来、能对它做什么。
func (m *area) kindBar(d *docs.Doc) {
	switch d.Kind {
	case docs.TermText:
		termTextBar(m.term, d)
	case docs.SearchDoc:
		searchDocBar(m.search, d)
	case docs.SettingsDoc:
		settingsDocBar(m.prefs.RegenSettingsDoc, d)
	}
}
