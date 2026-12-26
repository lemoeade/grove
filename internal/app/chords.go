package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/keys"
	"github.com/lemoeade/grove/internal/text"
)

// 窗口上命令的组合键（Command.Chord：⌘K Z 禅模式、⌘K ⌘W 关闭全部……）。⌘K 在编辑器和 Diff 里也是它们自己的和弦（⌘K ⌘L）的第一下，
// 由它们接、记着；第二下先问窗口（Style.Chord、chordSecond），不是窗口的再归它们。键盘在别处时第一下没人接，到 RunKey 里记在窗口上
// （keyboard.chord）。键盘在终端里时 ⌘K 是清屏，和 VS Code 一样没有这些组合键。

// keyboard 是窗口的键盘状态。
type keyboard struct {
	focus focusState  // 还没被界面拿走的焦点请求和它什么时候说的（focus.go）
	chord text.Keymap // 按了一半的组合键（⌘K Z 的 ⌘K），第一下没有被编辑器、Diff 接走时记在这里
}

// afterK 是 ⌘K 后面接 mods+key。第二下不能是系统菜单项的键（⌘Q、⌘H、⌘X……）：它们不经过 RunKey，VS Code 的 ⌘K ⌘Q 在这里会真的退出。
func afterK(mods ui.Modifiers, key ui.Key) text.Binding {
	return text.Binding{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: mods, ThenKey: key}
}

// chordLabel 是组合键的显示写法（"⌘K ⌘W"）。
func chordLabel(b text.Binding) string {
	return keys.Label(b.Mods, b.Key) + " " + keys.Label(b.ThenMods, b.ThenKey)
}

// hasChord 是命令 c 的组合键还在：自己改过键的没有了。
func hasChord(c *Command) bool { return c.Chord.Key != 0 && !c.Custom }

// chordCommand 是先按 first、再按 then（只看 Mods 和 Key）对应的窗口命令；没有是 nil。
func chordCommand(first, then text.Binding) *Command {
	for _, c := range Commands {
		if hasChord(c) && c.Chord.Mods == first.Mods && c.Chord.Key == first.Key && c.Chord.ThenMods == then.Mods && c.Chord.ThenKey == then.Key {
			return c
		}
	}
	return nil
}

// chordFirst 在 mods+key 是组合键的第一下时记下它、等第二下，返回接了没有。
func (a *App) chordFirst(mods ui.Modifiers, key ui.Key) bool {
	for _, c := range Commands {
		if hasChord(c) && c.Chord.Mods == mods && c.Chord.Key == key {
			a.W.kbd.chord.Begin(text.Binding{Mods: mods, Key: key})
			a.W.Changed()
			return true
		}
	}
	return false
}

// chordSecond 在等着第二下时把 mods+key 接上去，返回接了没有。接上是窗口命令的做它，不管第一下是窗口还是编辑器记的（菜单先于编辑器收到
// ⌘W）；窗口等着而接不上的不等了，带 ⌘ / ⌃ 的照它自己的意思算，别的吃掉，和编辑器的和弦一个规矩（text.Keymap）。
func (a *App) chordSecond(mods ui.Modifiers, key ui.Key) bool {
	then := text.Binding{Mods: mods, Key: key}
	if first := a.W.kbd.chord.Pending(); first.Key != 0 {
		a.W.kbd.chord.Cancel()
		a.W.Changed()
		if c := chordCommand(first, then); c != nil {
			a.run(c)
			return true
		}
		return mods&(ui.Super|ui.Ctrl) == 0
	}
	if d := a.Ed().CurrentDoc(); d != nil {
		if c := chordCommand(d.Chord(), then); c != nil && d.CancelChord() {
			a.run(c)
			return true
		}
	}
	return false
}

// RunChord 做先按 first、再按 then 的窗口命令，返回有没有：编辑器、Diff 按了 ⌘K 以后，第二下先来问（它们自己已经不等了）。
func (em EdMod) RunChord(first, then text.Binding) bool {
	c := chordCommand(first, then)
	if c != nil {
		em.a.run(c)
	}
	return c != nil
}

// Chord 是窗口正等着第二下的那个组合键的第一下；没在等时 Key 为 0。
func (wi WinMod) Chord() text.Binding { return wi.a.W.kbd.chord.Pending() }

// ChordTick 等窗口的组合键的第二下等到 now；返回还要等多久（0 是没在等）。
func (wi WinMod) ChordTick(now time.Time) time.Duration { return wi.a.W.kbd.chord.Tick(now) }

// ChordSeconds 是第一下 first 后面能接的第二下（窗口的命令）。
func (wi WinMod) ChordSeconds(first text.Binding) (out []keys.Combo) {
	for _, c := range Commands {
		if hasChord(c) && c.Chord.Mods == first.Mods && c.Chord.Key == first.Key {
			out = append(out, keys.Combo{Mods: c.Chord.ThenMods, Key: c.Chord.ThenKey})
		}
	}
	return out
}
