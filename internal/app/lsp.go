package app

import (
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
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

	// 补全、签名、符号（lspcomplete.go、lspsig.go、lspsym.go）
	ticks   map[*docs.Doc]*lspTick // LSPTick 上一帧看到的版本、光标、长度：认出这一帧是不是打字
	compl   lspCompl               // 补全：在等的请求、合并好的那批
	sig     lspSig                 // 签名帮助
	outline map[*text.Buffer]*lspOutline
	wsym    lspWsym     // 命令面板 # 的工作区符号
	refSeq  core.Latest // 查找引用的请求号：只认最后一次

	// 写操作（lspedit.go、lsprename.go、lspaction.go）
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
	all, mem := h.m.Status(), lm.a.W.Proc.lastLSPMem()
	var out []LSPServerInfo
	for _, en := range lm.lspKnown() {
		if en.in.Err == "" { // 自定义的填得不对（Clamp 过的设置里不会有）的只说错在哪
			en.in.addProcs(all, mem)
			if en.in.Err == "" && en.in.State == lsp.Idle && h.missing[en.in.Name] {
				en.in.State = lsp.Missing
			}
			en.in.Taken = lm.lspTaken(en)
			en.in.AllTaken = len(en.in.Exts) > 0 && len(en.in.Taken) == len(en.in.Exts)
		}
		out = append(out, en.in)
	}
	h.info, h.infoAt, h.infoSet, h.dirty = out, time.Now(), lm.a.Ws.lsps.set, false
	return out
}

// lspKnownServer 是内置表或设置里的一个服务器：in 先只有设置定的那些字段，sp 是生效的样子（开着时和集合里的一样），
// 自定义的填得不对时为零。
type lspKnownServer struct {
	in LSPServerInfo
	sp lsp.Spec
}

// lspKnown 列内置的（按内置表的顺序）和自定义的（按名字）。
func (lm LSPMod) lspKnown() []lspKnownServer {
	set := lm.a.W.Shared.Settings.LangServers
	var list []lspKnownServer
	for _, sp := range lm.a.W.Proc.LSPSpecs() {
		e := set[sp.Name]
		c := strings.Fields(e.Cmd)
		if len(c) > 0 {
			sp.Cmd = c
		}
		list = append(list, lspKnownServer{LSPServerInfo{Name: sp.Name, Langs: slices.Clone(sp.Langs), On: e.On, State: lsp.Idle,
			Cmd: strings.Join(sp.Cmd, " "), CmdSet: len(c) > 0, Exts: slices.Sorted(maps.Keys(sp.LangIDs)),
			Install: sp.Install, Extra: sp.Extra}, sp})
	}
	for _, name := range slices.Sorted(maps.Keys(set)) {
		e := set[name]
		if !workspace.IsCustomServer(name, e) {
			continue
		}
		in := LSPServerInfo{Name: name, On: e.On, State: lsp.Idle, Cmd: strings.Join(strings.Fields(e.Cmd), " "), Custom: true,
			Exts: slices.Clone(e.Exts), LangID: e.LangID}
		sp, err := lsp.CustomSpec(e.Custom(name))
		if err != nil {
			in.Err, in.State, sp = LSPCustomErrorText(err), lsp.Failed, lsp.Spec{}
		}
		list = append(list, lspKnownServer{in, sp})
	}
	return list
}

// addProcs 从 all 里挑出它的进程填上；State、Pid 这些取最"活"的那个的。
func (in *LSPServerInfo) addProcs(all []lsp.Status, mem map[int]LSPMem) {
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
}

// lspTaken 是 en 的扩展名里归别的服务器管的：在生效的集合里（关着的当它开着）按 lsp.Resolve 挑；附加的不归谁管。
func (lm LSPMod) lspTaken(en lspKnownServer) (out []LSPTaken) {
	if en.in.Extra {
		return nil
	}
	specs := lm.a.Ws.lsps.specs
	if !lspHasSpec(specs, en.sp) {
		specs = append(slices.Clone(specs), en.sp)
	}
	for _, ext := range en.in.Exts {
		if by, ok := lsp.Resolve(specs, "f"+ext); ok && by.Name != en.in.Name {
			out = append(out, LSPTaken{Ext: ext, By: by.Name})
		}
	}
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

// lspEdFilesDeps 是语言服务模块存文件、格式化用的编辑器模块方法：Diff 里改着、没开成标签的文件也算。
type lspEdFilesDeps interface {
	LiveDocs() []*docs.Doc
	live(d *docs.Doc) bool
}

func (lm LSPMod) edFiles() lspEdFilesDeps { return lm.a.Ed() }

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
	recorded(abs, why string, write func() error) error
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
