package text

import (
	"sync"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 这里是 Grove 自己的文字模型数据类型。字段和 mygo editor 包里的同名类型一个不差（下面 mygoSame 里的转换
// 编译得过就是证明，底层类型一样、内存布局也一样），所以交给底下的 mygo 时直接转换，切片原样交过去不复制。
// 只有缓冲区（buffer.go）和这个包里的函数做这种转换；app、ui、docs、ged 都只见这里的类型。

// Pos 是文字里的一处：行（从 0 起）和行首起的字节列。
type Pos struct{ Line, Col int }

// Less 是 p 在 q 前面。
func (p Pos) Less(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Col < q.Col }

// Selection 是一段选择：Anchor 是起点那头，Head 是光标那头（相等时是一个光标）。
type Selection struct{ Anchor, Head int }

// Start、End 是选择的前后两头。
func (s Selection) Start() int { return min(s.Anchor, s.Head) }
func (s Selection) End() int   { return max(s.Anchor, s.Head) }

// Empty 是没有选中字（只是个光标）。
func (s Selection) Empty() bool { return s.Anchor == s.Head }

// Edit 把字节 [Start, End) 换成 Text。
type Edit struct {
	Start, End int
	Text       string
}

// DiffHunk 是一处改动：旧的 [OldStart, OldEnd) 行换成了新的 [NewStart, NewEnd) 行（从 0 起）。
type DiffHunk struct {
	OldStart, OldEnd, NewStart, NewEnd int
}

// DiffLineRange 是某一边的 [Start, End] 行（含两头，从 0 起）。
type DiffLineRange struct {
	Side       DiffSide
	Start, End int
}

// Diagnostic 是文字 [Start, End) 处的一个问题：编辑器画波浪线，悬停和滚动条上也有。
type Diagnostic struct {
	Start, End int
	Severity   Severity
	Message    string
	Source     string
}

// CompletionRequest 要 Version 那一版文字 Offset 处的补全：Prefix 是光标前那个词（接着打字时按它筛）。
type CompletionRequest struct {
	Offset   int
	Prefix   string
	Version  uint64
	Explicit bool // 按 ⌃Space 要的，不是打字带出来的
}

// Completion 是补全列表里的一项。
type Completion struct {
	// Label 显示在列表里，打的前缀和它比。
	Label string
	// Detail 淡淡地跟在后面（类型、签名）。
	Detail string
	Kind   CompletionKind
	// Insert 换掉光标前的词，空时用 Label。
	Insert string
	// Snippet 插入一个片段模板，盖过 Insert 和 Label。
	Snippet *Snippet
	// Documentation 是选中这一项时旁边显示的说明。
	Documentation string
	// FilterText 有的话拿它代替 Label 来筛。
	FilterText string
}

// HoverRequest 问 Version 那一版文字 Offset 处（指针下或光标处）该显示什么。
type HoverRequest struct {
	Offset  int
	Version uint64
}

// Inlay 是显示在行里、但不是文字一部分的字（类型、参数名的提示）：在 Offset 处，淡色。
type Inlay struct {
	Offset int
	Text   string
	// Trailing 是放在行尾的字（诊断、追溯）：光标停在它前面，选到行尾也不包括它。
	Trailing bool
	// Ellipsis 非空时，行尾的字超出这一行剩下的地方就截短、补上它，不折行。
	Ellipsis string
}

// Binding 是一个键对应的编辑命令：Mods+Key，ThenKey 不为空时再接 ThenMods+ThenKey（像 ⌘K ⌘0 这样的和弦）。
// 绑到 NoCommand 的键算从编辑器拿走。
type Binding struct {
	Mods     ui.Modifiers
	Key      ui.Key
	ThenMods ui.Modifiers
	ThenKey  ui.Key
	Command  Command
}

// mygoSame 只为编译期检查：每个类型都能和 mygo 的同名类型互相转换（字段名、类型、顺序都一样）。
// 哪天 mygo 改了字段，这里编译不过，转换（mygoEdits 这些）就不会悄悄错位。
var _ = func() {
	_ = editor.Pos(Pos{})
	_ = editor.Selection(Selection{})
	_ = editor.Edit(Edit{})
	_ = editor.DiffHunk(DiffHunk{})
	_ = editor.DiffLineRange(DiffLineRange{})
	_ = editor.Diagnostic(Diagnostic{})
	_ = editor.CompletionRequest(CompletionRequest{})
	_ = editor.Completion(Completion{})
	_ = editor.HoverRequest(HoverRequest{})
	_ = editor.Inlay(Inlay{})
	_ = editor.Binding(Binding{})
}

// castSlice 把元素类型可互相转换（底层类型一样）的切片原样换个元素类型，不复制。只用在 mygoSame 里查过的类型上。
func castSlice[To, From any](s []From) []To {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice((*To)(unsafe.Pointer(unsafe.SliceData(s))), len(s))
}

// mygoEdits 是交给 mygo 缓冲区的那份改动（同一块内存）。
func mygoEdits(es []Edit) []editor.Edit { return castSlice[editor.Edit](es) }

// DefaultBindings 是编辑器默认的快捷键（整个进程一份，别改它）。
var DefaultBindings = sync.OnceValue(func() []Binding {
	return castSlice[Binding](editor.DefaultBindings())
})

// CommandName 是编辑命令的英文名（"toggleComment" 这类），CommandNamed 反过来。
func CommandName(c Command) string { return c.String() }
