// Package langclient 是编辑器的语言功能：补全、悬停、跳到定义、查找引用、重命名、代码操作、格式化、签名帮助、符号、
// 代码片段。有语言服务器（internal/lsp）的先问它，没开、没装、没就绪、出错、超时就走不用服务器的那条路（按名字找、
// 开着的文件里的词、外部格式化命令）。两条路在每个功能里都接在一起（补全把服务器的、片段、词合成一张表，跳到定义
// 等索引还是等回复用同一个登记），所以在一个包里，没有拆开。
//
// 它原来是 internal/app 的一个模块，现在是 app 下面的包：不认识 App、Window、Workspace，也不认识 ui，要的东西都经过
// Host（internal/app 的 langHost 实现）和 Env（进程的接缝、时限）。internal/app 从 App.LSP() 拿 Mod，ui 照旧调它的方法。
package langclient

import (
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// Host 是这个包从 internal/app 要的全部，按用途分组。
type Host interface {
	Space
	Process
	Notices
	Tabs
	Opener
	Saver
	Palette
	Places
	Problems() Problems
}

// Space 是工作区：状态存在哪、仓库、它们的文件列表、别的窗口。
type Space interface {
	LSPState() *State  // 现在这个工作区的（换了工作区就是新的那份）
	Scope() core.Scope // 挂在现在这个工作区上的后台活儿
	Repos() []*repo.Repo
	RepoFor(root string) *repo.Repo
	RepoOfPath(abs string) (*repo.Repo, string)
	Files(r *repo.Repo) *files.Tree // 文件列表（Loaded 之前 Paths 是空的）
	EnsureFiles(r *repo.Repo)       // 没读过的在后台读
}

// Process 是设置和几个窗口共用的东西。
type Process interface {
	Settings() *workspace.Settings
	SettingsChanged()
	StateDir() string // state.json 在这里；空则不保存
	Env() *Env
	Hub() *Hub // 所有窗口共用的 Manager；没有窗口注册表（测试、New 之后还没进 Windows）时为 nil，用自己的
}

// Notices 是说给用户的：提示、输出栏、访达。
type Notices interface {
	Say(s string)                  // 做成了、开始了；四种的分法见 app/feedback.go
	SayNot(s string)               // 什么都没做，也没出错
	SayFailed(s string)            // 试了没做成
	SayMore(s string)              // 接在刚弹的提示后面
	Offer(label string, fn func()) // 给刚弹的提示配一个按钮
	Copy(s string)
	Log(r *repo.Repo, title, text string, failed bool)
	ShowOutput()
	ShowPath(path string) error
}

// Tabs 是开着的标签。
type Tabs interface {
	AllDocs() []*docs.Doc
	LiveDocs() []*docs.Doc          // 连 Diff 手里改着、没开成标签的文件
	DocsOn(real string) []*docs.Doc // 其中磁盘上就是 real 的
	Unsaved(real string) bool       // 有哪个窗口开着磁盘上的 real、改了还没保存
	CurrentDoc() *docs.Doc
	Live(d *docs.Doc) bool
	HasTab(d *docs.Doc) bool
	IndentOf(d *docs.Doc) (size int, tabs bool)
}

// Opener 是开、关标签；OpenAt、JumpIn、ShowTab 之后键盘在编辑器里。
type Opener interface {
	OpenAt(r *repo.Repo, rel string, j docs.Jump)
	OpenPath(abs string) *docs.Doc
	JumpIn(d *docs.Doc, j docs.Jump)
	ShowTab(d *docs.Doc) *docs.Doc // 放一个自己那种标签；同一种的已经开着就换上标题用它，返回的是开着的那个
	RemoveDoc(d *docs.Doc)
}

// Saver 是写盘：存标签、写没开着的文件、说一次重构改了什么（输出栏、撤销、刷新仓库）。
type Saver interface {
	WriteDoc(d *docs.Doc, tidy bool) error
	ConfirmWrite(d *docs.Doc, write func())
	Recorded(abs, why string, write func() error) error // write 前后记本地历史
	Refactored(title string, done []Refactored) error   // 有没写成的弹错误并返回它
}

// Palette 是借命令面板问用户、列结果。
type Palette interface {
	ShowDefs(word string, from *docs.Doc, qual string, items []Item, note string) // items 为空时列按名字找的（DefinitionItems）
	AskRename(ask *RenameAsk, old, server string)
	AskAction(ask *ActionAsk, server string)
	AskingAction(ask *ActionAsk) bool
	ActionBusy(ask *ActionAsk, pick int, note string)
	ClosePalette()
	SymbolsChanged()
}

// Places 是把找到的几处（引用、实现）列进侧栏的搜索页。pl 是哪一次：又找了一次、用户回到自己的搜索以后，旧的那次说什么都不理。
type Places interface {
	FindingPlaces(pl *PlacesAsk)                            // 开始找：打开搜索页，写着正在找
	ShowPlaces(pl *PlacesAsk, ms []search.Match, more bool) // 列出来；more 是还有、没列全
	FindByName(pl *PlacesAsk)                               // 没有服务器：在工作区里整词搜 pl.Word
	PlacesStale(pl *PlacesAsk, why string)                  // 列不出来了，为什么
	MarkDecls(pl *PlacesAsk, lines []PlaceLine)             // 哪几行是定义
}

// Problems 是问题模块（internal/app/problems）里放服务器报的问题的那几个方法。
type Problems interface {
	LSPAnchor(b *text.Buffer, server, root, rel string, at text.Snapshot, ds []text.Diagnostic)
	LSPDrop(server, root string, all bool)
	LSPDropCoveredLint(d *docs.Doc)
	LSPReplace(server, abs, root, rel string, ps []problems.Problem) bool
	ReleaseBuf(buf *text.Buffer)
}

// ItemKind 是交给命令面板的一行是什么。
type ItemKind int

const (
	ItemSymbol     ItemKind = iota // 一处符号、定义：选了打开它
	ItemRename                     // 用输入的名字改名
	ItemCodeAction                 // 执行这个代码操作
)

// Item 是交给命令面板列的一行。
type Item struct {
	Kind   ItemKind
	Text   string
	Hits   []int  // 命中的字在 Text 里的字节下标
	Detail string // 右边的灰字
	Off    bool   // 灰着，选了不做什么

	// ItemSymbol：在哪（仓库里的 Repo、Path，仓库外的 Abs）
	Sym  outline.Kind
	Loc  string // 仓库/路径:行号
	Repo *repo.Repo
	Path string
	Abs  string
	Jump docs.Jump

	Run func() // 改名、代码操作：选了做什么，面板由它来关；nil 是不做

	Pick      int  // 代码操作在列表里的下标
	Group     int  // 代码操作的分组：0 快速修复、1 重构、2 源代码操作、3 其他
	Preferred bool // 服务器推荐的
}

// Mod 是编辑器的语言功能。零值不能用：从 App.LSP() 拿。
type Mod struct{ h Host }

// New 是经过 h 干活的语言功能。
func New(h Host) Mod { return Mod{h} }

// st 是现在这个工作区的状态。
func (lm Mod) st() *State { return lm.h.LSPState() }

// keep 是不作废的后台活儿：只回主线程，不随工作区取消（apply 总要跑的用它，过期由它自己认）。
func (lm Mod) keep() core.Scope { return core.Scope{Up: lm.h.Scope().Up} }

// Activity 是这个窗口的语言功能手上有什么。internal/app 的测试用它等到闲下来、核对清干净了没有。
type Activity struct {
	Docs       int            // 登记着几个缓冲区（交给了服务器的，和判断过不交的）
	Subscribed bool           // 收着 Manager 的事件
	Indexing   bool           // 符号索引还没建过，或者还不全
	Defining   bool           // 跳到定义等着索引建完
	Completing bool           // 问服务器的补全还没回来
	Signature  bool           // 签名帮助开着，或者在等
	Commands   map[string]int // 服务器名 → 还没回复的命令（代码操作的）
}

// Activity 见类型的说明。
func (lm Mod) Activity() Activity {
	st := lm.st()
	return Activity{Docs: len(st.docs), Subscribed: st.subbed, Indexing: st.syms.files == nil || lm.defPending(),
		Defining: st.defWait != nil, Completing: st.compl.seq.Waiting(), Signature: st.sig.active, Commands: st.edit.cmdBy}
}

// ServersOf 是 d 交给了哪些服务器，主服务器在前；没有就是空的（internal/app 的测试看登记用）。
func (lm Mod) ServersOf(d *docs.Doc) []*lsp.Server {
	reg := lm.st().docs[d.Buf]
	if reg == nil {
		return nil
	}
	return reg.servers()
}

// ApplyEdit 是服务器给了一份编辑 we（改名、代码操作的那种）、标题是 title：和它们走同一个口。internal/app 的测试用它摆场景。
func (lm Mod) ApplyEdit(title string, we lsp.WorkspaceEdit) {
	lm.applyWorkspaceEdit(we, editOpts{title: title})
}
