package langclient

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是语言服务器的补全。按词补全（wordcomplete.go）照旧先给片段和词，服务器开着、就绪时同时问它：
//   - LSPCompleteTimeout 以内回来、还是同一个起点、之间只打了字，就把列表换成合并的：服务器的（按 sortText）在前，
//     片段其次，词里和服务器的名字重复的拿掉，一共不超过 lspComplMax 个。列表关了、换了起点的不换。
//   - 服务器的触发字符（gopls 的 "."）后面起点是空的也问。
//   - 服务器说列表不全（isIncomplete，gopls 总是这样）时，接着打字每一键重新问（CompletionTrigger.Incomplete）。
//   - 接一项：主改动和 additionalTextEdits（自动加 import）一次 Buf.Edit 做完，一步撤销，只改内存；片段语法走
//     Grove 的片段引擎（跳位会话）。
//   - 选中的那项要文档时 Resolve（gopls 没有 resolve，ErrUnsupported 是正常的）。typescript-language-server 到 resolve
//     才给加 import 的改动（Grove 没声明能这样）：接的时候还没回来的，回来再补上（lateEdits）。
// 打字以外的改动（撤销、粘贴、别处改了）和光标离开起点都让在等的结果作废。

// LSPCompleteTimeout 是等服务器补全的时限：过了就只有片段和词（测试改）。
var LSPCompleteTimeout = 800 * time.Millisecond

const lspComplMax = 200 // 合并后的列表最多这么多项

// lspTick 是 LSPTick 上一帧看到的 d：版本、主光标、长度。
type lspTick struct {
	buf    *text.Buffer
	ver    uint64
	cur, n int
}

// lspCompl 是补全的状态：在等的请求，和最后一次合并进列表的服务器那批（接、Resolve 按它找回服务器的那项）。
type lspCompl struct {
	seq    core.Latest
	reqVer uint64 // 最后一次请求时的版本：同一版不重复问（ged 打字时 Complete 和 LSPTick 都可能问）

	// 发请求时的样子：d、起点、它之前的片段和词（不全的结果重新问时接着用）
	d     *docs.Doc
	buf   *text.Buffer
	start int
	local []text.Completion
	nsnip int // local 里前 nsnip 个是片段

	// 最后一次合并进列表的结果
	items      map[complKey]*lspComplEntry // complKey → 服务器的那项
	shown      []text.Completion           // 合并好给出去的（测试看）
	incomplete bool
	at         text.Snapshot // 那次请求时的文字（服务器的偏移按它算）和光标
	cur0       int
}

// lspComplEntry 是列表里服务器给的一项。
type lspComplEntry struct {
	it        lsp.CompletionItem
	srv       *lsp.Server
	text      string             // 插进去的字（片段展开后的）
	ex        snippets.Expansion // 片段的展开（it.Snippet 时）
	resolving bool               // 正在 Resolve
	resolved  bool               // Resolve 过了（或者不支持）
	late      func([]lsp.Edit)   // 接的时候还没 Resolve 回来：回来以后补上它给的 additionalTextEdits（lateEdits）
	doc       DocText            // 文档（Resolve 回来的或本来就有的）
}

// complKey 认出列表里的一项（接的时候界面给回来的是 text.Completion），用值结构体避免每帧拼串分配。
type complKey struct {
	label, detail, insert string
}

func complKeyOf(c text.Completion) complKey {
	return complKey{c.Label, c.Detail, c.Insert}
}

// lspCancelCompl 作废在等的补全请求，放掉合并的结果（它们拿着标签和它的文字，标签关了不能留着）。
func (lm Mod) lspCancelCompl() {
	c := &lm.st().compl
	c.seq.Cancel()
	*c = lspCompl{seq: c.seq, reqVer: c.reqVer}
}

// CancelCompletion 是用户关了补全列表（ged 上按 Esc）：在等的服务器结果不再打开它。
func (lm Mod) CancelCompletion(d *docs.Doc) {
	if c := &lm.st().compl; c.d == d && (c.seq.Waiting() || c.items != nil) {
		lm.lspCancelCompl()
	}
}

// lspComplReady 是 d 能问服务器补全时它的登记和能力；不能为 nil。不新建 Manager（没开语言服务器时什么都不做）。
func (lm Mod) lspComplReady(d *docs.Doc) (*lspReg, lsp.Features) {
	if !lm.st().subbed || d == nil || d.Buf == nil || SnippetsOf(d).Active != nil || !snipEditable(d) {
		return nil, lsp.Features{}
	}
	reg := lm.lspReady(d)
	if reg == nil {
		return nil, lsp.Features{}
	}
	f := reg.srv.Features()
	if !f.Ready || !f.Completion {
		return nil, lsp.Features{}
	}
	return reg, f
}

// CompletionTrigger 是 text（刚打的一个字）是不是 d 的服务器的补全触发字符（ged 打了它要开补全）。
func (lm Mod) CompletionTrigger(d *docs.Doc, text string) bool {
	if !lm.st().subbed || d == nil || d.Buf == nil || text == "" || lm.h.Settings().NoWordComplete {
		return false
	}
	reg := lm.st().docs[d.Buf]
	if reg == nil || reg.srv == nil {
		return false
	}
	f := reg.srv.Features()
	return f.Ready && f.Completion && slices.Contains(f.CompletionTriggers, text)
}

// lspComplete 是 Complete 的后半：片段和词已经给了（local，前 nsnip 个是片段），服务器开着时再问它。
func (lm Mod) lspComplete(d *docs.Doc, req text.CompletionRequest, local []text.Completion, nsnip int) {
	lm.lspCancelCompl()
	reg, f := lm.lspComplReady(d)
	if reg == nil || !req.Explicit && lm.h.Settings().NoWordComplete {
		return
	}
	tr := lsp.CompletionTrigger{}
	if req.Prefix == "" && !req.Explicit {
		r, _ := utf8.DecodeLastRuneInString(d.Buf.Slice(max(0, req.Offset-utf8.UTFMax), req.Offset))
		if r == utf8.RuneError || !slices.Contains(f.CompletionTriggers, string(r)) {
			return
		}
		tr.Character = string(r)
	}
	c := &lm.st().compl
	c.d, c.buf, c.start, c.local, c.nsnip = d, d.Buf, req.Offset-len(req.Prefix), local, nsnip
	lm.lspAskCompletion(d, reg, req.Offset, tr, len(local) > 0)
}

// lspAskCompletion 发一次补全请求（off 是光标）；shown 是发的时候列表里已经有片段或词。
func (lm Mod) lspAskCompletion(d *docs.Doc, reg *lspReg, off int, tr lsp.CompletionTrigger, shown bool) {
	c := &lm.st().compl
	doc := lm.lspDoc(d, reg)
	c.reqVer = doc.Version
	srv := reg.srv
	asked, start, at := d.Stamp(), c.start, d.Buf.Snapshot()
	indent, unit := lm.snipIndent(d, start)
	type complGot struct {
		res  lsp.Completion
		ents []*lspComplEntry
	}
	ask(lm, &c.seq, LSPCompleteTimeout, func(ctx context.Context) (complGot, error) {
		res, err := srv.Completion(ctx, doc, off, tr)
		var ents []*lspComplEntry
		if err == nil {
			ents = lspComplEntries(res.Items, srv, indent, unit)
		}
		return complGot{res, ents}, err
	}, func(got complGot, err error) {
		res, ents := got.res, got.ents
		if !asked.SameBuf() {
			return
		}
		if err != nil {
			// 快速连打时后台请求可能晚于新版 Change / DocumentSymbols 进入服务器导致 ErrEditVersion；
			// 若仍处于同一词输入且列表未关闭，按最新快照重发一次，避免补全悄无声息丢失
			if errors.Is(err, lsp.ErrEditVersion) && d.Buf.Version() > doc.Version &&
				lspComplFresh(d, start, at, off) && !complListGone(d, start, shown) {
				if reg, _ := lm.lspComplReady(d); reg != nil {
					cur := d.Caret()
					nextTr := tr
					if cur != off {
						nextTr = lsp.CompletionTrigger{}
					}
					lm.lspAskCompletion(d, reg, cur, nextTr, shown)
					return
				}
			}
			return // 出错、超时：片段和词已经在列表里了
		}
		if !lspComplFresh(d, start, at, off) || complListGone(d, start, shown) {
			return
		}
		lm.lspShowCompletions(d, res, ents, at, off)
	})
}

// complListGone 是补全列表关了（Esc、打了别的字）或换了起点；shown 是发请求时列表开着。
func complListGone(d *docs.Doc, start int, shown bool) bool {
	cl := PopupsOf(d).Compl
	return cl == nil && shown || cl != nil && cl.Start != start
}

// lspComplFresh 是发请求（那时文字是 at、光标在 cur0）以后只打了字：一个光标，在起点之后、同一行，就在请求时的光标
// 跟着改动挪到的地方，起点到光标还是一个词、以发请求时的那几个字开头。别处改的、打字以外的改动 LSPTick 那边作废（lspComplTick）。
func lspComplFresh(d *docs.Doc, start int, at text.Snapshot, cur0 int) bool {
	if len(d.Selections()) != 1 {
		return false
	}
	cur := d.Caret()
	if cur < start || d.Buf.Snapshot().Since(at).At(cur0) != cur {
		return false
	}
	if d.Buf.Pos(cur).Line != d.Buf.Pos(start).Line {
		return false
	}
	word := d.Buf.Slice(start, cur)
	return isIdentText(word) && strings.HasPrefix(word, at.Slice(min(start, cur0), cur0))
}

// lspComplEntries 把服务器的项按 sortText（一样的按名字）排好，留前 lspComplMax 项、展开片段（后台）。
func lspComplEntries(items []lsp.CompletionItem, srv *lsp.Server, indent, unit string) []*lspComplEntry {
	order := make([]int, len(items)) // 排下标：一项几百字节，搬来搬去比比较还慢
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int {
		x, y := &items[i], &items[j]
		return cmp.Or(strings.Compare(x.SortText, y.SortText), strings.Compare(x.Label, y.Label), i-j)
	})
	var out []*lspComplEntry
	for _, i := range order[:min(len(order), lspComplMax)] {
		it := items[i]
		e := &lspComplEntry{it: it, srv: srv, text: it.InsertText, doc: docText(it.Documentation)}
		if it.Snippet {
			e.ex = snippets.Expand(it.InsertText, indent, unit)
			e.text = e.ex.Text
		}
		out = append(out, e)
	}
	return out
}

// lspComplKind 是协议里的补全种类在 mygo 列表里的图标。
func lspComplKind(k lsp.CompletionItemKind) text.CompletionKind {
	switch k {
	case lsp.CompletionMethod:
		return text.CompletionMethod
	case lsp.CompletionFunction, lsp.CompletionConstructor:
		return text.CompletionFunction
	case lsp.CompletionField, lsp.CompletionProperty:
		return text.CompletionField
	case lsp.CompletionVariable:
		return text.CompletionVariable
	case lsp.CompletionClass, lsp.CompletionInterface, lsp.CompletionStruct, lsp.CompletionEnum, lsp.CompletionTypeParameter:
		return text.CompletionType
	case lsp.CompletionModule:
		return text.CompletionModule
	case lsp.CompletionConstant, lsp.CompletionEnumMember, lsp.CompletionValue:
		return text.CompletionConstant
	case lsp.CompletionKeyword:
		return text.CompletionKeyword
	case lsp.CompletionSnippet:
		return text.CompletionSnippet
	}
	return text.CompletionText
}

// mergeCompletions 合并补全列表：服务器的（已经排好）在前，片段其次，再是词里和服务器的名字不重复的；一共不超过 lspComplMax。
// 返回给编辑器的项和 complKey → 服务器那项。
func mergeCompletions(ents []*lspComplEntry, snips, words []text.Completion) ([]text.Completion, map[complKey]*lspComplEntry) {
	out := make([]text.Completion, 0, min(lspComplMax, len(ents)+len(snips)+len(words)))
	room := max(0, lspComplMax-len(snips))
	capEnt := min(len(ents), room)
	byKey := make(map[complKey]*lspComplEntry, capEnt)
	labels := make(map[string]bool, capEnt)
	for _, e := range ents {
		if len(out) >= room {
			break
		}
		it := text.Completion{Label: e.it.Label, Detail: e.it.Detail, Kind: lspComplKind(e.it.Kind), Insert: e.text,
			Documentation: e.doc.Text, FilterText: e.it.FilterText}
		if it.FilterText == it.Label {
			it.FilterText = ""
		}
		k := complKeyOf(it)
		if byKey[k] != nil {
			continue // 一模一样的两项
		}
		byKey[k] = e
		labels[e.it.Label] = true
		out = append(out, it)
	}
	for _, s := range snips {
		if len(out) >= lspComplMax {
			break
		}
		out = append(out, s)
	}
	for _, w := range words {
		if len(out) >= lspComplMax {
			break
		}
		if !labels[w.Label] {
			out = append(out, w)
		}
	}
	return out, byKey
}

// lspShowCompletions 把服务器的结果合并进列表（主线程，已经认过新鲜）。
func (lm Mod) lspShowCompletions(d *docs.Doc, res lsp.Completion, ents []*lspComplEntry, at text.Snapshot, cur0 int) {
	c := &lm.st().compl
	items, byKey := mergeCompletions(ents, c.local[:c.nsnip], c.local[c.nsnip:])
	c.items, c.shown, c.incomplete, c.at, c.cur0 = byKey, items, res.Incomplete, at, cur0
	if len(items) == 0 {
		return
	}
	extra := 0
	for _, it := range items[min(len(byKey), len(items)):] {
		if it.Kind != text.CompletionSnippet {
			extra++
		}
	}
	lm.st().words.offer = &wordOffer{d: d, start: c.start, ver: d.Buf.Version(), cur: d.Caret(), items: items, extra: extra}
	showCompletions(d, c.start, items, extra)
}

// LSPCompletions 是最后一次合并进列表的项（测试、界面调试用；没有服务器的结果为 nil）和服务器说的列表不全。
func (lm Mod) LSPCompletions(d *docs.Doc) (items []text.Completion, incomplete bool) {
	if c := &lm.st().compl; c.d == d && c.items != nil {
		return c.shown, c.incomplete
	}
	return nil, false
}

// AcceptCompletion 是 ged 上接列表里的一项（回车、Tab、点）：服务器给的那项按它的改动做（主改动加 additionalTextEdits，
// 一次 Buf.Edit、一步撤销），片段开跳位会话，返回 true。不是服务器的项（片段、词）、对不上了返回 false，调用方照旧插 Insert。
func (lm Mod) AcceptCompletion(d *docs.Doc, start int, it text.Completion) bool {
	c := &lm.st().compl
	e := c.items[complKeyOf(it)]
	if e == nil || c.d != d || c.buf != d.Buf || !snipEditable(d) || len(d.Selections()) != 1 {
		return false
	}
	cur, es := d.Caret(), d.Buf.Snapshot().Since(c.at)
	if cur < start || es.At(c.cur0) != cur {
		return false
	}
	st := start
	if e.it.Start >= 0 && e.it.Start <= cur && e.it.Start <= start {
		st = e.it.Start
	}
	// 光标后面也可能要换掉（服务器按请求那份文本算的）：InsertReplaceEdit 按替换范围（ReplaceEnd），在词中间接受不留旧后缀
	en0 := min(max(c.cur0, e.it.End, e.it.ReplaceEnd), c.at.Len())
	edits, shift := lspExtraEdits(e.it.AdditionalEdits, st, en0, c.at.Len(), es)
	edits = append(edits, text.Edit{Start: st, End: es.At(en0), Text: e.text})
	slices.SortFunc(edits, func(a, b text.Edit) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	})
	if len(e.it.AdditionalEdits) == 0 {
		lm.ResolveCompletion(d, it) // 选中了马上就接的，还没问过
	}
	lm.lspCancelCompl()
	SnippetsOf(d).Offer, lm.st().words.offer = nil, nil
	d.Buf.Edit(edits...)
	at := st + shift
	if e.resolving && len(e.it.AdditionalEdits) == 0 {
		e.late = lm.lateEdits(d, e, at)
	}
	if e.it.Snippet && len(e.ex.Stops) > 0 {
		lm.startSnippet(d, at, e.ex)
	} else {
		d.Select(at+len(e.text), at+len(e.text))
	}
	return true
}

// lateEdits 是刚把 e 接在 at 处之后，给 resolve 回来时调的：把它给的 additionalTextEdits 补上：
// 接完还没再改过字的和接补全是一步撤销，不然单独一步。只认全在 at 前面的（加 import 都是），而且从文件开头到接的那个名字（片段到第一个跳位）要还是接完时的样子：
// 撤销了、在前面改过的不补。名字后面接着打字不影响。
func (lm Mod) lateEdits(d *docs.Doc, e *lspComplEntry, at int) func([]lsp.Edit) {
	name := len(e.text)
	if e.it.Snippet {
		for _, st := range e.ex.Stops {
			for _, r := range st.Ranges {
				name = min(name, r[0])
			}
		}
	}
	buf, ver := d.Buf, d.Buf.Version()
	head := buf.Slice(0, at+name)
	return func(extra []lsp.Edit) {
		if d.Buf != buf || !lm.h.HasTab(d) || !snipEditable(d) || buf.Slice(0, min(len(head), buf.Len())) != head {
			return
		}
		if edits, _ := lspExtraEdits(extra, at, math.MaxInt, math.MaxInt, nil); len(edits) > 0 {
			if buf.Version() == ver {
				buf.EditJoined(edits...)
			} else {
				buf.Edit(edits...)
			}
			PopupsOf(d).CloseCompl() // 又打开的列表记着的起点不对了
		}
	}
}

// lspExtraEdits 把 additionalTextEdits（请求那份文本里的偏移，它长 n0；主改动在里面换掉 [st, en0)）换到现在，es 是请求以后
// 打的字，都在 st 和 en0 之间：在 st 之前的不动，在 en0 之后的跟着挪；校验范围并排序，越界、与主改动重叠或彼此重叠时整批拒绝。
// shift 是 st 之前的改动让 st 挪了多少。
func lspExtraEdits(extra []lsp.Edit, st, en0, n0 int, es text.Edits) (edits []text.Edit, shift int) {
	if len(extra) == 0 {
		return nil, 0
	}
	out := make([]text.Edit, 0, len(extra))
	for _, x := range extra {
		if x.Start < 0 || x.End < x.Start || x.End > n0 {
			return nil, 0
		}
		switch {
		case x.End <= st:
			out = append(out, text.Edit{Start: x.Start, End: x.End, Text: x.NewText})
		case x.Start >= en0:
			out = append(out, text.Edit{Start: es.At(x.Start), End: es.At(x.End), Text: x.NewText})
		default:
			return nil, 0
		}
	}
	slices.SortFunc(out, func(a, b text.Edit) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	})
	for i := 1; i < len(out); i++ {
		if out[i].Start < out[i-1].End {
			return nil, 0
		}
	}
	for _, e := range out {
		if e.End <= st {
			shift += len(e.Text) - (e.End - e.Start)
		}
	}
	return out, shift
}

// CompletionInfo 是补全列表里一项的说明（界面在列表旁边画文档用）：服务器给的才有（ok 为 false 是片段、词）。
type CompletionInfo struct {
	Detail           string
	Doc              DocText // 文档；Resolving 时可能还空着
	Kind             lsp.CompletionItemKind
	LabelDetail      string // 紧跟名字后面的（签名）
	LabelDescription string // 靠右的（包路径）
	Deprecated       bool
	Resolving        bool // 正要、正在问服务器要文档
	Server           string
}

// Row 是画在那一行里的：没有文档，也不管文档是不是还在问（到了不重画这一行）。
func (c CompletionInfo) Row() CompletionInfo {
	c.Doc, c.Resolving = DocText{}, false
	return c
}

// Decl 是列表里写成 label 的这一项的声明：名字和类型合在一起，照语言 lang（text.Language 的 Name）的写法。
// 各家服务器把两样分开给，分法不一样：gopls 的类型是 func(ctx context.Context) error，clangd 的参数在名字里、类型只有返回值，
// tsserver 的类型里已经带着名字。
func (c CompletionInfo) Decl(label, lang string) string {
	name, typ := strings.TrimSpace(strings.TrimLeft(label, " •")), strings.TrimSpace(c.Detail)
	bare, _, _ := strings.Cut(name, "(")
	if len(bare) == len(name) && strings.HasPrefix(c.LabelDetail, "(") && !strings.HasPrefix(c.LabelDetail, "(use ") { // 参数跟在名字后面的；(use …) 是 rust-analyzer 说要加的 use
		name += c.LabelDetail
	}
	if typ == "" {
		return name
	}
	if hasIdent(typ, bare) {
		return typ
	}
	for _, kw := range [...]string{"func", "fn"} {
		if rest, ok := strings.CutPrefix(typ, kw); ok && rest != "" && strings.ContainsRune("([<", rune(rest[0])) {
			return kw + " " + bare + rest
		}
	}
	switch lang {
	case "Go":
		if k := c.Kind; k == lsp.CompletionStruct || k == lsp.CompletionInterface || k == lsp.CompletionClass {
			return "type " + name + " " + typ
		}
		return name + " " + typ
	case "C", "C++", "Java", "C#", "Dart":
		return typ + " " + name
	}
	return name + ": " + typ
}

// hasIdent 是 s 里有没有 name 这个名字（整个的，不是别的名字的一截）。
func hasIdent(s, name string) bool {
	if name == "" {
		return false
	}
	for at := 0; ; {
		i := strings.Index(s[at:], name)
		if i < 0 {
			return false
		}
		i += at
		before, _ := utf8.DecodeLastRuneInString(s[:i])
		after, _ := utf8.DecodeRuneInString(s[i+len(name):])
		if !isIdentRune(before) && !isIdentRune(after) {
			return true
		}
		at = i + len(name)
	}
}

// CompletionInfo 是 d 的补全列表里 it 那项的说明。
func (lm Mod) CompletionInfo(d *docs.Doc, it text.Completion) (CompletionInfo, bool) {
	c := &lm.st().compl
	e := c.items[complKeyOf(it)]
	if e == nil || c.d != d {
		return CompletionInfo{}, false
	}
	return CompletionInfo{Detail: e.it.Detail, Doc: e.doc, Kind: e.it.Kind, LabelDetail: e.it.LabelDetail,
		LabelDescription: e.it.LabelDescription, Deprecated: e.it.Deprecated, Resolving: e.resolving || e.unasked(), Server: e.srv.Name()}, true
}

// unasked 是服务器还能补上文档、还没问过（选中了就会问）。
func (e *lspComplEntry) unasked() bool {
	return !e.resolved && e.doc.Text == "" && e.srv.Features().CompletionResolve
}

// CompletionServed 是 items 里有没有服务器给的项（合并时它们在最前面，看第一项就够）。
func (lm Mod) CompletionServed(d *docs.Doc, items []text.Completion) bool {
	if len(items) == 0 {
		return false
	}
	_, ok := lm.CompletionInfo(d, items[0])
	return ok
}

// ResolveCompletion 是 ged 的列表选中了 it（每帧调，便宜）：服务器给的、还没有文档、服务器支持 resolve 时问一次，
// 回来把文档放进列表那一项（d.EdCompl）。
func (lm Mod) ResolveCompletion(d *docs.Doc, it text.Completion) {
	c := &lm.st().compl
	key := complKeyOf(it)
	e := c.items[key]
	if e == nil || c.d != d || e.resolving || e.resolved {
		return
	}
	if !e.unasked() {
		e.resolved = true
		return
	}
	e.resolving = true
	srv, ws := e.srv, lm.h.Scope()
	timeout := lm.h.Env().LSPTimeout
	core.Go(ws, func(parent context.Context) (lsp.CompletionItem, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.Resolve(ctx, e.it)
		cancel()
		return res, err
	}, func(res lsp.CompletionItem, err error) {
		if !ws.Alive() {
			return
		}
		e.resolving = false
		if err != nil {
			e.resolved = errors.Is(err, lsp.ErrUnsupported) // 超时的下次选中再问
			return
		}
		e.resolved = true
		e.it.Documentation, e.it.AdditionalEdits = res.Documentation, res.AdditionalEdits
		if res.Detail != "" {
			e.it.Detail = res.Detail
		}
		e.doc = docText(res.Documentation)
		if e.late != nil {
			e.late(res.AdditionalEdits)
		}
		// 每批补全都会分配新的 lspComplEntry 指针，c.items[key] == e 即保证还是同一批
		if c.d != d || c.items[key] != e {
			return
		}
		if cl := PopupsOf(d).Compl; cl != nil {
			for i := range cl.Items {
				if complKeyOf(cl.Items[i]) == key {
					cl.Items[i].Documentation = e.doc.Text
				}
			}
		}
	})
}

// lspComplTick 是 LSPTick 里补全的那份（typed 是这一帧打的字，没打为 ""）：服务器上次说不全、列表还开着（同一个起点）时
// 重新问（TriggerKind 3），打字以外的改动作废在等的。
func (lm Mod) lspComplTick(d *docs.Doc, changed, typing bool, typed string) {
	c := &lm.st().compl
	if !changed {
		return
	}
	if !typing {
		if c.d == d {
			// 打字以外的改动（撤销、粘贴、别处改了）：在等的、合并了的都作废。列表里还摆着服务器的那批时连列表一起关：
			// 留着的话接一项对不上 c.items，走通用的“换掉起点到光标”，additionalTextEdits（加 import）和片段会话就丢了
			if cl := PopupsOf(d).Compl; c.items != nil && cl != nil && cl.Start == c.start {
				PopupsOf(d).CloseCompl()
			}
			lm.lspCancelCompl()
		}
		return
	}
	if cur := d.Caret(); c.d == d && c.items != nil && c.incomplete && c.reqVer != d.Buf.Version() && cur >= c.start && isIdentText(typed) && typed != "" {
		if !lspComplFresh(d, c.start, c.at, c.cur0) || complListGone(d, c.start, true) {
			return
		}
		if reg, _ := lm.lspComplReady(d); reg != nil {
			lm.lspAskCompletion(d, reg, cur, lsp.CompletionTrigger{Incomplete: true}, true)
		}
	}
}

// LSPTick 每帧（画编辑器前，跟着 SnipTick、CompleteTick）跟上 d：认出这一帧是不是打字，补全不全时接着问
// （lspComplTick），签名帮助的触发、跟着打字重新问和关（lspSigTick），大纲换成服务器的（lspOutlineTick）。
// 没开语言服务器时什么都不做。
func (lm Mod) LSPTick(d *docs.Doc) {
	if !lm.st().subbed || d == nil || d.Buf == nil || !d.IsFile() {
		return
	}
	if lm.st().ticks == nil {
		lm.st().ticks = map[*docs.Doc]*lspTick{}
	}
	now := lspTick{buf: d.Buf, ver: d.Buf.Version(), cur: d.Caret(), n: d.Buf.Len()}
	prev := now
	if t := lm.st().ticks[d]; t != nil && t.buf == d.Buf {
		prev, *t = *t, now
	} else {
		first := now
		lm.st().ticks[d] = &first
	}
	changed := now.ver != prev.ver
	typed, typing := typedSince(d, prev, now)
	lm.lspComplTick(d, changed, typing, typed)
	lm.lspSigTick(d, changed, typing, typed, prev)
	lm.lspOutlineTick(d)
}

// typedSince 说明 d 从 prev 到 now 的改动是不是在光标处打字（长度变了多少，光标就跟着挪了多少），typed 是打进去的字，
// 删字时为空。撤销、粘贴一大段、别处改了都不算。
func typedSince(d *docs.Doc, prev, now lspTick) (typed string, typing bool) {
	if now.ver == prev.ver || len(d.Selections()) != 1 || now.cur == prev.cur || abs(now.n-prev.n) > lspTypeMax {
		return "", false
	}
	switch extra := (now.n - prev.n) - (now.cur - prev.cur); {
	case extra == 0:
	case extra > 0 && extra <= 2 && now.cur > prev.cur && now.cur+extra <= now.n && isClosers(d.Buf.Slice(now.cur, now.cur+extra)):
		// 打开括号、引号时编辑器自动补上的右半（光标在两半中间）
	default:
		return "", false
	}
	if now.cur > prev.cur && now.cur <= now.n {
		typed = d.Buf.Slice(prev.cur, now.cur)
	}
	return typed, true
}

// isClosers 是 s 全是自动配对补上的右半（")]}" 和引号）。
func isClosers(s string) bool {
	return s != "" && strings.Trim(s, ")]}\"'`") == ""
}

// lspTypeMax 是一帧里长度变这么多以内、都在光标处的改动算打字（输入法一次上屏几个字、自动配对的括号）。
const lspTypeMax = 16

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Popups 是编辑器上开着的补全列表和悬停提示，挂在标签上（docs.Ext）：App 打开，界面画、接、关。
type Popups struct {
	Compl *docs.Completions // nil 没开
	Tip   *docs.Tip         // nil 没有
}

func popupsExtKey() docs.ExtKey[Popups] { return docs.ExtKey[Popups]{Name: "app.popups"} }

// PopupsOf 是 d 的编辑器弹层，没有就建一个。
func PopupsOf(d *docs.Doc) *Popups { return docs.Ext(d, popupsExtKey()) }

// CloseCompl 关掉补全列表。
func (p *Popups) CloseCompl() { p.Compl = nil }

// CloseTip 关掉悬停提示。
func (p *Popups) CloseTip() { p.Tip = nil }

// ShowTip 开悬停提示 t（界面画编辑器时挂在编辑器上的那张卡）。
func (p *Popups) ShowTip(t *docs.Tip) { p.Tip = t }

// showCompletions 开补全列表：从 start 到光标的字被选中的那项换掉；extra 见 docs.Completions。
func showCompletions(d *docs.Doc, start int, items []text.Completion, extra int) {
	PopupsOf(d).Compl = &docs.Completions{Start: start, Items: items, Extra: extra}
}
