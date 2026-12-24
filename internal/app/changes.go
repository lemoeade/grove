package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/lemoeade/grove/internal/repo"

	"github.com/egoist/mygo/ui"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// GitMod 是 Git 面板模块：改动列表、暂存、贮藏、提交框。零值不能用：从 App.Git() 拿。
type GitMod struct{ a *App }

// Git 是 Git 面板模块：改动列表、暂存、贮藏、提交框。
func (a *App) Git() GitMod { return GitMod{a} }

// st 是这个工作区里Git 栏模块的状态。每次现取：换了工作区，拿到的是新的那份。
func (gm GitMod) st() *GitPanel { return &gm.a.Ws.Git }

// GitPanel 是 Git 栏（Workspace 那一份）的状态：选中的行和多选、停在工作树 / 贮藏 / 未跟踪目录上的选中、
// 展开着的工作树、操作之后选中落到哪、上次套上的显示开关。只有 Git 栏的文件碰它的字段。
type GitPanel struct {
	at          *Repo              // Git 命令管的仓库，见 GitRepo
	atDoc       *docs.Doc          // at 对过的当前标签：换了标签才跟过去（followDoc）
	Sel         ChangeKey          // Git 栏里选中的行，零值为没有。行不见了（组收起来、状态重读）时它就哪一行也不是
	held        ChangeKey          // 选中停在这个没有标签的行上（工作树、贮藏、未跟踪目录），零值为没有
	heldDoc     *docs.Doc          // 停上去时的当前标签：换了标签选中就跟着标签走
	WtExp       *WtExpand          // Git 栏里展开着的工作树（wtstate.go），nil 为没有
	Chosen      *ui.Set[ChangeKey] // Git 栏里选中的行（⌘点、⇧点、⌘A 多选），见 ChosenChanges；单选时就是 Sel 那行
	multi       bool               // 选着好几行（点击不预览），只要当前标签还是 multiDoc 就留着，见 syncChangeSel
	multiDoc    *docs.Doc
	after       gitAfter // 暂存 / 取消暂存 / 丢弃了选中的行之后，那行没了时选中落到哪（gitchosen.go）
	wtShowOn    bool     // 上次套上的"在 Git 栏显示工作树"（syncShownGroups 比它认出开关变了）
	stashShowOn bool     // 上次套上的"在 Git 栏显示贮藏"

	wtAg      wtAgentFrame        // 这一帧算过的各工作树上的 agent（wtstate.go）
	rowsCache rowCache[ChangeRow] // GitRows 上次的行
}

// initChosen 给多选一个空的集合：界面跟着它，工作区在就一直是这一个。
func (s *GitPanel) initChosen() { s.Chosen = ui.NewSet[ChangeKey]() }

func panelExtKey() repo.ExtKey[RepoPanel] { return repo.ExtKey[RepoPanel]{Name: "app.panel"} }

// PanelOf 是仓库 r 在 Git 栏里那一段的状态（仓库上的挂件，第一次要时建）。
func PanelOf(r *Repo) *RepoPanel { return repo.Ext(r, panelExtKey()) }

// RepoPanel 是 Git 栏里一个仓库段的状态：折叠、点过的分组、展开着的工作树块 / 贮藏 / 未跟踪目录、提交框。
type RepoPanel struct {
	Fold       int                      // Git 栏里这个仓库段的折叠：FoldAuto / FoldOpen / FoldClosed
	Toggled    map[string]bool          // Git 栏里这个仓库段点过、和默认（贮藏收着，别的展开）反过来的分组（GroupKey）
	CommitOpen bool                     // 用户点开了段底的"提交…"
	WtOpen     bool                     // Git 栏里"工作树"块展开着（记在会话的 wtOpen）
	wtAuto     bool                     // 有工作树在跑或可合并：组收着也接着算状态、盯着目录（SyncWtAuto 每帧对）
	StashOpen  map[string]bool          // 展开看文件的贮藏（Stash.Hash，stash.go，不保存）
	StashFiles map[string][]git.Change  // 读过的贮藏改了的文件（按 Stash.Hash；贮藏的内容不会变，收起了也留着，贮藏没了才删）；展开着却还没有的是在读
	StashPeek  map[string]git.StashPeek // 各条贮藏里有几个文件、叫什么（按 Stash.Hash，stashing.go）；没有的是还没读
	peeking    bool                     // 正在读 StashPeek
	DirOpen    map[string]bool          // Git 栏里展开着的未跟踪目录（Change.Path，untracked.go），不保存：换了工作区仓库是新的，自然清掉
	CommitMsg  string
	Amend      bool   // 提交框里勾着"修改上一次提交"
	amendKeep  string // 勾上之前框里写着的（取消勾选时放回去）
	amendMsg   string // 勾上时填进去的上一次提交的信息
	amendHead  string // amendMsg 是哪个提交的：勾着的时候 HEAD 挪了，要改的就不是它了
	msgPos     int    // 提交框里 ↑ 翻到提交信息历史的第几条（从 1 起），0 为没在翻
	ver        int    // 面板展开 / 折叠变化计数（供 GitRows 缓存校验）
}

// unfold 展开仓库段（跳到它的时候）。
func (p *RepoPanel) unfold() { p.Fold = FoldOpen; p.ver++ }

// amending 是提交框里勾着“修改上一次提交”。
func (p *RepoPanel) amending() bool { return p.Amend }

// hasMessage 是提交框里写了字（不算空白）。
func (p *RepoPanel) hasMessage() bool { return strings.TrimSpace(p.CommitMsg) != "" }

// savePanel 把仓库 r 的 Git 栏段的折叠、点过的分组、工作树块记进会话 s。
func (gm GitMod) savePanel(s *workspace.Session, r *Repo) { PanelOf(r).save(s, r.Root) }

// restorePanel 照会话 s 放回仓库 r 的 Git 栏段的折叠、点过的分组、工作树块。
func (gm GitMod) restorePanel(s *workspace.Session, r *Repo) { PanelOf(r).restore(s, r.Root) }

// foldName 是 Git 栏仓库段的折叠在 state.json 里的写法。
func foldName(fold int) string {
	switch fold {
	case FoldOpen:
		return "open"
	case FoldClosed:
		return "closed"
	}
	return ""
}

// knownGroupKey 是 state.json 里认得的分组键；别的（手改坏的、以后版本加的、旧的 "untracked"）读的时候扔掉。
func knownGroupKey(g string) bool {
	switch g {
	case GroupConflict, GroupStaged, GroupUnstaged, GroupStash:
		return true
	}
	return false
}

// save 把这个仓库段的折叠、点过的分组、工作树块记进会话 s（root 是仓库根）。
func (p *RepoPanel) save(s *workspace.Session, root string) {
	if fold := foldName(p.Fold); fold != "" {
		if s.Git == nil {
			s.Git = map[string]string{}
		}
		s.Git[root] = fold
	}
	if groups := slices.Sorted(maps.Keys(p.Toggled)); len(groups) > 0 {
		if s.Groups == nil {
			s.Groups = map[string][]string{}
		}
		s.Groups[root] = groups
	}
	if p.WtOpen {
		s.WtOpen = append(s.WtOpen, root)
	}
}

// restore 照会话 s 放回这个仓库段的折叠、分组、工作树块。
func (p *RepoPanel) restore(s *workspace.Session, root string) {
	switch s.Git[root] {
	case "open":
		p.Fold = FoldOpen
	case "closed":
		p.Fold = FoldClosed
	}
	p.Toggled = nil
	for _, g := range s.Groups[root] {
		if knownGroupKey(g) {
			if p.Toggled == nil {
				p.Toggled = map[string]bool{}
			}
			p.Toggled[g] = true
		}
	}
	p.WtOpen = slices.Contains(s.WtOpen, root)
	p.ver++
}

func (g *GitPanel) init(showWt, showStash bool) {
	g.wtShowOn, g.stashShowOn = showWt, showStash
}

// clearChosen 清掉 Git 栏的多选（仓库删了，键可能指着它）。
func (gm GitMod) clearChosen() { gm.st().Chosen.Clear() }

// leaveWorktree 是工作树 wt 的历史不看了：Git 栏的选中停在它上面的话放开，回 true（调的人重新对一下选中）。
func (gm GitMod) leaveWorktree(wt string) bool { return gm.st().leaveWorktree(wt) }

// leaveWorktree 是工作树 wt 的历史不看了：选中停在它上面的话放开，回 true（调的人重新对一下选中）。
func (g *GitPanel) leaveWorktree(wt string) bool {
	if g.held.kind != RowWorktree || g.held.path != wt {
		return false
	}
	g.held = ChangeKey{}
	return true
}

// hold 让选中停在没有标签的那一行 k 上：当前标签还是现在这个、那一行还在，就不跟着标签走（docChangeRow）。
func (gm GitMod) hold(k ChangeKey) {
	gm.st().held, gm.st().heldDoc = k, gm.a.Ed().CurrentDoc()
}

// ChangeSelection 是 Git 栏里选中的多行。
func (gm GitMod) ChangeSelection() *ui.Set[ChangeKey] { return gm.st().Chosen }

// 这个文件是侧栏 Git 模式的变更列表：工作区里所有仓库同时列出，一个仓库一段（段头贴在顶上），
// 段头下面是横幅、这个仓库的提交框，再按冲突 / 已暂存 / 改动分组（未跟踪的文件和未暂存的改动同在"改动"一组，接在已跟踪的后面），
// 然后是工作树、贮藏（设置里开了"在 Git 栏显示工作树 / 贮藏"才有，默认收着）。选中一项就在主区的预览 Diff 标签里看它
// （"diff 跟着选择走"），并把当前仓库切到它所在的仓库。

// RowKind 是 Git 栏一行的种类。
type RowKind int

const (
	RowRepo      RowKind = iota // 仓库的段头（列表的 Header：滚动时贴在顶上，不会被选中）
	RowGroup                    // 段里的分组标题：冲突 / 已暂存 / 未暂存（含未跟踪）
	RowChange                   // 一项变更
	RowNote                     // 说明：没有未提交的变更、读取失败
	RowCommit                   // 提交框（横幅下面、改动分组上面）
	RowStashes                  // 贮藏的分组标题
	RowStash                    // 一条贮藏
	RowWorktrees                // "工作树"块的标题（worktrees.go）
	RowWorktree                 // 一个工作树
	RowOngoing                  // 段头下面的横幅：合并 / 变基 / 拣选 / 还原停在一半（ongoing.go），继续 / 跳过 / 中止
	RowStashFile                // 展开的贮藏下面的一个文件（Stash 是那条贮藏，Change 是 InCommit 的文件）
	RowWtSummary                // 展开的工作树下面的摘要行：提交数、文件数、行数，审查、合并到 main
	RowWtFile                   // 展开的工作树比主分支多出的一个文件（main...分支，Change 是 Range 的）
	RowWtTerm                   // 展开的工作树上的终端（有 agent 时）：前台进程、多久以前，点它跳过去
)

// 分组在 GroupToggled 和 state.json 里的键。以前未跟踪单独一组（键 "untracked"），会话里留着的旧键读的时候扔掉。
const (
	GroupConflict = "conflict"
	GroupStaged   = "staged"
	GroupUnstaged = "unstaged"
	GroupStash    = "stash"
)

// GroupKey 是一组变更的键：未跟踪的和未暂存的同组。
func GroupKey(k git.Kind) string {
	switch k {
	case git.Conflict:
		return GroupConflict
	case git.Staged:
		return GroupStaged
	}
	return GroupUnstaged
}

// groupKind 是变更 k 所在分组的种类（分组标题的 Change.Kind）：未跟踪的归到未暂存。
func groupKind(k git.Kind) git.Kind {
	if k == git.Untracked {
		return git.Unstaged
	}
	return k
}

// GroupOpen 是仓库段里的这一组展开着：默认贮藏收着（很少要看，一条条列出来占地方）、别的展开，点过分组标题就反过来。
func (p *RepoPanel) GroupOpen(key string) bool { return groupOpenByDefault(key) != p.Toggled[key] }

func groupOpenByDefault(key string) bool { return key != GroupStash }

// ToggleGitGroup 收起 / 展开仓库段里的一组（点分组标题），记进 state.json。
func (gm GitMod) ToggleGitGroup(r *Repo, key string) {
	if PanelOf(r).Toggled == nil {
		PanelOf(r).Toggled = map[string]bool{}
	}
	if PanelOf(r).Toggled[key] {
		delete(PanelOf(r).Toggled, key)
	} else {
		PanelOf(r).Toggled[key] = true
	}
	PanelOf(r).ver++
	gm.syncChangeSel() // 选中的那项收进去了就不选
	gm.a.MarkDirty()
}

// ChangeRow 是 Git 栏的一行。
type ChangeRow struct {
	Kind   RowKind
	Repo   *Repo
	Title  string     // 分组标题、说明
	Count  int        // 分组的条数
	Group  string     // RowGroup / RowStashes：分组的键（GroupKey）
	Change git.Change // RowChange：那项变更；RowGroup：只有 Kind 有意义；RowStashFile：贮藏里的文件
	Stash  git.Stash  // RowStash：那条贮藏；RowStashFile 和展开的贮藏下面的说明：它所在的贮藏
	Wt     Worktree   // RowWorktree：那个工作树
	InDir  string     // 展开的未跟踪目录下面的行（RowChange 是里面的一个文件，RowNote 是“读取中…”“还有更多”）：那个目录的 Path
}

// Shape 是决定这一行摆成什么样的部分：分组的条数、进行中的操作的说明会自己变，跟着它们的字自己换，不用重做行。
func (cr ChangeRow) Shape() ChangeRow {
	switch cr.Kind {
	case RowGroup, RowStashes, RowWorktrees:
		cr.Count = 0
	case RowOngoing:
		cr.Title = ""
	}
	return cr
}

// ChangeKey 是 Git 栏一行的身份（列表的 Key、多选的 GitChosen）：仓库、种类、分组和路径。
type ChangeKey struct {
	root string
	kind RowKind
	ck   git.Kind
	path string
}

// Key 是这一行在列表里的身份。
func (cr ChangeRow) Key() ChangeKey {
	switch cr.Kind {
	case RowStash:
		return ChangeKey{cr.Repo.Root, cr.Kind, 0, cr.Stash.Hash}
	case RowStashFile:
		return ChangeKey{cr.Repo.Root, cr.Kind, 0, cr.Stash.Hash + ":" + cr.Change.Path}
	case RowWorktree, RowWtSummary, RowWtTerm:
		return ChangeKey{cr.Repo.Root, cr.Kind, 0, cr.Wt.Path}
	case RowWtFile:
		return ChangeKey{cr.Repo.Root, cr.Kind, 0, cr.Wt.Path + ":" + cr.Change.Path}
	case RowNote: // 一个仓库段里可以有好几条说明（没有改动、展开的贮藏在读（好几条同时在读）、展开的未跟踪目录还有更多）
		return ChangeKey{cr.Repo.Root, cr.Kind, 0, cr.InDir + cr.Stash.Hash + ":" + cr.Title}
	}
	return ChangeKey{cr.Repo.Root, cr.Kind, cr.Change.Kind, cr.Change.Path}
}

// 仓库段的折叠：默认按有没有改动（有改动展开、干净的收成一行；有工作树（设置里开了显示工作树时）、合并 / 变基停在一半的也展开，让"工作树"块和横幅看得见），
// 点过箭头就按用户的。
const (
	FoldAuto = iota
	FoldOpen
	FoldClosed
)

// GitOpen 是这个仓库在 Git 栏里展开着。
func (gm GitMod) GitOpen(r *Repo) bool {
	if r.Plain {
		return false // 普通文件夹只有段头
	}
	if gm.a.Ws.OneRepo() != nil { // 没有段头，收起来就没处点开了
		return true
	}
	switch PanelOf(r).Fold {
	case FoldOpen:
		return true
	case FoldClosed:
		return false
	}
	return r.Err != nil || r.Status.Count > 0 || gm.WtListed(r) || r.Extra.Ongoing != git.NoOp // 合并都用了我的、干净了也要看得见横幅
}

// ToggleGitRepo 展开 / 收起 Git 栏里的一个仓库段，记进 state.json。
func (gm GitMod) ToggleGitRepo(r *Repo) {
	if r.Plain || gm.a.Ws.OneRepo() != nil {
		return
	}
	if gm.GitOpen(r) {
		PanelOf(r).Fold = FoldClosed
	} else {
		PanelOf(r).Fold = FoldOpen
	}
	PanelOf(r).ver++
	gm.a.MarkDirty()
}

// SetAllGitOpen 展开 / 收起 Git 栏里所有仓库段（段头那排的按钮），记进 state.json。普通文件夹不算。
func (gm GitMod) SetAllGitOpen(open bool) {
	for _, r := range gm.a.Ws.Repos {
		if r.Plain {
			continue
		}
		PanelOf(r).Fold = FoldClosed
		if open {
			PanelOf(r).Fold = FoldOpen
		}
		PanelOf(r).ver++
	}
	gm.a.MarkDirty()
}

// AllGitOpen 是 Git 栏里所有仓库段都展开着（普通文件夹不算）。
func (gm GitMod) AllGitOpen() bool {
	return !slices.ContainsFunc(gm.a.Ws.Repos, func(r *Repo) bool { return !r.Plain && !gm.GitOpen(r) })
}

// CommitShown 是提交框展开着：用户点开了、写了信息、在修改上一次提交，或有已暂存的改动。合并、变基停在一半时不因为有已暂存的
// 就展开：那时候该点的是横幅上的（OngoingStep），两个主按钮不知道点哪个。
func CommitShown(r *Repo) bool {
	p := PanelOf(r)
	return p.CommitOpen || p.CommitMsg != "" || p.Amend || r.Status.Staged > 0 && r.Extra.Ongoing == git.NoOp
}

// OpenCommit 点开仓库段里的"提交…"，下一帧焦点给提交信息框。
func (gm GitMod) OpenCommit(r *Repo) {
	PanelOf(r).CommitOpen = true
	gm.a.Win().RequestFocusOn(FocusReq{To: FocusCommit, Repo: r})
	if !gm.GitOpen(r) {
		PanelOf(r).Fold = FoldOpen
	}
	PanelOf(r).ver++
	gm.a.UseRepo(r)
}

// ToggleShowWorktrees 开关 Git 栏里的工作树（视图菜单，和设置 → Git 那一项是同一个）；打开时切到 Git 栏，一个都没有时说一句。
func (gm GitMod) ToggleShowWorktrees() {
	gm.toggleShown(&gm.a.W.Shared.Settings.ShowWorktrees, i18n.T("现在没有别的工作树，有了会列在 Git 栏里"), (*Repo).HasWorktrees)
}

// ToggleShowStashes 开关 Git 栏里的贮藏，同上。
func (gm GitMod) ToggleShowStashes() {
	gm.toggleShown(&gm.a.W.Shared.Settings.ShowStashes, i18n.T("现在没有贮藏，有了会列在 Git 栏里"), func(r *Repo) bool { return r.Extra.StashCount() > 0 })
}

func (gm GitMod) toggleShown(on *bool, none string, has func(*Repo) bool) {
	*on = !*on
	if *on {
		gm.a.Ed().ShowSidebar(workspace.ModeGit)
		if !slices.ContainsFunc(gm.a.Ws.Repos, has) {
			gm.a.Say(none)
		}
	}
	gm.a.Prefs().SettingsChanged()
}

// rowsDeps 是 GitRows 由哪些东西定，挨个比一遍就知道要不要重来。读到的状态、贮藏、工作树列表都是整片换的：认那一片
// 在不在原处就够了，不看里面；展开、收起和展开后读到的文件归 RepoPanel.ver 管。
func (gm GitMod) rowsDeps() []any {
	set, x := gm.a.W.Settings(), gm.st().WtExp
	deps := []any{i18n.Lang(), set.ShowWorktrees, set.ShowStashes, x}
	if x != nil {
		deps = append(deps, unsafe.SliceData(x.Files), len(x.Files))
	}
	for _, r := range gm.a.Ws.Repos {
		deps = append(deps, r, PanelOf(r).ver, gm.GitOpen(r), CommitShown(r), r.Loaded, r.LoadedAt, fmt.Sprint(r.Err),
			unsafe.SliceData(r.Status.Changes), r.Status.Count, unsafe.SliceData(r.Extra.Stashes), r.Extra.StashMore, fmt.Sprint(r.Extra.StashErr), r.Extra.Ongoing, r.Extra.Progress,
			unsafe.SliceData(r.Wt.List), gm.WtListed(r), fmt.Sprint(r.Wt.Err))
		if gm.WtShown(r) {
			for _, w := range gm.SortedWorktrees(r) { // 合并了、目录没了的会挪到后面
				deps = append(deps, w.Path, gm.a.Term().agentHasPane(gm.WtAgent(r, w)))
			}
		}
	}
	return deps
}

// GitRows 是 Git 栏现在的行：每个仓库一段，按列表里仓库的顺序。没变时给的是同一片，调用的人不能改它：
// 一次跳里要看好几遍，几千个改动时每次重建要一毫秒左右，界面也靠它在不在原处认出没变（ui 的 gitItems）。
func (gm GitMod) GitRows() []ChangeRow {
	g := gm.st()
	return g.rowsCache.get(gm.rowsDeps(), func() (rows []ChangeRow) {
		one := gm.a.Ws.OneRepo() != nil // 整栏就是它：没有段头，栏顶那一行管它
		for _, r := range gm.a.Ws.Repos {
			if !one {
				rows = append(rows, ChangeRow{Kind: RowRepo, Repo: r})
			}
			if gm.GitOpen(r) {
				rows = gm.appendRepo(rows, r)
			}
		}
		return rows
	})
}

// appendRepo 加上展开着的仓库段段头下面的行。
func (gm GitMod) appendRepo(rows []ChangeRow, r *Repo) []ChangeRow {
	set := gm.a.W.Settings()
	switch {
	case r.Err != nil:
		return append(rows, ChangeRow{Kind: RowNote, Repo: r, Title: r.Err.Error()})
	case !r.Loaded: // 段头在转圈
		return rows
	}
	if r.Extra.Ongoing != git.NoOp {
		rows = append(rows, ChangeRow{Kind: RowOngoing, Repo: r, Title: OngoingTitle(r)})
	}
	// 提交框在改动上面：文件多时不用滚到段底才够得着。
	// 干净的仓库也能修改上一次提交（只改信息）
	if CommitShown(r) || r.Status.Count > 0 && r.Extra.Ongoing == git.NoOp {
		rows = append(rows, ChangeRow{Kind: RowCommit, Repo: r})
	}
	if r.Status.Count > 0 {
		rows = appendChanges(rows, r)
	}
	if gm.a.Ws.OneRepo() != nil && r.Status.Count == 0 && r.Extra.Ongoing == git.NoOp && !CommitShown(r) {
		// 只有一个仓库又干净：没有段头，不写一句就是一片空白；下面有没有工作树、贮藏都写
		rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, Title: i18n.T("没有未提交的改动")})
	}
	// 工作树、贮藏是仓库里别的地方的东西，都在改动下面，不把提交框和改动往下挤
	if gm.WtListed(r) {
		rows = gm.appendWorktrees(rows, r)
	}
	return appendStashes(rows, r, set)
}

// appendWorktrees 加上仓库的"工作树"块：一行组头，展开时下面每个工作树一行（按名字排，SortedWorktrees）；
// 展开着的那个工作树下面是摘要、比主分支多出的文件和（有 agent 时）终端。列表读不出来时组头下面写一句，收着也写。
func (gm GitMod) appendWorktrees(rows []ChangeRow, r *Repo) []ChangeRow {
	rows = append(rows, ChangeRow{Kind: RowWorktrees, Repo: r, Title: i18n.T("工作树"), Count: len(r.Wt.List)})
	if err := r.Wt.Err; err != nil {
		rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, Title: i18n.Tf("工作树读不出来：%s", err)})
	}
	if !gm.WtShown(r) {
		return rows
	}
	for _, w := range gm.SortedWorktrees(r) {
		rows = append(rows, ChangeRow{Kind: RowWorktree, Repo: r, Wt: w})
		if !gm.WtExpanded(r, w) || w.Main {
			continue
		}
		x := gm.st().WtExp
		rows = append(rows, ChangeRow{Kind: RowWtSummary, Repo: r, Wt: w})
		for _, f := range x.Files {
			rows = append(rows, ChangeRow{Kind: RowWtFile, Repo: r, Wt: w, Change: f})
		}
		if gm.a.Term().agentHasPane(gm.WtAgent(r, w)) { // 工作树里有开着的终端格
			rows = append(rows, ChangeRow{Kind: RowWtTerm, Repo: r, Wt: w})
		}
	}
	return rows
}

// appendStashes 加上仓库的贮藏（有的话）：一个分组标题，下面每条一行；展开的那条下面是它的文件。
func appendStashes(rows []ChangeRow, r *Repo, set *workspace.Settings) []ChangeRow {
	if r.Extra.StashCount() == 0 && r.Extra.StashErr == nil || !set.ShowStashes { // 设置里没开"在 Git 栏显示贮藏"
		return rows
	}
	rows = append(rows, ChangeRow{Kind: RowStashes, Repo: r, Title: i18n.T("贮藏"), Count: r.Extra.StashCount(), Group: GroupStash})
	if err := r.Extra.StashErr; err != nil { // 收着也写
		return append(rows, ChangeRow{Kind: RowNote, Repo: r, Group: GroupStash, Title: i18n.Tf("贮藏读不出来：%s", err)})
	}
	if !PanelOf(r).GroupOpen(GroupStash) {
		return rows
	}
	for _, s := range r.Extra.Stashes {
		rows = append(rows, ChangeRow{Kind: RowStash, Repo: r, Stash: s})
		if !PanelOf(r).StashOpen[s.Hash] {
			continue
		}
		fs, read := PanelOf(r).StashFiles[s.Hash]
		switch {
		case !read:
			rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, Stash: s, Title: i18n.T("读取中…")})
		case len(fs) == 0:
			rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, Stash: s, Title: i18n.T("这条贮藏是空的")})
		}
		for _, ch := range fs {
			rows = append(rows, ChangeRow{Kind: RowStashFile, Repo: r, Stash: s, Change: ch})
		}
	}
	if n := r.Extra.StashMore; n > 0 {
		rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, Group: GroupStash, Title: i18n.Tn("还有 %d 条更早的", n)})
	}
	return rows
}

// groupTitle 是分组标题上的字。未暂存这一组含未跟踪的文件，叫"改动"，和"已暂存"并排一眼能分开。
func groupTitle(k git.Kind) string {
	if k == git.Unstaged {
		return i18n.T("改动")
	}
	return k.String()
}

// appendChanges 加上一个仓库按种类分好组的变更（Status.Changes 已经按组排好）；收起的组只有标题。
// 未跟踪的接在未暂存的后面、同在一组（标题是未暂存，只有未跟踪的时也是），顺序照 Status.Changes 不动；
// 行上的 Change.Kind 还是各自的（字母、颜色、丢弃、暂存、目录展开都照旧）。
func appendChanges(rows []ChangeRow, r *Repo) []ChangeRow {
	last, open := git.Kind(-1), true
	for _, ch := range r.Status.Changes {
		if k := groupKind(ch.Kind); k != last {
			last = k
			key := GroupKey(k)
			open = PanelOf(r).GroupOpen(key)
			rows = append(rows, ChangeRow{Kind: RowGroup, Repo: r, Title: groupTitle(k), Count: groupCount(r.Status, k),
				Change: git.Change{Kind: k}, Group: key})
			if open { // 行不小，几千个改动一点点扩的话要多分配好几倍
				rows = slices.Grow(rows, groupCount(r.Status, k))
			}
		}
		if open {
			rows = append(rows, ChangeRow{Kind: RowChange, Repo: r, Change: ch})
			if ch.Dir && PanelOf(r).DirOpen[ch.Path] {
				rows = appendDirFiles(rows, r, ch.Path)
			}
		}
	}
	return rows
}

// groupCount 是仓库里某一组变更的条数：未暂存一组算上未跟踪的。
func groupCount(st git.Status, k git.Kind) int {
	switch k {
	case git.Conflict:
		return st.Conflicts
	case git.Staged:
		return st.Staged
	}
	return st.Unstaged + st.Untracked
}

// GitSel 是 Git 栏里选中的那一行的键（没有是零值）；它现在在第几行见 GitSelRow。
func (gm GitMod) GitSel() ChangeKey { return gm.st().Sel }

// GitSelRow 是选中的那一行在 GitRows 里的行号，没有、收起来了为 -1。
func (gm GitMod) GitSelRow() int { return keyRow(gm.GitRows(), gm.st().Sel) }

// GitPick 是选中怎么挪过去的。
type GitPick int

const (
	PickKeys  GitPick = iota // 方向键
	PickClick                // 点了一下
	PickPin                  // 双击
	PickEnter                // 回车
)

// PickGitRow 处理 Git 栏里的点击 / 方向键 / 双击 / 回车：选中挪到 k 那一行，落在一项变更、一个工作树、一条贮藏或贮藏里的文件上；
// 键盘还停在分组标题上（回车、← → 收起 / 展开它），鼠标点标题不算选中。走到段头、说明或提交框时按方向跳到下一个能停的行
// （那边没有了就留在原处）；点在它们上面不算选中。
// 选中一项变更（或贮藏里的文件）就把当前仓库切到它的仓库，在预览 Diff 标签里显示；双击、回车时固定这个标签。
// 选中一个工作树是右栏看它的分支历史，开着的 Diff 不动；点它、回车展开（方向键只是停在上面，不然每过一行下面都跟着跳），
// 双击在工作区中打开由那一行管。
// 选中一条贮藏、一个未跟踪目录只是停在上面（点它展开 / 收起由那一行自己管），回车展开 / 收起。← → 见 FoldGitRow。
// 选了好几行（⌘点、⇧点、⌘A，见 gitchosen.go）时点击不预览，回车把选中的改动都开成固定的 Diff。
func (gm GitMod) PickGitRow(k ChangeKey, how GitPick) {
	g := gm.st()
	pin, enter := how >= PickPin, how == PickEnter
	was := g.Sel
	g.Sel = k
	switch n := g.Chosen.Len(); {
	case n > 1, n == 1 && !g.Chosen.Has(k):
		// 选了好几行，或 ⌘点把光标那行取消了（光标还在它上面）
		g.multi, g.multiDoc = true, gm.a.Ed().CurrentDoc()
		if pin {
			gm.OpenDiffs(gm.ChosenChanges())
		}
		return
	case n == 0 && !pin:
		return // ⌘点把唯一选中的那行取消了
	}
	g.multi = false
	g.after = gitAfter{} // 用户自己挪了选中
	rows := gm.GitRows()
	sel := keyRow(rows, k)
	stop := canStop
	if how == PickKeys || enter {
		stop = keyStop
	}
	if sel >= 0 && !stop(rows[sel].Kind) {
		if how != PickKeys {
			gm.syncChangeSel()
			return
		}
		from, d := keyRow(rows, was), 1
		if sel < from {
			d = -1
		}
		if sel = nextStop(rows, sel, d, keyStop); sel < 0 && from >= 0 && keyStop(rows[from].Kind) {
			sel = from
		}
	}
	gm.selectGit(rows, sel)
	g.held = ChangeKey{}
	if sel < 0 {
		return
	}
	cr := rows[sel]
	switch cr.Kind {
	case RowWorktree:
		gm.hold(cr.Key())
		gm.pickWorktree(cr, how)
		return
	case RowWtFile: // main...分支 的一个文件：开它的 Diff，选中跟着那个 Diff 标签（docChangeRow）
		gm.a.Ops().openInList(cr.Repo, cr.Change, g.WtExp.Files, pin)
		return
	}
	gm.a.Hist().clearRefHistories(nil) // "点别处"：右栏不再看工作树的历史
	if cr.Kind == RowStash || isHead(cr.Kind) {
		gm.a.UseRepo(cr.Repo)
		gm.hold(cr.Key())
		if enter { // 鼠标的单击、双击是那一行自己的
			gm.setRowOpen(cr, !gm.rowOpen(cr))
		}
		return
	}
	gm.showChange(cr, pin)
	if cr.Change.Dir && enter { // 未跟踪目录：回车展开 / 收起
		gm.ToggleUntrackedDir(cr.Repo, cr.Change.Path)
	}
}

// pickWorktree：右栏看工作树那一行的历史；点它就展开（同时只展开一个），回车展开 / 收起，双击在工作区中打开（那一行自己管）。
func (gm GitMod) pickWorktree(cr ChangeRow, how GitPick) {
	switch how {
	case PickEnter:
		gm.ToggleWorktree(cr.Repo, cr.Wt)
		return
	case PickPin:
		return
	case PickClick:
		gm.ExpandWorktree(cr.Repo, cr.Wt)
	}
	gm.a.Hist().clearRefHistories(cr.Repo)
	gm.a.Hist().viewWorktree(cr.Repo, cr.Wt)
}

// canStop 是 Git 栏的选中能停在这种行上：一项变更、一个工作树、一条贮藏或贮藏里的文件。
func canStop(k RowKind) bool {
	return k == RowChange || k == RowWorktree || k == RowStash || k == RowStashFile || k == RowWtFile
}

// isHead 是分组的标题：冲突 / 已暂存 / 改动、工作树、贮藏。
func isHead(k RowKind) bool { return k == RowGroup || k == RowWorktrees || k == RowStashes }

// keyStop 是键盘能停的行：能选中的，加上分组的标题。
func keyStop(k RowKind) bool { return canStop(k) || isHead(k) }

// nextStop 是从 i 往 d 方向（1 下、-1 上）第一个 stop 说能停的行，没有为 -1。
func nextStop(rows []ChangeRow, i, d int, stop func(RowKind) bool) int {
	for i += d; i >= 0 && i < len(rows); i += d {
		if stop(rows[i].Kind) {
			return i
		}
	}
	return -1
}

// rowDepth 是一行在段里第几层：分组标题 0，标题下面的 1，展开的目录、贮藏、工作树里面的 2。
func rowDepth(cr ChangeRow) int {
	switch {
	case isHead(cr.Kind):
		return 0
	case cr.InDir != "", cr.Kind == RowStashFile, cr.Kind == RowWtFile:
		return 2
	}
	return 1
}

// rowFolds 是这一行能展开：分组标题、贮藏、未跟踪目录、工作树（主工作树不能）。
func rowFolds(cr ChangeRow) bool {
	return isHead(cr.Kind) || cr.Kind == RowStash || cr.Kind == RowChange && cr.Change.Dir || cr.Kind == RowWorktree && !cr.Wt.Main
}

// rowOpen 是能展开的一行（rowFolds）展开着。
func (gm GitMod) rowOpen(cr ChangeRow) bool {
	p := PanelOf(cr.Repo)
	switch cr.Kind {
	case RowGroup, RowStashes:
		return p.GroupOpen(cr.Group)
	case RowWorktrees:
		return gm.WtShown(cr.Repo)
	case RowWorktree:
		return gm.WtExpanded(cr.Repo, cr.Wt)
	case RowStash:
		return p.StashOpen[cr.Stash.Hash]
	}
	return p.DirOpen[cr.Change.Path]
}

// setRowOpen 展开 / 收起能展开的一行；本来就是那样时不动。
func (gm GitMod) setRowOpen(cr ChangeRow, open bool) {
	if gm.rowOpen(cr) == open {
		return
	}
	switch cr.Kind {
	case RowGroup, RowStashes:
		gm.ToggleGitGroup(cr.Repo, cr.Group)
	case RowWorktrees:
		gm.ToggleWorktrees(cr.Repo)
	case RowWorktree:
		gm.ToggleWorktree(cr.Repo, cr.Wt)
	case RowStash:
		gm.ToggleStash(cr.Repo, cr.Stash)
	default:
		gm.setDirOpen(cr.Repo, cr.Change.Path, open)
	}
}

// FoldGitRow 是 Git 栏里的 ← →：→ 展开选中的那行（分组标题、工作树、贮藏、未跟踪目录），← 收起它；收着的、不能展开的
// ← 走到上一层（文件回到它的目录、贮藏、工作树，再到分组标题）。
func (gm GitMod) FoldGitRow(open bool) {
	rows := gm.GitRows()
	i := gm.GitSelRow()
	if i < 0 {
		return
	}
	cr := rows[i]
	if rowFolds(cr) && (open || gm.rowOpen(cr)) {
		gm.setRowOpen(cr, open)
		return
	}
	if open {
		return
	}
	for j := i - 1; j >= 0 && rows[j].Repo == cr.Repo; j-- {
		if up := rows[j]; keyStop(up.Kind) && rowDepth(up) < rowDepth(cr) {
			gm.selectGit(rows, j) // 列表自己挪光标时先换好了"选了哪几行"，这里要自己换：不然当成 ⌘点取消了原来那行
			gm.PickGitRow(up.Key(), PickKeys)
			return
		}
	}
}

// dirsUpdated 在后台补齐未跟踪目录列表（lateDirs）后失效 GitRows 缓存并同步选中项。
func (gm GitMod) dirsUpdated(r *Repo) {
	PanelOf(r).ver++
	gm.syncChangeSel()
}

// GitRepo 是菜单栏、命令面板、快捷键里的 Git 命令和标题栏的分支、推拉按钮管的仓库：最后碰过的那个。点一个仓库的东西
// （UseRepo）算碰，换到它的一个标签（切标签、⌘P、搜索结果、‹ ›，followDoc）也算。底栏的终端和右栏的历史跟的是 Current，
// 不跟着标签跳；开着 beta 的文件时推送推的得是 beta，不是上次在侧栏里点过的 alpha。列表空的时候是 nil。
func (ws *Workspace) GitRepo() *Repo {
	if ws.Git.at != nil && slices.Contains(ws.Repos, ws.Git.at) {
		return ws.Git.at
	}
	return ws.Current()
}

// touched 是用户碰了仓库 r 的东西：Git 命令从现在起管它（GitRepo）。
func (gm GitMod) touched(r *Repo) { gm.st().at = r }

// repoClosed 是仓库 r 从列表里移除了：不再拿着它。
func (gm GitMod) repoClosed(r *Repo) {
	if gm.st().at == r {
		gm.st().at = nil
	}
}

// showed 是又选了一次当前标签（它已经在前面）：也算碰了它的仓库，下面的 followDoc 重新对。
func (gm GitMod) showed() { gm.st().atDoc = nil }

// followDoc 在换了当前标签之后让 Git 命令跟到它的仓库（GitRepo）；标签没换、不在哪个仓库里的不动。
func (gm GitMod) followDoc() {
	d := gm.a.Ed().CurrentDoc()
	if d == gm.st().atDoc {
		return
	}
	gm.st().atDoc = d
	if d == nil {
		return
	}
	r := gm.a.Ed().RepoOf(d)
	if r == nil {
		return
	}
	gm.touched(r)
	if r.Loaded && !r.Loading && !r.Watching() && time.Since(r.LoadedAt) > StaleAfter { // 同 UseRepo：好久没读的顺手重读
		gm.a.Repos().RefreshRepo(r, WhyOpen)
	}
}

// syncChangeSel 让 Git 栏的选中行跟着当前标签：当前标签是某项未提交改动的 Diff、展开的贮藏里一个文件的 Diff、
// 或一个冲突文件就选中那一行（不管它是从 Git 栏、文件树、标签条还是 ‹ › 切过来的），否则哪行都不选。
// 状态重读后行号会变，也再对一次。选中停在一个工作树或一条贮藏上时，只要当前标签还是那时的、那一行还在，
// 就一直停在它上面。选着好几行时，只要当前标签没换、选中的还有两行以上看得见，就都留着（重读状态不打断多选）。
func (gm GitMod) syncChangeSel() {
	gm.followDoc() // 换标签都经过这里
	rows := gm.GitRows()
	if gm.st().multi && gm.a.Ed().CurrentDoc() == gm.st().multiDoc && gm.shownChosen(rows) >= 2 {
		return
	}
	gm.st().multi = false
	sel := gm.docChangeRow(rows)
	after := gm.st().after
	if sel < 0 && after.set { // 暂存 / 丢弃了选中的那行：停在原来位置的下一行，不丢选中
		sel = after.pick(rows)
		gm.st().after = gitAfter{}
	} else {
		after = gitAfter{}
	}
	gm.selectGit(rows, sel)
	if sel >= 0 && rows[sel].Kind == RowChange && after.doc != nil && after.doc == gm.a.Ed().CurrentDoc() {
		gm.showChange(rows[sel], false) // 主区正显示着刚暂存的那个：跟到选中的下一个
	}
}

// showChange 让主区显示选中的变更行 cr：在 Diff 标签里（pin 为固定的），冲突开成编辑器，未跟踪目录只是停在上面
// （点它展开 / 收起由那一行自己管，回车见 PickGitRow）。当前仓库切到它的仓库。
func (gm GitMod) showChange(cr ChangeRow, pin bool) {
	gm.a.UseRepo(cr.Repo)
	switch {
	case cr.Change.Dir:
		gm.hold(cr.Key())
	case cr.Change.Kind == git.Conflict: // 冲突在编辑器里解决；HEAD ↔ 工作区的 Diff 在右键里
		gm.a.Ops().OpenConflict(cr.Repo, cr.Change, pin)
	default:
		gm.a.Ed().OpenDiff(cr.Repo, cr.Change, pin)
	}
}

// revealSel 让 Git 栏把选中的那行滚出来（⌥J、J 换了文件，选中跟着走到了看不见的地方）；它所在的分组收着就不滚。
func (gm GitMod) revealSel() { gm.a.Win().ListDoAt(ListChanges, ScrollIntoView, gm.GitSelRow) }

// docChangeRow 是 syncChangeSel 要选中的行（见它的说明），没有为 -1。
func (gm GitMod) docChangeRow(rows []ChangeRow) int {
	g, d := gm.st(), gm.a.Ed().CurrentDoc()
	if g.held != (ChangeKey{}) { // 停在分组标题、工作树、贮藏、未跟踪目录上：标签没换、那一行还在，就不跟着标签走
		if i := keyRow(rows, g.held); i >= 0 && d == g.heldDoc {
			return i
		}
		g.held = ChangeKey{}
	}
	switch {
	case d == nil:
	case d.IsChangeDiff() && d.Change.Kind != git.InCommit:
		return slices.IndexFunc(rows, func(cr ChangeRow) bool { return showsChange(d, cr) })
	case d.IsChangeDiff():
		return slices.IndexFunc(rows, func(cr ChangeRow) bool {
			return (cr.Kind == RowStashFile || cr.Kind == RowWtFile) && cr.Repo.Root == d.Root &&
				cr.Change.Commit == d.Change.Commit && cr.Change.Parent == d.Change.Parent && cr.Change.Path == d.Change.Path &&
				(d.Change.Work == "" || d.Change.Work == cr.Wt.Path) // 两个工作树可以停在同一个提交上
		})
	case d.IsFile() && d.Rel != "":
		return slices.IndexFunc(rows, func(cr ChangeRow) bool {
			return cr.Kind == RowChange && cr.Repo.Root == d.Root && cr.Change.Kind == git.Conflict && cr.Change.Path == d.Rel
		})
	}
	return -1
}

// GitRowOf 是 Git 栏里仓库 r 那一段的第一行（段头；只有一个仓库时没有段头，是它的第一行），没有为 -1。
func (gm GitMod) GitRowOf(r *Repo) int {
	return slices.IndexFunc(gm.GitRows(), func(cr ChangeRow) bool { return cr.Repo == r })
}

// ClearOutput 清空输出栏。
func (gm GitMod) ClearOutput() { gm.a.W.Output = nil }

// SetCommitMsg 换掉仓库 r 的提交信息（提交框里按提交键时界面拿到的整段字）。
func (gm GitMod) SetCommitMsg(r *Repo, msg string) {
	p := PanelOf(r)
	was := p.CommitMsg != ""
	p.CommitMsg = msg
	if (msg != "") != was {
		p.ver++
	}
}

// CloseCommitBox 收起仓库 r 的提交框（空着时按 Esc）。
func (gm GitMod) CloseCommitBox(r *Repo) { PanelOf(r).CommitOpen = false; PanelOf(r).ver++ }
