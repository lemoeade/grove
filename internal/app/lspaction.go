package app

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是语言服务器的代码操作（editor.codeAction，⌘.）：按光标或选区问（带上重叠的诊断，lsp 包做），
// 在命令面板的代码操作模式里列出来——推荐的在前，再按快速修复 / 重构 / 源代码操作分组；不能用的灰着、后面写原因；
// 只有命令、命令又不在白名单（Spec.EditCommands）里的不列。选中后要 resolve 的先 resolve，编辑走 applyWorkspaceEdit；
// 白名单里的命令走 ExecuteCommand，服务器发回来的 applyEdit 也走同一个口（lspApplyEdit），回给服务器的是真的结果。
//
// 一个文件交给了几个服务器（主服务器加附加的，比如 ty + ruff）时同时问它们，每个有自己的时限；列表是主服务器的在前，
// 每项记着来自哪个服务器，resolve、执行命令、接 applyEdit 都找它。第一个带回操作的回来后，别的最多再等
// lspActionGrace：慢的、出错的不挡、不丢别人的。

// actionAsk 是命令面板代码操作模式在列的那次。
type actionAsk struct {
	d    *docs.Doc
	buf  *text.Buffer
	gen  int
	ver  uint64
	name string // 问了的服务器名（面板标题写它；几个时用 ", " 连起来）
	many bool   // 列表里有不止一个服务器的操作：每项后面写服务器名
	list []lspAction
	busy bool // 正在 resolve 第 at 项：面板开着、那一行转圈，回车先不接
	at   int
}

// lspAction 是列表里的一项：group 是分组（0 快速修复、1 重构、2 源代码操作、3 其他），off 不为空是不能用的原因；
// srv 是它来自的服务器（resolve、执行命令都找它）。
type lspAction struct {
	a     lsp.CodeAction
	group int
	off   string
	srv   *lsp.Server
}

// lspActionServers 是 d 现在能问代码操作的服务器：登记了的、就绪的、支持的，主服务器在前。
func (lm LSPMod) lspActionServers(d *docs.Doc) []*lsp.Server {
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if reg == nil {
		return nil
	}
	var out []*lsp.Server
	for _, s := range reg.servers() {
		if s.State() == lsp.Ready && s.Features().CodeActions {
			out = append(out, s)
		}
	}
	return out
}

// CodeActionWhy 是 d 现在不能要代码操作的原因（空 = 能）：主服务器、附加的服务器有一个能问就能。
func (lm LSPMod) CodeActionWhy(d *docs.Doc) string {
	why := lm.lspWriteWhy(d, func(f lsp.Features) bool { return f.CodeActions },
		func(name string) string { return i18n.Tf("%s 不支持代码操作", name) })
	if why == "" || d == nil || d.Buf == nil || !d.Editable() || len(lm.lspExtrasOf(d)) == 0 {
		return why
	}
	lm.SyncLSP(d)
	if len(lm.lspActionServers(d)) > 0 {
		return ""
	}
	if _, ok := lm.lspSpecOf(d); ok {
		return why // 主服务器的原因（还没就绪、不支持……）
	}
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if reg == nil || len(reg.extras) == 0 {
		return why
	}
	e := reg.extras[0]
	if e.srv.State() != lsp.Ready {
		return i18n.Tf("%s 还没就绪", e.spec.Name)
	}
	return i18n.Tf("%s 不支持代码操作", e.spec.Name)
}

// CodeAction 是 ⌘.：问光标处（有选区时问选区）的代码操作，有就开命令面板列出来，没有提示一声。
func (lm LSPMod) CodeAction(d *docs.Doc) {
	if why := lm.CodeActionWhy(d); why != "" {
		lm.a.Ws.Toast = why
		return
	}
	srvs := lm.lspActionServers(d)
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if len(srvs) == 0 || reg == nil {
		return
	}
	doc := lm.lspDoc(d, reg)
	sel := d.Selection()
	from, to := min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)
	ws := wsScope(lm.a)
	buf, dgen := d.Buf, d.Gen.Count()
	seq := lm.a.Ws.lsps.edit.seq.Next()
	timeout, grace := lm.a.W.Proc.LSPEditTimeout, lm.a.W.Proc.LSPActionGrace // 包级开关在主线程上读好
	core.Go(ws, func(ctx context.Context) ([]*actionAnswer, error) {
		return askEach(ctx, srvs, timeout, grace, func(ctx context.Context, s *lsp.Server) (lsp.CodeActions, error) {
			return s.CodeActions(ctx, doc, from, to, lsp.CodeActionOptions{})
		}), nil
	}, func(got []*actionAnswer, _ error) {
		if !ws.Alive() || !lm.a.Ws.lsps.edit.seq.Is(seq) {
			return
		}
		if !d.Gen.Is(dgen) || d.Buf != buf || buf.Version() != doc.Version {
			return // 等的时候改了、换了：这次作废
		}
		lm.offerActions(&actionAsk{d: d, buf: buf, gen: dgen, ver: doc.Version}, srvs, got)
	})
}

// actionAnswer 是第 i 个服务器对"这里有什么代码操作"的答复。
type actionAnswer struct {
	i   int
	res lsp.CodeActions
	err error
}

// askEach 在后台一起问 srvs，每个最多等 timeout；有一个给了操作之后，别的再等 grace。没等到的那个是 nil。
func askEach(parent context.Context, srvs []*lsp.Server, timeout, grace time.Duration,
	ask func(context.Context, *lsp.Server) (lsp.CodeActions, error)) []*actionAnswer {
	ch := make(chan *actionAnswer, len(srvs))
	for i, s := range srvs {
		core.Spawn(func() { // 各服务器一个，答案交给等在下面的这个 goroutine 汇总，不回主线程
			ctx, cancel := context.WithTimeout(parent, timeout)
			defer cancel()
			res, err := ask(ctx, s)
			ch <- &actionAnswer{i, res, err}
		})
	}
	got := make([]*actionAnswer, len(srvs))
	var late <-chan time.Time
wait:
	for range srvs {
		select {
		case an := <-ch:
			got[an.i] = an
			if late == nil && an.err == nil && len(an.res.Actions) > 0 {
				late = time.After(grace)
			}
		case <-late:
			break wait // 别的还没回：不等了
		case <-parent.Done():
			break wait
		}
	}
	return got
}

// offerActions 把 srvs 给的操作合成一张表，在命令面板里让人挑；一个都没有的说一声。
func (lm LSPMod) offerActions(ask *actionAsk, srvs []*lsp.Server, got []*actionAnswer) {
	var names, errs []string
	from := 0
	for i, an := range got {
		name := srvs[i].Name()
		names = append(names, name)
		switch {
		case an == nil:
		case an.err != nil:
			errs = append(errs, name+i18n.Colon()+lspErrText(an.err))
		default:
			part := lspActionList(an.res.Actions)
			for j := range part {
				part[j].srv = srvs[i]
			}
			if len(part) > 0 {
				from++
			}
			ask.list = append(ask.list, part...)
		}
	}
	switch {
	case len(ask.list) > 0:
		ask.name, ask.many = strings.Join(names, ", "), from > 1
		lm.palette().OpenPalette("")
		lm.paletteAsk().askActions(ask, ask.name)
	case len(errs) > 0:
		lm.a.Ws.Toast = i18n.Tf("代码操作失败：%v", strings.Join(errs, i18n.Comma()))
	default:
		lm.a.Ws.Toast = i18n.T("这里没有代码操作")
	}
}

// lspActionList 挑出要列的、排好：只有命令而命令不在白名单里的、什么都不做的不列；推荐的在前，再按分组，同组按服务器的顺序。
func lspActionList(as []lsp.CodeAction) []lspAction {
	var out []lspAction
	for _, ca := range as {
		it := lspAction{a: ca, group: actionGroup(ca.Kind)}
		switch {
		case ca.Disabled != "":
			it.off = ca.Disabled
		case ca.HasEdit && ca.EditErr != nil:
			it.off = ca.EditErr.Error()
		case !ca.HasEdit && !ca.NeedsResolve && (ca.Command == "" || !ca.Allowed):
			continue
		}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(x, y lspAction) int {
		px, py := x.a.Preferred && x.off == "", y.a.Preferred && y.off == ""
		if px != py {
			if px {
				return -1
			}
			return 1
		}
		return cmp.Compare(x.group, y.group)
	})
	return out
}

// actionGroup 是种类 kind 的分组。
func actionGroup(kind string) int {
	switch {
	case kind == lsp.KindQuickFix || strings.HasPrefix(kind, lsp.KindQuickFix+"."):
		return 0
	case kind == lsp.KindRefactor || strings.HasPrefix(kind, lsp.KindRefactor+"."):
		return 1
	case kind == lsp.KindSource || strings.HasPrefix(kind, lsp.KindSource+"."):
		return 2
	}
	return 3
}

// actionGroupName 是分组的名字（列表右边的灰字）。
func actionGroupName(g int) string {
	switch g {
	case 0:
		return i18n.T("快速修复")
	case 1:
		return i18n.T("重构")
	case 2:
		return i18n.T("源代码操作")
	}
	return i18n.T("其他")
}

// actionItems 是代码操作模式的列表：输入的字模糊匹配标题（空的时候全列，按 lspActionList 的顺序）。
func (lm LSPMod) actionItems(ask *actionAsk, text string) ([]PaletteItem, string) {
	pat := fuzzy.New(strings.TrimSpace(text))
	var items []PaletteItem
	for i, it := range ask.list {
		pi := PaletteItem{Kind: ItemCodeAction, Text: it.a.Title, Detail: actionGroupName(it.group), Off: it.off != "", pick: i,
			Group: it.group, Preferred: it.a.Preferred && it.off == ""}
		if it.off != "" {
			pi.Detail = it.off
		}
		if ask.many && it.srv != nil {
			pi.Detail += " · " + it.srv.Name()
		}
		if !pat.Empty() {
			_, hits, ok := pat.Match(it.a.Title, 0)
			if !ok {
				continue
			}
			pi.Hits = hits
		}
		items = append(items, pi)
	}
	if len(items) == 0 {
		return nil, i18n.T("没有匹配的代码操作")
	}
	return items, i18n.Tn("%d 个代码操作 · 回车执行：改到别的文件时先给你看预览", len(items))
}

// acceptAction 是代码操作模式里选了第 i 项。要 resolve 的先留着面板、那一行转圈，等服务器给了改动再关面板做；
// 等的时候面板关了、换了（Esc、又按了 ⌘.）就不做了。
func (lm LSPMod) acceptAction(ask *actionAsk, i int) {
	if i < 0 || i >= len(ask.list) || ask.busy {
		return
	}
	it := ask.list[i]
	if it.off != "" {
		lm.a.Ws.Toast = i18n.Tf("“%s”现在不能用：%s", it.a.Title, it.off)
		return
	}
	d := ask.d
	if !d.Gen.Is(ask.gen) || d.Buf != ask.buf || ask.buf.Version() != ask.ver || lm.edTabs().GroupOf(d) == nil {
		lm.palette().ClosePalette()
		lm.a.Ws.Toast = i18n.T("文件在选的时候改了，代码操作作废了")
		return
	}
	if !it.a.NeedsResolve {
		lm.palette().ClosePalette()
		lm.runAction(it.srv, it.a)
		return
	}
	ask.busy, ask.at = true, i
	name := ask.name
	if it.srv != nil {
		name = it.srv.Name()
	}
	lm.paletteAsk().actionBusy(ask, i, i18n.Tf("正在向 %s 要“%s”的改动…", name, it.a.Title))
	srv, ws := it.srv, wsScope(lm.a)
	seq := lm.a.Ws.lsps.edit.seq.Next()
	ca := it.a
	timeout := lm.a.W.Proc.LSPEditTimeout
	core.Go(ws, func(parent context.Context) (lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.ResolveCodeAction(ctx, ca)
		cancel()
		return res, err
	}, func(res lsp.CodeAction, err error) {
		ask.busy = false
		if !ws.Alive() {
			return
		}
		lm.paletteAsk().actionBusy(ask, -1, "")
		if !lm.a.Ws.lsps.edit.seq.Is(seq) || !lm.paletteAsk().askingActions(ask) {
			return // 等的时候面板关了、换了、又发了别的请求：这次不做
		}
		lm.palette().ClosePalette()
		if err != nil {
			lm.a.Ws.Toast = i18n.Tf("代码操作失败：%v", lspErrText(err))
			return
		}
		if !d.Gen.Is(ask.gen) || d.Buf != ask.buf || ask.buf.Version() != ask.ver || lm.edTabs().GroupOf(d) == nil {
			lm.a.Ws.Toast = i18n.T("文件在选的时候改了，代码操作作废了")
			return
		}
		lm.runAction(srv, res)
	})
}

// runAction 做一个（resolve 好的）代码操作：有编辑先应用编辑（应用了才接着执行命令），只有命令的执行白名单里的命令。
func (lm LSPMod) runAction(srv *lsp.Server, ca lsp.CodeAction) {
	var after func()
	if ca.Command != "" {
		if ca.Allowed {
			after = func() { lm.lspExecute(srv, ca) }
		} else {
			after = func() {
				lm.a.Ws.Toast += i18n.Tf("；没有执行它带的命令 %s（Grove 只执行允许的命令）", ca.Command)
			}
		}
	}
	switch {
	case ca.Disabled != "":
		lm.a.Ws.Toast = i18n.Tf("“%s”现在不能用：%s", ca.Title, ca.Disabled)
	case ca.HasEdit && ca.EditErr != nil:
		lm.a.Ws.Toast = i18n.Tf("没有应用“%s”：%v", ca.Title, ca.EditErr)
	case ca.HasEdit:
		lm.applyWorkspaceEdit(ca.Edit, editOpts{title: ca.Title, after: after})
	case ca.Command != "" && ca.Allowed:
		lm.lspExecute(srv, ca)
	case ca.Command != "":
		lm.a.Ws.Toast = i18n.Tf("“%s”要执行命令 %s，Grove 只执行允许的命令", ca.Title, ca.Command)
	default:
		lm.a.Ws.Toast = i18n.Tf("%s：没有要改的地方", ca.Title)
	}
}

// lspExecuteTimeout 是 ExecuteCommand 等回复的时限：服务器在回复之前发 applyEdit，要等用户看完预览。
var lspExecuteTimeout = lsp.ApplyEditTimeout + 10*time.Second

// lspExecute 让服务器执行白名单里的命令：等它回复的这段时间（cmdWait、cmdBy）才接这个服务器发来的 applyEdit。
func (lm LSPMod) lspExecute(srv *lsp.Server, ca lsp.CodeAction) {
	e := &lm.a.Ws.lsps.edit
	name := srv.Name()
	e.cmdWait++
	if e.cmdBy == nil {
		e.cmdBy = map[string]int{}
	}
	e.cmdBy[name]++
	ws := wsScope(lm.a)
	timeout := lspExecuteTimeout
	core.Go(ws, func(parent context.Context) (struct{}, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		err := srv.ExecuteCommand(ctx, ca)
		cancel()
		return struct{}{}, err
	}, func(_ struct{}, err error) {
		if !ws.Alive() {
			return
		}
		e.cmdWait = max(0, e.cmdWait-1)
		if e.cmdBy[name] > 1 {
			e.cmdBy[name]--
		} else {
			delete(e.cmdBy, name)
		}
		if err != nil {
			lm.a.Ws.Toast = i18n.Tf("“%s”执行失败：%v", ca.Title, lspErrText(err))
		}
	})
}
