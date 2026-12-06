// Package keys 是快捷键的显示写法（⇧⌘P）和菜单里的写法（Cmd+Shift+P）：命令注册表、快捷键表、弹出菜单共用。
// 只依赖 mygo 的键类型和 i18n，不知道命令和窗口。
package keys

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lemoeade/grove/internal/i18n"
)

var names = map[ui.Key][2]string{ // 菜单快捷键里的名字、显示的符号
	ui.KeyEnter: {"Enter", "↩"}, ui.KeyMinus: {"-", "-"}, ui.KeyComma: {",", ","}, ui.KeyBackslash: {"\\", "\\"},
	ui.KeyLeft: {"Left", "←"}, ui.KeyRight: {"Right", "→"}, ui.KeyUp: {"Up", "↑"}, ui.KeyDown: {"Down", "↓"},
	ui.KeySpace: {"Space", "空格"}, ui.KeyBracketLeft: {"[", "["}, ui.KeyBracketRight: {"]", "]"},
	ui.KeyBackspace: {"Backspace", "⌫"}, ui.KeyEscape: {"Escape", "Esc"},
	ui.KeySlash: {"/", "/"}, ui.KeySemicolon: {";", ";"}, ui.KeyPeriod: {".", "."},
	ui.KeyBackquote: {"`", "`"}, ui.KeyEqual: {"=", "="}, ui.KeyQuote: {"'", "'"},
	// 默认键里没有、自定义（keybindings.json）能用的
	ui.KeyTab: {"Tab", "⇥"}, ui.KeyDelete: {"Delete", "⌦"}, ui.KeyInsert: {"Insert", "Ins"}, ui.KeyHome: {"Home", "↖"},
	ui.KeyEnd: {"End", "↘"}, ui.KeyPageUp: {"PageUp", "⇞"}, ui.KeyPageDown: {"PageDown", "⇟"},
}

// Name 是一个键的名字：display 为真是显示的符号（↩、空格，过 i18n），否则是菜单快捷键里的英文名（Enter、Space）。
func Name(k ui.Key, display bool) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return "F" + strconv.Itoa(int(k-ui.KeyF1)+1)
	}
	n := names[k]
	if display {
		return i18n.T(n[1])
	}
	return n[0]
}

// Label 是 mods+key 显示的写法，按 macOS 的顺序（⌃⌥⇧⌘），如 "⇧⌘P"；key 为 0 是空串。
func Label(mods ui.Modifiers, key ui.Key) string {
	if key == 0 {
		return ""
	}
	var b strings.Builder
	for _, m := range []struct {
		mod  ui.Modifiers
		sign string
	}{{ui.Ctrl, "⌃"}, {ui.Alt, "⌥"}, {ui.Shift, "⇧"}, {ui.Super, "⌘"}} {
		if mods&m.mod != 0 {
			b.WriteString(m.sign)
		}
	}
	b.WriteString(Name(key, true))
	return b.String()
}

// Accel 是 mods+key 在菜单里的写法，如 "Cmd+Alt+L"；key 为 0 是空串。
func Accel(mods ui.Modifiers, key ui.Key) string {
	if key == 0 {
		return ""
	}
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Super, "Cmd"}, {ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, Name(key, false)), "+")
}

// PrimaryMod 返回当前平台的主快捷键修饰键：macOS 是 Super（⌘），其他平台是 Ctrl。
func PrimaryMod() ui.Modifiers { return primaryModFor(runtime.GOOS) }

func primaryModFor(goos string) ui.Modifiers {
	if goos == "darwin" {
		return ui.Super
	}
	return ui.Ctrl
}

// PlatformLabel 按当前平台的习惯显示 mods+key：macOS 与 Label 相同（如 "⇧⌘P"），其他平台用 "+" 连接（如 "Ctrl+Shift+P"）。
func PlatformLabel(mods ui.Modifiers, key ui.Key) string {
	return LabelFor(runtime.GOOS, mods, key)
}

// LabelFor 按指定平台（runtime.GOOS 值）的习惯显示 mods+key；key 为 0 返回空串。
func LabelFor(goos string, mods ui.Modifiers, key ui.Key) string {
	if key == 0 {
		return ""
	}
	if goos == "darwin" {
		return Label(mods, key)
	}
	superName := "Super"
	if goos == "windows" {
		superName = "Win"
	}
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}, {ui.Super, superName}} {
		if mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, Name(key, false)), "+")
}

// Combo 是一个快捷键：修饰键加一个键。
type Combo struct {
	Mods ui.Modifiers
	Key  ui.Key
}
