package app

import (
	"cmp"
	"context"
	"errors"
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

// 这个文件是语言服务器的补全（第 2 期）。按词补全（wordcomplete.go）照旧先给片段和词，服务器开着、就绪时同时问它：
//   - LSPCompleteTimeout 以内回来、还是同一个起点、之间只打了字，就把列表换成合并的：服务器的（按 sortText）在前，
//     片段其次，词里和服务器的名字重复的拿掉，一共不超过 lspComplMax 个。ged 上列表关了、换了起点的不换；
//     mygo 的编辑器看不到列表开没开（见 docs/architecture/lsp.md 的降级）。
//   - 服务器的触发字符（gopls 的 "."）后面起点是空的也问。
//   - 服务器说列表不全（isIncomplete，gopls 总是这样）时，接着打字每一键重新问（CompletionTrigger.Incomplete）。
//   - 接一项：主改动和 additionalTextEdits（自动加 import）一次 Buf.Edit 做完，一步撤销，只改内存；片段语法走
//     Grove 的片段引擎（跳位会话）。mygo 的编辑器自己接，接完 LSPTick 事后认出来再补上别处的改动（第二步撤销）。
//   - 选中的那项要文档时 Resolve（gopls 没有 resolve，ErrUnsupported 是正常的）。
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
	cancel context.CancelFunc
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
	resCur     int // 那次请求时的光标和长度（服务器的偏移按那份文本算）
	resN       int
	resPre     string // 那次请求时起点到光标的字（之后只打了字的话现在起点到光标以它开头）
	resVer     uint64 // 合并进列表时的版本（mygo 事后认接受用）
}

// lspComplEntry 是列表里服务器给的一项。
type lspComplEntry struct {
	it        lsp.CompletionItem
	srv       *lsp.Server
	text      string             // 插进去的字（片段展开后的）
	ex        snippets.Expansion // 片段的展开（it.Snippet 时）
	resolving bool               // 正在 Resolve
	resolved  bool               // Resolve 过了（或者不支持）
	doc       string             // 文档（Resolve 回来的或本来就有的）
}

// complKey 认出列表里的一项（接的时候界面给回来的是 text.Completion），用值结构体避免每帧拼串分配。
type complKey struct {
	label, detail, insert string
}

func complKeyOf(c text.Completion) complKey {
	return complKey{c.Label, c.Detail, c.Insert}
}

// lspCancelCompl 作废在等的补全请求和合并的结果。
func (lm LSPMod) lspCancelCompl() {
	c := &lm.a.Ws.lsps.compl
	if c.cancel != nil {
		c.cancel()
	}
	c.seq.Cancel()
	c.cancel, c.items, c.shown, c.incomplete, c.d, c.buf, c.local = nil, nil, nil, false, nil, nil, nil
}

// CancelCompletion 是用户关了补全列表（ged 上按 Esc）：在等的服务器结果不再打开它。
func (lm LSPMod) CancelCompletion(d *docs.Doc) {
	if c := &lm.a.Ws.lsps.compl; c.d == d && (c.cancel != nil || c.items != nil) {
		lm.lspCancelCompl()
	}
}

// lspComplReady 是 d 能问服务器补全时它的登记和能力；不能为 nil。不新建 Manager（没开语言服务器时什么都不做）。
func (lm LSPMod) lspComplReady(d *docs.Doc) (*lspReg, lsp.Features) {
	if !lm.a.Ws.lsps.subbed || d == nil || d.Buf == nil || SnippetsOf(d).Active != nil || !snipEditable(d) {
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
func (lm LSPMod) CompletionTrigger(d *docs.Doc, text string) bool {
	if !lm.a.Ws.lsps.subbed || d == nil || d.Buf == nil || text == "" || lm.a.W.Shared.Settings.NoWordComplete {
		return false
	}
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if reg == nil || reg.srv == nil {
		return false
	}
	f := reg.srv.Features()
	return f.Ready && f.Completion && slices.Contains(f.CompletionTriggers, text)
}

// lspComplete 是 Complete 的后半：片段和词已经给了（local，前 nsnip 个是片段），服务器开着时再问它。
func (lm LSPMod) lspComplete(d *docs.Doc, req text.CompletionRequest, local []text.Completion, nsnip int) {
	lm.lspCancelCompl()
	reg, f := lm.lspComplReady(d)
	if reg == nil || !req.Explicit && lm.a.W.Shared.Settings.NoWordComplete {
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
	c := &lm.a.Ws.lsps.compl
	c.d, c.buf, c.start, c.local, c.nsnip = d, d.Buf, req.Offset-len(req.Prefix), local, nsnip
	lm.lspAskCompletion(d, reg, req.Offset, tr, len(local) > 0)
}

// lspAskCompletion 发一次补全请求（off 是光标）；shown 是发的时候列表里已经有片段或词。
func (lm LSPMod) lspAskCompletion(d *docs.Doc, reg *lspReg, off int, tr lsp.CompletionTrigger, shown bool) {
	c := &lm.a.Ws.lsps.compl
	if c.cancel != nil {
		c.cancel()
	}
	seq := c.seq.Next()
	ws := wsScope(lm.a)
	baseCtx := ws.Ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	c.cancel = cancel
	doc := lm.lspDoc(d, reg)
	c.reqVer = doc.Version
	srv := reg.srv
	buf, dgen, start, n0 := d.Buf, d.Gen.Count(), c.start, d.Buf.Len()
	pre := d.Buf.Slice(min(start, off), off)
	indent, unit := lm.snipIndent(d, start)
	timeout := LSPCompleteTimeout
	type complGot struct {
		res  lsp.Completion
		ents []*lspComplEntry
	}
	core.Go(ws, func(context.Context) (complGot, error) {
		tctx, tcancel := context.WithTimeout(ctx, timeout)
		res, err := srv.Completion(tctx, doc, off, tr)
		tcancel()
		var ents []*lspComplEntry
		if err == nil {
			ents = lspComplEntries(res.Items, srv, indent, unit)
		}
		return complGot{res, ents}, err
	}, func(got complGot, err error) {
		res, ents := got.res, got.ents
		if !ws.Alive() || !c.seq.Is(seq) {
			return
		}
		c.cancel = nil
		cancel()
		if d.Buf != buf || !d.Gen.Is(dgen) {
			return
		}
		if err != nil {
			// 快速连打时后台请求可能晚于新版 Change / DocumentSymbols 进入服务器导致 ErrEditVersion；
			// 若仍处于同一词输入且列表未关闭，按最新快照重发一次，避免补全悄无声息丢失
			if errors.Is(err, lsp.ErrEditVersion) && d.Buf.Version() > doc.Version &&
				lspComplFresh(d, start, off, n0, pre) &&
				!(d.UsingEd() && (shown && PopupsOf(d).Compl == nil || PopupsOf(d).Compl != nil && PopupsOf(d).Compl.Start != start)) {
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
		if !lspComplFresh(d, start, off, n0, pre) {
			return
		}
		if d.UsingEd() && (shown && PopupsOf(d).Compl == nil || PopupsOf(d).Compl != nil && PopupsOf(d).Compl.Start != start) {
			return // 列表关了（Esc、打了别的字）、换了起点
		}
		lm.lspShowCompletions(d, res, ents, off, n0, pre)
	})
}

// lspComplFresh 是发请求以后只打了字：一个光标，在起点之后、同一行，长度和光标挪得一样多（改动都在光标处），
// 起点到光标还是一个词、以发请求时的那几个字（pre）开头。别处改的、打字以外的改动 LSPTick 那边作废（lspComplTick）。
func lspComplFresh(d *docs.Doc, start, cur0, n0 int, pre string) bool {
	if len(d.Selections()) != 1 {
		return false
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < start || start > n || n-n0 != cur-cur0 {
		return false
	}
	if d.Buf.Pos(cur).Line != d.Buf.Pos(start).Line {
		return false
	}
	word := d.Buf.Slice(start, cur)
	return isIdentText(word) && strings.HasPrefix(word, pre)
}

// cmpComplIdx 按 sortText、label、原下标比较 items[i] 与 items[j]（严格全序，等价于 SortStableFunc）。
func cmpComplIdx(items []lsp.CompletionItem, i, j int) int {
	if c := cmp.Compare(items[i].SortText, items[j].SortText); c != 0 {
		return c
	}
	if c := cmp.Compare(items[i].Label, items[j].Label); c != 0 {
		return c
	}
	return cmp.Compare(i, j)
}

// siftDownComplMax 维护以 cmpComplIdx 为序的最大堆（堆顶是当前前 K 名里最差的那项）。
func siftDownComplMax(items []lsp.CompletionItem, heap []int, root int) {
	n := len(heap)
	for {
		child := root*2 + 1
		if child >= n {
			return
		}
		if right := child + 1; right < n && cmpComplIdx(items, heap[right], heap[child]) > 0 {
			child = right
		}
		if cmpComplIdx(items, heap[child], heap[root]) <= 0 {
			return
		}
		heap[root], heap[child] = heap[child], heap[root]
		root = child
	}
}

// lspComplEntries 把服务器的项按 sortText（一样的按名字）挑出前 lspComplMax 项、展开片段（后台）。
// 仅按 int 下标排序/建堆，不复制也不交换大体积 CompletionItem，且用单块连续数组存放条目。
func lspComplEntries(items []lsp.CompletionItem, srv *lsp.Server, indent, unit string) []*lspComplEntry {
	n := len(items)
	if n == 0 {
		return nil
	}
	var idx []int
	var smallBuf [lspComplMax * 2]int
	var heapBuf [lspComplMax]int
	if n <= lspComplMax*2 {
		idx = smallBuf[:n]
		for i := range n {
			idx[i] = i
		}
		slices.SortFunc(idx, func(a, b int) int { return cmpComplIdx(items, a, b) })
		if len(idx) > lspComplMax {
			idx = idx[:lspComplMax]
		}
	} else {
		// 超过 2*lspComplMax 项时用栈上定长最大堆做 O(N log K) Top-K 选择，随后原地堆排成升序
		for i := range lspComplMax {
			heapBuf[i] = i
		}
		for i := lspComplMax/2 - 1; i >= 0; i-- {
			siftDownComplMax(items, heapBuf[:], i)
		}
		for i := lspComplMax; i < n; i++ {
			top := heapBuf[0]
			if items[i].SortText > items[top].SortText {
				continue
			}
			if cmpComplIdx(items, i, top) < 0 {
				heapBuf[0] = i
				siftDownComplMax(items, heapBuf[:], 0)
			}
		}
		for end := lspComplMax - 1; end > 0; end-- {
			heapBuf[0], heapBuf[end] = heapBuf[end], heapBuf[0]
			siftDownComplMax(items, heapBuf[:end], 0)
		}
		idx = heapBuf[:]
	}
	backing := make([]lspComplEntry, len(idx))
	out := make([]*lspComplEntry, len(idx))
	for k, i := range idx {
		it := items[i]
		e := &backing[k]
		*e = lspComplEntry{it: it, srv: srv, text: it.InsertText, doc: complDoc(it.Documentation)}
		if it.Snippet {
			e.ex = snippets.Expand(it.InsertText, indent, unit)
			e.text = e.ex.Text
		}
		out[k] = e
	}
	return out
}

// complDoc 是补全项文档的纯文字（Markdown 的标记去掉，同悬停）。
func complDoc(m lsp.MarkupContent) string {
	if m.Value == "" {
		return ""
	}
	code, doc := lspHoverText(m)
	if code != "" && doc != "" {
		return code + "\n\n" + doc
	}
	return code + doc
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
			Documentation: e.doc, FilterText: e.it.FilterText}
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
func (lm LSPMod) lspShowCompletions(d *docs.Doc, res lsp.Completion, ents []*lspComplEntry, cur0, n0 int, pre string) {
	c := &lm.a.Ws.lsps.compl
	items, byKey := mergeCompletions(ents, c.local[:c.nsnip], c.local[c.nsnip:])
	c.items, c.shown, c.incomplete, c.resCur, c.resN, c.resPre, c.resVer = byKey, items, res.Incomplete, cur0, n0, pre, d.Buf.Version()
	if len(items) == 0 {
		return
	}
	lm.a.Ws.lsps.words.offer = &wordOffer{d: d, start: c.start, ver: d.Buf.Version(), cur: d.Caret(), items: items}
	showCompletions(d, c.start, items)
}

// LSPCompletions 是最后一次合并进列表的项（测试、界面调试用；没有服务器的结果为 nil）和服务器说的列表不全。
func (lm LSPMod) LSPCompletions(d *docs.Doc) (items []text.Completion, incomplete bool) {
	if c := &lm.a.Ws.lsps.compl; c.d == d && c.items != nil {
		return c.shown, c.incomplete
	}
	return nil, false
}

// AcceptCompletion 是 ged 上接列表里的一项（回车、Tab、点）：服务器给的那项按它的改动做（主改动加 additionalTextEdits，
// 一次 Buf.Edit、一步撤销），片段开跳位会话，返回 true。不是服务器的项（片段、词）、对不上了返回 false，调用方照旧插 Insert。
func (lm LSPMod) AcceptCompletion(d *docs.Doc, start int, it text.Completion) bool {
	c := &lm.a.Ws.lsps.compl
	e := c.items[complKeyOf(it)]
	if e == nil || c.d != d || c.buf != d.Buf || !snipEditable(d) || len(d.Selections()) != 1 {
		return false
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < start || n-c.resN != cur-c.resCur {
		return false
	}
	st, en := start, cur
	if e.it.Start >= 0 && e.it.Start <= cur && e.it.Start <= start {
		st = e.it.Start
	}
	en0 := max(c.resCur, max(e.it.End, e.it.ReplaceEnd))
	// 光标后面要换掉的（服务器按请求那份文本算的）：InsertReplaceEdit 按替换范围（ReplaceEnd），在词中间接受不留旧后缀
	if en0 > c.resCur {
		en = cur + en0 - c.resCur
	}
	en = min(en, n)
	txt, ex := e.text, e.ex
	if e.it.Snippet {
		indent, unit := lm.snipIndent(d, st)
		ex = snippets.Expand(e.it.InsertText, indent, unit)
		txt = ex.Text
	}
	edits, shift := lspExtraEdits(e.it.AdditionalEdits, st, c.resCur, en0, cur, n)
	edits = append(edits, text.Edit{Start: st, End: en, Text: txt})
	slices.SortFunc(edits, func(a, b text.Edit) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	})
	lm.lspCancelCompl()
	SnippetsOf(d).Offer, lm.a.Ws.lsps.words.offer = nil, nil
	d.Buf.Edit(edits...)
	at := st + shift
	if e.it.Snippet && len(ex.Stops) > 0 {
		lm.startSnippet(d, at, ex)
	} else {
		d.Select(at+len(txt), at+len(txt))
	}
	return true
}

// lspExtraEdits 把 additionalTextEdits（请求那份文本里的偏移，cur0 是那时的光标，en0 是主改动在请求文本里的右端）
// 换到现在（光标在 cur、当前缓冲区长 maxLen，之间只在光标处打了字）：
// 在主改动起点 st 之前的不动，在 en0 之后的挪 cur-cur0；校验范围并排序，越界、与主改动重叠或彼此重叠时整批拒绝。
// shift 是 st 之前的改动让 st 挪了多少。
func lspExtraEdits(extra []lsp.Edit, st, cur0, en0, cur, maxLen int) (edits []text.Edit, shift int) {
	if len(extra) == 0 {
		return nil, 0
	}
	if en0 < cur0 {
		en0 = cur0
	}
	delta := cur - cur0
	out := make([]text.Edit, 0, len(extra))
	for _, x := range extra {
		if x.Start < 0 || x.End < x.Start {
			return nil, 0
		}
		switch {
		case x.End <= st && x.End <= min(cur0, cur):
			if x.End > maxLen {
				return nil, 0
			}
			out = append(out, text.Edit{Start: x.Start, End: x.End, Text: x.NewText})
		case x.Start >= en0:
			s, e := x.Start+delta, x.End+delta
			if s < 0 || e < s || e > maxLen {
				return nil, 0
			}
			out = append(out, text.Edit{Start: s, End: e, Text: x.NewText})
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
	Doc              string // 文档（纯文字）；Resolving 时可能还空着
	Kind             lsp.CompletionItemKind
	LabelDetail      string // 紧跟名字后面的（签名）
	LabelDescription string // 靠右的（包路径）
	Deprecated       bool
	Resolving        bool // 正在问服务器要文档
	Server           string
}

// Row 是画在那一行里的：没有文档，也不管文档是不是还在问（到了不重画这一行）。
func (c CompletionInfo) Row() CompletionInfo {
	c.Doc, c.Resolving = "", false
	return c
}

// Card 是画在旁边那张说明卡里的：不管文档是不是还在问。
func (c CompletionInfo) Card() CompletionInfo {
	c.Resolving = false
	return c
}

// CompletionInfo 是 d 的补全列表里 it 那项的说明。
func (lm LSPMod) CompletionInfo(d *docs.Doc, it text.Completion) (CompletionInfo, bool) {
	c := &lm.a.Ws.lsps.compl
	e := c.items[complKeyOf(it)]
	if e == nil || c.d != d {
		return CompletionInfo{}, false
	}
	return CompletionInfo{Detail: e.it.Detail, Doc: e.doc, Kind: e.it.Kind, LabelDetail: e.it.LabelDetail,
		LabelDescription: e.it.LabelDescription, Deprecated: e.it.Deprecated, Resolving: e.resolving, Server: e.srv.Name()}, true
}

// ResolveCompletion 是 ged 的列表选中了 it（每帧调，便宜）：服务器给的、还没有文档、服务器支持 resolve 时问一次，
// 回来把文档放进列表那一项（d.EdCompl）。
func (lm LSPMod) ResolveCompletion(d *docs.Doc, it text.Completion) {
	c := &lm.a.Ws.lsps.compl
	key := complKeyOf(it)
	e := c.items[key]
	if e == nil || c.d != d || e.resolving || e.resolved {
		return
	}
	if e.doc != "" || !e.srv.Features().CompletionResolve {
		e.resolved = true
		return
	}
	e.resolving = true
	srv, ws := e.srv, wsScope(lm.a)
	timeout := lm.a.W.Proc.LSPTimeout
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
		e.doc = complDoc(res.Documentation)
		// 每批补全都会分配新的 lspComplEntry 指针，c.items[key] == e 即保证还是同一批
		if c.d != d || c.items[key] != e {
			return
		}
		if cl := PopupsOf(d).Compl; cl != nil {
			for i := range cl.Items {
				if complKeyOf(cl.Items[i]) == key {
					cl.Items[i].Documentation = e.doc
				}
			}
		}
	})
}

// lspComplTick 是 LSPTick 里补全的那份：这一帧刚打了字（typed 是打的字，没打为 ""）。
//   - 服务器上次说不全、列表还开着（同一个起点）：重新问（TriggerKind 3）。
//   - mygo 的编辑器：打了服务器的触发字符而它自己不认（它只认 . : >）时替它要补全；接了服务器给的一项时事后补上
//     additionalTextEdits（第二步撤销）、开跳位会话。
func (lm LSPMod) lspComplTick(d *docs.Doc, changed, typing bool, typed string, prev lspTick) {
	c := &lm.a.Ws.lsps.compl
	if !changed {
		return
	}
	cur := d.Caret()
	if !d.UsingEd() && c.d == d && c.items != nil && c.buf == d.Buf && lm.lspMygoAccepted(d, typing, typed, prev) {
		return
	}
	if !typing {
		if c.d == d {
			// 打字以外的改动（撤销、粘贴、别处改了）：在等的、合并了的都作废。ged 上列表里还摆着服务器的那批时连列表一起关：
			// 留着的话接一项对不上 c.items，走通用的“换掉起点到光标”，additionalTextEdits（加 import）和片段会话就丢了
			if cl := PopupsOf(d).Compl; c.items != nil && cl != nil && cl.Start == c.start {
				PopupsOf(d).CloseCompl()
			}
			lm.lspCancelCompl()
		}
		return
	}
	if c.d == d && c.items != nil && c.incomplete && c.reqVer != d.Buf.Version() && cur >= c.start && isIdentText(typed) && typed != "" {
		if !lspComplFresh(d, c.start, c.resCur, c.resN, c.resPre) {
			return
		}
		if d.UsingEd() && (PopupsOf(d).Compl == nil || PopupsOf(d).Compl.Start != c.start) {
			return
		}
		if reg, _ := lm.lspComplReady(d); reg != nil {
			lm.lspAskCompletion(d, reg, cur, lsp.CompletionTrigger{Incomplete: true}, true)
		}
		return
	}
	if !d.UsingEd() && typed != "" && !strings.ContainsAny(typed, ".:>") && !isIdentText(typed) && lm.CompletionTrigger(d, typed) {
		lm.Complete(d, text.CompletionRequest{Offset: cur, Version: d.Buf.Version()})
	}
}

// lspMygoAccepted 认 mygo 的编辑器接了服务器给的一项：起点到光标正好是那项插的字、之间只在光标处改过，而且不是一个字
// 一个字打出来的（打完一个整词和接它分不出来时当作打的，不补别处的改动）。认出来了补上别处的改动、开跳位会话。
func (lm LSPMod) lspMygoAccepted(d *docs.Doc, typing bool, typed string, prev lspTick) bool {
	c := &lm.a.Ws.lsps.compl
	cur, n := d.Caret(), d.Buf.Len()
	if len(d.Selections()) != 1 || n-c.resN != cur-c.resCur || cur < c.start || cur > n {
		return false
	}
	if typing && utf8.RuneCountInString(typed) == 1 && isIdentText(typed) {
		return false
	}
	if prev.buf == d.Buf && prev.cur == cur && prev.n == n {
		return false
	}
	word := d.Buf.Slice(c.start, cur)
	if word == "" {
		return false
	}
	for _, e := range c.items {
		if e.text != word {
			continue
		}
		start := c.start
		en0 := max(c.resCur, max(e.it.End, e.it.ReplaceEnd))
		edits, shift := lspExtraEdits(e.it.AdditionalEdits, start, c.resCur, en0, cur, n)
		lm.lspCancelCompl()
		SnippetsOf(d).Offer, lm.a.Ws.lsps.words.offer = nil, nil
		if len(edits) > 0 {
			d.Buf.Edit(edits...)
		}
		at := start + shift
		if e.it.Snippet && len(e.ex.Stops) > 0 {
			lm.startSnippet(d, at, e.ex)
		} else if shift != 0 {
			d.Select(at+len(e.text), at+len(e.text))
		}
		return true
	}
	return false
}

// LSPTick 每帧（画编辑器前，跟着 SnipTick、CompleteTick）跟上 d：认出这一帧是不是打字，补全不全时接着问、mygo 上事后认
// 接受（lspComplTick），签名帮助的触发、跟着打字重新问和关（lspSigTick），大纲换成服务器的（lspOutlineTick）。
// 没开语言服务器时什么都不做。
func (lm LSPMod) LSPTick(d *docs.Doc) {
	if !lm.a.Ws.lsps.subbed || d == nil || d.Buf == nil || !d.IsFile() {
		return
	}
	if lm.a.Ws.lsps.ticks == nil {
		lm.a.Ws.lsps.ticks = map[*docs.Doc]*lspTick{}
	}
	t := lm.a.Ws.lsps.ticks[d]
	ver, cur, n := d.Buf.Version(), d.Caret(), d.Buf.Len()
	if t == nil || t.buf != d.Buf {
		t = &lspTick{buf: d.Buf, ver: ver, cur: cur, n: n}
		lm.a.Ws.lsps.ticks[d] = t
	}
	prev := *t
	changed := ver != t.ver
	typing, typed := false, ""
	if changed && len(d.Selections()) == 1 && cur != t.cur && abs(n-t.n) <= lspTypeMax {
		switch extra := (n - t.n) - (cur - t.cur); {
		case extra == 0:
			typing = true
		case extra > 0 && extra <= 2 && cur > t.cur && cur+extra <= n && isClosers(d.Buf.Slice(cur, cur+extra)):
			typing = true // 打开括号、引号时编辑器自动补上的右半（光标在两半中间）
		}
		if typing && cur > t.cur && cur <= n {
			typed = d.Buf.Slice(t.cur, cur)
		}
	}
	t.ver, t.cur, t.n = ver, cur, n
	lm.lspComplTick(d, changed, typing, typed, prev)
	lm.lspSigTick(d, changed, typing, typed, prev)
	lm.lspOutlineTick(d)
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

// lspSweepTicks 丢掉已经关了的标签的 LSPTick 记录和大纲请求（lspSweep 里，live 是还有标签拿着的缓冲区）。
func (lm LSPMod) lspSweepTicks(live map[*text.Buffer]bool) {
	for d, t := range lm.a.Ws.lsps.ticks {
		if !live[t.buf] || d.Buf != t.buf {
			delete(lm.a.Ws.lsps.ticks, d)
		}
	}
	for b := range lm.a.Ws.lsps.outline {
		if !live[b] {
			delete(lm.a.Ws.lsps.outline, b)
		}
	}
	if c := &lm.a.Ws.lsps.compl; c.buf != nil && !live[c.buf] {
		lm.lspCancelCompl()
	}
	if s := &lm.a.Ws.lsps.sig; s.buf != nil && !live[s.buf] {
		lm.lspCloseSig()
	}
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

// showCompletions 开补全列表：从 start 到光标的字被选中的那项换掉。
func showCompletions(d *docs.Doc, start int, items []text.Completion) {
	PopupsOf(d).Compl = &docs.Completions{Start: start, Items: items}
}
