package ged

import wui "github.com/egoist/mygo/ui"

// InputKind 是一个输入的种类。
type InputKind uint8

const (
	InputKeyDown InputKind = iota + 1
	InputText              // 打了字（Text）
	InputCompose           // 输入法拼着的字（Text，光标在 Caret；空的是不拼了）
	InputCommand           // 编辑菜单的命令（Text 是 "copy"、"paste"……）
	InputPointerDown
	InputPointerMove
	InputPointerUp
	InputScroll
)

// InputEvent 是视图收到的一个输入。mygo 1.0 按键盘、指针、滚轮、输入法分开几种回调，没有一个类型装得下全部
// （ui.InputEvent 没有滚动的量、没有指针挪动），这里合成一种，Style.Intercept / Keys 和各处的 input 都照它写。
type InputEvent struct {
	Kind     InputKind
	Key      wui.Key
	Physical wui.Key // 键盘上那个位置的键：键盘布局打不出 Key 时按它认
	Code     wui.KeyCode
	Mods     wui.Modifiers
	Repeat   bool
	Text     string
	Caret    int     // InputCompose：光标在拼着的字里第几个字（rune）前
	X, Y     float32 // 指针在视图里哪（本地坐标）
	DX, DY   float32 // InputScroll：滚多远
	Precise  bool    // InputScroll：触控板（一点点地来），不是滚轮一格
	Button   int     // 0 主键、1 右键、2 中键
	Clicks   int
	Canceled bool // InputPointerUp：系统收走了这次按下（不是松开）
}
