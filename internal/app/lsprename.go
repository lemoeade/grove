package app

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

// renameAsk 是命令面板改名模式在问的那次：哪个标签、哪一版、光标、旧名字。
type renameAsk struct {
	d   *docs.Doc
	buf *text.Buffer
	gen int
	ver uint64
	off int
	old string
	srv string // 语言服务器的名字（输入框上面的标题写它）
}

// lspWriteWhy 是写操作（改名、代码操作）在 d 上不能用的原因（空 = 能用）：has 看服务器支不支持，unsup 是不支持时的话。
func (a *App) lspWriteWhy(d *docs.Doc, has func(lsp.Features) bool, unsup func(name string) string) string {
	if d == nil || d.Kind != docs.File || d.Buf == nil || !CanGoToDefinition(d) {
		return i18n.T("不是代码文件")
	}
	if !d.Editable() {
		return i18n.T("文件是只读的")
	}
	sp, ok := a.lspSpecOf(d)
	if !ok {
		if ex := a.lspExtrasOf(d); len(ex) > 0 {
			return unsup(ex[0].Name) // 只有附加的服务器（ruff）：这些只问主服务器
		}
		return i18n.T("这种文件没有开着的语言服务器")
	}
	reg := a.Ws.lsps.docs[d.Buf]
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
func (a *App) HasLSP(d *docs.Doc) bool {
	if _, ok := a.lspSpecOf(d); ok {
		return true
	}
	return len(a.lspExtrasOf(d)) > 0
}

// RenameSymbolWhy 是 d 现在不能改名符号的原因（空 = 能）：命令灰着时写在后面。
func (a *App) RenameSymbolWhy(d *docs.Doc) string {
	return a.lspWriteWhy(d, func(f lsp.Features) bool { return f.Rename },
		func(name string) string { return i18n.Tf("%s 不支持重命名", name) })
}

// RenameSymbol 是 F2：问光标处能不能改名，能就开输入框。回来时标签、内容、光标变了就作废（不提示）。
func (a *App) RenameSymbol(d *docs.Doc) {
	if why := a.RenameSymbolWhy(d); why != "" {
		a.Ws.Toast = why
		return
	}
	reg := a.lspReady(d)
	if reg == nil {
		return
	}
	doc := a.lspDoc(d, reg)
	off := d.St.Cursor()
	word, from, _ := identAt(d.Buf, off)
	srv, ws := reg.srv, wsScope(a)
	buf, dgen := d.Buf, d.Gen.Count()
	prep := srv.Features().PrepareRename
	name := reg.name
	seq := a.Ws.lsps.edit.seq.Next()
	timeout := a.W.Proc.LSPTimeout
	core.Go(ws, func(context.Context) (lsp.PrepareRename, error) {
		var pr lsp.PrepareRename
		err := lsp.ErrUnsupported
		if prep {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			pr, err = srv.PrepareRename(ctx, doc, off)
			cancel()
		}
		return pr, err
	}, func(pr lsp.PrepareRename, err error) {
		if !ws.Alive() || !a.Ws.lsps.edit.seq.Is(seq) {
			return
		}
		if !d.Gen.Is(dgen) || d.Buf != buf || buf.Version() != doc.Version || d.St.Cursor() != off {
			return // 等的时候改了、换了、光标走了：这次作废
		}
		switch {
		case errors.Is(err, lsp.ErrUnsupported):
			if word == "" {
				a.Ws.Toast = i18n.T("光标处不是一个名字")
				return
			}
		case err != nil:
			a.Ws.Toast = i18n.Tf("重命名失败：%v", lspErrText(err))
			return
		case !pr.OK:
			a.Ws.Toast = i18n.T("这里不能重命名")
			return
		case word == "" || pr.Start != from || pr.End != from+len(word):
			a.Ws.Toast = i18n.T("光标处不是一个名字")
			return
		}
		a.askRename(&renameAsk{d: d, buf: buf, gen: dgen, ver: doc.Version, off: off, old: word, srv: name})
	})
}

// lspErrText 是给用户看的请求错误：超时说超时。
func lspErrText(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return i18n.T("语言服务器没有及时回复")
	}
	return err.Error()
}

// askRename 开命令面板的改名模式，输入框里是旧名字（选中，直接打字就换掉）。
func (a *App) askRename(ask *renameAsk) {
	a.OpenPalette("")
	p := &a.Ws.Palette
	p.rename, p.Text, p.selectAll = ask, ask.old, true
}

// renameItems 是改名模式的列表：一项“重命名为 …”；新名字空的、和旧的一样时这一项灰着、写原因，回车不做什么。
func (a *App) renameItems(ask *renameAsk, text string) ([]PaletteItem, string) {
	name := strings.TrimSpace(text)
	off := ""
	switch {
	case name == "":
		off = i18n.T("新名字是空的")
	case name == ask.old:
		off = i18n.T("和原来的名字一样")
	}
	if off != "" {
		return []PaletteItem{{Kind: ItemRename, Text: i18n.Tf("重命名为 %s", name), Detail: off, Off: true}},
			i18n.Tf("给 %s 起个新名字，回车改名（改到别的文件时会先给你看预览）", ask.old)
	}
	return []PaletteItem{{Kind: ItemRename, Text: i18n.Tf("重命名为 %s", name), Detail: ask.old + " → " + name, args: name}},
		i18n.T("回车改名：只改一个开着的文件时直接改（不保存），改到别的文件先给你看预览")
}

// renameStale 是问名字的时候标签、内容变了。
func (ask *renameAsk) stale() bool {
	return !ask.d.Gen.Is(ask.gen) || ask.d.Buf != ask.buf || ask.buf.Version() != ask.ver
}

// acceptRename 是改名模式里回车：再问服务器 Rename，结果走 applyWorkspaceEdit。
func (a *App) acceptRename(ask *renameAsk, name string) {
	a.ClosePalette()
	name = strings.TrimSpace(name)
	if name == "" || name == ask.old {
		return
	}
	d := ask.d
	if ask.stale() || a.GroupOf(d) == nil {
		a.Ws.Toast = i18n.T("文件在问名字的时候改了，没有重命名")
		return
	}
	if why := a.RenameSymbolWhy(d); why != "" {
		a.Ws.Toast = why
		return
	}
	reg := a.lspReady(d)
	if reg == nil {
		return
	}
	doc := a.lspDoc(d, reg)
	srv, ws := reg.srv, wsScope(a)
	seq := a.Ws.lsps.edit.seq.Next()
	title := i18n.Tf("重命名 %s → %s", ask.old, name)
	timeout := a.W.Proc.LSPEditTimeout
	off := ask.off
	core.Go(ws, func(context.Context) (lsp.WorkspaceEdit, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		we, err := srv.Rename(ctx, doc, off, name)
		cancel()
		return we, err
	}, func(we lsp.WorkspaceEdit, err error) {
		if !ws.Alive() || !a.Ws.lsps.edit.seq.Is(seq) {
			return
		}
		if err != nil {
			a.Ws.Toast = i18n.Tf("重命名失败：%v", lspErrText(err))
			return
		}
		a.applyWorkspaceEdit(we, editOpts{title: title}) // 版本不对的（等的时候改了）在核对里拒绝
	})
}
