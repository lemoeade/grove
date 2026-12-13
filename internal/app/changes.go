package app

import (
	"context"
	"github.com/lemoeade/grove/internal/repo"
	"maps"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// GitPanel 是 Git 栏（Workspace 那一份）的状态：选中的行和多选、停在工作树 / 贮藏 / 未跟踪目录上的选中、
// 展开着的工作树、操作之后选中落到哪、上次套上的显示开关。只有 Git 栏的文件碰它的字段。
type GitPanel struct {
	Sel         int       // Git 栏里选中的行，-1 为无
	prev        int       // 上一次选中的行，用来判断键盘是往上还是往下走
	wt          string    // Git 栏的选中停在这个工作树上（路径），空为没有
	wtDoc       *docs.Doc // 停上去时的当前标签：换了标签选中就跟着标签走
	stash       string    // Git 栏的选中停在这条贮藏上（Stash.Hash），空为没有；和 wt 一样跟着 stashDoc
	stashDoc    *docs.Doc
	dir         ChangeKey // Git 栏的选中停在这个未跟踪目录上（它那行的 Key），空为没有；和 stash 一样跟着 dirDoc
	dirDoc      *docs.Doc
	hover       int                // 这一帧指针所在的行，用来区分点击和键盘移动
	WtExp       *WtExpand          // Git 栏里展开着的工作树（wtstate.go），nil 为没有
	Chosen      *ui.Set[ChangeKey] // Git 栏里选中的行（⌘点、⇧点、⌘A 多选），见 ChosenChanges；单选时就是 Sel 那行
	multi       bool               // 选着好几行（点击不预览），只要当前标签还是 multiDoc 就留着，见 syncChangeSel
	multiDoc    *docs.Doc
	after       gitAfter // 暂存 / 取消暂存 / 丢弃了选中的行之后，那行没了时选中落到哪（gitchosen.go）
	wtShowOn    bool     // 上次套上的"在 Git 栏显示工作树"（syncShownGroups 比它认出开关变了）
	stashShowOn bool     // 上次套上的"在 Git 栏显示贮藏"

	wtAg      wtAgentFrame // 这一帧算过的各工作树上的 agent（wtstate.go）
	rowsCache gitRowsCache // GitRows 的缓存（任意输入或状态变化时重算）
}

// initChosen 给多选一个空的集合：界面跟着它，工作区在就一直是这一个。
func (s *GitPanel) initChosen() { s.Chosen = ui.NewSet[ChangeKey]() }

func panelExtKey() repo.ExtKey[RepoPanel] { return repo.ExtKey[RepoPanel]{Name: "app.panel"} }

// PanelOf 是仓库 r 在 Git 栏里那一段的状态（仓库上的挂件，第一次要时建）。
func PanelOf(r *Repo) *RepoPanel { return repo.Ext(r, panelExtKey()) }

// RepoPanel 是 Git 栏里一个仓库段的状态：折叠、点过的分组、展开着的工作树块 / 贮藏 / 未跟踪目录、提交框。
type RepoPanel struct {
	Fold       int                     // Git 栏里这个仓库段的折叠：FoldAuto / FoldOpen / FoldClosed
	Toggled    map[string]bool         // Git 栏里这个仓库段点过、和默认（贮藏收着，别的展开）反过来的分组（GroupKey）
	CommitOpen bool                    // 用户点开了段底的"提交…"
	WtOpen     bool                    // Git 栏里"工作树"块展开着（记在会话的 wtOpen）
	wtAuto     bool                    // 有工作树在等你、在跑或可合并：组收着也接着算状态、盯着目录（SyncWtAuto 每帧对）
	StashOpen  map[string]bool         // 展开看文件的贮藏（Stash.Hash，stash.go，不保存）
	StashFiles map[string][]git.Change // 读过的贮藏改了的文件（按 Stash.Hash；贮藏的内容不会变，收起了也留着，贮藏没了才删）；展开着却还没有的是在读
	DirOpen    map[string]bool         // Git 栏里展开着的未跟踪目录（Change.Path，untracked.go），不保存：换了工作区仓库是新的，自然清掉
	CommitMsg  string
	Amend      bool   // 提交框里勾着"修改上一次提交"
	amendKeep  string // 勾上之前框里写着的（取消勾选时放回去）
	amendMsg   string // 勾上时填进去的上一次提交的信息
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
	g.Sel, g.prev, g.hover = -1, -1, -1
	g.wtShowOn, g.stashShowOn = showWt, showStash
}

func (g *GitPanel) selRef() *int { return &g.Sel }

// clearChosen 清掉多选（仓库删了，键可能指着它）。
func (g *GitPanel) clearChosen() { g.Chosen.Clear() }

// clearChosen 清掉 Git 栏的多选（仓库删了，键可能指着它）。
func (gm GitMod) clearChosen() { gm.a.Ws.Git.clearChosen() }

// leaveWorktree 是工作树 wt 的历史不看了：Git 栏的选中停在它上面的话放开，回 true（调的人重新对一下选中）。
func (gm GitMod) leaveWorktree(wt string) bool { return gm.a.Ws.Git.leaveWorktree(wt) }

// leaveWorktree 是工作树 wt 的历史不看了：选中停在它上面的话放开，回 true（调的人重新对一下选中）。
func (g *GitPanel) leaveWorktree(wt string) bool {
	if g.wt != wt {
		return false
	}
	g.wt = ""
	return true
}

// ChangeSelection 是 Git 栏里选中的多行。
func (gm GitMod) ChangeSelection() *ui.Set[ChangeKey] { return gm.a.Ws.Git.Chosen }

// HoverGitRow 报 Git 栏指针所在的行（-1 为不在哪行上）。
func (gm GitMod) HoverGitRow(i int) { gm.a.Ws.Git.hover = i }

// 这个文件是侧栏 Git 模式的变更列表：工作区里所有仓库同时列出，一个仓库一段（段头贴在顶上），
// 段头下面是横幅、"工作树"块头（设置里开了"在 Git 栏显示工作树"才有，默认收着），接着是这个仓库的提交框，再按冲突 / 已暂存 / 改动分组（未跟踪的文件
// 和未暂存的改动同在"改动"一组，接在已跟踪的后面），最后是贮藏（设置里开了"在 Git 栏显示贮藏"才有，默认收着）。选中一项就在主区的
// 预览 Diff 标签里看它（"diff 跟着选择走"），并把当前仓库切到它所在的仓库。

// RowKind 是 Git 栏一行的种类。
type RowKind int

const (
	RowRepo      RowKind = iota // 仓库的段头（列表的 Header：滚动时贴在顶上，不会被选中）
	RowGroup                    // 段里的分组标题：冲突 / 已暂存 / 未暂存（含未跟踪）
	RowChange                   // 一项变更
	RowNote                     // 说明：没有未提交的变更、git status 失败
	RowCommit                   // 提交框（工作树块下面、改动分组上面）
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
	switch PanelOf(r).Fold {
	case FoldOpen:
		return true
	case FoldClosed:
		return false
	}
	return r.Err != nil || r.Status.Count > 0 || (gm.a.W.Shared.Settings.ShowWorktrees && r.HasWorktrees()) || r.Extra.Ongoing != git.NoOp // 合并都用了我的、干净了也要看得见横幅
}

// ToggleGitRepo 展开 / 收起 Git 栏里的一个仓库段，记进 state.json。
func (gm GitMod) ToggleGitRepo(r *Repo) {
	if r.Plain {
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

// CommitShown 是提交框展开着：有已暂存的改动、写了信息、合并的冲突都解决了，或用户点开了"提交…"。
func CommitShown(r *Repo) bool {
	return PanelOf(r).CommitOpen || PanelOf(r).CommitMsg != "" || r.Status.Staged > 0 || PanelOf(r).Amend || MergeReady(r)
}

// OpenCommit 点开仓库段里的"提交…"，下一帧焦点给提交信息框。
func (gm GitMod) OpenCommit(r *Repo) {
	PanelOf(r).CommitOpen = true
	gm.win().RequestFocusOn(FocusReq{To: FocusCommit, Repo: r})
	if !gm.GitOpen(r) {
		PanelOf(r).Fold = FoldOpen
	}
	PanelOf(r).ver++
	gm.a.UseRepo(r)
}

type gitRowsKey struct {
	lang          string
	showWt        bool
	showStash     bool
	wtExp         *WtExpand
	wtExpRepo     *Repo
	wtExpPath     string
	wtExpFilesPtr *git.Change
	wtExpFilesLen int
	wtExpCommits  int
	wtExpLoading  bool
}

type gitRepoSnap struct {
	r           *Repo
	plain       bool
	loaded      bool
	loadedAt    int64
	hasErr      bool
	errMsg      string
	count       int
	staged      int
	unstaged    int
	untracked   int
	conflicts   int
	changesPtr  *git.Change
	changesLen  int
	firstChange git.Change
	lastChange  git.Change
	ongoing     git.Ongoing
	progress    git.Progress
	stashesPtr  *git.Stash
	stashesLen  int
	fold        int
	panelVer    int
	commitShown bool
	toggledMask uint8
	wtOpen      bool
	hasWt       bool
	wtLen       int
	wtPtr       *Worktree
	stashHash   uint64
	dirHash     uint64
	wtHash      uint64
}

type gitRowsCache struct {
	valid bool
	key   gitRowsKey
	repos []gitRepoSnap
	rows  []ChangeRow
	// dirs 留着算 repos 时展开的目录的文件切片：dirHash 里有切片的底指针，旧切片还被引用就不会被回收、
	// 新切片不会正好放在同一个地址上（否则首中尾三项也一样时缓存就错认没变）
	dirs [][]string
}

func (gm GitMod) gitRowsKeyOf() gitRowsKey {
	s := &gm.a.W.Shared.Settings
	k := gitRowsKey{
		lang:      i18n.Lang(),
		showWt:    s.ShowWorktrees,
		showStash: s.ShowStashes,
		wtExp:     gm.a.Ws.Git.WtExp,
	}
	if x := k.wtExp; x != nil {
		k.wtExpRepo = x.Repo
		k.wtExpPath = x.Path
		k.wtExpFilesLen = len(x.Files)
		k.wtExpCommits = x.Commits
		k.wtExpLoading = x.Loading
		if len(x.Files) > 0 {
			k.wtExpFilesPtr = &x.Files[0]
		}
	}
	return k
}

func (gm GitMod) gitRepoSnapOf(r *Repo, showWt, showStash bool) gitRepoSnap {
	p := PanelOf(r)
	s := gitRepoSnap{
		r:           r,
		plain:       r.Plain,
		loaded:      r.Loaded,
		loadedAt:    r.LoadedAt.UnixNano(),
		count:       r.Status.Count,
		staged:      r.Status.Staged,
		unstaged:    r.Status.Unstaged,
		untracked:   r.Status.Untracked,
		conflicts:   r.Status.Conflicts,
		changesLen:  len(r.Status.Changes),
		ongoing:     r.Extra.Ongoing,
		progress:    r.Extra.Progress,
		stashesLen:  len(r.Extra.Stashes),
		fold:        p.Fold,
		panelVer:    p.ver,
		commitShown: CommitShown(r),
		wtOpen:      p.WtOpen,
		hasWt:       r.HasWorktrees(),
		wtLen:       len(r.Wt.List),
	}
	if r.Err != nil {
		s.hasErr, s.errMsg = true, r.Err.Error()
	}
	if len(r.Status.Changes) > 0 {
		s.changesPtr = &r.Status.Changes[0]
		s.firstChange = r.Status.Changes[0]
		s.lastChange = r.Status.Changes[len(r.Status.Changes)-1]
	}
	if len(r.Extra.Stashes) > 0 {
		s.stashesPtr = &r.Extra.Stashes[0]
	}
	if len(r.Wt.List) > 0 {
		s.wtPtr = &r.Wt.List[0]
	}
	if p.Toggled[GroupConflict] {
		s.toggledMask |= 1 << 0
	}
	if p.Toggled[GroupStaged] {
		s.toggledMask |= 1 << 1
	}
	if p.Toggled[GroupUnstaged] {
		s.toggledMask |= 1 << 2
	}
	if p.Toggled[GroupStash] {
		s.toggledMask |= 1 << 3
	}
	if !gm.GitOpen(r) {
		return s
	}
	if showStash && len(r.Extra.Stashes) > 0 && p.GroupOpen(GroupStash) {
		sh := newFNV64()
		for _, st := range r.Extra.Stashes {
			sh.writeString(st.Hash)
			sh.writeByte(0)
			sh.writeString(st.Ref)
			sh.writeByte(0)
			sh.writeString(st.Message)
			sh.writeByte(0)
			if p.StashOpen[st.Hash] {
				sh.writeByte(1)
				if fs, read := p.StashFiles[st.Hash]; read {
					sh.writeByte(1)
					sh.writeUint64(uint64(len(fs)))
					if len(fs) > 0 {
						sh.writeString(fs[0].Path)
						sh.writeByte(0)
						sh.writeString(fs[len(fs)-1].Path)
					}
				} else {
					sh.writeByte(0)
				}
			} else {
				sh.writeByte(0)
			}
		}
		s.stashHash = uint64(sh)
	}
	if len(p.DirOpen) > 0 && r.Status.Count > 0 {
		cs := r.Status.Changes
		tail := cs
		if u := r.Status.Untracked; u > 0 && u <= len(cs) && r.Status.Conflicts+r.Status.Staged+r.Status.Unstaged+u == len(cs) {
			tail = cs[len(cs)-u:]
		}
		dh := newFNV64()
		for _, ch := range tail {
			if !ch.Dir || !p.DirOpen[ch.Path] {
				continue
			}
			dh.writeString(ch.Path)
			dh.writeByte(0)
			if fs, ok := r.Status.DirFiles[ch.Path]; ok {
				dh.writeByte(1)
				dh.writeUint64(uint64(len(fs)))
				if len(fs) > 0 {
					// O(1) 校验：切片底指针、长度与首/中/尾三项即可发现换切片与常见改写，避免每帧对上千文件名全量哈希；
					// 底指针不会被新切片复用：gitRowsCache.dirs 留着旧切片的引用
					dh.writeUint64(uint64(uintptr(unsafe.Pointer(unsafe.SliceData(fs)))))
					dh.writeString(fs[0])
					dh.writeByte(0)
					if len(fs) > 2 {
						dh.writeString(fs[len(fs)/2])
						dh.writeByte(0)
					}
					if len(fs) > 1 {
						dh.writeString(fs[len(fs)-1])
					}
				}
			} else {
				dh.writeByte(0)
			}
			if r.Status.DirMore[ch.Path] {
				dh.writeByte(1)
			} else {
				dh.writeByte(0)
			}
		}
		s.dirHash = uint64(dh)
	}
	if r.Err == nil && r.Loaded && showWt && r.HasWorktrees() && gm.WtShown(r) {
		wh := newFNV64()
		for _, w := range r.Wt.List {
			wh.writeString(w.Path)
			wh.writeByte(0)
			wh.writeString(w.Head)
			wh.writeByte(0)
			wh.writeString(w.Branch)
			wh.writeByte(0)
			wh.writeString(w.LockReason)
			wh.writeByte(0)
			wh.writeString(w.PruneReason)
			var flags byte
			if w.Main {
				flags |= 1 << 0
			}
			if w.Bare {
				flags |= 1 << 1
			}
			if w.Detached {
				flags |= 1 << 2
			}
			if w.Locked {
				flags |= 1 << 3
			}
			if w.Prunable {
				flags |= 1 << 4
			}
			if gm.WtExpanded(r, w) && !w.Main && gm.term().agentHasPane(gm.WtAgent(r, w)) {
				flags |= 1 << 5
			}
			wh.writeByte(flags)
			wh.writeUint64(uint64(gm.WtState(r, w)))
		}
		s.wtHash = uint64(wh)
	}
	return s
}

// GitRows 是 Git 栏现在的行：每个仓库一段，按列表里仓库的顺序。
// 结果缓存在 GitPanel 上，输入、仓库状态、工作树 / 贮藏展开或语言不变时零分配复用。
func (gm GitMod) GitRows() []ChangeRow {
	rs := gm.a.Ws.Repos
	key := gm.gitRowsKeyOf()
	cache := &gm.a.Ws.Git.rowsCache
	// 若调用方误用原地修改切片（如测试里的 slices.DeleteFunc），末行 Repo 会被清成 nil，此时直接失效重算
	intact := len(cache.rows) == 0 || (cache.rows[0].Kind == RowRepo && cache.rows[len(cache.rows)-1].Repo != nil)
	if cache.valid && intact && cache.key == key && len(cache.repos) == len(rs) {
		hit := true
		for i, r := range rs {
			if gm.gitRepoSnapOf(r, key.showWt, key.showStash) != cache.repos[i] {
				hit = false
				break
			}
		}
		if hit {
			return cache.rows
		}
	}
	n := 0
	for _, r := range rs {
		if !gm.GitOpen(r) {
			n++
			continue
		}
		p := PanelOf(r)
		n += 1 + len(r.Status.Changes) + 8 + len(r.Extra.Stashes)
		for h := range p.StashOpen {
			n += len(p.StashFiles[h])
		}
		for d := range p.DirOpen {
			n += len(r.Status.DirFiles[d])
		}
		if gm.WtShown(r) {
			n += len(r.Wt.List)
		}
	}
	rows := make([]ChangeRow, 0, n)
	for _, r := range rs {
		rows = append(rows, ChangeRow{Kind: RowRepo, Repo: r})
		if !gm.GitOpen(r) {
			continue
		}
		if r.Err == nil && r.Loaded && r.Extra.Ongoing != git.NoOp {
			rows = append(rows, ChangeRow{Kind: RowOngoing, Repo: r, Title: OngoingTitle(r)})
		}
		if r.Err == nil && r.Loaded && gm.a.W.Shared.Settings.ShowWorktrees && r.HasWorktrees() {
			rows = gm.appendWorktrees(rows, r)
		}
		switch {
		case r.Err != nil:
			rows = append(rows, ChangeRow{Kind: RowNote, Repo: r, Title: r.Err.Error()})
		case !r.Loaded:
			// 段头在转圈
		case r.Status.Count == 0: // 干净由段头的勾表示，不再写一行"没有未提交的变更"
			if CommitShown(r) { // 干净的仓库也能修改上一次提交（只改信息）
				rows = append(rows, ChangeRow{Kind: RowCommit, Repo: r})
			}
			rows = appendStashes(rows, r, &gm.a.W.Shared.Settings)
		default: // 提交框在改动上面：文件多时不用滚到段底才够得着
			rows = append(rows, ChangeRow{Kind: RowCommit, Repo: r})
			rows = appendChanges(rows, r)
			rows = appendStashes(rows, r, &gm.a.W.Shared.Settings)
		}
	}
	if cap(cache.repos) < len(rs) {
		cache.repos = make([]gitRepoSnap, len(rs))
	} else {
		cache.repos = cache.repos[:len(rs)]
	}
	clear(cache.dirs)
	cache.dirs = cache.dirs[:0]
	for i, r := range rs {
		cache.repos[i] = gm.gitRepoSnapOf(r, key.showWt, key.showStash)
		for d := range PanelOf(r).DirOpen {
			if fs := r.Status.DirFiles[d]; len(fs) > 0 {
				cache.dirs = append(cache.dirs, fs)
			}
		}
	}
	cache.valid, cache.key, cache.rows = true, key, rows
	return rows
}

// appendWorktrees 加上仓库的"工作树"块：一行组头，展开时下面每个工作树一行（按状态排，SortedWorktrees）；
// 展开着的那个工作树下面是摘要、比主分支多出的文件和（有 agent 时）终端。
func (gm GitMod) appendWorktrees(rows []ChangeRow, r *Repo) []ChangeRow {
	rows = append(rows, ChangeRow{Kind: RowWorktrees, Repo: r, Title: i18n.T("工作树"), Count: len(r.Wt.List)})
	if !gm.WtShown(r) {
		return rows
	}
	for _, w := range gm.SortedWorktrees(r) {
		rows = append(rows, ChangeRow{Kind: RowWorktree, Repo: r, Wt: w})
		if !gm.WtExpanded(r, w) || w.Main {
			continue
		}
		x := gm.a.Ws.Git.WtExp
		rows = append(rows, ChangeRow{Kind: RowWtSummary, Repo: r, Wt: w})
		for _, f := range x.Files {
			rows = append(rows, ChangeRow{Kind: RowWtFile, Repo: r, Wt: w, Change: f})
		}
		if gm.term().agentHasPane(gm.WtAgent(r, w)) { // 工作树里有开着的终端格
			rows = append(rows, ChangeRow{Kind: RowWtTerm, Repo: r, Wt: w})
		}
	}
	return rows
}

// appendStashes 加上仓库的贮藏（有的话）：一个分组标题，下面每条一行；展开的那条下面是它的文件。
func appendStashes(rows []ChangeRow, r *Repo, set *workspace.Settings) []ChangeRow {
	if len(r.Extra.Stashes) == 0 || !set.ShowStashes { // 设置里没开"在 Git 栏显示贮藏"
		return rows
	}
	rows = append(rows, ChangeRow{Kind: RowStashes, Repo: r, Title: i18n.T("贮藏"), Count: len(r.Extra.Stashes), Group: GroupStash})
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

// OnChangeSelected 处理 Git 栏里的点击 / 方向键：选中落在一项变更、一个工作树、一条贮藏或贮藏里的文件上。
// 键盘走到段头、分组标题、说明或提交框时按方向跳到下一个能停的行（那边没有了就留在原处）；点在它们上面不算选中。
// 选中一项变更（或贮藏里的文件）就把当前仓库切到它的仓库，在预览 Diff 标签里显示；pin（双击、回车）时固定这个标签。
// 选中一个工作树是展开它、右栏看它的分支历史，开着的 Diff 不动；回车展开 / 收起它（双击在工作区中打开由那一行管）。
// 选中一条贮藏只是停在上面（点它展开 / 收起由那一行自己管），回车展开 / 收起。
// 选了好几行（⌘点、⇧点、⌘A，见 gitchosen.go）时点击不预览，回车把选中的改动都开成固定的 Diff。
// pin 是双击（那一行自己报的）；回车走 EnterGitRow。
func (gm GitMod) OnChangeSelected(pin bool) { gm.onSelected(pin, false) }

// EnterGitRow 是 Git 栏列表上按了回车：同双击，另外工作树、贮藏、未跟踪目录展开 / 收起。
// 和鼠标分开报：指针停在选中的那一行上时回车也得算回车（单击、双击展开 / 收起由那一行自己管）。
func (gm GitMod) EnterGitRow() { gm.onSelected(true, true) }

func (gm GitMod) onSelected(pin, enter bool) {
	rows := gm.GitRows()
	switch n := gm.a.Ws.Git.Chosen.Len(); {
	case n > 1, n == 1 && !gm.a.Ws.Git.Chosen.Has(rowKey(rows, gm.a.Ws.Git.Sel)):
		// 选了好几行，或 ⌘点把光标那行取消了（光标还在它上面）
		gm.a.Ws.Git.multi, gm.a.Ws.Git.multiDoc = true, gm.ed().CurrentDoc()
		if pin {
			gm.OpenDiffs(gm.ChosenChanges())
		}
		return
	case n == 0 && !pin:
		return // ⌘点把唯一选中的那行取消了
	}
	gm.a.Ws.Git.multi = false
	gm.a.Ws.Git.after = gitAfter{} // 用户自己挪了选中
	sel := gm.a.Ws.Git.Sel
	if sel >= 0 && sel < len(rows) && !canStop(rows[sel].Kind) {
		if gm.a.Ws.Git.hover == sel {
			gm.syncChangeSel()
			return
		}
		d := 1
		if sel < gm.a.Ws.Git.prev {
			d = -1
		}
		sel = nextStop(rows, sel, d)
		if sel < 0 && gm.a.Ws.Git.prev >= 0 && gm.a.Ws.Git.prev < len(rows) && canStop(rows[gm.a.Ws.Git.prev].Kind) {
			sel = gm.a.Ws.Git.prev
		}
	}
	gm.a.Ws.Git.Sel, gm.a.Ws.Git.prev = sel, sel
	gm.chooseGit(rows, sel)
	gm.a.Ws.Git.stash, gm.a.Ws.Git.dir = "", ChangeKey{}
	if sel < 0 || sel >= len(rows) {
		gm.a.Ws.Git.wt = ""
		return
	}
	cr := rows[sel]
	if cr.Kind == RowStash {
		gm.a.Ws.Git.wt = ""
		gm.a.Ws.Git.stash, gm.a.Ws.Git.stashDoc = cr.Stash.Hash, gm.ed().CurrentDoc()
		gm.hist().clearRefHistories(nil)
		gm.a.UseRepo(cr.Repo)
		if enter { // 鼠标的单击、双击是那一行自己的
			gm.ToggleStash(cr.Repo, cr.Stash)
		}
		return
	}
	if cr.Kind == RowWorktree { // 选中就展开（同时只展开一个）；回车展开 / 收起，双击在工作区中打开（那一行自己管）
		gm.a.Ws.Git.wt, gm.a.Ws.Git.wtDoc = cr.Wt.Path, gm.ed().CurrentDoc()
		if pin {
			if enter {
				gm.ToggleWorktree(cr.Repo, cr.Wt)
			}
			return
		}
		gm.ExpandWorktree(cr.Repo, cr.Wt)
		// 上面展开着的那个收起来了，行号会变：选中跟着这个工作树走
		rows = gm.GitRows()
		if i := slices.IndexFunc(rows, func(r ChangeRow) bool { return r.Kind == RowWorktree && r.Key() == cr.Key() }); i >= 0 && i != sel {
			gm.a.Ws.Git.Sel, gm.a.Ws.Git.prev = i, i
			gm.chooseGit(rows, i)
		}
		gm.hist().clearRefHistories(cr.Repo)
		gm.hist().viewWorktree(cr.Repo, cr.Wt)
		return
	}
	if cr.Kind == RowWtFile { // main...分支 的一个文件：开它的 Diff，选中跟着那个 Diff 标签（docChangeRow）
		gm.a.Ws.Git.wt = ""
		gm.ops().openInList(cr.Repo, cr.Change, gm.a.Ws.Git.WtExp.Files, pin)
		return
	}
	gm.a.Ws.Git.wt = ""
	gm.hist().clearRefHistories(nil) // "点别处"：右栏不再看工作树的历史
	gm.a.UseRepo(cr.Repo)
	if cr.Change.Dir { // 未跟踪目录：选中停在上面，不开 Diff（点它展开 / 收起由那一行自己管），回车展开 / 收起
		gm.a.Ws.Git.dir, gm.a.Ws.Git.dirDoc = cr.Key(), gm.ed().CurrentDoc()
		if enter {
			gm.ToggleUntrackedDir(cr.Repo, cr.Change.Path)
		}
		return
	}
	if cr.Change.Kind == git.Conflict { // 冲突在编辑器里解决；HEAD ↔ 工作区的 Diff 在右键里
		gm.ops().OpenConflict(cr.Repo, cr.Change, pin)
		return
	}
	gm.ed().OpenDiff(cr.Repo, cr.Change, pin)
}

// canStop 是 Git 栏的选中能停在这种行上：一项变更、一个工作树、一条贮藏或贮藏里的文件。
func canStop(k RowKind) bool {
	return k == RowChange || k == RowWorktree || k == RowStash || k == RowStashFile || k == RowWtFile
}

// nextStop 是从 i 往 d 方向（1 下、-1 上）第一个能停的行，没有为 -1。
func nextStop(rows []ChangeRow, i, d int) int {
	for i += d; i >= 0 && i < len(rows); i += d {
		if canStop(rows[i].Kind) {
			return i
		}
	}
	return -1
}

// dirsUpdated 在后台补齐未跟踪目录列表（lateDirs）后失效 GitRows 缓存并同步选中项。
func (gm GitMod) dirsUpdated(r *Repo) {
	PanelOf(r).ver++
	gm.syncChangeSel()
}

// syncChangeSel 让 Git 栏的选中行跟着当前标签：当前标签是某项未提交改动的 Diff、展开的贮藏里一个文件的 Diff、
// 或一个冲突文件就选中那一行（不管它是从 Git 栏、文件树、标签条还是 ‹ › 切过来的），否则哪行都不选。
// 状态重读后行号会变，也再对一次。选中停在一个工作树或一条贮藏上时，只要当前标签还是那时的、那一行还在，
// 就一直停在它上面。选着好几行时，只要当前标签没换、选中的还有两行以上看得见，就都留着（重读状态不打断多选）。
func (gm GitMod) syncChangeSel() {
	rows := gm.GitRows()
	if gm.a.Ws.Git.multi && gm.ed().CurrentDoc() == gm.a.Ws.Git.multiDoc && gm.shownChosen(rows) >= 2 {
		return
	}
	gm.a.Ws.Git.multi = false
	sel := gm.docChangeRow(rows)
	if sel < 0 && gm.a.Ws.Git.after.set { // 暂存 / 丢弃了选中的那行：停在原来位置的下一行，不丢选中
		sel = gm.a.Ws.Git.after.pick(rows)
		gm.a.Ws.Git.after = gitAfter{}
	}
	gm.a.Ws.Git.Sel, gm.a.Ws.Git.prev = sel, sel
	gm.chooseGit(rows, sel)
}

// docChangeRow 是 syncChangeSel 要选中的行（见它的说明），没有为 -1。
func (gm GitMod) docChangeRow(rows []ChangeRow) int {
	d := gm.ed().CurrentDoc()
	if gm.a.Ws.Git.wt != "" {
		if d == gm.a.Ws.Git.wtDoc {
			if i := slices.IndexFunc(rows, func(cr ChangeRow) bool {
				return cr.Kind == RowWorktree && cr.Wt.Path == gm.a.Ws.Git.wt
			}); i >= 0 {
				return i
			}
		}
		gm.a.Ws.Git.wt = ""
	}
	if gm.a.Ws.Git.stash != "" {
		if d == gm.a.Ws.Git.stashDoc {
			if i := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowStash && cr.Stash.Hash == gm.a.Ws.Git.stash }); i >= 0 {
				return i
			}
		}
		gm.a.Ws.Git.stash = ""
	}
	if gm.a.Ws.Git.dir != (ChangeKey{}) {
		if d == gm.a.Ws.Git.dirDoc {
			if i := slices.IndexFunc(rows, func(cr ChangeRow) bool { return cr.Key() == gm.a.Ws.Git.dir }); i >= 0 {
				return i
			}
		}
		gm.a.Ws.Git.dir = ChangeKey{}
	}
	switch {
	case d == nil:
	case d.IsChangeDiff() && d.Change.Kind != git.InCommit:
		return slices.IndexFunc(rows, func(cr ChangeRow) bool {
			return cr.Kind == RowChange && cr.Repo.Root == d.Root && cr.Change.Kind == d.Change.Kind && cr.Change.Path == d.Change.Path
		})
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

// GitRowOf 是 Git 栏里仓库 r 的段头所在的行，没有为 -1。
func (gm GitMod) GitRowOf(r *Repo) int {
	return slices.IndexFunc(gm.GitRows(), func(cr ChangeRow) bool { return cr.Kind == RowRepo && cr.Repo == r })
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

// GitMod 是 Git 面板模块：改动列表、暂存、贮藏、提交框（75 个方法，原来挂在 App 上）。零值不能用：从 App.Git() 拿。
type GitMod struct{ a *App }

// Git 是 Git 面板模块：改动列表、暂存、贮藏、提交框。
func (a *App) Git() GitMod { return GitMod{a} }

// Git 栏模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// gitEdDeps 是Git 栏模块用的编辑器模块方法。
type gitEdDeps interface {
	CurrentDoc() *docs.Doc
	OpenDiff(r *Repo, ch git.Change, pin bool) *docs.Doc
	ShowSidebar(mode string)
	reloadWork(dir string)
}

func (gm GitMod) ed() gitEdDeps { return gm.a.Ed() }

// gitHistDeps 是Git 栏模块用的历史模块方法。
type gitHistDeps interface {
	clearRefHistories(keep *Repo)
	viewWorktree(r *Repo, w Worktree)
}

func (gm GitMod) hist() gitHistDeps { return gm.a.Hist() }

// gitOpsDeps 是Git 栏模块暂存、丢弃、合并、推送和打开冲突用的 Git 操作模块方法。
type gitOpsDeps interface {
	Discard(r *Repo, ch git.Change)
	Merge(r *Repo, b git.Branch)
	OpenConflict(r *Repo, ch git.Change, pin bool) *docs.Doc
	Stage(r *Repo, paths ...string)
	Unstage(r *Repo, paths ...string)
	openInList(r *Repo, ch git.Change, files []git.Change, pin bool)
	pushNow(r *Repo)
}

func (gm GitMod) ops() gitOpsDeps { return gm.a.Ops() }

// gitOpsQueueDeps 是Git 栏模块排写命令用的 Git 操作模块方法。
type gitOpsQueueDeps interface {
	Blocked(why string) bool
	RunOp(r *Repo, label string, args ...string)
	RunOpThen(r *Repo, label string, then func(out string), args ...string)
	runChecked(r *Repo, label string, check func(ctx context.Context, root string) error, then func(out string), args ...string)
}

func (gm GitMod) opsQueue() gitOpsQueueDeps { return gm.a.Ops() }

// gitPrefsDeps 是Git 栏模块用的设置模块方法。
type gitPrefsDeps interface {
	commitArgs(msg string) []string
}

func (gm GitMod) prefs() gitPrefsDeps { return gm.a.Prefs() }

// gitReposDeps 是Git 栏模块用的仓库模块方法。
type gitReposDeps interface {
	RefreshRepo(r *Repo, why string)
	syncWtWatch(r *Repo)
}

func (gm GitMod) repos() gitReposDeps { return gm.a.Repos() }

// gitTermDeps 是Git 栏模块用的终端模块方法。
type gitTermDeps interface {
	now() time.Time
	WtAgent(r *Repo, w Worktree) AgentState
	agentKind(s AgentState) AgentKind
	agentHasPane(s AgentState) bool
}

func (gm GitMod) term() gitTermDeps { return gm.a.Term() }

// gitWinDeps 是Git 栏模块用的窗口模块方法。
type gitWinDeps interface {
	ListDo(l ListID, op ListOp, row int)
	RequestFocusOn(r FocusReq)
}

func (gm GitMod) win() gitWinDeps { return gm.a.Win() }

// gitWtDeps 是Git 栏模块用的工作树模块方法。
type gitWtDeps interface {
	loadWtInfo(r *Repo)
}

func (gm GitMod) wt() gitWtDeps { return gm.a.Wt() }
