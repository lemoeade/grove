package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
)

// 这个文件是搜索编辑器：把一次搜索的结果开成一个只读的纯文本标签（docs.SearchDoc），每处带前后几行上下文，
// 能整页滚着看、用编辑器自己的 ⌘F 再找。双击 / 回车 / ⌘点一行打开那个文件到那一行；顶栏"重新搜索"按标签记的条件和范围重搜、重写。
// 上下文行是开的时候照搜索读文件的规矩重读磁盘取的（search.ReadText），只在后台读，读完就丢。

// SearchContexts 是顶栏"上下文 N 行"菜单的几档。
var SearchContexts = []int{0, 1, 2, 3, 5}

// defaultSearchLines 是没选过时的那一档。
const defaultSearchLines = 2

// searchLineMax 是搜索编辑器里一行最多多少字节：再长的（压缩过的 JS）截成匹配附近的一段，前后加 …。
const searchLineMax = 400

// searchSrc 是搜索编辑器标签记着的：按什么条件、在哪搜的，结果（只有没排除的几处）。
type searchSrc struct {
	q         search.Query
	scope     *SearchScope // nil 是全部仓库
	res       search.Result
	dismissed int    // 开的时候在搜索页排除了几处（表头写上；重搜之后清零）
	given     string // 列出来的是哪个语言服务器给的引用、实现；空的是搜出来的
	running   bool
	cancel    context.CancelFunc
	gen       core.Latest
}

// SearchDocGiven 是搜索编辑器 d 里的引用、实现是哪个语言服务器给的；空的是搜出来的，可以重新搜。
func SearchDocGiven(d *docs.Doc) string {
	if src := searchSrcOf(d); src != nil {
		return src.given
	}
	return ""
}

// outside 是结果里 root 本来就在工作区外面（引用列到了依赖里的文件），不是后来移除的仓库。
func (src *searchSrc) outside(root string) bool {
	return slices.ContainsFunc(src.res.Matches, func(m search.Match) bool { return m.Repo == "" && m.Root == root })
}

func (src *searchSrc) stop() {
	if src.cancel != nil {
		src.cancel()
		src.cancel = nil
	}
	src.gen.Cancel()
	src.running = false
}

// IsSearchDoc 是 d 是搜索编辑器标签（搜索结果开成的纯文本）。
func IsSearchDoc(d *docs.Doc) bool { return d != nil && d.Kind == docs.SearchDoc }

// stopDocSearch 停掉搜索结果标签 d 背后在跑的搜索（标签关了时）；不是搜索结果标签不做什么。
func (sm SearchMod) stopDocSearch(d *docs.Doc) {
	if src := searchSrcOf(d); src != nil {
		src.stop()
	}
}

// searchSrcOf 是搜索编辑器标签记着的条件；不是搜索编辑器的为 nil。
func searchSrcOf(d *docs.Doc) *searchSrc {
	if !IsSearchDoc(d) {
		return nil
	}
	src, _ := d.Search.Src.(*searchSrc)
	return src
}

// SearchDocRunning 是搜索编辑器标签在重搜。
func SearchDocRunning(d *docs.Doc) bool {
	src := searchSrcOf(d)
	return src != nil && src.running
}

// SearchDocLines 是搜索编辑器标签每处前后显示几行。
func SearchDocLines(d *docs.Doc) int { return d.Search.Lines }

// CanOpenSearchEditor 是搜索页有能开成搜索编辑器的结果（或者正在搜，搜完就开）。
func (s *SearchState) CanOpenSearchEditor() bool {
	return s.Running && !s.Done || s.Done && s.Res.Err == nil && len(s.Rows) > 0
}

// OpenSearchEditor 把搜索页现在显示的结果（没排除的几处）开成搜索编辑器（页签那一行的按钮、摘要右键、search.openInEditor）：
// 同一个查询的标签已经开着就重写它。还没有结果、正在搜就等搜完再开。
func (sm SearchMod) OpenSearchEditor() {
	s := sm.st()
	switch {
	case s.Running && !s.Done:
		s.aux.toEditor = s.gen.Count()
	case !s.CanOpenSearchEditor():
		sm.a.SayNot(i18n.T("没有能打开的搜索结果"))
	default:
		sm.openSearchEditor()
	}
}

// SearchToEditor 是搜索框里的 ⌥⏎：按框里的条件搜（框里的就是显示着的结果就不重搜），搜完开成搜索编辑器。
func (sm SearchMod) SearchToEditor() {
	s := sm.st()
	switch {
	case s.Query.Text == "":
		return
	case s.Running && !s.aux.typing.pending(): // 正在搜的就是框里的
		s.aux.toEditor = s.gen.Count()
	case s.aux.typing.pending() || !s.Done || EntryOf(s.Query) != EntryOf(s.resQ):
		sm.SearchSubmitted()
		s.aux.toEditor = s.gen.Count()
	default:
		sm.noteSearch(s.Query)
		sm.OpenSearchEditor()
	}
}

// openSearchEditor 照搜索页的结果开（或重写）搜索编辑器标签，键盘给它。
func (sm SearchMod) openSearchEditor() {
	s := sm.st()
	if s.Res.Err != nil || len(s.Rows) == 0 {
		sm.a.SayNot(i18n.T("没有能打开的搜索结果"))
		return
	}
	res := s.Res
	res.Matches = s.keptMatches()
	src := &searchSrc{q: s.resQ, res: res, dismissed: s.Dismissed()}
	if pl := sm.a.Ws.Search.places.ask; sm.places && pl != nil {
		src.given = pl.Server
	}
	if sc := s.Scope; sc != nil {
		cp := *sc
		src.scope = &cp
	}
	title := searchDocTitle(src.q)
	if sm.places { // 名字和自己搜这个词开的不一样：两个标签各是各的
		title = sm.PlacesTitle()
	}
	d := docs.NewSearchDoc(title)
	if old := sm.a.Ed().reuse(d.Key(), true); old != nil {
		d = old
		if o := searchSrcOf(d); o != nil {
			o.stop()
		}
	} else {
		sm.a.Ed().addDoc(d, true)
	}
	d.Search.Src, d.Search.Lines = src, sm.searchLines()
	sm.fillSearchDoc(d)
	sm.a.Win().RequestFocus(FocusEditor)
}

// keptMatches 是没排除的几处。
func (s *SearchState) keptMatches() []search.Match {
	idx := s.kept(0, len(s.Res.Matches))
	out := make([]search.Match, len(idx))
	for k, i := range idx {
		out[k] = s.Res.Matches[i]
	}
	return out
}

// CopySearchLine 复制第 i 处那一整行代码（结果的右键菜单）：列表里的只是一截，从磁盘上读；读不到了就用列表里的。
func (sm SearchMod) CopySearchLine(i int) {
	s := sm.st()
	if i < 0 || i >= len(s.Res.Matches) {
		return
	}
	m, lines := s.Res.Matches[i], diskLines(s.resQ)
	core.Go(wsScope(sm.a), func(context.Context) (string, error) {
		if l, ok := lineAt(lines(m.Root, m.Path), m.Line); ok {
			return l, nil
		}
		return m.Preview, nil
	}, func(text string, err error) {
		if err == nil {
			sm.a.W.Proc.CopyText(text)
			sm.a.Say(i18n.T("已复制这一行"))
		}
	})
}

// CopySearchResults 复制没排除的全部结果：一个文件一段，先是文件名，下面一行行带行号的代码（右键菜单）。
func (sm SearchMod) CopySearchResults() {
	ms, repos, lines := sm.st().keptMatches(), slices.Clone(sm.a.Ws.Repos), diskLines(sm.st().resQ)
	if len(ms) == 0 {
		return
	}
	core.Go(wsScope(sm.a), func(context.Context) (string, error) {
		w := &searchWriter{repos: repos, noGaps: true}
		w.files(ms, 0, lines)
		return w.b.String() + "\n", nil
	}, func(text string, err error) {
		if err == nil {
			sm.a.W.Proc.CopyText(text)
			sm.a.Say(i18n.Tn("已复制 %d 处结果", len(ms)))
		}
	})
}

// searchDocTitle 是搜索编辑器标签的名字：搜的那个词（换行画成 ⏎，太长截到 40 个字）。
func searchDocTitle(q search.Query) string {
	return shortQuery(q.Text, 40)
}

// shortQuery 是表头、标签名里显示的搜索词：换行画成 ⏎，超过 n 个字截掉、加 …。
func shortQuery(text string, n int) string {
	text = strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\t", " ").Replace(text)
	if utf8.RuneCountInString(text) > n {
		text = string([]rune(text)[:n]) + "…"
	}
	return text
}

// fillSearchDoc 在后台按标签记着的结果和上下文行数重读文件、生成文字，回来放进标签（第一次之前是"读取中"）。
func (sm SearchMod) fillSearchDoc(d *docs.Doc) {
	src := searchSrcOf(d)
	if src == nil {
		return
	}
	if d.Buf == nil {
		d.Loading = true
	}
	d.Gen.Cancel()
	gen, res, q, n := d.Gen.Count(), src.res, src.q, d.Search.Lines
	scope, repos := "", slices.Clone(sm.a.Ws.Repos)
	if src.scope != nil {
		scope = src.scope.Label(repos)
	}
	head := searchHeader(res, q, scope, src.dismissed)
	if src.given != "" { // 不是按条件搜出来的，不写条件
		head = searchHeader(res, search.Query{Text: q.Text}, "", src.dismissed) + " · " + src.given
	}
	type docText struct {
		text string
		hits []docs.SearchHit
	}
	core.Go(wsScope(sm.a), func(context.Context) (docText, error) {
		text, hits := searchEditorText(res, head, repos, n, diskLines(q))
		return docText{text, hits}, nil
	}, func(t docText, err error) {
		if err == nil && d.Gen.Is(gen) { // 换工作区时 d.Gen 也作废了，err 只是提前认出来
			d.SetSearchText(t.text, t.hits)
		}
	})
}

// diskLines 照搜索读文件的规矩（大小上限按 q）读一个文件、切成行（不带换行和开头的 BOM，末尾的换行后面不算一行）：
// 读不了、二进制的为 nil。
func diskLines(q search.Query) func(root, rel string) []string {
	limit := q.MaxSize()
	return func(root, rel string) []string {
		text, ok := docs.DiskText(filepath.Join(root, filepath.FromSlash(rel)), limit)
		if !ok {
			return nil
		}
		return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
}

// ResearchSearchDoc 是搜索编辑器顶栏的"重新搜索"：按标签记的条件和范围在后台重搜，搜完重写标签（光标留在原来那行）。
// 范围那个仓库已经不在列表里了就改成搜全部。
func (sm SearchMod) ResearchSearchDoc(d *docs.Doc) {
	src := searchSrcOf(d)
	if src == nil || src.running || src.given != "" {
		return
	}
	roots, fill, gone := sm.rootsIn(src.scope)
	if gone {
		sm.a.Say(i18n.Tf("%s 已经不在列表里了，改成搜全部", src.scope.Repo))
		src.scope = nil
	}
	ws := wsScope(sm.a) // 换了工作区 / 关了窗口：标签已经不在了，不再回写
	ctx, cancel := context.WithCancel(ws.Ctx)
	gen := src.gen.Next()
	src.running, src.cancel = true, cancel
	q, up := src.q, sm.a.W.Update
	core.Spawn(func() {
		fill()
		res := search.Search(ctx, roots, q)
		up(func() {
			if !ws.Alive() || !src.gen.Is(gen) {
				return
			}
			src.stop()
			src.res, src.dismissed = res, 0
			sm.fillSearchDoc(d) // 按现在的上下文行数写：搜的时候可能换过
		})
	})
}

// searchLines 是新开的搜索编辑器每处前后几行上下文：上次在顶栏菜单里选的，没选过是 2。
func (sm SearchMod) searchLines() int {
	if n := sm.a.W.Shared.SearchLines; n != nil && slices.Contains(SearchContexts, *n) {
		return *n
	}
	return defaultSearchLines
}

// SetSearchLines 是顶栏"上下文 N 行"菜单：记住（之后开的搜索编辑器也用它，下次启动也是），重写这个标签。
func (sm SearchMod) SetSearchLines(d *docs.Doc, n int) {
	if sm.searchLines() != n {
		sm.a.W.Shared.SearchLines = &n
		sm.a.MarkDirty()
	}
	if d.Search.Lines == n {
		return
	}
	d.Search.Lines = n
	sm.fillSearchDoc(d)
}

// OpenSearchHit 打开搜索编辑器里 offset 所在那一行指向的文件（预览标签）：匹配行选中那一处，上下文行、文件名那行只跳到那一行。
func (sm SearchMod) OpenSearchHit(d *docs.Doc, offset int) {
	h, m, ok := d.HitAt(offset)
	if !ok {
		return
	}
	j := docs.Jump{Line: h.Line}
	if m != nil {
		j.Col, j.Len = m.Col, m.Len
	}
	r := sm.a.RepoFor(h.Root)
	if src := searchSrcOf(d); r == nil && src != nil && src.outside(h.Root) {
		sm.a.Ed().openOutside(filepath.Join(h.Root, filepath.FromSlash(h.Path)), j, false)
		return
	}
	if r == nil {
		sm.a.SayNot(i18n.Tf("%s 已经不在列表里了", filepath.Base(h.Root)))
		return
	}
	sm.a.Ed().OpenAt(r, h.Path, j, false)
}

// SearchEditorText 生成搜索编辑器的文字和每一行指向的地方（下标是行号）。res 里只有要显示的几处（按仓库、路径、行排好），
// scope 是范围的名字（空是全部），dismissed 是排除了几处，ctx 是每处前后几行上下文，lines 取一个文件的所有行（取不到为 nil，
// 那就只用结果里的预览、不带上下文）：
//
//	# 12 处，3 个文件 · “foo” · 区分大小写 · 正则 · 包含 *.go · 范围 adv/internal
//
//	adv/internal/a.go:
//	   9  上下文
//	  10: 匹配的一行
//	  ⋯
//	  42: 又一处
//
// 重叠、挨着的上下文合并；跨行的匹配只标它开始的那一行（到行尾）；行号的宽度每个文件按它最大的那个。
func SearchEditorText(res search.Result, q search.Query, repos []*Repo, scope string, dismissed, ctx int, lines func(root, rel string) []string) (string, []docs.SearchHit) {
	return searchEditorText(res, searchHeader(res, q, scope, dismissed), repos, ctx, lines)
}

func searchEditorText(res search.Result, head string, repos []*Repo, ctx int, lines func(root, rel string) []string) (string, []docs.SearchHit) {
	w := &searchWriter{repos: repos, hits: make([]docs.SearchHit, 0, min(len(res.Matches)*2+8, 16384))}
	w.line(head, docs.SearchHit{})
	w.files(res.Matches, ctx, lines)
	return w.b.String(), w.hits
}

// searchHeader 是搜索编辑器的第一行：处数、文件数，搜索词和开关、包含 / 排除、范围。
func searchHeader(res search.Result, q search.Query, scope string, dismissed int) string {
	var b strings.Builder
	b.WriteString("# ")
	files := 0
	for i, m := range res.Matches {
		if i == 0 || m.Root != res.Matches[i-1].Root || m.Path != res.Matches[i-1].Path {
			files++
		}
	}
	switch {
	case res.Err != nil:
		b.WriteString(i18n.T(res.Err.Error()))
	case len(res.Matches) == 0:
		b.WriteString(i18n.T("没有结果"))
	case res.Truncated:
		b.WriteString(i18n.Tn("只显示前 %d 处，%d 个文件", q.MatchCap(), files))
	default:
		b.WriteString(i18n.Tn("%d 处，%d 个文件", len(res.Matches), files))
	}
	if dismissed > 0 {
		b.WriteString(i18n.Tf("（排除了 %d 处）", dismissed))
	}
	parts := append([]string{"“" + shortQuery(q.Text, 200) + "”"}, queryLimits(q)...)
	if q.Ignored {
		parts = append(parts, i18n.T("含被忽略的文件"))
	}
	if q.Big {
		parts = append(parts, i18n.T("含大文件"))
	}
	if scope != "" {
		parts = append(parts, i18n.Tf("范围 %s", scope))
	}
	b.WriteString(" · " + strings.Join(parts, " · "))
	if res.TimedOut > 0 {
		b.WriteString(i18n.Tn(" · %d 个文件正则超时", res.TimedOut))
	}
	if res.Advanced {
		b.WriteString(i18n.T(" · 高级正则"))
	}
	return b.String()
}

// searchWriter 一行一行往 Builder 里写搜索编辑器的文字，顺手记每行的命中位置。
type searchWriter struct {
	repos  []*Repo // 工作区的仓库，写路径用（repo.Path）
	noGaps bool    // 跳过的行不写 ⋯（复制结果）
	b      strings.Builder
	hits   []docs.SearchHit
}

// files 写 ms 里的每个文件，前面空一行（开头不空）。
func (w *searchWriter) files(ms []search.Match, ctx int, lines func(root, rel string) []string) {
	for i := 0; i < len(ms); {
		j := i + 1
		for j < len(ms) && ms[j].Root == ms[i].Root && ms[j].Path == ms[i].Path {
			j++
		}
		if len(w.hits) > 0 {
			w.line("", docs.SearchHit{})
		}
		w.file(ms[i:j], lines(ms[i].Root, ms[i].Path), ctx)
		i = j
	}
}

func (w *searchWriter) nextLine() {
	if len(w.hits) > 0 {
		w.b.WriteByte('\n')
	}
}

func (w *searchWriter) line(s string, h docs.SearchHit) {
	w.nextLine()
	w.b.WriteString(s)
	w.hits = append(w.hits, h)
}

// file 写一个文件：文件名那行，下面每段连着的行（匹配行和上下文），段之间一行 ⋯。ms 是这个文件的几处，ls 是它的所有行（可以为 nil）。
func (w *searchWriter) file(ms []search.Match, ls []string, ctx int) {
	m0 := ms[0]
	w.nextLine()
	w.b.WriteString(strings.ReplaceAll(MatchPath(w.repos, m0), "\n", "⏎")) // 一个文件名占一行，后面的行才对得上 hits
	w.b.WriteByte(':')
	w.hits = append(w.hits, docs.SearchHit{Root: m0.Root, Path: m0.Path, Line: m0.Line})
	type span struct{ lo, hi int }
	var spans []span
	for _, m := range ms {
		lo, hi := m.Line, m.Line
		if m.Line < len(ls) {
			lo, hi = max(0, m.Line-ctx), min(len(ls)-1, m.Line+ctx)
		}
		if n := len(spans); n > 0 && lo <= spans[n-1].hi+1 {
			spans[n-1].hi = max(spans[n-1].hi, hi)
			continue
		}
		spans = append(spans, span{lo, hi})
	}
	width := len(strconv.Itoa(spans[len(spans)-1].hi + 1))
	k := 0 // ms 里下一处
	for si, sp := range spans {
		if si > 0 && !w.noGaps {
			w.line("  ⋯", docs.SearchHit{})
		}
		for ln := sp.lo; ln <= sp.hi; ln++ {
			for k < len(ms) && ms[k].Line < ln {
				k++
			}
			e := k
			for e < len(ms) && ms[e].Line == ln {
				e++
			}
			h := docs.SearchHit{Root: m0.Root, Path: m0.Path, Line: ln}
			if e == k { // 上下文行
				l, _ := lineAt(ls, ln)
				text, _ := clipLine(l, 0)
				w.nextLine()
				fmt.Fprintf(&w.b, "  %*d  ", width, ln+1)
				w.b.WriteString(text)
				w.hits = append(w.hits, h)
				continue
			}
			w.nextLine()
			fmt.Fprintf(&w.b, "  %*d: ", width, ln+1)
			textStart := w.b.Len()
			l, ok := lineAt(ls, ln)
			text, marks := matchLine(ms[k:e], l, ok)
			for i := range marks {
				marks[i].Start += textStart
				marks[i].End += textStart
			}
			w.b.WriteString(text)
			h.Marks = marks
			w.hits = append(w.hits, h)
		}
	}
}

func lineAt(ls []string, i int) (string, bool) {
	if i < len(ls) {
		return ls[i], true
	}
	return "", false
}

// matchLine 是有匹配的那一行显示成什么、每一处标在哪（相对这一行的文字）：读到了那一行就用它，
// 没读到（文件变了、读不了）或者对不上就用第一处的预览。
func matchLine(ms []search.Match, line string, ok bool) (string, []docs.SearchMark) {
	valid := ok && utf8.ValidString(line)
	for _, m := range ms {
		if m.Col > len(line) {
			valid = false
		}
	}
	marks := make([]docs.SearchMark, len(ms))
	if !valid {
		m := ms[0]
		text, from := clipLine(m.Preview, m.PreviewCol)
		s := min(len(text), max(0, m.PreviewCol-from))
		for i, m := range ms {
			marks[i] = docs.SearchMark{Start: s, End: min(len(text), s+m.Len), Col: m.Col, Len: m.BufLen()}
		}
		return text, marks
	}
	text, from := clipLine(line, ms[0].Col)
	for i, m := range ms {
		s := min(len(text), max(0, m.Col-from))
		e := min(len(text), max(0, min(m.Col+m.Span, len(line))-from))
		marks[i] = docs.SearchMark{Start: s, End: e, Col: m.Col, Len: m.BufLen()}
	}
	return text, marks
}

// clipLine 把太长的一行截成 searchLineMax 字节左右：从 col 前 60 字节起（在字符边界上），截掉的地方画 …。
// from 是截出来的这段在原来那行里的起点减去开头 … 的长度（原来的位置减 from 就是在截出来的文字里的位置）。
func clipLine(line string, col int) (text string, from int) {
	line = strings.ToValidUTF8(line, "�")
	if len(line) <= searchLineMax {
		return line, 0
	}
	lo := search.RuneFloor(line, max(0, min(col, len(line))-60))
	hi := search.RuneCeil(line, min(len(line), lo+searchLineMax))
	text, from = line[lo:hi], lo
	if lo > 0 {
		text, from = "…"+text, lo-len("…")
	}
	if hi < len(line) {
		text += "…"
	}
	return text, from
}
