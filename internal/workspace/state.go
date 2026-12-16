package workspace

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// badFloat 返回 v 是否为 NaN 或无穷大（它们无法编码为 JSON，且 IEEE-754 比较会绕过普通范围检查）。
func badFloat(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }

// StateFile 记着用户加进来 / 从列表移除的仓库、界面设置（三个区域开没开、侧栏模式、
// 区域大小、diff 布局）和每个工作区上次打开的标签、展开的目录，放在应用自己的数据目录。
// 这些都不写进用户的 .code-workspace；那个文件只在用户拖动仓库排序时由 Reorder 改 folders 的顺序。
const StateFile = "state.json"

// Version 是 state.json 当前的版本。没有 version 的是原型时期的（面板表或四个布尔），要迁移；
// 从 2 起字段只加不改，旧版本的文件直接读（3 加了 sessions 和 settings；4 起会话里的 groups 记的是
// 和默认反过来的分组，贮藏默认收着，3 的文件里收起的贮藏就是默认，读的时候去掉；5 起界面默认英文，
// 设置里 lang 没写是"按默认"，4 及以前没写的是中文，读的时候补上 "zh"）。
const Version = 5

// firstPlain 是不用迁移、直接读的最早版本。
const firstPlain = 2

// firstToggled 是会话里的 groups 记"和默认反过来的分组"（而不是"收起的分组"）的第一个版本。
const firstToggled = 4

// firstEnglish 是界面默认英文的第一个版本：之前的文件 lang 没写是中文。
const firstEnglish = 5

// 侧栏的四种模式。
const (
	ModeFiles   = "files"
	ModeSearch  = "search"
	ModeGit     = "git"
	ModeOutline = "outline"
)

// State 是 state.json 的内容。跟着进程走的那部分在 Shared 里（指针）：一个进程的几个窗口指着同一份，
// 谁改了别的窗口马上看得到；盘上还是平铺在顶层（encoding/json 把嵌入的字段摊开）。
type State struct {
	Version int `json:"version"`
	*Shared
	// Added、Hidden 在内存里是当前工作区的：用"添加仓库"加进来的仓库根、从列表移除的工作区仓库。
	// 按工作区记在 Session 里，存盘时这两个字段是空的；读到老版本的（那时不分工作区）就归给第一个打开的工作区。
	Added  []string `json:"added,omitempty"`
	Hidden []string `json:"hidden,omitempty"`

	// Panels 是布局（三栏开关和大小、侧栏的页、diff 和右栏历史的看法）：盘上平铺在顶层，是最近存的那个窗口的；
	// 在内存里归窗口（app.Window.Lay），只在打开 / 存盘时和这里来回抄。
	Panels

	// Sessions 按工作区文件的路径记着上次关窗口（或切走）时的样子。
	Sessions map[string]*Session `json:"sessions,omitempty"`

	// Windows 是退出时开着的窗口的工作区（按槽位，空工作区的窗口是 ""），下次启动一个个开回来。
	// 只有一个窗口、开的就是最近的工作区（或空工作区）时不记，和以前的文件一样。
	Windows []string `json:"windows,omitempty"`
}

// Shared 是 state.json 里跟着进程走、几个窗口共用的：版本、最近的表、设置。State 嵌着它的指针，
// 窗口的注册表（app.Windows）让每个窗口的 State 指着同一份。
type Shared struct {
	AppVersion string   `json:"appVersion,omitempty"` // 上次用的应用版本（换了版本启动时状态栏提示一下）
	RecentWs   []string `json:"recentWs,omitempty"`   // 最近打开的工作区（.code-workspace 或目录，最近的在前，最多 MaxRecentWs 个）
	Recent     []string `json:"recent,omitempty"`     // 最近打开的文件（磁盘路径，最近的在前），快速打开里靠前

	CommitMsgs []string `json:"commitMsgs,omitempty"` // 提交成功过的信息（所有仓库共用，最近的在前），提交框里 ↑ 翻
	// SearchHistory 是最近搜索（侧栏搜索页回车、打开过结果的，最近的在前），搜索框里 ↑ 翻；连同当时的开关和包含 / 排除
	// （老版本只记字、叫 "searches"，读的时候迁过来，不再写回）。
	SearchHistory []SearchEntry `json:"searchHistory,omitempty"`
	// TaskHistory 是最近跑过的任务（面板 "!" 回车的，最近的在前，最多 MaxTaskHistory 条），面板里靠前。
	TaskHistory []TaskRun `json:"taskHistory,omitempty"`

	CloneDir string `json:"cloneDir,omitempty"` // 上次克隆到的父目录，克隆对话框默认放这里

	Settings Settings `json:"settings"` // 设置窗口里的那些
}

// Session 是一个工作区上次的样子：打开的文件标签、当前仓库、文件树里展开的仓库和目录、
// Git 栏里点过箭头的仓库段。
type Session struct {
	Added  []string            `json:"added,omitempty"`  // 用"添加仓库"加进这个工作区的仓库根
	Hidden []string            `json:"hidden,omitempty"` // 从列表移除的这个工作区的仓库
	Tabs   []Tab               `json:"tabs,omitempty"`
	Active int                 `json:"active"`           // 当前标签在 Tabs 里的下标，-1 为没有（或当前是 Diff 等不记的标签）
	Repo   string              `json:"repo,omitempty"`   // 当前仓库的根
	Open   []string            `json:"open,omitempty"`   // 展开着的仓库根
	Dirs   map[string][]string `json:"dirs,omitempty"`   // 仓库根 → 展开着的目录（仓库内路径）
	Git    map[string]string   `json:"git,omitempty"`    // 仓库根 → Git 栏里这一段 "open" / "closed"；没点过的（按有没有改动）不记
	Groups map[string][]string `json:"groups,omitempty"` // 仓库根 → Git 栏里这一段点过、和默认反过来的分组（conflict / staged / unstaged / untracked 默认展开，stash 默认收起）
	Terms  map[string]*Terms   `json:"terms,omitempty"`  // 仓库根 → 底栏里这个仓库的终端标签；只有默认那一个的不记
	WtOpen []string            `json:"wtOpen,omitempty"` // Git 栏里"工作树"块展开着的仓库根（默认收着，只记展开的）
	Layout *Layout             `json:"layout,omitempty"` // 编辑器分屏；没有 = 一组（老会话照旧）
	Panels *Panels             `json:"panels,omitempty"` // 三栏和 diff、历史的看法；没有 = 用顶层的（最近一次的）
}

// Panels 是一个工作区的布局：三栏开关和大小、侧栏的页、diff 和右栏历史的看法。在内存里是窗口的（app.Window.Lay），
// 存盘时记进会话、也照写进 State 顶层（嵌着，盘上平铺），顶层是最近一次的，给没记过的工作区和空工作区用。
type Panels struct {
	Sidebar           bool    `json:"sidebar"`
	RightBar          bool    `json:"rightBar"`
	BottomBar         bool    `json:"bottomBar"`
	SidebarMode       string  `json:"sidebarMode,omitempty"`
	SidebarW          float32 `json:"sidebarW,omitempty"`
	RightW            float32 `json:"rightW,omitempty"`
	BottomH           float32 `json:"bottomH,omitempty"`
	TermW             float32 `json:"termW,omitempty"`
	Unified           bool    `json:"unified,omitempty"`
	FullDiff          bool    `json:"fullDiff,omitempty"`
	DiffTrim          bool    `json:"diffTrim,omitempty"`
	HistAll           bool    `json:"histAll,omitempty"`
	HistBranches      bool    `json:"histBranches,omitempty"`
	HistNoGraph       bool    `json:"histNoGraph,omitempty"`
	OpenEditorsFolded bool    `json:"openEditorsFolded,omitempty"`
}

// SetPanels 把一个工作区记的布局 p 灌回 st，不合理的值换回默认。
func (st *State) SetPanels(p *Panels) {
	st.Panels = *p
	st.Panels.Clamp()
}

// Layout 是编辑器组的拆分树：叶子是一组，记它的标签在 Session.Tabs 里的下标、当前是其中第几个、
// 有没有键盘；否则是左右（Row）或上下分的两半，A 占 Ratio。只有一组时不记。
type Layout struct {
	Tabs  []int   `json:"tabs,omitempty"`
	Sel   int     `json:"sel,omitempty"`
	Focus bool    `json:"focus,omitempty"`
	Row   bool    `json:"row,omitempty"`
	Ratio float32 `json:"ratio,omitempty"`
	A     *Layout `json:"a,omitempty"`
	B     *Layout `json:"b,omitempty"`
}

// Terms 是一个仓库的终端标签：名字、顺序和工作目录（不记内容）。
type Terms struct {
	Tabs   []TermTab `json:"tabs"`
	Active int       `json:"active,omitempty"`
}

// TermTab 是一个终端标签：用户起的名字（空为"终端 n"）和关窗口时 shell 在的目录（空为仓库根）。
// Sids 是 shell 跑在终端后台进程（termd）里时，标签里各格的会话，从左到右、从上到下；再打开时接回去。
// Split 是分屏的样子和每格自己的目录、会话、上次的输出；有它就按它还原，Sids 照写给老版本用。
// InEditor、Num 是开在编辑器区的标签：排在底栏的后面，会话里 Kind 为 TabTerm 的标签按 Num 对上它。
type TermTab struct {
	Name     string     `json:"name,omitempty"`
	Dir      string     `json:"dir,omitempty"`
	Sids     []string   `json:"sids,omitempty"`
	Split    *TermSplit `json:"split,omitempty"`
	InEditor bool       `json:"inEditor,omitempty"`
	Num      int        `json:"num,omitempty"`
}

// TermSplit 是终端标签里的分屏树：叶子是一格，记它 shell 的目录（空为仓库根）、termd 里的会话（只记没退出的）
// 和上次的输出存在 termhist 里的文件名（Hist，只有不在后台的格）；否则是左右（Row）或上下分的两半，A 占 Ratio。
type TermSplit struct {
	Row   bool       `json:"row,omitempty"`
	Ratio float32    `json:"ratio,omitempty"`
	A     *TermSplit `json:"a,omitempty"`
	B     *TermSplit `json:"b,omitempty"`
	Dir   string     `json:"dir,omitempty"`
	Sid   string     `json:"sid,omitempty"`
	Hist  string     `json:"hist,omitempty"`
	// 这一格用的终端配置（Settings.TermProfiles 的名字），空为默认
	Profile string `json:"profile,omitempty"`
}

// MaxTermPanes 是一个终端标签最多几格（和应用里分屏的上限一样）。
const MaxTermPanes = 8

// Leaves 是树里的格，从左到右、从上到下。
func (s *TermSplit) Leaves() []*TermSplit {
	if s == nil {
		return nil
	}
	if s.A == nil {
		return []*TermSplit{s}
	}
	return append(s.A.Leaves(), s.B.Leaves()...)
}

// clampSplit 是改过的 s：两半缺一半的、格太多的整棵不要（退回 Sids），比例不对的换成一半，目录不是绝对路径的、
// Hist 不是一个普通文件名的清掉。
func clampSplit(s *TermSplit) *TermSplit {
	var ok func(s *TermSplit, depth int) bool
	ok = func(s *TermSplit, depth int) bool {
		if s.A == nil && s.B == nil {
			return true
		}
		return s.A != nil && s.B != nil && depth < MaxTermPanes && ok(s.A, depth+1) && ok(s.B, depth+1)
	}
	if s == nil || !ok(s, 0) || len(s.Leaves()) > MaxTermPanes {
		return nil
	}
	var fix func(s *TermSplit)
	fix = func(s *TermSplit) {
		if s.A == nil {
			s.Row, s.Ratio = false, 0
			if s.Dir != "" && !filepath.IsAbs(s.Dir) {
				s.Dir = ""
			}
			if s.Hist != "" && (s.Hist != filepath.Base(s.Hist) || s.Hist[0] == '.' || filepath.Ext(s.Hist) != ".vt") {
				s.Hist = ""
			}
			if len(s.Profile) > 100 {
				s.Profile = ""
			}
			return
		}
		s.Dir, s.Sid, s.Hist, s.Profile = "", "", "", ""
		if !(s.Ratio > 0 && s.Ratio < 1) {
			s.Ratio = 0.5
		}
		fix(s.A)
		fix(s.B)
	}
	fix(s)
	return s
}

// MaxTermTabs 是一个仓库最多记的终端标签数。
const MaxTermTabs = 20

// Tab 是一个标签：磁盘路径、固定了没有、光标（行、列从 0 起，列按字节）、滚到最上面的那一行。
// 历史版本（Kind 为 TabVersion）和 Diff（TabDiff）标签也记：Repo 是仓库根，Change 是哪项改动，
// Diff 不记光标和滚动。它们的 Path 也写仓库根：老版本读到不是绝对路径的标签会删掉它，后面的下标（Active、
// Layout）全错位；写成仓库根，老版本 os.Stat 看到是目录就跳过，下标不动。
type Tab struct {
	Path    string     `json:"path"`
	Kind    string     `json:"kind,omitempty"`
	Repo    string     `json:"repo,omitempty"`
	Change  *TabChange `json:"change,omitempty"`
	Pinned  bool       `json:"pinned,omitempty"`
	Preview bool       `json:"preview,omitempty"` // Markdown、SVG显示的是预览
	Line    int        `json:"line,omitempty"`
	Col     int        `json:"col,omitempty"`
	Top     int        `json:"top,omitempty"`
	Enc     string     `json:"enc,omitempty"` // 文件、历史版本手动选的编码（textenc.Encoding，"" 为自动认），重开按它解
	// 状态栏手动选的语言（docs.Doc.Lang）和缩进（docs.Doc.Indent），只文件标签记
	Lang   string `json:"lang,omitempty"`
	Indent string `json:"indent,omitempty"`
	// 开在编辑器区的终端标签（Kind 为 TabTerm）是仓库 Repo 的 Terms 里 Num 为 TermNum 的那个；Path 也写仓库根
	TermNum int `json:"termNum,omitempty"`
	// 文件、历史版本按十六进制看（docs.Doc.Hex）
	Hex bool `json:"hex,omitempty"`
	// 同一个文件在另一组里再开的第几份（docs.Doc.Copy，镜像）；重开时同一个路径第二次出现就挂成前一份的镜像
	Copy int `json:"copy,omitempty"`
}

// 会话里 Tab.Kind 的写法；空是文件标签。
const (
	TabVersion = "version"
	TabDiff    = "diff"
	TabTerm    = "term"
)

// TabChange 是历史版本和 Diff 标签的那项改动（git.Change 里重开要用的几样）。Kind 存名字（staged、unstaged、
// untracked、commit、conflict），不存枚举的数；Code 是一个字母（M A D R C T U ?，两边的冲突是 S）；
// Commit / Parent 都是完整的 SHA（不存分支名，分支挪了重开的还是上次看到的那份），Range 是比较两个提交里的。
type TabChange struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Orig   string `json:"orig,omitempty"`
	Code   string `json:"code,omitempty"`
	Sub    string `json:"sub,omitempty"`
	Commit string `json:"commit,omitempty"`
	Parent string `json:"parent,omitempty"`
	Range  bool   `json:"range,omitempty"`
}

// MaxRecentWs 是最多记几个最近的工作区。
const MaxRecentWs = 10

// MaxTabs 是一个工作区最多记的标签数。
const MaxTabs = 50

// 读 state.json 时几张表截到的长度。写的地方在 app 里，有各自的上限（app.maxRecent、app.MaxCommitMsgs、
// app.MaxSearches），这里取一样的数（app 的测试核对写的上限不超过这里），读的时候只截掉手改或坏掉的文件里多出来的。
const (
	MaxRecent     = 50 // 最近打开的文件（recent）
	MaxCommitMsgs = 30 // 提交信息历史（commitMsgs）
	MaxSearches   = 20 // 最近搜索（searchHistory）
	// MaxWindows 是退出时开着的窗口最多记几个（windows）。写的地方不截，这里给得很宽，只防坏文件。
	MaxWindows = 100
)

// Default 是第一次打开时的样子：三个区域都开着，侧栏是文件树。
func Default() State {
	return State{Version: Version, Shared: &Shared{}, Sidebar: true, RightBar: true, BottomBar: true, SidebarMode: ModeFiles}
}

// TaskRun 是一条跑过的任务：在哪个仓库（根目录）跑的哪条命令。
type TaskRun struct {
	Repo string `json:"repo"`
	Cmd  string `json:"cmd"`
}

// MaxTaskHistory 是最多记几条跑过的任务。
const MaxTaskHistory = 20

// SearchEntry 是一条最近搜索：搜的字和当时的开关、包含 / 排除。
type SearchEntry struct {
	Text    string `json:"text"`
	Case    bool   `json:"case,omitempty"`   // 区分大小写
	Word    bool   `json:"word,omitempty"`   // 全字匹配
	Regexp  bool   `json:"regexp,omitempty"` // 正则表达式
	Include string `json:"include,omitempty"`
	Exclude string `json:"exclude,omitempty"`
	Ignored bool   `json:"ignored,omitempty"` // 也搜被忽略的文件
	Big     bool   `json:"big,omitempty"`     // 也搜 2 MB 以上的大文件
}

// legacy 是原型时期 state.json 里新版不再用的字段。
type legacy struct {
	Version int             `json:"version"`
	Panels  json.RawMessage `json:"panels"`
}

// LoadState 读 dir 里的 state.json（上一版只记仓库的叫 repos.json），没有、读不了或读不懂时
// 返回 Default 和读的错误（文件不存在不算错；读不了、读不懂的 state.json 先挪开，见 setAside）。旧版的面板开关按下面的规则迁移：
//
//   - {"files": …, "changes": …, "history": …, "terminal": …}：侧栏 = 文件或变更开着；
//     文件关着、变更开着时侧栏是 Git 模式；右栏 = 历史；底栏 = 终端。
//   - [变更, 历史, Diff, 终端]：侧栏开（那一版的仓库列表总是在）；右栏 = 历史；底栏 = 终端。
func LoadState(dir string) (State, error) {
	st := Default()
	if dir == "" {
		return st, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil && !os.IsNotExist(err) {
		// 有 state.json 却读不了（权限不对、I/O 错）：和读不懂的一样挪开再用默认值，
		// 不然下次存盘拿默认值把它盖掉，设置、会话都找不回来（M59）
		return st, setAside(dir, err)
	}
	if err != nil {
		if data, err = os.ReadFile(filepath.Join(dir, "repos.json")); err != nil {
			if os.IsNotExist(err) {
				err = nil
			}
			return st, err
		}
	}
	if err := objectStart(data); err != nil {
		return st, setAside(dir, err)
	}
	var old legacy
	if err := json.Unmarshal(data, &old); err != nil {
		return st, setAside(dir, err)
	}
	if old.Version >= firstPlain {
		if err := json.Unmarshal(data, &st); err != nil {
			return Default(), setAside(dir, err)
		}
		if old.Version < firstToggled {
			dropFoldedStash(&st)
		}
		legacyTreeColors(data, &st)
		legacyInlineBlame(data, &st)
		legacySoftWrap(data, &st)
		legacySearches(data, &st)
	} else {
		// 原型时期的文件：只认仓库列表、diff 设置和侧栏宽度，面板按规则迁移。
		var v1 struct {
			Added, Hidden     []string
			Unified, FullDiff bool
			SidebarW          float32 `json:"sidebarW"`
		}
		_ = json.Unmarshal(data, &v1)
		st.Added, st.Hidden, st.Unified, st.FullDiff, st.SidebarW = v1.Added, v1.Hidden, v1.Unified, v1.FullDiff, v1.SidebarW
		migratePanels(&st, old.Panels)
	}
	if old.Version < firstEnglish && st.Settings.Lang == "" {
		st.Settings.Lang = "zh" // 老版本默认中文：升级了也照旧是中文，新装的才默认英文
	}
	st.Version = Version
	st.clamp()
	return st, nil
}

// legacyTreeColors 认老版本的 treeStatusColors（存正面、默认关）：现在默认开、存反面 treeNoStatusColors。
// 写着 false 的当关掉（omitempty 平常写不出 false，手改的才有）；写着 true 的和没写的照新的默认开着。
func legacyTreeColors(data []byte, st *State) {
	var v struct {
		Settings struct {
			TreeStatusColors *bool `json:"treeStatusColors"`
		} `json:"settings"`
	}
	if json.Unmarshal(data, &v) == nil && v.Settings.TreeStatusColors != nil && !*v.Settings.TreeStatusColors {
		st.Settings.TreeNoStatusColors = true
	}
}

// legacyInlineBlame 认老版本的 inlineBlame（存正面、默认关）：现在默认开、存反面 noInlineBlame，和 legacyTreeColors 一样。
func legacyInlineBlame(data []byte, st *State) {
	var v struct {
		Settings struct {
			InlineBlame *bool `json:"inlineBlame"`
		} `json:"settings"`
	}
	if json.Unmarshal(data, &v) == nil && v.Settings.InlineBlame != nil && !*v.Settings.InlineBlame {
		st.Settings.NoInlineBlame = true
	}
}

// legacySoftWrap 认老版本的 softWrap（开关，默认关、所有文件一起）：开着的成了 wrap "all"，没开的照新的默认
// （只给 Markdown 和纯文本换行）。
func legacySoftWrap(data []byte, st *State) {
	var v struct {
		Settings struct {
			SoftWrap bool `json:"softWrap"`
		} `json:"settings"`
	}
	if json.Unmarshal(data, &v) == nil && v.Settings.SoftWrap && st.Settings.Wrap == "" {
		st.Settings.Wrap = "all"
	}
}

// legacySearches 认老版本的 "searches"（只记了字）：新的 searchHistory 空着时迁过来，开关都是关的。
func legacySearches(data []byte, st *State) {
	if len(st.SearchHistory) > 0 {
		return
	}
	var v struct {
		Searches []string `json:"searches"`
	}
	if json.Unmarshal(data, &v) != nil {
		return
	}
	for _, q := range v.Searches {
		if q != "" {
			st.SearchHistory = append(st.SearchHistory, SearchEntry{Text: q})
		}
	}
}

// dropFoldedStash 去掉第 3 版会话里收起的贮藏分组：那时 groups 记的是收起的组，4 起贮藏默认就收着、
// groups 里的 "stash" 意思是点开了。
func dropFoldedStash(st *State) {
	for _, s := range st.Sessions {
		if s == nil {
			continue
		}
		for root, gs := range s.Groups {
			if gs = slices.DeleteFunc(gs, func(g string) bool { return g == "stash" }); len(gs) > 0 {
				s.Groups[root] = gs
			} else {
				delete(s.Groups, root)
			}
		}
		if len(s.Groups) == 0 {
			s.Groups = nil
		}
	}
}

func migratePanels(st *State, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var m map[string]bool
	if json.Unmarshal(raw, &m) == nil {
		on := func(id string) bool {
			v, ok := m[id]
			return !ok || v // 表里没有的面板按默认（开着）算
		}
		files, changes := on("files"), on("changes")
		st.Sidebar = files || changes
		if !files && changes {
			st.SidebarMode = ModeGit
		}
		st.RightBar, st.BottomBar = on("history"), on("terminal")
		return
	}
	var arr [4]bool
	if json.Unmarshal(raw, &arr) == nil {
		st.Sidebar, st.RightBar, st.BottomBar = true, arr[1], arr[3]
	}
}

// clamp 把不合理的值换回默认：仓库根、工作区、文件这些该是绝对路径的，相对路径的丢掉；几张表去重、截到上限；
// 越界的下标、读不懂的设置换回默认。只清理读不懂的，合法的数据原样留着。
func (st *State) clamp() {
	rel := func(p string) bool { return !filepath.IsAbs(p) }
	st.Panels.Clamp()
	st.Settings.Clamp()
	seen := map[string]bool{}
	st.RecentWs = slices.DeleteFunc(st.RecentWs, func(p string) bool {
		drop := !filepath.IsAbs(p) || seen[p]
		seen[p] = true
		return drop
	})
	if len(st.RecentWs) > MaxRecentWs {
		st.RecentWs = st.RecentWs[:MaxRecentWs]
	}
	clear(seen)
	st.TaskHistory = slices.DeleteFunc(st.TaskHistory, func(r TaskRun) bool {
		k := r.Repo + "\x00" + r.Cmd
		drop := !filepath.IsAbs(r.Repo) || r.Cmd == "" || strings.ContainsAny(r.Cmd, "\n\r") || seen[k]
		seen[k] = true
		return drop
	})
	if len(st.TaskHistory) > MaxTaskHistory {
		st.TaskHistory = st.TaskHistory[:MaxTaskHistory]
	}
	clear(seen)
	st.Recent = slices.DeleteFunc(st.Recent, func(p string) bool {
		drop := !filepath.IsAbs(p) || seen[p]
		seen[p] = true
		return drop
	})
	st.Recent = st.Recent[:min(len(st.Recent), MaxRecent)]
	st.CommitMsgs = slices.DeleteFunc(st.CommitMsgs, func(m string) bool { return strings.TrimSpace(m) == "" })
	st.CommitMsgs = st.CommitMsgs[:min(len(st.CommitMsgs), MaxCommitMsgs)]
	st.SearchHistory = slices.DeleteFunc(st.SearchHistory, func(e SearchEntry) bool { return e.Text == "" })
	st.SearchHistory = st.SearchHistory[:min(len(st.SearchHistory), MaxSearches)]
	st.Windows = slices.DeleteFunc(st.Windows, func(p string) bool { return p != "" && !filepath.IsAbs(p) }) // "" 是空工作区的窗口
	st.Windows = st.Windows[:min(len(st.Windows), MaxWindows)]
	st.Added, st.Hidden = slices.DeleteFunc(st.Added, rel), slices.DeleteFunc(st.Hidden, rel)
	for k, s := range st.Sessions {
		if s == nil || k == "" {
			delete(st.Sessions, k)
			continue
		}
		s.clamp()
	}
}

func (s *Session) clamp() {
	rel := func(p string) bool { return !filepath.IsAbs(p) }
	s.clampTabs()
	if s.Panels != nil {
		s.Panels.Clamp()
	}
	s.Added, s.Hidden = slices.DeleteFunc(s.Added, rel), slices.DeleteFunc(s.Hidden, rel)
	s.Open, s.WtOpen = slices.DeleteFunc(s.Open, rel), slices.DeleteFunc(s.WtOpen, rel)
	if rel(s.Repo) {
		s.Repo = ""
	}
	for root, dirs := range s.Dirs {
		// 目录是仓库内的相对路径，绝对路径的不认
		if dirs = slices.DeleteFunc(dirs, func(d string) bool { return d == "" || filepath.IsAbs(d) }); rel(root) || len(dirs) == 0 {
			delete(s.Dirs, root)
		} else {
			s.Dirs[root] = dirs
		}
	}
	for root, fold := range s.Git {
		if rel(root) || fold != "open" && fold != "closed" {
			delete(s.Git, root)
		}
	}
	for root := range s.Groups {
		if rel(root) {
			delete(s.Groups, root)
		}
	}
	for root, ts := range s.Terms {
		if ts == nil || !filepath.IsAbs(root) {
			delete(s.Terms, root)
			continue
		}
		ts.Tabs = slices.DeleteFunc(ts.Tabs, func(t TermTab) bool { return t.Dir != "" && !filepath.IsAbs(t.Dir) })
		if len(ts.Tabs) > MaxTermTabs {
			ts.Tabs = ts.Tabs[:MaxTermTabs]
		}
		for i := range ts.Tabs {
			ts.Tabs[i].Split = clampSplit(ts.Tabs[i].Split)
		}
		if ts.Active < 0 || ts.Active >= len(ts.Tabs) {
			ts.Active = 0
		}
	}
}

// clampTabs 去掉路径、位置不对的标签和超过 MaxTabs 的，选中的和拆分里记的下标跟着改。
func (s *Session) clampTabs() {
	remap := make([]int, len(s.Tabs))
	kept := s.Tabs[:0]
	for i, t := range s.Tabs {
		if !filepath.IsAbs(t.Path) || t.Line < 0 || t.Col < 0 || t.Top < 0 || t.TermNum < 0 || len(kept) >= MaxTabs {
			remap[i] = -1
			continue
		}
		remap[i] = len(kept)
		kept = append(kept, t)
	}
	s.Tabs = kept
	if s.Active >= 0 && s.Active < len(remap) {
		s.Active = remap[s.Active]
	} else {
		s.Active = -1
	}
	if s.Layout != nil {
		s.Layout = clampLayout(s.Layout, remap, 0)
		if s.Layout != nil && s.Layout.A == nil && s.Layout.B == nil {
			s.Layout = nil
		}
	}
}

// maxLayoutDepth 是编辑器拆分最多几层：state.json 坏了、嵌得很深时不一直往下走。
const maxLayoutDepth = 32

// clampLayout 整理一棵拆分：remap 是原来的标签下标到现在的（-1 是去掉了），空了的格子去掉，没有剩下的返回 nil。
func clampLayout(l *Layout, remap []int, depth int) *Layout {
	if l == nil || depth > maxLayoutDepth {
		return nil
	}
	if l.A != nil || l.B != nil {
		a := clampLayout(l.A, remap, depth+1)
		b := clampLayout(l.B, remap, depth+1)
		if a == nil {
			return b
		}
		if b == nil {
			return a
		}
		if !(l.Ratio > 0 && l.Ratio < 1) {
			l.Ratio = 0.5
		}
		l.Tabs, l.Sel, l.Focus = nil, 0, false
		l.A, l.B = a, b
		return l
	}
	var tabs []int
	sel := -1
	for k, oldIdx := range l.Tabs {
		if oldIdx < 0 || oldIdx >= len(remap) || remap[oldIdx] < 0 {
			continue
		}
		if k == l.Sel {
			sel = len(tabs)
		}
		tabs = append(tabs, remap[oldIdx])
	}
	if len(tabs) == 0 {
		return nil
	}
	if sel < 0 {
		sel = 0
	}
	l.Tabs, l.Sel, l.Ratio, l.Row = tabs, sel, 0, false
	return l
}

// Clamp 把不合理的布局值换回默认。
func (st *Panels) Clamp() {
	switch st.SidebarMode {
	case ModeFiles, ModeSearch, ModeGit, ModeOutline:
	default:
		st.SidebarMode = ModeFiles
	}
	if badFloat(float64(st.SidebarW)) || st.SidebarW < SidebarMinW || st.SidebarW > SidebarMaxW {
		st.SidebarW = 0
	}
	if badFloat(float64(st.RightW)) || st.RightW < RightMinW || st.RightW > RightMaxW {
		st.RightW = 0
	}
	if badFloat(float64(st.BottomH)) || st.BottomH < BottomMinH || st.BottomH > BottomMaxH {
		st.BottomH = 0
	}
	if badFloat(float64(st.TermW)) || st.TermW < TermMinW || st.TermW > TermMaxW {
		st.TermW = 0
	}
}

// SaveState 把 st 写进 dir/state.json（缩进的 JSON，末尾换行）。编码失败时返回错误，不覆盖已有文件。
func SaveState(dir string, st State) error {
	if dir == "" {
		return nil
	}
	data, err := encode(st)
	if err != nil {
		return err
	}
	return write(dir, data)
}

// encode 是 st 存盘的样子；编码出错时绝不忽略错误返回空内容。
func encode(st State) ([]byte, error) {
	st.Version = Version
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// setAside 把读不懂的 state.json 改名留着（state.json.broken-时间），不让下次存盘拿默认值盖掉：
// 设置、各工作区的会话、最近列表都在里面，用户还能找回来。返回带着新名字的 err。
func setAside(dir string, err error) error {
	from := filepath.Join(dir, StateFile)
	if _, serr := os.Stat(from); serr != nil {
		return err // 读的是老的 repos.json：它不会被盖掉
	}
	to := from + ".broken-" + time.Now().Format("20060102-150405")
	if rerr := os.Rename(from, to); rerr != nil {
		return fmt.Errorf("%w (couldn't set it aside: %v)", err, rerr)
	}
	return fmt.Errorf("%w (set aside as %s)", err, filepath.Base(to))
}

// write 把 data 写成 dir/state.json：先写同目录的临时文件、落盘，再改名换上，
// 中途崩溃、断电、磁盘满留下的是旧的完整文件，不是截了一半的。
func write(dir string, data []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, StateFile+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, StateFile))
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
