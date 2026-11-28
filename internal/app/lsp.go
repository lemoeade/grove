package app

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件把语言服务器（internal/lsp）接进来：设置里开了的语言（Settings.LangServers，默认都关），跳到定义、悬停、
// 问题先问语言服务器，没开、没装、没就绪、出错、超时都退回按名字找的老路（definition.go、hover.go、lint.go）。
//
// 整个进程一个 lsp.Manager（Windows 持有，没有注册表时每个 App 自己一个），窗口是它的 owner：
//   - 文档同步：SyncLSP 每帧跟着 SyncProblems 跑，只看指针和版本；看得见的标签、语言开着才 Ensure / Open，
//     改了发整份文本（Manager 防抖），存盘发 didSave（refreshSaved），标签关了、缓冲区换了 Close。按 *editor.Buffer 登记。
//     不登记的：编码会丢字的（Lossy、Broken）、不是 UTF-8 的、大文件、十六进制、本地历史那一份、超过 lspMaxBytes、没有路径的。
//   - 跳到定义：服务器就绪时先问它（LSPTimeout），回来时工作区、标签、内容、光标都没变才用；一处直接开，几处开面板，
//     出错、空、超时走按名字找。仓库外的位置（标准库、模块缓存）硬性只读打开（docs.Doc.Locked）。
//   - 悬停：LSPHover 有缓存直接给，没有就发请求，回来时还是那个标签那一版那个词才交给界面（ged 的提示原地换掉）。
//   - 问题：服务器报的诊断按 lintSet{仓库, "lsp:"+服务器名} 存，和检查命令的混在一个面板里（同一行同一句的去重）。
//     服务器停了、重启、崩了时清掉。
//
// 后台回调（Manager 的 Sub、请求的 goroutine）只经登记时捕获的 a.Update 回主线程，回来先认 lsps.gen（换工作区加一）。

// LSPOptions 建 Manager 用的选项；nil 是真的：exec 起进程、按 Shell 设置跑登录 shell 取环境。
// 测试换成假服务器和假环境（TestMain 里先放一个什么都起不来的），不起真的语言服务器、不跑用户的登录 shell。
var LSPOptions func() lsp.Options

// lspSpecs 是内置的服务器表（测试换成 Folders 为 false 的量"每个根一个进程"）。
var lspSpecs = lsp.Specs

// LSPTimeout 是跳到定义、悬停等语言服务器回复的时限：过了走按名字找（测试改短）。
var LSPTimeout = 1500 * time.Millisecond

const (
	lspMaxBytes   = 2 << 20 // 超过的文件不交给语言服务器（编辑器里的和要读的目标文件都是）
	lspMaxPerSrv  = 10000   // 一个服务器的问题最多留这么多（一个文件 1000 条 Manager 已经截了）
	lspHoverCache = 16      // 悬停缓存几条
	lspHoverMax   = 4 << 10 // 悬停内容最多这么多字节
	lspMaxTargets = 50      // 跳到定义最多列这么多处
)

// lspHub 是一个 Manager 和跟着它的东西（所有窗口共用，都在主线程上碰）。
type lspHub struct {
	m       *lsp.Manager
	applied map[string]workspace.LangServer // 已经套到 Manager 上的设置（开关、命令）：哪个窗口先看到变了谁套，别的窗口再看是一样的
	idle    int                             // 已经套上的空闲分钟数
	missing map[string]bool                 // 这次运行里提示过找不到的服务器（每种只在输出栏记一次，重启、再打开也不再记）
	stopped bool                            // 退出前 StopAll 过了

	info    []LSPServerInfo // LSPServers 的缓存：状态变了（dirty）或过了一秒重算
	infoAt  time.Time
	infoSet int
	dirty   bool
}

func newLSPHub(s workspace.Settings) *lspHub {
	o := lsp.Options{Shell: s.Shell}
	if LSPOptions != nil {
		o = LSPOptions()
	}
	if o.Idle == 0 && s.LSPIdle > 0 {
		o.Idle = time.Duration(s.LSPIdle) * time.Minute
	}
	return &lspHub{m: lsp.NewManager(o), applied: maps.Clone(s.LangServers), idle: s.LSPIdle, missing: map[string]bool{}, dirty: true}
}

// apply 把设置里的开关和空闲时长套到 Manager 上（和上次套的比，没变什么都不做）：关了的停掉，开了的重启（清掉停止、找不到的状态）。
// 改了命令的不在这里：各窗口重新登记（lspResync），旧命令的进程没人要了自己空闲关掉。
func (h *lspHub) apply(s *workspace.Settings) {
	for _, sp := range lspSpecs() {
		cur, prev := s.LangServers[sp.Name], h.applied[sp.Name]
		switch {
		case prev.On && !cur.On:
			h.m.Stop(sp.Name)
		case cur.On && !prev.On:
			h.m.Restart(sp.Name)
		}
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
	own     *lspHub // 没有注册表（测试、New 之后还没进 Windows）时自己的
	gen     int     // 换工作区加一：之前发出去的回调认出自己过期了
	subbed  bool    // 已经 Subscribe 了
	docs    map[*editor.Buffer]*lspReg
	setPtr  uintptr                         // 上次看的 Settings.LangServers 那张表（换了表就是设置变了）
	set     int                             // 设置变一次加一：登记按它重新判断
	applied map[string]workspace.LangServer // 这个窗口上次按着登记的设置
	idle    int
	swept   time.Time // 上次清掉没有标签的登记

	defSeq    int // 跳到定义的请求号：只认最后一次
	hovers    []lspHoverHit
	hoverWait map[lspHoverKey]bool
	hoverWant lspHoverKey // 最后一次要的悬停：回来的不是它就只进缓存

	// 第 2 期（lspcomplete.go、lspsig.go、lspsym.go）
	ticks   map[*docs.Doc]*lspTick // LSPTick 上一帧看到的版本、光标、长度：认出这一帧是不是打字
	compl   lspCompl               // 补全：在等的请求、合并好的那批
	sig     lspSig                 // 签名帮助
	outline map[*editor.Buffer]*lspOutline
	wsym    lspWsym // 命令面板 # 的工作区符号
	refSeq  int     // 查找引用的请求号：只认最后一次

	// 第 3 期（lspedit.go、lsprename.go、lspaction.go）
	edit lspEdit // 改名、代码操作：等用户按“应用”的预览、在等的命令
}

// lspReg 是一个缓冲区的登记；srv 为 nil 是判断过不交给语言服务器（记下来免得每帧重算）。
type lspReg struct {
	srv        *lsp.Server
	name, cmd  string // 服务器名、命令（空格连起来）：设置改了按它认要不要重新登记
	path, root string
	ver        uint64
	set        int
	lang       *editor.Language
}

type lspHoverKey struct {
	buf  *editor.Buffer
	ver  uint64
	from int
}

type lspHoverHit struct {
	key lspHoverKey
	h   *Hover // nil 是服务器说这里没有
}

// lspHub 是这个窗口用的 Manager 那一套。
func (a *App) lspHub() *lspHub {
	if w := a.Windows; w != nil {
		if w.lspHub == nil {
			w.lspHub = newLSPHub(a.St.Settings)
		}
		return w.lspHub
	}
	if a.lsps.own == nil {
		a.lsps.own = newLSPHub(a.St.Settings)
	}
	return a.lsps.own
}

// lsp 是这个窗口用的 Manager。
func (a *App) lsp() *lsp.Manager { return a.lspHub().m }

// LSPManager 是这个窗口用的 Manager（设置页、状态栏要更细的状态时读 Status）。
func (a *App) LSPManager() *lsp.Manager { return a.lsp() }

// lspSpec 是名为 name 的内置服务器，命令换成设置里填的（有的话）。
func (a *App) lspSpec(name string) (lsp.Spec, bool) {
	for _, sp := range lspSpecs() {
		if sp.Name == name {
			if c := strings.Fields(a.St.Settings.LangServers[name].Cmd); len(c) > 0 {
				sp.Cmd = c
			}
			return sp, true
		}
	}
	return lsp.Spec{}, false
}

// lspSpecOf 是管 d 的服务器（语言开着、d 能交给语言服务器时）。
func (a *App) lspSpecOf(d *docs.Doc) (lsp.Spec, bool) {
	if !lspEligible(d) || d.Root != "" && a.RepoFor(d.Root) == nil {
		return lsp.Spec{}, false
	}
	lang := langName(d)
	for _, sp := range lspSpecs() {
		if !slices.Contains(sp.Langs, lang) || !sp.Handles(d.Abs) || !a.St.Settings.LangServers[sp.Name].On {
			continue
		}
		return a.lspSpec(sp.Name)
	}
	return lsp.Spec{}, false
}

// lspEligible 是 d 能交给语言服务器：读好了的磁盘文件，UTF-8、不丢字，不是大文件、十六进制、本地历史的那一份，不超过 lspMaxBytes。
// 硬性只读打开的（Locked，跳到仓库外的定义）也算：接着在里面跳。
func lspEligible(d *docs.Doc) bool {
	if d == nil || d.Kind != docs.File || d.Buf == nil || d.Loading || d.Abs == "" || d.Big || d.Hex || d.Lossy || d.Broken || d.Snapshot != 0 {
		return false
	}
	if d.Enc.Family() != docs.UTF8 || !d.Editable() && !d.Locked {
		return false
	}
	return d.Buf.Len() <= lspMaxBytes
}

// lspSubscribe 第一次用时登记回调：诊断和状态变化都转回主线程，回来时认 gen。
func (a *App) lspSubscribe() {
	if a.lsps.subbed {
		return
	}
	a.lsps.subbed = true
	up, gen := a.Update, a.lsps.gen
	a.lsp().Subscribe(a, lsp.Sub{
		Diagnostics: func(ev lsp.Diagnostics) {
			ps := lspProblems(ev) // 换算行列在后台做（1000 条，长行）
			up(func() {
				if a.lsps.gen == gen {
					a.lspDiagnostics(ev, ps)
				}
			})
		},
		Changed: func(st lsp.Status) {
			up(func() {
				if a.lsps.gen == gen {
					a.lspChanged(st)
				}
			})
		},
		ApplyEdit: func(req *lsp.ApplyEditRequest) {
			up(func() {
				if a.lsps.gen != gen {
					req.Reply(false, "窗口换了工作区")
					return
				}
				a.lspApplyEdit(req)
			})
		},
	})
}

// SyncLSP 把 d 交给语言服务器（每帧，跟着 SyncProblems）：登记过、版本没变的什么都不做；语言开着、能交的第一次看见时
// Ensure + Open，改了 Change（整份文本，Manager 防抖），不该交了 Close。
func (a *App) SyncLSP(d *docs.Doc) {
	if d == nil || d.Buf == nil || d.Kind != docs.File {
		return
	}
	a.lspCheckSettings()
	reg := a.lsps.docs[d.Buf]
	if reg != nil && reg.set == a.lsps.set && reg.ver == d.Buf.Version() && reg.lang == d.Buf.Language() && (reg.srv == nil || reg.path == d.Abs) {
		a.lspSweep()
		return
	}
	a.lspRegister(d, reg)
	a.lspSweep()
}

// lspRegister 是 SyncLSP 的慢路：重新判断 d 该不该交、交给哪个，登记或发改动。
func (a *App) lspRegister(d *docs.Doc, reg *lspReg) {
	ver := d.Buf.Version()
	sp, ok := a.lspSpecOf(d)
	if d.Loading { // 还在读：先不判断，读好了再来
		return
	}
	if !ok {
		if reg != nil && reg.srv != nil {
			reg.srv.Close(d.Buf, reg.path)
		}
		if a.lsps.docs == nil {
			a.lsps.docs = map[*editor.Buffer]*lspReg{}
		}
		a.lsps.docs[d.Buf] = &lspReg{ver: ver, set: a.lsps.set, lang: d.Buf.Language(), path: d.Abs}
		return
	}
	cmd := strings.Join(sp.Cmd, " ")
	if reg != nil && reg.srv != nil && reg.name == sp.Name && reg.cmd == cmd && reg.path == d.Abs && reg.root == d.Root {
		if reg.ver != ver {
			reg.srv.Change(a.lspDoc(d, reg))
		}
		reg.ver, reg.set, reg.lang = ver, a.lsps.set, d.Buf.Language()
		return
	}
	if reg != nil && reg.srv != nil {
		reg.srv.Close(d.Buf, reg.path)
	}
	a.lspSubscribe()
	srv := a.lsp().Ensure(a, sp, d.Root)
	n := &lspReg{srv: srv, name: sp.Name, cmd: cmd, path: d.Abs, root: d.Root, ver: ver, set: a.lsps.set, lang: d.Buf.Language()}
	if a.lsps.docs == nil {
		a.lsps.docs = map[*editor.Buffer]*lspReg{}
	}
	a.lsps.docs[d.Buf] = n
	srv.Open(a.lspDoc(d, n))
}

// lspDoc 是 d 现在的样子（快照，后台 goroutine 里也能读）。
func (a *App) lspDoc(d *docs.Doc, reg *lspReg) lsp.Doc {
	snap := d.Buf.Snapshot()
	return lsp.Doc{Owner: a, Holder: d.Buf, Path: reg.path, Root: reg.root, Version: snap.Version(), Text: snap}
}

// lspSweep 至多一秒一次：关掉已经没有标签拿着的缓冲区的登记（预览标签被顶掉、重读换了缓冲区）。
func (a *App) lspSweep() {
	if len(a.lsps.docs) == 0 {
		return
	}
	now := time.Now()
	if now.Sub(a.lsps.swept) < time.Second {
		return
	}
	a.lsps.swept = now
	live := map[*editor.Buffer]bool{}
	for _, d := range a.AllDocs() {
		if d.Buf != nil {
			live[d.Buf] = true
		}
	}
	for b, reg := range a.lsps.docs {
		if !live[b] {
			if reg.srv != nil {
				reg.srv.Close(b, reg.path)
			}
			delete(a.lsps.docs, b)
		}
	}
	a.lspSweepTicks(live)
}

// lspRelease 是标签 d 关了（RemoveDoc）：没有别的标签拿着它的缓冲区就去掉登记（服务器收到 didClose）。
func (a *App) lspRelease(d *docs.Doc) {
	b := d.Buf
	reg := a.lsps.docs[b]
	if b == nil || reg == nil {
		return
	}
	for _, o := range a.AllDocs() {
		if o != d && o.Buf == b {
			return
		}
	}
	if reg.srv != nil {
		reg.srv.Close(b, reg.path)
	}
	delete(a.lsps.docs, b)
}

// lspSaved 是 d 存好了（refreshSaved）：先把没发的改动发出去，服务器要的话发 didSave。
func (a *App) lspSaved(d *docs.Doc) {
	if d.Buf == nil {
		return
	}
	if reg := a.lsps.docs[d.Buf]; reg != nil && reg.srv != nil {
		reg.ver = d.Buf.Version()
		reg.srv.Save(a.lspDoc(d, reg))
	}
}

// lspDetach 是窗口关了、换工作区（Close）：退订，关掉它登记的文档、去掉只有它要的根。
func (a *App) lspDetach() {
	if a.lsps.subbed || len(a.lsps.docs) > 0 {
		a.lsp().Detach(a)
	}
	a.lsps.docs, a.lsps.subbed = nil, false
	a.lsps.hovers, a.lsps.hoverWait, a.lsps.hoverWant = nil, nil, lspHoverKey{}
	a.lspCancelCompl()
	a.lspCloseSig()
	a.lspCancelWsym()
	a.lsps.ticks, a.lsps.outline = nil, nil
	a.lsps.refSeq++
	a.cancelRefactor("窗口换了工作区")
	a.lsps.edit.cmdWait = 0
	a.lsps.edit.seq++
}

// lspDropRoot 是仓库 root 移出了列表（removeRepo）：关掉这个窗口在它下面登记的文档、去掉这个根（问题由 dropProblems 拿掉）。
func (a *App) lspDropRoot(root string) {
	if !a.lsps.subbed && len(a.lsps.docs) == 0 {
		return
	}
	a.lsp().DropRoot(a, root)
	for b, reg := range a.lsps.docs {
		if reg.root == root {
			delete(a.lsps.docs, b)
		}
	}
}

// lspCheckSettings 看设置里的语言服务器变没变（换了表、改了空闲时长）：变了先套到 Manager 上（apply，只套一次），
// 再按新设置重新登记这个窗口的文档（lspResync）。设置改的时候要换一张新表，不要原地改（clampLangServers、LSPToggle 都是新表）。
func (a *App) lspCheckSettings() {
	s := &a.St.Settings
	p := reflect.ValueOf(s.LangServers).Pointer()
	if p == a.lsps.setPtr && s.LSPIdle == a.lsps.idle && a.lsps.set > 0 {
		return
	}
	first := a.lsps.set == 0
	a.lsps.setPtr, a.lsps.idle = p, s.LSPIdle
	a.lsps.set++
	h := a.lspHub()
	if !maps.Equal(h.applied, s.LangServers) || h.idle != s.LSPIdle {
		h.apply(s)
	}
	if !first {
		a.lspResync()
	}
	a.lsps.applied = maps.Clone(s.LangServers)
}

// lspResync 按新设置整理这个窗口的登记：关掉的语言去掉登记、清掉它的问题；改了命令的整个窗口重新登记（Detach 之后下一帧
// SyncLSP 按新命令建新的服务器，旧命令的进程没人要了空闲关掉）。
func (a *App) lspResync() {
	cur, prev := a.St.Settings.LangServers, a.lsps.applied
	redo := false
	for _, sp := range lspSpecs() {
		c, p := cur[sp.Name], prev[sp.Name]
		switch {
		case !c.On && p.On:
			for b, reg := range a.lsps.docs {
				if reg.srv != nil && reg.name == sp.Name {
					reg.srv.Close(b, reg.path)
					delete(a.lsps.docs, b)
				}
			}
			a.lspClear(sp.Name, "", true)
		case c.On && p.On && strings.TrimSpace(c.Cmd) != strings.TrimSpace(p.Cmd):
			redo = true
			a.lspClear(sp.Name, "", true)
		}
	}
	if redo {
		a.lspDetach()
	}
	a.lsps.hovers = nil
}

// ---- 状态 ----

// LSPServerInfo 是一个内置语言服务器给设置页、状态栏看的样子。
type LSPServerInfo struct {
	Name    string    // gopls
	Langs   []string  // 服务的语言（编辑器的语言名）
	On      bool      // 设置里开着
	Cmd     string    // 生效的命令（设置里填的，没填是内置的）
	Custom  bool      // 设置里填了命令
	State   lsp.State // 几个根各一个进程时取最"活"的那个（Ready > Starting > Failed > …）；还没起过是 Idle
	Pid     int       // 在跑的进程号（没在跑为 0）
	Folders int       // 管着几个仓库根
	Docs    int       // 登记了几个文件
	Err     string    // 最近一次失败的原因（找不到时是那句话）
	Install string    // 安装命令（找不到时给用户看；Grove 自己不装）
	Log     string    // stderr 和服务器日志的最后一段
	// Progress 是代表的那个进程现在的进度（"Setting up workspace: Loading packages..."），没有为空
	Progress string
	// Watching 是代表的那个进程注册要看的文件 glob 个数（0 是不看，文件变化不发给它）
	Watching int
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

// LSPServers 是所有内置语言服务器的状态，按内置表的顺序。便宜：缓存着，状态变了或过了一秒才重算；只在主线程上调。
func (a *App) LSPServers() []LSPServerInfo {
	a.lspCheckSettings()
	h := a.lspHub()
	if !h.dirty && h.infoSet == a.lsps.set && time.Since(h.infoAt) < time.Second && h.info != nil {
		return h.info
	}
	all := h.m.Status()
	var out []LSPServerInfo
	for _, base := range lspSpecs() {
		sp, _ := a.lspSpec(base.Name)
		set := a.St.Settings.LangServers[base.Name]
		in := LSPServerInfo{Name: base.Name, Langs: slices.Clone(base.Langs), On: set.On, Cmd: strings.Join(sp.Cmd, " "),
			Custom: strings.TrimSpace(set.Cmd) != "", State: lsp.Idle, Install: base.Install}
		rank := 99
		for _, st := range all {
			if st.Name != base.Name || strings.Join(st.Cmd, " ") != in.Cmd {
				continue
			}
			in.Folders += len(st.Folders)
			in.Docs += st.Docs
			if r := stateRank(st.State); r < rank {
				rank, in.State, in.Pid, in.Log = r, st.State, st.Pid, st.Stderr
				in.Progress, in.Watching = st.Progress, st.Watching
				in.Err = ""
				if st.Err != nil {
					in.Err = st.Err.Error()
				}
			}
		}
		if in.Err == "" && in.State == lsp.Idle && h.missing[base.Name] {
			in.State = lsp.Missing
		}
		out = append(out, in)
	}
	h.info, h.infoAt, h.infoSet, h.dirty = out, time.Now(), a.lsps.set, false
	return out
}

// LSPStatus 是当前标签的语言的语言服务器；ok 为 false 是当前标签没有能管它的内置服务器（不是代码文件、语言没有内置的）。
// On 为 false 是有但没开。
func (a *App) LSPStatus() (info LSPServerInfo, ok bool) {
	d := a.CurrentDoc()
	if d == nil || d.Kind != docs.File || d.Buf == nil || d.Abs == "" {
		return LSPServerInfo{}, false
	}
	lang := langName(d)
	for _, in := range a.LSPServers() {
		if slices.Contains(in.Langs, lang) {
			return in, true
		}
	}
	return LSPServerInfo{}, false
}

// LSPOn 是设置里开着名为 name 的语言服务器。
func (a *App) LSPOn(name string) bool { return a.St.Settings.LangServers[name].On }

// LSPToggle 开 / 关名为 name 的语言服务器（设置里那一项，存进 state.json，所有窗口跟着）。
func (a *App) LSPToggle(name string) {
	if _, ok := a.lspSpec(name); !ok {
		return
	}
	s := &a.St.Settings
	m := maps.Clone(s.LangServers)
	if m == nil {
		m = map[string]workspace.LangServer{}
	}
	e := m[name]
	e.On = !e.On
	if e == (workspace.LangServer{}) {
		delete(m, name)
	} else {
		m[name] = e
	}
	if len(m) == 0 {
		m = nil
	}
	s.LangServers = m
	a.SettingsChanged()
	if e.On {
		a.Toast = i18n.Tf("已启用 %s", name)
	} else {
		a.Toast = i18n.Tf("已停用 %s", name)
	}
}

// lspToggle 是命令面板里开 / 关一个内置语言服务器的命令（勾着的是开着）。
func lspToggle(name, title string) *Command {
	return &Command{ID: "lsp.toggle." + name, Title: title, Context: Editor,
		Checked: func(a *App) bool { return a.LSPOn(name) }, Run: func(a *App) { a.LSPToggle(name) }}
}

// LSPRestart 重启名为 name 的语言服务器（空是所有开着的）：清掉崩溃计数、停止和找不到的状态，重新取登录环境（装好了就找得到）。
func (a *App) LSPRestart(name string) {
	h := a.lspHub()
	n := 0
	for _, sp := range lspSpecs() {
		if name == sp.Name || name == "" && a.LSPOn(sp.Name) {
			a.lspClear(sp.Name, "", true)
			h.m.Restart(sp.Name)
			n++
		}
	}
	h.stopped, h.dirty = false, true
	switch {
	case n == 0:
		a.Toast = i18n.T("没有开着的语言服务器（设置里开）")
	case name != "":
		a.Toast = i18n.Tf("正在重启 %s…", name)
	default:
		a.Toast = i18n.T("正在重启语言服务器…")
	}
}

// LSPStop 停掉名为 name 的语言服务器（空是所有的），到重启之前不再起；跳到定义、悬停退回按名字找。
func (a *App) LSPStop(name string) {
	h := a.lspHub()
	for _, sp := range lspSpecs() {
		if name == "" || name == sp.Name {
			h.m.Stop(sp.Name)
			a.lspClear(sp.Name, "", true)
		}
	}
	h.dirty = true
	a.Toast = i18n.T("已停止语言服务器")
}

// ShowLSPLog 把每个起过的语言服务器的 stderr 和日志的最后一段记进输出栏，打开底栏的输出页。
func (a *App) ShowLSPLog() {
	n := 0
	for _, st := range a.lsp().Status() {
		text := strings.TrimSpace(st.Stderr)
		if st.Err != nil {
			text = strings.TrimSpace(st.Err.Error() + "\n" + text)
		}
		if text == "" {
			text = i18n.T("（没有输出）")
		}
		title := i18n.Tf("语言服务器日志 · %s", st.Name)
		if st.Root != "" {
			title += " · " + tildePath(st.Root)
		}
		a.Log(nil, title+" · "+st.State.String(), text, false)
		n++
	}
	if n == 0 {
		a.Toast = i18n.T("还没有起过语言服务器")
		return
	}
	a.BottomTab = BottomOutput
	if !a.St.BottomBar {
		a.ToggleArea(&a.St.BottomBar)
	}
}

// lspChanged 是某个服务器的状态变了（主线程）：找不到的在输出栏记一次；停了、重启、崩了、找不到的清掉它的问题。
func (a *App) lspChanged(st lsp.Status) {
	h := a.lspHub()
	h.dirty = true
	switch st.State {
	case lsp.Missing:
		if !h.missing[st.Name] {
			h.missing[st.Name] = true
			text := ""
			if st.Err != nil {
				text = st.Err.Error()
			}
			if sp, ok := a.lspSpec(st.Name); ok && sp.Install != "" {
				text += "\n" + i18n.Tf("安装：%s", sp.Install)
			}
			text += "\n" + i18n.T("装好后在命令面板里运行“重启语言服务器”；在那之前跳到定义、悬停按名字找")
			a.Log(nil, i18n.Tf("找不到语言服务器 %s", st.Name), strings.TrimSpace(text), false)
		}
		a.lspClear(st.Name, st.Root, false)
	case lsp.Stopped, lsp.Failed, lsp.Disabled, lsp.Starting:
		a.lspClear(st.Name, st.Root, false)
	}
}

// lspClear 拿掉服务器 name 报的问题；root 不为空时只拿这个仓库的（每个根一个进程的那种），all 为 true 时不管 root。
func (a *App) lspClear(name, root string, all bool) {
	p := &a.Probs
	lang := "lsp:" + name
	abs := map[string]bool{}
	for s, ps := range p.sets {
		if s.lang != lang || !all && root != "" && s.root != root {
			continue
		}
		for _, q := range ps {
			abs[q.Abs()] = true
		}
		delete(p.sets, s)
	}
	if len(abs) > 0 {
		a.touchProblems(abs)
	}
}

// ---- 问题 ----

// lspProblems 把一次诊断换成问题（后台）：有对着的文本时按它换算成字节行列，没有（服务器自己从磁盘读的文件）时
// 行照用、列按字符数近似（UTF-8 时就是字节）。Root、Rel 回主线程再填。
func lspProblems(ev lsp.Diagnostics) []Problem {
	if len(ev.Items) == 0 {
		return nil
	}
	ps := make([]Problem, 0, len(ev.Items))
	at := func(p lsp.Position) (line, col int) {
		if ev.Text == nil {
			return p.Line + 1, p.Character + 1
		}
		off := lsp.ToOff(ev.Text, p, ev.Encoding)
		l := ev.Text.LineOf(off)
		return l + 1, off - ev.Text.LineStart(l) + 1
	}
	for _, it := range ev.Items {
		q := Problem{Sev: lspSeverity(it.Severity), Msg: strings.TrimSpace(it.Message), Source: ev.Server}
		q.Line, q.Col = at(it.Range.Start)
		q.EndLine, q.EndCol = at(it.Range.End)
		if q.EndLine < q.Line || q.EndLine == q.Line && q.EndCol <= q.Col {
			q.EndLine, q.EndCol = 0, 0 // 空范围：按标识符尾算
		}
		ps = append(ps, q)
	}
	return ps
}

// lspSeverity 是协议里的级别（1 错误、2 警告、3 信息、4 提示，没写算错误）。
func lspSeverity(s int) editor.Severity {
	switch s {
	case 2:
		return editor.SeverityWarning
	case 3:
		return editor.SeverityInfo
	case 4:
		return editor.SeverityHint
	}
	return editor.SeverityError
}

// lspDiagnostics 换掉一个文件里服务器 ev.Server 报的问题（主线程）。对着的是这个窗口的缓冲区时，按服务器算的那一版
// 记下锚点，编辑器沿之后的编辑挪过来。
func (a *App) lspDiagnostics(ev lsp.Diagnostics, ps []Problem) {
	if ev.Path == "" {
		return
	}
	if len(ps) > 0 && !a.LSPOn(ev.Server) {
		return // 关掉之后才到的
	}
	abs := filepath.Clean(ev.Path)
	root, rel := "", filepath.ToSlash(abs)
	if r, rr := a.repoOfPath(abs); r != nil {
		root, rel = r.Root, rr
	}
	p := &a.Probs
	set := lintSet{root, "lsp:" + ev.Server}
	keep := slices.DeleteFunc(slices.Clone(p.sets[set]), func(q Problem) bool { return q.Rel == rel })
	if len(keep) == len(p.sets[set]) && len(ps) == 0 {
		return // 本来就没有
	}
	n := 0
	for s, qs := range p.sets {
		if s.lang == set.lang && s != set {
			n += len(qs)
		}
	}
	room := max(lspMaxPerSrv-n-len(keep), 0)
	if len(ps) > room {
		ps = ps[:room]
	}
	for i := range ps {
		ps[i].Root, ps[i].Rel = root, rel
	}
	if p.sets == nil {
		p.sets = map[lintSet][]Problem{}
	}
	if all := append(keep, ps...); len(all) > 0 {
		p.sets[set] = all
	} else {
		delete(p.sets, set)
	}
	a.touchProblems(map[string]bool{abs: true})
	if b, ok := ev.Holder.(*editor.Buffer); ok && ev.Text != nil && a.lsps.docs[b] != nil {
		if s, ok := ev.Text.(interface{ String() string }); ok {
			p.anchors[b] = lintAnchor{ev.Version, diagnosticsIn(s.String(), a.problemsOf(abs))}
		}
	}
}

// normMsg 是比较问题用的信息：小写、空白并成一个。
func normMsg(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

// sameMsg 是两句信息算同一个问题：一样，或者短的那句（至少 8 个字节）是长的那句的一部分（"vet: "、"error TS2304: " 这种前缀）。
func sameMsg(x, y string) bool {
	if x == y {
		return true
	}
	if len(x) > len(y) {
		x, y = y, x
	}
	return len(x) >= 8 && strings.Contains(y, x)
}

// dedupeLSP 去掉检查命令报的、语言服务器在同一个文件同一行也报了同一句的问题（ProblemList 里）。
func dedupeLSP(sets map[lintSet][]Problem) map[lintSet][]Problem {
	type at struct {
		root, rel string
		line      int
	}
	var seen map[at][]string
	for s, ps := range sets {
		if !strings.HasPrefix(s.lang, "lsp:") {
			continue
		}
		if seen == nil {
			seen = map[at][]string{}
		}
		for _, q := range ps {
			k := at{q.Root, q.Rel, q.Line}
			seen[k] = append(seen[k], normMsg(q.Msg))
		}
	}
	if seen == nil {
		return sets
	}
	out := make(map[lintSet][]Problem, len(sets))
	for s, ps := range sets {
		if strings.HasPrefix(s.lang, "lsp:") {
			out[s] = ps
			continue
		}
		out[s] = slices.DeleteFunc(slices.Clone(ps), func(q Problem) bool {
			msgs := seen[at{q.Root, q.Rel, q.Line}]
			m := normMsg(q.Msg)
			return slices.ContainsFunc(msgs, func(o string) bool { return sameMsg(o, m) })
		})
	}
	return out
}

// ---- 请求 ----

// lspReady 是 d 登记了、它的服务器就绪了时的登记（没登记的先登记一次）；不然 nil（走按名字找）。
func (a *App) lspReady(d *docs.Doc) *lspReg {
	if d == nil || d.Buf == nil {
		return nil
	}
	a.SyncLSP(d)
	reg := a.lsps.docs[d.Buf]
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
func (a *App) lspDefinition(d *docs.Doc, off int) bool {
	reg := a.lspReady(d)
	if reg == nil {
		return false
	}
	doc := a.lspDoc(d, reg)
	srv, up, gen := reg.srv, a.Update, a.lsps.gen
	buf, dgen, cur, root := d.Buf, d.Gen, d.St.Cursor(), d.Root
	r := a.RepoFor(root)
	a.lsps.defSeq++
	seq := a.lsps.defSeq
	timeout := LSPTimeout
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		res, err := srv.Definition(ctx, doc, off)
		cancel()
		var ts []lspTarget
		if err == nil {
			ts = lspTargets(res)
		}
		up(func() {
			if a.lsps.gen != gen || a.lsps.defSeq != seq {
				return
			}
			if d.Gen != dgen || d.Buf != buf || buf.Version() != doc.Version || d.St.Cursor() != cur || root != "" && a.RepoFor(root) != r {
				return // 等的时候改了、换了、移走了：这次作废
			}
			if err != nil || len(ts) == 0 {
				a.goToDefinitionByName(d, off)
				return
			}
			a.lspJump(d, off, ts, res.Encoding)
		})
	}()
	return true
}

// lspTargets 把定义的位置读成行列（后台）：同一个文件只读一次，超过 lspMaxBytes 的不读（列按字符数近似）；去重，最多 lspMaxTargets 处。
func lspTargets(res lsp.Definition) []lspTarget {
	texts := map[string]*lsp.StringText{}
	var out []lspTarget
	seen := map[[2]any]bool{}
	for _, loc := range res.Locations {
		abs, ok := loc.URI.Path()
		if !ok {
			continue
		}
		abs = filepath.Clean(abs)
		t, ok := texts[abs]
		if !ok {
			if fi, err := os.Stat(abs); err == nil && fi.Mode().IsRegular() && fi.Size() <= lspMaxBytes {
				if b, err := os.ReadFile(abs); err == nil && utf8.Valid(b) {
					t = lsp.TextOf(strings.ReplaceAll(string(b), "\r\n", "\n"))
				}
			}
			texts[abs] = t
		}
		tg := lspTarget{abs: abs, pos: loc.Range.Start, line: loc.Range.Start.Line, col: loc.Range.Start.Character}
		if t != nil {
			o := lsp.ToOff(t, loc.Range.Start, res.Encoding)
			tg.line = t.LineOf(o)
			tg.col = o - t.LineStart(tg.line)
			tg.text = strings.TrimSpace(t.Slice(t.LineStart(tg.line), t.LineEnd(tg.line)))
			if len(tg.text) > 160 {
				tg.text = tg.text[:160]
			}
		}
		k := [2]any{abs, tg.line}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, tg)
		if len(out) == lspMaxTargets {
			break
		}
	}
	return out
}

// lspJump 跳到定义的结果（主线程）：开着的文件按缓冲区重新换算列（没存的改动也算）；一处直接开，几处开面板。
func (a *App) lspJump(d *docs.Doc, off int, ts []lspTarget, enc lsp.Encoding) {
	for i, t := range ts {
		for _, od := range a.AllDocs() {
			if od.Kind == docs.File && od.Abs == t.abs && od.Buf != nil && !od.Loading {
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
		a.lspOpenTarget(ts[0])
		return
	}
	sites := a.definitions(word)
	items := make([]PaletteItem, 0, len(ts))
	hits := make([]int, 0, len(word))
	for i := range word {
		hits = append(hits, i)
	}
	for _, t := range ts {
		it := PaletteItem{Kind: ItemSymbol, Text: word, Hits: hits, Detail: t.text, Sym: outline.Var,
			jump: docs.Jump{Line: t.line, Col: t.col}, at: true}
		if i := slices.IndexFunc(sites, func(s defSite) bool { return s.abs == t.abs && s.line == t.line }); i >= 0 {
			it.Sym = sites[i].kind
			if sites[i].detail != "" {
				it.Detail = sites[i].detail
			}
		}
		if r, rel := a.repoOfPath(t.abs); r != nil {
			it.repo, it.path, it.Loc = r, rel, r.Name+"/"+rel+":"+strconv.Itoa(t.line+1)
		} else {
			it.abs, it.Loc = t.abs, tildePath(t.abs)+":"+strconv.Itoa(t.line+1)
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y PaletteItem) int { return cmp.Compare(lspNear(x, d), lspNear(y, d)) })
	a.OpenPalette("#" + word)
	a.Palette.defs, a.Palette.defFrom, a.Palette.lspDefs = word, d, items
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
func (a *App) lspOpenTarget(t lspTarget) {
	j := docs.Jump{Line: t.line, Col: t.col}
	if r, rel := a.repoOfPath(t.abs); r != nil {
		a.OpenAt(r, rel, j, true)
		a.FocusDoc = true
		return
	}
	a.openLocked(t.abs, j)
}

// openLocked 只读打开仓库外的文件 abs 并跳到 j（跳到定义、面板里选的仓库外那一处）。
func (a *App) openLocked(abs string, j docs.Jump) {
	before := a.AllDocs()
	d := a.OpenPath(abs)
	if d == nil {
		return
	}
	if !slices.Contains(before, d) {
		d.Locked = true
		d.St.ReadOnly = true
		a.Toast = i18n.Tf("%s 不在工作区的仓库里，只读打开", tildePath(abs))
	}
	a.jumpIn(d, j, false)
	a.FocusDoc = true
}

// LSPHover 是语言服务器给 d 里 off 处的悬停提示：缓存里有（同一个缓冲区同一版同一个词）就返回；没有就发请求、返回 nil，
// 回来时还是最后要的那个词、标签和内容都没变才在主线程上调 then（then 为 nil 只进缓存，下次悬停用）。
// 设置关了悬停、服务器没就绪、不是名字的都返回 nil、不发请求。
func (a *App) LSPHover(d *docs.Doc, off int, then func(*Hover)) *Hover {
	a.lsps.hoverWant = lspHoverKey{}
	if a.St.Settings.NoHoverDef || !CanGoToDefinition(d) {
		return nil
	}
	reg := a.lspReady(d)
	if reg == nil {
		return nil
	}
	word, from, _ := identAt(d.Buf, off)
	if word == "" {
		return nil
	}
	doc := a.lspDoc(d, reg)
	key := lspHoverKey{buf: d.Buf, ver: doc.Version, from: from}
	a.lsps.hoverWant = key
	for _, e := range a.lsps.hovers {
		if e.key == key {
			return e.h
		}
	}
	if a.lsps.hoverWait[key] {
		return nil
	}
	if a.lsps.hoverWait == nil {
		a.lsps.hoverWait = map[lspHoverKey]bool{}
	}
	a.lsps.hoverWait[key] = true
	srv, up, gen, dgen, name := reg.srv, a.Update, a.lsps.gen, d.Gen, reg.name
	timeout := LSPTimeout
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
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
		up(func() {
			if a.lsps.gen != gen {
				return
			}
			delete(a.lsps.hoverWait, key)
			if err != nil && !errors.Is(err, lsp.ErrUnsupported) {
				return // 超时、没就绪：不记，下次再问
			}
			a.lsps.hovers = append(a.lsps.hovers, lspHoverHit{key, h})
			if n := len(a.lsps.hovers); n > lspHoverCache {
				a.lsps.hovers = slices.Delete(a.lsps.hovers, 0, n-lspHoverCache)
			}
			if then == nil || h == nil || a.lsps.hoverWant != key || d.Gen != dgen || d.Buf != key.buf || d.Buf.Version() != key.ver {
				return
			}
			then(h)
		})
	}()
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
	v := strings.ReplaceAll(c.Value, "\r\n", "\n")
	if c.Kind != "markdown" {
		return "", clip(strings.TrimSpace(v), lspHoverMax)
	}
	if m := mdFence.FindStringSubmatchIndex(v); m != nil {
		code = strings.TrimRight(v[m[4]:m[5]], " \t\n")
		v = v[:m[0]] + "\n" + v[m[1]:]
	}
	v = mdFence.ReplaceAllString(v, "$2") // 别的代码块：留里面的字
	v = mdLink.ReplaceAllString(v, "$1")
	v = mdAuto.ReplaceAllString(v, "$1")
	v = mdBold.ReplaceAllString(v, "$1$2")
	v = mdStar.ReplaceAllString(v, "$1$2")
	v = mdUnder.ReplaceAllString(v, "$1$2$3")
	v = mdTick.ReplaceAllString(v, "$1")
	v = mdHead.ReplaceAllString(v, "")
	v = mdRule.ReplaceAllString(v, "")
	v = mdEscape.ReplaceAllString(v, "$1")
	v = mdBlank.ReplaceAllString(v, "\n\n")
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
