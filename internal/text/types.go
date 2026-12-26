package text

import (
	"slices"
	"sync"
	"unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 这里是 Grove 自己的文字模型数据类型。底下的 mygo 缓冲区也用到的三种（Pos、Edit、Binding）字段和 mygo editor 包里的
// 同名类型一个不差（下面 mygoSame 里的转换编译得过就是证明，内存布局也一样），交过去时直接转换，切片不复制。
// 只有缓冲区（buffer.go）和这个包里的函数做这种转换；app、ui、docs、ged 都只见这里的类型。

// Pos 是文字里的一处：行（从 0 起）和行首起的字节列。
type Pos struct{ Line, Col int }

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

// Inlay 是显示在行里、但不是文字一部分的字（行尾的追溯）：在 Offset 处，淡色。
type Inlay struct {
	Offset int
	Text   string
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

// mygoSame 只为编译期检查：要直接转换的类型和 mygo 的同名类型底层一样（字段名、类型、顺序都一样）。
// 哪天 mygo 改了字段，这里编译不过，转换（mygoEdits 这些）就不会悄悄错位。
var _ = func() {
	_ = editor.Pos(Pos{})
	_ = editor.Edit(Edit{})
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
	return slices.Concat(codeFirst, castSlice[Binding](editor.DefaultBindings()), codeBindings, changeBindings)
})

// codeFirst 和 codeBindings 是 VS Code 在 macOS 上有、mygo 的默认键里没有的：前一份排在 mygo 的前面，菜单和命令面板里写的是它
// （⌥⇧A，不是 ⌘K ⌘/），后一份只是多一个键。
var (
	codeFirst = []Binding{
		{Mods: ui.Alt | ui.Shift, Key: ui.KeyA, Command: ToggleBlockComment},
	}
	codeBindings = []Binding{
		{Mods: ui.Alt | ui.Shift, Key: ui.KeyI, Command: SplitSelectionIntoLines},
		{Mods: ui.Ctrl | ui.Shift | ui.Cmd, Key: ui.KeyRight, Command: SelectLarger},
		{Mods: ui.Ctrl | ui.Shift | ui.Cmd, Key: ui.KeyLeft, Command: SelectSmaller},
		{Key: ui.KeyF3, Command: FindNext}, {Mods: ui.Shift, Key: ui.KeyF3, Command: FindPrevious},
		{Mods: ui.Alt, Key: ui.KeyF5, Command: NextHunk}, {Mods: ui.Alt | ui.Shift, Key: ui.KeyF5, Command: PreviousHunk},
		{Mods: ui.Alt, Key: ui.KeyF3, Command: NextHunk}, {Mods: ui.Alt | ui.Shift, Key: ui.KeyF3, Command: PreviousHunk},
	}
)

// CommandName 是编辑命令的英文名（"toggleComment" 这类），CommandNamed 反过来。
func CommandName(c Command) string {
	switch c {
	case StageChange:
		return "stageChange"
	case UnstageChange:
		return "unstageChange"
	case DiscardChange:
		return "discardChange"
	}
	return c.String()
}

// Grove 自己加的编辑命令，只在 Diff 里认：暂存、取消暂存、丢弃选中的行或当前那处改动。号码离 mygo 的远远的。
const (
	StageChange Command = 0xF000 + iota
	UnstageChange
	DiscardChange
)

// ForDiff 是只在 Diff 里认的命令。
func ForDiff(c Command) bool { return c >= StageChange && c <= DiscardChange }

// changeBindings 是它们的键，和 VS Code 的一样。
var changeBindings = []Binding{
	{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: ui.Alt | ui.Cmd, ThenKey: ui.KeyS, Command: StageChange},
	{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: ui.Cmd, ThenKey: ui.KeyN, Command: UnstageChange},
	{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: ui.Cmd, ThenKey: ui.KeyR, Command: DiscardChange},
}
