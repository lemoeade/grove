package langclient

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
)

// 这个文件是语言服务器的代码操作（editor.codeAction，⌘.）：按光标或选区问（带上重叠的诊断，lsp 包做），
// 在光标旁边的菜单里列出来（editbox.go）——按快速修复 / 重构 / 源代码操作分组，组里推荐的在前；不能用的灰着、后面写原因；
// 只有命令、命令又不在白名单（Spec.EditCommands）里的不列。选中后要 resolve 的先 resolve，编辑走 applyWorkspaceEdit；
// 白名单里的命令走 ExecuteCommand，服务器发回来的 applyEdit 也走同一个口（lspApplyEdit），回给服务器的是真的结果。
//
// 一个文件交给了几个服务器（主服务器加附加的，比如 ty + ruff）时同时问它们，每个有自己的时限；列表是主服务器的在前，
// 每项记着来自哪个服务器，resolve、执行命令、接 applyEdit 都找它。第一个带回操作的回来后，别的最多再等
// lspActionGrace：慢的、出错的不挡、不丢别人的。

// lspAction 是列表里的一项：group 是分组（0 快速修复、1 重构、2 源代码操作、3 其他），off 不为空是不能用的原因；
// srv 是它来自的服务器（resolve、执行命令都找它）。
type lspAction struct {
	a     lsp.CodeAction
	group int
	off   string
	srv   *lsp.Server
}

// lspActionServers 是 d 现在能问代码操作的服务器：登记了的、就绪的、支持的，主服务器在前。
func (lm Mod) lspActionServers(d *docs.Doc) []*lsp.Server {
	reg := lm.st().docs[d.Buf]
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

// CodeAction 是 ⌘.：问光标处（有选区时问选区）的代码操作。
func (lm Mod) CodeAction(d *docs.Doc) {
	if d == nil {
		lm.CodeActionAt(d, 0, 0)
		return
	}
	sel := d.Selection()
	lm.CodeActionAt(d, min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head))
}

// CodeActionAt 问 d 里 [from, to) 的代码操作，有就在 from 旁边开菜单，没有提示一声。
func (lm Mod) CodeActionAt(d *docs.Doc, from, to int) {
	if l := lm.actionLack(d); l.any() {
		lm.sayLack(needAction().name, l)
		return
	}
	srvs := lm.lspActionServers(d)
	reg := lm.st().docs[d.Buf]
	if len(srvs) == 0 || reg == nil {
		return
	}
	doc := lm.lspDoc(d, reg)
	asked := d.Stamp()
	var names []string
	for _, s := range srvs {
		names = append(names, s.Name())
	}
	box := lm.waitBox(d, from, i18n.Tf("正在问 %s 有哪些代码操作…", strings.Join(names, i18n.Comma())))
	timeout, grace := lm.h.Env().LSPEditTimeout, lm.h.Env().LSPActionGrace // 包级开关在主线程上读好
	core.GoLatest(&lm.st().edit.seq, lm.h.Scope(), func(ctx context.Context) ([]*actionAnswer, error) {
		return askEach(ctx, srvs, timeout, grace, func(ctx context.Context, s *lsp.Server) (lsp.CodeActions, error) {
			return s.CodeActions(ctx, doc, from, to, lsp.CodeActionOptions{})
		}), nil
	}, func(got []*actionAnswer, _ error) {
		lm.CloseEditBox()
		if !asked.Same() {
			return // 等的时候改了、换了：这次作废
		}
		if k := lm.actionsOf(srvs, got); k != nil {
			k.from, box.Actions = asked, k
			lm.st().edit.box = box
		}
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

// actionsOf 把 srvs 给的操作合成一张表；一个都没有的说一声，返回 nil。
func (lm Mod) actionsOf(srvs []*lsp.Server, got []*actionAnswer) *ActionAsk {
	var errs []string
	k, from := &ActionAsk{}, 0
	for i, an := range got {
		name := srvs[i].Name()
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
			k.list = append(k.list, part...)
		}
	}
	switch {
	case len(k.list) > 0:
		sortActions(k.list) // 几个服务器的合在一组里
		k.many = from > 1
		k.fill()
		return k
	case len(errs) > 0:
		lm.h.SayFailed(i18n.Tf("代码操作失败：%v", strings.Join(errs, i18n.Comma())))
	default:
		lm.h.SayNot(i18n.T("这里没有代码操作"))
	}
	return nil
}

// lspActionList 挑出要列的：只有命令而命令不在白名单里的、什么都不做的不列。
func lspActionList(as []lsp.CodeAction) []lspAction {
	var out []lspAction
	for _, ca := range as {
		it := lspAction{a: ca, group: actionGroup(ca.Kind)}
		switch {
		case ca.Disabled != "":
			it.off = ca.Disabled
		case ca.HasEdit && ca.EditErr != nil:
			it.off = lspErrText(ca.EditErr)
		case !ca.HasEdit && !ca.NeedsResolve && (ca.Command == "" || !ca.Allowed):
			continue
		}
		out = append(out, it)
	}
	return out
}

// sortActions 按分组排，组里推荐的在前，再按服务器的顺序。
func sortActions(as []lspAction) {
	rest := func(it lspAction) int {
		if it.a.Preferred && it.off == "" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(as, func(x, y lspAction) int {
		return cmp.Or(cmp.Compare(x.group, y.group), cmp.Compare(rest(x), rest(y)))
	})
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

// actionGroupName 是分组的名字。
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

// actionStale 是在选的时候（或等 resolve 的时候）标签关了、内容变了：k 里的改动对着的是那时的文字，不能用了。
func (lm Mod) actionStale(k *ActionAsk) bool {
	return !k.from.Same() || !lm.h.HasTab(k.from.Doc())
}

// AcceptAction 是菜单里选了第 i 项。要 resolve 的先留着菜单、那一行转圈，等服务器给了改动再关掉做；
// 等的时候菜单关了、换了（Esc、又按了 ⌘.）就不做了。
func (lm Mod) AcceptAction(k *ActionAsk, i int) {
	if i < 0 || i >= len(k.list) || k.busy {
		return
	}
	it := k.list[i]
	if it.off != "" {
		return // 原因就写在那一行
	}
	stale := func() bool {
		if !lm.actionStale(k) {
			return false
		}
		lm.h.SayNot(i18n.T("文件在选的时候改了，代码操作作废了"))
		return true
	}
	if stale() {
		lm.CloseEditBox()
		return
	}
	if !it.a.NeedsResolve {
		lm.CloseEditBox()
		lm.runAction(it.srv, it.a)
		return
	}
	k.busy, k.at = true, i
	srv := it.srv
	ask(lm, &lm.st().edit.seq, lm.h.Env().LSPEditTimeout, func(ctx context.Context) (lsp.CodeAction, error) {
		return srv.ResolveCodeAction(ctx, it.a)
	}, func(res lsp.CodeAction, err error) { // 等的时候菜单关了、又发了别的请求：不会到这里
		k.busy = false
		lm.CloseEditBox()
		switch {
		case err != nil:
			lm.h.SayFailed(i18n.Tf("代码操作失败：%v", lspErrText(err)))
		case !stale():
			lm.runAction(srv, res)
		}
	})
}

// runAction 做一个（resolve 好的）代码操作：有编辑先应用编辑（应用了才接着执行命令），只有命令的执行白名单里的命令。
func (lm Mod) runAction(srv *lsp.Server, ca lsp.CodeAction) {
	var after func()
	if ca.Command != "" {
		if ca.Allowed {
			after = func() { lm.lspExecute(srv, ca) }
		} else {
			after = func() {
				lm.h.SayMore(i18n.Tf("；没有执行它带的命令 %s（Grove 只执行允许的命令）", ca.Command))
			}
		}
	}
	switch {
	case ca.Disabled != "":
		lm.h.SayNot(i18n.Tf("“%s”现在不能用：%s", ca.Title, ca.Disabled))
	case ca.HasEdit && ca.EditErr != nil:
		lm.h.SayFailed(i18n.Tf("没有应用“%s”：%v", ca.Title, lspErrText(ca.EditErr)))
	case ca.HasEdit:
		lm.applyWorkspaceEdit(ca.Edit, editOpts{title: ca.Title, after: after})
	case ca.Command != "" && ca.Allowed:
		lm.lspExecute(srv, ca)
	case ca.Command != "":
		lm.h.SayNot(i18n.Tf("“%s”要执行命令 %s，Grove 只执行允许的命令", ca.Title, ca.Command))
	default:
		lm.h.SayNot(i18n.Tf("%s：没有要改的地方", ca.Title))
	}
}

// lspExecuteTimeout 是 ExecuteCommand 等回复的时限：服务器在回复之前发 applyEdit，要等用户看完预览。
var lspExecuteTimeout = lsp.ApplyEditTimeout + 10*time.Second

// lspExecute 让服务器执行白名单里的命令：等它回复的这段时间（cmdBy）才接这个服务器发来的 applyEdit。
func (lm Mod) lspExecute(srv *lsp.Server, ca lsp.CodeAction) {
	e := &lm.st().edit
	name := srv.Name()
	if e.cmdBy == nil {
		e.cmdBy = map[string]int{}
	}
	e.cmdBy[name]++
	ws := lm.h.Scope()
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
		if e.cmdBy[name] > 1 {
			e.cmdBy[name]--
		} else {
			delete(e.cmdBy, name)
		}
		if err != nil {
			lm.h.SayFailed(i18n.Tf("“%s”执行失败：%v", ca.Title, lspErrText(err)))
		}
	})
}
