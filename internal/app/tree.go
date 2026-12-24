package app

import (
	"cmp"
	"container/heap"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/globs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

// TreeMod 是文件树模块：树的展开和选择、文件操作和撤销、拖放、剪贴板。零值不能用：从 App.Tree() 拿。
type TreeMod struct{ a *App }

// Tree 是文件树模块：树的展开和选择、文件操作和撤销、拖放、剪贴板。
func (a *App) Tree() TreeMod { return TreeMod{a} }

// st 是这个工作区里文件树模块的状态。每次现取：换了工作区，拿到的是新的那份。
func (tr TreeMod) st() *TreeState { return &tr.a.Ws.Tree }

// RepoTree 是文件树模块按仓库记的（仓库上的挂件，TreeOf 取）：这个仓库的文件树、侧栏里展开没有，
// 按 files.exclude 藏了多少、按的哪些模式，大仓库里找空目录读到哪了。
type RepoTree struct {
	Files      files.Tree
	Expanded   bool           // 侧栏文件树里这个仓库展开着
	Excluded   int            // 按 files.exclude 藏掉的文件和目录数（整棵读时数的，exclude.go）
	exclude    globs.Set      // 文件树最近一次整棵读时按的 files.exclude
	excludeKey string         // exclude 是哪些模式（比较变了没有）
	emptyRead  map[string]int // 大仓库里读过一层找空目录的目录 → 那次文件列表的 Gen（emptylazy.go）
	emptyAt    [2]int         // lazyEmpty 上次看的时候 Files 的 Gen、Version
}

func treeExtKey() repo.ExtKey[RepoTree] { return repo.ExtKey[RepoTree]{Name: "app.tree"} }

// TreeOf 是文件树模块在仓库 r 上记的（第一次要时建）。
func TreeOf(r *Repo) *RepoTree { return repo.Ext(r, treeExtKey()) }

// FilesOf 是仓库 r 的文件树。
func FilesOf(r *Repo) *files.Tree { return &TreeOf(r).Files }

// TreeState 是侧栏文件树模块的状态：筛选、光标和多选、点击和拖动、"隐藏的文件"、能撤销的文件操作、复制的文件、
// 正在输入的名字、行的缓存和悬停提示。只有文件树的文件（tree*.go、file*.go、exclude.go、dirtip.go、chosen.go）碰它的字段。
type TreeState struct {
	Filter      string
	Sel         FileKey          // 文件树的光标行（键盘从它走、新建放在它的目录），零值为没有；在第几行见 TreeSelRow
	selAt       selAt            // TreeSelRow 上次找到的
	Chosen      *ui.Set[FileKey] // 文件树里选中的行（⌘点、⇧点、⌘A 多选），见 ChosenRows
	anchor      treeAnchor       // ⇧点从哪行选起（应用自己选的、列表不知道的时候）
	ignoredOn   bool             // 文件树最近一次读的时候开没开"显示被忽略的文件"（设置改了对不上就全部重读）
	excludeOn   string           // 文件树最近按的设置里的"隐藏的文件"（exclude.go）
	CompareSel  string           // 文件树右键"选择以进行比较"记下的文件的磁盘路径，没选为空（filecompare.go）
	Undo        []FileOp         // 文件树能撤销的操作，最新的在后（fileundo.go）
	excludeWait debounce         // 设置里的"隐藏的文件"停手之后重读
	wsExclude   []string         // 工作区文件 settings 的 files.exclude（exclude.go）
	wsMod       time.Time        // 读 wsExclude 时工作区文件的修改时间
	cache       treeCache
	dragCache   treeDragCache // 多选时拖的东西（TreeDragOf）
	revealLater *revealReq
	follow      follow               // 文件树跟随当前文件（FollowCurrent）
	dragging    bool                 // 文件树里有行在拖（界面写，FollowCurrent 读：拖的时候树不跟着动）
	rowTips     map[FileKey]rowTip   // 文件树行的悬停提示，仓库刷新之后重算（RowTip）
	dirInfos    map[FileKey]*dirInfo // 目录行悬停提示的大小、最近改动（dirtip.go）
	Edit        *TreeEdit            // 文件树里正在输入的名字（新建 / 重命名），nil 为没有
	focused     bool                 // 这一帧文件树有焦点（界面每帧写；⌘N 据此决定建在哪）
}

// initChosen 给多选一个空的集合：界面跟着它，工作区在就一直是这一个。
func (s *TreeState) initChosen() { s.Chosen = ui.NewSet[FileKey]() }

func (t *TreeState) init(exclude string) { t.excludeOn = exclude }

// close 停掉还在等的“隐藏的文件”重读（工作区关的时候）。
func (t *TreeState) close() { t.excludeWait.stop() }

// beginFrame 在一帧开头清掉焦点（文件树画出来时再报）。
func (t *TreeState) beginFrame() { t.focused = false }

// rowsChanged 是行的来源变了（展开收起、仓库增删、文件列表、设置）：下次要行时重算。
func (t *TreeState) rowsChanged() { t.cache.ver++ }

// clearChosen 清掉多选（仓库删了，键可能指着它）。
func (t *TreeState) clearChosen() { t.Chosen.Clear() }

// treeExclude 是文件树最近一次整棵读仓库 r 时按的 files.exclude。
func (tr TreeMod) treeExclude(r *Repo) globs.Set { return TreeOf(r).exclude }

// excluded 是仓库 r 里的 rel 被 files.exclude 藏起来了（按文件树最近一次整棵读时的）。
func (tr TreeMod) excluded(r *Repo, rel string) bool { return TreeOf(r).exclude.MatchRoot(rel) }

// saveRepoTree 把仓库 r 在文件树里展开没有、展开着的目录记进会话 s。
func (tr TreeMod) saveRepoTree(s *workspace.Session, r *Repo) {
	if TreeOf(r).Expanded {
		s.Open = append(s.Open, r.Root)
	}
	if dirs := slices.Sorted(maps.Keys(FilesOf(r).Open)); len(dirs) > 0 {
		if s.Dirs == nil {
			s.Dirs = map[string][]string{}
		}
		s.Dirs[r.Root] = dirs
	}
}

// restoreRepoTree 照会话 s 放回仓库 r 在文件树里的展开（开窗口时，仓库列表建好之后）。
func (tr TreeMod) restoreRepoTree(s *workspace.Session, r *Repo) {
	TreeOf(r).Expanded = slices.Contains(s.Open, r.Root)
	for _, d := range s.Dirs[r.Root] {
		FilesOf(r).SetOpen(d, true)
	}
}

// rowsChanged 是文件树的行的来源在别处变了（仓库增删、换成普通文件夹、嵌套的工作树、设置）：下次要行时重算。
func (tr TreeMod) rowsChanged() { tr.st().rowsChanged() }

// clearChosen 清掉文件树的多选（仓库删了，键可能指着它）。
func (tr TreeMod) clearChosen() { tr.st().clearChosen() }

// selAt 是光标那一行的行号，按键和行的版本记着：每一跳都要问，树可能有十万行。
type selAt struct {
	key FileKey
	n   int // treeCache.n
	row int
}

// TreeSel 是文件树光标那一行的键，零值为没有。
func (tr TreeMod) TreeSel() FileKey { return tr.st().Sel }

// TreeSelRow 是光标那一行在 TreeRows 里的行号；没有光标，或它收起来了、筛掉了、不在了，为 -1。
func (tr TreeMod) TreeSelRow() int {
	rows, s := tr.TreeRows(), tr.st()
	if s.Sel == (FileKey{}) {
		return -1
	}
	if s.selAt.key != s.Sel || s.selAt.n != s.cache.n {
		s.selAt = selAt{s.Sel, s.cache.n, slices.IndexFunc(rows, func(row TreeRow) bool { return row.Key() == s.Sel })}
	}
	return s.selAt.row
}

// CurRow 是光标那一行，没有为 false。
func (tr TreeMod) CurRow() (TreeRow, bool) { return tr.TreeRowAt(tr.TreeSelRow()) }

// TreeSelection 是文件树里选中的多行（⌘点、⇧点、⌘A、拖着选）。
func (tr TreeMod) TreeSelection() *ui.Set[FileKey] { return tr.st().Chosen }

// FilterInput 是文件树筛选框里的字（变了调 SetFilter）。
func (tr TreeMod) FilterInput() *string { return &tr.st().Filter }

// NoteTreeFocus 报这一帧文件树有没有键盘。
func (tr TreeMod) NoteTreeFocus(on bool) { tr.st().focused = on }

// TreeHasFocus 是这一帧文件树有键盘。
func (tr TreeMod) TreeHasFocus() bool { return tr.st().focused }

// NoteTreeDrag 报文件树里的行拖起来了、放下了。
func (tr TreeMod) NoteTreeDrag(on bool) { tr.st().dragging = on }

// 这个文件是侧栏"文件"模式的那棵树：每个仓库是一个根节点，下面是它的文件树
// （git ls-files，展开时才读）；只有一个仓库时没有仓库行（rooted），直接从它的文件开始。顶上的筛选框筛所有仓库。

// TreeRow 是侧栏文件树的一行：仓库根、仓库里的目录 / 文件，或一行说明（如读失败）。
type TreeRow struct {
	Repo   *Repo
	Root   bool   // 仓库根
	Note   string // 说明行的文字
	Edit   bool   // 输入框：新建时插进来的一行（Path 是目标目录），或正在重命名的那行（见 App.Edit）
	Parent int    // 上一级目录 / 仓库行在 TreeRows 里的下标；最外一级为 -1
	files.Row
}

// Shape 是这一行画出来的部分：上一级在第几行（Parent）看不出来。
func (r TreeRow) Shape() TreeRow {
	r.Parent = 0
	return r
}

// treeCache 是按版本缓存的行：仓库列表、展开、筛选（ver）或任一仓库的文件树
// （Files.Version 只增不减，所以和也只增）变了才重算。
type treeCache struct {
	ver       int
	rows      []TreeRow
	key       [2]int
	n         int // 重算过几次（TreeRowsVersion）
	Truncated bool
}

// TreeTruncated 是筛选结果超过 files.FilterCap，只显示了前面的。
func (tr TreeMod) TreeTruncated() bool { return tr.st().cache.Truncated }

// TreeRowsVersion 是行重算过几次：没变，TreeRows 就还是那些行（界面按它决定要不要重排列表，不用比十万行）。
func (tr TreeMod) TreeRowsVersion() int {
	tr.TreeRows()
	return tr.st().cache.n
}

// TreeRows 是侧栏文件树现在显示的行。
func (tr TreeMod) TreeRows() []TreeRow {
	sum := 0
	for _, r := range tr.a.Ws.Repos {
		if TreeOf(r).Expanded && !tr.Filtering() {
			FilesOf(r).ReadLazy(r.Root) // 刚展开的被忽略目录读一层（只读磁盘，一层很快）
			tr.lazyEmpty(r)             // 大仓库刚展开的目录后台读一层找空目录
		}
		sum += FilesOf(r).Version
	}
	key := [2]int{tr.st().cache.ver, sum}
	if tr.st().cache.rows != nil && tr.st().cache.key == key {
		return tr.st().cache.rows
	}
	tr.st().cache.n++
	tr.st().cache.key = key
	rows := tr.st().cache.rows[:0]
	tr.st().cache.Truncated = false
	if pat := fuzzy.New(tr.st().Filter); !pat.Empty() {
		tr.st().cache.rows = tr.filterRows(pat, rows)
		return tr.st().cache.rows
	}
	var tmp []files.Row
	for _, r := range tr.a.Ws.Repos {
		from := len(rows) - 1 // 仓库行的下标；没有仓库行时是它要在的那一行的前面
		if tr.rooted() {
			from++
			rows = append(rows, TreeRow{Repo: r, Root: true, Parent: -1, Row: files.Row{Name: r.Name, Dir: true, Open: TreeOf(r).Expanded}})
		}
		if !TreeOf(r).Expanded {
			continue
		}
		switch {
		case FilesOf(r).Err != nil && !tr.rooted(): // 列表上面那一条说（TreeError）
		case FilesOf(r).Err != nil:
			rows = append(rows, TreeRow{Repo: r, Note: i18n.Tf("读文件列表失败：%s", FilesOf(r).Err.Error()), Row: files.Row{Depth: 1}})
		case FilesOf(r).Loaded && FilesOf(r).Root != nil && len(FilesOf(r).Root.Dirs)+len(FilesOf(r).Root.Files) == 0:
			rows = append(rows, TreeRow{Repo: r, Note: i18n.T("仓库里没有文件"), Row: files.Row{Depth: 1}})
		default:
			codes, marks := files.Marks(r.Status.Changes)
			if tr.a.W.Shared.Settings.TreeNoCompact {
				tmp = FilesOf(r).Rows(1, codes, marks, tmp[:0])
			} else {
				tmp = FilesOf(r).CompactRows(1, keepDir(tr.st().Edit, r), codes, marks, tmp[:0])
			}
			for _, fr := range tmp {
				if fr.More > 0 {
					rows = append(rows, TreeRow{Repo: r, Note: i18n.Tf("还有 %d 项没列", fr.More), Row: fr})
					continue
				}
				rows = append(rows, TreeRow{Repo: r, Row: fr})
			}
		}
		if e := tr.st().Edit; e != nil && e.Repo == r {
			rows = withEdit(rows, from, e)
		}
		fillTreeParents(rows, from)
	}
	tr.st().cache.rows = rows
	return rows
}

// rooted 是文件树里画不画仓库行。只有一个仓库时不画：它叫什么、在哪个分支标题栏上写着，它的文件一直展开着，
// 右键菜单和放下东西的地方是列表的空白处（ui 的 blankMenu、dropOnRepo），读不出来的由列表上面那一条说（TreeError）。
func (tr TreeMod) rooted() bool { return tr.a.Ws.OneRepo() == nil }

// TreeError 是只有一个仓库时它的文件列表读不出来的原因，读得出来、或有仓库行（那里有一行说明）是空的。
func (tr TreeMod) TreeError() string {
	if r := tr.a.Ws.OneRepo(); r != nil && FilesOf(r).Err != nil {
		return FilesOf(r).Err.Error()
	}
	return ""
}

// fillTreeParents 用 O(深度) 的栈填好单个仓库一段行的 Parent 下标：最外一级为 -1，其他行是包裹它的父目录 / 仓库行在 rows 里的下标。
// rows[from] 是仓库行；没有仓库行时 from 是 -1，第一级的上面什么都没有。
func fillTreeParents(rows []TreeRow, from int) {
	if from >= len(rows) {
		return
	}
	if from >= 0 {
		rows[from].Parent = -1
	}
	var buf [32]int
	stack := append(buf[:0], from) // stack[d] 是深度 d 最近展开着的目录 / 仓库行下标
	for i := from + 1; i < len(rows); i++ {
		d := rows[i].Depth
		if d <= 0 {
			rows[i].Parent = -1
			continue
		}
		parent := -1
		if d-1 < len(stack) {
			parent = stack[d-1]
		}
		rows[i].Parent = parent
		if rows[i].Dir && rows[i].Open && rows[i].Note == "" {
			if d < len(stack) {
				stack = stack[:d+1]
				stack[d] = i
			} else {
				for len(stack) < d {
					stack = append(stack, -1)
				}
				stack = append(stack, i)
			}
		} else if d < len(stack) {
			stack = stack[:d]
		}
	}
}

// filterRows 是筛选时的行：所有仓库里模糊匹配 pat 的文件放在一起比分，取最好的 files.FilterCap 个
// （分一样时路径短的在前，再按仓库的顺序、树的顺序），然后照仓库的顺序分组（各组前面是仓库行，见 rooted），组里按分。
// 一边匹配一边只留着最好的那些（topHits），不把几万个匹配都存下来排（5 万个文件敲一个字母时要几 MB）。
func (tr TreeMod) filterRows(pat fuzzy.Pattern, rows []TreeRow) []TreeRow {
	var top topHits
	for i, r := range tr.a.Ws.Repos {
		FilesOf(r).Match(pat, func(s files.Scored) { top.offer(repoHit{s, int32(i), top.seen}) })
	}
	all := top.h
	tr.st().cache.Truncated = int(top.seen) > len(all)
	slices.SortFunc(all, func(x, y repoHit) int {
		if x.repo != y.repo {
			return int(x.repo - y.repo)
		}
		return cmp.Compare(y.rank(), x.rank()) // 组里按分（先后各不相同，不用稳定排序）
	})
	var codes map[string]byte
	repoIdx := -1
	for i, h := range all {
		r := tr.a.Ws.Repos[h.repo]
		if i == 0 || all[i-1].repo != h.repo {
			if tr.rooted() {
				repoIdx = len(rows)
				rows = append(rows, TreeRow{Repo: r, Root: true, Parent: -1, Row: files.Row{Name: r.Name, Dir: true, Open: true}})
			}
			codes, _ = files.Marks(r.Status.Changes)
		}
		rows = append(rows, TreeRow{Repo: r, Parent: repoIdx, Row: FilesOf(r).HitRow(pat, h.Scored, 1, codes)})
	}
	return rows
}

// repoHit 是筛选匹配到的一个文件、它在 a.Repos 里的下标和匹配到的先后（仓库的顺序、树的顺序）。
type repoHit struct {
	files.Scored
	repo, seq int32
}

// rank 是 h 排在哪：越大越靠前（分高的、一样时路径短的、再一样时先匹配到的）。路径不到 1024 字节、
// 文件不到 1600 万个，三段不会叠在一起。
func (h repoHit) rank() int64 {
	return int64(h.Score)<<40 - int64(len(h.Path))<<24 - int64(h.seq)
}

// topHits 是一边匹配一边留着的最好的 files.FilterCap 个：h 是堆，最差的那个在 h[0]，比它好的才换进来；seen 是匹配到了几个。
type topHits struct {
	h    hitHeap
	seen int32
}

func (t *topHits) offer(x repoHit) {
	t.seen++
	if len(t.h) < files.FilterCap {
		heap.Push(&t.h, x)
	} else if x.rank() > t.h[0].rank() {
		t.h[0] = x
		heap.Fix(&t.h, 0)
	}
}

type hitHeap []repoHit

func (h hitHeap) Len() int           { return len(h) }
func (h hitHeap) Less(i, j int) bool { return h[i].rank() < h[j].rank() }
func (h hitHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *hitHeap) Push(x any)        { *h = append(*h, x.(repoHit)) }
func (h *hitHeap) Pop() any          { panic("topHits 只换最差的，不往外拿") }

// filtering 是筛选框里有字（只有空格不算，和 fuzzy.New 去掉的一样）。
func filtering(q string) bool { return strings.TrimSpace(q) != "" }

// Filtering 是文件树在筛选：筛选框里有字（只有空格不算，照常显示树）。
func (tr TreeMod) Filtering() bool { return filtering(tr.st().Filter) }

// keepDir 是仓库 r 里不和上下合成一行的目录：输入框对着的那个（新建放在它下面、重命名的就是它），没有为空。
func keepDir(e *TreeEdit, r *Repo) string {
	switch {
	case e == nil || e.Repo != r:
		return ""
	case e.Kind == EditRename:
		return e.Path
	}
	return e.Dir
}

// rowOf 是 rows 里仓库 r 的 rel 那一行：空 rel 是仓库行，目录（dir）也认合并行里的一段；没有为 -1。
func rowOf(rows []TreeRow, r *Repo, rel string, dir bool) int {
	return slices.IndexFunc(rows, func(row TreeRow) bool {
		switch {
		case row.Repo != r || row.Note != "" || row.Edit:
			return false
		case rel == "":
			return row.Root
		case dir:
			return !row.Root && row.Dir && row.Holds(rel)
		}
		return !row.Root && !row.Dir && row.Path == rel
	})
}

// withEdit 把输入框放进仓库 e.Repo 的那段行（rows[from] 是仓库行，没有仓库行时 from 是 -1）：新建时插在目标目录那行下面第一行，
// 重命名时标出那一行。目标还没读到（文件列表在读）就先不放，读到后行会重算。
func withEdit(rows []TreeRow, from int, e *TreeEdit) []TreeRow {
	if e.Kind == EditRename {
		for i := from + 1; i < len(rows); i++ {
			if rows[i].Note == "" && rows[i].Path == e.Path {
				rows[i].Edit = true
				break
			}
		}
		return rows
	}
	at, depth := from, 1
	if e.Dir != "" {
		at = slices.IndexFunc(rows[from+1:], func(row TreeRow) bool { return row.Dir && row.Note == "" && row.Path == e.Dir })
		if at < 0 {
			return rows
		}
		at += from + 1
		depth = rows[at].Depth + 1
	}
	return slices.Insert(rows, at+1, TreeRow{Repo: e.Repo, Edit: true, Row: files.Row{Path: e.Dir, Depth: depth, Dir: e.IsDir}})
}

// TreeRowAt 是第 i 行，越界为 false。
func (tr TreeMod) TreeRowAt(i int) (TreeRow, bool) {
	rows := tr.TreeRows()
	if i < 0 || i >= len(rows) {
		return TreeRow{}, false
	}
	return rows[i], true
}

// emptyDirs 是整棵找到的空目录（files.FindEmptySkip）：被忽略的目录（git ls-files --directory 列出来的 node_modules/ 那样的）
// 不进去找；去掉嵌套仓库里的；不显示被忽略的文件时再去掉被忽略的。haveSkip 为真时直接复用已取到的被忽略目录列表，免再起一次 git。
// 子模块、被忽略的目录里的由 Files.SetEmpty 去掉。
func emptyDirs(ctx context.Context, root string, nested []string, showIgnored bool, skip []string, haveSkip bool) []string {
	if !haveSkip {
		if ig, err := git.LsIgnored(ctx, root); err == nil { // 列不了就整棵找
			skip = slices.DeleteFunc(ig, func(p string) bool { return !strings.HasSuffix(p, "/") })
		}
	}
	dirs := dropNested(gitNames(files.FindEmptySkip(ctx, root, skip)), nested)
	if showIgnored {
		return dirs
	}
	return notIgnored(ctx, root, dirs)
}

// gitNames 把从磁盘读来的仓库内路径换成 git 报的写法（files.GitName，就地换）：树里已经有合起来写的 dir-é 时，
// 磁盘上拆开写的那个和它底下的空目录不能再长出一个 dir-é。
func gitNames(paths []string) []string {
	for i, p := range paths {
		paths[i] = files.GitName(p)
	}
	return paths
}

// notIgnored 是 dirs 里没被 .gitignore 忽略的（一个 git check-ignore 进程）；问不了时一个都不要。
func notIgnored(ctx context.Context, root string, dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	ig, err := git.CheckIgnore(ctx, root, dirs)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(dirs, func(d string) bool { return ig[d] })
}

// ToggleShowIgnored 开关"显示被忽略的文件"：所有窗口的文件树都重读（SettingsChanged 里）。
func (tr TreeMod) ToggleShowIgnored() {
	tr.a.W.Shared.Settings.ShowIgnored = !tr.a.W.Shared.Settings.ShowIgnored
	tr.a.Prefs().SettingsChanged()
}

// reloadIgnored 在"显示被忽略的文件"和文件树读的时候不一样时重读所有仓库的文件列表（关掉时被忽略的行和读到的一层都丢掉）。
func (tr TreeMod) reloadIgnored() {
	if tr.st().ignoredOn == tr.a.W.Shared.Settings.ShowIgnored {
		return
	}
	tr.st().ignoredOn = tr.a.W.Shared.Settings.ShowIgnored
	tr.reloadAllFiles()
}

// EnsureFiles 读仓库的文件列表，已经读过或正在读就什么都不做。
func (tr TreeMod) EnsureFiles(r *Repo) {
	if !FilesOf(r).Loaded && !FilesOf(r).Loading {
		tr.LoadFiles(r)
	}
}

// repoExpanded 是仓库 r 在文件树里展开着。
func (tr TreeMod) repoExpanded(r *Repo) bool { return TreeOf(r).Expanded }

// reposChanged 是工作区打开了、仓库加了或移除了以后。只剩一个仓库时没有仓库行可以点开（rooted）：让它展开着，再加一个进来时也还开着。
func (tr TreeMod) reposChanged() {
	if r := tr.a.Ws.OneRepo(); r != nil {
		TreeOf(r).Expanded = true
	}
	tr.st().rowsChanged()
}

// expandRepo 在文件树里展开仓库 r；已经展开着就不动，返回假。不读文件列表（要读的调 EnsureFiles）。
func (tr TreeMod) expandRepo(r *Repo) bool {
	if TreeOf(r).Expanded {
		return false
	}
	TreeOf(r).Expanded = true
	tr.st().rowsChanged()
	return true
}

// ToggleRepo 展开或收起文件树里的一个仓库。
func (tr TreeMod) ToggleRepo(r *Repo) {
	TreeOf(r).Expanded = !TreeOf(r).Expanded
	tr.st().cache.ver++
	if TreeOf(r).Expanded {
		tr.EnsureFiles(r)
	}
}

// ToggleDir 展开或收起仓库里的一个目录。p 在合并行里时按那一行来（ToggleRow：收起只收最深那段，展开每一层都展开）。
func (tr TreeMod) ToggleDir(r *Repo, p string) {
	if !tr.Filtering() {
		rows := tr.TreeRows()
		if i := rowOf(rows, r, p, true); i >= 0 && p != "" {
			FilesOf(r).ToggleRow(rows[i].Row)
			return
		}
	}
	FilesOf(r).Toggle(p)
}

// CollapseAll 收起所有仓库的所有目录，只留当前仓库展开。
func (tr TreeMod) CollapseAll() {
	cur := tr.a.Ws.Current()
	for _, r := range tr.a.Ws.Repos {
		FilesOf(r).CollapseAll()
		TreeOf(r).Expanded = r == cur
	}
	tr.st().cache.ver++
}

// SetFilter 改筛选词；有筛选时把还没读的仓库的文件列表都读上。选中的留着，筛掉的那些不算（见 ChosenRows）。
func (tr TreeMod) SetFilter(q string) {
	tr.st().Filter = q
	tr.st().Sel = FileKey{}
	tr.st().cache.ver++
	if filtering(q) {
		for _, r := range tr.a.Ws.Repos {
			tr.EnsureFiles(r)
		}
	}
}

// ClickTreeRow 处理文件树里点了光标那行（submit 为假）和双击、回车：仓库行切到这个仓库并展开 / 收起，
// 目录展开收起，文件打开（当前仓库也切到它的仓库），单击是预览。键盘走到一行只选中，不调它。
// 选了多行（⌘点、⇧点、⌘A）时点击不预览，回车把选中的文件都打开。alt 是按着 ⌥ 点的：文件不预览，在侧边打开（OpenFileSide）。
func (tr TreeMod) ClickTreeRow(submit, alt bool) {
	row, ok := tr.CurRow()
	if !ok || row.Note != "" || row.Edit {
		return
	}
	switch n := tr.st().Chosen.Len(); {
	case n > 1, n == 1 && !tr.st().Chosen.Has(row.Key()):
		// 选了多行，或 ⌘点把光标那行取消了（光标还在它上面）
		if submit {
			tr.OpenRows(tr.ChosenRows())
		}
		return
	case n == 0 && !submit:
		return // ⌘点把唯一选中的那行取消了
	}
	r := row.Repo
	switch {
	case row.Root:
		i := slices.Index(tr.a.Ws.Repos, r)
		if tr.a.Ws.Current() != r {
			tr.a.SelectRepo(i)
		} else if !tr.Filtering() {
			tr.ToggleRepo(r)
		}
	case row.Dir:
		FilesOf(r).ToggleRow(row.Row)
	case row.Sub != 0 && submit:
		tr.a.UseRepo(r)
		tr.a.Ops().OpenSubmodule(r, row.Path)
	case row.Sub != 0:
		tr.a.UseRepo(r) // 单击只选中：子模块不是文件，没有预览
	case submit:
		tr.a.UseRepo(r)
		tr.a.Ed().OpenFile(r, row.Path, true)
	case alt:
		tr.a.UseRepo(r)
		tr.a.Ed().OpenFileSide(r, row.Path)
	default:
		tr.a.UseRepo(r)
		tr.a.Ed().OpenFile(r, row.Path, false)
	}
}

// OpenSideChosen 是文件树里的 ⌥回车：选中的文件都在侧边打开（OpenRowsSide），没选就是光标那行；
// 只有一个目录 / 仓库行时和回车一样展开 / 收起。
func (tr TreeMod) OpenSideChosen() {
	if rows := tr.ChosenRows(); len(rows) == 1 && rows[0].Dir {
		tr.ClickTreeRow(true, false)
	} else {
		tr.OpenRowsSide(rows)
	}
}

// QuickLookChosen 是文件树里的空格：用系统的"快速查看"看光标那一行（文件、目录、仓库行都行）。
// 面板一次只看一项，选了多行也只看光标那行；面板开着时再按是换成新的那项，关它是面板自己的事（空格 / Esc）。
func (tr TreeMod) QuickLookChosen() {
	row, ok := tr.CurRow()
	if !ok || row.Note != "" || row.Edit {
		rows := tr.ChosenRows()
		if len(rows) == 0 {
			return
		}
		row = rows[0]
	}
	tr.QuickLook(row.FullPath())
}

// QuickLook 用系统的"快速查看"面板看 path（只看，不改文件）；打不开时说一声。
func (tr TreeMod) QuickLook(path string) {
	if err := tr.a.W.Host.Preview(path); err != nil {
		tr.a.Fail(i18n.T("快速查看失败"), err)
	}
}

// TreeRight 是文件树里按 →：展开选中的仓库 / 目录，已经展开就走到第一个子项。
func (tr TreeMod) TreeRight() {
	row, ok := tr.CurRow()
	if !ok || !row.Dir {
		return
	}
	switch {
	case row.Root && !row.Open:
		tr.ToggleRepo(row.Repo)
	case !row.Root && !row.Open:
		FilesOf(row.Repo).ToggleRow(row.Row) // 合并行每一层都展开
	default:
		if i := tr.TreeSelRow() + 1; i < len(tr.TreeRows()) {
			tr.setTreeSel(i)
			tr.a.Win().ListDo(ListFiles, ScrollIntoView, i)
		}
	}
}

// TreeLeft 是文件树里按 ←：收起选中的仓库 / 目录，已经收起就走到上一级。
func (tr TreeMod) TreeLeft() {
	row, ok := tr.CurRow()
	if !ok {
		return
	}
	switch {
	case row.Root && row.Open && !tr.Filtering():
		tr.ToggleRepo(row.Repo)
		return
	case row.Dir && !row.Root && row.Open:
		FilesOf(row.Repo).ToggleRow(row.Row) // 合并行只收最深那段
		return
	case row.Root:
		return
	}
	rows := tr.TreeRows()
	if p := row.Parent; p >= 0 && p < len(rows) {
		tr.setTreeSel(p)
		tr.a.Win().ListDo(ListFiles, ScrollIntoView, p)
	}
}

// OpenFirstMatch 是在筛选框里按回车：打开选中的文件，没选就打开第一个匹配的文件。
func (tr TreeMod) OpenFirstMatch() {
	if row, ok := tr.CurRow(); ok && !row.Dir && row.Note == "" {
		tr.a.Ed().OpenFile(row.Repo, row.Path, true)
		return
	}
	for _, row := range tr.TreeRows() {
		if !row.Dir && row.Note == "" {
			tr.a.Ed().OpenFile(row.Repo, row.Path, true)
			return
		}
	}
}

// Reveal 在文件树里展开到某个文件或目录并选中它（标签菜单和面包屑的"在文件树里显示"）；
// 目录也展开，空 rel 是仓库那一行（没有仓库行时滚到最上面）。清掉筛选、侧栏切到文件模式。
func (tr TreeMod) Reveal(r *Repo, rel string) {
	if tr.st().Filter != "" {
		tr.SetFilter("")
	}
	tr.revealIn(r, rel, false)
	tr.a.Ed().ShowSidebar(workspace.ModeFiles)
	tr.followed() // 刚露出来的树不再跟当前文件，不然会盖掉这次要显示的
}

// revealIn 展开到 rel（文件或目录，空 rel 是仓库那一行）、选中、滚到它那里。不清筛选、不切侧栏、不动焦点和当前仓库
// （Reveal 和跟随当前文件共用）。文件列表还没读到就等读到再选；follow 是跟随发起的（读到时再看一次能不能跟）。
func (tr TreeMod) revealIn(r *Repo, rel string, follow bool) {
	if !TreeOf(r).Expanded {
		TreeOf(r).Expanded = true
		tr.st().cache.ver++
	}
	tr.EnsureFiles(r)
	dir := rel == "" || FilesOf(r).Dir(rel) != nil || FilesOf(r).DirLink(rel)
	FilesOf(r).Reveal(rel)
	if dir && rel != "" {
		FilesOf(r).SetOpen(rel, true)
	}
	at := rowOf(tr.TreeRows(), r, rel, dir) // 合并行里的一段选中那一行
	tr.setTreeSel(at)
	switch {
	case at >= 0:
		tr.a.Win().ListDo(ListFiles, ScrollIntoView, at)
	case rel == "" && !tr.rooted():
		tr.a.Win().ListDo(ListFiles, ScrollStart, 0)
	}
	if at < 0 && !FilesOf(r).Loaded {
		tr.st().revealLater = &revealReq{r, rel, follow} // 文件列表读到之后再选中
	}
}

// follow 是跟随当前文件记下的：跟过的那个标签、上一帧文件树露没露着。
type follow struct {
	key   docs.Key
	shown bool
}

// treeShown 是文件树露着：侧栏开着、在文件模式、没在筛选。
func (tr TreeMod) treeShown() bool {
	return tr.a.W.Lay.Sidebar && tr.a.W.Lay.SidebarMode == workspace.ModeFiles && !tr.Filtering()
}

// followed 记下当前标签已经跟过了（文件树也算露着）。
func (tr TreeMod) followed() {
	tr.st().follow.shown = tr.treeShown()
	if d := tr.a.Ed().CurrentDoc(); d != nil {
		tr.st().follow.key = d.Key()
	}
}

// FollowCurrent 是"文件树跟随当前文件"：当前标签换了（切标签、换组、从 ⌘P / 搜索 / 链接打开、关掉标签后落到别的、
// 会话恢复……）就把文件树展开到它、选中、滚到它那里。界面每帧画之前调一次，所以换当前标签的各条路只有这一个出口。
// 只动树：不换当前仓库、不切侧栏模式、不抢键盘。文件树没露着、正在输入名字、正在拖、设置关着都不跟；
// 文件树重新露出来（切回文件模式、清掉筛选）时跟一次；文件树自己打开的（光标就在它上面，或在多选里）不再跟。返回树变了没有。
func (tr TreeMod) FollowCurrent() bool {
	shown := tr.treeShown()
	if shown && !tr.st().follow.shown {
		tr.st().follow.key = docs.Key{} // 刚露出来：跟一次
	}
	tr.st().follow.shown = shown
	d := tr.a.Ed().CurrentDoc()
	if d == nil || !d.InTree() || d.Root == "" || d.Commit != "" ||
		!shown || tr.a.W.Shared.Settings.TreeNoFollow || tr.st().Edit != nil || tr.st().dragging {
		return false
	}
	k := d.Key()
	if k == tr.st().follow.key {
		return false
	}
	tr.st().follow.key = k
	r := tr.a.RepoFor(d.Root)
	if r == nil {
		return false
	}
	if row, ok := tr.CurRow(); ok && row.Repo == r && !row.Dir && row.Note == "" && row.Path == d.Rel {
		return false // 文件树自己打开的，或已经选着它
	}
	if tr.st().Chosen.Len() > 1 && tr.st().Chosen.Has(FileKey{Root: r.Root, Path: d.Rel}) {
		return false // 选了几行一起打开的（回车、⌥回车）：多选留着
	}
	if FilesOf(r).Loaded && !FilesOf(r).Has(d.Rel) {
		return false // 不在树里（被忽略的、刚删掉的……）
	}
	tr.revealIn(r, d.Rel, true)
	return true
}

// RevealCurrent 是文件树头上的"定位当前文件"和命令 file.revealCurrent：不管跟随开没开，清掉筛选、显示到当前文件。
func (tr TreeMod) RevealCurrent() {
	if tr.CanRevealCurrent() {
		d := tr.a.Ed().CurrentDoc()
		tr.Reveal(tr.a.RepoFor(d.Root), d.Rel)
	}
}

// CanRevealCurrent 是当前标签是仓库里的文件或它没提交的改动（"定位当前文件"能用）。
func (tr TreeMod) CanRevealCurrent() bool {
	d := tr.a.Ed().CurrentDoc()
	return d != nil && d.InTree() && d.Root != "" && tr.a.RepoFor(d.Root) != nil
}

// setTreeSel 是应用自己选中文件树的第 i 行（显示、新建、重命名之后，键盘 ← →；i 是 TreeRows 现在的行号），多选换成只选它；
// -1 是不选。⇧点从它选起。
func (tr TreeMod) setTreeSel(i int) {
	s := tr.st()
	s.Sel = FileKey{}
	if row, ok := tr.TreeRowAt(i); ok {
		s.Sel = row.Key()
	}
	tr.chooseCur()
}

// revealReq 是等文件列表读到之后要在树里选中的文件或目录。
type revealReq struct {
	repo   *Repo
	rel    string
	follow bool // 跟随当前文件发起的（读到时不切侧栏）
}

// dropNested 去掉落在套在仓库里面的工作树（如 .claude/worktrees/x）下的路径：那是另一份检出，不是这个仓库的文件。
// 未跟踪的它在 ls-files 里是一条 "x/"。
func dropNested(paths, nested []string) []string {
	if len(nested) == 0 {
		return paths
	}
	return slices.DeleteFunc(paths, func(p string) bool {
		p = strings.TrimSuffix(p, "/")
		return slices.ContainsFunc(nested, func(n string) bool { return files.Under(p, n) })
	})
}

// At 是同一行换成合并行里的一段 row（右键的是合并行 "internal / ui" 里的一段时，菜单对那一段）。
func (tr TreeRow) At(row files.Row) TreeRow {
	tr.Row = row
	return tr
}
