// Package docs 是主区标签里打开的东西（Doc，种类见 Kind）：磁盘上的文件（可编辑）、历史里的版本、一项变更的 diff、
// 终端输出的快照、交互式变基向导、替换预览、搜索结果、两个文件的比较、开在编辑器区的终端、设置的 JSON。
// 哪些只读、只在内存里、记不记进会话按种类的方法判断（InMemory 等）。这里只有数据和同步的读写；Read* 可以在后台
// goroutine 里调用（只用传进去的值），Apply* 和其他方法只在主线程上用。
package docs

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// MaxEditBytes 是能编辑的最大文件；更大的文本只读打开（Doc.Big），图片不打开。
const MaxEditBytes = 8 << 20

// MaxViewBytes 是编辑器肯打开的最大文本文件（只读）；更大的只给一句说明。
const MaxViewBytes = 64 << 20

// MaxDiffBaseBytes 是和 HEAD 对比（改动条）的最大文件：mygo 在主线程上算这份 diff，2 MB 改百分之一的行第一帧要 270 ms。
// 文件或 HEAD 里的那份更大的不设 DiffBase，标签上面淡淡写一句（NoBase）。
const MaxDiffBaseBytes = 2 << 20

// Kind 是标签的种类。
type Kind int

const (
	File            Kind = iota // 磁盘上的文件：仓库里的或仓库外的
	Version                     // 历史里某次提交的一个文件，只读
	Diff                        // 一项变更（已暂存 / 未暂存 / 未跟踪 / 某次提交里的）的 diff
	TermText                    // 一格终端的内容（屏幕和回滚）的快照（⇧⌘C），只读；不记进会话、最近打开和 ⇧⌘T
	Rebase                      // 交互式变基向导（Doc.Rebase）：只在内存里，不记进会话、最近打开和 ⇧⌘T
	ReplacePreview              // 搜索页替换之前看的 diff（app.PreviewReplace）：只读，只在内存里，不记进会话、最近打开和 ⇧⌘T
	SearchDoc                   // 搜索结果开成的纯文本（app.OpenSearchEditor，Doc.Hits）：只读，只在内存里，不记进会话、最近打开和 ⇧⌘T
	Compare                     // 比较两个文件（app/filecompare.go）：左边 Abs，右边 Right 或剪贴板（RightText）；只读，只在内存里，不记进会话、最近打开和 ⇧⌘T
	Term                        // 开在编辑器区的终端标签（app 的 Repo.EdTerms 里 Num 为 TermNum 的那个）：记进会话，不记最近打开和 ⇧⌘T
	SettingsDoc                 // 设置的 JSON（app.OpenSettingsDoc）：可编辑，⌘S 是套用设置、不写盘；只在内存里，不记进会话、最近打开和 ⇧⌘T
	MDPreview                   // 并排的 Markdown 预览（app.OpenSidePreview）：跟着 MDSource 那个标签的源码画，只在内存里，不记进会话、最近打开和 ⇧⌘T
	RefactorPreview             // 语言服务器的改名 / 代码操作要改几个文件时先看的预览（app/langclient/lspedit.go）：一个窗口一个，按 Apply 才写；只在内存里，不记进会话、最近打开和 ⇧⌘T

	numKinds // 只给测试数：新加的 Kind 放在它前面，再在下面三个方法里各归一类（TestKindClasses）
)

// 按种类判断的规矩收在这几个方法里，别在各处再列一遍 d.Kind == … || d.Kind == …。

// InMemory 是只在内存里的标签：关了就没了，不记进会话、最近打开和 ⇧⌘T。
func (k Kind) InMemory() bool {
	switch k {
	case TermText, Rebase, ReplacePreview, SearchDoc, Compare, SettingsDoc, MDPreview, RefactorPreview:
		return true
	}
	return false
}

// Reopenable 是关了能用 ⇧⌘T 再开的：文件、历史版本、Diff。编辑器区的终端记进会话，但关了就结束了。
func (k Kind) Reopenable() bool { return k == File || k == Version || k == Diff }

// Titled 是没有自己那一个文件路径的标签：状态栏和提示里写标题（Where）。替换预览是某个文件的 diff，写路径。
func (k Kind) Titled() bool {
	switch k {
	case TermText, Rebase, SearchDoc, Compare, Term, SettingsDoc, MDPreview, RefactorPreview:
		return true
	}
	return false
}

// Doc 是一个标签：打开的那份文档（*Document，同一个文件的几份镜像共用一个）加上这个标签自己的光标、滚动、
// 折叠、查找、预览和各种标签类型的内容。
type Doc struct {
	*Document
	Kind   Kind
	Pinned bool // 固定的标签；没固定的"预览"标签会被下一个单击打开的顶掉
	// Copy 是同一个文件开的第几份（view.openInOtherGroup）：0 是正本，1、2… 是镜像。镜像和正本共用缓冲区、
	// 对比基准和从磁盘读来的状态（共用一个 Document），光标、滚动、折叠、查找、预览、图片缩放各自的；Key 带着它，所以各算各的标签
	Copy int

	model editModel // 光标、选择、只读、诊断、编辑器选项（model.go；门面在 editing.go）
	// ImgDiff 是 Diff 标签两边都是图片（或一边没有）时的两张：旧、新
	ImgDiff *[2]ImgSide
	// Rebase 是交互式变基向导的计划（Kind == Rebase）
	Rebase *RebasePlan
	// HunkLine 是从编辑器的改动卡“在 Diff 中打开”进来时要滚到的那块：新文件第 HunkLine-1 行所在（或它后面）的那块，0 是不指定
	HunkLine int
	// Snapshot 是本地历史的标签：Compare 的左边、File 的 Abs 是那一条的内容文件（Compare 的右边是工作区的文件），
	// 值是条目的 T（unix 毫秒）；0 为不是。File 的只读，不记进会话、最近打开和 ⇧⌘T
	Snapshot int64

	Gen core.Latest // 每次（重）读一次，旧的结果作废
	// Wrap 是 ⌥Z 给这个标签自己定的软换行：0 跟设置（app.WrapOf）、1 换行、-1 不换；各个镜像各管各的，不记进会话
	Wrap   int8
	cursor cursorInfo // CursorInfo 上次算的

	Pending *Jump // 还没读完时要跳去的地方，读完再跳
	Top     int   // 恢复标签时要滚到最上面的行：界面第一帧就滚，编辑器排过一次版后再滚一次并清零

	// Markdown 预览（⇧⌘V）
	Preview bool
	Anchor  string // 预览里点了 #标题 的链接，下一帧滚到那个标题
	// AnchorLine 是要滚到的源码行加一（0 是没有，带小数：那一行滚上去了几分之几）：预览里点大纲、⇧⌘V 带过来的位置、并排预览跟着编辑器
	AnchorLine float64
	// pvView 是界面画着的预览（preview.go）；fromSource 是 AnchorLine 那一处是从源码带过来的，anchorStep 是滚到标题时 ‹ › 记一步
	pvView     PreviewView
	fromSource bool
	anchorStep bool

	dol [2]diffOutline // Diff 两边的大纲（0 旧 1 新，derived.go）
	// StickyCur 是粘性滚动上一帧看到的光标：变了、光标那一行落在吸着的行底下，就往上滚到露出来；-1 是下一帧再看一遍
	StickyCur int

	// Diff 标签
	Change    git.Change
	DiffModel *DiffModel
	Raw       [2][]byte // 比较的两边原样的内容（旧、新）：模型的缓冲区把 CRLF 换成了 \n，块级操作的补丁要用原样的
	ToHunk    bool      // 全文 diff 刚读出来、或刚切了局部 / 全文：界面下一帧把光标所在（还没动过就是第一处）那块改动滚进视图，并清掉
	// EditDoc 是 Diff 新的一边在磁盘上的文件（app/diffedit.go），开着标签的就是那个标签，没开着只有 Diff 拿着：新一边就是它的缓冲区，
	// 改动、保存、撤销都是它的；nil 为只看。不记进会话
	EditDoc *Doc

	// edView 是界面上一帧画这个标签用的单栏编辑器（ui 交来，SetEditorView）：看得见哪几行、滚到哪、编辑器命令问它（edit.go）
	edView EditorView

	// TermNum 是编辑器区的终端标签（Kind == Term）在仓库里的号（app.TermTab.Num）：docs 不认 app 的类型，app.TermTabOf 拿它找回来
	TermNum int
	// Lines 是生成的文字（终端输出的快照、设置的 JSON、搜索编辑器）有几行
	Lines int

	// 几种只在内存里的标签各自的内容（payload.go）；别的种类的标签是零值
	Replace  ReplaceInfo  // Kind == ReplacePreview
	Search   SearchInfo   // Kind == SearchDoc
	Compare  CompareInfo  // Kind == Compare
	Side     SidePreview  // Kind == MDPreview
	TermText TermTextInfo // Kind == TermText

	ext map[any]extSlot // 别的模块的挂件（ext.go）
}

// Document 是打开的一份文档：路径、缓冲区、对比基准、从磁盘读来和保存时改的状态（时间、大小、编码、冲突、换行、
// 语言、缩进）、从文字算出来的东西（预览的文字、冲突块、大纲）。同一个文件开的几份（镜像，view.openInOtherGroup）
// 共用一个：读盘、保存、外部改动、换编码 / 语言 / 缩进 / 换行落在它上面，几份自然一起变；别的标签各有各的。
type Document struct {
	Root   string // 所属仓库的根；仓库外的文件为空
	Rel    string // 仓库内路径；仓库外的文件为空
	Abs    string // 磁盘路径；历史版本为空
	Commit string // 历史版本、提交里的 diff：提交哈希
	Title  string
	Buf    *text.Buffer
	resets int          // Buf 重读时 Reset 进来过多少字节的文字（setText：超过 resetMax 换新的缓冲区）
	Base   *text.Buffer // HEAD（历史版本：父提交）里的版本，编辑器槽里标出改动
	Image  *Image       // 图片：原样的字节和图头里的大小，界面画的时候解码
	// Hex 是按十六进制看：缓冲区里是 HexDump 的 dump（只读），HexTotal 是文件一共多少字节（dump 只有前 HexMax）
	Hex      bool
	HexTotal int64
	Info     string // 不能显示时的说明（二进制、过大、读失败）
	Loading  bool
	// SlowLoad 是这次读已经超过 app 的 loadingDelay（约 150 ms）还没读完：这时才画"读取中…"，在那之前只露编辑区的底
	SlowLoad bool
	// BasePending 是文字已经放上了、HEAD（历史版本：父提交）里的那份还在后台读（ApplyBase 时清掉）：
	// 重读时槽里先留着原来的基准
	BasePending bool
	// Gone 是要看的提交已经不在仓库里了（被变基后清理掉了、贮藏丢掉后 gc）：Info 写着 CommitGoneNote，下次会话不记。
	// 文件标签是上次没读到（Info 写着为什么）：磁盘上又有了就重读（app.syncFile）
	Gone bool
	// Submodule 是 Diff 标签里的那一项是子模块：Info 写着两个提交（git.DiffContent.Submodule），下面有打开它的按钮
	Submodule bool
	// 磁盘上的文件在别处被改了，而这里也改了没存：标签上面显示一条，让用户选
	Conflict bool
	// Locked 是硬性只读：语言服务器的跳转定义打开的仓库外文件（Go 模块缓存、标准库、node_modules 外的类型声明……），
	// 不能编辑也不能保存；不记进会话（下次打开就是普通的文件标签）
	Locked bool
	Mtime  time.Time
	Size   int64
	Mode   os.FileMode
	Enc    textenc.Encoding // 文件的编码（自动认的或 ForcedEnc 解出来的）；保存按它写回，Writable 的才能编辑
	// ForcedEnc 是"用别的编码重新打开"选的编码（文件、历史版本），"" 为自动认；会话里记着（Tab.Enc），重读都按它
	ForcedEnc textenc.Encoding
	// Lossy 是按这个编码编回去和原来的字节不一样（GB18030、Shift_JIS 里单独的 0x80 之类），Broken 是选的编码有解不出来的字节：都只读
	Lossy, Broken bool
	// Lang 是状态栏手动选的语言（text.Language 的 Name，PlainLang 是纯文本），"" 为按文件名认；文件标签的记进会话（Tab.Lang）
	Lang string
	// Indent 是状态栏手动选的这个文件的缩进（IndentAuto 跟文件里用的、"tab"、"2"、"4"、"8"），"" 为跟设置；文件标签的记进会话（Tab.Indent）
	Indent string
	// 文字改没改（Modified 每帧都问）：缓冲区、内容版本、存盘次数都没变就用上次的结果。
	// mygo 的 Buffer.Modified 在改过之后每次都把当前文本和存盘文本各拼成整串比较，大文件每帧几 MB 分配。
	// MarkSaved、SetLineEnding 不动内容版本，所以自己数存盘和换换行的次数（saves，全局的：镜像标签共用一个缓冲区）；Reset、换缓冲区分别动版本和指针。
	modBuf    *text.Buffer
	modVer    uint64
	modSaves  uint64
	modVal    bool
	modChecks int // 真去问了几次 Buffer.Modified（ModifiedChecks）
	// Big 是超过 MaxEditBytes 的文本（文件、历史版本）：只读，不和 HEAD 对比，没有大纲、冲突检查和 blame，
	// 重读最多每 2 s 一次（app.syncFile）
	Big bool
	// BaseSum 是 Base 那份原始字节的摘要：syncFile 在后台拿新读的 HEAD 版本和它比，一样就不回主线程
	BaseSum Sum
	// NoBase 是 HEAD 里有这个文件、可它或文件超过 MaxDiffBaseBytes，没设对比基准（BaseSum 照记）
	NoBase bool
	// ReloadAt 是上次开始（重）读的时候，ReloadQueued 是大文件已经排了一次到点的重读（app.syncFile 节流用）
	ReloadAt     time.Time
	ReloadQueued bool
	derived      Derived // 从文字算出来的缓存（derived.go）

	// 编辑模型里属于文档的那部分（model.go）：只读、撤销步骤的说明、编辑器槽里对比的基准
	readOnly bool
	label    string
	diffBase *text.Buffer
}

// Jump 是要跳去的地方：行、列（字节）从 0 起；Len > 0 时选中这么多字节（搜索结果）。
type Jump struct {
	Line, Col, Len int
	Conflict       bool // 去第一处冲突标记（没有就是开头），不看 Line：还没读完时不知道它在第几行
}

// JumpTo 把光标放到 j，那一行不在眼前就滚到中间；内容还没读完就记下，读完再跳。
func (d *Doc) JumpTo(j Jump) {
	if d.Buf == nil {
		d.Pending = &j
		return
	}
	d.Pending = nil
	if j.Conflict {
		if blocks := d.ConflictBlocks(); len(blocks) > 0 {
			j.Line = blocks[0].Start
		}
	}
	p := text.Pos{Line: j.Line, Col: j.Col}
	d.GoTo(p)
	if j.Len > 0 {
		start := d.Buf.Offset(p)
		d.Select(start, min(start+j.Len, d.Buf.Len()))
	}
}

// Cursor 是文件 / 历史版本标签的光标位置；没有编辑器（Diff、图片、还在读）时 ok 为 false。
func (d *Doc) Cursor() (p text.Pos, ok bool) {
	if d.Buf == nil || d.Kind == Diff {
		return p, false
	}
	return d.CaretPos(), true
}

// Key 认出"同一个标签"：同一个文件、同一个版本、同一项变更。
type Key struct {
	Kind       Kind
	Root, Path string
	Commit     string
	Parent     string // InCommit 的 diff 和哪个版本比：比较两个提交的文件和提交自己的同一个文件是两个标签
	Change     git.Kind
	Code       byte   // 冲突的 diff：'S' 是两边（:2 ↔ :3），和 HEAD ↔ 工作区那个分开
	Work       string // 新的一边是哪个工作树磁盘上的文件（git.Change.Work）：和提交里的那份是两个标签
	Copy       int    // 同一个文件的第几份（Doc.Copy）：打开文件找的是 0（正本）
}

// Key 是这个标签的 Key。
func (d *Doc) Key() Key {
	k := Key{Kind: d.Kind, Root: d.Root, Path: d.Rel, Commit: d.Commit, Copy: d.Copy}
	switch d.Kind {
	case File, MDPreview: // 并排预览：一个文件一个
		if d.Root == "" {
			k.Path = d.Abs
		}
	case TermText:
		k.Path = fmt.Sprintf("pane:%d", d.TermText.Pane)
	case Term:
		k.Path = fmt.Sprintf("term:%d", d.TermNum)
	case Rebase: // 一个仓库一个向导
		k.Path = ""
	case RefactorPreview: // 一个窗口一个
		k.Root, k.Path = "", ""
	case SearchDoc: // 同一个查询一个标签
		k.Path = d.Title
	case Compare: // 同样两边一个标签；和剪贴板比的，左边一样就是同一个
		k.Path = d.Abs + "\x00" + d.Compare.Right
	case Diff:
		k.Change, k.Path, k.Commit = d.Change.Kind, d.Change.Path, d.Change.Commit
		switch d.Change.Kind {
		case git.Conflict:
			k.Code = d.Change.Code
		case git.InCommit:
			k.Parent, k.Work = d.Change.Parent, d.Change.Work
		}
	}
	return k
}

// NewFile 是仓库里一个文件的标签（还没读）。
func NewFile(root, rel string) *Doc {
	return &Doc{Kind: File, Document: &Document{Root: root, Rel: rel, Abs: filepath.Join(root, filepath.FromSlash(rel)), Title: path.Base(rel)}}
}

// NewPath 是仓库外一个文件的标签。
func NewPath(abs string) *Doc {
	return &Doc{Kind: File, Document: &Document{Abs: abs, Title: filepath.Base(abs)}}
}

// NewVersion 是历史里某次提交的一个文件的标签，后面淡写哪次提交（Note）。
func NewVersion(root string, ch git.Change) *Doc {
	return &Doc{Kind: Version, Change: ch, Document: &Document{Root: root, Rel: ch.Path, Commit: ch.Commit, Title: path.Base(ch.Path)}}
}

// NewDiff 是一项变更的 diff 标签，后面淡写是哪种（未暂存、已暂存、哪次提交，Note）。
func NewDiff(root string, ch git.Change) *Doc {
	d := &Doc{Kind: Diff, Change: ch, Document: &Document{Root: root, Rel: ch.Path, Commit: ch.Commit, Title: path.Base(ch.Path)}}
	if ch.Kind != git.InCommit {
		d.Abs = filepath.Join(root, filepath.FromSlash(ch.Path))
	}
	return d
}

// NewCompare 是比较两个文件的标签：left、right 是磁盘路径，right 为 "" 时右边是剪贴板的文字 clip。
// Root、Rel（左边所在的仓库）由调用方填。
func NewCompare(left, right string, clip []byte) *Doc {
	d := &Doc{Kind: Compare, Document: &Document{}, Compare: CompareInfo{Text: clip}}
	d.SetCompared(left, right)
	return d
}

// SetCompared 定下比较标签两边的路径和标题（新开的，应用里改了名的）：标题如 a.go ↔ b.go，两边同名时带上一级目录。
func (d *Doc) SetCompared(left, right string) {
	l, r := filepath.Base(left), filepath.Base(right)
	switch {
	case right == "":
		r = i18n.T("剪贴板")
	case l == r:
		l = filepath.Base(filepath.Dir(left)) + "/" + l
		r = filepath.Base(filepath.Dir(right)) + "/" + r
	}
	d.Abs, d.Compare.Right, d.Title = left, right, l+" ↔ "+r
}

// IsDiffView 是这个标签显示的是 diff（Diff、替换预览、比较）：J / K、上 / 下一处改动、没有大纲。
func (d *Doc) IsDiffView() bool {
	return d.Kind == Diff || d.Kind == ReplacePreview || d.Kind == Compare || d.Kind == RefactorPreview
}

// UsingGed 是界面已经给这个 Diff 建过 ged（画过一帧）：跳到某一行、查找这些只有画着才有的事走 ged。
func (d *Doc) UsingGed() bool {
	return d.DiffModel != nil && d.DiffModel.View != nil
}

// NewTerm 是仓库 root 里号为 num 的终端标签开在编辑器区的样子，title 是标签名（app.TermMod.EdTitle）。
func NewTerm(root string, num int, title string) *Doc {
	return &Doc{Kind: Term, TermNum: num, Pinned: true, Document: &Document{Root: root, Title: title}}
}

// NewTermText 是一格终端（pane 是 TermPane.ID）的输出标签，标题如 终端 · 仓库 · 终端 1；内容由 SetTermText 放。
func NewTermText(root string, pane int, title string) *Doc {
	return &Doc{Kind: TermText, Document: &Document{Root: root, Title: title}, TermText: TermTextInfo{Pane: pane}}
}

// FromPane 是 d 为取自第 pane 格终端的输出标签。
func (d *Doc) FromPane(pane int) bool { return d.Kind == TermText && d.TermText.Pane == pane }

// NewReplacePreview 是仓库 root 里 rel 的替换预览标签（两边由 SetReplacePreview 放进来）。
func NewReplacePreview(root, rel string) *Doc {
	return &Doc{Kind: ReplacePreview, Pinned: true, Document: &Document{Root: root, Rel: rel, Title: path.Base(rel)}}
}

// SetReplacePreview 放进替换预览的两边：old 是现在的文字，nw 是换好的；ver、repl 是按哪一版结果、哪个替换词生成的。
// 超过 git.MaxDiffBytes 的和 Diff 标签一样不画。统一一栏、忽略空白留着上一份的。
func (d *Doc) SetReplacePreview(old, nw []byte, ver int, repl string) {
	d.Replace.Ver, d.Replace.Text = ver, repl
	d.setDiffBytes(d.Rel, old, nw)
}

// TakeHunkFocus 用掉“把一处改动滚进视图”的请求（全文 diff 刚读出来、刚切了局部 / 全文）：ok 为假是没有请求。
// line 是新文件里要滚到的行（从 1 起）：替换预览从一处进来的是那一处，从编辑器的改动卡进来的是 HunkLine；
// 都没有是 -1，光标所在那处（还没动过就是第一处）。
func (d *Doc) TakeHunkFocus() (line int, ok bool) {
	if !d.ToHunk {
		return 0, false
	}
	d.ToHunk = false
	line = -1
	if d.DiffModel != nil {
		if hs := d.DiffModel.Hunks(); d.Replace.Hunk > 0 && d.Replace.Hunk <= len(hs) {
			line = hs[d.Replace.Hunk-1].NewStart + 1
		}
	}
	if d.HunkLine > 0 {
		line = d.HunkLine
	}
	d.Replace.Hunk, d.HunkLine = 0, 0
	return line, true
}

// NewRefactorPreview 是重构预览标签（标题 title；选中的那个文件的两边由 SetRefactorDiff 放进来）。
func NewRefactorPreview(title string) *Doc {
	return &Doc{Kind: RefactorPreview, Pinned: true, Document: &Document{Title: title}}
}

// SetRefactorDiff 放进重构预览里选中的文件的两边：old 是现在的文字，nw 是改好的；rel 只用来认语言（高亮）。
// 超过 git.MaxDiffBytes 的和 Diff 标签一样不画。统一一栏、忽略空白留着上一份的。
func (d *Doc) SetRefactorDiff(rel string, old, nw []byte) {
	d.setDiffBytes(rel, old, nw)
}

// setDiffBytes 放进替换预览 / 重构预览的两边字节；rel 用来认语言高亮。
func (d *Doc) setDiffBytes(rel string, old, nw []byte) {
	d.Gen.Cancel()
	d.Loading, d.Info = false, ""
	d.Size = int64(len(nw))
	if len(old) > git.MaxDiffBytes || len(nw) > git.MaxDiffBytes {
		d.Info, d.DiffModel = i18n.T("文件超过 2 MB，不显示 diff"), nil
		return
	}
	d.Raw = [2][]byte{old, nw}
	ob, nb := text.NewBuffer(string(old)), text.NewBuffer(string(nw))
	if l := highlight.LanguageFor(rel); l != nil {
		ob.SetLanguage(l)
		nb.SetLanguage(l)
	}
	d.DiffModel, d.ToHunk = newDiffModel(ob, nb, d.DiffModel), true
}

// SearchHit 是搜索编辑器的一行指向的地方：文件（Root、Path）里第 Line 行（从 0 起）。匹配行的 Marks 是这一行上的每一处，
// 上下文行、文件名那行为空；表头、空行、⋯ 的 Path 为空。
type SearchHit struct {
	Root, Path string
	Line       int
	Marks      []SearchMark
}

// SearchMark 是搜索编辑器里的一处匹配：Start、End 是在标签文字里的位置（字节，画高亮），Col 是在原文那一行里的列、
// Len 是打开时选中的长度（字节，缓冲区里的：跨行的连换行）。
type SearchMark struct {
	Start, End int
	Col, Len   int
}

// NewSearchDoc 是搜索编辑器的标签（内容由 SetSearchText 放进来）。
func NewSearchDoc(title string) *Doc {
	return &Doc{Kind: SearchDoc, Pinned: true, Document: &Document{Title: title}}
}

// SettingsDocTitle 是设置文档的标签名：.json 结尾，按 JSON 高亮。
const SettingsDocTitle = "settings.json"

// NewSettingsDoc 是设置文档的标签，内容是 text（workspace.SettingsJSON），算已保存。
func NewSettingsDoc(text string) *Doc {
	d := &Doc{Kind: SettingsDoc, Pinned: true, Document: &Document{Title: SettingsDocTitle}}
	d.SetSettingsText(text)
	return d
}

// SetSettingsText 把设置文档的内容换成 text（新生成的、规范格式的），算已保存；光标留在原来那行（超出的到最后一行）。
// 内容本来就是 text（保存的就是规范格式）时只算已保存，撤销历史留着。
func (d *Doc) SetSettingsText(s string) {
	d.Gen.Cancel()
	line := 0
	switch {
	case d.Buf == nil:
		d.Buf = text.NewBuffer(s)
		d.Buf.SetLanguage(d.language())
	case d.Buf.String() == s:
		d.markSaved()
		return
	default:
		line = d.CaretPos().Line
		d.Buf.Reset(s)
	}
	d.label = d.Title
	d.Size, d.Enc = int64(len(s)), textenc.UTF8
	d.Lines = CountLines(s)
	if line > 0 {
		d.JumpTo(Jump{Line: min(line, max(0, d.Lines-1))})
	}
}

// SetSearchText 放进搜索编辑器的文字和每行指向的地方：只读、UTF-8；重写时光标留在原来那行（超出的到最后一行）。
// 界面按 Hits 画高亮。
func (d *Doc) SetSearchText(s string, hits []SearchHit) {
	d.Gen.Cancel()
	d.Loading, d.Info = false, ""
	line := 0
	if d.Buf == nil {
		d.Buf = text.NewBuffer(s)
	} else {
		line = d.CaretPos().Line
		d.Buf.Reset(s)
	}
	d.Search.Hits = hits
	d.label, d.readOnly = d.Title, true
	d.Size, d.Enc = int64(len(s)), textenc.UTF8
	d.Lines = CountLines(s)
	d.JumpTo(Jump{Line: min(line, max(0, d.Lines-1))})
}

// HitAt 是搜索编辑器里 offset（字节）所在那行指向的地方，和落在哪一处上（没落在哪一处上是这一行的第一处；上下文行为 nil）。
// 那一行不指向文件时 ok 为假。
func (d *Doc) HitAt(offset int) (h SearchHit, m *SearchMark, ok bool) {
	if d.Buf == nil {
		return h, nil, false
	}
	line := d.Buf.Pos(offset).Line
	if line < 0 || line >= len(d.Search.Hits) || d.Search.Hits[line].Path == "" {
		return h, nil, false
	}
	h = d.Search.Hits[line]
	for i := range h.Marks {
		if h.Marks[i].Start <= offset && offset <= h.Marks[i].End {
			return h, &h.Marks[i], true
		}
	}
	if len(h.Marks) > 0 {
		return h, &h.Marks[0], true
	}
	return h, nil, true
}

// HitSpans 把第 line 行上搜到的每一处按行内字节 [start, end) 接在 out 后面（搜索编辑器画底色用）。
func (d *Doc) HitSpans(line int, out [][2]int) [][2]int {
	if d.Buf == nil || line < 0 || line >= len(d.Search.Hits) || len(d.Search.Hits[line].Marks) == 0 {
		return out
	}
	start := d.Buf.Offset(text.Pos{Line: line})
	for _, m := range d.Search.Hits[line].Marks {
		if m.End > m.Start {
			out = append(out, [2]int{m.Start - start, m.End - start})
		}
	}
	return out
}

// NewRebase 是仓库 root 的交互式变基向导标签。
func NewRebase(root, title string, plan *RebasePlan) *Doc {
	return &Doc{Kind: Rebase, Rebase: plan, Document: &Document{Root: root, Title: title}}
}

// SetTermText 换上终端内容的快照 text（末尾的空行已去掉），at 是取的时候；光标放到最后一行、滚到那里。
func (d *Doc) SetTermText(s string, at time.Time) {
	d.Gen.Cancel()
	d.Loading, d.Info = false, ""
	if d.Buf == nil {
		d.Buf = text.NewBuffer(s)
	} else {
		d.Buf.Reset(s)
	}
	d.label, d.readOnly = d.Title, true
	d.Size, d.Enc = int64(len(s)), textenc.UTF8
	d.Lines, d.TermText.At = CountLines(s), at
	d.JumpTo(Jump{Line: max(0, d.Lines-1)})
}

// CountLines 是 s 有几行（空串是 0 行，末尾没有换行的最后一段也算一行）。
func CountLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}

// Moved 是仓库里的文件在应用里改了名（或所在的目录改了名）：换路径和标题，语言按新名字重新认，
// 没保存的改动留着，之后存到新路径。
func (d *Doc) Moved(rel string) {
	d.Rel, d.Abs, d.Title = rel, filepath.Join(d.Root, filepath.FromSlash(rel)), path.Base(rel)
	if d.Buf != nil {
		d.Buf.SetLanguage(d.language())
		d.label = i18n.Tf("编辑 %s", d.Title)
	}
	d.derived.olBuf = nil // 语言可能换了
}

// Mirror 是 d（文件标签）的另一份：共用 d 的 Document（缓冲区、对比基准、从磁盘读来的状态），光标、滚动、折叠、
// 查找、预览、图片缩放各自的。Copy 由调用的人定。
func Mirror(d *Doc) *Doc { return &Doc{Kind: File, Document: d.Document} }

// follow 去还没读完时记下要跳去的地方。
func (d *Doc) follow() {
	if d.Pending != nil && d.Buf != nil {
		d.JumpTo(*d.Pending)
	}
}

// IsMarkdown 是不是 Markdown 文件（能预览）。
func IsMarkdown(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// IsProse 是不是一段段的文字（Markdown、纯文本、reStructuredText、AsciiDoc、Org，还有没后缀的 README、LICENSE 这些）：
// 一段话常常就是很长的一行，设置里软换行的默认就是只给它们换行。
func IsProse(name string) bool {
	if IsMarkdown(name) {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".text", ".rst", ".adoc", ".asciidoc", ".org":
		return true
	case "":
		switch strings.ToUpper(name) {
		case "README", "LICENSE", "LICENCE", "COPYING", "NOTICE", "AUTHORS", "CONTRIBUTORS", "CHANGELOG", "CHANGES", "TODO":
			return true
		}
	}
	return false
}

// Prose 是 d 算不算文字文件（IsProse）：状态栏手动选了语言的按选的，纯文本和 Markdown 算。
func (d *Doc) Prose() bool {
	switch d.Lang {
	case "":
		return IsProse(d.Name())
	case PlainLang, "Markdown":
		return true
	}
	return false
}

// CanPreview 是能不能显示预览（⇧⌘V）：读好了的 Markdown 或 SVG文件或历史版本（大文件、十六进制不行）。
func (d *Doc) CanPreview() bool {
	return d.Kind != Diff && d.Buf != nil && !d.Big && !d.Hex && (IsMarkdown(d.Name()) || IsSVG(d.Name()))
}

// Name 是文件名（历史版本的标题带着提交号，这里不带）。
func (d *Doc) Name() string {
	if d.Rel != "" {
		return path.Base(d.Rel)
	}
	return filepath.Base(d.Abs)
}

// Dir 是文件所在的目录（磁盘路径）：预览里相对路径的链接和图片从这里找。历史版本用工作区里的同一个目录。
func (d *Doc) Dir() string {
	if d.Abs != "" {
		return filepath.Dir(d.Abs)
	}
	return filepath.Join(d.Root, filepath.FromSlash(path.Dir(d.Rel)))
}

// PreviewSource 是预览（Markdown、SVG）要显示的文字：缓冲区变了才重新取一次，没变时给的是同一个字符串。大文件为空（不为它拼整个缓冲区）。
func (d *Doc) PreviewSource() string {
	if d.Big || d.Buf == nil {
		return ""
	}
	if v := d.Buf.Version(); d.derived.mdBuf != d.Buf || v != d.derived.mdVer {
		d.derived.mdText, d.derived.mdVer, d.derived.mdBuf = d.Buf.String(), v, d.Buf
	}
	return d.derived.mdText
}

// TrimPreviewSource 释放预览缓存的整篇源码字符串（隐藏的后台标签回收内存时调用；下次预览按需从缓冲区重新取出）。
func (d *Doc) TrimPreviewSource() {
	if d == nil {
		return
	}
	d.derived.mdText = ""
	d.derived.mdBuf = nil
	d.derived.mdVer = 0
}

// ConflictBlocks 是文件标签里的冲突标记块：缓冲区变了才重新扫一次（每帧都问）。没读好、大文件、历史版本、Diff 标签为 nil。
func (d *Doc) ConflictBlocks() []ConflictBlock {
	if d.Buf == nil || d.Kind != File || d.Big {
		return nil
	}
	if v := d.Buf.Version(); d.derived.cfBuf != d.Buf || v != d.derived.cfVer {
		d.derived.cfBlocks, d.derived.cfVer, d.derived.cfBuf = ParseConflicts(d.Buf.String()), v, d.Buf
	}
	return d.derived.cfBlocks
}

// Outline 是文件 / 历史版本标签的大纲（outline.Parse 再 Build）：缓冲区变了才重新解析。没读好、Diff、大文件、
// 没有大纲的语言、超过 outline.MaxBytes 的为 nil（先看这几样，不为它们把整个缓冲区拼成字符串）。
func (d *Doc) Outline() *outline.Tree {
	name := d.outlineName()
	if d.Kind == Diff || d.Kind == TermText || d.Kind == SearchDoc || d.Buf == nil || d.Big || d.Hex || !outline.Supported(name) || d.Buf.Len() > outline.MaxBytes {
		return nil
	}
	if d.derived.srvTree != nil {
		return d.derived.srvTree
	}
	if v := d.Buf.Version(); d.derived.olBuf != d.Buf || v != d.derived.olVer {
		t0 := time.Now()
		d.derived.olTree, d.derived.olVer, d.derived.olBuf = outline.Build(outline.Parse(name, d.Buf.String())), v, d.Buf
		d.derived.olCost = time.Since(t0)
		outlineParses.Add(1)
	}
	return d.derived.olTree
}

// DiffOutline 是 Diff 旧的一边（DiffModel.Old）的大纲：折叠条上写藏着的行之后那段在哪个函数里（像 GitHub 块头 @@ 后面那段）。
// 折起来的行两边一样，旧的一边就够了；按文件名认语言，没有大纲的语言、太大的、一边是空的为 nil。
// 旧的一边不随打字变（就地编辑改的是新的一边），所以一个 Diff 一般只解析一次。
func (d *Doc) DiffOutline() *outline.Tree { return d.DiffOutlineOf(0) }

// DiffOutlineOf 是 Diff 一边（0 旧、1 新）的大纲，规则同 DiffOutline。新的一边就地编辑时跟着打字变，换了版本才重新解析。
func (d *Doc) DiffOutlineOf(side int) *outline.Tree {
	if d.DiffModel == nil || side < 0 || side > 1 {
		return nil
	}
	b := d.DiffModel.Old
	if side == 1 {
		b = d.DiffModel.New
	}
	if b == nil || b.Len() == 0 || b.Len() > outline.MaxBytes || !outline.Supported(d.outlineName()) {
		return nil
	}
	o := &d.dol[side]
	if v := b.Version(); b != o.buf || v != o.ver {
		t0 := time.Now()
		o.tree, o.buf, o.ver = outline.Build(outline.Parse(d.outlineName(), b.String())), b, v
		o.cost = time.Since(t0)
		outlineParses.Add(1)
	}
	return o.tree
}

// DiffStickyOutline 是 Diff 一边粘性滚动用的大纲（ui/gedview.go）：和 StickyOutline 一样，大的、上次解析慢的那边改着的时候
// （就地编辑改的是新的一边）先给旧的那棵，停手 StickyPause 再重新解析；wait > 0 时过这么久再来问。
func (d *Doc) DiffStickyOutline(side int, now time.Time) (t *outline.Tree, wait time.Duration) {
	if d.DiffModel == nil || side < 0 || side > 1 {
		return nil, 0
	}
	b := d.DiffModel.Old
	if side == 1 {
		b = d.DiffModel.New
	}
	o := &d.dol[side]
	if b == nil || o.buf != b || b.Len() <= StickyQuick && o.cost < StickySlow {
		return d.DiffOutlineOf(side), 0
	}
	v := b.Version()
	if v == o.ver {
		return o.tree, 0
	}
	if v != o.seen {
		o.seen, o.edit = v, now
	}
	if wait := o.edit.Add(StickyPause).Sub(now); wait > 0 {
		return o.tree, wait
	}
	return d.DiffOutlineOf(side), 0
}

// LastOutline 是上次解析出的大纲（可能比内容旧一点），从没解析过为 nil；不解析（打字时每个键都要的地方用，比如补全的种类）。
func (d *Doc) LastOutline() *outline.Tree {
	if d.derived.srvTree != nil {
		return d.derived.srvTree
	}
	if d.derived.olBuf == nil || d.derived.olBuf != d.Buf {
		return nil
	}
	return d.derived.olTree
}

// SetServerOutline 换上语言服务器给的大纲 t（对应缓冲区版本 ver）；t 为 nil 回到解析的。
func (d *Doc) SetServerOutline(t *outline.Tree, ver uint64) {
	d.derived.srvTree, d.derived.srvVer = t, ver
}

// ServerOutline 是语言服务器给的大纲和它对应的版本；没有为 nil。
func (d *Doc) ServerOutline() (*outline.Tree, uint64) { return d.derived.srvTree, d.derived.srvVer }

// outlineParses 数 Outline 真解析了几次（测试看打字时是不是每个键都整篇解析）。
var outlineParses atomic.Int64

// OutlineParses 是到现在为止大纲整篇解析的次数（只给测试用）。
func OutlineParses() int64 { return outlineParses.Load() }

// 粘性滚动用的大纲：大于 StickyQuick 的文件，或上次解析超过 StickySlow 的，敲字的时候先用旧的，停手 StickyPause 再重新解析
// （900 KB 的 Go 文件解析一遍 20 多 ms，200 KB 的也要几 ms，每敲一个字在主线程上来一遍会掉帧）。几百行的小文件解析远不到 1 ms，照旧每次都算。
const (
	StickyQuick = 256 << 10
	StickyPause = 500 * time.Millisecond
)

// StickySlow 是解析多慢就算“慢”（120 Hz 一帧 8.3 ms，留给光栅化）。变量只为测试能改小。
var StickySlow = time.Millisecond

// StickyOutline 是粘性滚动（ui/gedfile.go）和侧栏大纲页（ui/outline.go）用的大纲：小文件和 Outline 一样；大的、解析慢的改着的时候先给旧的那棵（行号可能差几行），
// wait > 0 时过这么久再来问。
func (d *Doc) StickyOutline(now time.Time) (t *outline.Tree, wait time.Duration) {
	if d.derived.srvTree != nil {
		return d.Outline(), 0
	}
	if d.Buf == nil || d.derived.olBuf != d.Buf || d.Buf.Len() <= StickyQuick && d.derived.olCost < StickySlow {
		return d.Outline(), 0
	}
	v := d.Buf.Version()
	if v == d.derived.olVer {
		return d.derived.olTree, 0
	}
	if v != d.derived.olSeen {
		d.derived.olSeen, d.derived.olEdit = v, now
	}
	if wait := d.derived.olEdit.Add(StickyPause).Sub(now); wait > 0 {
		return d.derived.olTree, wait
	}
	return d.Outline(), 0
}

// outlineName 是认大纲用的文件名：手动选了语言时换成那种语言的扩展名（纯文本没有大纲）。
func (d *Doc) outlineName() string {
	switch d.Lang {
	case "":
		return d.Name()
	case PlainLang:
		return ""
	}
	return "x" + outline.Ext(d.Lang)
}

// Modified 是有没保存的改动：文字改了，或状态栏换了换行（mygo 的 Buffer.Modified 连每行的换行一起比）。
// 每帧都问（标签的圆点、状态栏），按缓冲区、内容版本、存盘和换换行的次数缓存（textModified）。
func (d *Doc) Modified() bool {
	return (d.Kind == File || d.Kind == SettingsDoc) && d.Buf != nil && !d.Hex && d.textModified()
}

// ModifiedChecks 是 textModified 真去问了几次 Buffer.Modified（测试用：画 N 帧只该问常数次）。
func (d *Doc) ModifiedChecks() int { return d.modChecks }

// textModified 是 d.Buf.Modified()，缓冲区、版本、存盘次数都和上次一样时直接用上次的结果。
// 版本只增不减，撤回到和存盘一样也是新版本，会重新比一次，圆点照样消失。
func (d *Doc) textModified() bool {
	v := d.Buf.Version()
	if d.modBuf != d.Buf || d.modVer != v || d.modSaves != saves.Load() {
		d.modChecks++
		d.modBuf, d.modVer, d.modSaves, d.modVal = d.Buf, v, saves.Load(), d.Buf.Modified()
	}
	return d.modVal
}

// saves 是调过几次 markSaved 和 SetEOL（这两样都不动内容版本）。按全局数而不按 Doc 数：镜像标签（分屏里同一个文件的两份）共用一个缓冲区，
// 一份存了另一份的缓存也得失效。存盘很少，每次让所有标签各重新比一次不碍事。
var saves atomic.Uint64

// markSaved 把当前文字记成存盘的那份（Buffer.MarkSaved 不动内容版本，这里让 Modified 的缓存失效）。
func (d *Doc) markSaved() {
	d.Buf.MarkSaved()
	saves.Add(1)
}

// SetEOL 把每一行的换行都换成 eol（"\n" / "\r\n"，状态栏换行那项选的）：内容没变，和磁盘上那份不一样时保存前算改过。
// 混着几种换行的文件 LineEnding 是多数行的那种，选同一种也照样把少数行换过来。
func (d *Doc) SetEOL(eol string) {
	if d.Buf == nil {
		return
	}
	d.Buf.SetLineEnding(eol)
	saves.Add(1) // SetLineEnding 不动内容版本，让 textModified 的缓存失效
}

// PlainLang 是 Doc.Lang 里"纯文本"的写法，IndentAuto 是 Doc.Indent 里"跟文件里用的"（设置定了几格时这个文件不跟它）。
const (
	PlainLang  = "plaintext"
	IndentAuto = "auto"
)

// SetLang 换语言（状态栏语言那项选的；"" 为按文件名认）：高亮、注释、缩进、大纲跟着换。
func (d *Doc) SetLang(name string) {
	if name != "" && name != PlainLang && highlight.LanguageNamed(name) == nil {
		name = "" // 会话里存的、这个版本不认识的语言：照文件名认
	}
	d.Lang, d.derived.olBuf = name, nil
	if d.Buf != nil {
		d.Buf.SetLanguage(d.language())
	}
}

// Editable 是能不能保存：磁盘上的文本文件（不是大文件），编码能原样写回；设置文档（保存是套用设置，app.WriteDoc 里分开走）。
func (d *Doc) Editable() bool {
	return d.Kind == SettingsDoc && d.Buf != nil || d.Kind == File && d.Buf != nil && d.Abs != "" && !d.Big && !d.Hex && d.Enc.Writable() && !d.Lossy && !d.Broken && d.Snapshot == 0 && !d.Locked
}

// Convertible 是只读条和编码菜单里能不能"转成 UTF-8…"：磁盘上不大的文件，不是 UTF-8 的文本编码，解得通且未锁定。
func (d *Doc) Convertible() bool {
	return d.Kind == File && d.Buf != nil && d.Abs != "" && !d.Big && !d.Hex && d.Enc.Convertible() && !d.Broken && d.Snapshot == 0 && !d.Locked
}

// Rev 是文件名后面 "@" 写的那一段：哪个提交里的；审查工作树时有没提交改动的是那个工作树的目录名。工作区的文件为空。
func (d *Doc) Rev() string {
	if d.Change.Work != "" {
		return filepath.Base(d.Change.Work)
	}
	return git.Short(d.Commit)
}

// Note 是标签的名字后面淡写的那一小段：同一个文件的几种标签、不是文件的标签靠它说清是什么。文件自己的、名字已经说清的
// （比较、终端、变基、设置）没有。
func (d *Doc) Note() string {
	switch d.Kind {
	case File:
		if d.Previewing() {
			return i18n.T("预览")
		}
	case Version:
		if d.Previewing() {
			return d.Rev() + " · " + i18n.T("预览")
		}
		return d.Rev()
	case Diff:
		switch {
		case d.Change.Kind == git.InCommit:
			return d.Rev()
		case d.Change.Kind == git.Conflict && d.Change.Code == 'S':
			return i18n.T("两边")
		}
		return d.Change.Kind.String()
	case MDPreview:
		if d.Side.Locked {
			return i18n.T("锁定的预览")
		}
		return i18n.T("预览")
	case SearchDoc:
		return i18n.T("搜索结果")
	case ReplacePreview:
		return i18n.T("替换预览")
	}
	return ""
}

// FullTitle 是只有一行字的地方（提示、菜单、读屏、确认框）写的标签名：名字，后面接 Note。
func (d *Doc) FullTitle() string {
	if n := d.Note(); n != "" {
		return d.Title + " · " + n
	}
	return d.Title
}

// Where 是状态栏和提示里显示的路径。
func (d *Doc) Where() string {
	switch {
	case d.Kind.Titled():
		return d.FullTitle()
	case d.Kind == Version:
		return d.Rel + " @ " + git.Short(d.Commit)
	case d.Kind == Diff && d.Change.Work != "":
		return d.Rel + " @ " + git.Short(d.Change.Parent) + " → " + filepath.Base(d.Change.Work)
	case d.Kind == Diff && d.Change.Range:
		return d.Rel + " @ " + git.Short(d.Change.Parent) + " → " + git.Short(d.Commit)
	case d.Kind == Diff && d.Change.Kind == git.InCommit:
		return d.Rel + " @ " + git.Short(d.Commit)
	case d.Rel != "":
		return d.Rel
	}
	return d.Abs
}
