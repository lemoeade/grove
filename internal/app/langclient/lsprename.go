package langclient

import (
	"context"
	"errors"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是语言服务器的改名符号（editor.rename，F2）：先 prepareRename（服务器不支持时按光标处的标识符），
// 要改的那段必须正好是光标处的名字（gopls 在关键字上会给 "func()" 这种占位）才开输入框（命令面板的改名模式，
// 预先填旧名字）；回车后 Rename，结果走 applyWorkspaceEdit（lspedit.go）。

// RenameAsk 是命令面板改名模式在问的那次：哪个标签、哪一版、光标、旧名字。
type RenameAsk struct {
	d   *docs.Doc
	buf *text.Buffer
	gen int
	ver uint64
	off int
	old string
	srv string // 语言服务器的名字（输入框上面的标题写它）
}

// lspWriteWhy 是写操作（改名、代码操作）在 d 上不能用的原因（空 = 能用），别的同 lspWhy。
func (lm Mod) lspWriteWhy(d *docs.Doc, has func(lsp.Features) bool, unsup func(name string) string) string {
	if CanGoToDefinition(d) && !d.Editable() {
		return i18n.T("文件是只读的")
	}
	return lm.lspWhy(d, has, unsup)
}

// lspWhy 是主语言服务器的一项功能在 d 上不能用的原因（空 = 能用）：has 看服务器支不支持，unsup 是不支持时的话。
func (lm Mod) lspWhy(d *docs.Doc, has func(lsp.Features) bool, unsup func(name string) string) string {
	if !CanGoToDefinition(d) {
		return i18n.T("不是代码文件")
	}
	sp, ok := lm.lspSpecOf(d)
	if !ok {
		if ex := lm.lspExtrasOf(d); len(ex) > 0 {
			return unsup(ex[0].Name) // 只有附加的服务器（ruff）：这些只问主服务器
		}
		return i18n.T("这种文件没有开着的语言服务器")
	}
	reg := lm.st().docs[d.Buf]
	if reg == nil || reg.srv == nil || reg.srv.State() != lsp.Ready {
		return i18n.Tf("%s 还没就绪", sp.Name)
	}
	if !has(reg.srv.Features()) {
		return unsup(sp.Name)
	}
	return ""
}

// HasLSP 是 d 这种文件开着语言服务器（设置里打开了、能交给它；主服务器或附加的都算）：编辑器右键菜单按它列不列
// 重命名符号、代码操作，语言服务器都关着时菜单和以前一样。
func (lm Mod) HasLSP(d *docs.Doc) bool {
	if _, ok := lm.lspSpecOf(d); ok {
		return true
	}
	return len(lm.lspExtrasOf(d)) > 0
}

// RenameSymbolWhy 是 d 现在不能改名符号的原因（空 = 能）：命令灰着时写在后面。
func (lm Mod) RenameSymbolWhy(d *docs.Doc) string {
	return lm.lspWriteWhy(d, func(f lsp.Features) bool { return f.Rename },
		func(name string) string { return i18n.Tf("%s 不支持重命名", name) })
}

// RenameSymbol 是 F2：问光标处能不能改名，能就开输入框。回来时标签、内容、光标变了就作废（不提示）。
func (lm Mod) RenameSymbol(d *docs.Doc) {
	if why := lm.RenameSymbolWhy(d); why != "" {
		lm.h.SayNot(why)
		return
	}
	reg := lm.lspReady(d)
	if reg == nil {
		return
	}
	doc := lm.lspDoc(d, reg)
	off := d.Caret()
	word, from, _ := identAt(d.Buf, off)
	srv, ws := reg.srv, lm.h.Scope()
	buf, dgen := d.Buf, d.Gen.Count()
	prep := srv.Features().PrepareRename
	name := reg.spec.Name
	seq := lm.st().edit.seq.Next()
	timeout := lm.h.Env().LSPTimeout
	core.Go(ws, func(parent context.Context) (lsp.PrepareRename, error) {
		var pr lsp.PrepareRename
		err := lsp.ErrUnsupported
		if prep {
			ctx, cancel := context.WithTimeout(parent, timeout)
			pr, err = srv.PrepareRename(ctx, doc, off)
			cancel()
		}
		return pr, err
	}, func(pr lsp.PrepareRename, err error) {
		if !ws.Alive() || !lm.st().edit.seq.Is(seq) {
			return
		}
		if !d.Gen.Is(dgen) || d.Buf != buf || buf.Version() != doc.Version || d.Caret() != off {
			return // 等的时候改了、换了、光标走了：这次作废
		}
		switch {
		case errors.Is(err, lsp.ErrUnsupported):
			if word == "" {
				lm.h.SayNot(i18n.T("光标处不是一个名字"))
				return
			}
		case err != nil:
			lm.h.SayFailed(i18n.Tf("重命名失败：%v", lspErrText(err)))
			return
		case !pr.OK:
			lm.h.SayNot(i18n.T("这里不能重命名"))
			return
		case word == "" || pr.Start != from || pr.End != from+len(word):
			lm.h.SayNot(i18n.T("光标处不是一个名字"))
			return
		}
		lm.askRename(&RenameAsk{d: d, buf: buf, gen: dgen, ver: doc.Version, off: off, old: word, srv: name})
	})
}

// lspErrText 是给用户看的请求错误：lsp 包自己的错误是中文原文、带着 "lsp: " 前缀，按种类换成过了 i18n 的话；
// 服务器回的错误只留它说的那句（编号对用户没用）。
func lspErrText(err error) string {
	var re *lsp.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return i18n.T("语言服务器没有及时回复")
	case errors.Is(err, lsp.ErrNotReady), errors.Is(err, lsp.ErrClosed):
		return i18n.T("语言服务器停了或在重启")
	case errors.Is(err, lsp.ErrEditVersion):
		return i18n.T("文件在等语言服务器的时候改了")
	case errors.As(err, &re) && re.Message != "":
		return re.Message
	}
	return strings.TrimPrefix(err.Error(), "lsp: ")
}

// askRename 开命令面板的改名模式，输入框里是旧名字（选中，直接打字就换掉）。
func (lm Mod) askRename(ask *RenameAsk) {
	lm.h.AskRename(ask, ask.old, ask.srv)
}

// RenameItems 是改名模式的列表：一项“重命名为 …”；新名字空的、和旧的一样时这一项灰着、写原因，回车不做什么。
func (lm Mod) RenameItems(ask *RenameAsk, text string) ([]Item, string) {
	name := strings.TrimSpace(text)
	off := ""
	switch {
	case name == "":
		off = i18n.T("新名字是空的")
	case name == ask.old:
		off = i18n.T("和原来的名字一样")
	}
	if off != "" {
		return []Item{{Kind: ItemRename, Text: i18n.Tf("重命名为 %s", name), Detail: off, Off: true}},
			i18n.Tf("给 %s 起个新名字，回车改名（改到别的文件时会先给你看预览）", ask.old)
	}
	return []Item{{Kind: ItemRename, Text: i18n.Tf("重命名为 %s", name), Detail: ask.old + " → " + name, Arg: name}},
		i18n.T("回车改名：只改一个开着的文件时直接改（不保存），改到别的文件先给你看预览")
}

// stale 是问名字的时候标签、内容变了。
func (ask *RenameAsk) stale() bool {
	return !ask.d.Gen.Is(ask.gen) || ask.d.Buf != ask.buf || ask.buf.Version() != ask.ver
}

// AcceptRename 是改名模式里回车：再问服务器 Rename，结果走 applyWorkspaceEdit。
func (lm Mod) AcceptRename(ask *RenameAsk, name string) {
	lm.h.ClosePalette()
	name = strings.TrimSpace(name)
	if name == "" || name == ask.old {
		return
	}
	d := ask.d
	if ask.stale() || !lm.h.HasTab(d) {
		lm.h.SayNot(i18n.T("文件在问名字的时候改了，没有重命名"))
		return
	}
	if why := lm.RenameSymbolWhy(d); why != "" {
		lm.h.SayNot(why)
		return
	}
	reg := lm.lspReady(d)
	if reg == nil {
		return
	}
	doc := lm.lspDoc(d, reg)
	srv, ws := reg.srv, lm.h.Scope()
	seq := lm.st().edit.seq.Next()
	title := i18n.Tf("重命名 %s → %s", ask.old, name)
	timeout := lm.h.Env().LSPEditTimeout
	off := ask.off
	core.Go(ws, func(parent context.Context) (lsp.WorkspaceEdit, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		we, err := srv.Rename(ctx, doc, off, name)
		cancel()
		return we, err
	}, func(we lsp.WorkspaceEdit, err error) {
		if !ws.Alive() || !lm.st().edit.seq.Is(seq) {
			return
		}
		if !d.Gen.Is(ask.gen) || d.Buf != ask.buf || ask.buf.Version() != doc.Version {
			// 回车之后等服务器时又改了文件：说一声（以前什么都不说，像是改名没反应）；代码操作的同样情况也提示
			lm.h.SayNot(i18n.T("等服务器的时候文件改了，没有重命名"))
			return
		}
		if err != nil {
			lm.h.SayFailed(i18n.Tf("重命名失败：%v", lspErrText(err)))
			return
		}
		lm.applyWorkspaceEdit(we, editOpts{title: title}) // 版本不对的（等的时候改了）在核对里拒绝
	})
}
