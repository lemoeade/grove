package app

import (
	"context"
	"slices"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是签名帮助（第 2 期）：光标在函数调用的括号里时，在 "(" 上方提示这个函数的签名，标出正在填的参数。
//   - ⇧⌘Space（editor.signatureHelp）手动开；打了服务器的触发字符（gopls 的 "(" ","）自动开。
//   - 开着时接着打字、光标在调用里挪，重新问（Retrigger），跟上正在填的参数。
//   - 按 Esc、光标出了这个调用（callOpen 换了）、打字以外的改动（撤销、粘贴、别处改了）关掉。
//   - ged 上是 d.EdTip（Keyboard：指针离开编辑器不关）；mygo 的编辑器是 State.ShowHover（它在打字、点击、Esc 时自己关，
//     下一次结果回来再开，见 docs/architecture/lsp.md 的降级）。
// 没开语言服务器、没就绪、它不支持时命令灰着（SignatureWhy），自动的也不触发。

// SignatureView 是界面画签名帮助下半截的（ui 在 init 里设；nil 时只有签名那一行）。
var SignatureView func(a *App, d *docs.Doc) func(c *wui.Context)

const sigScanMax = 8 << 10 // 往回找调用的 "(" 最多看这么多字节

// lspSig 是签名帮助的状态。
type lspSig struct {
	d        *docs.Doc
	buf      *text.Buffer
	seq      core.Latest
	cancel   context.CancelFunc
	active   bool // 开着（或在等第一次结果）
	explicit bool // 是命令开的（没有结果时提示一声）
	open     int  // 调用的 "(" 在哪
	has      bool // 有结果
	res      lsp.SignatureHelp
	srv      string
	tip      *docs.Tip // ged 上显示着的那个提示（被别的换掉就是关了）
}

// lspCloseSig 关掉签名帮助（在等的请求作废）。
func (a *App) lspCloseSig() {
	s := &a.Ws.lsps.sig
	if s.cancel != nil {
		s.cancel()
	}
	if s.d != nil && s.tip != nil && s.d.EdTip == s.tip {
		s.d.EdTip = nil
	}
	*s = lspSig{seq: s.seq} // 请求号接着用：还在路上的那次回来认出自己作废了
	s.seq.Cancel()
}

// CloseSignature 是用户关了签名帮助（Esc）。返回 true 是本来开着。
func (a *App) CloseSignature(d *docs.Doc) bool {
	s := &a.Ws.lsps.sig
	if !s.active || s.d != d {
		return false
	}
	a.lspCloseSig()
	return true
}

// callOpen 是 cur 所在的函数调用的 "(" 的偏移：往回找没配上的 "("，碰到同一层的 { } ; 停（出了语句）；没有为 -1。
// 不认字符串、注释（字符串里的括号会认错，最多多问一次服务器，它说没有就关）。
func callOpen(b *text.Buffer, cur int) int {
	lo := max(0, cur-sigScanMax)
	s := b.Slice(lo, cur)
	depth := 0
	for i := len(s) - 1; i >= 0; i-- {
		switch s[i] {
		case ')', ']':
			depth++
		case '[':
			if depth > 0 {
				depth--
			}
		case '(':
			if depth == 0 {
				return lo + i
			}
			depth--
		case '{', '}', ';':
			if depth == 0 {
				return -1
			}
		}
	}
	return -1
}

// SignatureWhy 是 d 现在不能问签名帮助的原因（空 = 能问）：命令灰着时写在后面。
func (a *App) SignatureWhy(d *docs.Doc) string {
	if d == nil || d.Kind != docs.File || d.Buf == nil || !CanGoToDefinition(d) {
		return i18n.T("不是代码文件")
	}
	sp, ok := a.lspSpecOf(d)
	if !ok {
		return i18n.T("这种文件没有开着的语言服务器")
	}
	reg := a.Ws.lsps.docs[d.Buf]
	if reg == nil || reg.srv == nil || reg.srv.State() != lsp.Ready {
		return i18n.Tf("%s 还没就绪", sp.Name)
	}
	if !reg.srv.Features().SignatureHelp {
		return i18n.Tf("%s 不支持签名帮助", sp.Name)
	}
	return ""
}

// SignatureHelp 是 ⇧⌘Space：问 d 光标处的签名帮助。
func (a *App) SignatureHelp(d *docs.Doc) {
	if why := a.SignatureWhy(d); why != "" {
		a.Ws.Toast = why
		return
	}
	reg := a.lspReady(d)
	if reg == nil {
		return
	}
	cur := d.St.Cursor()
	open := callOpen(d.Buf, cur)
	a.lspCloseSig()
	s := &a.Ws.lsps.sig
	s.d, s.buf, s.active, s.explicit, s.open = d, d.Buf, true, true, open
	a.lspAskSig(d, reg, lsp.SignatureTrigger{})
}

// lspAskSig 发一次签名帮助请求（光标处）。回来时标签、内容、光标有一样变了就丢掉（变了的话 lspSigTick 已经重新问了）。
func (a *App) lspAskSig(d *docs.Doc, reg *lspReg, tr lsp.SignatureTrigger) {
	s := &a.Ws.lsps.sig
	if s.cancel != nil {
		s.cancel()
	}
	seq := s.seq.Next()
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	doc := a.lspDoc(d, reg)
	srv, ws := reg.srv, wsScope(a)
	buf, dgen, cur := d.Buf, d.Gen.Count(), d.St.Cursor()
	timeout := a.W.Proc.LSPSignatureTimeout
	core.Go(ws, func(context.Context) (lsp.SignatureHelp, error) {
		tctx, tcancel := context.WithTimeout(ctx, timeout)
		res, err := srv.SignatureHelp(tctx, doc, cur, tr)
		tcancel()
		return res, err
	}, func(res lsp.SignatureHelp, err error) {
		if !ws.Alive() || !s.seq.Is(seq) {
			return
		}
		s.cancel = nil
		cancel()
		if d.Buf != buf || !d.Gen.Is(dgen) || buf.Version() != doc.Version || d.St.Cursor() != cur {
			return
		}
		if err != nil || len(res.Signatures) == 0 {
			if s.explicit && !s.has && err == nil {
				a.Ws.Toast = i18n.T("这里没有签名信息")
			}
			a.lspCloseSig()
			return
		}
		s.res, s.has, s.srv = res, true, srv.Name()
		a.lspShowSig(d)
	})
}

// lspShowSig 显示（或换掉）签名帮助的提示。
func (a *App) lspShowSig(d *docs.Doc) {
	s := &a.Ws.lsps.sig
	info, ok := a.SignatureInfo(d)
	if !ok {
		return
	}
	at := s.open
	if at < 0 || at >= d.Buf.Len() {
		at = d.St.Cursor()
	}
	var build func(c *wui.Context)
	if SignatureView != nil {
		build = SignatureView(a, d)
	}
	code := info.Label
	if d.UsingEd() {
		s.tip = &docs.Tip{Start: at, End: at, Code: code, Build: build, Keyboard: true}
		d.EdTip = s.tip
		return
	}
	d.St.ShowHover(at, at, code, build)
}

// SignatureInfo 是 d 上显示着的签名帮助（界面画它用）：Label 是签名，[ParamStart, ParamEnd) 是正在填的参数在 Label 里的
// 字节范围（没有为 -1），Active / Count 是第几个签名、一共几个（重载）。
type SignatureInfo struct {
	Label                string
	ParamStart, ParamEnd int
	Param                string // 正在填的参数（ParamStart 到 ParamEnd）
	Active, Count        int
	Doc                  string // 签名的文档（纯文字）
	ParamDoc             string // 正在填的参数的文档
	Server               string
}

// SignatureInfo 是 d 上的签名帮助；没开着、还没结果 ok 为 false。
func (a *App) SignatureInfo(d *docs.Doc) (SignatureInfo, bool) {
	s := &a.Ws.lsps.sig
	if !s.active || !s.has || s.d != d || len(s.res.Signatures) == 0 {
		return SignatureInfo{}, false
	}
	act := min(max(s.res.Active, 0), len(s.res.Signatures)-1)
	sg := s.res.Signatures[act]
	in := SignatureInfo{Label: sg.Label, ParamStart: -1, ParamEnd: -1, Active: act, Count: len(s.res.Signatures),
		Doc: complDoc(sg.Documentation), Server: s.srv}
	p := sg.ActiveParam
	if p < 0 {
		p = s.res.ActiveParam
	}
	if p >= 0 && p < len(sg.Params) {
		pr := sg.Params[p]
		if pr.Start >= 0 && pr.End <= len(sg.Label) && pr.Start < pr.End {
			in.ParamStart, in.ParamEnd, in.Param = pr.Start, pr.End, sg.Label[pr.Start:pr.End]
		} else if pr.Label != "" {
			if i := strings.Index(sg.Label, pr.Label); i >= 0 {
				in.ParamStart, in.ParamEnd = i, i+len(pr.Label)
			}
			in.Param = pr.Label
		}
		in.ParamDoc = complDoc(pr.Documentation)
	}
	return in, true
}

// lspSigTick 是 LSPTick 里签名帮助的那份。
func (a *App) lspSigTick(d *docs.Doc, changed, typing bool, typed string, prev lspTick) {
	s := &a.Ws.lsps.sig
	cur := d.St.Cursor()
	if s.active && s.d == d {
		switch {
		case s.buf != d.Buf:
			a.lspCloseSig()
		case changed && !typing:
			a.lspCloseSig() // 撤销、粘贴、别处改了
		case s.tip != nil && d.UsingEd() && d.EdTip != s.tip:
			a.lspCloseSig() // 被悬停换掉了、Esc 关了
		case changed || cur != prev.cur:
			open := callOpen(d.Buf, cur)
			if open < 0 || open != s.open && !a.sigTrigger(d, typed) {
				a.lspCloseSig() // 出了这个调用
				break
			}
			if reg := a.lspReady(d); reg != nil {
				ch := ""
				if a.sigTrigger(d, typed) || a.sigRetrigger(d, typed) {
					ch = typed
				}
				s.open = open
				a.lspAskSig(d, reg, lsp.SignatureTrigger{Character: ch, Retrigger: s.has})
			} else {
				a.lspCloseSig()
			}
		}
		if s.active {
			return
		}
	}
	if !typing || typed == "" || !a.sigTrigger(d, typed) {
		return
	}
	reg := a.lspReady(d)
	if reg == nil || !reg.srv.Features().SignatureHelp {
		return
	}
	if s.active {
		a.lspCloseSig() // 别的标签上开着的
	}
	s.d, s.buf, s.active, s.open = d, d.Buf, true, callOpen(d.Buf, cur)
	a.lspAskSig(d, reg, lsp.SignatureTrigger{Character: typed})
}

// sigTrigger 是刚打的 typed 是 d 的服务器的签名帮助触发字符。
func (a *App) sigTrigger(d *docs.Doc, typed string) bool {
	f, ok := a.lspFeatures(d)
	return ok && typed != "" && f.SignatureHelp && slices.Contains(f.SignatureTriggers, typed)
}

// sigRetrigger 是 typed 是重新触发字符（开着时才算）。
func (a *App) sigRetrigger(d *docs.Doc, typed string) bool {
	f, ok := a.lspFeatures(d)
	return ok && typed != "" && slices.Contains(f.SignatureRetriggers, typed)
}

// lspFeatures 是 d 登记的服务器的能力（不登记、不新建）；没有服务器 ok 为 false。
func (a *App) lspFeatures(d *docs.Doc) (lsp.Features, bool) {
	if d == nil || d.Buf == nil {
		return lsp.Features{}, false
	}
	reg := a.Ws.lsps.docs[d.Buf]
	if reg == nil || reg.srv == nil {
		return lsp.Features{}, false
	}
	f := reg.srv.Features()
	return f, f.Ready
}
