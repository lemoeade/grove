package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是代码片段的应用一侧：给编辑器补全、认出选了哪一条、跳位会话、命令面板的 ">snip "、设置页的目录。
// 解析和展开在 internal/snippets；Tab / ⇧Tab / Esc 在 ui.docKeys，状态栏在 ui.docStatus，每帧的 SnipTick 在 ui.docContent。

// snipCheckEvery 是多久看一次片段目录变了没有（用到时才看，不常驻监视）。
const snipCheckEvery = time.Second

// SnippetDir 是片段目录：<状态目录>/snippets；没有状态目录（测试、不保存）时为空，只有内置的。
func (lm LSPMod) SnippetDir() string {
	if lm.a.W.StateDir == "" {
		return ""
	}
	return filepath.Join(lm.a.W.StateDir, "snippets")
}

// sameSnippetDir 判断已加载的 dir 是否就是 stateDir 下的 snippets 目录（常见已规范路径零分配）。
func sameSnippetDir(dir, stateDir string) bool {
	if stateDir == "" {
		return dir == ""
	}
	const suf = "snippets"
	if len(dir) == len(stateDir)+1+len(suf) && dir[len(stateDir)] == filepath.Separator &&
		strings.HasPrefix(dir, stateDir) && strings.HasSuffix(dir, suf) {
		return true
	}
	return dir == filepath.Join(stateDir, suf)
}

// Snippets 是读好的片段（内置的和片段目录里的）。主线程上不碰磁盘（设置页的"片段"每帧都问，补全每个键都问）：
// 第一次用先只有内置的，目录在后台读；之后用到时最多一秒在后台看一次目录，文件变了在后台重读，读好了换上、界面重画。
func (lm LSPMod) Snippets() *snippets.Set {
	l := &lm.a.Ws.lsps
	if l.snips == nil || !sameSnippetDir(l.snips.Dir, lm.a.W.StateDir) {
		l.snips, l.snipCheck = snippets.Builtins(lm.SnippetDir()), time.Time{}
	}
	if !l.snipBusy && time.Since(l.snipCheck) >= snipCheckEvery {
		lm.checkSnippets()
	}
	return l.snips
}

// checkSnippets 在后台看片段目录在不在、变没变，变了重读；回到主线程换上（这期间手上的那份没换过才换）。
func (lm LSPMod) checkSnippets() {
	l := &lm.a.Ws.lsps
	cur := l.snips
	l.snipBusy, l.snipCheck = true, time.Now()
	type checked struct {
		set    *snippets.Set // 重读的；没变为 nil
		exists bool
	}
	core.Go(wsScope(lm.a), func(context.Context) (checked, error) {
		r := checked{exists: snipDirExists(cur.Dir)}
		if cur.Stale() {
			r.set = snippets.Load(cur.Dir)
		}
		return r, nil
	}, func(r checked, err error) {
		l.snipBusy = false
		if err != nil {
			return
		}
		changed := l.snipDirOK != r.exists
		l.snipDirOK = r.exists
		if r.set != nil && l.snips == cur {
			l.snips, changed = r.set, true
		}
		// 设置窗口是另一个窗口：回主线程只叫这个工作台窗口重画，"片段"页开着的话也叫它重画
		if sw := lm.a.W.Main.SettingsWin; changed && sw != nil && !sw.IsDestroyed() {
			sw.Invalidate()
		}
	})
}

// ReloadSnippets 马上重读片段目录（设置页的"重新加载"：用户点的，在主线程上读）。
func (lm LSPMod) ReloadSnippets() {
	l := &lm.a.Ws.lsps
	dir := lm.SnippetDir()
	l.snips, l.snipCheck, l.snipDirOK = snippets.Load(dir), time.Now(), snipDirExists(dir)
}

// OpenSnippetDir 在访达里打开片段目录（设置页的按钮）：没有就建，里面一个 .json 都没有时先复制一份内置的当样板。
func (lm LSPMod) OpenSnippetDir() {
	dir := lm.SnippetDir()
	if dir == "" {
		return
	}
	if names, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(names) == 0 {
		if _, err := snippets.WriteBuiltins(dir); err != nil {
			lm.a.Ws.Toast = i18n.Tf("建不了片段目录：%s", err.Error())
			return
		}
		lm.ReloadSnippets()
	}
	if err := lm.a.W.Host.ShowPath(dir); err != nil {
		lm.a.Ws.Toast = i18n.Tf("打不开 %s：%s", dir, err.Error())
	}
}

// snipLang 是 d 现在的语言对应的片段文件名（go、python…；纯文本是 ""）：状态栏里手动选的语言也算。
// 常见语言名（首字母大写）直接返回常量，避免每次敲键都走 strings.ToLower 分配。
func snipLang(d *docs.Doc) string {
	switch n := d.Buf.LanguageName(); n {
	case "":
		return ""
	case "Go":
		return "go"
	case "Python":
		return "python"
	case "JavaScript":
		return "javascript"
	case "TypeScript":
		return "typescript"
	case "Rust":
		return "rust"
	case "Markdown":
		return "markdown"
	case "JSON":
		return "json"
	case "YAML":
		return "yaml"
	case "Shell":
		return "shell"
	case "HTML":
		return "html"
	case "CSS":
		return "css"
	case "C":
		return "c"
	case "C++":
		return "c++"
	case "Java":
		return "java"
	case "Kotlin":
		return "kotlin"
	case "Swift":
		return "swift"
	case "C#":
		return "c#"
	default:
		return snippets.LangKey(n)
	}
}

// snipIndent 是在 off 插片段时第二行起补的缩进（那一行行首的空白）和一级缩进（片段里行首的 Tab 换成它，跟着文档的缩进设置）。
func (lm LSPMod) snipIndent(d *docs.Doc, off int) (indent, unit string) {
	line := d.Buf.Line(d.Buf.Pos(off).Line)
	indent = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	size, tabs := lm.md().IndentOf(d)
	if tabs {
		return indent, "\t"
	}
	return indent, strings.Repeat(" ", size)
}

// snipEditable 是能不能往 d 里插片段：能改的文件（不是只读、十六进制、设置文档）。
func snipEditable(d *docs.Doc) bool {
	return d != nil && d.IsFile() && d.Editable() && !d.ReadOnly()
}

// SnippetCompletions 是编辑器要补全时（敲字、⌃Space）只给片段（测试用；编辑器接的是 Complete，片段和词一起给）。
func (lm LSPMod) SnippetCompletions(d *docs.Doc, req text.CompletionRequest) {
	items, offer := lm.snippetCompletions(d, req)
	SnippetsOf(d).Offer = offer
	if len(items) > 0 {
		showCompletions(d, req.Offset-len(req.Prefix), items)
	}
}

// snippetCompletions 是补全里的片段：前缀（不分大小写）以光标前的词开头的；敲字时词至少一个字，⌃Space 时词空着就全给。
// 跳位会话里不给（Tab 留给跳位）。offer 是给了的那批（存进 SnipOffer，SnipTick 事后认），没有片段为 nil。
func (lm LSPMod) snippetCompletions(d *docs.Doc, req text.CompletionRequest) (items []text.Completion, offer *snippets.Offer) {
	if st := docs.ExtIf(d, snippetExtKey()); st != nil && st.Active != nil {
		return nil, nil
	}
	if !snipEditable(d) || !req.Explicit && req.Prefix == "" {
		return nil, nil
	}
	low := strings.ToLower(req.Prefix)
	ascii := isASCIIString(low)
	var indent, unit string
	for _, sn := range lm.Snippets().For(snipLang(d)) {
		if !hasPrefixFold(sn.Prefix, low, ascii) {
			continue
		}
		if offer == nil {
			start := req.Offset - len(req.Prefix)
			indent, unit = lm.snipIndent(d, start)
			offer = &snippets.Offer{Start: start, Ver: d.Buf.Version()}
		}
		e := snippets.Expand(sn.Body, indent, unit)
		items = append(items, text.Completion{Label: sn.Prefix, Detail: sn.Description(), Kind: text.CompletionSnippet, Insert: e.Text, Documentation: sn.Body})
		offer.Items = append(offer.Items, e)
	}
	return items, offer
}

// SnipTick 每帧（画编辑器前）跟上 d：补全给过片段、缓冲区变了，光标前正好是哪一条展开的文字就认作选了它，开跳位会话；
// 光标跑到那个词前面或别的行，这批作废。跳位会话跟着缓冲区挪，改在别处（对不上）或光标出了片段就结束。
func (lm LSPMod) SnipTick(d *docs.Doc) {
	st := SnippetsOf(d)
	if d.Buf == nil {
		st.Active, st.Offer = nil, nil
		return
	}
	if o := st.Offer; o != nil {
		cur, n := d.Caret(), d.Buf.Len()
		if d.Buf.Version() != o.Ver {
			for _, e := range o.Items {
				if end := o.Start + len(e.Text); cur == end && end <= n && d.Buf.Slice(o.Start, end) == e.Text {
					st.Offer = nil
					lm.startSnippet(d, o.Start, e)
					return
				}
			}
		}
		if cur < o.Start || o.Start > n || d.Buf.Pos(cur).Line != d.Buf.Pos(o.Start).Line {
			st.Offer = nil
		}
	}
	if s := st.Active; s != nil {
		cur := d.Selection()
		if !s.Sync(d.Buf.Version(), d.Buf.Len(), d.Buf.Slice) || cur.Start() < s.Start || cur.End() > s.End {
			st.Active = nil
		}
	}
}

// startSnippet 是在 at 插好了 e.Text 之后：有跳位的开会话、选中 $1 的几处（多光标）；只有 $0 的光标放到 $0（有默认值的选中它）。
func (lm LSPMod) startSnippet(d *docs.Doc, at int, e snippets.Expansion) {
	st := SnippetsOf(d)
	st.Active = snippets.NewSession(at, e, d.Buf.Len(), d.Buf.Version())
	if st.Active != nil {
		selectRanges(d, st.Active.Ranges())
		return
	}
	r := e.Stops[len(e.Stops)-1].Ranges[0]
	d.Select(at+r[0], at+r[1])
}

// selectRanges 把几处都选上，第一处是主选区（最后一个是 mygo 的主选区）。
func selectRanges(d *docs.Doc, rs [][2]int) {
	sels := make([]text.Selection, len(rs))
	for i, r := range rs {
		sels[len(rs)-1-i] = text.Selection{Anchor: r[0], Head: r[1]}
	}
	d.SetSelections(sels...)
}

// SnipJump 是跳位会话里的 Tab（dir 1）/ ⇧Tab（-1）：选中下一个 / 上一个跳位；走到 $0 时光标放过去（有默认值的选中），会话结束。
// 没有会话返回 false（Tab 照编辑器的）。
func (lm LSPMod) SnipJump(d *docs.Doc, dir int) bool {
	st := SnippetsOf(d)
	s := st.Active
	if s == nil {
		return false
	}
	lm.SnipTick(d) // 这一帧刚打的字先对上
	if s = st.Active; s == nil {
		return false
	}
	last := s.Move(dir)
	rs := s.Ranges()
	if last {
		st.Active = nil
		if len(rs) == 0 {
			rs = [][2]int{{s.End, s.End}}
		}
		rs = rs[:1]
	}
	selectRanges(d, rs)
	return true
}

// EndSnippet 结束 d 的跳位会话（Esc）。
func (lm LSPMod) EndSnippet(d *docs.Doc) {
	if d != nil {
		SnippetsOf(d).Active = nil
	}
}

// CanInsertSnippet 是"插入片段…"能不能用：当前标签是能改的文件。
func (lm LSPMod) CanInsertSnippet() bool { return snipEditable(lm.edTabs().CurrentDoc()) }

// InsertSnippet 把 sn 展开插到 d 的主选区（选着字的换掉），开跳位会话。
func (lm LSPMod) InsertSnippet(d *docs.Doc, sn snippets.Snippet) {
	if !snipEditable(d) {
		return
	}
	sel := d.Selection()
	indent, unit := lm.snipIndent(d, sel.Start())
	e := snippets.Expand(sn.Body, indent, unit)
	SnippetsOf(d).Offer = nil
	d.Buf.Edit(text.Edit{Start: sel.Start(), End: sel.End(), Text: e.Text})
	lm.startSnippet(d, sel.Start(), e)
}

// SnippetStatus 是状态栏的"片段 2/3"；没有会话为空。
func SnippetStatus(d *docs.Doc) string {
	if d == nil {
		return ""
	}
	s := SnippetsOf(d).Active
	if s == nil {
		return ""
	}
	return i18n.Tf("片段 %d/%d", s.Current(), s.Count())
}

// SnippetFileOf 是一条片段从哪来，设置页"来源"那一列：内置，或片段目录里的文件名。
func SnippetFileOf(sn snippets.Snippet) string {
	if !sn.File {
		return i18n.T("内置")
	}
	return sn.Lang + ".json"
}

// SnippetDirExists 是片段目录建了没有（设置页提示"还没有，点按钮建"）：后台上次看的（Snippets），不碰磁盘。
func (lm LSPMod) SnippetDirExists() bool { return lm.a.Ws.lsps.snipDirOK }

// snipDirExists 是 dir 在、是目录（在后台调）。
func snipDirExists(dir string) bool {
	if dir == "" {
		return false
	}
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}

// SnippetState 是一个标签上的代码片段，挂在标签上（docs.Ext；镜像各有各的）：Active 是插进去的片段在跳位之间走
// （Tab / ⇧Tab，状态栏“片段 2/3”）；Offer 是给编辑器补全的那批里的片段（选没选、选了哪一条事后对着缓冲区认）。
type SnippetState struct {
	Active *snippets.Session
	Offer  *snippets.Offer
}

func snippetExtKey() docs.ExtKey[SnippetState] {
	return docs.ExtKey[SnippetState]{Name: "app.snippets"}
}

// SnippetsOf 是 d 的代码片段状态，没有就建一个。
func SnippetsOf(d *docs.Doc) *SnippetState { return docs.Ext(d, snippetExtKey()) }
