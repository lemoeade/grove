package ui

import (
	"fmt"
	"slices"
	"strings"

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

// docStatus 是状态栏右边关于当前标签的几项：光标位置、语言、换行、编码、大小、状态。
// 状态栏窄时按 fit 先省掉次要的（缩进、换行、编码、大小，再是语言、blame），最右边的状态一直在。
func docStatus(win *app.Window, actEd app.EdMod, actHist app.HistMod, actMD app.MDMod, actOps app.OpsMod, actRepos app.ReposMod, actTerm app.TermMod, c *wui.Context, d *docs.Doc, fit statusFit) {
	t := c.Theme()
	st := winOf(win)
	v := viewOf(d)
	muted := t.TextMuted
	item := func(s string) wui.Element {
		return wui.Text(c, s).FontSize(10.5).TextColor(muted).SingleLine().Shrink(0)
	}
	// 图片的宽 × 高 · 倍数：只看画布解码好、画过的（imagePane 记下 Shown）。底栏最大化时编辑区不画，没画过的图片这里
	// 既没有倍数（写出来是“0%”），也不该为了状态栏在主线程上解码
	if d.Image != nil && v.bm[0].of == d.Image && v.bm[0].bm != nil && v.img.Shown > 0 {
		w, h := v.bm[0].bm.Size()
		item(fmt.Sprintf("%d × %d · %s", w, h, zoomLabel(v.img.Shown)))
	}
	if d.Hex && d.Buf != nil { // 十六进制：光标那个字节的偏移，没有语言、缩进、换行、编码
		off := docs.HexOffset(d.CaretPos())
		item(i18n.Tf("偏移 0x%X（%s）", off, docs.Grouped(off)))
	} else if !d.IsChangeDiff() && d.Buf != nil {
		line, col, sels, chars := d.CursorInfo()
		pos, tight := v.statusPos(line, col, sels, chars)
		if fit == statusTight {
			item(tight).Label(pos)
		} else {
			item(pos)
		}
		lang := i18n.T("纯文本")
		if n := d.Buf.LanguageName(); n != "" {
			lang = n
		}
		if fit != statusTight {
			langLbl := st.cachedFmt(fmtStatusLang, lang, "", func() string { return i18n.Tf("语言 %s", lang) })
			lb := item(lang).Label(langLbl).Tooltip(i18n.T("按哪种语言高亮、缩进和注释；点开可以换一种"))
			menuButton(lb, func(m menu) { languageMenu(actRepos.SetDocLang, m, d) })
		}
		if fit == statusFull && d.IsFile() {
			ind := actMD.IndentLabel(d)
			indLbl := st.cachedFmt(fmtStatusIndent, ind, "", func() string { return i18n.Tf("缩进 %s", ind) })
			ib := item(ind).Label(indLbl).Tooltip(i18n.T("这个文件的缩进；点开可以换，或把缩进转成空格 / Tab"))
			menuButton(ib, func(m menu) { indentMenu(actRepos.ConvertIndent, actRepos.DocIndent, actRepos.SetDocIndent, m, d) })
		}
		if fit == statusFull && !d.Generated() { // 终端输出、搜索结果、设置的 JSON 没有换行符和编码
			eol := "LF"
			if d.Buf.LineEnding() == "\r\n" {
				eol = "CRLF"
			}
			x := item(eol).Tooltip(i18n.T("换行符"))
			if d.Editable() {
				eolLbl := st.cachedFmt(fmtStatusEOL, eol, "", func() string { return i18n.Tf("换行 %s", eol) })
				x.Label(eolLbl).Tooltip(i18n.T("换行符；点开可以换成 LF 或 CRLF，保存时按它写"))
				menuButton(x, func(m menu) { eolMenu(actEd.SetDocEOL, m, d) })
			}
			encName := d.Enc.Label()
			enc := item(encName).Tooltip(i18n.T("文件的编码；保存按同样的编码写回"))
			if d.WholeFile() {
				encLbl := st.cachedFmt(fmtStatusEnc, encName, "", func() string { return i18n.Tf("编码 %s", encName) })
				enc.Label(encLbl).Tooltip(i18n.T("文件的编码；点开可以用别的编码重新打开"))
				menuButton(enc, func(m menu) { encodingMenu(actEd.ReopenWithEncoding, actEd.ConvertUTF8, m, d) })
			}
		}
	}
	if fit == statusFull && (d.Size > 0 || d.Buf != nil) {
		x := item(v.statusSize(d.Size))
		if d.IsFile() && !d.Mtime.IsZero() { // 磁盘上那份的修改时间
			ago := git.Ago(d.Mtime)
			x.Tooltip(st.cachedFmt(fmtModified, d.Mtime.Local().Format("2006-01-02 15:04"), ago, func() string { return i18n.Tf("修改于 %s", git.AgoAt(d.Mtime)) }))
		}
	}
	if fit != statusTight && app.BlameOf(d).Show && app.BlameOf(d).Blame != nil {
		x := item(i18n.Tn("blame · %d 次提交", app.BlameCommits(app.BlameOf(d).Blame))).Tooltip(app.Tip(i18n.T("关掉 blame 装订线"), "view.blame"))
		if x.Clicked() {
			actHist.ToggleBlame()
		}
	}
	if app.FormatOf(d).Running {
		item(i18n.T("正在格式化…"))
	}
	if st := app.SnippetStatus(d); st != "" {
		item(st).FontWeight(600).TextColor(t.Text).Tooltip(i18n.T("在片段的跳位之间：Tab 下一个，⇧Tab 上一个，Esc 结束"))
	}
	if n := len(d.ConflictBlocks()); n > 0 {
		x := item(i18n.Tn("%d 处冲突", n)).FontWeight(600).TextColor(t.Danger).Label(i18n.T("下一处冲突")).Tooltip(app.Tip(i18n.T("下一处冲突"), "merge.next"))
		if x.Clicked() {
			actOps.GoToConflict(d, 1)
		}
	}
	r := actEd.RepoOf(d)
	switch {
	case kindStatus(actTerm.TermTabOf, item, t, d): // 按种类的那一条（tabs.go）
	case app.DiffDirty(d):
		item(app.KeyHint("file.save", "未保存 · %s", "未保存")).FontWeight(600).TextColor(t.Warning)
	case d.IsChangeDiff() && app.DiffEditable(d):
		item(d.Change.Kind.String())
	case d.IsChangeDiff() && d.Change.Work != "": // 审查工作树：有没提交的改动
		item(i18n.Tf("只读 · 工作树 %s", d.Rev()))
	case d.IsChangeDiff():
		item(i18n.Tf("只读 · %s", d.Change.Kind.String()))
	case d.Locked: // 跳到仓库外的定义：硬性只读
		item(i18n.T("只读 · 不在工作区的仓库里")).Tooltip(i18n.T("跳到定义时打开的仓库外的文件；只能看、接着跳，不能改"))
	case d.Modified():
		item(app.KeyHint("file.save", "未保存 · %s", "未保存")).FontWeight(600).TextColor(t.Warning)
	case r != nil && app.ChangedIn(r, d.Rel) != 0:
		item(i18n.T("有未提交的改动"))
	}
}

// encodingMenu 是状态栏编码那项的菜单（文件、历史版本）：用别的编码重新打开，能转的转成 UTF-8。
func encodingMenu(reopenWithEncoding func(d *docs.Doc, enc textenc.Encoding), convertUTF8 func(d *docs.Doc), m menu, d *docs.Doc) {
	encodingChoices(reopenWithEncoding, m, d)
	if d.Convertible() {
		m.Separator()
		if m.Item(i18n.T("转成 UTF-8…")).Chosen() {
			convertUTF8(d)
		}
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
			if m.Item(enc.Label()).Checked(enc == cur).Chosen() && enc != cur {
				reopenWithEncoding(d, enc)
			}
		}
	}
	if d.ForcedEnc != "" {
		m.Separator()
		if m.Item(i18n.T("自动识别编码重新打开")).Chosen() {
			reopenWithEncoding(d, "")
		}
	}
}

// languageMenu 是状态栏语言那项的菜单："纯文本"和 mygo 认识的语言（按英文名排，中文界面也一样），当前的打勾；
// 手动选过的多一项"按文件名自动识别"。
func languageMenu(setDocLang func(d *docs.Doc, name string), m menu, d *docs.Doc) {
	if d == nil || d.Buf == nil {
		return
	}
	cur := d.Buf.LanguageName()
	if m.Item(i18n.T("纯文本")).Checked(cur == "").Chosen() && cur != "" {
		setDocLang(d, docs.PlainLang)
	}
	m.Separator()
	langs := slices.Clone(highlight.Languages())
	slices.SortFunc(langs, func(x, y *text.Language) int {
		return strings.Compare(strings.ToLower(text.LanguageName(x)), strings.ToLower(text.LanguageName(y)))
	})
	for _, l := range langs {
		if name := text.LanguageName(l); m.Item(name).Checked(name == cur).Chosen() && name != cur {
			setDocLang(d, name)
		}
	}
	if d.Lang != "" {
		m.Separator()
		if m.Item(i18n.T("按文件名自动识别")).Chosen() {
			setDocLang(d, "")
		}
	}
}

// eolMenu 是状态栏换行那项的菜单（能保存的文件）：LF / CRLF，换了算改过，保存时按它写。
func eolMenu(setDocEOL func(d *docs.Doc, eol string), m menu, d *docs.Doc) {
	if d == nil || d.Buf == nil {
		return
	}
	cur := d.Buf.LineEnding()
	for _, e := range [...]struct{ label, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		if m.Item(e.label).Checked(cur == e.eol).Chosen() {
			setDocEOL(d, e.eol)
		}
	}
}

// indentMenu 是状态栏缩进那项的菜单：这个文件用的缩进（和设置里的几样一样，当前的打勾），能保存的文件还能把每行开头的
// 缩进转成空格 / Tab。
func indentMenu(convertIndent func(d *docs.Doc, toTabs bool), docIndent func(d *docs.Doc) string, setDocIndent func(d *docs.Doc, indent string), m menu, d *docs.Doc) {
	cur := docIndent(d)
	for _, v := range workspace.Indents {
		if m.Item(i18n.T(indentNames[v])).Checked(v == cur).Chosen() && v != cur {
			setDocIndent(d, v)
		}
	}
	if d.Editable() {
		m.Separator()
		if m.Item(i18n.T("把缩进转成空格")).Chosen() {
			convertIndent(d, false)
		}
		if m.Item(i18n.T("把缩进转成 Tab")).Chosen() {
			convertIndent(d, true)
		}
	}
}
