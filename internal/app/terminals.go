package app

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/keys"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/termd"
	"github.com/lemoeade/grove/internal/workspace"
)

// TermMod 是终端模块：底栏和编辑器区的终端、终端任务、后台的 termd。零值不能用：从 App.Term() 拿。
type TermMod struct{ a *App }

// Term 是终端模块：底栏和编辑器区的终端、终端任务、后台的 termd。
func (a *App) Term() TermMod { return TermMod{a} }

// st 是这个工作区里终端模块的状态。每次现取：换了工作区，拿到的是新的那份。
func (tm TermMod) st() *Terminals { return &tm.a.Ws.Term }

// 这个文件是终端的模型和操作：每个仓库一排终端标签，每个标签一格或分屏的几格（TermNode 拆分树），每格一个 shell。
// 标签在底栏（TermsOf(r).Tabs）或开在编辑器区（TermsOf(r).Ed，挪来挪去见 termeditor.go），这里的新建、分屏、关格 / 关标签
// （前台有命令先问）、重启、改名、查找、往终端里敲命令、会话的读写两处共用。
// shell 第一次要显示时才启动（懒启动：底栏开着、当前仓库是它、是它当前的标签）；切仓库再切回来
// 还是同一个 shell，回滚都在。标签的名字、顺序、分屏的样子和每格 shell 所在的目录记进会话；关窗口时
// 在应用进程里的格的回滚写进 termhist（termhist.go），下次启动这一格时喂回去。
// 设置里开了"关掉窗口后终端继续在后台运行"时 shell 跑在终端后台进程里（termd.go），会话还记各格的 sid、接回来时按格还原。
// shell 的进程号怎么认领、前台在跑什么、在哪个目录见 termjobs.go。

// Terminals 是终端模块按工作区（窗口）记的状态。只有终端模块的文件（terminals.go、termeditor.go、termjobs.go、
// termhist.go、termd.go、termtext.go、agents.go）碰它的字段，别处经过方法（arch 的 modules/cross-refs 数着）。
type Terminals struct {
	focused    bool         // 这一帧键盘在终端里（底栏或编辑器区；View 的根上清，终端画出来时写）；终端的快捷键看它
	lent       bool         // 键盘从编辑器区的终端（edTab）借给了命令面板：里面选的终端命令还对那一格，见 lendKeys
	agents     *agentPoller // 后台看终端前台的 agent（agents.go）
	edTab      *TermTab     // 键盘最近在的编辑器区终端标签（edRepo 的）；在底栏的格里为 nil。TermFocused 时 ActivePane 是它
	edRepo     *Repo
	Rename     *TermRename       // 正在改名的终端标签，nil 为没有
	pidPolling bool              // 在后台找排队的格的 shell 进程号（pollPids；队是几个窗口共用的，procState.claim.wait）
	home       *Repo             // 没有仓库时（空工作区）终端所在的家目录，不在 Repos 里，见 TermRepo
	realCache  map[string]string // 路径 → git.RealPath 缓存（最多 64 条，避免每帧反复 EvalSymlinks）
	realAt     time.Time         // 上次重建 realCache 的时刻
}

func termsExtKey() repo.ExtKey[RepoTerms] { return repo.ExtKey[RepoTerms]{Name: "app.terms"} }

// TermsOf 是终端模块在仓库 r 上记的（仓库上的挂件，第一次要时建）。
func TermsOf(r *Repo) *RepoTerms { return repo.Ext(r, termsExtKey()) }

// RepoTerms 是终端模块按仓库记的状态（TermsOf）。
type RepoTerms struct {
	Tabs   []*TermTab       // 底栏里这个仓库的终端标签（第一次要显示时才建）
	Ed     []*TermTab       // 开在编辑器区的终端标签：各是一个 docs.Term 标签，底栏的标签条、Sel 不算它们
	Sel    int              // 当前的终端标签
	num    int              // 开过几个终端标签（默认名"终端 n"用）
	inited bool             // Tabs 建过了
	saved  *workspace.Terms // 会话里记着的终端标签，initTerms 用
}

// beginFrame 在每帧开头清掉“键盘在终端里”：终端那一格画出来时再写（底栏和编辑器区的）。
func (t *Terminals) beginFrame() { t.focused = false }

// lendKeys 在命令面板打开、拿走键盘之前记下键盘是不是在编辑器区的终端里：面板里的终端命令（重新启动、分屏、复制全部输出…）
// 对的还是它（ActivePane），不是底栏里没有键盘的那一格。面板关掉后的下一帧作废（keysBack）。
func (tm TermMod) lendKeys() { tm.st().lent = tm.st().focused && tm.st().edTab != nil }

func (tm TermMod) keysBack() { tm.st().lent = false }

// close 关掉空工作区时终端所在的家目录（它不在 Repos 里，仓库关的时候关不到）。
func (t *Terminals) close(proc *Process) {
	if t.home != nil {
		closeRepo(t.home, proc)
	}
}

// restore 记下会话里这个仓库的终端标签：第一次要显示终端时才按它建（initTerms）。
func (t *RepoTerms) restore(s *workspace.Terms) { t.saved = s }

// TermHasFocus 是这一帧键盘在终端里（底栏或编辑器区）。
func (tm TermMod) TermHasFocus() bool { return tm.st().focused }

// free 是这一格空着，能拿来跑命令：前台没在跑东西，还没启动、shell 退出了也算（再启动就是）。会话记在终端后台进程里、
// 这边没接着的不算，那里面在跑什么不知道。
func (p *TermPane) free() bool {
	job := p.Job()
	return !p.away() && (job == "" || job == "?")
}

// away 是 shell 开在终端后台进程里、这一格没接着：重开后还没显示过，或者连接断了。
func (p *TermPane) away() bool { return p.Sid != "" && (p.conn == nil || p.lost != "") }

// joined 在 p 接上它记着的后台会话之后做 do（问了 p.free 才知道能不能用它）；没有会话要接的马上做。连接断了的不去接：
// 重新启动会把那边的 shell 关掉，要不要由用户点。
func (tm TermMod) joined(r *Repo, p *TermPane, do func()) {
	if p != nil && p.away() && !p.Started() {
		if tm.StartPane(r, p); p.dial != nil {
			p.ready = append(p.ready, do)
			return
		}
	}
	do()
}

// selectIdleTerm 让仓库 r 的当前终端标签是叫 name、前台没在跑命令、shell 还在仓库根的那个；没有就在最后新开一个叫 name 的
// （任务用）。任务说好在仓库根跑：上次跑完在那个终端里 cd 走了的不再用它，不然命令敲在别的目录里（跑的是别的项目的脚本）。
func (tm TermMod) selectIdleTerm(r *Repo, name string) {
	tm.initTerms(r)
	at := -1
	for i, tab := range TermsOf(r).Tabs {
		if tab.Name != name {
			continue
		}
		if p := tab.Current(); p.free() && atRoot(r, tm.liveDir(p)) {
			at = i
			break
		}
	}
	if at < 0 {
		at = len(TermsOf(r).Tabs)
		tm.addTermTab(r, at, name, "")
		tm.numberTabs(r)
	}
	TermsOf(r).Sel = at
}

// MaxPanes 是一个终端标签最多分的格数。
const MaxPanes = 8

// TermPane 是终端的一格：一个 shell。
type TermPane struct {
	ID       int    // 窗口里唯一，界面拿它当视图的 key
	Dir      string // 启动的目录；空为仓库根
	Term     *terminal.Terminal
	Err      error // 启动失败的原因
	Title    string
	Exited   bool
	ExitCode int
	Find     TermFind
	Sid      string // shell 在终端后台进程（termd）里的会话；空为 shell 在应用进程里（还原的格接上之前就有）
	Profile  string // 用的终端配置（设置里"其他配置"的名字）；空为默认。重新启动沿用，分出来的格跟着

	gen   core.Latest // 每次（重）启动一次，旧 shell 的回调据此作废；0 为还没启动过
	pid   int         // shell 的进程号，0 为还不知道（关之前用它看前台有没有命令在跑）
	cwd   string      // 最近一次用 lsof 读到的 shell 的目录（shell 不报告目录时会话里记它）
	conn  *termd.Conn // 接着的 termd 会话；nil 为 shell 在应用进程里（或还没连上）
	dial  *termDial   // 正在连 termd
	lost  string      // 和 termd 的连接断了的说明（会话没了、被别的窗口接走了）
	rdir  string      // termd 那边 shell 报的目录（OSC 7）：镜像帧里没有它，这时 Term.Dir() 是空的
	ready []func()    // 终端建好之后要做的（连 termd 时 RunInTerminal 排的）
	hist  string      // termhist 里这一格的回滚文件：还原的格启动前是上次的，关窗口时写的是这次的；空为没有
	feed  []byte      // 启动时读回来的上次的回滚（带分隔行），startLocal 建好终端马上喂给它
	eof   bool        // 最后按的键是 ⌃D：shell 这时退出是用户要的

	// agent 的状态（agents.go）
	outNs atomic.Int64 // 最近有输出的时候（UnixNano）：termd 的格读连接的 goroutine 上记，本地的看屏幕变没变
	runAt time.Time    // 前台的 agent 这一段从什么时候起有输出；不在运行为零
	job   string       // 后台轮询最近读到的前台命令
	doing string       // 跑过了几秒的前台命令（连着两次读到的都是它）：终端标签拿它当名字（TermTab.doing）；一闪而过的不算
}

// shellDir 是 shell 报告的目录（OSC 7），没报告为空。
func (p *TermPane) shellDir() string {
	if p.Term != nil {
		if d := p.Term.Dir(); d != "" {
			return d
		}
	}
	return p.rdir
}

// Started 是这一格的 shell 启动过（懒启动之前为假）。
func (p *TermPane) Started() bool { return p.gen.Count() > 0 }

// TermFind 是一格终端上的查找条。
type TermFind struct {
	Open bool
	Text string
}

// TermNode 是一个终端标签里的分屏：叶子是一格（Leaf），否则是左右（Row）或上下分的两半，A 占 Ratio。
type TermNode = SplitNode[*TermPane]

// TermTab 是一个终端标签：在底栏（Repo.Terms），或开在编辑器区（Repo.EdTerms，InEditor；termeditor.go）。
type TermTab struct {
	Name     string // 用户起的名字（任务开的是任务名）；空为默认的（TermMod.Label）
	Num      int    // 这个仓库里第几个开的，只增不减：编辑器区的 docs.Term 标签、会话拿它认。名字里写的是 no
	Root     *TermNode
	Active   *TermPane // 最近有键盘的一格：分屏、清屏、查找、在终端运行都对它
	InEditor bool      // 开在编辑器区

	no    int // 默认名后面的编号（numberTabs）：1 不写
	saved int // 还原的编辑器区标签在会话里记的号（会话里的 docs.Term 标签按它对上），对上了清零
}

// allTerms 是仓库所有的终端标签：底栏的和编辑器区的。
func allTerms(r *Repo) []*TermTab { return append(slices.Clip(TermsOf(r).Tabs), TermsOf(r).Ed...) }

// tabOf 是格 p 所在的终端标签（底栏的或编辑器区的）；不在这个仓库里为 nil。
func tabOf(r *Repo, p *TermPane) *TermTab {
	rt := TermsOf(r)
	for _, t := range rt.Tabs {
		if t.Root.Find(p) != nil {
			return t
		}
	}
	for _, t := range rt.Ed {
		if t.Root.Find(p) != nil {
			return t
		}
	}
	return nil
}

// Panes 是标签里的格，从左到右、从上到下。
func (t *TermTab) Panes() []*TermPane { return t.Root.Leaves() }

// PaneCount 是标签里的格数（零分配）。
func (t *TermTab) PaneCount() int { return t.Root.Count() }

// Label 是终端标签显示的名字：用户起的；没起过名、又不是照终端配置开的，在跑命令时是命令名（"npm"），停下来变回默认的（defName）。
// 不带仓库名：底栏的标题行在标签前面写了；编辑器区的标签写在 EdTitle 里。
func (tm TermMod) Label(t *TermTab) string {
	return cmp.Or(t.Name, t.doing(), t.defName())
}

// profile 是标签第一格用的终端配置；空为默认的 shell。
func (t *TermTab) profile() string {
	if p := t.Root.First(); p != nil {
		return p.Profile
	}
	return ""
}

// defName 是没起名、没在跑命令时的名字："终端"、"终端 2"；第一格用的是终端配置的是配置名（"fish"、"fish 2"）。
func (t *TermTab) defName() string {
	prof := t.profile()
	switch {
	case t.no <= 1:
		return cmp.Or(prof, i18n.T("终端"))
	case prof != "":
		return prof + " " + strconv.Itoa(t.no)
	}
	return i18n.Tf("终端 %d", t.no)
}

// DefaultName 是终端标签不起名时叫什么（改名的框空着时写着它）。
func (tm TermMod) DefaultName(t *TermTab) string { return t.defName() }

// doing 是标签里在跑的命令：有键盘的那一格的，它闲着就看别的格；都闲着、照终端配置开的（配置名就是它的名字）为空。
func (t *TermTab) doing() string {
	if t.profile() != "" {
		return ""
	}
	job := t.Current().running()
	if job == "" {
		t.Root.Each(func(p *TermPane) { job = cmp.Or(job, p.running()) })
	}
	return job
}

// running 是这一格跑过了几秒、还在跑的前台命令；没有为空。
func (p *TermPane) running() string {
	if p == nil || p.Term == nil || p.Exited {
		return ""
	}
	return p.doing
}

// numberTabs 给仓库 r 的终端标签编号，编辑器区标签的标签名跟上。编号只用来分开默认名一样的（都叫"终端"，或都叫"fish"）：
// 只有一个的是 1，不写出来；几个时已经有的号不动，新来的拿最小的空号。标签多了、少了、改了名、第一格换了配置之后调。
func (tm TermMod) numberTabs(r *Repo) {
	same := map[string][]*TermTab{}
	for _, t := range allTerms(r) {
		if t.Name != "" {
			t.no = 0
			continue
		}
		same[t.profile()] = append(same[t.profile()], t)
	}
	for _, ts := range same {
		if len(ts) == 1 {
			ts[0].no = 1
			continue
		}
		used := map[int]bool{}
		for _, t := range ts {
			if used[t.no] {
				t.no = 0
			}
			used[t.no] = true
		}
		for _, t := range ts {
			if t.no == 0 {
				for t.no = 1; used[t.no]; t.no++ {
				}
				used[t.no] = true
			}
		}
	}
	tm.syncTitles(r)
}

// EdTitle 是编辑器区里终端标签的名字：Label，几个仓库时后面写上是哪个的——那里的标签哪个仓库的都有。
func (tm TermMod) EdTitle(r *Repo, t *TermTab) string {
	if len(tm.a.Ws.Repos) > 1 {
		return tm.Label(t) + " · " + r.Name
	}
	return tm.Label(t)
}

// TabTip 是底栏终端标签的提示：名字，shell 报的标题（一般是在跑的命令；写的就是名字、仓库名或目录时不写），有键盘的那一格现在的目录，
// 分了屏的写几格。
func (tm TermMod) TabTip(r *Repo, t *TermTab) string {
	p := t.Current()
	name := tm.Label(t)
	dir := cmp.Or(p.workDir(), r.Root)
	lines := []string{name}
	if s := strings.TrimSpace(p.Title); s != "" && s != name && s != r.Name && s != filepath.Base(dir) {
		lines = append(lines, s)
	}
	lines = append(lines, files.Tilde(dir))
	if n := t.PaneCount(); n > 1 {
		lines = append(lines, i18n.Tf("分成 %d 格", n))
	}
	return strings.Join(lines, "\n")
}

// TermTabs 是仓库的终端标签；第一次问时按会话建好（不启动 shell）。
func (tm TermMod) TermTabs(r *Repo) []*TermTab {
	tm.initTerms(r)
	return TermsOf(r).Tabs
}

// CurTermTab 是仓库当前的终端标签；一个都没有（全关了）为 nil。
func (tm TermMod) CurTermTab(r *Repo) *TermTab {
	tm.initTerms(r)
	if len(TermsOf(r).Tabs) == 0 {
		return nil
	}
	TermsOf(r).Sel = min(max(TermsOf(r).Sel, 0), len(TermsOf(r).Tabs)-1)
	return TermsOf(r).Tabs[TermsOf(r).Sel]
}

// TermRepo 是底栏的终端属于哪个仓库：当前仓库；一个仓库都没有（空工作区）时是家目录 ~，
// 它不在仓库列表里，终端也不记进会话。
func (tm TermMod) TermRepo() *Repo {
	if r := tm.a.Ws.Current(); r != nil {
		return r
	}
	if tm.st().home == nil {
		dir, err := os.UserHomeDir()
		if err != nil {
			dir = "/"
		}
		tm.st().home = repo.New(dir)
		tm.st().home.Name, tm.st().home.Plain = "~", true
	}
	return tm.st().home
}

// ActivePane 是当前仓库（TermRepo）当前终端标签里有键盘的那一格；没有为 nil。
// 键盘在编辑器区的终端里时（TermHasFocus；从那里打开了命令面板也算）是那个标签的，仓库也是它的（不一定是当前仓库）：
// 终端的快捷键、菜单都对它。
func (tm TermMod) ActivePane() (*Repo, *TermTab, *TermPane) {
	st := tm.st()
	if t, er := st.edTab, st.edRepo; (st.focused || st.lent) && t != nil && er != nil && slices.Contains(TermsOf(er).Ed, t) {
		return er, t, t.Current()
	}
	r := tm.TermRepo()
	tab := tm.CurTermTab(r)
	if tab == nil {
		return r, nil, nil
	}
	return r, tab, tab.Current()
}

// Current 是标签里有键盘的那一格（Active；它已经关了就是第一格）。
func (t *TermTab) Current() *TermPane {
	if t.Active == nil || t.Root.Find(t.Active) == nil {
		t.Active = t.Root.First()
	}
	return t.Active
}

// initTerms 建仓库的终端标签：会话里记着的，没有就一个在仓库根的。不启动 shell。
func (tm TermMod) initTerms(r *Repo) {
	if TermsOf(r).inited {
		return
	}
	TermsOf(r).inited = true
	if s := TermsOf(r).saved; s != nil && len(s.Tabs) > 0 {
		var gone []string // 会话里记的、设置里已经没有了的终端配置
		for _, t := range s.Tabs {
			var tab *TermTab
			if t.InEditor { // 编辑器区的：restoreTabs 按 saved 对上会话里的 docs.Term 标签，对不上的放回底栏
				tab = tm.newTermTab(r, t.Name, t.Dir)
				tab.InEditor, tab.saved = true, max(t.Num, 1)
				TermsOf(r).Ed = append(TermsOf(r).Ed, tab)
			} else {
				tab = tm.addTermTab(r, len(TermsOf(r).Tabs), t.Name, t.Dir)
			}
			if t.Split != nil {
				gone = append(gone, tm.restoreSplit(r, tab, t.Split)...)
			} else {
				tm.restoreSids(r, tab, t)
			}
		}
		if len(TermsOf(r).Tabs) == 0 { // 底栏的全挪到编辑器区了：底栏照旧有一个
			tm.addTermTab(r, 0, "", "")
		}
		TermsOf(r).Sel = s.Active
		if len(gone) > 0 {
			tm.a.Say(i18n.Tf("终端配置“%s”没有了，用默认的 shell", gone[0]))
		}
	} else {
		tm.addTermTab(r, 0, "", "")
	}
	TermsOf(r).saved = nil
	tm.numberTabs(r)
}

// addTermTab 在底栏的第 at 个放一个新标签；放好之后调的要 numberTabs。
func (tm TermMod) addTermTab(r *Repo, at int, name, dir string) *TermTab {
	t := tm.newTermTab(r, name, dir)
	TermsOf(r).Tabs = slices.Insert(TermsOf(r).Tabs, at, t)
	return t
}

// newTermTab 是仓库里新的一个终端标签（一格，还没启动），不放进哪一边。
func (tm TermMod) newTermTab(r *Repo, name, dir string) *TermTab {
	TermsOf(r).num++
	p := tm.newPane(r, dir)
	return &TermTab{Name: name, Num: TermsOf(r).num, Root: &TermNode{Leaf: p}, Active: p}
}

// restoreSids 给还原的标签接上会话里记的 termd 会话：一个 sid 一格，几格从左到右等分（分屏的样子不记）。
// 接回去在各格第一次显示时（StartPane）。
func (tm TermMod) restoreSids(r *Repo, tab *TermTab, t workspace.TermTab) {
	sids := t.Sids
	if len(sids) == 0 {
		return
	}
	sids = sids[:min(len(sids), MaxPanes)]
	panes := []*TermPane{tab.Root.Leaf}
	panes[0].Sid = sids[0]
	for _, sid := range sids[1:] {
		q := tm.newPane(r, t.Dir)
		q.Sid = sid
		panes = append(panes, q)
	}
	tab.Root, tab.Active = chainPanes(panes), panes[0]
}

// restoreSplit 按会话里记的分屏树建标签的格：每格自己的目录、终端配置、termd 会话和上次的回滚，
// 有键盘的是第一格。都不启动。返回设置里已经没有了的配置（那几格用默认的）。
func (tm TermMod) restoreSplit(r *Repo, tab *TermTab, s *workspace.TermSplit) (gone []string) {
	var build func(s *workspace.TermSplit) *TermNode
	build = func(s *workspace.TermSplit) *TermNode {
		if s.A == nil {
			p := tm.newPane(r, s.Dir)
			p.Sid, p.hist, p.Profile = s.Sid, s.Hist, s.Profile
			if p.Profile != "" && tm.a.W.Shared.Settings.Profile(p.Profile) == nil {
				gone, p.Profile = append(gone, p.Profile), ""
			}
			return &TermNode{Leaf: p}
		}
		return &TermNode{Row: s.Row, Ratio: s.Ratio, A: build(s.A), B: build(s.B)}
	}
	tab.Root = build(s)
	tab.Active = tab.Root.First()
	return gone
}

// splitOf 是分屏树 n 在会话里的样子。
func (tm TermMod) splitOf(r *Repo, n *TermNode) *workspace.TermSplit {
	if p := n.Leaf; p != nil {
		dir := p.workDir()
		if atRoot(r, dir) {
			dir = ""
		}
		return &workspace.TermSplit{Dir: dir, Hist: p.hist, Profile: p.Profile, Sid: p.savedSid()}
	}
	return &workspace.TermSplit{Row: n.Row, Ratio: n.Ratio, A: tm.splitOf(r, n.A), B: tm.splitOf(r, n.B)}
}

// chainPanes 是从左到右等分的几格。
func chainPanes(ps []*TermPane) *TermNode {
	if len(ps) == 1 {
		return &TermNode{Leaf: ps[0]}
	}
	return &TermNode{Row: true, Ratio: 1 / float32(len(ps)), A: &TermNode{Leaf: ps[0]}, B: chainPanes(ps[1:])}
}

func (tm TermMod) newPane(r *Repo, dir string) *TermPane {
	if atRoot(r, dir) {
		dir = ""
	}
	tm.a.W.lastPane++
	return &TermPane{ID: tm.a.W.lastPane, Dir: dir}
}

// EnsurePane 在这一格第一次要显示时启动它的 shell（懒启动）；启动过的（退出了、失败了也算）不再自己启动。
func (tm TermMod) EnsurePane(r *Repo, p *TermPane) {
	if !p.Started() {
		tm.StartPane(r, p)
	}
}

// StartPane 启动（或重新启动）一格的 shell：在它的目录（没有了就仓库根）里，用设置里的 shell、字体和配色。
// 后台模式（设置开着，或者这一格是还原的 termd 会话）在后台连 termd，连上之前格里转圈；重新启动的关掉原来的会话、开个新的。
func (tm TermMod) StartPane(r *Repo, p *TermPane) {
	if p.Term != nil || p.dial != nil {
		tm.killLoose(p)
		closeTerm(tm.a.W.Proc, p, true)
		p.Sid = ""
	}
	gen := p.gen.Next()
	p.Term, p.Err, p.Title, p.Exited, p.ExitCode, p.pid, p.Find = nil, nil, "", false, 0, 0, TermFind{}
	p.lost, p.rdir, p.ready, p.eof = "", "", nil, false
	p.runAt, p.job, p.doing = time.Time{}, "", ""
	p.outNs.Store(0)
	// 上次的回滚：本地的喂给新终端，termd 开的新会话随请求交过去（接回原来的会话用不着，attachPane 丢掉）。
	// 文件读了就删：上次没起来（还留着 p.feed）的不拿空的盖掉
	if f := tm.takeHist(p); f != nil {
		p.feed = f
	}
	dir := r.Root
	if p.Dir != "" {
		if fi, err := os.Stat(p.Dir); err == nil && fi.IsDir() {
			dir = p.Dir
		}
	}
	if sock := tm.termdSock(); sock != "" && (p.Sid != "" || tm.a.W.Shared.Settings.TermDaemon) {
		tm.dialPane(r, p, gen, dir, sock)
		return
	}
	tm.startLocal(r, p, gen, dir)
}

// startLocal 在应用进程里起这一格的 shell。zsh 带上终端插件的 shell 集成（ShellIntegration，别的 shell 不变）：
// 改大小时先清掉旧的提示符再让 zsh 重画（不留半截的），每个提示符和 cd 都报目录（OSC 7，不用 lsof 去问）。
// 用户的 .zshenv、.zshrc 照常读、不改。termd 里的 shell 是 termd 自己起的，窗口这边收的是画好的帧，没有这些。
func (tm TermMod) startLocal(r *Repo, p *TermPane, gen int, dir string) {
	opts := tm.paneOptions(r, p, gen, dir)
	opts.ShellIntegration = true
	term, err := terminal.New(opts)
	if err != nil {
		p.Err = shellErr(err)
		return
	}
	if f := p.feed; f != nil {
		// 上次的回滚赶在 shell 的第一笔输出（要读 rc，几十毫秒）之前：History 让光标落在它下面，提示符接着出
		p.feed = nil
		start := time.Now()
		term.Feed(f)
		log.Printf("终端回滚：喂回 %d 字节，%v", len(f), time.Since(start).Round(time.Microsecond))
	}
	p.Term = term
	tm.queuePid(p)
	tm.pollPids()
}

// shellErr 是 shell 起不来的原因：程序找不到的（设置里的 shell 写错了、卸掉了）写它的名字，别的照系统说的。
func shellErr(err error) error {
	var name string
	if e := (*exec.Error)(nil); errors.As(err, &e) {
		name = e.Name
	} else if e := (*fs.PathError)(nil); errors.As(err, &e) {
		name = e.Path
	}
	if name != "" && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound)) {
		return errors.New(i18n.Tf("找不到 %s", name))
	}
	return err
}

// shellEnded 记下 p 这一格的 shell 退出了（两种模式都到这里）。正常退出的（退出码 0，或者用户自己敲的 exit、按的 ⌃D）关掉
// 那一格，同 ClosePane，前台已经没有命令了，不问；别的留着，让人看到退出码和最后的输出，重新启动还是关掉写在那一格底下。
func (tm TermMod) shellEnded(r *Repo, p *TermPane, code int) {
	p.Exited, p.ExitCode = true, code
	tab := tabOf(r, p)
	if tab == nil || code != 0 && !p.eof && !typedExit(paneText(p)) {
		tm.syncAgents()
		return
	}
	// 键盘不在这一格（shell 在后台、在没显示的标签里退的）就不动它：dropPane 要把键盘给剩下的格
	restore, had := tm.a.Win().keepFocus(), tm.paneHasKeys(r, tab, p)
	tm.dropPane(r, tab, p)
	if !had {
		restore()
	}
}

// exitLine 是敲了 exit、logout 的一行：前面是提示符或者别的命令，后面没写退出码，隔开一段的是右边的提示符。
var exitLine = regexp.MustCompile(`(?:^|[^\pL\pN_./-])(?:exit|logout)(?:\s{2,}\S.*)?$`)

// typedExit 是 shell 退出时屏幕（text）最后敲的那一行是不带退出码的 exit、logout。这时的退出码只是上一条命令留下的，不说明
// 退出出了错；新开的 shell 也常常一上来就是 1：macOS 的 /etc/zshrc、/etc/bashrc 最后一行找的是 Apple 终端才有的文件。
// bash 退出时自己再印一行 exit（登录 shell 是 logout），脚本里的 exit 1 把它带走时也印，所以那一行不算敲的，看上一行。
func typedExit(text string) bool {
	last := func() string {
		text = strings.TrimRight(text, " \n")
		i := strings.LastIndexByte(text, '\n') + 1
		line := text[i:]
		text = text[:i]
		return line
	}
	line := last()
	if line == "exit" || line == "logout" {
		line = last()
	}
	return exitLine.MatchString(line)
}

// paneHasKeys 是键盘在 p 这一格（r 的标签 tab 里的），或者正要给它。
func (tm TermMod) paneHasKeys(r *Repo, tab *TermTab, p *TermPane) bool {
	if tab.Current() != p {
		return false
	}
	switch win := tm.a.Win(); {
	case win.focusingTerm(tab):
		return true
	case win.focusingTerm(nil): // 给底栏当前的
		return !tab.InEditor && r == tm.TermRepo() && tm.CurTermTab(r) == tab
	case !win.WantsFocus(FocusNone):
		return false
	}
	_, _, q := tm.ActivePane()
	return tm.st().focused && q == p
}

// paneOptions 是一格终端的选项（两种模式都用）：链接、标题、退出、终端的局部快捷键和设置里的字体配色。
func (tm TermMod) paneOptions(r *Repo, p *TermPane, gen int, dir string) terminal.Options {
	up := tm.a.W.Update // 下面几个回调在终端自己的 goroutine 上调
	opts := terminal.Options{
		Dir:          dir,
		Padding:      terminal.Padding{X: 12, Y: 8},
		PaddingColor: terminal.PaddingExtend,
		// ⌘点击 的路径相对 shell 现在的目录（cd 过就不是启动的目录了）
		OpenLink: func(link string) bool {
			d := dir
			if s := p.shellDir(); s != "" {
				d = s
			}
			return tm.a.MD().TerminalLink(d, link)
		},
		OnTitle: func(title string) {
			up(func() {
				if p.gen.Is(gen) {
					p.Title = title
				}
			})
		},
		OnExit: func(code int) {
			up(func() {
				if p.gen.Is(gen) {
					tm.shellEnded(r, p, code)
				}
			})
		},
		NoExitMessage: true, // 退出了写在那一格底下（ui 的 exitedBar），回滚里不再补一行
		// 查找条的"3 / 12"：找到几处、选着第几处变了，界面重读 SearchStatus
		OnSearch: func(terminal.SearchStatus) { up(func() {}) },
		// 窗口没登记的键（⌘D 分屏、⇧⌘[ ⇧⌘] 切标签）先到这里；编辑器自己要 ⌘D，所以不放到窗口上
		OnKey: func(mods ui.Modifiers, key ui.Key) bool { return tm.termKey(r, p, mods, key) },
		// 右键菜单：终端自己的拷贝、粘贴、全选、清屏后面接上对这一格的几样
		ContextMenu: func(m *ui.Menu) { tm.paneMenu(r, p, gen, m) },
	}
	tm.a.Prefs().termOptions(&opts, p.Profile)
	return opts
}

// paneMenu 是一格终端 p 的右键菜单里，终端插件自己那几项（拷贝、粘贴、全选、清屏）后面接的：查找、分屏、开成标签、
// 复制全部输出、关掉这一格。都对右键点的这一格（右键不一定把键盘给它），名字和键照命令表的（菜单栏、命令面板里的那些）。
// 终端建菜单时在主线程上调；点了的在下一拍里做，那时这一格已经重启过（gen 变了）的不做。
func (tm TermMod) paneMenu(r *Repo, p *TermPane, gen int, m *ui.Menu) {
	label := func(id string) string {
		if tab := tabOf(r, p); id == "term.closePane" && tab != nil && tab.PaneCount() == 1 {
			return i18n.T("关闭终端")
		}
		return Find(id).Label()
	}
	item := func(id string, do func(tab *TermTab)) {
		it := m.Item(label(id)).OnClick(func() {
			tm.a.W.Update(func() {
				if tab := tabOf(r, p); tab != nil && p.gen.Is(gen) {
					do(tab)
				}
			})
		})
		if mods, key, ok := KeyOf(id); ok {
			it.Shortcut(mods, key)
		}
	}
	m.Separator()
	item("term.find", func(*TermTab) { tm.FindInPane(p) })
	m.Separator()
	item("term.splitRight", func(tab *TermTab) { tm.SplitPane(r, tab, p, true) })
	item("term.splitDown", func(tab *TermTab) { tm.SplitPane(r, tab, p, false) })
	m.Separator()
	item("term.openText", func(tab *TermTab) { tm.OpenPaneText(r, tab, p) })
	item("term.copyAll", func(*TermTab) { tm.CopyPaneOutput(p) })
	m.Separator()
	item("term.closePane", func(tab *TermTab) { tm.ClosePane(r, tab, p) })
}

// termKey 是终端视图的 OnKey（主线程，按键事件里）：终端的局部快捷键交给命令执行，别的键照常给 shell。
// 终端自带的字号键（⌘= ⇧⌘= ⌘- ⌘0）让给界面缩放：菜单和窗口快捷键本来就先接到，这里接住剩下的 ⇧⌘=。
// 自定义的终端键可以不带 ⌘，所以每个键都查一遍注册表。
func (tm TermMod) termKey(r *Repo, p *TermPane, mods ui.Modifiers, key ui.Key) bool {
	p.eof = mods == ui.Ctrl && key == ui.KeyD
	if zoom := tm.termZoomKeyFor(mods, key); mods&ui.Super != 0 && zoom != nil {
		zoom()
		return true
	}
	if c := findTermCommand(tm.a.W.Proc, mods, key); c != nil {
		tm.focusPane(r, p)
		tm.st().focused = true
		c.Run(tm.a)
		return true
	}
	// 窗口的快捷键（⌃⇧`、⌃- 这些不带 ⌘ 的）也先于 shell：有菜单栏时菜单先接，没有时有焦点的终端先拿到键
	return slices.Contains(WindowKeys(), keys.Combo{Mods: mods, Key: key}) && tm.a.RunKey(mods, key)
}

// termZoomKeyFor 是终端里按到的界面缩放键要跑的；不是为 nil。
func (tm TermMod) termZoomKeyFor(mods ui.Modifiers, key ui.Key) func() {
	switch {
	case key == ui.KeyEqual && (mods == ui.Super || mods == ui.Super|ui.Shift):
		return tm.a.Prefs().ZoomIn
	case key == ui.KeyMinus && mods == ui.Super:
		return tm.a.Prefs().ZoomOut
	case key == ui.Key0 && mods == ui.Super:
		return tm.a.Prefs().ZoomReset
	}
	return nil
}

// FocusPane 在界面上记下键盘在哪一格（终端视图有焦点的那一帧）：它所在的标签当前、这一格是标签里有键盘的。
func (tm TermMod) FocusPane(r *Repo, p *TermPane) {
	tm.st().focused = true
	tm.focusPane(r, p)
}

func (tm TermMod) focusPane(r *Repo, p *TermPane) {
	for i, t := range TermsOf(r).Tabs {
		if t.Root.Find(p) != nil {
			TermsOf(r).Sel, t.Active = i, p
			tm.st().edTab, tm.st().edRepo = nil, nil
			return
		}
	}
	for _, t := range TermsOf(r).Ed {
		if t.Root.Find(p) != nil {
			t.Active = p
			tm.st().edTab, tm.st().edRepo = t, r
			return
		}
	}
}

// FocusTermTab 下一帧把键盘给终端标签 tab 里有键盘的那一格（底栏的或编辑器区的；改名、关查找条、关了一格之后）。
func (tm TermMod) FocusTermTab(tab *TermTab) { tm.a.Win().RequestTermFocus(tab) }

// focusBottom 下一帧把键盘给底栏当前的终端标签。
func (tm TermMod) focusBottom() { tm.a.Win().RequestTermFocus(nil) }

// showTerm 切到仓库、打开底栏的终端页，下一帧把键盘给它当前的那一格。
func (tm TermMod) showTerm(r *Repo) {
	tm.a.UseRepo(r)
	tm.a.W.Lay.BottomBar = true
	tm.a.W.BottomTab = BottomTerminal
	tm.focusBottom()
}

// NewTerminal 在仓库里开一个新的终端标签（排在当前标签后面），shell 在 dir 里启动（空为仓库根）；
// 切到这个仓库、打开底栏、把键盘给它（⌘T、"在此打开终端"）。
func (tm TermMod) NewTerminal(r *Repo, dir string) { tm.NewTerminalProfile(r, dir, "") }

// NewTerminalProfile 和 NewTerminal 一样，shell 按终端配置 profile 开（"" 或设置里没有了是默认）。
func (tm TermMod) NewTerminalProfile(r *Repo, dir, profile string) {
	tm.initTerms(r)
	at := 0
	if len(TermsOf(r).Tabs) > 0 {
		at = min(TermsOf(r).Sel+1, len(TermsOf(r).Tabs))
	}
	if tm.a.W.Shared.Settings.Profile(profile) == nil {
		profile = ""
	}
	tm.addTermTab(r, at, "", dir).Root.Leaf.Profile = profile
	tm.numberTabs(r)
	TermsOf(r).Sel = at
	tm.showTerm(r)
	tm.a.MarkDirty()
}

// SelectTermTab 切到仓库的第 i 个终端标签。
func (tm TermMod) SelectTermTab(r *Repo, i int) {
	if i < 0 || i >= len(TermsOf(r).Tabs) {
		return
	}
	TermsOf(r).Sel = i
	tm.a.W.BottomTab = BottomTerminal
	tm.focusBottom()
	tm.a.MarkDirty()
}

// StepTermTab 切到当前仓库的下一个（d = 1）/ 上一个（d = -1）终端标签，到头了绕回来。键盘在编辑器区的终端里时，
// 挨着它的是编辑器的标签：切那些，不动底栏的。
func (tm TermMod) StepTermTab(d int) {
	r, tab, _ := tm.ActivePane()
	if tab != nil && tab.InEditor {
		tm.a.Ed().StepTab(d)
		return
	}
	if len(TermsOf(r).Tabs) < 2 {
		return
	}
	n := len(TermsOf(r).Tabs)
	tm.SelectTermTab(r, ((TermsOf(r).Sel+d)%n+n)%n)
}

// MoveTermTab 把终端标签从 from 挪到 to（拖标签）。
func (tm TermMod) MoveTermTab(r *Repo, from, to int) {
	if from == to || from < 0 || to < 0 || from >= len(TermsOf(r).Tabs) || to >= len(TermsOf(r).Tabs) {
		return
	}
	t := TermsOf(r).Tabs[from]
	TermsOf(r).Tabs = slices.Insert(slices.Delete(TermsOf(r).Tabs, from, from+1), to, t)
	TermsOf(r).Sel = to
	tm.a.MarkDirty()
}

// SplitTerm 把有键盘的那一格（ActivePane）分成两半（row 为左右，否则上下），新的一格在右 / 下，
// 从那一格 shell 现在的目录启动、拿到键盘。一个标签都没有就新开一个。
func (tm TermMod) SplitTerm(row bool) {
	r, tab, p := tm.ActivePane()
	if tab == nil {
		tm.NewTerminal(r, "")
		return
	}
	tm.SplitPane(r, tab, p, row)
}

// SplitPane 把终端标签 tab 里的一格 p 分成两半（编辑器区标签的工具栏、SplitTerm）。
func (tm TermMod) SplitPane(r *Repo, tab *TermTab, p *TermPane, row bool) {
	leaf := tab.Root.Find(p)
	if leaf == nil {
		return
	}
	if tab.PaneCount() >= MaxPanes {
		tm.a.SayNot(i18n.Tf("一个终端标签最多分 %d 格", MaxPanes))
		return
	}
	q := tm.newPane(r, tm.liveDir(p))
	q.Profile = p.Profile
	old := *leaf
	*leaf = TermNode{Row: row, Ratio: 0.5, A: &old, B: &TermNode{Leaf: q}}
	tm.GoToPane(r, tab, q) // 从标签的右键菜单分的可能不是当前标签
}

// workDir 是 shell 现在的目录：shell 报告的（OSC 7），不然是上次 lsof 读的，都没有就是启动的目录；在仓库根为 ""。
func (p *TermPane) workDir() string {
	if p.Term != nil && !p.Exited {
		if d := p.shellDir(); d != "" {
			return d
		}
	}
	return cmp.Or(p.cwd, p.Dir)
}

// liveDir 是 workDir，shell 没报告过的现在用 lsof 读。
func (tm TermMod) liveDir(p *TermPane) string {
	if p.Term != nil && !p.Exited && p.pid != 0 && p.shellDir() == "" {
		if d := tm.termCwds()([]int{p.pid})[p.pid]; d != "" {
			return d
		}
	}
	return p.workDir()
}

// ClosePane 关掉一格（⌘W、退出条上的"关闭"）：前台有命令在跑先问。分屏里关一格另一半占满，标签里最后一格关了标签也关。
func (tm TermMod) ClosePane(r *Repo, tab *TermTab, p *TermPane) {
	do := func() { tm.dropPane(r, tab, p) }
	if job := p.Job(); job != "" {
		title := tm.closeTitle(tab)
		if tab.PaneCount() > 1 {
			title = i18n.Tf("关闭“%s”里的这一格？", tm.Label(tab))
		}
		tm.a.Ask(title, jobMessage([]string{job}), i18n.T("关闭"), do)
		return
	}
	do()
}

// CloseActivePane 是 ⌘W（焦点在终端里）：关掉有键盘的那一格（编辑器区的终端里是那个标签的）。
func (tm TermMod) CloseActivePane() {
	if r, tab, p := tm.ActivePane(); p != nil {
		tm.ClosePane(r, tab, p)
	}
}

// CloseActiveTab 是菜单里的"关闭终端标签"：关掉有键盘的那一格所在的标签。
func (tm TermMod) CloseActiveTab() {
	if r, tab, _ := tm.ActivePane(); tab != nil {
		tm.CloseTermTab(r, tab)
	}
}

// CloseTermTab 关掉一个终端标签（标签上的 ×、菜单）：它的格里前台有命令在跑先问。
func (tm TermMod) CloseTermTab(r *Repo, tab *TermTab) {
	var jobs []string
	for _, p := range tab.Panes() {
		if j := p.Job(); j != "" {
			jobs = append(jobs, j)
		}
	}
	do := func() { tm.closeTab(r, tab) }
	if len(jobs) > 0 {
		tm.a.Ask(tm.closeTitle(tab), jobMessage(jobs), i18n.T("关闭"), do)
		return
	}
	do()
}

// closeTitle 是关掉一个标签之前问的标题：写上是哪一个。
func (tm TermMod) closeTitle(tab *TermTab) string { return i18n.Tf("关闭“%s”？", tm.Label(tab)) }

// jobMessage 是关闭 / 重新启动终端前问的那句话。
func jobMessage(jobs []string) string {
	named := slices.DeleteFunc(slices.Clone(jobs), func(j string) bool { return j == "?" })
	if len(named) == 0 {
		return i18n.T("终端里可能还有命令在运行，关掉会结束它。")
	}
	return i18n.Tf("“%s”还在运行，关掉终端会结束它。", strings.Join(slices.Compact(named), "”"+i18n.ListSep()+"“"))
}

func (tm TermMod) dropPane(r *Repo, tab *TermTab, p *TermPane) {
	if tabOf(r, p) != tab {
		return
	}
	rest := tab.Root.Cut(p)
	if rest == nil {
		tm.closeTab(r, tab)
		return
	}
	tm.killPane(p)
	if tab.Active == p {
		tab.Active = rest.First()
	}
	tm.numberTabs(r) // 默认名跟着第一格的终端配置
	tm.FocusTermTab(tab)
	tm.a.MarkDirty()
}

// closeTab 关掉终端标签（不问）：底栏的 dropTab，编辑器区的连它的标签一起关。
func (tm TermMod) closeTab(r *Repo, tab *TermTab) {
	if i := slices.Index(TermsOf(r).Tabs, tab); i >= 0 {
		tm.dropTab(r, i)
	} else if tab.InEditor {
		tm.closeEdTab(r, tab)
	}
}

func (tm TermMod) dropTab(r *Repo, i int) {
	for _, p := range TermsOf(r).Tabs[i].Panes() {
		tm.killPane(p)
	}
	TermsOf(r).Tabs = slices.Delete(TermsOf(r).Tabs, i, i+1)
	if TermsOf(r).Sel > i || TermsOf(r).Sel >= len(TermsOf(r).Tabs) {
		TermsOf(r).Sel = max(TermsOf(r).Sel-1, 0)
	}
	if tm.st().Rename != nil && !slices.Contains(allTerms(r), tm.st().Rename.Tab) {
		tm.st().Rename = nil
	}
	tm.numberTabs(r)
	if len(TermsOf(r).Tabs) > 0 {
		tm.a.Win().RequestTermFocus(nil)
	} else {
		tm.a.Win().DropFocus(FocusTerminal)
		tm.foldEmpty(r)
	}
	tm.a.MarkDirty()
}

// foldEmpty 在底栏正显示的终端一个都不剩（最后一个关了、挪到编辑器区了）时收起底栏，把地方还给编辑器；键盘在里面的话跟着
// 回编辑器（ui 的 keyboardBack）。正看着问题、输出时不动；别的仓库的（shell 在后台退的）也不动。再打开见 fillEmpty。
func (tm TermMod) foldEmpty(r *Repo) {
	if len(TermsOf(r).Tabs) == 0 && r == tm.TermRepo() && tm.a.W.BottomTab == BottomTerminal && tm.a.W.Lay.BottomBar {
		tm.a.Win().ToggleArea(&tm.a.W.Lay.BottomBar)
	}
}

// fillEmpty 在打开底栏时（⌘J、⇧⌘J、标题栏的按钮）开一个终端：停在终端页、而那里一个都没有的话。
func (tm TermMod) fillEmpty() {
	if r := tm.TermRepo(); tm.a.W.BottomTab == BottomTerminal && tm.CurTermTab(r) == nil {
		tm.NewTerminal(r, "")
	}
}

// killPane 关掉一格（关格、关标签、移除仓库）：shell 结束，后台的会话也关掉（没接着的按 sid 关）。
func (tm TermMod) killPane(p *TermPane) {
	tm.killLoose(p)
	p.Sid = ""
	tm.dropHist(p.hist)
	p.hist, p.feed = "", nil
	closePane(tm.a.W.Proc, p, true)
	tm.syncAgents()
}

// closePane 关掉一格的 shell：kill 为假（关窗口、换工作区）时后台的会话只断开，留在 termd 里。
func closePane(proc *Process, p *TermPane, kill bool) {
	p.gen.Cancel() // 旧 shell 的回调作废
	closeTerm(proc, p, kill)
}

// closeTerm 关掉一格的终端。在应用进程里、还没认领到进程号的，等它的 shell 退干净（最多 300 ms，一般几毫秒）：
// 不然它还挂在应用的子进程里，会被下一个排队的格按顺序认走。后台的会话 kill 为真时关掉，否则断开；还在连的，连上了照办。
// shell 已经退出了的会话也关掉（留着没用，会话里也不记它）；被别的窗口接走的（lost）只断开。
func closeTerm(proc *Process, p *TermPane, kill bool) {
	kill = kill || p.Exited && p.lost == ""
	if d := p.dial; d != nil {
		d.drop = dropDetach
		if kill {
			d.drop = dropKill
		}
		p.dial = nil
	}
	if c := p.conn; c != nil {
		if kill {
			c.Kill()
		} else {
			c.Detach()
		}
		p.conn = nil
		proc.forgetTermd()
	}
	t := p.Term
	if t == nil {
		return
	}
	p.Term = nil
	t.Close()
	if p.pid == 0 {
		select {
		case <-t.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// RestartPane 重新启动一格的 shell（在它启动的目录）：前台有命令在跑先问。
func (tm TermMod) RestartPane(r *Repo, p *TermPane) {
	tab := tabOf(r, p)
	if tab == nil {
		return
	}
	do := func() {
		if tabOf(r, p) != tab || r.Gone() { // 问的时候标签关了、仓库移除了：起了没有标签管它
			return
		}
		tm.StartPane(r, p)
		tm.GoToPane(r, tab, p)
	}
	if job := p.Job(); job != "" {
		tm.a.Ask(i18n.Tf("重新启动“%s”？", tm.Label(tab)), jobMessage([]string{job}), i18n.T("重新启动"), do)
		return
	}
	do()
}

// RestartTerm 重新启动仓库 r 底栏当前终端标签的那一格（仓库的右键菜单）；一个标签都没有就新开一个。
func (tm TermMod) RestartTerm(r *Repo) { tm.restartIn(r, tm.CurTermTab(r)) }

// RestartActive 重新启动有键盘的那一格（菜单栏、命令面板）；一个标签都没有就新开一个。
func (tm TermMod) RestartActive() {
	r, tab, _ := tm.ActivePane()
	tm.restartIn(r, tab)
}

func (tm TermMod) restartIn(r *Repo, tab *TermTab) {
	if tab == nil {
		tm.NewTerminal(r, "")
		return
	}
	if !tab.InEditor {
		tm.showTerm(r)
	}
	tm.RestartPane(r, tab.Current())
}

// TermRename 是正在改名的终端标签（双击标签）。
type TermRename struct {
	Tab  *TermTab
	Text string
	from string // 开始改时框里的：没动过就不算起了名字（默认名、在跑的命令名都会自己变）
}

// TermRenaming 是终端标签 tab 正在改名时的状态，不在改名为 nil。
func (tm TermMod) TermRenaming(tab *TermTab) *TermRename {
	if tm.st().Rename != nil && tm.st().Rename.Tab == tab {
		return tm.st().Rename
	}
	return nil
}

// Input 是改名输入框里的字（控件绑着它）。
func (e *TermRename) Input() *string { return &e.Text }

// FindInput 是这一格终端的查找框里的字（控件绑着它）。
func (p *TermPane) FindInput() *string { return &p.Find.Text }

// CancelRenameTerm 是改名时按 Esc：名字不变，键盘还给终端。
func (tm TermMod) CancelRenameTerm() {
	if tm.st().Rename != nil {
		tm.FocusTermTab(tm.st().Rename.Tab)
	}
	tm.st().Rename = nil
}

// RenameActiveTab 是菜单里的"重命名终端标签…"：给有键盘的那一格所在的标签改名，在底栏的先打开底栏。
func (tm TermMod) RenameActiveTab() {
	r, tab, _ := tm.ActivePane()
	if tab == nil {
		return
	}
	if !tab.InEditor {
		tm.showTerm(r)
	}
	tm.StartRenameTerm(r, tab)
}

// StartRenameTerm 开始给终端标签改名：标签变成输入框，里面是现在的名字。
func (tm TermMod) StartRenameTerm(r *Repo, tab *TermTab) {
	name := tm.Label(tab)
	tm.st().Rename = &TermRename{Tab: tab, Text: name, from: name}
}

// RenameTerm 给终端标签改名；空的、和默认名一样的回到默认名，没改动的照旧。
func (tm TermMod) RenameTerm(r *Repo, tab *TermTab, name string) {
	e := tm.TermRenaming(tab)
	tm.st().Rename = nil
	name = strings.TrimSpace(name)
	if e != nil && name == e.from {
		return
	}
	tab.Name = ""
	if name != tab.defName() {
		tab.Name = name
	}
	tm.numberTabs(r)
	tm.a.MarkDirty()
}

// ClearTerm 是 ⌘K（焦点在终端里）：清掉有键盘的那一格。
func (tm TermMod) ClearTerm() {
	if _, _, p := tm.ActivePane(); p != nil {
		tm.ClearPane(p)
	}
}

// ClearPane 清掉一格的屏幕和回滚（⌘K、“更多”里的“清屏”），提示符留着；全屏程序里不清。
// 后台的会话交给 termd 清（下一帧就是清过的；全屏程序里它回一声，OnNoClear 提示）。
func (tm TermMod) ClearPane(p *TermPane) {
	switch {
	case p.Term == nil:
	case p.conn != nil:
		p.conn.Clear()
	case !p.Term.ClearScreen():
		tm.a.SayNot(i18n.T("全屏程序里不清屏"))
	}
}

// FindInTerm 是“在终端里查找”（⌘F，命令面板里也有）：在有键盘的那一格上打开查找条、把键盘给它。从命令面板来的，底栏可能关着、
// 可能在问题页：先把终端露出来。
func (tm TermMod) FindInTerm() {
	r, tab, p := tm.ActivePane()
	if p == nil {
		return
	}
	if !tab.InEditor && !tm.TermHasFocus() {
		tm.showTerm(r)
	}
	tm.FindInPane(p)
}

// FindInPane 在一格上打开查找条、把键盘给它（编辑器区终端标签卡片头上的放大镜）。
func (tm TermMod) FindInPane(p *TermPane) {
	if p.Term != nil {
		p.Find.Open = true
		tm.a.Win().RequestFocusOn(FocusReq{To: FocusTermFind, Pane: p})
	}
}

// SearchTerm 在一格终端的屏幕和回滚里找 text（查找条里敲字）；空的结束查找。
func (tm TermMod) SearchTerm(p *TermPane, text string) {
	p.Find.Text = text
	if p.Term != nil {
		p.Term.Search(text)
	}
}

// StepTermFind 是 ⌘G / ⇧⌘G：选下一个（往旧的输出找）/ 上一个匹配；查找条没开先打开。
func (tm TermMod) StepTermFind(d int) {
	_, _, p := tm.ActivePane()
	if p == nil || p.Term == nil {
		return
	}
	if !p.Find.Open || p.Find.Text == "" {
		tm.FindInTerm()
		return
	}
	if d > 0 {
		p.Term.SearchNext()
	} else {
		p.Term.SearchPrevious()
	}
}

// EndTermFind 关掉一格的查找条（Esc、×），去掉高亮，键盘还给终端。
func (tm TermMod) EndTermFind(p *TermPane) {
	if p.Term != nil {
		p.Term.EndSearch()
	}
	p.Find = TermFind{}
	_, tab := tm.tabOfPane(p)
	tm.FocusTermTab(tab)
}

// RunInTerminal 把命令放进当前仓库终端（有键盘的那一格）的输入行，不回车（命令面板里"在终端运行"）。
// shell 还没启动就先启动，等它出了提示符再放；退出了的重新启动。
func (tm TermMod) RunInTerminal(line string) { tm.termInput(tm.TermRepo(), line, false, false) }

// termInput 把 line 放进仓库 r 当前终端标签有键盘的那一格的输入行（一个标签都没有、newTab 为真时新开一个），
// enter 为真时再回车；切到这个仓库、打开底栏、键盘给终端。还没启动、已经退出的那一格先（重新）启动，出了提示符再放；
// 和后台会话断了的不重新启动（那边的 shell 会跟着关掉），新开一个。
func (tm TermMod) termInput(r *Repo, line string, enter, newTab bool) {
	if line == "" {
		return
	}
	if tab := tm.CurTermTab(r); newTab || tab == nil || tab.Current().Exited && tab.Current().away() {
		tm.NewTerminal(r, "")
	}
	p := tm.CurTermTab(r).Current()
	tm.showTerm(r)
	fresh := !p.Started() || p.Exited
	if fresh {
		tm.StartPane(r, p)
	}
	if p.Term == nil && p.dial != nil { // 在连 termd：接上了再放
		p.ready = append(p.ready, func() {
			if p.Term != nil {
				tm.typeLater(p, p.Term, line, enter)
			}
		})
		return
	}
	t := p.Term
	if t == nil {
		tm.a.SayFailed(i18n.T("终端启动失败"))
		return
	}
	if !fresh {
		t.Paste(line)
		if enter {
			t.Send([]byte("\r"))
		}
		return
	}
	tm.typeLater(p, t, line, enter)
}

// runGitInTerm 把要人输入的 git 命令（line 是 git 后面的原样参数）送进仓库 r 的终端回车跑（>git）。
// 当前那一格前台有命令在跑、shell 不在这个仓库里（cd 走了、在套着的别的仓库里）就新开一个标签：免得敲进别的程序、跑错仓库。
func (tm TermMod) runGitInTerm(r *Repo, line string) {
	var p *TermPane
	if tab := tm.CurTermTab(r); tab != nil {
		p = tab.Current()
	}
	tm.joined(r, p, func() {
		tm.termInput(r, "git "+line, true, p == nil || !p.free() || !r.HasDir(tm.liveDir(p)))
	})
}

// typeLater 等终端 t 出了提示符（屏幕上有字，最多 5 秒）再把 line 放进输入行，enter 为真时再回车。
func (tm TermMod) typeLater(p *TermPane, t *terminal.Terminal, line string, enter bool) {
	core.Do(keepScope(tm.a), func(context.Context) { // 过期只认 p.Term == t，和原来一样
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for range 100 {
			select {
			case <-t.Done():
				return
			default:
			}
			if strings.TrimSpace(t.Text()) != "" {
				return
			}
			select {
			case <-t.Done():
				return
			case <-tick.C:
			}
		}
	}, func() {
		if p.Term == t {
			t.Paste(line)
			if enter {
				t.Send([]byte("\r"))
			}
		}
	})
}

// TypeInTerminal 在第一个仓库（没有仓库是 ~）的第一个终端标签里敲 line 再回车，等它出了提示符
// （调试的 WORKBENCH_TERM_CMD：量后台进程的内存、手测接回去）。
func (tm TermMod) TypeInTerminal(line string) {
	r := tm.TermRepo()
	if len(tm.a.Ws.Repos) > 0 {
		r = tm.a.Ws.Repos[0]
	}
	ts := tm.TermTabs(r)
	if len(ts) == 0 || line == "" {
		return
	}
	p := ts[0].Root.First()
	tm.EnsurePane(r, p)
	switch {
	case p.Term != nil:
		tm.typeLater(p, p.Term, line, true)
	case p.dial != nil:
		p.ready = append(p.ready, func() {
			if p.Term != nil {
				tm.typeLater(p, p.Term, line, true)
			}
		})
	}
}

// StartAllTerms 启动所有仓库所有终端标签的 shell（量内存的 WORKBENCH_TERMS=all）。
func (tm TermMod) StartAllTerms() {
	for _, r := range tm.a.Ws.Repos {
		tm.startPanes(r)
	}
}

// StartedPanes 是启动过、还开着的 shell 数（量内存、测试用）。
func (tm TermMod) StartedPanes() int {
	n := 0
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Term != nil && !p.Exited {
			n++
		}
	})
	return n
}

// applyLook 把设置里的字体、配色、选中即复制套到这个窗口每个开着的终端上（设置改了时）。
func (tm TermMod) applyLook() {
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Term != nil {
			p.Term.SetFont(tm.a.Prefs().TermFont())
			p.Term.SetTheme(tm.a.Prefs().TermTheme())
			p.Term.SetCopyOnSelect(tm.a.Prefs().copyOnSelect())
		}
	})
}

// otherDaemonPanes 是这个窗口开着的、shell 还在的终端里和"后台运行"设置 on 不一样的有几格。
func (tm TermMod) otherDaemonPanes(on bool) int {
	n := 0
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Term != nil && !p.Exited && p.Daemon() != on {
			n++
		}
	})
	return n
}

// foregroundJobs 是这个窗口的终端（后台会话的除外：只断开，命令照跑）前台在跑的命令。
func (tm TermMod) foregroundJobs() []string {
	var jobs []string
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Daemon() {
			return
		}
		if j := p.Job(); j != "" {
			jobs = append(jobs, j)
		}
	})
	return jobs
}

// repoJobs 是仓库 r 的终端（底栏的、编辑器区的，后台会话的也算：移除仓库时一起关掉）前台在跑的命令。
func (tm TermMod) repoJobs(r *Repo) []string {
	var jobs []string
	for _, t := range allTerms(r) {
		for _, p := range t.Panes() {
			if j := p.Job(); j != "" {
				jobs = append(jobs, j)
			}
		}
	}
	return jobs
}

// startPanes 起仓库 r 每个终端标签的每一格（"全都开着"测内存用）。
func (tm TermMod) startPanes(r *Repo) {
	for _, t := range tm.TermTabs(r) {
		for _, p := range t.Panes() {
			tm.EnsurePane(r, p)
		}
	}
}

// pasteText 把 s 粘进终端格 p（不回车）；shell 退出了或还没起来时不粘，回 false。
func (tm TermMod) pasteText(p *TermPane, s string) bool {
	if p.Term == nil || p.Exited {
		return false
	}
	p.Term.Paste(s)
	return true
}

// restoreTerms 放回仓库 r 的会话里记着的终端（开窗口时，真正起 shell 在 initTerms）。
func (tm TermMod) restoreTerms(r *Repo, s *workspace.Terms) { TermsOf(r).restore(s) }

func (tm TermMod) eachRepoPane(r *Repo, fn func(r *Repo, p *TermPane)) {
	rt := TermsOf(r)
	for _, t := range rt.Tabs {
		t.Root.Each(func(p *TermPane) { fn(r, p) })
	}
	for _, t := range rt.Ed {
		t.Root.Each(func(p *TermPane) { fn(r, p) })
	}
}

func (tm TermMod) eachPane(fn func(r *Repo, p *TermPane)) {
	for _, r := range tm.a.Ws.Repos {
		tm.eachRepoPane(r, fn)
	}
	if home := tm.st().home; home != nil {
		tm.eachRepoPane(home, fn)
	}
}

// tabOfPane 是格 p 所在的仓库（空工作区的家目录也算）和终端标签；关掉了都为 nil。
func (tm TermMod) tabOfPane(p *TermPane) (*Repo, *TermTab) {
	for _, r := range tm.a.Ws.Repos {
		if t := tabOf(r, p); t != nil {
			return r, t
		}
	}
	if home := tm.st().home; home != nil {
		if t := tabOf(home, p); t != nil {
			return home, t
		}
	}
	return nil, nil
}

// closeTerms 关掉仓库所有的 shell（关窗口、换工作区）：后台的会话只断开。
func closeTerms(r *Repo, proc *Process) {
	for _, t := range allTerms(r) {
		for _, p := range t.Panes() {
			closePane(proc, p, false)
		}
	}
}

// killTerms 关掉仓库所有的 shell 和它在 termd 里的会话（移除仓库），还没建过终端的仓库按会话里记的 sid 关。
func (tm TermMod) killTerms(r *Repo) {
	for _, t := range allTerms(r) {
		for _, p := range t.Panes() {
			tm.killPane(p)
		}
	}
	if s := TermsOf(r).saved; s != nil {
		for _, t := range s.Tabs {
			for _, sid := range t.Sids {
				tm.killSaved(sid)
			}
		}
		for _, h := range splitHists(s) {
			tm.dropHist(h)
		}
	}
}

// NoteTermDirs 用 lsof 读每个开着的 shell 现在的目录，记下来给会话用；在应用进程里的格的回滚写进 termhist
// （关窗口、换工作区前，同步）。所有格一次 lsof（termCwds）：在主线程上，一格一次的话终端多了关窗口就卡。
func (tm TermMod) NoteTermDirs() {
	var ps []*TermPane
	var pids []int
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Term != nil && !p.Exited && p.pid != 0 && p.shellDir() == "" {
			ps, pids = append(ps, p), append(pids, p.pid)
		}
	})
	if len(pids) > 0 {
		dirs := tm.termCwds()(pids)
		for _, p := range ps {
			if d := dirs[p.pid]; d != "" {
				p.cwd = d
			}
		}
	}
	tm.saveTermHist()
}

// termCwds 是读 shell 目录的函数：procCwds，测试里换掉。
func (tm TermMod) termCwds() func([]int) map[int]string {
	if f := tm.a.W.Host.cwds; f != nil {
		return f
	}
	timeout := tm.a.W.Proc.CwdTimeout
	return func(pids []int) map[int]string { return procCwds(pids, timeout) }
}

// noteTermDirsLater 是后台的 NoteTermDirs，读完有变化再存一次（窗口切走时）。
func (tm TermMod) noteTermDirsLater() {
	type job struct {
		p   *TermPane
		pid int
	}
	var jobs []job
	tm.eachPane(func(_ *Repo, p *TermPane) {
		if p.Term != nil && !p.Exited && p.pid != 0 && p.shellDir() == "" {
			jobs = append(jobs, job{p, p.pid})
		}
	})
	if len(jobs) == 0 || tm.a.W.Update == nil {
		return
	}
	cwds := tm.termCwds()
	core.Go(wsScope(tm.a), func(context.Context) (map[int]string, error) { // 换工作区前 switchTo 已经同步记过目录：旧的格不用再填
		pids := make([]int, len(jobs))
		for i, j := range jobs {
			pids[i] = j.pid
		}
		return cwds(pids), nil
	}, func(dirs map[int]string, err error) {
		if err != nil {
			return
		}
		changed := false
		for _, j := range jobs {
			if d := dirs[j.pid]; d != "" && j.p.pid == j.pid && j.p.cwd != d {
				j.p.cwd, changed = d, true
			}
		}
		if changed {
			tm.a.MarkDirty()
		}
	})
}

// sessionTerms 是仓库的终端标签在会话里的样子：名字、顺序、shell 的目录和 termd 的会话，分了屏或者有回滚的
// 再记分屏树（Split）。没建过的照搬上次记的；只有一个没改名、在仓库根、不在后台、没有回滚的标签时为 nil（不记）。
// 编辑器区的排在底栏的后面（Active 还是底栏的下标），记 InEditor 和号（会话里的 docs.Term 标签按号对上）。
func (tm TermMod) sessionTerms(r *Repo) *workspace.Terms {
	if !TermsOf(r).inited {
		return TermsOf(r).saved
	}
	ts := &workspace.Terms{Active: TermsOf(r).Sel}
	for _, t := range allTerms(r) {
		if len(ts.Tabs) == workspace.MaxTermTabs {
			break
		}
		p := t.Active
		if p == nil || t.Root.Find(p) == nil {
			p = t.Root.First()
		}
		dir := p.workDir()
		if atRoot(r, dir) {
			dir = ""
		}
		var sids []string
		for _, q := range t.Panes() {
			if sid := q.savedSid(); sid != "" {
				sids = append(sids, sid)
			}
		}
		tt := workspace.TermTab{Name: t.Name, Dir: dir, Sids: sids}
		if t.InEditor {
			tt.InEditor, tt.Num = true, t.Num
		}
		if p := t.Root.Leaf; p == nil || p.hist != "" || p.Profile != "" {
			tt.Split = tm.splitOf(r, t.Root)
		}
		ts.Tabs = append(ts.Tabs, tt)
	}
	if len(ts.Tabs) == 0 || len(ts.Tabs) == 1 && ts.Tabs[0].Name == "" && ts.Tabs[0].Dir == "" && len(ts.Tabs[0].Sids) == 0 && ts.Tabs[0].Split == nil && !ts.Tabs[0].InEditor {
		return nil
	}
	ts.Active = min(ts.Active, len(ts.Tabs)-1)
	return ts
}

// atRoot 是 dir 就是仓库根（lsof 读到的是解开链接的路径，/var 读成 /private/var）。
func atRoot(r *Repo, dir string) bool {
	if dir == "" || dir == r.Root {
		return true
	}
	real, err := filepath.EvalSymlinks(r.Root)
	return err == nil && dir == real
}
