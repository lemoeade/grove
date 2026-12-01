package app

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是语言服务器的符号（第 2 期）：
//   - 大纲：服务器开着、就绪时，大纲面板、⌃⇧O、粘性滚动、面包屑……用服务器给的文档符号（Doc.SetServerOutline）。
//     按缓冲区和版本记着，后台去要；改着的时候先用旧的那棵（不在两种大纲之间来回跳），第一次要到之前、出错时用解析的。
//   - ⌘T（"#"）：按名字的索引先出，停手 LSPSymbolDelay 后问服务器，结果按（文件, 行）去重接在后面，写上是哪个仓库的；
//     输入变了作废上一次。
//   - 查找引用（⇧F12）：先问服务器（LSPRefTimeout），没就绪、出错、空的走按名字的整词搜索（references.go）。
//     结果在面板里，所有仓库的都在；预览开着的取缓冲区，没开的在后台读；仓库外的只读打开。

// ---- 大纲 ----

// lspOutline 是一个缓冲区的大纲请求。
type lspOutline struct {
	seq      core.Latest
	inflight bool
	got      uint64 // 已经换上的那一版（这个缓冲区的）
	failed   uint64 // 这一版要过、出错了（不再要，改了再说）
	hasFail  bool
}

// lspOutlineTick 是 LSPTick 里大纲的那份（每帧）：服务器就绪、支持文档符号、这一版还没要过时去要。
func (lm LSPMod) lspOutlineTick(d *docs.Doc) {
	if d.Buf == nil || !outline.Supported(d.Name()) {
		return
	}
	t, _ := d.ServerOutline()
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if reg == nil || reg.srv == nil {
		if t != nil && reg != nil {
			d.SetServerOutline(nil, 0) // 不交给语言服务器了（关了这种语言）
		}
		return
	}
	switch reg.srv.State() {
	case lsp.Ready:
	case lsp.Failed, lsp.Disabled, lsp.Missing, lsp.Stopped:
		if t != nil {
			d.SetServerOutline(nil, 0)
		}
		return
	default:
		return // 在起、空闲关了：先留着旧的
	}
	f := reg.srv.Features()
	if !f.DocumentSymbols {
		if t != nil {
			d.SetServerOutline(nil, 0)
		}
		return
	}
	ver := d.Buf.Version()
	if lm.a.Ws.lsps.outline == nil {
		lm.a.Ws.lsps.outline = map[*text.Buffer]*lspOutline{}
	}
	o := lm.a.Ws.lsps.outline[d.Buf]
	if o == nil {
		o = &lspOutline{}
		lm.a.Ws.lsps.outline[d.Buf] = o
	}
	if o.got == ver && t != nil {
		return
	}
	if o.got == ver && t == nil {
		// 同一个缓冲区的另一个标签已经要到了：抄过来
		for _, od := range lm.edTabs().AllDocs() {
			if od != d && od.Buf == d.Buf {
				if ot, ov := od.ServerOutline(); ot != nil && ov == ver {
					d.SetServerOutline(ot, ov)
					return
				}
			}
		}
	}
	if o.inflight || o.hasFail && o.failed == ver {
		return
	}
	o.inflight = true
	seq := o.seq.Next()
	doc := lm.lspDoc(d, reg)
	srv, ws, buf := reg.srv, wsScope(lm.a), d.Buf
	timeout := lm.a.W.Proc.LSPTimeout
	core.Go(ws, func(context.Context) (*outline.Tree, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		res, err := srv.DocumentSymbols(ctx, doc)
		cancel()
		var tree *outline.Tree
		if err == nil {
			tree = outline.Build(outline.Cap(lspOutlineSymbols(res.Symbols, doc.Text)))
		}
		return tree, err
	}, func(tree *outline.Tree, err error) {
		if !ws.Alive() || lm.a.Ws.lsps.outline[buf] != o || !o.seq.Is(seq) {
			return
		}
		o.inflight = false
		if err != nil {
			// 超时、出错、不支持：换回解析的大纲（旧的那棵对不上现在的行了），这一版不再要，改了再要
			lm.lspSetOutline(buf, nil, 0)
			o.failed, o.hasFail = doc.Version, true
			return
		}
		o.got, o.hasFail = doc.Version, false
		lm.lspSetOutline(buf, tree, doc.Version)
	})
}

// lspSetOutline 把服务器的大纲换到所有拿着 buf 的标签上。
func (lm LSPMod) lspSetOutline(buf *text.Buffer, t *outline.Tree, ver uint64) {
	for _, d := range lm.edTabs().AllDocs() {
		if d.Buf == buf {
			d.SetServerOutline(t, ver)
		}
	}
}

// lspOutlineSymbols 把服务器的文档符号换成大纲的（后台）：行从选中范围（名字）那一行起，到范围最后一行（不含下一行）。
// Go 的方法（gopls 给 "(*T).M"、和类型平级）照解析的大纲的样子挂到类型下面、Detail 写接收者；挂不上的写成 "(*T) M"。
func lspOutlineSymbols(syms []lsp.Symbol, t lsp.Text) []outline.Symbol {
	var conv func(s lsp.Symbol) outline.Symbol
	conv = func(s lsp.Symbol) outline.Symbol {
		start := min(max(s.SelStart, 0), t.Len())
		end := min(max(s.End, start), t.Len())
		o := outline.Symbol{Name: s.Name, Detail: oneLine(s.Detail, 60), Kind: lspOutlineKind(s.Kind), Line: t.LineOf(start), End: t.LineOf(end) + 1}
		for _, c := range s.Children {
			o.Children = append(o.Children, conv(c))
		}
		return o
	}
	out := make([]outline.Symbol, 0, len(syms))
	types := map[string]int{} // 类型名 → out 里的下标
	var methods []outline.Symbol
	for _, s := range syms {
		o := conv(s)
		if recv, name, ok := goMethodName(s.Name); ok {
			o.Name, o.Detail, o.Kind = name, recv, outline.Method
			methods = append(methods, o)
			continue
		}
		if o.Kind == outline.Type || o.Kind == outline.Class {
			types[o.Name] = len(out)
		}
		out = append(out, o)
	}
	for _, m := range methods {
		if i, ok := types[strings.TrimPrefix(m.Detail, "*")]; ok {
			out[i].Children = append(out[i].Children, m)
			continue
		}
		m.Name, m.Detail = "("+m.Detail+") "+m.Name, ""
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(x, y outline.Symbol) int { return cmp.Compare(x.Line, y.Line) })
	for i := range out {
		slices.SortStableFunc(out[i].Children, func(x, y outline.Symbol) int { return cmp.Compare(x.Line, y.Line) })
	}
	return out
}

// goMethodName 认 gopls 的方法名 "(*T).M" / "(T).M"：返回接收者（"*T"）和方法名。
func goMethodName(s string) (recv, name string, ok bool) {
	if !strings.HasPrefix(s, "(") {
		return "", "", false
	}
	i := strings.Index(s, ").")
	if i < 0 || i+2 >= len(s) {
		return "", "", false
	}
	return s[1:i], s[i+2:], true
}

// oneLine 是 s 的第一行，去掉首尾空白，最多 n 个字。
func oneLine(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		r := []rune(s)
		s = string(r[:n]) + "…"
	}
	return s
}

// lspOutlineKind 是协议里的符号种类在大纲里的种类。
func lspOutlineKind(k lsp.SymbolKind) outline.Kind {
	switch k {
	case lsp.SymbolFunction:
		return outline.Func
	case lsp.SymbolMethod, lsp.SymbolConstructor:
		return outline.Method
	case lsp.SymbolClass:
		return outline.Class
	case lsp.SymbolStruct, lsp.SymbolInterface, lsp.SymbolEnum, lsp.SymbolTypeParameter:
		return outline.Type
	case lsp.SymbolConstant, lsp.SymbolEnumMember:
		return outline.Const
	case lsp.SymbolModule, lsp.SymbolNamespace, lsp.SymbolPackage:
		return outline.Section
	}
	return outline.Var
}

// ---- ⌘T 的工作区符号 ----

// LSPSymbolDelay 是 "#" 停手多久才问服务器（测试改）。
var LSPSymbolDelay = 150 * time.Millisecond

// lspWsym 是 "#" 的服务器请求：q 是最后一次的输入，items 是它的结果（回来了才有）。
type lspWsym struct {
	q      string
	seq    core.Latest
	timer  *time.Timer
	cancel context.CancelFunc
	items  []PaletteItem
	done   bool // q 的结果回来了（可能是空的）
	ver    int  // 结果来一次加一：进 UpdatePalette 的签名，面板重算
}

// lspCancelWsym 作废在等的工作区符号请求。
func (lm LSPMod) lspCancelWsym() {
	w := &lm.a.Ws.lsps.wsym
	if w.timer != nil {
		w.timer.Stop()
	}
	if w.cancel != nil {
		w.cancel()
	}
	w.q, w.timer, w.cancel, w.items, w.done = "", nil, nil, nil, false
	w.seq.Cancel()
}

// lspWorkspaceMerge 是 workspaceSymbolItems 的后半（q 不空）：输入变了时作废上一次、停手 LSPSymbolDelay 后问服务器；
// q 的结果回来了就按（文件, 行）去重接在 items 后面。
func (lm LSPMod) lspWorkspaceMerge(q string, items []PaletteItem, note string) ([]PaletteItem, string) {
	if !lm.a.Ws.lsps.subbed {
		return items, note
	}
	w := &lm.a.Ws.lsps.wsym
	if q != w.q {
		lm.lspCancelWsym()
		w.q = q
		if len(lm.lspWsymServers()) == 0 {
			return items, note
		}
		seq, up, ws := w.seq.Count(), lm.a.W.Update, wsScope(lm.a)
		w.timer = time.AfterFunc(LSPSymbolDelay, func() {
			up(func() {
				if ws.Alive() && w.seq.Is(seq) {
					lm.lspAskWsym(q)
				}
			})
		})
		return items, note
	}
	if !w.done || len(w.items) == 0 {
		return items, note
	}
	seen := map[[2]any]bool{}
	for _, it := range items {
		if it.repo != nil {
			seen[[2]any{filepath.Join(it.repo.Root, filepath.FromSlash(it.path)), it.jump.Line}] = true
		}
	}
	pat := fuzzy.New(q)
	out := slices.Clip(items)
	added := 0
	for _, it := range w.items {
		k := [2]any{it.abs, it.jump.Line}
		if it.repo != nil {
			k[0] = filepath.Join(it.repo.Root, filepath.FromSlash(it.path))
			if lm.a.RepoFor(it.repo.Root) != it.repo {
				continue
			}
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, hits, ok := pat.MatchPath(it.Text, 0); ok {
			it.Hits = hits
		}
		out = append(out, it)
		if added++; added >= maxSymbolItems {
			break
		}
	}
	if added > 0 && note == i18n.T("没有匹配的符号") {
		note = ""
	}
	return out, note
}

// lspWsymServers 是能问工作区符号的服务器：这个窗口登记了文档的、就绪的、支持的；加上开着的语言在各仓库根上已经在跑的。
func (lm LSPMod) lspWsymServers() []*lsp.Server {
	var out []*lsp.Server
	add := func(s *lsp.Server) {
		if s != nil && !slices.Contains(out, s) && s.State() == lsp.Ready && s.Features().WorkspaceSymbols {
			out = append(out, s)
		}
	}
	for _, reg := range lm.a.Ws.lsps.docs {
		add(reg.srv)
	}
	lm.lspCheckSettings()
	for _, sp := range lm.a.Ws.lsps.specs {
		if sp.Extra {
			continue // 附加的服务器（ruff）只管诊断、代码操作、格式化
		}
		for _, r := range lm.a.Ws.Repos {
			add(lm.lsp().Server(sp, r.Root))
		}
	}
	return out
}

// lspAskWsym 问各服务器 q 的工作区符号（主线程发，后台等）。
func (lm LSPMod) lspAskWsym(q string) {
	w := &lm.a.Ws.lsps.wsym
	srvs := lm.lspWsymServers()
	if len(srvs) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	seq, ws := w.seq.Count(), wsScope(lm.a)
	timeout := lm.a.W.Proc.LSPTimeout
	core.Go(ws, func(context.Context) ([]lsp.WorkspaceSymbol, error) {
		var all []lsp.WorkspaceSymbol
		for _, s := range srvs {
			tctx, tcancel := context.WithTimeout(ctx, timeout)
			res, err := s.WorkspaceSymbols(tctx, q)
			tcancel()
			if err == nil {
				all = append(all, res.Symbols...)
			}
		}
		return all, nil
	}, func(all []lsp.WorkspaceSymbol, _ error) {
		if !ws.Alive() || !w.seq.Is(seq) {
			return
		}
		w.cancel = nil
		cancel()
		w.items, w.done = lm.lspWsymItems(all), true
		w.ver++
	})
}

// lspWsymItems 把服务器的工作区符号换成面板项：仓库里的写 仓库/路径:行，仓库外的写 ~/…:行（只读打开）。
func (lm LSPMod) lspWsymItems(syms []lsp.WorkspaceSymbol) []PaletteItem {
	out := make([]PaletteItem, 0, len(syms))
	for _, s := range syms {
		if s.Path == "" {
			continue
		}
		abs := filepath.Clean(s.Path)
		line := 0
		if s.HasRange {
			line = s.Range.Start.Line
		}
		it := PaletteItem{Kind: ItemSymbol, Text: s.Name, Detail: s.Container, Sym: lspOutlineKind(s.Kind), jump: docs.Jump{Line: line}, at: true}
		if r, rel := lm.a.Ws.repoOfPath(abs); r != nil {
			it.repo, it.path, it.Loc = r, rel, r.Name+"/"+rel+":"+strconv.Itoa(line+1)
		} else {
			it.abs, it.Loc = abs, files.Tilde(abs)+":"+strconv.Itoa(line+1)
		}
		out = append(out, it)
	}
	return out
}

// ---- 查找引用 ----

// LSPRefTimeout 是等服务器给引用的时限（测试改）。
var LSPRefTimeout = 5 * time.Second

const lspMaxRefs = 1000 // 引用最多列这么多处

// lspRef 是一处引用。
type lspRef struct {
	abs       string
	line, col int
	text      string
}

// lspReferences 问服务器 d 里 off 处的引用（FindReferences）：服务器没就绪、不支持返回 false（调用的走按名字搜）。
// 回来时工作区换了、又查了一次就丢掉；标签、内容变了（位置对不上了）也丢掉，但说一声；只是光标挪了照样列（查的是
// 按下时那个名字）。出错、空、超时走按名字搜。
func (lm LSPMod) lspReferences(d *docs.Doc, off int, word string) bool {
	reg := lm.lspReady(d)
	if reg == nil || !reg.srv.Features().References {
		return false
	}
	doc := lm.lspDoc(d, reg)
	open := map[string]lsp.Text{} // 开着的文件：按缓冲区换算、预览（没存的改动也算）
	for _, od := range lm.edTabs().AllDocs() {
		if od.IsFile() && od.Buf != nil && !od.Loading && od.Abs != "" {
			if _, ok := open[od.Abs]; !ok {
				open[od.Abs] = od.Buf.Snapshot()
			}
		}
	}
	srv, ws := reg.srv, wsScope(lm.a)
	buf, dgen := d.Buf, d.Gen.Count()
	seq := lm.a.Ws.lsps.refSeq.Next()
	timeout := LSPRefTimeout
	core.Go(ws, func(context.Context) ([]lspRef, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		res, err := srv.References(ctx, doc, off, true)
		cancel()
		var refs []lspRef
		if err == nil {
			refs = lspRefs(res, open)
		}
		return refs, err
	}, func(refs []lspRef, err error) {
		if !ws.Alive() || !lm.a.Ws.lsps.refSeq.Is(seq) {
			return
		}
		if !d.Gen.Is(dgen) || d.Buf != buf || buf.Version() != doc.Version {
			lm.a.Ws.Toast = i18n.Tf("等 %s 给引用时 %s 改了，没列出来；再查一次", srv.Name(), d.Title)
			return
		}
		if err != nil || len(refs) == 0 {
			lm.search().findReferencesByName(d, word)
			lm.a.Ws.Toast = i18n.Tf("%s 没给出引用，改为按名字搜（文本匹配）", srv.Name()) // 说清楚下面的不是服务器的结果
			return
		}
		lm.lspShowRefs(d, word, refs, srv.Name())
	})
	return true
}

// lspRefs 把引用的位置读成行列和那一行（后台）：开着的文件用缓冲区的快照，没开的读磁盘（同一个文件只读一次，
// 超过 lspMaxBytes 的不读）；按（文件, 行）去重，最多 lspMaxRefs 处。
func lspRefs(res lsp.References, open map[string]lsp.Text) []lspRef {
	texts := map[string]lsp.Text{}
	seen := map[[2]any]bool{}
	var out []lspRef
	for _, loc := range res.Locations {
		abs, ok := loc.URI.Path()
		if !ok {
			continue
		}
		abs = filepath.Clean(abs)
		t, ok := texts[abs]
		if !ok {
			if ot, ok := open[abs]; ok {
				t = ot
			} else if fi, err := os.Stat(abs); err == nil && fi.Mode().IsRegular() && fi.Size() <= lspMaxBytes {
				if b, err := os.ReadFile(abs); err == nil && utf8.Valid(b) {
					t = lsp.TextOf(strings.ReplaceAll(string(b), "\r\n", "\n"))
				}
			}
			texts[abs] = t
		}
		r := lspRef{abs: abs, line: loc.Range.Start.Line, col: loc.Range.Start.Character}
		if t != nil {
			o := lsp.ToOff(t, loc.Range.Start, res.Encoding)
			r.line = t.LineOf(o)
			r.col = o - t.LineStart(r.line)
			r.text = clip(strings.TrimSpace(t.Slice(t.LineStart(r.line), t.LineEnd(r.line))), 160)
		}
		k := [2]any{abs, r.line}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
		if len(out) == lspMaxRefs {
			break
		}
	}
	return out
}

// lspShowRefs 在面板里列引用（"#名字"）：这个文件的、同一个仓库的、别的仓库的、仓库外的，再按位置。
// 框下面的提示写几处、哪个服务器给的（"12 处引用 · gopls"）。
func (lm LSPMod) lspShowRefs(d *docs.Doc, word string, refs []lspRef, server string) {
	hits := make([]int, 0, len(word))
	for i := range word {
		hits = append(hits, i)
	}
	items := make([]PaletteItem, 0, len(refs))
	for _, r := range refs {
		it := PaletteItem{Kind: ItemSymbol, Text: word, Hits: hits, Detail: r.text, Sym: outline.Var,
			jump: docs.Jump{Line: r.line, Col: r.col}, at: true, ref: true}
		if rp, rel := lm.a.Ws.repoOfPath(r.abs); rp != nil {
			it.repo, it.path, it.Loc = rp, rel, rp.Name+"/"+rel+":"+strconv.Itoa(r.line+1)
		} else {
			it.abs, it.Loc = r.abs, files.Tilde(r.abs)+":"+strconv.Itoa(r.line+1)
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y PaletteItem) int {
		return cmp.Or(cmp.Compare(lspNear(x, d), lspNear(y, d)), refLocCmp(x, y), cmp.Compare(x.jump.Line, y.jump.Line))
	})
	lm.palette().OpenPalette("#" + word)
	lm.palette().showDefs(word, d, "", items, i18n.Tf("%s · %s", i18n.Tn("%d 处引用", len(items)), server))
}

// refLocCmp 按文件比（Loc 去掉行号）。
func refLocCmp(x, y PaletteItem) int {
	fx, _, _ := strings.Cut(x.Loc, ":")
	fy, _, _ := strings.Cut(y.Loc, ":")
	if x.repo != nil && y.repo != nil {
		fx, fy = x.repo.Name+"/"+x.path, y.repo.Name+"/"+y.path
	}
	return strings.Compare(fx, fy)
}
