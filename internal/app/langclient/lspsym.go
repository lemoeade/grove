package langclient

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是语言服务器的符号：
//   - 大纲：服务器开着、就绪时，大纲面板、⇧⌘O、粘性滚动、面包屑……用服务器给的文档符号（Doc.SetServerOutline）。
//     按缓冲区和版本记着，后台去要；改着的时候先用旧的那棵（不在两种大纲之间来回跳），第一次要到之前、出错时用解析的。
//   - ⌘T（"#"）：按名字的索引先出，停手 LSPSymbolDelay 后问服务器，结果按（文件, 行）去重接在后面，写上是哪个仓库的；
//     输入变了作废上一次。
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
func (lm Mod) lspOutlineTick(d *docs.Doc) {
	reg := lm.st().docs[d.Buf]
	if reg == nil || !outline.Supported(d.Name()) {
		return
	}
	t, _ := d.ServerOutline()
	use, wait := reg.outlines()
	if wait {
		return // 先留着旧的
	}
	if !use {
		if t != nil {
			d.SetServerOutline(nil, 0)
		}
		return
	}
	if lm.st().outline == nil {
		lm.st().outline = map[*text.Buffer]*lspOutline{}
	}
	o := lm.st().outline[d.Buf]
	if o == nil {
		o = &lspOutline{}
		lm.st().outline[d.Buf] = o
	}
	ver := d.Buf.Version()
	if o.got == ver {
		if t != nil {
			return
		}
		// 同一个缓冲区的另一个标签已经要到了：抄过来
		for _, od := range lm.h.AllDocs() {
			if ot, ov := od.ServerOutline(); od.Buf == d.Buf && ot != nil && ov == ver {
				d.SetServerOutline(ot, ov)
				return
			}
		}
	}
	if !o.inflight && !(o.hasFail && o.failed == ver) {
		lm.askOutline(d, reg, o)
	}
}

// outlines 是这个文件的服务器给不给大纲；wait 是还不知道（在起、空闲关了）。
func (reg *lspReg) outlines() (use, wait bool) {
	if reg.srv == nil {
		return false, false // 不交给语言服务器了（关了这种语言）
	}
	switch reg.srv.State() {
	case lsp.Ready:
		return reg.srv.Features().DocumentSymbols, false
	case lsp.Failed, lsp.Disabled, lsp.Missing, lsp.Stopped:
		return false, false
	}
	return false, true
}

// askOutline 向服务器要 d 这一版的大纲，到了换上。
func (lm Mod) askOutline(d *docs.Doc, reg *lspReg, o *lspOutline) {
	o.inflight = true
	seq := o.seq.Next()
	doc := lm.lspDoc(d, reg)
	srv, ws, buf := reg.srv, lm.h.Scope(), d.Buf
	timeout := lm.h.Env().LSPTimeout
	core.Go(ws, func(ctx context.Context) (*outline.Tree, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		res, err := srv.DocumentSymbols(ctx, doc)
		if err != nil {
			return nil, err
		}
		return outline.Build(outline.Cap(lspOutlineSymbols(res.Symbols, doc.Text))), nil
	}, func(tree *outline.Tree, err error) {
		if !ws.Alive() || lm.st().outline[buf] != o || !o.seq.Is(seq) {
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
func (lm Mod) lspSetOutline(buf *text.Buffer, t *outline.Tree, ver uint64) {
	for _, d := range lm.h.AllDocs() {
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
	q     string
	seq   core.Latest
	timer *time.Timer
	items []Item
	ver   int // 结果来一次加一：进 UpdatePalette 的签名，面板重算
}

// LSPCancelSymbols 作废在等的工作区符号请求。
func (lm Mod) LSPCancelSymbols() {
	w := &lm.st().wsym
	if w.timer != nil {
		w.timer.Stop()
	}
	w.q, w.timer, w.items = "", nil, nil
	w.seq.Cancel()
}

// lspWorkspaceMerge 是 WorkspaceSymbolItems 的后半（q 不空）：输入变了时作废上一次、停手 LSPSymbolDelay 后问服务器；
// q 的结果回来了就按（文件, 行）去重接在 items 后面。
func (lm Mod) lspWorkspaceMerge(q string, items []Item, note string) ([]Item, string) {
	if !lm.st().subbed {
		return items, note
	}
	w := &lm.st().wsym
	if q != w.q {
		lm.LSPCancelSymbols()
		w.q = q
		if len(lm.lspWsymServers()) == 0 {
			return items, note
		}
		seq, ws := w.seq.Count(), lm.h.Scope()
		w.timer = time.AfterFunc(LSPSymbolDelay, func() {
			ws.Up(func() {
				if ws.Alive() && w.seq.Is(seq) {
					lm.lspAskWsym(q)
				}
			})
		})
		return items, note
	}
	if len(w.items) == 0 {
		return items, note
	}
	seen := map[[2]any]bool{}
	for _, it := range items {
		if it.Repo != nil {
			seen[[2]any{filepath.Join(it.Repo.Root, filepath.FromSlash(it.Path)), it.Jump.Line}] = true
		}
	}
	pat := fuzzy.New(q)
	out := slices.Clip(items)
	added := 0
	for _, it := range w.items {
		k := [2]any{it.Abs, it.Jump.Line}
		if it.Repo != nil {
			k[0] = filepath.Join(it.Repo.Root, filepath.FromSlash(it.Path))
			if lm.h.RepoFor(it.Repo.Root) != it.Repo {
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
func (lm Mod) lspWsymServers() []*lsp.Server {
	var out []*lsp.Server
	add := func(s *lsp.Server) {
		if s != nil && !slices.Contains(out, s) && s.State() == lsp.Ready && s.Features().WorkspaceSymbols {
			out = append(out, s)
		}
	}
	for _, reg := range lm.st().docs {
		add(reg.srv)
	}
	lm.LSPCheckSettings()
	for _, sp := range lm.st().specs {
		if sp.Extra {
			continue // 附加的服务器（ruff）只管诊断、代码操作、格式化
		}
		for _, r := range lm.h.Repos() {
			add(lm.lsp().Server(sp, r.Root))
		}
	}
	return out
}

// lspAskWsym 问各服务器 q 的工作区符号（主线程发，后台等）。
func (lm Mod) lspAskWsym(q string) {
	w := &lm.st().wsym
	srvs := lm.lspWsymServers()
	if len(srvs) == 0 {
		return
	}
	timeout := lm.h.Env().LSPTimeout
	core.GoLatest(&w.seq, lm.h.Scope(), func(ctx context.Context) ([]lsp.WorkspaceSymbol, error) {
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
		w.items = lm.lspWsymItems(all)
		w.ver++
	})
}

// lspWsymItems 把服务器的工作区符号换成面板项：仓库里的写 仓库/路径:行，仓库外的写 ~/…:行（只读打开）。
func (lm Mod) lspWsymItems(syms []lsp.WorkspaceSymbol) []Item {
	out := make([]Item, 0, len(syms))
	for _, s := range syms {
		if s.Path == "" {
			continue
		}
		t := lspTarget{abs: filepath.Clean(s.Path), text: s.Container}
		if s.HasRange {
			t.line = s.Range.Start.Line
		}
		it := lm.lspLocationItem(s.Name, nil, t)
		it.Sym = lspOutlineKind(s.Kind)
		out = append(out, it)
	}
	return out
}
