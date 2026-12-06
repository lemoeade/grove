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

// lspFormat 是格式化设置里填了 "lsp" 的语言（FormatLSP）：按文件的缩进设置问语言服务器 textDocument/formatting，
// 回来时缓冲区还是那个、那一版才一步套上（和外部命令一样走 formatDoc 的 then：格式化文档、保存时格式化都一样）。
// 没有开着的服务器、没就绪、不支持、出错、超时都是 formatFailed，说原因，不退回外部命令。
// 一个文件交给了几个服务器（ty + ruff）时用第一个支持格式化的（主服务器在前）；都不支持才说不支持。
func (lm LSPMod) lspFormat(d *docs.Doc, lang string, then func(res formatOutcome, msg string)) {
	var reg *lspReg
	if d != nil && d.Buf != nil {
		lm.SyncLSP(d)
		reg = lm.a.Ws.lsps.docs[d.Buf]
	}
	if reg == nil || !reg.attached() {
		then(formatFailed, i18n.Tf("%s 设成用语言服务器格式化，但没有开着的语言服务器", lang))
		return
	}
	var srv *lsp.Server
	var waiting, cant []string
	for _, s := range reg.servers() {
		switch {
		case s.State() != lsp.Ready:
			waiting = append(waiting, s.Name())
		case s.Features().Formatting:
			srv = s
		default:
			cant = append(cant, s.Name())
		}
		if srv != nil {
			break
		}
	}
	if srv == nil {
		if len(waiting) > 0 {
			then(formatFailed, i18n.Tf("%s 还没就绪，没有格式化", strings.Join(waiting, ", ")))
		} else {
			then(formatFailed, i18n.Tf("%s 不支持格式化", strings.Join(cant, ", ")))
		}
		return
	}
	size, tabs := lm.md().IndentOf(d)
	doc := lm.lspDoc(d, reg)
	FormatOf(d).Running = true
	buf := d.Buf
	timeout := lm.a.W.Proc.FormatTimeout // 包级开关在主线程上读好
	name := srv.Name()
	// 不挂会取消的 scope：apply 总要跑（清 Formatting、调 then；标签没了它自己认出来走 formatGone），和原来一样
	core.Go(keepScope(lm.a), func(parent context.Context) (lsp.Formatting, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.Formatting(ctx, doc, lsp.FormatOptions{TabSize: size, InsertSpaces: !tabs})
		cancel()
		return res, err
	}, func(res lsp.Formatting, err error) {
		FormatOf(d).Running = false
		switch {
		case lm.edTabs().GroupOf(d) == nil:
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
			es := make([]text.Edit, len(res.Edits))
			for i, e := range res.Edits {
				es[i] = text.Edit{Start: e.Start, End: e.End, Text: normalizeEditText(e.NewText, false)}
			}
			buf.Edit(es...)
			then(formatApplied, "")
		}
	})
}
