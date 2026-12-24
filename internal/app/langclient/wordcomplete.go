package langclient

import (
	"iter"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是按词补全：没有语言服务器，补全的候选是
//   - 这个文件里的词（光标附近 wordWindow 以内，离光标近的在前），在大纲里的带上种类（函数、类型……）；
//   - 开着的同一种语言的文件里的词（按标签和内容版本记着，wordCache）；
//   - 符号索引（symindex.go）建过的话，同一仓库同一种语言的文件里声明的名字，小字写在哪个文件。
// 和片段一起交给编辑器（Complete）。代码文件敲字就出（设置"敲字时提示补全"，默认开），Markdown、纯文本只在 ⌃Space 时给。
// 回车会接补全，所以敲完一个整词（"nil"）时列表里正好是它的那项要拿掉，不然回车换不了行：CompleteTick 每帧看一眼。

const (
	wordWindow   = 128 << 10 // 这个文件只扫光标前后这么多字节
	wordOtherMax = 1 << 20   // 别的开着的文件超过这么大不扫
	wordMinRunes = 3         // 短于这么多字的词不给
	wordMaxBytes = 64        // 长于这么多字节的不给（多半是哈希、base64）
	wordMaxItems = 400       // 一次最多给多少个词
	wordOtherDoc = 20        // 最多扫几个别的开着的文件
)

// wordCache 是别的开着的文件里的词（按标签、内容版本记），和这次给出去的那批词（offer）。
type wordCache struct {
	docs  map[*docs.Doc]wordList
	offer *wordOffer
}

type wordList struct {
	ver   uint64
	words []string
}

// wordOffer 是给编辑器的那批补全：从 start 开始的词，给的时候缓冲区的版本和光标。
type wordOffer struct {
	d     *docs.Doc
	start int
	ver   uint64
	cur   int
	items []text.Completion
	extra int // 见 docs.Completions
}

// Complete 是编辑器要补全时（敲字、⌃Space，State.OnCompletion）：片段在前、词在后，一起给。
func (lm Mod) Complete(d *docs.Doc, req text.CompletionRequest) {
	snips, offer := lm.snippetCompletions(d, req)
	SnippetsOf(d).Offer = offer
	words := lm.wordItems(d, req)
	items := append(snips, words...)
	lm.st().words.offer = nil
	defer lm.lspComplete(d, req, items, len(snips)) // 语言服务器开着时再问它，回来合并（lspcomplete.go）
	if len(items) == 0 {
		return
	}
	start := req.Offset - len(req.Prefix)
	if len(words) > 0 {
		lm.st().words.offer = &wordOffer{d: d, start: start, ver: d.Buf.Version(), cur: req.Offset, items: items}
	}
	showCompletions(d, start, items, 0)
}

// autoWords 是 d 敲字时就给词：设置开着、能改的代码文件（Markdown、纯文本这些只在 ⌃Space 时给）。
func (lm Mod) autoWords(d *docs.Doc) bool {
	if lm.h.Settings().NoWordComplete || d.Buf.Language() == nil {
		return false
	}
	return !docs.IsProse(d.Name())
}

// wordItems 是补全里的词：匹配 req.Prefix（字按顺序出现、不分大小写）的，以它开头的在前；不给正好等于它的。
// 先是这个文件里光标附近的，再是开着的同一种语言的文件里的，再是符号索引里同一仓库的；够了就不往后找。
func (lm Mod) wordItems(d *docs.Doc, req text.CompletionRequest) []text.Completion {
	if !snipEditable(d) || SnippetsOf(d).Active != nil || !req.Explicit && (req.Prefix == "" || !lm.autoWords(d)) {
		return nil
	}
	p := &wordPick{low: strings.ToLower(req.Prefix), seen: map[string]bool{req.Prefix: true}}
	p.addNear(d, req)
	open := lm.addOpenWords(p, d)
	lm.addIndexedWords(p, d, open)
	out := append(p.first, p.rest...)
	return out[:min(len(out), wordMaxItems)]
}

// addNear 收下这个文件里光标附近的词，近的在前。种类看上次解析的大纲（每个键都整篇解析太贵，见 TestTypingNoFullRecompute）。
func (p *wordPick) addNear(d *docs.Doc, req text.CompletionRequest) {
	matches := func(w string) bool { _, ok := wordMatch(w, p.low); return ok }
	kinds := map[string]outline.Kind{}
	if t := d.LastOutline(); t != nil {
		for _, f := range t.Flat {
			if isDefKind(f.Kind) && matches(f.Name) {
				kinds[f.Name] = f.Kind
			}
		}
	}
	for w := range nearWords(d.Buf, req.Offset, req.Offset-len(req.Prefix), matches) {
		kind := text.CompletionText
		if k, ok := kinds[w]; ok {
			kind = completionKind(k)
		}
		if !p.add(text.Completion{Label: w, Kind: kind}) {
			break
		}
	}
}

// addOpenWords 收下开着的、和 d 同一种语言的文件里的词（至多 wordOtherDoc 个文件）；返回看过的文件（和 d），索引里不用再看。
func (lm Mod) addOpenWords(p *wordPick, d *docs.Doc) (open map[string]bool) {
	fam := langFamily(d.Name())
	open = map[string]bool{d.Abs: true}
	n := 0
	for _, od := range lm.h.AllDocs() {
		if p.full() {
			break
		}
		if od == d || !od.IsFile() || od.Buf == nil || od.Abs == "" || open[od.Abs] || langFamily(od.Name()) != fam {
			continue
		}
		open[od.Abs] = true
		if n++; n > wordOtherDoc {
			break
		}
		for _, w := range lm.docWords(od) {
			if !p.add(text.Completion{Label: w, Kind: text.CompletionText, Detail: od.Name()}) {
				break
			}
		}
	}
	return open
}

// addIndexedWords 收下符号索引里和 d 同一仓库、同一种语言的定义，open 里的文件不看。索引建过才用，不为补全去建。
func (lm Mod) addIndexedWords(p *wordPick, d *docs.Doc, open map[string]bool) {
	fam := langFamily(d.Name())
	r, _ := lm.h.RepoOfPath(d.Abs)
	if r == nil || fam == "" {
		return
	}
	for abs, f := range lm.st().syms.files {
		if p.full() {
			break
		}
		if f.r != r || f.lang != fam || open[abs] {
			continue
		}
		for _, s := range f.syms {
			if isDefKind(s.Kind) && !p.add(text.Completion{Label: s.Name, Kind: completionKind(s.Kind), Detail: f.rel, Documentation: s.Detail}) {
				break
			}
		}
	}
}

// wordPick 挑补全里的词：first 是以 low 开头的，rest 是字按顺序出现的，各最多 wordMaxItems 个，重复的只要头一个。
type wordPick struct {
	low         string // 正在打的词，小写；空为什么都算（⌃Space，全进 rest）
	first, rest []text.Completion
	seen        map[string]bool
}

// full 是不用再找了：rest 满了只再找 first 的，first 满了（没有前缀时 rest 满了）就都不找。
func (p *wordPick) full() bool {
	return len(p.first) >= wordMaxItems || p.low == "" && len(p.rest) >= wordMaxItems
}

// add 收下对得上的 c，返回还要不要接着找。
func (p *wordPick) add(c text.Completion) bool {
	head, ok := wordMatch(c.Label, p.low)
	switch {
	case !ok || p.seen[c.Label]:
	case head && p.low != "":
		p.seen[c.Label] = true
		p.first = append(p.first, c)
	case len(p.rest) < wordMaxItems:
		p.seen[c.Label] = true
		p.rest = append(p.rest, c)
	}
	return !p.full()
}

// wordMatch 是 low（小写的）的字按顺序出现在 w 里（不分大小写）；head 是 w 以它开头。
func wordMatch(w, low string) (head, ok bool) {
	if low == "" {
		return true, true
	}
	head = true
	want, n := utf8.DecodeRuneInString(low)
	for _, r := range w {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		} else if r >= utf8.RuneSelf {
			r = unicode.ToLower(r)
		}
		if r != want {
			head = false
			continue
		}
		if low = low[n:]; low == "" {
			return head, true
		}
		want, n = utf8.DecodeRuneInString(low)
	}
	return false, false
}

// CompleteTick 每帧（画编辑器前）跟上 d：给过词、光标往后打了字，打出来的正好是列表里的一个词时把它拿掉重给一遍
// （回车就是换行，不是"接"一个一模一样的词）；拿完了列表就关。光标跑出那个词、换了行，这批作废。
func (lm Mod) CompleteTick(d *docs.Doc) {
	o := lm.st().words.offer
	if o == nil || o.d != d {
		return
	}
	if d.Buf == nil {
		lm.st().words.offer = nil
		return
	}
	ver := d.Buf.Version()
	if ver == o.ver {
		return
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < o.start || o.start > n || d.Buf.Pos(cur).Line != d.Buf.Pos(o.start).Line {
		lm.st().words.offer = nil
		return
	}
	typed := d.Buf.Slice(o.start, cur)
	if !isIdentText(typed) {
		lm.st().words.offer = nil
		return
	}
	forward := cur > o.cur
	o.ver, o.cur = ver, cur
	if !forward {
		return // 退格：编辑器自己的列表怎么样不知道，不去重新打开
	}
	i := slices.IndexFunc(o.items, func(c text.Completion) bool { return c.Kind != text.CompletionSnippet && c.Label == typed })
	if i < 0 {
		return
	}
	if i >= len(o.items)-o.extra {
		o.extra--
	}
	o.items = slices.Delete(slices.Clone(o.items), i, i+1)
	showCompletions(d, o.start, o.items, o.extra)
}

// nearWords 是 b 里 off 前后 wordWindow 以内 keep 要的词，离 off 近的在前（同一个词出现几处就给几次）；
// 从 skip 开始的那个词（正在打的）不算。按需一个个给：调用方够了就停（break）。
func nearWords(b *text.Buffer, off, skip int, keep func(w string) bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		n := b.Len()
		lo, hi := max(0, off-wordWindow), min(n, off+wordWindow)
		txt := b.Slice(lo, hi)
		// 每处词在 txt 里的起止（按位置排着）；词本身是 txt 的子串，不另外分配
		type occ struct{ at, end int32 }
		var occs []occ
		scanWords(txt, lo > 0, hi < n, func(w string, at int) {
			if lo+at != skip && keep(w) {
				occs = append(occs, occ{int32(at), int32(at + len(w))})
			}
		})
		// 从 off 往两边合并：先碰到的那处就是这个词离 off 最近的一处，一样近时前面的先
		rel := off - lo
		j, _ := slices.BinarySearchFunc(occs, rel, func(o occ, x int) int { return int(o.at) - x })
		i := j - 1
		for i >= 0 || j < len(occs) {
			var o occ
			if j >= len(occs) || i >= 0 && rel-int(occs[i].at) <= int(occs[j].at)-rel {
				o, i = occs[i], i-1
			} else {
				o, j = occs[j], j+1
			}
			if !yield(txt[o.at:o.end]) {
				return
			}
		}
	}
}

// docWords 是别的开着的文件 d 里的词（不重复，按出现的先后），按内容版本记着；太大的不扫。
func (lm Mod) docWords(d *docs.Doc) []string {
	ver := d.Buf.Version()
	if l, ok := lm.st().words.docs[d]; ok && l.ver == ver {
		return l.words
	}
	var words []string
	if d.Buf.Len() <= wordOtherMax {
		seen := map[string]bool{}
		scanWords(d.Buf.String(), false, false, func(w string, _ int) {
			if !seen[w] {
				w = strings.Clone(w) // 不拷的话整篇文字（最多 1 MB）跟着留在内存里
				seen[w] = true
				words = append(words, w)
			}
		})
	}
	if lm.st().words.docs == nil {
		lm.st().words.docs = map[*docs.Doc]wordList{}
	}
	lm.st().words.docs[d] = wordList{ver: ver, words: words}
	return words
}

// scanWords 对 text 里每个能补全的词（标识符，不以数字开头，wordMinRunes 到 wordMaxBytes）调 fn(词, 起点)；
// cutHead / cutTail 是 text 的头 / 尾是从中间切开的，挨着的那个词不完整、不要。
func scanWords(text string, cutHead, cutTail bool, fn func(w string, at int)) {
	for i := 0; i < len(text); {
		first, size := utf8.DecodeRuneInString(text[i:])
		if !isIdentRune(first) {
			i += size
			continue
		}
		j, runes := i, 0
		for j < len(text) {
			r, size := utf8.DecodeRuneInString(text[j:])
			if !isIdentRune(r) {
				break
			}
			j += size
			runes++
		}
		switch {
		case i == 0 && cutHead, j == len(text) && cutTail:
		case runes < wordMinRunes || j-i > wordMaxBytes || unicode.IsDigit(first):
		default:
			fn(text[i:j], i)
		}
		i = j
	}
}

// isIdentText 是 s 全是标识符里的字（空的也算）。
func isIdentText(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !isIdentRune(r) })
}

// completionKind 是大纲里的种类在补全列表里的图标。
func completionKind(k outline.Kind) text.CompletionKind {
	switch k {
	case outline.Func:
		return text.CompletionFunction
	case outline.Method:
		return text.CompletionMethod
	case outline.Type, outline.Class:
		return text.CompletionType
	case outline.Const:
		return text.CompletionConstant
	case outline.Var:
		return text.CompletionVariable
	}
	return text.CompletionText
}

// langFamily 是按扩展名分的一族语言：互相能用到名字的算一族（JS 和 TS、C 和 C++）；没扩展名的按文件名。
func langFamily(name string) string {
	ext := strings.ToLower(path.Ext(filepath.ToSlash(name)))
	switch ext {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		return "js"
	case ".c", ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx", ".m", ".mm":
		return "c"
	case ".py", ".pyw", ".pyi":
		return "py"
	case ".kt", ".kts":
		return "kt"
	case ".yaml", ".yml":
		return "yaml"
	case "":
		return strings.ToLower(path.Base(name))
	}
	return ext
}
