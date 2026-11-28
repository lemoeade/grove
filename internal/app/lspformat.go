package app

import (
	"context"
	"errors"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
)

// lspFormat 是格式化设置里填了 "lsp" 的语言（FormatLSP）：按文件的缩进设置问语言服务器 textDocument/formatting，
// 回来时缓冲区还是那个、那一版才一步套上（和外部命令一样走 formatDoc 的 then：格式化文档、保存时格式化都一样）。
// 没有开着的服务器、没就绪、不支持、出错、超时都是 formatFailed，说原因，不退回外部命令。
func (a *App) lspFormat(d *docs.Doc, lang string, then func(res formatOutcome, msg string)) {
	sp, ok := a.lspSpecOf(d)
	if !ok {
		then(formatFailed, i18n.Tf("%s 设成用语言服务器格式化，但没有开着的语言服务器", lang))
		return
	}
	reg := a.lspReady(d)
	if reg == nil {
		then(formatFailed, i18n.Tf("%s 还没就绪，没有格式化", sp.Name))
		return
	}
	if !reg.srv.Features().Formatting {
		then(formatFailed, i18n.Tf("%s 不支持格式化", sp.Name))
		return
	}
	size, tabs := a.IndentOf(d)
	doc := a.lspDoc(d, reg)
	d.Formatting = true
	srv, up, buf := reg.srv, a.Update, d.Buf
	timeout := FormatTimeout // 包级开关在主线程上读好
	name := sp.Name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		res, err := srv.Formatting(ctx, doc, lsp.FormatOptions{TabSize: size, InsertSpaces: !tabs})
		cancel()
		up(func() {
			d.Formatting = false
			switch {
			case a.GroupOf(d) == nil:
				then(formatGone, "")
			case errors.Is(err, context.DeadlineExceeded):
				then(formatFailed, i18n.Tf("%s 格式化超时，没有格式化", name))
			case err != nil:
				then(formatFailed, i18n.Tf("%s 格式化失败：%v", name, err))
			case d.Buf != buf || buf.Version() != doc.Version || res.Holder != any(buf) || res.Version != doc.Version:
				then(formatStale, i18n.T("文件改了，没套用格式化"))
			case len(res.Edits) == 0:
				then(formatSame, i18n.T("已经是格式好的"))
			default:
				if err := checkEdits(res.Edits, buf.Len()); err != nil {
					then(formatFailed, i18n.Tf("%s 格式化失败：%v", name, err))
					return
				}
				es := make([]editor.Edit, len(res.Edits))
				for i, e := range res.Edits {
					es[i] = editor.Edit{Start: e.Start, End: e.End, Text: e.NewText}
				}
				buf.Edit(es...)
				then(formatApplied, "")
			}
		})
	}()
}
