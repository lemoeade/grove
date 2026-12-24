package langclient

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是跳到定义（⌘点击、F12、编辑器右键"跳到定义"，命令 text.GoToDefinition）。没有语言服务器：
// 按光标下的名字在大纲里找同名的声明——这个文件、开着的文件（没存的改动也算）和工作区符号索引（symindex.go）里的，
// 所以所有仓库都找。找到好几个时先缩：`pkg.Name` 的限定词 pkg 和所在目录名一样的、这个文件里的、同一目录的；
// 剩一个就打开到那一行（固定标签，‹ 回到点的地方），还剩好几个就开面板只列同名的（"#名字"），一个没有提示一下。
// 文件列表还没读、索引还没建好时先记下（defWait），都好了再接着找。只读；Markdown 的标题、Go 的 const ( … ) 这类分组不算定义。

// defSite 是一处同名的声明。
type defSite struct {
	r      *repo.Repo
	rel    string
	abs    string
	detail string
	kind   outline.Kind
	line   int
}

// defWait 是索引建着时等着的那次跳转：建完时标签、内容、光标都没变才接着跳。
type defWait struct {
	d          *docs.Doc
	word, qual string
	ver        uint64
	off        int
}

// identAt 是 off 处（在词里、或紧挨着词的末尾）的标识符、它的起点，和前面紧挨着 "." 的那个限定词（`pkg.Name` 的 pkg，没有为 ""）。
// 只看 off 所在的那一行、前后各 256 字节；数字开头的不算。
func identAt(b *text.Buffer, off int) (word string, from int, qual string) {
	snap := b.Snapshot()
	line := snap.LineOf(off)
	ls, le := snap.LineStart(line), snap.LineEnd(line)
	lo, hi := max(ls, off-256), min(le, off+256)
	s := snap.Slice(lo, hi)
	k := off - lo
	if k < 0 || k > len(s) {
		return "", 0, ""
	}
	i, j := identBounds(s, k)
	if i == j || (i == 0 && lo > ls) || (j == len(s) && hi < le) {
		return "", 0, ""
	}
	if r, _ := utf8.DecodeRuneInString(s[i:]); unicode.IsDigit(r) {
		return "", 0, ""
	}
	if i > 0 && s[i-1] == '.' {
		if qi, qj := identBounds(s, i-1); qi < qj {
			qual = s[qi:qj]
		}
	}
	return s[i:j], lo + i, qual
}

// identBounds 是 s 里包着下标 k（或在 k 前面结束）的那个标识符的 [i, j)。
func identBounds(s string, k int) (i, j int) {
	i, j = k, k
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		if !isIdentRune(r) {
			break
		}
		i -= size
	}
	for j < len(s) {
		r, size := utf8.DecodeRuneInString(s[j:])
		if !isIdentRune(r) {
			break
		}
		j += size
	}
	return i, j
}

// isIdentRune 是标识符里的字：字母、数字、下划线，JS 的 $。
func isIdentRune(r rune) bool {
	if r < utf8.RuneSelf { // 按词补全每敲一个字要看几十万个字
		return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '_' || r == '$'
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// isDefKind 是能当定义的符号：标题、分组不算。
func isDefKind(k outline.Kind) bool { return k != outline.Heading && k != outline.Section }

// CanGoToDefinition 是 d 能跳到定义：磁盘上的文件（只读的也行），不是十六进制、大文件。
func CanGoToDefinition(d *docs.Doc) bool {
	return d != nil && d.IsFile() && d.Buf != nil && d.Abs != "" && !d.Hex && !d.Big
}

// GoToDefinition 跳到 d 里 off 处那个名字的定义（⌘-点击，编辑器的 OnDefinition）：点在空处什么都不说，没点到东西而已。
func (lm Mod) GoToDefinition(d *docs.Doc, off int) { lm.definitionAt(d, off, func() {}) }

// GoToDefinitionHere 是 F12：跳到光标处那个名字的定义，光标不在名字上时说一声。
func (lm Mod) GoToDefinitionHere(d *docs.Doc) {
	if d != nil {
		lm.definitionAt(d, d.Caret(), func() { lm.h.SayNot(i18n.T("光标不在名字上")) })
	}
}

// definitionAt 跳到 d 里 off 处的定义；off 不在名字上、服务器也没给出来时调 nowhere。
func (lm Mod) definitionAt(d *docs.Doc, off int, nowhere func()) {
	lm.st().defWait = nil
	if !CanGoToDefinition(d) {
		return
	}
	byName := func() {
		if !lm.goToDefinitionByName(d, off) {
			nowhere()
		}
	}
	// 语言服务器就绪：先问它，回来再定（出错、空、超时按名字找）
	if !lm.lspLocate(lsp.AtDefinition, d, off, lm.h.Env().LSPTimeout, func(string, error) { byName() }) {
		byName()
	}
}

// GoToImplementation 跳到 d 光标处那个名字的实现（接口、抽象方法的）；不止一处时列在侧栏的搜索页。
func (lm Mod) GoToImplementation(d *docs.Doc) { lm.implementationAt(d, d.Caret()) }

func (lm Mod) implementationAt(d *docs.Doc, off int) {
	if lm.refuse(d, needImplementation()) {
		return
	}
	lm.locateOnly(lsp.AtImplementation, d, off, i18n.T("没查到实现：%s"), i18n.T("%s 没找到光标处的实现"))
}

// GoToTypeDefinition 跳到 d 光标处那个名字的类型的定义。
func (lm Mod) GoToTypeDefinition(d *docs.Doc) {
	if lm.refuse(d, needTypeDefinition()) {
		return
	}
	lm.locateOnly(lsp.AtTypeDefinition, d, d.Caret(), i18n.T("没查到类型定义：%s"), i18n.T("%s 没找到光标处的类型定义"))
}

// locateOnly 问只有语言服务器知道的位置：没有按名字找可退，等得久一些（LSPRefTimeout）；出错、超时说没查到和为什么（failed），
// 服务器说没有才说没找到（none）——两句话差得远，超时了说"没有实现"是骗人。
func (lm Mod) locateOnly(at lsp.Place, d *docs.Doc, off int, failed, none string) {
	lm.lspLocate(at, d, off, LSPRefTimeout, func(server string, err error) {
		if err != nil {
			lm.h.SayFailed(fmt.Sprintf(failed, lspErrText(err)))
			return
		}
		lm.h.SayNot(fmt.Sprintf(none, server))
	})
}

// goToDefinitionByName 按名字找定义（没有语言服务器、或它没给出结果时）；off 不在名字上返回 false。
func (lm Mod) goToDefinitionByName(d *docs.Doc, off int) bool {
	lm.st().defWait = nil
	if !CanGoToDefinition(d) {
		return true
	}
	word, _, qual := identAt(d.Buf, off)
	if word == "" {
		return false
	}
	for _, r := range lm.h.Repos() {
		lm.h.EnsureFiles(r)
	}
	lm.refreshSymbols()
	if lm.defPending() {
		lm.st().defWait = &defWait{d: d, word: word, qual: qual, ver: d.Buf.Version(), off: off}
		lm.h.Say(i18n.Tf("正在建符号索引，建好了跳到 %s 的定义…", word))
		return true
	}
	lm.resolveDefinition(d, word, qual, off)
	return true
}

// defPending 是索引还不全：还在建，或者有仓库的文件列表还在读（读完了才能往索引里加）。
func (lm Mod) defPending() bool {
	if lm.st().syms.building {
		return true
	}
	for _, r := range lm.h.Repos() {
		if !lm.h.Files(r).Loaded && lm.h.Files(r).Loading {
			return true
		}
	}
	return false
}

// FilesLoaded 是一个仓库的文件列表读到了（LoadFiles）：有等着的跳转、等着标定义的引用就把它加进索引。
func (lm Mod) FilesLoaded() {
	if lm.st().defWait != nil || lm.st().declWait != nil {
		lm.refreshSymbols()
		lm.defIndexed()
	}
}

// defIndexed 是索引建完一批、或文件列表读到时调：有等着的跳转、索引全了、而且标签和光标都没动，就接着找；按名字搜的引用标上定义。
func (lm Mod) defIndexed() {
	if pl := lm.st().declWait; pl != nil && !lm.defPending() {
		lm.st().declWait = nil
		lm.markIndexed(pl)
	}
	w := lm.st().defWait
	if w == nil || lm.defPending() {
		return
	}
	lm.st().defWait = nil
	d := lm.h.CurrentDoc()
	if d != w.d || d.Buf == nil || d.Buf.Version() != w.ver || d.Caret() != w.off {
		return
	}
	lm.resolveDefinition(d, w.word, w.qual, w.off)
}

// resolveDefinition 找 word 的定义并跳过去（或开面板、提示）。
func (lm Mod) resolveDefinition(d *docs.Doc, word, qual string, off int) {
	sites := lm.definitions(word)
	here := d.Buf.Pos(off).Line
	self := false
	sites = slices.DeleteFunc(sites, func(s defSite) bool {
		if s.abs == d.Abs && s.line == here {
			self = true
			return true
		}
		return false
	})
	if len(sites) == 0 {
		if self {
			lm.h.SayNot(i18n.Tf("这里就是 %s 的定义", word))
		} else {
			lm.h.SayNot(i18n.Tf("没找到 %s 的定义", word))
		}
		return
	}
	sites = narrowDefs(sites, d, qual)
	if len(sites) == 1 {
		s := sites[0]
		if lm.h.RepoFor(s.r.Root) != s.r {
			return
		}
		lm.h.OpenAt(s.r, s.rel, docs.Jump{Line: s.line})
		return
	}
	lm.h.ShowDefs(word, d, qual, nil, "")
}

// definitions 是所有仓库里名字正好是 word 的声明：开着的文件按标签的大纲，别的按索引。
func (lm Mod) definitions(word string) []defSite {
	var out []defSite
	open := map[string]bool{}
	for _, od := range lm.h.AllDocs() {
		if !od.IsFile() || od.Buf == nil || od.Abs == "" || open[od.Abs] {
			continue
		}
		r, rel := lm.h.RepoOfPath(od.Abs)
		if r == nil {
			continue
		}
		open[od.Abs] = true
		t := od.Outline()
		if t == nil {
			continue
		}
		for _, f := range t.Flat {
			if f.Name == word && isDefKind(f.Kind) {
				out = append(out, defSite{r: r, rel: rel, abs: od.Abs, detail: f.Detail, kind: f.Kind, line: f.Line})
			}
		}
	}
	live := map[*repo.Repo]bool{}
	for _, r := range lm.h.Repos() {
		live[r] = true
	}
	ix := &lm.st().syms
	for _, abs := range ix.defFiles(word) {
		f := ix.files[abs]
		if open[abs] || !live[f.r] {
			continue
		}
		for _, s := range f.syms {
			k := s.Kind
			if s.Name == word && isDefKind(k) {
				out = append(out, defSite{r: f.r, rel: f.rel, abs: abs, detail: s.Detail, kind: k, line: int(s.Line)})
			}
		}
	}
	slices.SortFunc(out, func(x, y defSite) int {
		return cmp.Or(strings.Compare(x.r.Name, y.r.Name), strings.Compare(x.rel, y.rel), x.line-y.line)
	})
	return out
}

// narrowDefs 在好几处同名的里先挑可能是的：限定词和目录名一样的（Go 的包、Python 的模块目录），
// 没限定词时这个文件里的、再是同一目录的；挑不出来原样返回（按离 d 近排好，面板照这个顺序列）。
func narrowDefs(sites []defSite, d *docs.Doc, qual string) []defSite {
	if len(sites) < 2 {
		return sites
	}
	dir := path.Dir(d.Rel)
	pick := func(keep func(s defSite) bool) []defSite {
		var out []defSite
		for _, s := range sites {
			if keep(s) {
				out = append(out, s)
			}
		}
		return out
	}
	if qual != "" {
		if got := pick(func(s defSite) bool { return path.Base(path.Dir(s.rel)) == qual }); len(got) > 0 {
			return got
		}
		// 限定词是变量（db.Users()）：还是本仓库的靠前，别的照常排
	} else {
		if got := pick(func(s defSite) bool { return s.abs == d.Abs }); len(got) > 0 {
			return got
		}
		if got := pick(func(s defSite) bool { return s.r.Root == d.Root && path.Dir(s.rel) == dir }); len(got) > 0 {
			return got
		}
	}
	out := slices.Clone(sites)
	slices.SortStableFunc(out, func(x, y defSite) int { return defDistance(x, d) - defDistance(y, d) })
	return out
}

// defDistance 是一处声明离 d 有多远：同一文件、同一目录、同一仓库、别的仓库。
func defDistance(s defSite, d *docs.Doc) int {
	switch {
	case s.abs == d.Abs:
		return 0
	case s.r.Root == d.Root && path.Dir(s.rel) == path.Dir(d.Rel):
		return 1
	case s.r.Root == d.Root:
		return 2
	}
	return 3
}

// Indexing 是工作区符号的索引还在建。
func (lm Mod) Indexing() bool { return lm.st().syms.building }

// DefinitionItems 是面板里 "#名字" 在跳到定义之后（showDefs）的列表：只列名字正好是它的，离来的文件 d 近的在前，
// qual 是跳的时候的限定词。
func (lm Mod) DefinitionItems(word string, d *docs.Doc, qual string) ([]Item, string) {
	sites := lm.definitions(word)
	if d != nil && d.Buf != nil {
		here := d.Buf.Pos(d.Caret()).Line
		sites = slices.DeleteFunc(sites, func(s defSite) bool { return s.abs == d.Abs && s.line == here })
		sites = narrowDefs(sites, d, qual)
	}
	items := make([]Item, 0, len(sites))
	for _, s := range sites {
		items = append(items, Item{Kind: ItemSymbol, Text: word, Hits: lspWordHits(word), Detail: s.detail, Sym: s.kind,
			Loc: repo.Path(lm.h.Repos(), s.r.Name, s.rel) + ":" + strconv.Itoa(s.line+1), Repo: s.r, Path: s.rel, Jump: docs.Jump{Line: s.line}})
	}
	note := i18n.Tn("%s 有 %d 处定义；改了输入就是按名字模糊找", word, len(items))
	if lm.st().syms.building {
		note = i18n.Tf("正在建索引 %d / %d…", lm.st().syms.done, lm.st().syms.total)
	}
	return items, note
}
