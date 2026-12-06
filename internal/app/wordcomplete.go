package app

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
}

// Complete 是编辑器要补全时（敲字、⌃Space，State.OnCompletion）：片段在前、词在后，一起给。
func (lm LSPMod) Complete(d *docs.Doc, req text.CompletionRequest) {
	snips, offer := lm.snippetCompletions(d, req)
	SnippetsOf(d).Offer = offer
	words := lm.wordItems(d, req)
	items := append(snips, words...)
	lm.a.Ws.lsps.words.offer = nil
	defer lm.lspComplete(d, req, items, len(snips)) // 语言服务器开着时再问它，回来合并（lspcomplete.go）
	if len(items) == 0 {
		return
	}
	start := req.Offset - len(req.Prefix)
	if len(words) > 0 {
		lm.a.Ws.lsps.words.offer = &wordOffer{d: d, start: start, ver: d.Buf.Version(), cur: req.Offset, items: items}
	}
	showCompletions(d, start, items)
}

// autoWords 是 d 敲字时就给词：设置开着、能改的代码文件（Markdown、纯文本这些只在 ⌃Space 时给）。
func (lm LSPMod) autoWords(d *docs.Doc) bool {
	if lm.a.W.Shared.Settings.NoWordComplete || d.Buf.Language() == nil {
		return false
	}
	return !docs.IsProse(d.Name())
}

// wordItems 是补全里的词：匹配 req.Prefix（字按顺序出现、不分大小写）的，以它开头的在前；不给正好等于它的。
func (lm LSPMod) wordItems(d *docs.Doc, req text.CompletionRequest) []text.Completion {
	if !snipEditable(d) || SnippetsOf(d).Active != nil || !req.Explicit && (req.Prefix == "" || !lm.autoWords(d)) {
		return nil
	}
	start := req.Offset - len(req.Prefix)
	// first（以前缀开头的）、rest（字按顺序出现的）各最多 wordMaxItems 个：rest 满了只再找 first 的；
	// first 满了、或者没有前缀（⌃Space：全进 rest）rest 满了就不再扫（full），不为用不上的词在主线程上分配
	var first, rest []text.Completion
	full := false
	seen := map[string]bool{req.Prefix: true}
	lowPrefix := strings.ToLower(req.Prefix)
	asciiPrefix := isASCIIString(lowPrefix)

	// 这个文件：光标附近的，近的在前；种类看上次解析的大纲（每个键都整篇解析太贵，见 TestTypingNoFullRecompute）
	// 只把匹配当前前缀的声明放进 kinds，避免大文件每敲一个键就建几千项的 map
	var kinds map[string]outline.Kind
	if t := d.LastOutline(); t != nil && len(t.Flat) > 0 {
		for _, f := range t.Flat {
			if !isDefKind(f.Kind) {
				continue
			}
			if lowPrefix != "" && !hasPrefixFold(f.Name, lowPrefix, asciiPrefix) && !subseqFold(f.Name, lowPrefix, asciiPrefix) {
				continue
			}
			if kinds == nil {
				kinds = map[string]outline.Kind{}
			}
			kinds[f.Name] = f.Kind
		}
	}

	add := func(w string, kind text.CompletionKind, detail, doc string, useKinds bool) bool {
		if full {
			return false
		}
		if lowPrefix == "" {
			if len(rest) >= wordMaxItems || seen[w] {
				return true
			}
			if useKinds && len(kinds) > 0 {
				if sk, ok := kinds[w]; ok {
					kind = completionKind(sk)
				}
			}
			seen[w] = true
			rest = append(rest, text.Completion{Label: w, Kind: kind, Detail: detail, Documentation: doc})
		} else if hasPrefixFold(w, lowPrefix, asciiPrefix) {
			if seen[w] {
				return true
			}
			if useKinds && len(kinds) > 0 {
				if sk, ok := kinds[w]; ok {
					kind = completionKind(sk)
				}
			}
			seen[w] = true
			first = append(first, text.Completion{Label: w, Kind: kind, Detail: detail, Documentation: doc})
		} else if len(rest) >= wordMaxItems || !subseqFold(w, lowPrefix, asciiPrefix) || seen[w] {
			return true // 以前缀开头与否只看词本身，这个词以后也进不了 first，不用记 seen
		} else {
			if useKinds && len(kinds) > 0 {
				if sk, ok := kinds[w]; ok {
					kind = completionKind(sk)
				}
			}
			seen[w] = true
			rest = append(rest, text.Completion{Label: w, Kind: kind, Detail: detail, Documentation: doc})
		}
		full = len(first) >= wordMaxItems || lowPrefix == "" && len(rest) >= wordMaxItems
		return !full
	}

	for w := range nearWords(d.Buf, req.Offset, start, lowPrefix, asciiPrefix) {
		if !add(w, text.CompletionText, "", "", true) {
			break
		}
	}

	// 开着的同一种语言的文件
	fam := langFamily(d.Name())
	all := lm.edTabs().AllDocs()
	open := map[string]bool{d.Abs: true}
	n := 0
	for _, od := range all {
		if full {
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
			if !add(w, text.CompletionText, od.Name(), "", false) {
				break
			}
		}
	}
	lm.pruneWords(all)

	// 符号索引里同一仓库的（建过才用，不为补全去建）
	if r, _ := lm.a.Ws.repoOfPath(d.Abs); r != nil && fam != "" {
		for abs, f := range lm.a.Ws.lsps.syms.files {
			if full {
				break
			}
			if f.r != r || open[abs] {
				continue
			}
			fl := f.lang
			if fl == "" {
				fl = langFamily(f.rel)
			}
			if fl != fam {
				continue
			}
			for _, s := range f.syms {
				k := outline.Kind(s.Kind)
				if isDefKind(k) && !add(s.Name, completionKind(k), f.rel, s.Detail, false) {
					break
				}
			}
		}
	}
	out := append(first, rest...)
	return out[:min(len(out), wordMaxItems)]
}

// CompleteTick 每帧（画编辑器前）跟上 d：给过词、光标往后打了字，打出来的正好是列表里的一个词时把它拿掉重给一遍
// （回车就是换行，不是"接"一个一模一样的词）；拿完了列表就关。光标跑出那个词、换了行，这批作废。
func (lm LSPMod) CompleteTick(d *docs.Doc) {
	o := lm.a.Ws.lsps.words.offer
	if o == nil || o.d != d {
		return
	}
	if d.Buf == nil {
		lm.a.Ws.lsps.words.offer = nil
		return
	}
	ver := d.Buf.Version()
	if ver == o.ver {
		return
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < o.start || o.start > n || d.Buf.Pos(cur).Line != d.Buf.Pos(o.start).Line {
		lm.a.Ws.lsps.words.offer = nil
		return
	}
	typed := d.Buf.Slice(o.start, cur)
	if !isIdentText(typed) {
		lm.a.Ws.lsps.words.offer = nil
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
	o.items = slices.Delete(slices.Clone(o.items), i, i+1)
	showCompletions(d, o.start, o.items)
}

// nearWords 是 b 里 off 前后 wordWindow 以内的词，离 off 近的在前（按出现顺序由近到远给，调用方去重）；
// 从 skip 开始的那个词（正在打的）不算。有前缀时边扫边筛，只留匹配前缀或子序列的，省掉几万个无关词的切片与合并开销。
func nearWords(b *text.Buffer, off, skip int, lowPrefix string, asciiPrefix bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		n := b.Len()
		lo, hi := max(0, off-wordWindow), min(n, off+wordWindow)
		txt := b.Slice(lo, hi)
		// 每处词在 txt 里的起止（按位置排着）；词本身是 txt 的子串，不另外分配
		type occ struct{ at, end int32 }
		var occBuf [256]occ
		occs := occBuf[:0]
		if lowPrefix == "" && len(txt) > 2048 {
			occs = make([]occ, 0, min(len(txt)/8, 4096))
		}
		scanWords(txt, lo > 0, hi < n, func(w string, at int) {
			if lo+at == skip {
				return
			}
			if lowPrefix != "" && !hasPrefixFold(w, lowPrefix, asciiPrefix) && !subseqFold(w, lowPrefix, asciiPrefix) {
				return
			}
			occs = append(occs, occ{int32(at), int32(at + len(w))})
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
func (lm LSPMod) docWords(d *docs.Doc) []string {
	ver := d.Buf.Version()
	if l, ok := lm.a.Ws.lsps.words.docs[d]; ok && l.ver == ver {
		return l.words
	}
	var words []string
	if d.Buf.Len() <= wordOtherMax {
		seen := map[string]bool{}
		var b strings.Builder
		var ends []int
		scanWords(d.Buf.String(), false, false, func(w string, _ int) {
			if !seen[w] {
				seen[w] = true
				b.WriteString(w)
				ends = append(ends, b.Len())
			}
		})
		// 把提取出的词拷进一块紧凑的字符串再切片，避免子串钉住高达 1 MB 的整篇 d.Buf.String()
		if len(ends) > 0 {
			packed := b.String()
			words = make([]string, len(ends))
			start := 0
			for i, end := range ends {
				words[i] = packed[start:end]
				start = end
			}
		}
	}
	if lm.a.Ws.lsps.words.docs == nil {
		lm.a.Ws.lsps.words.docs = map[*docs.Doc]wordList{}
	}
	lm.a.Ws.lsps.words.docs[d] = wordList{ver: ver, words: words}
	return words
}

// pruneWords 丢掉已经关了的标签记着的词。
func (lm LSPMod) pruneWords(all []*docs.Doc) {
	for d := range lm.a.Ws.lsps.words.docs {
		if !slices.Contains(all, d) {
			delete(lm.a.Ws.lsps.words.docs, d)
		}
	}
	if o := lm.a.Ws.lsps.words.offer; o != nil && !slices.Contains(all, o.d) {
		lm.a.Ws.lsps.words.offer = nil
	}
}

// isASCIIIdent 是 ASCII 标识符字节：字母、数字、下划线、JS 的 $（不用包级查表，避免增加 pkg-vars/app）。
func isASCIIIdent(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '$'
}

// isASCIIString 是 s 全由 ASCII 字节组成。
func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// scanWords 对 text 里每个能补全的词（标识符，不以数字开头，wordMinRunes 到 wordMaxBytes）调 fn(词, 起点)；
// cutHead / cutTail 是 text 的头 / 尾是从中间切开的，挨着的那个词不完整、不要。
func scanWords(text string, cutHead, cutTail bool, fn func(w string, at int)) {
	n := len(text)
	for i := 0; i < n; {
		c := text[i]
		var firstDigit bool
		var j, runes int
		if c < utf8.RuneSelf {
			if !isASCIIIdent(c) {
				i++
				continue
			}
			firstDigit = '0' <= c && c <= '9'
			j, runes = i+1, 1
		} else {
			r, size := utf8.DecodeRuneInString(text[i:])
			if !isIdentRune(r) {
				i += size
				continue
			}
			firstDigit = unicode.IsDigit(r)
			j, runes = i+size, 1
		}
		for j < n {
			b := text[j]
			if b < utf8.RuneSelf {
				if !isASCIIIdent(b) {
					break
				}
				j++
				runes++
			} else {
				r, sz := utf8.DecodeRuneInString(text[j:])
				if !isIdentRune(r) {
					break
				}
				j += sz
				runes++
			}
		}
		switch {
		case i == 0 && cutHead, j == n && cutTail:
		case runes < wordMinRunes || j-i > wordMaxBytes || firstDigit:
		default:
			fn(text[i:j], i)
		}
		i = j
	}
}

// hasPrefixFold 是 w 以已小写的 lowPrefix 开头（不分大小写）：纯 ASCII 前缀零分配快路径，遇非 ASCII 退回 Unicode。
func hasPrefixFold(w, lowPrefix string, asciiPrefix bool) bool {
	if lowPrefix == "" {
		return true
	}
	if !asciiPrefix {
		return strings.HasPrefix(strings.ToLower(w), lowPrefix)
	}
	if len(w) < len(lowPrefix) {
		return false
	}
	for i := 0; i < len(lowPrefix); i++ {
		c := w[i]
		want := lowPrefix[i]
		if c == want {
			continue
		}
		if c >= utf8.RuneSelf {
			return strings.HasPrefix(strings.ToLower(w), lowPrefix)
		}
		var mask byte
		if 'a' <= want && want <= 'z' {
			mask = 0x20
		}
		if (c | mask) != want {
			return false
		}
	}
	return true
}

// subseqFold 是已小写的 lowPrefix 的字按顺序出现在 w 里（不分大小写）：纯 ASCII 零分配快路径，遇非 ASCII 退回 Unicode。
func subseqFold(w, lowPrefix string, asciiPrefix bool) bool {
	if lowPrefix == "" {
		return true
	}
	if !asciiPrefix {
		return subseqLower(strings.ToLower(w), lowPrefix)
	}
	if len(w) < len(lowPrefix) {
		return false
	}
	j := 0
	want := lowPrefix[0]
	var mask byte
	if 'a' <= want && want <= 'z' {
		mask = 0x20
	}
	for i := 0; i < len(w); i++ {
		c := w[i]
		if c >= utf8.RuneSelf {
			return subseqLower(strings.ToLower(w[i:]), lowPrefix[j:])
		}
		if (c | mask) == want {
			j++
			if j == len(lowPrefix) {
				return true
			}
			want = lowPrefix[j]
			if 'a' <= want && want <= 'z' {
				mask = 0x20
			} else {
				mask = 0
			}
		}
	}
	return false
}

func subseqLower(lowW, lowQ string) bool {
	for _, c := range lowQ {
		i := strings.IndexRune(lowW, c)
		if i < 0 {
			return false
		}
		lowW = lowW[i+utf8.RuneLen(c):]
	}
	return true
}

// isIdentText 是 s 全是标识符里的字（空的也算）。
func isIdentText(s string) bool {
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if !isASCIIIdent(c) {
				return false
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if !isIdentRune(r) {
			return false
		}
		i += sz
	}
	return true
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
