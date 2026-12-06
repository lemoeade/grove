package app

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件把语言服务器（internal/lsp）接进来：设置里开了的语言（Settings.LangServers，默认都关），跳到定义、悬停、
// 问题先问语言服务器，没开、没装、没就绪、出错、超时都退回按名字找的老路（definition.go、hover.go、problems 包）。
//
// 整个进程一个 lsp.Manager（Windows 持有，没有注册表时每个 App 自己一个），窗口是它的 owner：
//   - 文档同步：SyncLSP 每帧跟着 SyncProblems 跑，只看指针和版本；看得见的标签、语言开着才 Ensure / Open，
//     改了发整份文本（Manager 防抖），存盘发 didSave（refreshSaved），标签关了、缓冲区换了 Close。按 *text.Buffer 登记。
//     不登记的：编码会丢字的（Lossy、Broken）、不是 UTF-8 的、大文件、十六进制、本地历史那一份、超过 lspMaxBytes、没有路径的。
//   - 跳到定义：服务器就绪时先问它（LSPTimeout），回来时工作区、标签、内容、光标都没变才用；一处直接开，几处开面板，
//     出错、空、超时走按名字找。仓库外的位置（标准库、模块缓存）硬性只读打开（docs.Doc.Locked）。
//   - 悬停：LSPHover 有缓存直接给，没有就发请求，回来时还是那个标签那一版那个词才交给界面（ged 的提示原地换掉）。
//   - 问题：服务器报的诊断按 lintSet{仓库, "lsp:"+服务器名} 存，和检查命令的混在一个面板里（同一行同一句的去重）。
//     服务器停了、重启、崩了时清掉。
//
// 后台回调（Manager 的 Sub、请求的 goroutine）只经登记时捕获的 a.Update 回主线程，回来先认发出时的 wsScope 还活着（换工作区时旧 Workspace 的 ctx 取消）。

const (
	lspMaxBytes   = 2 << 20 // 超过的文件不交给语言服务器（编辑器里的和要读的目标文件都是）
	lspHoverCache = 16      // 悬停缓存几条
	lspHoverMax   = 4 << 10 // 悬停内容最多这么多字节
	lspMaxTargets = 50      // 跳到定义最多列这么多处
)

// lspHub 是一个 Manager 和跟着它的东西（所有窗口共用，都在主线程上碰）。
type lspHub struct {
	m       *lsp.Manager
	applied map[string]workspace.LangServer // 已经套到 Manager 上的设置（开关、命令）：哪个窗口先看到变了谁套，别的窗口再看是一样的
	p       *Process                        // 建它的那个窗口的接缝（内置服务器表）
	specs   []lsp.Spec                      // 按 applied 算的生效集合（lspSpecSet），已经 SetSpecs 给了 Manager
	idle    int                             // 已经套上的空闲分钟数
	shell   string                          // 已经套上的设置里的 Shell（取登录环境用）
	missing map[string]bool                 // 上次起的时候找不到的服务器（状态显示"找不到"）：重启、改了它的设置、起来了就清
	noted   map[string]bool                 // 这次运行里在输出栏记过找不到的服务器（每种只记一次，重启、再打开也不再记）
	stopped bool                            // 退出前 StopAll 过了

	info    []LSPServerInfo // LSPServers 的缓存：状态变了（dirty）或过了一秒重算
	infoAt  time.Time
	infoSet int
	dirty   bool
}

// newLSPHub 建 Manager：选项是 p.LSPOptions（测试的假服务器）或真的；stateDir 不为空时进程记录写在 <stateDir>/lsp
// （孤儿清理，见 lspOrphans），并且第一个服务器起来之前先清掉上次留下的孤儿（每个进程只清一次）。
func newLSPHub(p *Process, s workspace.Settings, stateDir string) *lspHub {
	o := lsp.Options{Shell: s.Shell}
	if p.LSPOptions != nil {
		o = p.LSPOptions()
	}
	if o.Idle == 0 && s.LSPIdle > 0 {
		o.Idle = time.Duration(s.LSPIdle) * time.Minute
	}
	if o.PidDir == "" && stateDir != "" {
		o.PidDir = filepath.Join(stateDir, "lsp")
	}
	o.Spawner = lspOrphans(p, o.PidDir, o.Spawner)
	h := &lspHub{p: p, m: lsp.NewManager(o), applied: maps.Clone(s.LangServers), idle: s.LSPIdle, shell: s.Shell, missing: map[string]bool{}, noted: map[string]bool{}, dirty: true}
	h.specs = p.lspSpecSet(s.LangServers)
	h.m.SetSpecs(h.specs)
	return h
}

// lspSpecSet 是设置 m 里生效的语言服务器：开着的内置服务器（按内置表的顺序，命令换成设置里填的），加上开着的、
// 填得对的自定义服务器（按名字排）。挑服务器（lspSpecOf、状态栏、工作区符号、重启 / 停止……）都只看这个集合；
// Manager 也拿着它（SetSpecs），集合外的 Spec 起不来。自定义服务器只从用户自己的设置来（见 workspace.LangServer）。
func (p *Process) lspSpecSet(m map[string]workspace.LangServer) []lsp.Spec {
	var out []lsp.Spec
	for _, sp := range p.LSPSpecs() {
		e := m[sp.Name]
		if !e.On {
			continue
		}
		if c := strings.Fields(e.Cmd); len(c) > 0 {
			sp.Cmd = c
		}
		out = append(out, sp)
	}
	var cs []langserver.Custom
	for _, name := range slices.Sorted(maps.Keys(m)) {
		if e := m[name]; e.On && workspace.IsCustomServer(name, e) {
			cs = append(cs, e.Custom(name))
		}
	}
	customs, _ := lsp.CustomSpecs(cs)
	out = append(out, customs...)
	// ty 是 .py 的主服务器时 ruff 不报语法错误：两个都报，范围和信息一字不差（ty 0.0.112 + ruff 0.17.6 实测）
	if by, ok := lsp.Resolve(out, "x.py"); ok && by.Name == langserver.TyServer && !by.Custom {
		for i, sp := range out {
			if sp.Name == langserver.Ruff && sp.Extra {
				out[i] = lsp.RuffNoSyntaxErrors(sp)
			}
		}
	}
	return out
}

// lspSettingsEqual 说明两份语言服务器设置一样。
func lspSettingsEqual(a, b map[string]workspace.LangServer) bool {
	return maps.EqualFunc(a, b, workspace.LangServer.Equal)
}

// lspHasSpec 说明 specs 里有和 sp 一模一样的（Manager 也这么比）。
func lspHasSpec(specs []lsp.Spec, sp lsp.Spec) bool {
	return slices.ContainsFunc(specs, func(x lsp.Spec) bool { return reflect.DeepEqual(x, sp) })
}

// apply 把设置套到 Manager 上（和上次套的比，没变什么都不做）：生效的集合变了就 SetSpecs——关掉的、去掉的、
// 改了命令或扩展名的服务器停掉；新开的那几个 Restart 一下（重新取登录环境：刚装好的找得到）。再套空闲时长。
func (h *lspHub) apply(s *workspace.Settings) {
	specs := h.p.lspSpecSet(s.LangServers)
	if !reflect.DeepEqual(specs, h.specs) {
		h.m.SetSpecs(specs)
		for _, sp := range specs {
			if !lspHasSpec(h.specs, sp) {
				delete(h.missing, sp.Name) // 改了命令（装到别处了）：先不说找不到，起的时候再看
			}
		}
		for _, sp := range specs {
			if !slices.ContainsFunc(h.specs, func(x lsp.Spec) bool { return x.Name == sp.Name }) {
				h.m.Restart(sp.Name)
			}
		}
		h.specs = specs
	}
	if s.LSPIdle != h.idle {
		h.m.SetIdle(time.Duration(s.LSPIdle) * time.Minute)
	}
	h.applied, h.idle, h.dirty = maps.Clone(s.LangServers), s.LSPIdle, true
}

// stopAll 是退出前停掉所有语言服务器（最多等 timeout）；只停一次。
func (h *lspHub) stopAll(timeout time.Duration) {
	if h == nil || h.stopped {
		return
	}
	h.stopped = true
	h.m.StopAll(timeout)
}

// lspState 是一个窗口的语言服务器状态（App.lsps）。
type lspState struct {
	own    *lspHub // 没有注册表（测试、New 之后还没进 Windows）时自己的
	subbed bool    // 已经 Subscribe 了
	docs   map[*text.Buffer]*lspReg
	setPtr uintptr    // 上次看的 Settings.LangServers 那张表（换了表就是设置变了）
	set    int        // 设置变一次加一：登记按它重新判断
	specs  []lsp.Spec // 这个窗口按着登记的生效集合（lspSpecSet，和 Manager 的一样）
	idle   int
	swept  time.Time // 上次清掉没有标签的登记

	defSeq    core.Latest // 跳到定义的请求号：只认最后一次
	hovers    []lspHoverHit
	hoverWait map[lspHoverKey]bool
	hoverWant lspHoverKey // 最后一次要的悬停：回来的不是它就只进缓存
	hoverRead hoverRead   // 按名字找的悬停上一次从磁盘读的那段（hover.go）

	// 第 2 期（lspcomplete.go、lspsig.go、lspsym.go）
	ticks   map[*docs.Doc]*lspTick // LSPTick 上一帧看到的版本、光标、长度：认出这一帧是不是打字
	compl   lspCompl               // 补全：在等的请求、合并好的那批
	sig     lspSig                 // 签名帮助
	outline map[*text.Buffer]*lspOutline
	wsym    lspWsym     // 命令面板 # 的工作区符号
	refSeq  core.Latest // 查找引用的请求号：只认最后一次

	// 第 3 期（lspedit.go、lsprename.go、lspaction.go）
	edit lspEdit // 改名、代码操作：等用户按“应用”的预览、在等的命令

	syms      symIndex      // 工作区符号的索引（"#"，symindex.go）
	defWait   *defWait      // 跳到定义在等索引建完（definition.go）
	words     wordCache     // 补全用的词，按标签记着（wordcomplete.go）
	snips     *snippets.Set // 读好的代码片段（snippets.go）：第一次用时先只有内置的，目录在后台读
	snipCheck time.Time     // 上次看片段目录变了没有
	snipBusy  bool          // 后台正在看 / 读片段目录
	snipDirOK bool          // 片段目录在不在（后台上次看的）
}

// regOf 是缓冲区 b 在语言服务器那边的登记（没登记为 nil）。
func (l *lspState) regOf(b *text.Buffer) *lspReg { return l.docs[b] }

// symVer 是工作区符号的版本：索引建着、更新了，语言服务器的结果回来了都会变（命令面板 "#" 按它认出要重算）。
func (l *lspState) symVer() (index, server int) { return l.syms.ver, l.wsym.ver }

// symVer 是工作区符号的两个版本（索引、语言服务器的结果）：开着的 "#" 面板变了才重算。
func (lm LSPMod) symVer() (index, server int) { return lm.a.Ws.lsps.symVer() }

// inherit 让换工作区后的新 Workspace 接着用旧的 Manager（own；Close 里已经退订，旧的回调认出旧 ctx 取消了）。
func (l *lspState) inherit(o *lspState) { l.own = o.own }

// liveExtras 是接上了 d 的附加服务器（lsp.Spec.Extra）里还在管事的那些的名字（问题模块看哪些默认检查交给了它们）：
// 失败、缺了、停用了、用户停了（到 Restart 前都不会再起）的不算，那时默认检查命令接着管。
func (lm LSPMod) liveExtras(d *docs.Doc) []string {
	reg := lm.a.Ws.lsps.regOf(d.Buf)
	if reg == nil || reg.path != d.Abs {
		return nil
	}
	var out []string
	for _, e := range reg.extras {
		switch e.srv.State() {
		case lsp.Failed, lsp.Missing, lsp.Disabled, lsp.Stopped:
		default:
			out = append(out, e.spec.Name)
		}
	}
	return out
}

// stopShared 是最后一个窗口关了、要退出：停掉所有窗口共用的语言服务器（最多等一秒，只停一次）。
func (lm LSPMod) stopShared() {
	if h := lm.space().sharedLSPHub(); h != nil {
		h.stopAll(time.Second)
	}
}

// handOver 是换工作区时新工作区 to 从这里接过去的语言服务状态（见 lspState.inherit）。
func (lm LSPMod) handOver(to *Workspace) { to.lsps.inherit(&lm.a.Ws.lsps) }

// lspReg 是一个缓冲区的登记：srv 是主服务器（跳到定义、悬停、补全……都只问它），extras 是跟着一起拿到这个文件的
// 附加服务器（lsp.Spec.Extra，比如 ruff；主服务器没有时也可以有）。srv 为 nil、extras 为空是判断过不交给语言服务器
// （记下来免得每帧重算）。
type lspReg struct {
	srv        *lsp.Server
	name, cmd  string   // 主服务器名、命令（空格连起来）
	spec       lsp.Spec // 登记时主服务器的 Spec：不在新的生效集合里了（关了、去掉、改了）就关掉它
	extras     []lspSide
	path, root string
	ver        uint64
	set        int
	lang       *text.Language
}

// lspSide 是登记里的一个附加服务器和登记时它的 Spec。
type lspSide struct {
	srv  *lsp.Server
	spec lsp.Spec
}

// attached 说明这个登记交给了至少一个服务器。
func (r *lspReg) attached() bool { return r.srv != nil || len(r.extras) > 0 }

// servers 是这个文件交给的所有服务器：主服务器在前，附加的按生效集合的顺序。
func (r *lspReg) servers() []*lsp.Server {
	var out []*lsp.Server
	if r.srv != nil {
		out = append(out, r.srv)
	}
	for _, e := range r.extras {
		out = append(out, e.srv)
	}
	return out
}

// closeAll 让这个登记的每个服务器都收到 didClose（缓冲区 b）。
func (r *lspReg) closeAll(b *text.Buffer) {
	for _, s := range r.servers() {
		s.Close(b, r.path)
	}
}

type lspHoverKey struct {
	buf  *text.Buffer
	ver  uint64
	from int
	// reg 是问的时候 d 的登记：改名换了语言（缓冲区版本不变）、换了服务器时登记换了一份，之前那个服务器给的不再算数
	reg *lspReg
}

type lspHoverHit struct {
	key lspHoverKey
	h   *Hover // nil 是服务器说这里没有
}

// lspHub 是这个窗口用的 Manager 那一套。
func (lm LSPMod) lspHub() *lspHub {
	h := lm.space().sharedLSPHub()
	if h == nil {
		if lm.a.Ws.lsps.own == nil {
			lm.a.Ws.lsps.own = newLSPHub(lm.a.W.Proc, lm.a.W.Shared.Settings, lm.a.W.StateDir)
		}
		h = lm.a.Ws.lsps.own
	}
	// 设置里换了 Shell：之后起的、"重启"的服务器按新 shell 的 PATH 找（在跑的不动）
	if sh := lm.a.W.Shared.Settings.Shell; sh != h.shell {
		h.m.SetShell(sh)
		h.shell = sh
	}
	return h
}

// lsp 是这个窗口用的 Manager。
func (lm LSPMod) lsp() *lsp.Manager { return lm.lspHub().m }

// LSPManager 是这个窗口用的 Manager（设置页、状态栏要更细的状态时读 Status）。
func (lm LSPMod) LSPManager() *lsp.Manager { return lm.lsp() }

// lspSpec 是生效集合里名为 name 的服务器（内置的命令已经换成设置里填的）；关着、没有这个名字时 ok 为 false。
func (lm LSPMod) lspSpec(name string) (lsp.Spec, bool) {
	lm.lspCheckSettings()
	for _, sp := range lm.a.Ws.lsps.specs {
		if sp.Name == name {
			return sp, true
		}
	}
	return lsp.Spec{}, false
}

// lspBuiltin 是名为 name 的内置服务器（不管开没开，命令是内置的）。
func (p *Process) lspBuiltin(name string) (lsp.Spec, bool) {
	for _, sp := range p.LSPSpecs() {
		if sp.Name == name {
			return sp, true
		}
	}
	return lsp.Spec{}, false
}

// lspSpecOf 是管 d 的服务器（主服务器：d 能交给语言服务器、生效集合里有管它的时）。
func (lm LSPMod) lspSpecOf(d *docs.Doc) (lsp.Spec, bool) {
	if !lspEligible(d) || d.Root != "" && lm.a.RepoFor(d.Root) == nil {
		return lsp.Spec{}, false
	}
	lm.lspCheckSettings()
	return lspResolve(lm.a.Ws.lsps.specs, d.Abs, problems.LangName(d))
}

// lspExtrasOf 是跟着主服务器一起拿到 d 的附加服务器（lsp.Extras：开着的、服务 d 的语言又管它的扩展名的），
// 主服务器有没有、是谁都一样。
func (lm LSPMod) lspExtrasOf(d *docs.Doc) []lsp.Spec {
	if !lspEligible(d) || d.Root != "" && lm.a.RepoFor(d.Root) == nil {
		return nil
	}
	lm.lspCheckSettings()
	return lsp.Extras(lm.a.Ws.lsps.specs, d.Abs, problems.LangName(d))
}

// lspResolve 在生效集合 specs 里挑管 path 的服务器：管这个扩展名的自定义服务器优先（几个都管时名字小的，lsp.Resolve），
// 不管 Grove 认不认得这种语言（.zig 没有语言也行）；没有时是编辑器语言 lang 在它的 Langs 里、又管这个扩展名的内置服务器。
func lspResolve(specs []lsp.Spec, path, lang string) (lsp.Spec, bool) {
	if sp, ok := lsp.Resolve(specs, path); ok && sp.Custom {
		return sp, true
	}
	for _, sp := range specs {
		if !sp.Custom && !sp.Extra && slices.Contains(sp.Langs, lang) && sp.Handles(path) {
			return sp, true
		}
	}
	return lsp.Spec{}, false
}

// lspEligible 是 d 能交给语言服务器：读好了的磁盘文件，UTF-8、不丢字，不是大文件、十六进制、本地历史的那一份，不超过 lspMaxBytes。
// 硬性只读打开的（Locked，跳到仓库外的定义）也算：接着在里面跳。
func lspEligible(d *docs.Doc) bool {
	if d == nil || !d.IsFile() || d.Buf == nil || d.Loading || d.Abs == "" || d.Big || d.Hex || d.Lossy || d.Broken || d.Snapshot != 0 {
		return false
	}
	if d.Enc.Family() != textenc.UTF8 || !d.Editable() && !d.Locked {
		return false
	}
	return d.Buf.Len() <= lspMaxBytes
}

// lspSubscribe 第一次用时登记回调：诊断和状态变化都转回主线程，回来时认 wsScope 还活着。
func (lm LSPMod) lspSubscribe() {
	if lm.a.Ws.lsps.subbed {
		return
	}
	lm.a.Ws.lsps.subbed = true
	up, ws := lm.a.W.Update, wsScope(lm.a)
	lm.lsp().Subscribe(lm.a, lsp.Sub{
		Diagnostics: func(ev lsp.Diagnostics) {
			// 换算行列、编辑器里的位置都在后台一次遍历做完（主线程上不拷缓冲区、不扫文字）
			ps, ds := problems.FromLSPWithDiags(ev)
			up(func() {
				if ws.Alive() {
					lm.lspDiagnostics(ev, ps, ds)
				}
			})
		},
		Changed: func(st lsp.Status) {
			up(func() {
				if ws.Alive() {
					lm.lspChanged(st)
				}
			})
		},
		ApplyEdit: func(req *lsp.ApplyEditRequest) {
			up(func() {
				if !ws.Alive() {
					req.Reply(false, "窗口换了工作区")
					return
				}
				lm.lspApplyEdit(req)
			})
		},
	})
}

// SyncLSP 把 d 交给语言服务器（每帧，跟着 SyncProblems）：登记过、版本没变的什么都不做；语言开着、能交的第一次看见时
// Ensure + Open，改了 Change（整份文本，Manager 防抖），不该交了 Close。
func (lm LSPMod) SyncLSP(d *docs.Doc) {
	if d == nil || d.Buf == nil || !d.IsFile() {
		return
	}
	lm.lspCheckSettings()
	ls := &lm.a.Ws.lsps
	reg := ls.docs[d.Buf]
	ver := d.Buf.Version()
	if reg != nil && reg.set == ls.set && reg.lang == d.Buf.Language() {
		if reg.ver == ver && (!reg.attached() || reg.path == d.Abs) {
			lm.lspSweep()
			return
		}
		// 打字快路径：仅版本号递增、路径/根/资格/设置都未变，原地更新版本并直接 Change，免去重新匹配和 reflect.DeepEqual
		if reg.attached() && reg.path == d.Abs && reg.root == d.Root && lspEligible(d) && (d.Root == "" || lm.a.RepoFor(d.Root) != nil) {
			reg.ver = ver
			doc := lm.lspDoc(d, reg)
			if reg.srv != nil {
				reg.srv.Change(doc)
			}
			for _, e := range reg.extras {
				e.srv.Change(doc)
			}
			lm.lspSweep()
			return
		}
	}
	lm.lspRegister(d, reg)
	lm.lspSweep()
}

// lspRegister 是 SyncLSP 的慢路：重新判断 d 该不该交、交给哪些（主服务器加附加的），登记或发改动。
// 还是同一个 Spec、同一个路径的服务器接着用（版本变了发 Change），不要了的先 Close，新加的 Ensure + Open。
func (lm LSPMod) lspRegister(d *docs.Doc, reg *lspReg) {
	ver := d.Buf.Version()
	sp, ok := lm.lspSpecOf(d)
	if d.Loading { // 还在读：先不判断，读好了再来
		return
	}
	extras := lm.lspExtrasOf(d)
	n := &lspReg{path: d.Abs, root: d.Root, ver: ver, set: lm.a.Ws.lsps.set, lang: d.Buf.Language()}
	// 旧登记里还能接着用的服务器：同一个文件（路径、根没变）、Spec 还是那个
	var old []lspSide
	if reg != nil {
		if reg.srv != nil {
			old = append(old, lspSide{reg.srv, reg.spec})
		}
		old = append(old, reg.extras...)
	}
	keep := reg != nil && reg.path == d.Abs && reg.root == d.Root
	take := func(want lsp.Spec) *lsp.Server {
		for i, o := range old {
			if keep && o.srv != nil && reflect.DeepEqual(o.spec, want) {
				old[i].srv = nil
				return o.srv
			}
		}
		return nil
	}
	var fresh []*lsp.Server // 新加的：旧的都 Close 了以后再 Open
	use := func(want lsp.Spec) *lsp.Server {
		if s := take(want); s != nil {
			if reg.ver != ver {
				s.Change(lm.lspDoc(d, n))
			}
			return s
		}
		lm.lspSubscribe()
		s := lm.lsp().Ensure(lm.a, want, d.Root)
		fresh = append(fresh, s)
		return s
	}
	if ok {
		n.srv, n.name, n.cmd, n.spec = use(sp), sp.Name, strings.Join(sp.Cmd, " "), sp
	}
	for _, e := range extras {
		n.extras = append(n.extras, lspSide{use(e), e})
	}
	for _, o := range old {
		if o.srv != nil {
			o.srv.Close(d.Buf, reg.path)
		}
	}
	if lm.a.Ws.lsps.docs == nil {
		lm.a.Ws.lsps.docs = map[*text.Buffer]*lspReg{}
	}
	lm.a.Ws.lsps.docs[d.Buf] = n
	for _, s := range fresh {
		s.Open(lm.lspDoc(d, n))
	}
	if len(extras) > 0 {
		lm.probs().LSPDropCoveredLint(d)
	}
}

// lspDoc 是 d 现在的样子（快照，后台 goroutine 里也能读）。
func (lm LSPMod) lspDoc(d *docs.Doc, reg *lspReg) lsp.Doc {
	snap := d.Buf.Snapshot()
	return lsp.Doc{Owner: lm.a, Holder: d.Buf, Path: reg.path, Root: reg.root, Version: snap.Version(), Text: snap}
}

// lspSweep 至多一秒一次：关掉已经没有标签拿着的缓冲区的登记，并清理 ticks / outline / hovers / words.docs 的残留引用。
func (lm LSPMod) lspSweep() {
	ls := &lm.a.Ws.lsps
	if len(ls.docs) == 0 && len(ls.ticks) == 0 && len(ls.outline) == 0 && len(ls.hovers) == 0 &&
		len(ls.words.docs) == 0 && ls.words.offer == nil && ls.compl.buf == nil && ls.sig.buf == nil {
		return
	}
	now := time.Now()
	if now.Sub(ls.swept) < time.Second {
		return
	}
	ls.swept = now
	all := lm.edTabs().AllDocs()
	live := make(map[*text.Buffer]bool, len(all))
	liveDocs := make(map[*docs.Doc]bool, len(all))
	for _, d := range all {
		liveDocs[d] = true
		if d.Buf != nil {
			live[d.Buf] = true
		}
	}
	for b, reg := range ls.docs {
		if !live[b] {
			reg.closeAll(b)
			delete(ls.docs, b)
		}
	}
	if len(ls.hovers) > 0 {
		ls.hovers = slices.DeleteFunc(ls.hovers, func(e lspHoverHit) bool { return !live[e.key.buf] })
	}
	for k := range ls.hoverWait {
		if !live[k.buf] {
			delete(ls.hoverWait, k)
		}
	}
	if ls.hoverWant.buf != nil && !live[ls.hoverWant.buf] {
		ls.hoverWant = lspHoverKey{}
	}
	for d := range ls.words.docs {
		if !liveDocs[d] {
			delete(ls.words.docs, d)
		}
	}
	if o := ls.words.offer; o != nil && !liveDocs[o.d] {
		ls.words.offer = nil
	}
	lm.lspSweepTicks(live)
}

// lspRelease 是标签 d 关了（RemoveDoc）：释放按标签记的缓存（ticks / words.docs / words.offer / compl / sig），
// 没有别的标签拿着它的缓冲区时也释放缓冲区的登记、大纲、悬停、补全、签名帮助与问题锚点（服务器收到 didClose）。
func (lm LSPMod) lspRelease(d *docs.Doc) {
	if d == nil {
		return
	}
	ls := &lm.a.Ws.lsps
	delete(ls.ticks, d)
	delete(ls.words.docs, d)
	if ls.words.offer != nil && ls.words.offer.d == d {
		ls.words.offer = nil
	}
	if ls.compl.d == d {
		lm.lspCancelCompl()
	}
	if ls.sig.d == d {
		lm.lspCloseSig()
	}
	b := d.Buf
	if b == nil {
		return
	}
	for _, o := range lm.edTabs().AllDocs() {
		if o != d && o.Buf == b {
			return
		}
	}
	if reg := ls.docs[b]; reg != nil {
		reg.closeAll(b)
		delete(ls.docs, b)
	}
	delete(ls.outline, b)
	if len(ls.hovers) > 0 {
		ls.hovers = slices.DeleteFunc(ls.hovers, func(e lspHoverHit) bool { return e.key.buf == b })
	}
	for k := range ls.hoverWait {
		if k.buf == b {
			delete(ls.hoverWait, k)
		}
	}
	if ls.hoverWant.buf == b {
		ls.hoverWant = lspHoverKey{}
	}
	if ls.compl.buf == b {
		lm.lspCancelCompl()
	}
	if ls.sig.buf == b {
		lm.lspCloseSig()
	}
	lm.probs().ReleaseBuf(b)
}

// lspSaved 是 d 存好了（refreshSaved）：先把没发的改动发出去，服务器要的话发 didSave。
func (lm LSPMod) lspSaved(d *docs.Doc) {
	if d.Buf == nil {
		return
	}
	if reg := lm.a.Ws.lsps.docs[d.Buf]; reg != nil && reg.attached() {
		reg.ver = d.Buf.Version()
		doc := lm.lspDoc(d, reg)
		if reg.srv != nil {
			reg.srv.Save(doc)
		}
		for _, e := range reg.extras {
			e.srv.Save(doc)
		}
	}
}

// lspDetach 是窗口关了、换工作区（Close）：退订，关掉它登记的文档、去掉只有它要的根。
func (lm LSPMod) lspDetach() {
	if lm.a.Ws.lsps.subbed || len(lm.a.Ws.lsps.docs) > 0 {
		lm.lsp().Detach(lm.a)
	}
	lm.a.Ws.lsps.docs, lm.a.Ws.lsps.subbed = nil, false
	lm.a.Ws.lsps.hovers, lm.a.Ws.lsps.hoverWait, lm.a.Ws.lsps.hoverWant = nil, nil, lspHoverKey{}
	lm.lspCancelCompl()
	lm.lspCloseSig()
	lm.lspCancelWsym()
	lm.a.Ws.lsps.ticks, lm.a.Ws.lsps.outline = nil, nil
	lm.a.Ws.lsps.words = wordCache{}
	lm.a.Ws.lsps.refSeq.Cancel()
	lm.cancelRefactor("窗口换了工作区")
	lm.a.Ws.lsps.edit.cmdWait, lm.a.Ws.lsps.edit.cmdBy = 0, nil
	lm.a.Ws.lsps.edit.seq.Cancel()
}

// lspDropRoot 是仓库 root 移出了列表（removeRepo）：关掉这个窗口在它下面登记的文档、去掉这个根（问题由 DropProblems 拿掉）。
func (lm LSPMod) lspDropRoot(root string) {
	if !lm.a.Ws.lsps.subbed && len(lm.a.Ws.lsps.docs) == 0 {
		return
	}
	lm.lsp().DropRoot(lm.a, root)
	for b, reg := range lm.a.Ws.lsps.docs {
		if reg.root == root {
			delete(lm.a.Ws.lsps.docs, b)
		}
	}
}

// lspCheckSettings 看设置里的语言服务器变没变（换了表、改了空闲时长）：变了先套到 Manager 上（apply，只套一次），
// 再按新设置重新登记这个窗口的文档（lspResync）。设置改的时候要换一张新表，不要原地改（clampLangServers、LSPToggle 都是新表）。
func (lm LSPMod) lspCheckSettings() {
	s := &lm.a.W.Shared.Settings
	p := reflect.ValueOf(s.LangServers).Pointer()
	if p == lm.a.Ws.lsps.setPtr && s.LSPIdle == lm.a.Ws.lsps.idle && lm.a.Ws.lsps.set > 0 {
		return
	}
	first := lm.a.Ws.lsps.set == 0
	lm.a.Ws.lsps.setPtr, lm.a.Ws.lsps.idle = p, s.LSPIdle
	lm.a.Ws.lsps.set++
	h := lm.lspHub()
	if !lspSettingsEqual(h.applied, s.LangServers) || h.idle != s.LSPIdle {
		h.apply(s)
	}
	prev := lm.a.Ws.lsps.specs
	lm.a.Ws.lsps.specs = h.specs
	if !first {
		lm.lspResync(prev)
	}
}

// lspResync 按新的生效集合整理这个窗口的登记：服务器不在集合里了（关掉、去掉、改了命令或扩展名）的收到 didClose、
// 从登记里拿掉（主服务器、附加的各管各的；一个都不剩的登记整个去掉），下一帧 SyncLSP 按新集合重新判断，交给新的
// 服务器或不交；这些名字报的问题清掉。别的登记也会重新判断一次（set 加了一）：新开的服务器接手它管的已经打开的
// 文件，自定义的抢了内置的扩展名时文件换到自定义的那个，附加的跟着开、关。
func (lm LSPMod) lspResync(prev []lsp.Spec) {
	cur := lm.a.Ws.lsps.specs
	for b, reg := range lm.a.Ws.lsps.docs {
		had := reg.attached()
		if reg.srv != nil && !lspHasSpec(cur, reg.spec) {
			reg.srv.Close(b, reg.path)
			reg.srv, reg.name, reg.cmd, reg.spec = nil, "", "", lsp.Spec{}
		}
		reg.extras = slices.DeleteFunc(reg.extras, func(e lspSide) bool {
			if lspHasSpec(cur, e.spec) {
				return false
			}
			e.srv.Close(b, reg.path)
			return true
		})
		if had && !reg.attached() {
			delete(lm.a.Ws.lsps.docs, b)
		}
	}
	for _, sp := range prev {
		if !lspHasSpec(cur, sp) {
			lm.lspClear(sp.Name, "", true)
		}
	}
	lm.a.Ws.lsps.hovers = nil
}

// ---- 状态 ----

// LSPServerInfo 是一个语言服务器（内置的或自定义的）给设置页、状态栏看的样子。
type LSPServerInfo struct {
	Name    string    // gopls，或自定义服务器的名字
	Langs   []string  // 内置的服务的语言（编辑器的语言名）；自定义的为空（按扩展名认，不看语言）
	On      bool      // 设置里开着
	Cmd     string    // 生效的命令（设置里填的，内置的没填是内置的）
	CmdSet  bool      // 内置的：设置里填了命令
	Custom  bool      // 自定义服务器（设置里加的）
	Exts    []string  // 管的扩展名（带点、小写）：内置的是它认的那些（排好序），自定义的是设置里填的
	LangID  string    // 自定义的 languageId（空是每个扩展名去掉点）
	State   lsp.State // 几个根各一个进程时取最"活"的那个（Ready > Starting > Failed > …）；还没起过是 Idle
	Pid     int       // 在跑的进程号（没在跑为 0）；几个时是代表的那个，全部在 Procs
	Folders int       // 管着几个仓库根
	Docs    int       // 登记了几个文件
	Err     string    // 最近一次失败的原因（找不到时是那句话；一起来就退出的是它 stderr 的第一行）
	Install string    // 安装命令（找不到时给用户看；Grove 自己不装）；自定义的为空
	Log     string    // stderr 和服务器日志的最后一段
	// Progress 是代表的那个进程现在的进度（"Setting up workspace: Loading packages..."），没有为空
	Progress string
	// Watching 是代表的那个进程注册要看的文件 glob 个数（0 是不看，文件变化不发给它）
	Watching int
	// Procs 是它的每个服务器（共用一个进程的一个；每个仓库一个进程的每个仓库一个），按仓库排
	Procs []LSPProc
	// Taken 是它的扩展名里归别的服务器管的（自定义的优先于内置的，几个自定义的名字小的优先），按它的扩展名的顺序；
	// 关着的也算（开了以后会怎样）。AllTaken 是全被接手了：开着也一个文件都不会交给它。附加的服务器没有这回事（空）。
	Taken    []LSPTaken
	AllTaken bool
	// Extra 是附加的服务器（lsp.Spec.Extra，ruff）：和主服务器一起拿到它的语言的文件，不抢扩展名
	Extra bool
}

// LSPProc 是一个服务器（进程）的状态。
type LSPProc struct {
	Pid      int       // 在跑时的进程号，否则 0
	Root     string    // 每个仓库一个进程时是那个仓库；共用的为 ""
	State    lsp.State // 状态
	Err      string    // 最近一次失败的原因
	Folders  int       // 管着几个仓库根
	Docs     int       // 登记了几个文件
	Progress string    // 进度
	Mem      LSPMem    // 上一次量到的内存（LSPMemory 量；没量过为零）
}

// LSPTaken 是一个扩展名归了别的服务器 By。
type LSPTaken struct {
	Ext, By string
}

// stateRank 是挑代表状态时的先后：在跑的最先。
func stateRank(s lsp.State) int {
	switch s {
	case lsp.Ready:
		return 0
	case lsp.Starting:
		return 1
	case lsp.Failed:
		return 2
	case lsp.Missing:
		return 3
	case lsp.Disabled:
		return 4
	case lsp.Stopped:
		return 5
	}
	return 6
}

// LSPServers 是所有语言服务器的状态：内置的按内置表的顺序，后面是自定义的按名字。便宜：缓存着，状态变了或过了一秒
// 才重算；只在主线程上调。
func (lm LSPMod) LSPServers() []LSPServerInfo {
	lm.lspCheckSettings()
	h := lm.lspHub()
	if !h.dirty && h.infoSet == lm.a.Ws.lsps.set && time.Since(h.infoAt) < time.Second && h.info != nil {
		// 内存另外量（LSPMemory），量到了马上重画：存着的表也换上最新的，不然每个进程那一行要等下一次量才有数
		mem := lm.a.W.Proc.lastLSPMem()
		for i := range h.info {
			for j := range h.info[i].Procs {
				p := &h.info[i].Procs[j]
				p.Mem = mem[p.Pid]
			}
		}
		return h.info
	}
	all := h.m.Status()
	set := lm.a.W.Shared.Settings.LangServers
	type entry struct {
		in LSPServerInfo
		sp lsp.Spec // 生效的样子（开着时和集合里的一样）；自定义的填得不对时为零
	}
	var list []entry
	for _, base := range lm.a.W.Proc.LSPSpecs() {
		e := set[base.Name]
		sp := base
		if c := strings.Fields(e.Cmd); len(c) > 0 {
			sp.Cmd = c
		}
		list = append(list, entry{LSPServerInfo{Name: base.Name, Langs: slices.Clone(base.Langs), On: e.On, Cmd: strings.Join(sp.Cmd, " "),
			CmdSet: strings.TrimSpace(e.Cmd) != "", Exts: slices.Sorted(maps.Keys(base.LangIDs)), Install: base.Install, Extra: base.Extra}, sp})
	}
	for _, name := range slices.Sorted(maps.Keys(set)) {
		e := set[name]
		if !workspace.IsCustomServer(name, e) {
			continue
		}
		in := LSPServerInfo{Name: name, On: e.On, Cmd: strings.Join(strings.Fields(e.Cmd), " "), Custom: true,
			Exts: slices.Clone(e.Exts), LangID: e.LangID}
		sp, err := lsp.CustomSpec(e.Custom(name))
		if err != nil {
			in.Err, in.State = LSPCustomErrorText(err), lsp.Failed
			list = append(list, entry{in, lsp.Spec{}})
			continue
		}
		list = append(list, entry{in, sp})
	}
	mem := lm.a.W.Proc.lastLSPMem()
	out := make([]LSPServerInfo, 0, len(list))
	for _, en := range list {
		in := en.in
		if in.Err != "" { // 自定义的填得不对（Clamp 过的设置里不会有）
			out = append(out, in)
			continue
		}
		in.State = lsp.Idle
		rank := 99
		for _, st := range all {
			if st.Name != in.Name || strings.Join(st.Cmd, " ") != in.Cmd {
				continue
			}
			p := LSPProc{Pid: st.Pid, Root: st.Root, State: st.State, Folders: len(st.Folders), Docs: st.Docs, Progress: st.Progress, Mem: mem[st.Pid]}
			if st.Err != nil {
				p.Err = lspStatusErr(st.Err)
			}
			in.Procs = append(in.Procs, p)
			in.Folders += len(st.Folders)
			in.Docs += st.Docs
			if r := stateRank(st.State); r < rank {
				rank, in.State, in.Pid, in.Log = r, st.State, st.Pid, st.Stderr
				in.Progress, in.Watching, in.Err = st.Progress, st.Watching, p.Err
			}
		}
		slices.SortFunc(in.Procs, func(x, y LSPProc) int { return strings.Compare(x.Root, y.Root) })
		if in.Err == "" && in.State == lsp.Idle && h.missing[in.Name] {
			in.State = lsp.Missing
		}
		// 扩展名归谁：在生效集合里（关着的当它开着）按 lsp.Resolve 挑；附加的不归谁管
		specs := lm.a.Ws.lsps.specs
		if !lspHasSpec(specs, en.sp) {
			specs = append(slices.Clone(specs), en.sp)
		}
		for _, ext := range in.Exts {
			if in.Extra {
				break
			}
			if by, ok := lsp.Resolve(specs, "f"+ext); ok && by.Name != in.Name {
				in.Taken = append(in.Taken, LSPTaken{Ext: ext, By: by.Name})
			}
		}
		in.AllTaken = len(in.Exts) > 0 && len(in.Taken) == len(in.Exts)
		out = append(out, in)
	}
	h.info, h.infoAt, h.infoSet, h.dirty = out, time.Now(), lm.a.Ws.lsps.set, false
	return out
}

// LSPStatus 是管当前标签的语言服务器（生效集合里挑，和登记的一样）；没有开着的时退回服务这种语言的内置服务器（On 为 false）。
// ok 为 false 是当前标签没有能管它的服务器（不是代码文件、语言没有内置的、也没有自定义的管这个扩展名）。
func (lm LSPMod) LSPStatus() (info LSPServerInfo, ok bool) {
	d := lm.edTabs().CurrentDoc()
	if d == nil || !d.IsFile() || d.Buf == nil || d.Abs == "" {
		return LSPServerInfo{}, false
	}
	lang := problems.LangName(d)
	infos := lm.LSPServers()
	if sp, ok := lspResolve(lm.a.Ws.lsps.specs, d.Abs, lang); ok {
		for _, in := range infos {
			if in.Name == sp.Name {
				return in, true
			}
		}
	}
	for _, in := range infos {
		if !in.Custom && !in.Extra && slices.Contains(in.Langs, lang) {
			return in, true
		}
	}
	return LSPServerInfo{}, false
}

// LSPStatuses 是当前标签开着的所有语言服务器（状态栏那一项）：管它的主服务器在前（开着时），后面是跟着一起拿到它的
// 附加服务器（开着的、服务这种语言又管这个扩展名的）。都关着、不是代码文件时为空。
func (lm LSPMod) LSPStatuses() []LSPServerInfo {
	d := lm.edTabs().CurrentDoc()
	if d == nil || !d.IsFile() || d.Buf == nil || d.Abs == "" {
		return nil
	}
	lm.lspCheckSettings()
	specs := lm.a.Ws.lsps.specs
	if len(specs) == 0 {
		return nil
	}
	lang := problems.LangName(d)
	sp, hasMain := lspResolve(specs, d.Abs, lang)
	extras := lsp.Extras(specs, d.Abs, lang)
	if !hasMain && len(extras) == 0 {
		return nil
	}
	infos := lm.LSPServers()
	out := make([]LSPServerInfo, 0, 1+len(extras))
	if hasMain {
		for _, in := range infos {
			if in.Name == sp.Name && in.On {
				out = append(out, in)
				break
			}
		}
	}
	if len(extras) > 0 {
		for _, in := range infos {
			if in.Extra && in.On && slices.ContainsFunc(extras, func(e lsp.Spec) bool { return e.Name == in.Name }) {
				out = append(out, in)
			}
		}
	}
	return out
}

// LSPOn 是名为 name 的语言服务器在生效集合里（设置里开着；自定义的还要填得对）。
func (lm LSPMod) LSPOn(name string) bool {
	_, ok := lm.lspSpec(name)
	return ok
}

// mutateLangServers 复制一份 Settings.LangServers 交给 fn 修改，成功后落回设置（空表归 nil）并通知所有窗口。
func (lm LSPMod) mutateLangServers(fn func(map[string]workspace.LangServer) error) error {
	s := &lm.a.W.Shared.Settings
	m := maps.Clone(s.LangServers)
	if m == nil {
		m = map[string]workspace.LangServer{}
	}
	if err := fn(m); err != nil {
		return err
	}
	if len(m) == 0 {
		m = nil
	}
	s.LangServers = m
	lm.prefs().SettingsChanged()
	return nil
}

// LSPToggle 开 / 关名为 name 的语言服务器（内置的，或设置里有的自定义服务器；存进 state.json，所有窗口跟着）。
// 关掉的服务器的进程由 SetSpecs 停掉；开了的在打开它管的文件时才起。
func (lm LSPMod) LSPToggle(name string) {
	s := &lm.a.W.Shared.Settings
	if _, ok := lm.a.W.Proc.lspBuiltin(name); !ok && !workspace.IsCustomServer(name, s.LangServers[name]) {
		return
	}
	var on bool
	_ = lm.mutateLangServers(func(m map[string]workspace.LangServer) error {
		e := m[name]
		e.On = !e.On
		on = e.On
		if e.IsZero() {
			delete(m, name)
		} else {
			m[name] = e
		}
		return nil
	})
	if on {
		lm.a.Ws.Toast = i18n.Tf("已启用 %s", name)
	} else {
		lm.a.Ws.Toast = i18n.Tf("已停用 %s", name)
	}
}

// lspToggle 是命令面板里开 / 关一个内置语言服务器的命令（勾着的是开着）。和别的开关一样没有 Why：关着也能开。
func lspToggle(name, title string) *Command {
	return &Command{ID: "lsp.toggle." + name, Title: title, Context: Editor,
		Checked: func(a *App) bool { return a.LSP().LSPOn(name) }, Run: func(a *App) { a.LSP().LSPToggle(name) }}
}

// lspPicked 说明 names 里有 name（names 为空或有 "" 是所有的）。
func lspPicked(names []string, name string) bool {
	return len(names) == 0 || slices.Contains(names, "") || slices.Contains(names, name)
}

// LSPRestart 重启这几个名字的语言服务器（不给或给 "" 是所有开着的；状态栏那一项给当前标签的几个）：清掉崩溃计数、
// 停止和找不到的状态，重新取登录环境（装好了就找得到）。
func (lm LSPMod) LSPRestart(names ...string) {
	h := lm.lspHub()
	lm.lspCheckSettings()
	var done []string
	for _, sp := range lm.a.Ws.lsps.specs {
		if lspPicked(names, sp.Name) {
			lm.lspClear(sp.Name, "", true)
			h.m.Restart(sp.Name)
			delete(h.missing, sp.Name) // 装好了再重启：不再显示找不到（还找不到的，下次起时再标上）
			done = append(done, sp.Name)
		}
	}
	h.stopped, h.dirty = false, true
	switch {
	case len(done) == 0:
		lm.a.Ws.Toast = i18n.T("没有开着的语言服务器（设置里开）")
	case len(names) > 0 && !slices.Contains(names, ""):
		lm.a.Ws.Toast = i18n.Tf("正在重启 %s…", strings.Join(done, ", "))
	default:
		lm.a.Ws.Toast = i18n.T("正在重启语言服务器…")
	}
}

// LSPStop 停掉这几个名字的语言服务器（不给或给 "" 是所有的），到重启之前不再起；跳到定义、悬停退回按名字找。
func (lm LSPMod) LSPStop(names ...string) {
	h := lm.lspHub()
	lm.lspCheckSettings()
	for _, sp := range lm.a.Ws.lsps.specs {
		if lspPicked(names, sp.Name) {
			h.m.Stop(sp.Name)
			lm.lspClear(sp.Name, "", true)
		}
	}
	h.dirty = true
	lm.a.Ws.Toast = i18n.T("已停止语言服务器")
}

// lspStatusErr 是服务器状态里的错误给用户看的样子：lsp 包的错误是中文原文、带着 "lsp: " 前缀，这里按种类换成过了
// i18n 的话，后面接原因（退出码、一起来就退出的那行 stderr，原样）。
func lspStatusErr(err error) string {
	var early *lsp.EarlyExitError
	switch {
	case errors.As(err, &early) && early.Line != "":
		return i18n.Tf("一启动就退出了（%v）：%s", early.Err, early.Line)
	case errors.As(err, &early):
		return i18n.Tf("一启动就退出了（%v）", early.Err)
	case errors.Is(err, lsp.ErrCrashed):
		return i18n.Tf("意外退出：%s", lspCause(err, lsp.ErrCrashed))
	case errors.Is(err, lsp.ErrInitFailed):
		return i18n.Tf("初始化失败：%s", lspCause(err, lsp.ErrInitFailed))
	}
	return err.Error()
}

// lspCause 是 "%w：原因" 包起来的错误里的原因：去掉 kind 那段前缀和后面的冒号、空白。
func lspCause(err, kind error) string {
	cause := strings.TrimPrefix(err.Error(), kind.Error())
	return strings.TrimLeftFunc(cause, func(r rune) bool { return r == '：' || r == ':' || unicode.IsSpace(r) })
}

// ShowLSPLog 把每个起过的语言服务器的 stderr 和日志的最后一段记进输出栏，打开底栏的输出页。
func (lm LSPMod) ShowLSPLog() {
	n := 0
	for _, st := range lm.lsp().Status() {
		text := strings.TrimSpace(st.Stderr)
		if st.Err != nil {
			text = strings.TrimSpace(lspStatusErr(st.Err) + "\n" + text)
		}
		if text == "" {
			text = i18n.T("（没有输出）")
		}
		title := i18n.Tf("语言服务器日志 · %s", st.Name)
		if st.Root != "" {
			title += " · " + files.Tilde(st.Root)
		}
		lm.a.Log(nil, title+" · "+st.State.String(), text, false)
		n++
	}
	if n == 0 {
		lm.a.Ws.Toast = i18n.T("还没有起过语言服务器")
		return
	}
	lm.a.W.BottomTab = BottomOutput
	if !lm.a.W.Lay.BottomBar {
		lm.win().ToggleArea(&lm.a.W.Lay.BottomBar)
	}
}

// lspChanged 是某个服务器的状态变了（主线程）：找不到的在输出栏记一次；停了、重启、崩了、找不到的清掉它的问题。
func (lm LSPMod) lspChanged(st lsp.Status) {
	h := lm.lspHub()
	h.dirty = true
	if st.State != lsp.Missing && st.State != lsp.Idle {
		delete(h.missing, st.Name) // 起来了（或在起）：找到了
	}
	switch st.State {
	case lsp.Missing:
		h.missing[st.Name] = true
		if !h.noted[st.Name] {
			h.noted[st.Name] = true
			text := ""
			if st.Err != nil {
				text = lspStatusErr(st.Err)
			}
			if sp, ok := lm.a.W.Proc.lspBuiltin(st.Name); ok && sp.Install != "" {
				text += "\n" + i18n.Tf("安装：%s", sp.Install)
			}
			text += "\n" + i18n.T("装好后在命令面板里运行“重启语言服务器”；在那之前跳到定义、悬停按名字找")
			lm.a.Log(nil, i18n.Tf("找不到语言服务器 %s", st.Name), strings.TrimSpace(text), false)
		}
		lm.lspClear(st.Name, st.Root, st.Shared)
	case lsp.Stopped, lsp.Failed, lsp.Disabled, lsp.Starting:
		// 每个根一个进程的（clangd、自定义的）：只拿这个进程那个根的。打开仓库外的文件（系统头文件）会起一个根为 ""
		// 的进程，它的状态只管仓库外的文件，不能把所有仓库的都清掉
		lm.lspClear(st.Name, st.Root, st.Shared)
	}
}

// lspClear 拿掉服务器 name 报的问题：all 为 true 时全部，否则只拿仓库 root 的（"" 是不在仓库里的文件）。
func (lm LSPMod) lspClear(name, root string, all bool) {
	lm.probs().LSPDrop(name, root, all)
}

// ---- 问题 ----

// lspDiagnostics 换掉一个文件里服务器 ev.Server 报的问题（主线程）。对着的是这个窗口的缓冲区时，按服务器算的那一版
// 给这个服务器的问题记下锚点（ds 是后台算好的位置），编辑器沿之后的编辑挪过来。
func (lm LSPMod) lspDiagnostics(ev lsp.Diagnostics, ps []problems.Problem, ds []text.Diagnostic) {
	if ev.Path == "" {
		return
	}
	if len(ps) > 0 && !lm.LSPOn(ev.Server) {
		return // 关掉之后才到的
	}
	abs := filepath.Clean(ev.Path)
	root, rel, ok := lm.lspDiagHome(ev, abs)
	if !ok && len(ps) > 0 {
		return // 报它的根（或文件所在的仓库）已经移出列表：移除前排着的，不写回来
	}
	if !lm.probs().LSPReplace(ev.Server, abs, root, rel, ps) {
		return // 本来就没有
	}
	if b, ok := ev.Holder.(*text.Buffer); ok && ev.Text != nil && len(ds) == len(ps) && lm.a.Ws.lsps.docs[b] != nil {
		lm.probs().LSPAnchor(b, ev.Server, root, rel, ev.Text, ds)
	}
}

// lspDiagHome 是 ev 里文件 abs 的问题记在哪个根名下（root 为 "" 是不在仓库里的文件，rel 那时是绝对路径）。
// 每个根一个进程的服务器按报它的那个进程的根记（ev.Root）：进程停了 lspChanged 按 Status.Root 清，根移出列表
// DropProblems 按它清，两个根套着（仓库和它里面的工作树）时也对得上；文件不在那个根下面（系统头文件、别的仓库的）
// 和共用进程的，按文件所在的仓库。ok 为 false 是这份诊断没有着落：进程的根已经不在列表里了，或者文件不在任何仓库里、
// 这个窗口也没把它当仓库外的文件登记着（仓库移除前排进主线程队列的那种）。
func (lm LSPMod) lspDiagHome(ev lsp.Diagnostics, abs string) (root, rel string, ok bool) {
	if !ev.Shared && ev.Root != "" {
		if lm.a.RepoFor(ev.Root) == nil {
			return "", filepath.ToSlash(abs), false
		}
		if r, err := filepath.Rel(ev.Root, abs); err == nil && r != "." && !isUp(r) {
			return ev.Root, filepath.ToSlash(r), true
		}
	}
	if r, rr := lm.a.Ws.repoOfPath(abs); r != nil {
		return r.Root, rr, true
	}
	if b, held := ev.Holder.(*text.Buffer); held {
		if reg := lm.a.Ws.lsps.docs[b]; reg != nil && reg.root == "" && reg.attached() {
			return "", filepath.ToSlash(abs), true
		}
	}
	for _, reg := range lm.a.Ws.lsps.docs {
		if reg.root == "" && reg.path == abs && reg.attached() {
			return "", filepath.ToSlash(abs), true
		}
	}
	return "", filepath.ToSlash(abs), false
}

// ---- 请求 ----

// lspReady 是 d 登记了、它的服务器就绪了时的登记（没登记的先登记一次）；不然 nil（走按名字找）。
func (lm LSPMod) lspReady(d *docs.Doc) *lspReg {
	if d == nil || d.Buf == nil {
		return nil
	}
	lm.SyncLSP(d)
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if reg == nil || reg.srv == nil || reg.srv.State() != lsp.Ready {
		return nil
	}
	return reg
}

// lspTarget 是跳到定义的一处结果：Line、Col 从 0 起（列按字节）；Text 是那一行（去掉首尾空白，面板里灰着写）。
type lspTarget struct {
	abs       string
	pos       lsp.Position
	line, col int
	text      string
}

// lspDefinition 问语言服务器 d 里 off 处的定义（GoToDefinition）：服务器没就绪返回 false（调用的走按名字找）。
// 回来时工作区、标签、内容、光标有一样变了就丢掉；出错、空、超时走按名字找。
func (lm LSPMod) lspDefinition(d *docs.Doc, off int) bool {
	reg := lm.lspReady(d)
	if reg == nil {
		return false
	}
	doc := lm.lspDoc(d, reg)
	srv, ws := reg.srv, wsScope(lm.a)
	buf, dgen, cur, root := d.Buf, d.Gen.Count(), d.Caret(), d.Root
	r := lm.a.RepoFor(root)
	seq := lm.a.Ws.lsps.defSeq.Next()
	timeout := lm.a.W.Proc.LSPTimeout
	core.Go(ws, func(parent context.Context) (lspDef, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.Definition(ctx, doc, off)
		cancel()
		var ts []lspTarget
		if err == nil {
			ts = lspTargets(res)
		}
		return lspDef{res, ts}, err
	}, func(got lspDef, err error) {
		res, ts := got.res, got.ts
		if !ws.Alive() || !lm.a.Ws.lsps.defSeq.Is(seq) {
			return
		}
		// ⌘点的时候编辑器先叫这里、输入处理完才把光标（点的那个位置）交给标签：光标到了 off 也是没移走
		moved := d.Caret() != cur && d.Caret() != off
		if !d.Gen.Is(dgen) || d.Buf != buf || buf.Version() != doc.Version || moved || root != "" && lm.a.RepoFor(root) != r {
			return // 等的时候改了、换了、移走了：这次作废
		}
		if err != nil || len(ts) == 0 {
			lm.goToDefinitionByName(d, off)
			return
		}
		lm.lspJump(d, off, ts, res.Encoding)
	})
	return true
}

// lspDef 是后台问到的定义和读成行列的位置。
type lspDef struct {
	res lsp.Definition
	ts  []lspTarget
}

// resolveLSPLocations 把语言服务器给的一批位置（定义、引用）读成行列和那一行预览（后台）：
// 开着的文件优先用 open 里的快照，没开的以普通文件安全读盘（同一个文件只读一次，超过 lspMaxBytes 不读）；
// 按（文件, 行）去重，最多 limit 处。
func resolveLSPLocations(locs []lsp.Location, enc lsp.Encoding, open map[string]lsp.Text, limit int) []lspTarget {
	type locKey struct {
		abs  string
		line int
	}
	texts := map[string]lsp.Text{}
	mappers := map[string]*lsp.PosMapper{}
	var out []lspTarget
	seen := map[locKey]bool{}
	for _, loc := range locs {
		abs, ok := loc.URI.Path()
		if !ok {
			continue
		}
		abs = filepath.Clean(abs)
		t, ok := texts[abs]
		if !ok {
			if ot, hasOpen := open[abs]; hasOpen {
				t = ot
			} else if f, fi, err := files.OpenRegular(abs); err == nil {
				if fi.Size() <= lspMaxBytes {
					if b, rerr := io.ReadAll(io.LimitReader(f, lspMaxBytes+1)); rerr == nil && len(b) <= lspMaxBytes && utf8.Valid(b) {
						t = lsp.TextOf(strings.ReplaceAll(string(b), "\r\n", "\n"))
					}
				}
				_ = f.Close()
			}
			texts[abs] = t
			if t != nil {
				mappers[abs] = lsp.NewPosMapper(t, enc)
			}
		}
		tg := lspTarget{abs: abs, pos: loc.Range.Start, line: loc.Range.Start.Line, col: loc.Range.Start.Character}
		if t != nil {
			_, tg.line, tg.col = mappers[abs].ToOffLineCol(loc.Range.Start)
			tg.text = clip(strings.TrimSpace(t.Slice(t.LineStart(tg.line), t.LineEnd(tg.line))), 160)
		}
		k := locKey{abs, tg.line}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, tg)
		if len(out) == limit {
			break
		}
	}
	return out
}

// lspTargets 把定义的位置读成行列（后台）：同一个文件只读一次，超过 lspMaxBytes 的不读（列按字符数近似）；去重，最多 lspMaxTargets 处。
func lspTargets(res lsp.Definition) []lspTarget {
	return resolveLSPLocations(res.Locations, res.Encoding, nil, lspMaxTargets)
}

// lspLocationItem 把一处解析好的定义或引用位置组装成命令面板项（落在仓库内写 仓库/路径:行，否则 ~/…:行）。
func (lm LSPMod) lspLocationItem(word string, hits []int, t lspTarget, isRef bool) PaletteItem {
	it := PaletteItem{Kind: ItemSymbol, Text: word, Hits: hits, Detail: t.text, Sym: outline.Var,
		jump: docs.Jump{Line: t.line, Col: t.col}, at: true, ref: isRef}
	if r, rel := lm.a.Ws.repoOfPath(t.abs); r != nil {
		it.repo, it.path, it.Loc = r, rel, r.Name+"/"+rel+":"+strconv.Itoa(t.line+1)
	} else {
		it.abs, it.Loc = t.abs, files.Tilde(t.abs)+":"+strconv.Itoa(t.line+1)
	}
	return it
}

// lspWordHits 返回 word 每个字节的下标，作为面板里的高亮命中位置。
func lspWordHits(word string) []int {
	hits := make([]int, len(word))
	for i := range word {
		hits[i] = i
	}
	return hits
}

// lspJump 跳到定义的结果（主线程）：开着的文件按缓冲区重新换算列（没存的改动也算）；一处直接开，几处开面板。
func (lm LSPMod) lspJump(d *docs.Doc, off int, ts []lspTarget, enc lsp.Encoding) {
	allDocs := lm.edTabs().AllDocs()
	for i, t := range ts {
		for _, od := range allDocs {
			if od.IsFile() && od.Abs == t.abs && od.Buf != nil && !od.Loading {
				snap := od.Buf.Snapshot()
				o := lsp.ToOff(snap, t.pos, enc)
				ts[i].line = snap.LineOf(o)
				ts[i].col = o - snap.LineStart(ts[i].line)
				break
			}
		}
	}
	word, _, _ := identAt(d.Buf, off)
	if len(ts) == 1 || word == "" {
		lm.lspOpenTarget(ts[0])
		return
	}
	sites := lm.definitions(word)
	hits := lspWordHits(word)
	items := make([]PaletteItem, 0, len(ts))
	for _, t := range ts {
		it := lm.lspLocationItem(word, hits, t, false)
		if i := slices.IndexFunc(sites, func(s defSite) bool { return s.abs == t.abs && s.line == t.line }); i >= 0 {
			it.Sym = sites[i].kind
			if sites[i].detail != "" {
				it.Detail = sites[i].detail
			}
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y PaletteItem) int { return cmp.Compare(lspNear(x, d), lspNear(y, d)) })
	lm.palette().OpenPalette("#" + word)
	lm.palette().showDefs(word, d, "", items, "")
}

// lspNear 是面板里的先后：这个文件的、同一个仓库的、别的仓库的、仓库外的。
func lspNear(it PaletteItem, d *docs.Doc) int {
	switch {
	case it.repo != nil && it.repo.Root == d.Root && it.path == d.Rel:
		return 0
	case it.repo != nil && it.repo.Root == d.Root:
		return 1
	case it.repo != nil:
		return 2
	}
	return 3
}

// lspOpenTarget 打开一处定义：仓库里的照常开（固定标签）；仓库外的（标准库、模块缓存）硬性只读打开（新开的标签才锁，
// 本来就开着的照旧），并提示一声。
func (lm LSPMod) lspOpenTarget(t lspTarget) {
	j := docs.Jump{Line: t.line, Col: t.col}
	if r, rel := lm.a.Ws.repoOfPath(t.abs); r != nil {
		lm.edOpen().OpenAt(r, rel, j, true)
		lm.win().RequestFocus(FocusEditor)
		return
	}
	lm.openLocked(t.abs, j)
}

// openLocked 只读打开仓库外的文件 abs 并跳到 j（跳到定义、面板里选的仓库外那一处）。
func (lm LSPMod) openLocked(abs string, j docs.Jump) {
	before := lm.edTabs().AllDocs()
	d := lm.edOpen().OpenPath(abs)
	if d == nil {
		return
	}
	if !slices.Contains(before, d) {
		d.Locked = true
		d.SetReadOnly(true)
		lm.a.Ws.Toast = i18n.Tf("%s 不在工作区的仓库里，只读打开", files.Tilde(abs))
	}
	lm.edOpen().jumpIn(d, j, false)
	lm.win().RequestFocus(FocusEditor)
}

// LSPHover 是语言服务器给 d 里 off 处的悬停提示：缓存里有（同一个缓冲区同一版同一个词）就返回；没有就发请求、返回 nil，
// 回来时还是最后要的那个词、标签和内容都没变才在主线程上调 then（then 为 nil 只进缓存，下次悬停用）。
// 设置关了悬停、服务器没就绪、不是名字的都返回 nil、不发请求。
func (lm LSPMod) LSPHover(d *docs.Doc, off int, then func(*Hover)) *Hover {
	lm.a.Ws.lsps.hoverWant = lspHoverKey{}
	if lm.a.W.Shared.Settings.NoHoverDef || !CanGoToDefinition(d) {
		return nil
	}
	reg := lm.lspReady(d)
	if reg == nil {
		return nil
	}
	word, from, _ := identAt(d.Buf, off)
	if word == "" {
		return nil
	}
	doc := lm.lspDoc(d, reg)
	key := lspHoverKey{buf: d.Buf, ver: doc.Version, from: from, reg: reg}
	lm.a.Ws.lsps.hoverWant = key
	for _, e := range lm.a.Ws.lsps.hovers {
		if e.key == key {
			return e.h
		}
	}
	if lm.a.Ws.lsps.hoverWait[key] {
		return nil
	}
	if lm.a.Ws.lsps.hoverWait == nil {
		lm.a.Ws.lsps.hoverWait = map[lspHoverKey]bool{}
	}
	lm.a.Ws.lsps.hoverWait[key] = true
	srv, ws, dgen, name := reg.srv, wsScope(lm.a), d.Gen.Count(), reg.name
	timeout := lm.a.W.Proc.LSPTimeout
	core.Go(ws, func(parent context.Context) (*Hover, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.Hover(ctx, doc, off)
		cancel()
		var h *Hover
		if err == nil {
			if code, doc := lspHoverText(res.Contents); code != "" || doc != "" {
				h = &Hover{Start: from, End: from + len(word), Code: code, Doc: doc, Source: name}
				if res.Start >= 0 && res.End > res.Start {
					h.Start, h.End = res.Start, res.End
				}
			}
		}
		return h, err
	}, func(h *Hover, err error) {
		if !ws.Alive() {
			return
		}
		delete(lm.a.Ws.lsps.hoverWait, key)
		if err != nil && !errors.Is(err, lsp.ErrUnsupported) {
			return // 超时、没就绪：不记，下次再问
		}
		lm.a.Ws.lsps.hovers = append(lm.a.Ws.lsps.hovers, lspHoverHit{key, h})
		if n := len(lm.a.Ws.lsps.hovers); n > lspHoverCache {
			lm.a.Ws.lsps.hovers = slices.Delete(lm.a.Ws.lsps.hovers, 0, n-lspHoverCache)
		}
		if then == nil || h == nil || lm.a.Ws.lsps.hoverWant != key || !d.Gen.Is(dgen) || d.Buf != key.buf || d.Buf.Version() != key.ver {
			return
		}
		then(h)
	})
	return nil
}

// 悬停内容里要去掉的 Markdown。
var (
	mdFence  = regexp.MustCompile("(?m)^[ \t]*(```|~~~)[^\n]*\n((?s:.*?))\n?[ \t]*(```|~~~)[ \t]*$")
	mdLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdAuto   = regexp.MustCompile(`<((?:https?|file)://[^>\s]+)>`)
	mdBold   = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	mdStar   = regexp.MustCompile(`(^|[^\w*])\*([^*\s][^*\n]*)\*`)
	mdUnder  = regexp.MustCompile(`(^|[^\w])_([^_\s][^_\n]*)_($|[^\w])`)
	mdTick   = regexp.MustCompile("`([^`\n]+)`")
	mdHead   = regexp.MustCompile(`(?m)^#{1,6}[ \t]+`)
	mdRule   = regexp.MustCompile(`(?m)^[ \t]*(?:-{3,}|\*{3,}|_{3,})[ \t]*$`)
	mdEscape = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+\\-.!|<>~])")
	mdBlank  = regexp.MustCompile(`\n{3,}`)
)

// lspHoverText 把服务器的悬停内容化成提示里的两段：第一个代码块是声明（Code，等宽字），别的是说明（Doc），去掉链接、强调这些标记；
// 两段一共不超过 lspHoverMax 字节。纯文本的整段算说明。
func lspHoverText(c lsp.MarkupContent) (code, doc string) {
	v := c.Value
	if strings.Contains(v, "\r\n") {
		v = strings.ReplaceAll(v, "\r\n", "\n")
	}
	if c.Kind != "markdown" {
		return "", clip(strings.TrimSpace(v), lspHoverMax)
	}
	if strings.Contains(v, "```") || strings.Contains(v, "~~~") {
		if m := mdFence.FindStringSubmatchIndex(v); m != nil {
			code = strings.TrimRight(v[m[4]:m[5]], " \t\n")
			v = v[:m[0]] + "\n" + v[m[1]:]
		}
		if strings.Contains(v, "```") || strings.Contains(v, "~~~") {
			v = mdFence.ReplaceAllString(v, "$2") // 别的代码块：留里面的字
		}
	}
	if strings.Contains(v, "](") {
		v = mdLink.ReplaceAllString(v, "$1")
	}
	if strings.Contains(v, "://") && strings.IndexByte(v, '<') >= 0 {
		v = mdAuto.ReplaceAllString(v, "$1")
	}
	if strings.Contains(v, "**") || strings.Contains(v, "__") {
		v = mdBold.ReplaceAllString(v, "$1$2")
	}
	if strings.IndexByte(v, '*') >= 0 {
		v = mdStar.ReplaceAllString(v, "$1$2")
	}
	if strings.IndexByte(v, '_') >= 0 {
		v = mdUnder.ReplaceAllString(v, "$1$2$3")
	}
	if strings.IndexByte(v, '`') >= 0 {
		v = mdTick.ReplaceAllString(v, "$1")
	}
	if strings.IndexByte(v, '#') >= 0 {
		v = mdHead.ReplaceAllString(v, "")
	}
	if strings.Contains(v, "---") || strings.Contains(v, "***") || strings.Contains(v, "___") {
		v = mdRule.ReplaceAllString(v, "")
	}
	if strings.IndexByte(v, '\\') >= 0 {
		v = mdEscape.ReplaceAllString(v, "$1")
	}
	if strings.Contains(v, "\n\n\n") {
		v = mdBlank.ReplaceAllString(v, "\n\n")
	}
	code = clip(code, lspHoverMax)
	doc = clip(strings.TrimSpace(v), lspHoverMax-len(code))
	return code, doc
}

// clip 把 s 截到 n 字节以内（按字符边界，截了的末尾加 …）。
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= len("…") {
		return ""
	}
	s = s[:n-len("…")]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

// LSPMod 是语言服务器模块：补全、悬停、跳转、重命名、格式化、符号、代码片段（168 个方法，原来挂在 App 上）。零值不能用：从 App.LSP() 拿。
type LSPMod struct{ a *App }

// LSP 是语言服务器模块：补全、悬停、跳转、重命名、格式化、符号、代码片段。
func (a *App) LSP() LSPMod { return LSPMod{a} }

// 语言服务模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// lspEdOpenDeps 是语言服务模块跳到定义、引用、诊断的位置用的编辑器模块方法。
type lspEdOpenDeps interface {
	OpenAt(r *Repo, rel string, j docs.Jump, pin bool) *docs.Doc
	OpenPath(abs string) *docs.Doc
	jumpIn(d *docs.Doc, j docs.Jump, same bool)
}

func (lm LSPMod) edOpen() lspEdOpenDeps { return lm.a.Ed() }

// lspEdTabsDeps 是语言服务模块看、写、关标签和放自己那种标签（多文件编辑的预览）用的编辑器模块方法。
type lspEdTabsDeps interface {
	AllDocs() []*docs.Doc
	CurrentDoc() *docs.Doc
	GroupOf(d *docs.Doc) *Group
	RemoveDoc(d *docs.Doc)
	WriteDoc(d *docs.Doc, tidy bool) error
	addDoc(d *docs.Doc, pin bool)
	askOverwrite(d *docs.Doc, write func()) bool
	reuse(k docs.Key, pin bool) *docs.Doc
}

func (lm LSPMod) edTabs() lspEdTabsDeps { return lm.a.Ed() }

// lspHistDeps 是语言服务模块用的历史模块方法。
type lspHistDeps interface {
	LocalHist() *history.Store
	keepsHistory(abs string) bool
	recordLocal(abs string, why string)
}

func (lm LSPMod) hist() lspHistDeps { return lm.a.Hist() }

// lspMDDeps 是语言服务模块用的 Markdown 模块方法。
type lspMDDeps interface {
	IndentOf(d *docs.Doc) (size int, tabs bool)
}

func (lm LSPMod) md() lspMDDeps { return lm.a.MD() }

// lspPaletteDeps 是语言服务模块用的命令面板模块方法。
type lspPaletteDeps interface {
	ClosePalette()
	OpenPalette(prefix string)
	defOrigin() (*docs.Doc, string)
	showDefs(word string, from *docs.Doc, qual string, items []PaletteItem, note string)
	symbolsChanged()
}

func (lm LSPMod) palette() lspPaletteDeps { return lm.a.Palette() }

// lspPaletteAskDeps 是语言服务模块借命令面板问用户（改名、代码操作）用的命令面板模块方法。
type lspPaletteAskDeps interface {
	actionBusy(ask *actionAsk, pick int, note string)
	askActions(ask *actionAsk, server string)
	askRename(ask *renameAsk, old, server string)
	askingActions(ask *actionAsk) bool
}

func (lm LSPMod) paletteAsk() lspPaletteAskDeps { return lm.a.Palette() }

// lspPrefsDeps 是语言服务模块用的设置模块方法。
type lspPrefsDeps interface {
	SettingsChanged()
}

func (lm LSPMod) prefs() lspPrefsDeps { return lm.a.Prefs() }

// lspProbDeps 是语言服务模块用的问题模块（子包 problems）方法。
type lspProbDeps interface {
	LSPAnchor(b *text.Buffer, server, root, rel string, rev docs.Revision, ds []text.Diagnostic)
	LSPDrop(server, root string, all bool)
	LSPDropCoveredLint(d *docs.Doc)
	LSPReplace(server, abs, root, rel string, ps []problems.Problem) bool
	ReleaseBuf(buf *text.Buffer)
}

func (lm LSPMod) probs() lspProbDeps { return lm.a.Probs() }

// lspReposDeps 是语言服务模块用的仓库模块方法。
type lspReposDeps interface {
	RefreshRepo(r *Repo, why string)
}

func (lm LSPMod) repos() lspReposDeps { return lm.a.Repos() }

// lspSearchDeps 是语言服务模块用的搜索模块方法。
type lspSearchDeps interface {
	findReferencesByName(d *docs.Doc, word string)
	noteRefactor(files []undoFile, open int) (big bool)
	openDocAt(root string, rel string) *docs.Doc
}

func (lm LSPMod) search() lspSearchDeps { return lm.a.Search() }

// lspSpaceDeps 是语言服务模块用的工作区模块方法。
type lspSpaceDeps interface {
	peers() []*App
	sharedLSPHub() *lspHub
}

func (lm LSPMod) space() lspSpaceDeps { return lm.a.Space() }

// lspTreeDeps 是语言服务模块用的文件树模块方法。
type lspTreeDeps interface {
	EnsureFiles(r *Repo)
}

func (lm LSPMod) tree() lspTreeDeps { return lm.a.Tree() }

// lspWinDeps 是语言服务模块用的窗口模块方法。
type lspWinDeps interface {
	RequestFocus(to FocusTarget)
	ToggleArea(area *bool)
}

func (lm LSPMod) win() lspWinDeps { return lm.a.Win() }
