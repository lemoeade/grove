package langclient

import (
	"fmt"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是“现在为什么做不了”：重命名、代码操作、跳到实现、跳到类型定义、签名帮助只有语言服务器能答，没有退路。
// 同一个原因有两种写法：命令面板、右键菜单里跟在名字后面的短话（XxxWhy，"gopls 还没启用"），和按了键、点了命令弹的
// 那一句（sayLack：要用哪个服务器，能当场解决的配一个按钮——启用、复制安装命令、重启）。

// lspNeed 是一项只有语言服务器能做的功能。
type lspNeed struct {
	name   string                  // 界面上的名字（"重命名"），弹的那句用它开头
	unsup  string                  // 服务器不支持时的话，%s 是服务器
	writes bool                    // 要改这个文件：只读的不行
	has    func(lsp.Features) bool // 服务器支不支持
}

func needRename() lspNeed {
	return lspNeed{i18n.T("重命名"), i18n.T("%s 不支持重命名"), true, func(f lsp.Features) bool { return f.Rename }}
}

func needAction() lspNeed {
	return lspNeed{i18n.T("代码操作"), i18n.T("%s 不支持代码操作"), true, func(f lsp.Features) bool { return f.CodeActions }}
}

func needImplementation() lspNeed {
	return lspNeed{i18n.T("跳到实现"), i18n.T("%s 不支持跳到实现"), false, func(f lsp.Features) bool { return f.Implementation }}
}

func needTypeDefinition() lspNeed {
	return lspNeed{i18n.T("跳到类型定义"), i18n.T("%s 不支持跳到类型定义"), false, func(f lsp.Features) bool { return f.TypeDefinition }}
}

func needSignature() lspNeed {
	return lspNeed{i18n.T("签名帮助"), i18n.T("%s 不支持签名帮助"), false, func(f lsp.Features) bool { return f.SignatureHelp }}
}

// lspLack 是做不了的原因；零值是能做。
type lspLack struct {
	why    string    // 和服务器开没开无关的（不是代码文件、只读、不支持……），已经是给用户看的话
	server string    // 要用的服务器；why 和它都空是能做
	off    bool      // 它没启用
	state  lsp.State // 启用了的现在怎么样
	cmd    string    // 安装命令；自定义的服务器没有
	lang   string    // 没有内置服务器的语言（server 为空时；认不出语言的文件为空）
	none   bool      // 没有内置的服务器管这种文件
}

func (l lspLack) any() bool { return l != lspLack{} }

// short 是跟在命令名字后面的短话；能做为空。
func (l lspLack) short() string {
	switch {
	case !l.any():
		return ""
	case l.why != "":
		return l.why
	case l.none && l.lang == "":
		return i18n.T("这种文件没有内置的语言服务器")
	case l.none:
		return i18n.Tf("%s 没有内置的语言服务器", l.lang)
	case l.off:
		return i18n.Tf("%s 还没启用", l.server)
	}
	return stateWhy(l.server, l.state)
}

// stateWhy 是启用了的服务器 name 现在不能答的原因。
func stateWhy(name string, st lsp.State) string {
	switch st {
	case lsp.Missing:
		return i18n.Tf("没有装 %s", name)
	case lsp.Failed:
		return i18n.Tf("%s 出错了", name)
	case lsp.Disabled:
		return i18n.Tf("%s 崩溃太多次，停用了", name)
	case lsp.Stopped:
		return i18n.Tf("%s 已停止", name)
	}
	return i18n.Tf("%s 正在启动", name) // 没起过的（Idle）也是：登记上就在起了
}

// lspWants 是用户刚让它起来的服务器（按了“启用”，或者复制过安装命令以后又按了一次键），和那时要做的事：
// 起来的时候找不到程序要当场说，不能等用户再按一次键才知道。
type lspWants struct{ server, need string }

// lack 是 need 在 d 上做不了的原因。
func (lm Mod) lack(d *docs.Doc, need lspNeed) lspLack {
	if !CanGoToDefinition(d) {
		return lspLack{why: i18n.T("不是代码文件")}
	}
	if need.writes && !d.Editable() {
		return lspLack{why: i18n.T("文件是只读的")}
	}
	if why := lm.notForLSP(d); why != "" {
		return lspLack{why: why}
	}
	sp, ok := lm.lspSpecOf(d)
	if !ok {
		if sp, ok := lm.lspCouldUse(d); ok {
			return lspLack{server: sp.Name, off: true, cmd: sp.Install}
		}
		if ex := lm.lspExtrasOf(d); len(ex) > 0 { // 只有附加的服务器（ruff）管它：这些只问主服务器
			return lspLack{why: fmt.Sprintf(need.unsup, ex[0].Name)}
		}
		return lspLack{none: true, lang: d.Buf.LanguageName()}
	}
	reg := lm.st().docs[d.Buf]
	if reg == nil || reg.srv == nil {
		return lm.waitsFor(sp, lsp.Idle)
	}
	if st := reg.srv.State(); st != lsp.Ready {
		return lm.waitsFor(sp, st)
	}
	if !need.has(reg.srv.Features()) {
		return lspLack{why: fmt.Sprintf(need.unsup, sp.Name)}
	}
	return lspLack{}
}

// waitsFor 是启用了、没就绪的 sp，它现在是 st。
func (lm Mod) waitsFor(sp lsp.Spec, st lsp.State) lspLack {
	if st == lsp.Idle && lm.lspHub().missing[sp.Name] {
		st = lsp.Missing
	}
	return lspLack{server: sp.Name, state: st, cmd: sp.Install}
}

// notForLSP 是 d 本身不能交给语言服务器的原因（lspEligible 不收的）；能交为空。
func (lm Mod) notForLSP(d *docs.Doc) string {
	switch {
	case lspEligible(d) && (d.Root == "" || lm.h.RepoFor(d.Root) != nil):
		return ""
	case d.Loading:
		return i18n.T("文件还在读")
	case d.Buf.Len() > lspMaxBytes:
		return i18n.T("文件太大，没有交给语言服务器")
	case d.Lossy || d.Broken || d.Enc.Family() != textenc.UTF8:
		return i18n.T("文件不是 UTF-8 编码，没有交给语言服务器")
	}
	return i18n.T("这个文件没有交给语言服务器")
}

// lspCouldUse 是打开了就会管 d 的服务器：内置的和设置里填好的自定义的都算，按生效时的先后挑。
func (lm Mod) lspCouldUse(d *docs.Doc) (lsp.Spec, bool) {
	var specs []lsp.Spec
	for _, en := range lm.lspKnown() {
		if en.in.Err == "" {
			specs = append(specs, en.sp)
		}
	}
	return lspResolve(specs, d.Abs, problems.LangName(d))
}

// refuse 是按了键、点了命令：need 在 d 上做不了时说一句为什么，返回说了没有。
func (lm Mod) refuse(d *docs.Doc, need lspNeed) bool {
	l := lm.lack(d, need)
	if l.any() {
		lm.sayLack(need.name, l)
	}
	return l.any()
}

// sayLack 说 need 为什么做不了，能当场解决的配一个按钮。
func (lm Mod) sayLack(need string, l lspLack) {
	restart := func() { lm.LSPRestart(l.server) }
	switch {
	case l.why != "":
		lm.h.SayNot(l.why)
	case l.none && l.lang == "":
		lm.h.SayNot(i18n.T("这种文件没有内置的语言服务器，可以在设置里加一个"))
	case l.none:
		lm.h.SayNot(i18n.Tf("%s 没有内置的语言服务器，可以在设置里加一个", l.lang))
	case l.off:
		lm.h.SayNot(i18n.Tf("%s要用 %s，它还没启用", need, l.server))
		lm.h.Offer(i18n.T("启用"), func() {
			if !lm.LSPOn(l.server) { // 提示留着的几秒里已经在别处开了
				lm.st().wants = lspWants{l.server, need}
				lm.LSPToggle(l.server)
			}
		})
	case l.state == lsp.Missing && lm.st().copied == l.server: // 复制了安装命令再来的：当它装好了，重新找一次
		lm.st().copied, lm.st().wants = "", lspWants{l.server, need}
		restart()
	case l.state == lsp.Missing:
		lm.sayMissing(need, l.server, l.cmd)
	case l.state == lsp.Failed:
		lm.h.SayNot(i18n.Tf("%s要用 %s，它出错了", need, l.server))
		lm.h.Offer(i18n.T("重启"), restart)
	case l.state == lsp.Disabled:
		lm.h.SayNot(i18n.Tf("%s要用 %s，它崩溃太多次，停用了", need, l.server))
		lm.h.Offer(i18n.T("重启"), restart)
	case l.state == lsp.Stopped:
		lm.h.SayNot(i18n.Tf("%s要用 %s，它已经停了", need, l.server))
		lm.h.Offer(i18n.T("重启"), restart)
	default:
		lm.h.SayNot(i18n.Tf("%s 正在启动，好了再按一次", l.server))
	}
}

// sayMissing 说 need 要用的 server 没有装，按钮复制安装命令 cmd（自定义的服务器没有）。
func (lm Mod) sayMissing(need, server, cmd string) {
	lm.h.SayNot(i18n.Tf("%s要用 %s，这台电脑上没有装", need, server))
	if cmd != "" {
		lm.h.Offer(i18n.T("复制安装命令"), func() {
			lm.h.Copy(cmd)
			lm.st().copied = server
			lm.h.Say(i18n.T("已复制安装命令"))
		})
	}
}

// wantedChanged 是服务器 name 的状态变了：正等着它起来的，找不到程序时当场说。
func (lm Mod) wantedChanged(name string, st lsp.State) {
	w := lm.st().wants
	if w.server != name || st == lsp.Idle || st == lsp.Starting {
		return
	}
	lm.st().wants = lspWants{}
	if st == lsp.Missing {
		sp, _ := lm.lspSpec(name)
		lm.sayMissing(w.need, name, sp.Install)
	}
}

// ImplementationWhy、TypeDefinitionWhy、SignatureWhy、RenameSymbolWhy、CodeActionWhy 是这几样在 d 上不能用的原因
// （空 = 能用）：命令灰着时写在后面。
func (lm Mod) ImplementationWhy(d *docs.Doc) string { return lm.lack(d, needImplementation()).short() }
func (lm Mod) TypeDefinitionWhy(d *docs.Doc) string { return lm.lack(d, needTypeDefinition()).short() }
func (lm Mod) SignatureWhy(d *docs.Doc) string      { return lm.lack(d, needSignature()).short() }
func (lm Mod) RenameSymbolWhy(d *docs.Doc) string   { return lm.lack(d, needRename()).short() }
func (lm Mod) CodeActionWhy(d *docs.Doc) string     { return lm.actionLack(d).short() }

// actionLack 是代码操作的 lack：主服务器、附加的服务器有一个能问就能。
func (lm Mod) actionLack(d *docs.Doc) lspLack {
	need := needAction()
	l := lm.lack(d, need)
	if !l.any() || !CanGoToDefinition(d) || !d.Editable() || len(lm.lspExtrasOf(d)) == 0 {
		return l
	}
	lm.SyncLSP(d)
	if len(lm.lspActionServers(d)) > 0 {
		return lspLack{}
	}
	if _, ok := lm.lspSpecOf(d); ok {
		return l // 主服务器的原因（正在启动、不支持……）
	}
	reg := lm.st().docs[d.Buf]
	if reg == nil || len(reg.extras) == 0 {
		return l
	}
	e := reg.extras[0]
	if st := e.srv.State(); st != lsp.Ready {
		return lm.waitsFor(e.spec, st)
	}
	return lspLack{why: fmt.Sprintf(need.unsup, e.spec.Name)}
}
