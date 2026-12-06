package app

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是搜索编辑器：把一次搜索的结果开成一个只读的纯文本标签（docs.SearchDoc），每处带前后几行上下文，
// 能整页滚着看、用编辑器自己的 ⌘F 再找。双击 / 回车 / ⌘点一行打开那个文件到那一行；顶栏"重新搜索"按标签记的条件和范围重搜、重写。
// 上下文行是开的时候照搜索读文件的规矩重读磁盘取的（search.ReadText），只在后台读，读完就丢。

// SearchContexts 是顶栏"上下文 N 行"菜单的几档。
var SearchContexts = []int{0, 1, 2, 3, 5}

// searchLineMax 是搜索编辑器里一行最多多少字节：再长的（压缩过的 JS）截成匹配附近的一段，前后加 …。
const searchLineMax = 400

// searchSrc 是搜索编辑器标签记着的：按什么条件、在哪搜的，结果（只有没排除的几处）。
type searchSrc struct {
	q         search.Query
	scope     *SearchScope // nil 是全部仓库
	res       search.Result
	dismissed int // 开的时候在搜索页排除了几处（表头写上；重搜之后清零）
	running   bool
	cancel    context.CancelFunc
	gen       core.Latest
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

// searchSrcOf 是搜索编辑器标签记着的条件；不是搜索编辑器的为 nil。
// stopDocSearch 停掉搜索结果标签 d 背后在跑的搜索（标签关了时）；不是搜索结果标签不做什么。
func (sm SearchMod) stopDocSearch(d *docs.Doc) {
	if src := searchSrcOf(d); src != nil {
		src.stop()
	}
}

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

// OpenSearchEditor 把搜索页现在显示的结果（没排除的几处）开成搜索编辑器（摘要行的图标、表头右键、search.openInEditor）：
// 同一个查询的标签已经开着就重写它。还没有结果、正在搜就等搜完再开。
func (sm SearchMod) OpenSearchEditor() {
	s := &sm.a.Ws.Search
	switch {
	case s.Running && !s.Done:
		s.aux.toEditor = s.gen.Count()
	case !s.CanOpenSearchEditor():
		sm.a.Ws.Toast = i18n.T("没有能打开的搜索结果")
	default:
		sm.openSearchEditor()
	}
}

// SearchToEditor 是搜索框里的 ⌥⏎：按框里的条件搜（框里的就是显示着的结果就不重搜），搜完开成搜索编辑器。
func (sm SearchMod) SearchToEditor() {
	s := &sm.a.Ws.Search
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
	s := &sm.a.Ws.Search
	if s.Res.Err != nil || len(s.Rows) == 0 {
		sm.a.Ws.Toast = i18n.T("没有能打开的搜索结果")
		return
	}
	res := s.Res
	res.Matches = make([]search.Match, 0, len(s.Res.Matches))
	for _, m := range s.Res.Matches {
		if !s.dismissed[keyOf(m)] {
			res.Matches = append(res.Matches, m)
		}
	}
	src := &searchSrc{q: s.resQ, res: res, dismissed: s.Dismissed()}
	if sc := s.Scope; sc != nil {
		cp := *sc
		src.scope = &cp
	}
	d := docs.NewSearchDoc(searchDocTitle(src.q))
	if old := sm.edTabs().reuse(d.Key(), true); old != nil {
		d = old
		if o := searchSrcOf(d); o != nil {
			o.stop()
		}
	} else {
		sm.edTabs().addDoc(d, true)
	}
	d.Search.Src, d.Search.Lines = src, sm.a.Ws.Search.EditorLines
	sm.fillSearchDoc(d)
	sm.win().RequestFocus(FocusEditor)
}

// searchDocTitle 是搜索编辑器标签的名字：搜索: foo（换行画成 ⏎，太长截到 40 个字）。
func searchDocTitle(q search.Query) string {
	return i18n.Tf("搜索: %s", shortQuery(q.Text, 40))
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
	gen, res, q, dismissed, n := d.Gen.Count(), src.res, src.q, src.dismissed, d.Search.Lines
	scope := ""
	if src.scope != nil {
		scope = src.scope.Label()
	}
	type docText struct {
		text string
		hits []docs.SearchHit
	}
	core.Go(wsScope(sm.a), func(context.Context) (docText, error) {
		text, hits := SearchEditorText(res, q, scope, dismissed, n, diskLines(q))
		return docText{text, hits}, nil
	}, func(t docText, err error) {
		if err == nil && d.Gen.Is(gen) { // 换工作区时 d.Gen 也作废了，err 只是提前认出来
			d.SetSearchText(t.text, t.hits)
		}
	})
}

// diskLines 照搜索读文件的规矩（大小上限按 q）读一个文件、切成行（不带换行和开头的 BOM，末尾的换行后面不算一行）：
// 读不了、二进制的为 nil。单次 SearchEditorText 内复用读盘缓冲与行切片（调用方逐文件同步消费、不保留返回的切片）。
func diskLines(q search.Query) func(root, rel string) []string {
	var buf []byte
	var ls []string
	limit := q.MaxSize()
	return func(root, rel string) []string {
		raw, _, _, err := files.ReadRegularInto(filepath.Join(root, filepath.FromSlash(rel)), &buf, limit)
		if err != nil {
			return nil
		}
		var text string
		if len(raw) > 0 {
			if !git.IsBinary(raw) && utf8.Valid(raw) {
				b := raw
				// 开头的 UTF-8 BOM 不算第一行的字：搜索的列不算它（search 的 bomLen），这里也去掉，第一行的高亮才对得上
				if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
					b = b[3:]
				}
				if len(b) > 0 {
					text = unsafe.String(unsafe.SliceData(b), len(b))
				}
			} else {
				dec := textenc.DecodeWith(raw, "", true, false)
				if dec.Enc == textenc.Binary {
					return nil
				}
				text = strings.TrimPrefix(dec.Text, "\ufeff")
			}
		}
		ls = ls[:0]
		for {
			i := strings.IndexByte(text, '\n')
			if i < 0 {
				if len(ls) == 0 || text != "" { // 末尾的换行后面不算一行
					ls = append(ls, strings.TrimSuffix(text, "\r"))
				}
				break
			}
			ls = append(ls, strings.TrimSuffix(text[:i], "\r"))
			text = text[i+1:]
		}
		return ls
	}
}

// ResearchSearchDoc 是搜索编辑器顶栏的"重新搜索"：按标签记的条件和范围在后台重搜，搜完重写标签（光标留在原来那行）。
// 范围那个仓库已经不在列表里了就改成搜全部。
func (sm SearchMod) ResearchSearchDoc(d *docs.Doc) {
	src := searchSrcOf(d)
	if src == nil || src.running {
		return
	}
	roots, fill, gone := sm.rootsIn(src.scope)
	if gone {
		sm.a.Ws.Toast = i18n.Tf("%s 已经不在列表里了，改成搜全部", src.scope.Repo)
		src.scope = nil
	}
	ws := wsScope(sm.a) // 换了工作区 / 关了窗口：标签已经不在了，不再回写
	ctx, cancel := context.WithCancel(ws.Ctx)
	gen := src.gen.Next()
	src.running, src.cancel = true, cancel
	q, n := src.q, d.Search.Lines
	scope := ""
	if src.scope != nil {
		scope = src.scope.Label()
	}
	up := sm.a.W.Update
	core.Spawn(func() {
		fill()
		res := search.Search(ctx, roots, q)
		var text string
		var hits []docs.SearchHit
		if ctx.Err() == nil {
			text, hits = SearchEditorText(res, q, scope, 0, n, diskLines(q))
		}
		up(func() {
			if !ws.Alive() || !src.gen.Is(gen) {
				return
			}
			src.running, src.cancel = false, nil
			src.res, src.dismissed = res, 0
			d.SetSearchText(text, hits)
		})
	})
}

// SetSearchLines 是顶栏"上下文 N 行"菜单：记在窗口上（之后开的搜索编辑器也用它，不存设置），重写这个标签。
func (sm SearchMod) SetSearchLines(d *docs.Doc, n int) {
	sm.a.Ws.Search.EditorLines = n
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
	r := sm.a.RepoFor(h.Root)
	if r == nil {
		sm.a.Ws.Toast = i18n.Tf("%s 已经不在列表里了", filepath.Base(h.Root))
		return
	}
	j := docs.Jump{Line: h.Line}
	if m != nil {
		j.Col, j.Len = m.Col, m.Len
	}
	sm.edOpen().OpenAt(r, h.Path, j, false)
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
func SearchEditorText(res search.Result, q search.Query, scope string, dismissed, ctx int, lines func(root, rel string) []string) (string, []docs.SearchHit) {
	w := &searchWriter{hits: make([]docs.SearchHit, 0, min(len(res.Matches)*2+8, 16384))}
	w.line(searchHeader(res, q, scope, dismissed), docs.SearchHit{})
	ms := res.Matches
	for i := 0; i < len(ms); {
		j := i + 1
		for j < len(ms) && ms[j].Root == ms[i].Root && ms[j].Path == ms[i].Path {
			j++
		}
		w.line("", docs.SearchHit{})
		w.file(ms[i:j], lines(ms[i].Root, ms[i].Path), ctx)
		i = j
	}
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
	parts := []string{"“" + shortQuery(q.Text, 200) + "”"}
	if q.CaseSensitive {
		parts = append(parts, i18n.T("区分大小写"))
	}
	if q.WholeWord {
		parts = append(parts, i18n.T("全字"))
	}
	if q.Regexp {
		parts = append(parts, i18n.T("正则"))
	}
	if q.Include != "" {
		parts = append(parts, i18n.Tf("包含 %s", q.Include))
	}
	if q.Exclude != "" {
		parts = append(parts, i18n.Tf("排除 %s", q.Exclude))
	}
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
	b    strings.Builder
	hits []docs.SearchHit
	num  [24]byte // strconv.AppendInt 复用，避免每行 fmt.Sprintf 分配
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

// writePrefix 写入 "  %*d" + sep（右对齐行号，零分配）。
func (w *searchWriter) writePrefix(width, num int, sep string) {
	w.b.WriteString("  ")
	ds := strconv.AppendInt(w.num[:0], int64(num), 10)
	for pad := width - len(ds); pad > 0; pad-- {
		w.b.WriteByte(' ')
	}
	w.b.Write(ds)
	w.b.WriteString(sep)
}

// file 写一个文件：文件名那行，下面每段连着的行（匹配行和上下文），段之间一行 ⋯。ms 是这个文件的几处，ls 是它的所有行（可以为 nil）。
func (w *searchWriter) file(ms []search.Match, ls []string, ctx int) {
	m0 := ms[0]
	w.nextLine()
	w.b.WriteString(m0.Repo)
	w.b.WriteByte('/')
	w.b.WriteString(m0.Path)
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
	width := len(strconv.AppendInt(w.num[:0], int64(spans[len(spans)-1].hi+1), 10))
	k := 0 // ms 里下一处
	for si, sp := range spans {
		if si > 0 {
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
				w.writePrefix(width, ln+1, "  ")
				w.b.WriteString(text)
				w.hits = append(w.hits, h)
				continue
			}
			w.nextLine()
			w.writePrefix(width, ln+1, ": ")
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
