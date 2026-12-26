package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是状态栏右边关于当前标签的几项（docBar，statusbar.go 摆进去）：忽有忽无的（notes：没保存、几处冲突……），
// 常在的（facts：光标位置、语言、缩进、换行、编码，diff 是第几处改动、加了删了几行、比的是哪两边），
// 和点语言 / 缩进 / 换行 / 编码弹的菜单（编码那几项也给只读打开时的编码条 encodingBar 用）。

// docItems 是状态栏右边关于当前标签的几项写的字；空着的那项不出。
type docItems struct {
	chord      string // 编辑器按了和弦的第一个键，在等第二个
	image      string // 宽 × 高
	hex        string // 十六进制：光标那个字节的偏移
	pos, label string // 光标位置；挤的时候写成 行:列，label 还是整句
	hunk       string // diff：第几处改动；挤的时候写成 i / n，hunkLabel 还是整句
	hunkLabel  string
	added      string // diff：+12、−3，是 0 的一边空着
	deleted    string
	sides      compared // diff 比的是哪两边
	lang       string
	indent     string
	eol        string
	eolMenu    bool
	enc        string
	encMenu    bool
	blame      string
	formatting string
	snippet    string
	conflicts  string
	extra      string // 终端的标题、退出码
	state      docState
}

// docState 是标签的状态那一项；warn 为加粗的正文色（没保存）。
type docState struct {
	text, tip string
	warn      bool
}

// chordWaiting 是按了组合键的第一下 c、等着第二下时状态栏写的。
func chordWaiting(c text.Binding) string {
	return i18n.Tf("%s，等第二个键…", app.KeysOf(c.Mods, c.Key))
}

// docItemsOf 读出标签 d 在状态栏上的几项。窄时按 fit 先省掉次要的（缩进、换行、编码，再是语言、blame），
// 状态一直在。
func docItemsOf(indentLabel func(d *docs.Doc) string, repoOf func(d *docs.Doc) *app.Repo, termTabOf func(d *docs.Doc) (*app.Repo, *app.TermTab), d *docs.Doc, fit statusFit) (it docItems) {
	if d == nil {
		return it
	}
	if c := d.Chord(); c.Key != 0 {
		it.chord = chordWaiting(c)
	}
	it.image = imageStatus(d)
	if d.Hex && d.Buf != nil { // 十六进制没有语言、缩进、换行、编码
		off := docs.HexOffset(d.CaretPos())
		it.hex = i18n.Tf("偏移 0x%X（%s）", off, docs.Grouped(off))
	} else if d.IsDiffView() {
		it.diff(repoOf, d, fit)
	} else if d.Previewing() { // 光标、缩进、换行、编码都是看不见的源码的；SVG 画着图，写的是宽 × 高
		if fit != statusTight && docs.IsMarkdown(d.Name()) {
			it.lang = d.Buf.LanguageName()
		}
	} else if d.Buf != nil {
		it.text(indentLabel, d, fit)
	}
	if b := app.BlameOf(d); fit != statusTight && b.Show && b.Blame != nil {
		it.blame = i18n.Tn("blame · %d 次提交", app.BlameCommits(b.Blame))
	}
	if langclient.FormatOf(d).Running {
		it.formatting = i18n.T("正在格式化…")
	}
	it.snippet = langclient.SnippetStatus(d)
	if n := len(d.ConflictBlocks()); n > 0 {
		it.conflicts = i18n.Tn("%d 处冲突", n)
	}
	it.extra = termStatus(termTabOf, d)
	it.state = docStateOf(d)
	return it
}

// diff 是 Diff、比较、替换和重构预览的那几项：第几处改动（还没走到第一处时是一共几处）、加了删了几行、比的是哪两边。
func (it *docItems) diff(repoOf func(d *docs.Doc) *app.Repo, d *docs.Doc, fit statusFit) {
	if cur, n, _ := app.HunkPos(d); n > 0 {
		it.hunkLabel = i18n.Tn("%d 处改动", n)
		if cur >= 0 {
			it.hunkLabel = i18n.Tf("第 %d / %d 处改动", cur+1, n)
		}
		it.hunk = it.hunkLabel
		if fit == statusTight {
			it.hunk = fmt.Sprintf("%d / %d", cur+1, n)
		}
	}
	if d.DiffModel != nil {
		added, deleted := d.DiffModel.Stats()
		if added > 0 {
			it.added = fmt.Sprintf("+%d", added)
		}
		if deleted > 0 {
			it.deleted = fmt.Sprintf("−%d", deleted)
		}
	}
	if fit != statusTight { // 标签名后面也写着
		it.sides = comparedOf(repoOf, d, fit == statusFull)
	}
}

// text 是有文字的标签的那几项：光标位置、语言、缩进、换行、编码。
func (it *docItems) text(indentLabel func(d *docs.Doc) string, d *docs.Doc, fit statusFit) {
	line, col, sels, chars := d.CursorInfo()
	it.label = i18n.Tf("行 %d，列 %d", line, col)
	switch {
	case sels > 1:
		it.label += i18n.Tf("（%d 处选中）", sels)
	case chars > 0:
		it.label += i18n.Tn("（选中 %d 字）", chars)
	}
	if fit == statusTight {
		it.pos = fmt.Sprintf("%d:%d", line, col)
		return
	}
	it.pos = it.label
	it.lang = cmp.Or(d.Buf.LanguageName(), i18n.T("纯文本"))
	if fit != statusFull {
		return
	}
	if d.IsFile() {
		it.indent = indentLabel(d)
	}
	if !d.Generated() { // 终端输出、搜索结果、设置的 JSON 没有换行符和编码
		it.eol, it.eolMenu = "LF", d.Editable()
		if d.Buf.LineEnding() == "\r\n" {
			it.eol = "CRLF"
		}
		it.enc, it.encMenu = d.Enc.Label(), d.WholeFile()
	}
}

// docBar 是状态栏右边关于当前标签的几项：it 是它们写的字，cur 是现在的标签（几个菜单点开时才看是哪个）。
type docBar struct {
	it  *wui.Memo[docItems]
	cur func() *docs.Doc
}

// docItem 摆一项：get 给的字空着就不出；press 是点得动的，more 给它加标签、提示、菜单。
func (b docBar) docItem(get func(it docItems) string, press bool, look style.Attr, more func(x wui.Element)) {
	text := func() string { return get(b.it.Get()) }
	wui.Show(func() bool { return text() != "" }, func() {
		x := statusItem(press)
		if more != nil {
			more(x)
		}
		x.Children(func() { statusText(text).Style(look) })
	})
}

// label 是一项的无障碍标签：format 里填它写的字。
func (b docBar) label(format string, get func(it docItems) string) func() string {
	return func() string { return i18n.Tf(format, get(b.it.Get())) }
}

// notes 是忽有忽无的几项：blame 开着、在格式化、在片段里跳、和弦按了一半、还有冲突、这个标签的状态（没保存、只读）。
// 摆在行列左边：来了走了只推更左边的，行列、语言、编码不动。
func (b docBar) notes(actHist app.HistMod, actOps app.OpsMod) {
	plain := style.Of()
	b.docItem(func(it docItems) string { return it.extra }, false, plain, nil)
	b.docItem(func(it docItems) string { return it.blame }, true, plain, func(x wui.Element) {
		x.Tooltip(app.Tip(i18n.T("关掉 blame 装订线"), "view.blame")).OnClick(actHist.ToggleBlame)
	})
	b.docItem(func(it docItems) string { return it.formatting }, false, plain, nil)
	b.docItem(func(it docItems) string { return it.snippet }, false, plain, func(x wui.Element) {
		x.Tooltip(i18n.T("在片段的跳位之间：Tab 下一个，⇧Tab 上一个，Esc 结束"))
	})
	b.docItem(func(it docItems) string { return it.chord }, false, statusUrgent(), nil)
	b.docItem(func(it docItems) string { return it.conflicts }, true, statusUrgent(), func(x wui.Element) {
		x.Label(i18n.T("下一处冲突")).Tooltip(app.Tip(i18n.T("下一处冲突"), "merge.next")).OnClick(func() { actOps.GoToConflict(b.cur(), 1) })
	})
	b.docItem(func(it docItems) string { return it.state.text }, false, style.Dynamic(func() style.Attr {
		if b.it.Get().state.warn {
			return statusUrgent()
		}
		return plain
	}), func(x wui.Element) { x.Tooltip(func() string { return b.it.Get().state.tip }) })
}

// facts 是常在的几项：光标位置（点了跳到行）、语言、缩进、换行、编码；diff 是第几处改动、加了删了几行、比的是哪两边。
func (b docBar) facts(exec func(id string), actEd app.EdMod, actRepos app.ReposMod) {
	t, plain := theme(), style.Of()
	b.docItem(func(it docItems) string { return it.image }, false, plain, nil)
	b.docItem(func(it docItems) string { return it.hex }, false, plain, nil)
	b.docItem(func(it docItems) string { return it.pos }, true, plain, func(x wui.Element) {
		x.Label(func() string { return b.it.Get().label }).Tooltip(app.Tip(i18n.T("跳到行…"), "edit.goToLine")).OnClick(func() { exec("edit.goToLine") })
	})
	b.docItem(func(it docItems) string { return it.hunk }, false, plain, func(x wui.Element) {
		x.Label(func() string { return b.it.Get().hunkLabel })
	})
	added, deleted := func() string { return b.it.Get().added }, func() string { return b.it.Get().deleted }
	wui.Show(func() bool { return added()+deleted() != "" }, func() {
		statusItem(false).Children(func() {
			wui.Show(func() bool { return added() != "" }, func() { statusText(added).Style(style.TextColor(t.Success)) })
			wui.Show(func() bool { return deleted() != "" }, func() { statusText(deleted).Style(style.TextColor(t.Danger)) })
		})
	})
	b.docItem(func(it docItems) string { return it.sides.label }, false, style.Of(style.Ellipsis("…"), style.MaxWidth(sidesMax)), func(x wui.Element) {
		x.Tooltip(func() string { return b.it.Get().sides.tip })
	})
	lang := func(it docItems) string { return it.lang }
	b.docItem(lang, true, plain, func(x wui.Element) {
		x.Label(b.label("语言 %s", lang)).Tooltip(i18n.T("按哪种语言高亮、缩进和注释；点开可以换一种"))
		menuButton(x, func(m menu) { languageMenu(actRepos, m, b.cur()) })
	})
	indent := func(it docItems) string { return it.indent }
	b.docItem(indent, true, plain, func(x wui.Element) {
		x.Label(b.label("缩进 %s", indent)).Tooltip(i18n.T("这个文件的缩进；点开可以换，或把缩进转成空格 / Tab"))
		menuButton(x, func(m menu) { indentMenu(actRepos, m, b.cur()) })
	})
	// 换行和编码只有能改的才点得开
	eol := func(menu bool) func(it docItems) string {
		return func(it docItems) string { return onlyIf(it.eolMenu == menu, it.eol) }
	}
	b.docItem(eol(true), true, plain, func(x wui.Element) {
		x.Label(b.label("换行 %s", eol(true))).Tooltip(i18n.T("换行符；点开可以换成 LF 或 CRLF，保存时按它写"))
		menuButton(x, func(m menu) { eolMenu(actEd, m, b.cur()) })
	})
	b.docItem(eol(false), false, plain, func(x wui.Element) { x.Tooltip(i18n.T("换行符")) })
	enc := func(menu bool) func(it docItems) string {
		return func(it docItems) string { return onlyIf(it.encMenu == menu, it.enc) }
	}
	b.docItem(enc(true), true, plain, func(x wui.Element) {
		x.Label(b.label("编码 %s", enc(true))).Tooltip(i18n.T("文件的编码；点开可以用别的编码重新打开"))
		menuButton(x, func(m menu) { encodingMenu(actEd, m, b.cur()) })
	})
	b.docItem(enc(false), false, plain, func(x wui.Element) { x.Tooltip(i18n.T("文件的编码；保存按同样的编码写回")) })
}

// onlyIf 是 ok 时的 s，不然为空。
func onlyIf(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}

// imageStatus 是图片、SVG 预览的宽 × 高（倍数在图片上面的工具栏里）：只看画布画着的（imgView.size）。底栏最大化时编辑区不画，
// 没画过的图片也不该为了状态栏在主线程上解码。
func imageStatus(d *docs.Doc) string {
	if sz := viewOf(d).img.size.Get(); sz.Width > 0 && (d.Image != nil || svgShown(d)) {
		return fmt.Sprintf("%.0f × %.0f", sz.Width, sz.Height)
	}
	return ""
}

// svgShown 是这个标签显示着 SVG 的预览（不是源码）。
func svgShown(d *docs.Doc) bool { return d.Previewing() && docs.IsSVG(d.Name()) }

// termStatus 是编辑器区终端标签多出来的一项：退出码，或程序报的标题。
func termStatus(termTabOf func(d *docs.Doc) (*app.Repo, *app.TermTab), d *docs.Doc) string {
	if !d.IsTerm() {
		return ""
	}
	_, tab := termTabOf(d)
	if tab == nil {
		return ""
	}
	p := tab.Current()
	return cmp.Or(p.Ended(), p.Title)
}

// encodingMenu 是状态栏编码那项的菜单（文件、历史版本）：用别的编码重新打开，能转的转成 UTF-8。
func encodingMenu(ed app.EdMod, m menu, d *docs.Doc) {
	if d == nil {
		return
	}
	encodingChoices(ed, m, d)
	if d.Convertible() {
		m.Separator()
		m.Item(i18n.T("转成 UTF-8…")).Do(func() {
			ed.ConvertUTF8(d)
		})
	}
}

// encodingChoices 是"用别的编码重新打开"那几项：当前的打勾，手动选过的多一项"自动识别"。
func encodingChoices(ed app.EdMod, m menu, d *docs.Doc) {
	m.Item(i18n.T("用别的编码重新打开")).Disabled(true)
	cur := d.Enc.Family()
	for i, g := range textenc.ChoiceGroups {
		if i > 0 {
			m.Separator()
		}
		for _, enc := range g {
			m.Item(enc.Label()).Checked(enc == cur).Do(func() {
				if enc != cur {
					ed.ReopenWithEncoding(d, enc)
				}
			})
		}
	}
	if d.ForcedEnc != "" {
		m.Separator()
		m.Item(i18n.T("自动识别编码重新打开")).Do(func() {
			ed.ReopenWithEncoding(d, "")
		})
	}
}

// languageMenu 是状态栏语言那项的菜单：当前的打着勾在最上面（几十种语言，窗口矮了要滚，不用去找它），手动选过的跟一项
// "按文件名自动识别"；下面是别的："纯文本"和 mygo 认识的语言，按英文名排，中文界面也一样。
func languageMenu(repos app.ReposMod, m menu, d *docs.Doc) {
	if d == nil || d.Buf == nil {
		return
	}
	cur := d.Buf.LanguageName()
	m.Item(cmp.Or(cur, i18n.T("纯文本"))).Checked(true)
	if d.Lang != "" {
		m.Item(i18n.T("按文件名自动识别")).Do(func() { repos.SetDocLang(d, "") })
	}
	m.Separator()
	if cur != "" {
		m.Item(i18n.T("纯文本")).Do(func() { repos.SetDocLang(d, docs.PlainLang) })
	}
	langs := slices.Clone(highlight.Languages())
	slices.SortFunc(langs, func(x, y *text.Language) int {
		return strings.Compare(strings.ToLower(text.LanguageName(x)), strings.ToLower(text.LanguageName(y)))
	})
	for _, l := range langs {
		if name := text.LanguageName(l); name != cur {
			m.Item(name).Do(func() { repos.SetDocLang(d, name) })
		}
	}
}

// eolMenu 是状态栏换行那项的菜单（能保存的文件）：LF / CRLF，换了算改过，保存时按它写。
func eolMenu(ed app.EdMod, m menu, d *docs.Doc) {
	if d == nil || d.Buf == nil {
		return
	}
	cur := d.Buf.LineEnding()
	for _, e := range [...]struct{ label, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		m.Item(e.label).Checked(cur == e.eol).Do(func() {
			ed.SetDocEOL(d, e.eol)
		})
	}
}

// indentMenu 是状态栏缩进那项的菜单：这个文件用的缩进（和设置里的几样一样，当前的打勾），能保存的文件还能把每行开头的
// 缩进转成空格 / Tab。
func indentMenu(repos app.ReposMod, m menu, d *docs.Doc) {
	if d == nil {
		return
	}
	cur := repos.DocIndent(d)
	rule, picked := repos.RuleIndent(d)
	if rule != "" { // 项目定的排在最前面，另选过的点它就跟回去
		name := i18n.Tf("%s 个空格", rule)
		if n, ok := indentNames[rule]; ok {
			name = i18n.T(n)
		}
		m.Item(i18n.Tf("按 .editorconfig：%s", name)).Checked(!picked).Do(func() { repos.SetDocIndent(d, rule) })
		m.Separator()
	}
	for _, v := range workspace.Indents {
		on := v == cur && (rule == "" || picked)
		m.Item(i18n.T(indentNames[v])).Checked(on).Do(func() {
			if v != cur {
				repos.SetDocIndent(d, v)
			}
		})
	}
	if d.Editable() {
		m.Separator()
		m.Item(i18n.T("把缩进转成空格")).Do(func() {
			repos.ConvertIndent(d, false)
		})
		m.Item(i18n.T("把缩进转成 Tab")).Do(func() {
			repos.ConvertIndent(d, true)
		})
	}
}
