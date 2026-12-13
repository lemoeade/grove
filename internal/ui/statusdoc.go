package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是状态栏右边关于当前标签的几项（docStatus，statusbar.go 摆进去）：光标位置、语言、缩进、换行、编码、
// 大小、状态，和点语言 / 缩进 / 换行 / 编码弹的菜单（编码那几项也给只读打开时的编码条 encodingBar 用）。

// docItems 是状态栏右边关于当前标签的几项写的字；空着的那项不出。
type docItems struct {
	image      string // 宽 × 高 · 倍数
	hex        string // 十六进制：光标那个字节的偏移
	pos, label string // 光标位置；挤的时候写成 行:列，label 还是整句
	lang       string
	indent     string
	eol        string
	eolMenu    bool
	enc        string
	encMenu    bool
	size, when string // when 是磁盘上那份的修改时间（悬停）
	blame      string
	formatting string
	snippet    string
	conflicts  string
	extra      string // 终端的标题、退出码
	state      docState
}

// docState 是最右边那条状态；warn 为加粗的警告色（没保存）。
type docState struct {
	text, tip string
	warn      bool
}

// docItemsOf 读出标签 d 在状态栏上的几项。窄时按 fit 先省掉次要的（缩进、换行、编码、大小，再是语言、blame），
// 最右边的状态一直在。
func docItemsOf(repoOf func(d *docs.Doc) *app.Repo, indentLabel func(d *docs.Doc) string, termTabOf func(d *docs.Doc) (*app.Repo, *app.TermTab), d *docs.Doc, fit statusFit) (it docItems) {
	if d == nil {
		return it
	}
	it.image = imageStatus(d)
	if d.Hex && d.Buf != nil { // 十六进制没有语言、缩进、换行、编码
		off := docs.HexOffset(d.CaretPos())
		it.hex = i18n.Tf("偏移 0x%X（%s）", off, docs.Grouped(off))
	} else if !d.IsChangeDiff() && d.Buf != nil {
		it.text(indentLabel, d, fit)
	}
	if fit == statusFull && (d.Size > 0 || d.Buf != nil) {
		it.size = docs.HumanSize(d.Size)
		if d.IsFile() && !d.Mtime.IsZero() {
			it.when = i18n.Tf("修改于 %s", git.AgoAt(d.Mtime))
		}
	}
	if b := app.BlameOf(d); fit != statusTight && b.Show && b.Blame != nil {
		it.blame = i18n.Tn("blame · %d 次提交", app.BlameCommits(b.Blame))
	}
	if app.FormatOf(d).Running {
		it.formatting = i18n.T("正在格式化…")
	}
	it.snippet = app.SnippetStatus(d)
	if n := len(d.ConflictBlocks()); n > 0 {
		it.conflicts = i18n.Tn("%d 处冲突", n)
	}
	it.extra = termStatus(termTabOf, d)
	it.state = docStateOf(repoOf(d), d)
	return it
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

// docStatus 是状态栏右边关于当前标签的几项：光标位置、语言、换行、编码、大小、状态。
// 几个菜单点开时才看当前是哪个标签。
func docStatus(win *app.Window, actEd app.EdMod, actHist app.HistMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, actTerm app.TermMod, fit *wui.Memo[statusFit]) {
	cur := actEd.CurrentDoc
	it := read(func() docItems {
		return docItemsOf(actEd.RepoOf, actMD.IndentLabel, actTerm.TermTabOf, cur(), fit.Get())
	})
	t := theme()
	muted, strong := style.TextColor(t.TextMuted), style.Of(style.FontWeight(600), style.TextColor(t.Text))
	// item 摆一项：get 给的字空着就不出；more 给它加标签、提示、菜单
	item := func(get func(it docItems) string, look style.Attr, more func(x wui.Element)) {
		text := func() string { return get(it.Get()) }
		wui.Show(func() bool { return text() != "" }, func() {
			x := wui.Text(text).Style(style.FontSize(10.5), style.SingleLine(true), style.NoShrink(true), look)
			if more != nil {
				more(x)
			}
		})
	}
	label := func(format string, get func(it docItems) string) func() string {
		return func() string { return i18n.Tf(format, get(it.Get())) }
	}
	item(func(it docItems) string { return it.image }, muted, nil)
	item(func(it docItems) string { return it.hex }, muted, nil)
	item(func(it docItems) string { return it.pos }, muted, func(x wui.Element) {
		x.Label(func() string { return it.Get().label })
	})
	lang := func(it docItems) string { return it.lang }
	item(lang, muted, func(x wui.Element) {
		x.Label(label("语言 %s", lang)).Tooltip(i18n.T("按哪种语言高亮、缩进和注释；点开可以换一种"))
		menuButton(x, func(m menu) { languageMenu(actRepos.SetDocLang, m, cur()) })
	})
	indent := func(it docItems) string { return it.indent }
	item(indent, muted, func(x wui.Element) {
		x.Label(label("缩进 %s", indent)).Tooltip(i18n.T("这个文件的缩进；点开可以换，或把缩进转成空格 / Tab"))
		menuButton(x, func(m menu) { indentMenu(actRepos.ConvertIndent, actRepos.DocIndent, actRepos.SetDocIndent, m, cur()) })
	})
	// 换行和编码只有能改的才点得开
	eol := func(menu bool) func(it docItems) string {
		return func(it docItems) string { return onlyIf(it.eolMenu == menu, it.eol) }
	}
	item(eol(true), muted, func(x wui.Element) {
		x.Label(label("换行 %s", eol(true))).Tooltip(i18n.T("换行符；点开可以换成 LF 或 CRLF，保存时按它写"))
		menuButton(x, func(m menu) { eolMenu(actEd.SetDocEOL, m, cur()) })
	})
	item(eol(false), muted, func(x wui.Element) { x.Tooltip(i18n.T("换行符")) })
	enc := func(menu bool) func(it docItems) string {
		return func(it docItems) string { return onlyIf(it.encMenu == menu, it.enc) }
	}
	item(enc(true), muted, func(x wui.Element) {
		x.Label(label("编码 %s", enc(true))).Tooltip(i18n.T("文件的编码；点开可以用别的编码重新打开"))
		menuButton(x, func(m menu) { encodingMenu(actEd.ReopenWithEncoding, actEd.ConvertUTF8, m, cur()) })
	})
	item(enc(false), muted, func(x wui.Element) { x.Tooltip(i18n.T("文件的编码；保存按同样的编码写回")) })
	item(func(it docItems) string { return it.size }, muted, func(x wui.Element) {
		x.Tooltip(func() string { return it.Get().when })
	})
	item(func(it docItems) string { return it.blame }, muted, func(x wui.Element) {
		x.Tooltip(app.Tip(i18n.T("关掉 blame 装订线"), "view.blame")).OnClick(actHist.ToggleBlame)
	})
	item(func(it docItems) string { return it.formatting }, muted, nil)
	item(func(it docItems) string { return it.snippet }, strong, func(x wui.Element) {
		x.Tooltip(i18n.T("在片段的跳位之间：Tab 下一个，⇧Tab 上一个，Esc 结束"))
	})
	item(func(it docItems) string { return it.conflicts }, style.Of(strong, style.TextColor(t.Danger)), func(x wui.Element) {
		x.Label(i18n.T("下一处冲突")).Tooltip(app.Tip(i18n.T("下一处冲突"), "merge.next")).OnClick(func() { actOps.GoToConflict(cur(), 1) })
	})
	item(func(it docItems) string { return it.extra }, muted, nil)
	item(func(it docItems) string { return it.state.text }, style.Dynamic(func() style.Attr {
		if it.Get().state.warn {
			return style.Of(strong, style.TextColor(t.Warning))
		}
		return muted
	}), func(x wui.Element) { x.Tooltip(func() string { return it.Get().state.tip }) })
}

// onlyIf 是 ok 时的 s，不然为空。
func onlyIf(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}

// imageStatus 是图片的宽 × 高 · 倍数：只看画布画着的（imagePane 记下 Shown）。底栏最大化时编辑区不画，没画过的图片
// 这里既没有倍数（写出来是“0%”），也不该为了状态栏在主线程上解码。
func imageStatus(d *docs.Doc) string {
	if d.Image == nil {
		return ""
	}
	v := viewOf(d)
	z := v.img.shown.Get()
	if b := &v.bm[0]; b.of == d.Image && b.bm != nil && z > 0 {
		w, h := b.bm.Size()
		return fmt.Sprintf("%d × %d · %s", w, h, zoomLabel(z))
	}
	return ""
}

// termStatus 是编辑器区终端标签多出来的一项：退出码，或程序报的标题。
func termStatus(termTabOf func(d *docs.Doc) (*app.Repo, *app.TermTab), d *docs.Doc) string {
	if !d.IsTerm() {
		return ""
	}
	_, tab := termTabOf(d)
	if tab == nil {
		return ""
	}
	if p := tab.Current(); p.Exited {
		return i18n.Tf("已退出 %d", p.ExitCode)
	} else {
		return p.Title
	}
}

// encodingMenu 是状态栏编码那项的菜单（文件、历史版本）：用别的编码重新打开，能转的转成 UTF-8。
func encodingMenu(reopenWithEncoding func(d *docs.Doc, enc textenc.Encoding), convertUTF8 func(d *docs.Doc), m menu, d *docs.Doc) {
	if d == nil {
		return
	}
	encodingChoices(reopenWithEncoding, m, d)
	if d.Convertible() {
		m.Separator()
		m.Item(i18n.T("转成 UTF-8…")).Do(func() {
			convertUTF8(d)
		})
	}
}

// encodingChoices 是"用别的编码重新打开"那几项：当前的打勾，手动选过的多一项"自动识别"。
func encodingChoices(reopenWithEncoding func(d *docs.Doc, enc textenc.Encoding), m menu, d *docs.Doc) {
	m.Item(i18n.T("用别的编码重新打开")).Disabled(true)
	cur := d.Enc.Family()
	for i, g := range textenc.ChoiceGroups {
		if i > 0 {
			m.Separator()
		}
		for _, enc := range g {
			m.Item(enc.Label()).Checked(enc == cur).Do(func() {
				if enc != cur {
					reopenWithEncoding(d, enc)
				}
			})
		}
	}
	if d.ForcedEnc != "" {
		m.Separator()
		m.Item(i18n.T("自动识别编码重新打开")).Do(func() {
			reopenWithEncoding(d, "")
		})
	}
}

// languageMenu 是状态栏语言那项的菜单："纯文本"和 mygo 认识的语言（按英文名排，中文界面也一样），当前的打勾；
// 手动选过的多一项"按文件名自动识别"。
func languageMenu(setDocLang func(d *docs.Doc, name string), m menu, d *docs.Doc) {
	if d == nil || d.Buf == nil {
		return
	}
	cur := d.Buf.LanguageName()
	m.Item(i18n.T("纯文本")).Checked(cur == "").Do(func() {
		if cur != "" {
			setDocLang(d, docs.PlainLang)
		}
	})
	m.Separator()
	langs := slices.Clone(highlight.Languages())
	slices.SortFunc(langs, func(x, y *text.Language) int {
		return strings.Compare(strings.ToLower(text.LanguageName(x)), strings.ToLower(text.LanguageName(y)))
	})
	for _, l := range langs {
		name := text.LanguageName(l)
		m.Item(name).Checked(name == cur).Do(func() {
			if name != cur {
				setDocLang(d, name)
			}
		})
	}
	if d.Lang != "" {
		m.Separator()
		m.Item(i18n.T("按文件名自动识别")).Do(func() {
			setDocLang(d, "")
		})
	}
}

// eolMenu 是状态栏换行那项的菜单（能保存的文件）：LF / CRLF，换了算改过，保存时按它写。
func eolMenu(setDocEOL func(d *docs.Doc, eol string), m menu, d *docs.Doc) {
	if d == nil || d.Buf == nil {
		return
	}
	cur := d.Buf.LineEnding()
	for _, e := range [...]struct{ label, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		m.Item(e.label).Checked(cur == e.eol).Do(func() {
			setDocEOL(d, e.eol)
		})
	}
}

// indentMenu 是状态栏缩进那项的菜单：这个文件用的缩进（和设置里的几样一样，当前的打勾），能保存的文件还能把每行开头的
// 缩进转成空格 / Tab。
func indentMenu(convertIndent func(d *docs.Doc, toTabs bool), docIndent func(d *docs.Doc) string, setDocIndent func(d *docs.Doc, indent string), m menu, d *docs.Doc) {
	if d == nil {
		return
	}
	cur := docIndent(d)
	for _, v := range workspace.Indents {
		m.Item(i18n.T(indentNames[v])).Checked(v == cur).Do(func() {
			if v != cur {
				setDocIndent(d, v)
			}
		})
	}
	if d.Editable() {
		m.Separator()
		m.Item(i18n.T("把缩进转成空格")).Do(func() {
			convertIndent(d, false)
		})
		m.Item(i18n.T("把缩进转成 Tab")).Do(func() {
			convertIndent(d, true)
		})
	}
}
