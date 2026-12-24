package langclient

import (
	"context"
	"errors"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
)

// 这个文件是语言服务器的改名符号（editor.rename，F2）：先 prepareRename（服务器不支持时按光标处的标识符），
// 要改的那段必须正好是光标处的名字（gopls 在关键字上会给 "func()" 这种占位）才在名字下面开改名框（editbox.go，
// 里面是旧名字，选着）；回车后 Rename：等的时候框留着，服务器不肯就把原因写在框下面，肯了走 applyWorkspaceEdit（lspedit.go）。

// HasLSP 是 d 这种文件开着语言服务器（设置里打开了、能交给它；主服务器或附加的都算）：编辑器右键菜单按它列不列
// 重命名符号、代码操作，语言服务器都关着时菜单和以前一样。
func (lm Mod) HasLSP(d *docs.Doc) bool {
	if _, ok := lm.lspSpecOf(d); ok {
		return true
	}
	return len(lm.lspExtrasOf(d)) > 0
}

// RenameSymbol 是 F2：问光标处能不能改名，能就开输入框。回来时标签、内容、光标变了就作废（不提示）。
func (lm Mod) RenameSymbol(d *docs.Doc) {
	if b := lm.EditBoxOf(d); b != nil && b.Rename != nil {
		return // 正在问名字：再按 F2 别把打了一半的换掉
	}
	if lm.refuse(d, needRename()) {
		return
	}
	reg := lm.lspReady(d)
	if reg == nil {
		return
	}
	doc := lm.lspDoc(d, reg)
	off := d.Caret()
	word, from, _ := identAt(d.Buf, off)
	srv, asked := reg.srv, d.Stamp()
	prep := srv.Features().PrepareRename
	name := reg.spec.Name
	if word == "" {
		from = off
	}
	box := lm.waitBox(d, from, i18n.Tf("正在问 %s 这里能不能改名…", name))
	ask(lm, &lm.st().edit.seq, lm.h.Env().LSPTimeout, func(ctx context.Context) (lsp.PrepareRename, error) {
		if !prep {
			return lsp.PrepareRename{}, lsp.ErrUnsupported
		}
		return srv.PrepareRename(ctx, doc, off)
	}, func(pr lsp.PrepareRename, err error) {
		lm.CloseEditBox()
		if !asked.Same() || d.Caret() != off {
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
		box.Rename = &RenameAsk{at: asked, off: off, old: word, srv: name, text: word}
		lm.st().edit.box = box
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

// AcceptRename 是改名框里回车：名字行就再问服务器 Rename，结果走 applyWorkspaceEdit；没改过的收掉框。
func (lm Mod) AcceptRename(ra *RenameAsk) {
	if ra.busy || ra.why() != "" {
		return // 为什么不行已经写在框下面了
	}
	name, d := strings.TrimSpace(ra.text), ra.at.Doc()
	if name == ra.old {
		lm.CloseEditBox()
		return
	}
	if !ra.at.Same() || !lm.h.HasTab(d) {
		lm.CloseEditBox()
		lm.h.SayNot(i18n.T("文件在问名字的时候改了，没有重命名"))
		return
	}
	if lm.refuse(d, needRename()) {
		lm.CloseEditBox()
		return
	}
	reg := lm.lspReady(d)
	if reg == nil {
		lm.CloseEditBox()
		return
	}
	ra.busy, ra.sent, ra.err = true, ra.text, ""
	doc := lm.lspDoc(d, reg)
	srv, title := reg.srv, i18n.Tf("重命名 %s → %s", ra.old, name)
	ask(lm, &lm.st().edit.seq, lm.h.Env().LSPEditTimeout, func(ctx context.Context) (lsp.WorkspaceEdit, error) {
		return srv.Rename(ctx, doc, ra.off, name)
	}, func(we lsp.WorkspaceEdit, err error) {
		ra.busy = false
		if err != nil && ra.at.Same() {
			ra.err = lspErrText(err) // 框和名字都留着，改一改再回车
			return
		}
		lm.CloseEditBox()
		if !ra.at.Same() {
			// 回车之后等服务器时又改了文件：说一声（以前什么都不说，像是改名没反应）；代码操作的同样情况也提示
			lm.h.SayNot(i18n.T("等服务器的时候文件改了，没有重命名"))
			return
		}
		lm.applyWorkspaceEdit(we, editOpts{title: title}) // 版本不对的（等的时候改了）在核对里拒绝
	})
}
