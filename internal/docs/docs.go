// Package docs 是主区标签里打开的东西（Doc，种类见 Kind）：磁盘上的文件（可编辑）、历史里的版本、一项变更的 diff、
// 终端输出的快照、交互式变基向导、替换预览、搜索结果、两个文件的比较、开在编辑器区的终端、设置的 JSON。
// 哪些只读、只在内存里、记不记进会话按种类的方法判断（InMemory 等）。这里只有数据和同步的读写；Read* 可以在后台
// goroutine 里调用（只用传进去的值），Apply* 和其他方法只在主线程上用。
package docs

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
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
	RefactorPreview             // 语言服务器的改名 / 代码操作要改几个文件时先看的预览（app/lspedit.go）：一个窗口一个，按 Apply 才写；只在内存里，不记进会话、最近打开和 ⇧⌘T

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
	// AnchorLine 是要滚到的源码行加一（0 是没有）：预览里点大纲、并排预览跟着编辑器时滚到这一行所在的块
	AnchorLine int

	dol [2]diffOutline // Diff 两边的大纲（0 旧 1 新，derived.go）
	// StickyCur 是粘性滚动上一帧看到的光标：变了、光标那一行落在吸着的行底下，就往上滚到露出来；-1 是下一帧再看一遍
	StickyCur int

	// Diff 标签
	Change    git.Change
	DiffModel *DiffModel
	Raw       [2][]byte // 比较的两边原样的内容（旧、新）：模型的缓冲区把 CRLF 换成了 \n，块级操作的补丁要用原样的
	ToHunk    bool      // 全文 diff 刚读出来、或刚切了局部 / 全文：界面下一帧把光标所在（还没动过就是第一处）那块改动滚进视图，并清掉
	// EditDoc 是 Diff 里就地编辑（app/diffedit.go）时共用缓冲区的那个文件标签：Diff 的新一边就是它的缓冲区，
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
	// Gone 是要看的提交已经不在仓库里了（被变基后清理掉了、贮藏丢掉后 gc）：Info 写着 CommitGoneNote，下次会话不记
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
	// Indent 是状态栏手动选的这个文件的缩进（IndentAuto 按语言、"tab"、"2"、"4"、"8"），"" 为跟设置；文件标签的记进会话（Tab.Indent）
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
type Jump struct{ Line, Col, Len int }

// JumpTo 把光标放到 j，那一行不在眼前就滚到中间；内容还没读完就记下，读完再跳。
func (d *Doc) JumpTo(j Jump) {
	if d.Buf == nil {
		d.Pending = &j
		return
	}
	d.Pending = nil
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
	Code       byte // 冲突的 diff：'S' 是两边（:2 ↔ :3），和 HEAD ↔ 工作区那个分开
	Copy       int  // 同一个文件的第几份（Doc.Copy）：打开文件找的是 0（正本）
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
			k.Parent = d.Change.Parent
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

// NewVersion 是历史里某次提交的一个文件的标签，标题如 a.txt @ 3818438。
func NewVersion(root string, ch git.Change) *Doc {
	return &Doc{Kind: Version, Change: ch, Document: &Document{Root: root, Rel: ch.Path, Commit: ch.Commit, Title: path.Base(ch.Path) + " @ " + git.Short(ch.Commit)}}
}

// NewDiff 是一项变更的 diff 标签，标题如 diff: a.txt。
func NewDiff(root string, ch git.Change) *Doc {
	d := &Doc{Kind: Diff, Change: ch, Document: &Document{Root: root, Rel: ch.Path, Commit: ch.Commit, Title: "diff: " + path.Base(ch.Path)}}
	if ch.Kind == git.Conflict && ch.Code == 'S' {
		d.Title = i18n.Tf("%s（两边）", path.Base(ch.Path))
	}
	if ch.Kind != git.InCommit {
		d.Abs = filepath.Join(root, filepath.FromSlash(ch.Path))
	}
	return d
}

// NewCompare 是比较两个文件的标签：left、right 是磁盘路径，right 为 "" 时右边是剪贴板的文字 clip。
// 标题如 a.go ↔ b.go，两边同名时带上一级目录；Root、Rel（左边所在的仓库）由调用方填。
func NewCompare(left, right string, clip []byte) *Doc {
	l, r := filepath.Base(left), filepath.Base(right)
	switch {
	case right == "":
		r = i18n.T("剪贴板")
	case l == r:
		l = filepath.Base(filepath.Dir(left)) + "/" + l
		r = filepath.Base(filepath.Dir(right)) + "/" + r
	}
	return &Doc{Kind: Compare, Document: &Document{Abs: left, Title: l + " ↔ " + r}, Compare: CompareInfo{Right: right, Text: clip}}
}

// ReadCompare 在后台读比较标签的两边（右边 right 为 "" 时用 clip）：超过 git.MaxDiffBytes 的 TooLarge、有 NUL 的 Binary，
// 文字按编辑器认的编码解成 UTF-8。语言按两边的文件名认（剪贴板跟左边）。
func ReadCompare(left, right string, clip []byte) (git.DiffContent, error) {
	dc := git.DiffContent{OldName: left, NewName: right}
	read := func(p string) ([]byte, error) {
		fp, fi, err := files.OpenRegular(p)
		if err != nil {
			if errors.Is(err, files.ErrNotRegular) {
				if st, serr := os.Stat(p); serr == nil && st.IsDir() {
					return nil, fmt.Errorf(i18n.T("%s 是目录"), p)
				}
			}
			return nil, err
		}
		defer fp.Close()
		if fi.Size() > git.MaxDiffBytes {
			dc.TooLarge = true
			return nil, nil
		}
		b, err := io.ReadAll(io.LimitReader(fp, git.MaxDiffBytes+1))
		if err != nil {
			return nil, err
		}
		if len(b) > git.MaxDiffBytes {
			dc.TooLarge = true
			return nil, nil
		}
		return b, nil
	}
	old, err := read(left)
	if err != nil {
		return dc, err
	}
	nw := clip
	if right == "" {
		dc.NewName = left
		dc.TooLarge = dc.TooLarge || len(clip) > git.MaxDiffBytes
	} else if nw, err = read(right); err != nil {
		return dc, err
	}
	if dc.TooLarge {
		return dc, nil
	}
	if git.IsBinary(old) || git.IsBinary(nw) {
		dc.Binary = true
		return dc, nil
	}
	o, _ := textenc.Sniff(old)
	n, _ := textenc.Sniff(nw)
	dc.Old, dc.New = []byte(o), []byte(n)
	return dc, nil
}

// IsDiffView 是这个标签显示的是 diff（Diff、替换预览、比较）：J / K、上 / 下一处改动、没有大纲。
func (d *Doc) IsDiffView() bool {
	return d.Kind == Diff || d.Kind == ReplacePreview || d.Kind == Compare || d.Kind == RefactorPreview
}

// UsingGed 是界面已经给这个 Diff 建过 ged（画过一帧）：跳到某一行、查找这些只有画着才有的事走 ged。
func (d *Doc) UsingGed() bool {
	return d.DiffModel != nil && d.DiffModel.View != nil
}

// NewTerm 是仓库 root 里号为 num 的终端标签开在编辑器区的样子，title 是标签名（app.Repo.TermLabel）。
func NewTerm(root string, num int, title string) *Doc {
	return &Doc{Kind: Term, TermNum: num, Pinned: true, Document: &Document{Root: root, Title: title}}
}

// NewTermText 是一格终端（pane 是 TermPane.ID）的输出标签，标题如 终端 · 仓库 · 终端 1；内容由 SetTermText 放。
func NewTermText(root string, pane int, title string) *Doc {
	return &Doc{Kind: TermText, Document: &Document{Root: root, Title: title}, TermText: TermTextInfo{Pane: pane}}
}

// NewReplacePreview 是仓库 root 里 rel 的替换预览标签（两边由 SetReplacePreview 放进来）。
func NewReplacePreview(root, rel string) *Doc {
	return &Doc{Kind: ReplacePreview, Pinned: true, Document: &Document{Root: root, Rel: rel, Title: i18n.Tf("替换预览: %s", path.Base(rel))}}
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

// Follow 让镜像跟上共用的文档：还没读完时记下的跳转，读好了就跳（app 在一份读完后对别的几份调）。
// 光标不用管：选择按文字的版本记，换了缓冲区读的时候自己挪过去（model.go）。
func (d *Doc) Follow() {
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
// 先按绳块扫一眼有没有冲突起点 "<<<<<<<"，绝大多数没有冲突的文件不拼整篇字符串。
func (d *Doc) ConflictBlocks() []ConflictBlock {
	if d.Buf == nil || d.Kind != File || d.Big {
		return nil
	}
	if v := d.Buf.Version(); d.derived.cfBuf != d.Buf || v != d.derived.cfVer {
		var blocks []ConflictBlock
		if hasConflictMarker(d.Buf.Snapshot()) {
			blocks = ParseConflicts(d.Buf.String())
		}
		d.derived.cfBlocks, d.derived.cfVer, d.derived.cfBuf = blocks, v, d.Buf
	}
	return d.derived.cfBlocks
}

func hasConflictMarker(sn text.Snapshot) bool {
	const mark = "<<<<<<<"
	const need = len(mark) - 1 // 6
	found := false
	var seam [14]byte // 前一块末尾最多 6 字节 + 当前块开头最多 6 字节，栈上零分配
	tailLen := 0
	sn.Chunks(0, sn.Len(), func(chunk string) bool {
		if len(chunk) == 0 {
			return true
		}
		if strings.Contains(chunk, mark) {
			found = true
			return false
		}
		if tailLen > 0 {
			headLen := min(len(chunk), need)
			copy(seam[tailLen:], chunk[:headLen])
			run := 0
			for _, b := range seam[:tailLen+headLen] {
				if b == '<' {
					if run++; run == len(mark) {
						found = true
						return false
					}
				} else {
					run = 0
				}
			}
		}
		if len(chunk) >= need {
			copy(seam[:need], chunk[len(chunk)-need:])
			tailLen = need
		} else if tailLen == 0 {
			copy(seam[:], chunk)
			tailLen = len(chunk)
		} else {
			total := tailLen + len(chunk)
			if total > need {
				copy(seam[:need], seam[total-need:total])
				tailLen = need
			} else {
				tailLen = total
			}
		}
		return true
	})
	return found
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

// PlainLang 是 Doc.Lang 里"纯文本"的写法，IndentAuto 是 Doc.Indent 里"按语言"的（设置不是按语言时这个文件按语言）。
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

// Where 是状态栏和提示里显示的路径。
func (d *Doc) Where() string {
	switch {
	case d.Kind.Titled():
		return d.Title
	case d.Kind == Version:
		return d.Rel + " @ " + git.Short(d.Commit)
	case d.Kind == Diff && d.Change.Range:
		return d.Rel + " @ " + git.Short(d.Change.Parent) + " → " + git.Short(d.Commit)
	case d.Kind == Diff && d.Change.Kind == git.InCommit:
		return d.Rel + " @ " + git.Short(d.Commit)
	case d.Rel != "":
		return d.Rel
	}
	return d.Abs
}

// Loaded 是后台读好的东西，交给 Apply* 放进标签：解码、建缓冲区、读 HEAD 版本都在后台做完，主线程上只换指针。
type Loaded struct {
	Info     os.FileInfo
	Note     string // 不打开的说明（过大），原样放进 Info
	Image    bool   // 图片：Data 是原始字节，主线程上解码
	Hex      bool   // 十六进制 dump（二进制文件、以十六进制查看）：Buf 是建好的 dump，Total 是一共多少字节
	Total    int64
	Data     []byte // 只有图片留着；文本解码完就不要了
	Size     int64  // 读到的字节数
	Text     string // 解码好的文字（二进制为空）
	Enc      textenc.Encoding
	Editable bool
	Lossy    bool         // 见 Doc.Lossy
	Broken   bool         // 见 Doc.Broken
	Big      bool         // 超过 MaxEditBytes：只读，没读 HEAD 里的版本
	Buf      *text.Buffer // fresh 时在后台建好的缓冲区
	Base     *text.Buffer // HEAD（历史版本：父提交）里的版本，建好的；nil 为没有（或超过 MaxDiffBaseBytes）
	BaseSum  Sum          // HEAD 里那份原始字节的摘要（超过 MaxDiffBaseBytes 没建 Base 也记）
	Gone     string       // 历史版本：读不出来是因为这个提交不在了（GoneCommit）
	Err      error
	// base 是还没读的对比基准在哪（ReadFileText / ReadVersionText 留下的）：rev 为 "" 是不用读
	base struct{ root, rev, rel string }
}

// BasePending 是这份文字的对比基准还没读：先 Apply 文字，再在后台 LoadBase、主线程上 ApplyBase。
func (l *Loaded) BasePending() bool { return l.base.rev != "" }

// LoadBase 读 BasePending 记下的 HEAD（历史版本：父提交）里的那份，建成对比基准；不改 l，可以在后台和主线程读 l 同时调。
// 文件和那份有一个超过 MaxDiffBaseBytes 的只给摘要。
func (l *Loaded) LoadBase() (*text.Buffer, Sum) {
	if !l.BasePending() {
		return nil, Sum{}
	}
	blob := readBlob(l.base.root, l.base.rev, l.base.rel)
	sum := SumOf(blob)
	if !DiffBaseFits(l.Size, len(blob)) {
		return nil, sum
	}
	return BaseBufferAs(blob, l.Enc), sum
}

// blobReader 是读 HEAD 版本用的（git.Blob）；测试换成慢的，看文字是不是先出来（SetBlobReader）。
var blobReader atomic.Pointer[func(root, rev, rel string) []byte]

func readBlob(root, rev, rel string) []byte {
	if f := blobReader.Load(); f != nil {
		return (*f)(root, rev, rel)
	}
	return git.Blob(root, rev, rel)
}

// SetBlobReader 把读 HEAD 版本换成 f（nil 换回 git.Blob），返回换回原来的函数。只给测试用。
func SetBlobReader(f func(root, rev, rel string) []byte) (restore func()) {
	var p *func(root, rev, rel string) []byte
	if f != nil {
		p = &f
	}
	old := blobReader.Swap(p)
	return func() { blobReader.Store(old) }
}

// sizeNote 是 n 字节的文件不打开时的说明，开得了为空：文本最大 MaxViewBytes，图片最大 MaxEditBytes；
// onDisk 是磁盘上的文件（能用默认应用打开），不是的话（历史版本）只说不打开。
func sizeNote(n int64, image, onDisk bool) string {
	switch {
	case image && n > MaxEditBytes:
		return i18n.T("文件超过 8 MB，不打开")
	case n > MaxViewBytes && onDisk:
		return i18n.T("文件超过 64 MB，用默认应用打开")
	case n > MaxViewBytes:
		return i18n.T("文件超过 64 MB，不打开")
	}
	return ""
}

// decode 在后台按 enc（"" 为自动认）解码读到的 data 并拿走它（UTF-8 的文字直接借用这块内存，见 textenc.DecodeWith）；
// 不大的老编码（GB18030、Big5 等）编回去比一遍（Lossy）。fresh 时顺手建好缓冲区，大文件总是建（能编辑的文件变大成了 Big，也换新的缓冲区，不走 Reset）。
func (l *Loaded) decode(data []byte, fresh bool, enc textenc.Encoding) {
	l.Size, l.Big = int64(len(data)), len(data) > MaxEditBytes
	r := textenc.DecodeWith(data, enc, true, !l.Big)
	l.Text, l.Enc, l.Lossy, l.Broken = r.Text, r.Enc, r.Lossy, r.Broken
	l.Editable = r.Editable && !l.Big
	if l.Enc == textenc.Binary {
		l.hexify(data) // 二进制按十六进制看
		return
	}
	if fresh || l.Big {
		l.Buf = text.NewBuffer(l.Text)
	}
}

// readBase 当场读完 BasePending 记下的对比基准，放进 l.Base / l.BaseSum（ReadFileAs / ReadVersionAs 一步读完时用）。
func (l *Loaded) readBase() {
	l.Base, l.BaseSum = l.LoadBase()
	l.base.rev = ""
}

// DiffBaseFits 是 size 字节的文件和 base 字节的 HEAD 版本能不能对比：两份都不超过 MaxDiffBaseBytes
// （全删了、全换了的，diff 的代价看两份里大的那份）。
func DiffBaseFits(size int64, base int) bool {
	return size <= MaxDiffBaseBytes && base <= MaxDiffBaseBytes
}

// ReadFile 读磁盘上的文件并解码（过大的不读），仓库里的不大的文本同时读 HEAD 里的版本；fresh 是标签还没有缓冲区
// （或是大文件，重读也换一个新的）：在这里建好，主线程上只换指针。可以在后台调用。
func ReadFile(abs, root, rel string, fresh bool) Loaded { return ReadFileAs(abs, root, rel, fresh, "") }

// ReadFileAs 和 ReadFile 一样，但按 enc 解码（Doc.ForcedEnc；"" 为自动认）。
func ReadFileAs(abs, root, rel string, fresh bool, enc textenc.Encoding) Loaded {
	l := ReadFileText(abs, root, rel, fresh, enc)
	l.readBase()
	return l
}

// ReadFileText 和 ReadFileAs 一样，但不读 HEAD 里的版本，只记下要读（BasePending）：文字先放上，
// 基准在后台另读（LoadBase → ApplyBase），点文件不用等一个 git 进程。
func ReadFileText(abs, root, rel string, fresh bool, enc textenc.Encoding) Loaded {
	var l Loaded
	l.Info, l.Err = os.Stat(abs)
	if l.Err != nil {
		return l
	}
	l.Image = IsImage(abs)
	if l.Note = sizeNote(l.Info.Size(), l.Image, true); l.Note != "" {
		return l
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		l.Err = err
		return l
	}
	if l.Note = sizeNote(int64(len(data)), l.Image, true); l.Note != "" { // Stat 之后又变大了
		return l
	}
	if l.Image {
		l.Data, l.Size = data, int64(len(data))
		return l
	}
	l.Size = int64(len(data))
	l.decode(data, fresh, enc)
	if !l.Big && l.Enc != textenc.Binary && root != "" {
		l.base.root, l.base.rev, l.base.rel = root, "HEAD", rel
	}
	return l
}

// Start 开始一次（重）读，返回这次的编号。
func (d *Doc) Start() int {
	n := d.Gen.Next()
	d.Loading = d.Buf == nil && d.Image == nil && d.DiffModel == nil && d.ImgDiff == nil
	d.SlowLoad, d.BasePending = false, false
	d.Info = ""
	return n
}

// ApplyFile 把 ReadFile 的结果放进标签：文本进编辑器（已经开着的话保留撤销之外的状态），
// 图片解码，二进制给一句说明。gen 过期时什么都不做并返回 false。
func (d *Doc) ApplyFile(gen int, l Loaded) bool {
	if !d.Gen.Is(gen) {
		return false
	}
	d.Loading, d.Conflict = false, false
	switch {
	case l.Err != nil:
		d.Info = i18n.Tf("读取失败：%s", l.Err.Error())
		return true
	case l.Note != "":
		d.Info = l.Note
		return true
	}
	size := l.Info.Size()
	if !l.Hex && l.Size > 0 {
		size = l.Size
	}
	d.Mtime, d.Size, d.Mode = l.Info.ModTime(), size, l.Info.Mode().Perm()
	switch {
	case l.Hex:
		d.applyHex(l)
	case l.Image:
		img, err := decodeImage(l.Data)
		if err != nil {
			d.Info = i18n.Tf("图片解码失败：%s", err.Error())
			return true
		}
		d.Image, d.Buf, d.Base, d.Big, d.Hex = img, nil, nil, false, false
	default:
		d.Hex = false
		d.Image, d.Enc, d.Big, d.Lossy, d.Broken = nil, l.Enc, l.Big, l.Lossy, l.Broken
		d.setText(l)
		d.readOnly = !l.Editable || d.Snapshot != 0 || d.Locked // 本地历史的那一份、硬性只读的只读
	}
	return true
}

// ReadVersion 读某次提交里的文件并解码，不大的同时读它在父提交里的样子（新加的文件没有）；fresh 同 ReadFile。
// 可以在后台调用。
func ReadVersion(root string, ch git.Change, fresh bool) Loaded {
	return ReadVersionAs(root, ch, fresh, "")
}

// ReadVersionAs 和 ReadVersion 一样，但按 enc 解码（"" 为自动认）。
func ReadVersionAs(root string, ch git.Change, fresh bool, enc textenc.Encoding) Loaded {
	l := ReadVersionText(root, ch, fresh, enc)
	l.readBase()
	return l
}

// ReadVersionText 和 ReadVersionAs 一样，但父提交里的那份只记下要读（BasePending），同 ReadFileText。
func ReadVersionText(root string, ch git.Change, fresh bool, enc textenc.Encoding) Loaded {
	var l Loaded
	data, err := git.Run(root, "cat-file", "blob", ch.Commit+":"+ch.Path)
	if err != nil {
		l.Err, l.Gone = err, GoneCommit(root, ch.Commit)
		return l
	}
	l.Image = IsImage(ch.Path)
	if l.Note = sizeNote(int64(len(data)), l.Image, false); l.Note != "" {
		return l
	}
	if l.Image { // 历史里的图片也能看
		l.Data, l.Size = data, int64(len(data))
		return l
	}
	l.decode(data, fresh, enc)
	if !l.Big && l.Enc != textenc.Binary && ch.Parent != "" && ch.Code != 'A' {
		l.base.root, l.base.rev, l.base.rel = root, ch.Parent, ch.Path
	}
	return l
}

// GoneCommit 是 shas 里已经不在仓库里的第一个提交（空的不算），都在、或 root 根本不是仓库时为 ""。
// 读提交里的东西失败之后才调，分清"提交没了"和别的错；可以在后台调用。
func GoneCommit(root string, shas ...string) string {
	if _, err := git.Run(root, "rev-parse", "--git-dir"); err != nil {
		return ""
	}
	for _, sha := range shas {
		if sha == "" {
			continue
		}
		if _, err := git.Run(root, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return sha
		}
	}
	return ""
}

// CommitGoneNote 是提交 sha 不在了时标签上的说明（历史版本、提交里的 Diff，重开会话和 ⇧⌘T 时最常见）。
func CommitGoneNote(sha string) string {
	return i18n.Tf("提交 %s 已经不在了（可能被变基或清理掉了）", git.Short(sha))
}

// ApplyVersion 把 ReadVersion 的结果放进只读的编辑器。
func (d *Doc) ApplyVersion(gen int, l Loaded) bool {
	if !d.Gen.Is(gen) {
		return false
	}
	d.Loading, d.Gone = false, l.Gone != ""
	switch {
	case d.Gone:
		d.Info = CommitGoneNote(l.Gone)
	case l.Err != nil:
		d.Info = i18n.Tf("读取失败：%s", l.Err.Error())
	case l.Note != "":
		d.Info = l.Note
	case l.Hex:
		d.Size = l.Size
		d.applyHex(l)
	case l.Image:
		img, err := decodeImage(l.Data)
		if err != nil {
			d.Info = i18n.Tf("图片解码失败：%s", err.Error())
			return true
		}
		d.Size, d.Image, d.Buf, d.Hex = l.Size, img, nil, false
	default:
		d.Size, d.Enc, d.Big, d.Lossy, d.Broken, d.Hex = l.Size, l.Enc, l.Big, l.Lossy, l.Broken, false
		d.setText(l)
		d.readOnly = true
	}
	return true
}

// ApplyDiff 把 git.LoadDiffContent 的结果放进 diff 视图；expand 为显示全文（界面下一帧把第一处改动滚进视图）。
func (d *Doc) ApplyDiff(gen int, dc git.DiffContent, err error, expand bool) bool {
	if !d.Gen.Is(gen) {
		return false
	}
	d.Loading = false
	d.Submodule = err == nil && dc.Submodule
	d.ImgDiff = nil
	switch {
	case err != nil:
		d.Info, d.DiffModel = i18n.Tf("读取失败：%s", err.Error()), nil
	case dc.Note != "":
		d.Info, d.DiffModel = dc.Note, nil
	case dc.TooLarge:
		d.Info, d.DiffModel = i18n.T("文件超过 2 MB，不显示 diff"), nil
	case d.Kind == Diff && IsImage(dc.NewName): // 图片并排看两边；读的时候按 MaxEditBytes 放宽（git.LoadDiffContentMax）
		d.Size, d.DiffModel, d.ImgDiff = int64(len(dc.New)), nil, imgSides(dc)
	case dc.Binary:
		d.Info, d.DiffModel = i18n.T("二进制文件，不显示 diff"), nil
	default:
		d.Size = int64(len(dc.New))
		d.Raw = [2][]byte{dc.Old, dc.New}
		// 两边和文件标签一样认编码、解码（Raw 留着原样的字节，暂存几行、几处时按它出补丁）
		ot, nt := diffSides(dc.Old, dc.New)
		if d.DiffModel != nil && bufIs(d.DiffModel.Old, ot) && bufIs(d.DiffModel.New, nt) {
			return true // 没变：保留滚动位置、展开状态和选中的行
		}
		old := text.NewBuffer(ot)
		if l := highlight.LanguageFor(dc.OldName); l != nil {
			old.SetLanguage(l)
		}
		nw := text.NewBuffer(nt)
		if l := highlight.LanguageFor(dc.NewName); l != nil {
			nw.SetLanguage(l)
		}
		d.DiffModel, d.ToHunk = newDiffModel(old, nw, d.DiffModel), expand
	}
	return true
}

// StopEdit 结束 Diff 里的就地编辑：新的一边不再是文件标签的缓冲区，换成它现在内容的一份拷贝（只看的 Diff 不该跟着
// 文件标签里没保存的字变；接着重读的会换成磁盘上的）。
func (d *Doc) StopEdit() {
	f := d.EditDoc
	d.EditDoc = nil
	if d.DiffModel == nil {
		return
	}
	d.DiffModel.Editable = false
	if f != nil && f.Buf != nil && d.DiffModel.New == f.Buf {
		nw := text.NewBuffer(f.Buf.String())
		if l := highlight.LanguageFor(d.Change.Path); l != nil {
			nw.SetLanguage(l)
		}
		d.DiffModel.New = nw
	}
}

// setText 把读到的内容放进标签：后台建好了缓冲区的（新标签、大文件重读）直接换上，否则重设原来的；
// 再换上 HEAD 里的版本。大文件重读换了缓冲区，光标留在原来那行（原来在最后一行的跟到新的最后一行；滚动 ged 自己留着）。
func (d *Doc) setText(l Loaded) {
	swap := l.Buf != nil && d.Buf != nil
	var at text.Pos
	if swap {
		at = d.CaretPos()
		if at.Line >= d.Buf.LineCount()-1 {
			at = text.Pos{Line: l.Buf.LineCount() - 1}
		}
	}
	fresh := d.Buf == nil || l.Buf != nil
	switch {
	case l.Buf != nil:
		d.Buf = l.Buf
	case d.Buf == nil:
		d.Buf = text.NewBuffer(l.Text)
	default:
		d.Buf.Reset(l.Text)
	}
	if fresh {
		if lang := d.language(); lang != nil {
			d.Buf.SetLanguage(lang)
		}
	}
	d.label = i18n.Tf("编辑 %s", d.Title)
	if d.BasePending = l.BasePending(); !d.BasePending {
		d.SetBase(l.Base, l.BaseSum)
	} else { // 基准还在后台读：重读的先留着原来的（HEAD 多半没变，改动标记不闪），新标签先占位
		d.holdGutter()
	}
	if swap {
		d.GoTo(at)
	}
	if d.Pending != nil {
		d.JumpTo(*d.Pending)
	}
}

// SetBase 换掉槽里的对比基准（BaseBuffer 建好的 HEAD 版本）和它的摘要；nil 为没有（新文件、仓库外、大文件），
// 有摘要没有基准的是超过 MaxDiffBaseBytes 没建（NoBase）。
func (d *Doc) SetBase(base *text.Buffer, sum Sum) {
	d.Base, d.BaseSum = base, sum
	d.NoBase = base == nil && sum.OK
	d.holdGutter()
}

// holdGutter 把槽里的基准交给编辑器。装订线有 DiffBase 才留改动条那 6 px：基准还没读到、仓库里
// 没有基准的（未跟踪、父提交里没有）拿文字自己占位，自己和自己比没有改动条，代码也不会在基准放上时横跳。
// 不和 HEAD 比的（大文件、NoBase、二进制、十六进制）不留这一条。
func (d *Doc) holdGutter() {
	d.diffBase = d.Base
	if d.Base == nil && d.Buf != nil && d.Root != "" && !d.NoBase && !d.Big && !d.Hex && d.Enc != textenc.Binary &&
		d.Buf.Len() <= MaxDiffBaseBytes {
		d.diffBase = d.Buf
	}
}

// ApplyBase 把后台读好的对比基准（Loaded.LoadBase）放上：这次读（gen）过期了（重读、改名重开）、
// 文字没放上（读失败、图片、十六进制）、已经不在等基准的什么都不做并返回 false。标签关掉了也没事：只改它自己。
func (d *Doc) ApplyBase(gen int, base *text.Buffer, sum Sum) bool {
	if !d.Gen.Is(gen) || !d.BasePending || d.Buf == nil {
		return false
	}
	d.BasePending = false
	d.SetBase(base, sum)
	return true
}

// language 是按标题认的语言（手动选了的用选的）；分词由 ged 在画的时候按预算做（大文件也一样）。
func (d *Doc) language() *text.Language {
	if d.Hex {
		return nil // dump 不高亮
	}
	var l *text.Language
	switch d.Lang {
	case "":
		l = highlight.LanguageFor(d.Title)
	case PlainLang:
		return nil
	default:
		l = highlight.LanguageNamed(d.Lang)
	}
	return l
}

// BaseBuffer 把 HEAD 里的版本（git.Blob 读到的原始字节，拿走它）和文件一样解码、建成缓冲区；nil 为没有。可以在后台调用。
func BaseBuffer(data []byte) *text.Buffer { return BaseBufferAs(data, "") }

// BaseBufferAs 和 BaseBuffer 一样，但先按文件的编码 enc 解（解得通才用，不然自动认）：短的 HEAD 版本自己认可能认成别的，
// 手动换的编码也跟着换。
func BaseBufferAs(data []byte, enc textenc.Encoding) *text.Buffer {
	if data == nil {
		return nil
	}
	r := textenc.Decoded{Enc: textenc.Binary}
	if enc != "" && enc != textenc.Unknown && enc != textenc.Binary {
		r = textenc.DecodeWith(data, enc, true, false)
	}
	if r.Broken || r.Enc == textenc.Binary {
		r = textenc.DecodeWith(data, "", true, false)
	}
	if r.Enc == textenc.Binary {
		r.Text = string(data)
	}
	return text.NewBuffer(r.Text)
}

// Sum 是一份原始字节的摘要（长度 + SHA-256），零值是"没有这份"（新文件、仓库外、大文件不读）。
type Sum struct {
	OK   bool
	Len  int
	Hash [sha256.Size]byte
}

// SumOf 是 data 的摘要；nil 为零值。可以在后台调用。
func SumOf(data []byte) Sum {
	if data == nil {
		return Sum{}
	}
	return Sum{OK: true, Len: len(data), Hash: sha256.Sum256(data)}
}

var errBufMismatch = errors.New("mismatch")

// eqWriter 边写边和目标字符串比对，发现第一个不同的字节就立刻停下，避免整篇拷贝。
// 实现 io.StringWriter，让 rope.WriteTo / io.WriteString 零分配直传绳块。
type eqWriter struct {
	want string
	pos  int
}

func (w *eqWriter) Write(p []byte) (int, error) {
	if len(p) > len(w.want)-w.pos || w.want[w.pos:w.pos+len(p)] != string(p) {
		return 0, errBufMismatch
	}
	w.pos += len(p)
	return len(p), nil
}

func (w *eqWriter) WriteString(s string) (int, error) {
	if len(s) > len(w.want)-w.pos || w.want[w.pos:w.pos+len(s)] != s {
		return 0, errBufMismatch
	}
	w.pos += len(s)
	return len(s), nil
}

// bufIs 是缓冲区 b 的文字是不是 s。nil 和空的算一样：新增文件的旧一边、删掉的文件的新一边 git 给 nil，
// 模型里是空缓冲区，不然这种 diff 每次刷新都重建（全文显示时还被拉回最后一处改动）。
// 缓冲区里的换行一律是 \n（每行原来的换行另记着），s 是带着 \r\n / \r 的原文：按每行自己的换行写出来再比，
// 不然 CRLF 的文件永远“变了”，每次刷新都换模型，选中的行、展开状态都丢（M48）。
func bufIs(b *text.Buffer, s string) bool {
	if b == nil {
		return s == ""
	}
	if b.Len() > len(s) { // 写出来只会更长（\n 换成 \r\n）
		return false
	}
	w := eqWriter{want: s}
	if _, err := b.WriteTo(&w); err != nil {
		return false
	}
	return w.pos == len(s)
}

// Stat 是磁盘上文件现在的修改时间和大小。可以在后台调用。
func Stat(abs string) (time.Time, int64, error) {
	fi, err := os.Stat(abs)
	if err != nil {
		return time.Time{}, 0, err
	}
	return fi.ModTime(), fi.Size(), nil
}

// ChangedOnDisk 是磁盘上的文件和上次读 / 写时不一样了。
func (d *Doc) ChangedOnDisk(mtime time.Time, size int64) bool {
	return !mtime.Equal(d.Mtime) || size != d.Size
}

// NeedsOverwrite 是保存前磁盘上的文件已经被别处改过（还没在冲突条里选"保留我的"）。冲突条亮着也算：
// 那时 Mtime 还是上次读 / 写时的，选了"保留我的"（KeepMine）才换成磁盘上的。
func (d *Doc) NeedsOverwrite() bool {
	if d.Mtime.IsZero() {
		return false
	}
	mt, sz, err := Stat(d.Abs)
	return err == nil && (!mt.Equal(d.Mtime) || sz != d.Size)
}

// Write 把缓冲区写回磁盘（保留原来的权限），成功后算已保存。
func (d *Doc) Write() error {
	if !d.Editable() || d.Kind != File {
		return errors.New(i18n.T("这个标签不能保存"))
	}
	return d.write(d.Enc)
}

// ConvertUTF8 把不是 UTF-8 的文件按 UTF-8 重写（只读条和编码菜单里的"转成 UTF-8…"，问过之后），之后可编辑。
func (d *Doc) ConvertUTF8() error {
	if !d.Convertible() {
		return errors.New(i18n.T("这个标签不能保存"))
	}
	if err := d.write(textenc.UTF8); err != nil {
		return err
	}
	d.Enc, d.ForcedEnc, d.Lossy, d.readOnly = textenc.UTF8, "", false, false
	return nil
}

// write 把缓冲区按 enc 编码（换行照原来的）写回 d.Abs，成功后算已保存。
func (d *Doc) write(enc textenc.Encoding) error {
	var b bytes.Buffer
	if _, err := d.Buf.WriteTo(&b); err != nil {
		return err
	}
	data := textenc.Encode(b.String(), enc)
	if data == nil {
		if n := textenc.Unencodable(b.String(), enc); n > 0 {
			return &UnencodableError{Enc: enc, N: n}
		}
		return fmt.Errorf(i18n.T("不能按 %s 保存"), enc.Label())
	}
	mode := d.Mode
	if mode == 0 {
		mode = 0o644
	}
	if err := files.WriteAtomic(d.Abs, data, mode); err != nil { // 不原地截断：写到一半出事原文件还在
		return err
	}
	d.markSaved()
	d.Conflict = false
	if mt, size, err := Stat(d.Abs); err == nil {
		d.Mtime, d.Size = mt, size
	}
	return nil
}

// UnencodableError 是保存时文字里有 N 个字按 Enc 写不进去（老编码，如 Shift_JIS 里的 emoji）：WriteDoc 问要不要转成 UTF-8 保存。
type UnencodableError struct {
	Enc textenc.Encoding
	N   int
}

func (e *UnencodableError) Error() string {
	return i18n.Tn("有 %d 个字 %s 写不了", e.N, e.Enc.Label())
}

// KeepMine 是冲突时选"保留我的"：下次保存直接覆盖，不再问。
func (d *Doc) KeepMine() {
	if mt, size, err := Stat(d.Abs); err == nil {
		d.Mtime, d.Size = mt, size
	}
	d.Conflict = false
}

// IsImage 按扩展名判断是不是能显示的图片。
func IsImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// HumanSize 是 1.5 KB 这样的大小。
func HumanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// diffSides 是 Diff 标签两边显示的文字：和文件一样认编码、解码（GB18030、Shift_JIS…解成看得懂的字，UTF-8 的 BOM 去掉；
// 二进制的原样）。老编码是猜的，两边各猜各的可能不一样（改动多、一边很短时），那样没改的行也会显示成改了：
// 旧的一边按新的那种解得通就跟新的。
func diffSides(old, nw []byte) (string, string) {
	o, n := textenc.DecodeWith(old, "", false, false), textenc.DecodeWith(nw, "", false, false)
	if o.Enc != n.Enc && o.Enc.Legacy() && n.Enc.Legacy() {
		if r := textenc.DecodeWith(old, n.Enc, false, false); !r.Broken && r.Enc == n.Enc {
			o = r
		}
	}
	side := func(r textenc.Decoded, raw []byte) string {
		if r.Enc == textenc.Binary {
			return string(raw)
		}
		return r.Text
	}
	return side(o, old), side(n, nw)
}
