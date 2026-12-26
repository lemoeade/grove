package text

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// ChordWait 是按了和弦的第一个键以后等第二个键的时长（和 VS Code 一样）。
const ChordWait = 5 * time.Second

// 和弦的第一个键、和弦没查到：Keymap.Lookup 返回的假命令（键吃掉，什么都不做）。
const (
	ChordPending Command = 0xFFFF - iota
	ChordDropped
)

// Keymap 查键位表，记着按了一半的和弦（⌘K ⌘L 这种）。单栏编辑器、Diff（internal/ged）和没有文字的 Diff 的卡片（docs.Doc.CardKey）用。
type Keymap struct {
	Chord Binding // 按了和弦的第一个键（On 时）
	On    bool
	since time.Time // 从哪一刻起等的；零值是还没开始算（下一次 Tick 时算）
}

// Lookup 是 mods+key 对应的命令。改过的键（bindings）先查，绑到 NoCommand 的键算拿走了，没改的按默认键；plain 是单栏编辑器，
// 不是 Diff：和弦两边各认各的（ForDiff）。和弦的第一个键只是记下来（返回 ChordPending），下一个键和它一起查。查不到时，带 ⌘ / ⌃ 的
// 照它自己的意思算（⌘K 以后按 ⌘S 还是保存），别的吃掉（ChordDropped，不打成字）。
func (k *Keymap) Lookup(mods ui.Modifiers, key ui.Key, bindings []Binding, plain bool) Command {
	if key == ui.KeyUnknown { // 只按了修饰键
		return NoCommand
	}
	if k.On {
		k.On = false
		if cmd := k.Second(mods, key, bindings, plain); cmd != NoCommand {
			return cmd
		}
		if mods&(ui.Super|ui.Ctrl) == 0 {
			return ChordDropped
		}
	}
	prefix := false
	for _, list := range [...][]Binding{bindings, DefaultBindings()} {
		for _, b := range list {
			if b.Mods != mods || b.Key != key {
				continue
			}
			if b.ThenKey == 0 {
				return b.Command
			}
			prefix = prefix || ForDiff(b.Command) != plain
		}
	}
	if prefix {
		k.Begin(Binding{Mods: mods, Key: key})
		return ChordPending
	}
	return NoCommand
}

// Begin 记下和弦的第一个键 b，从下一次 Tick 起算等第二个的时间。
func (k *Keymap) Begin(b Binding) { k.Chord, k.On, k.since = b, true, time.Time{} }

// Second 是和弦的第一个键后面接 mods+key 是哪个命令；没有这个和弦是 NoCommand。
func (k *Keymap) Second(mods ui.Modifiers, key ui.Key, bindings []Binding, plain bool) Command {
	for _, list := range [...][]Binding{bindings, DefaultBindings()} {
		for _, b := range list {
			if b.ThenKey != 0 && b.Mods == k.Chord.Mods && b.Key == k.Chord.Key && b.ThenMods == mods && b.ThenKey == key {
				if ForDiff(b.Command) == plain {
					return NoCommand
				}
				return b.Command
			}
		}
	}
	return NoCommand
}

// Tick 等到 ChordWait 就不等了；返回还要等多久（0 是没在等）。
func (k *Keymap) Tick(now time.Time) time.Duration {
	if !k.On {
		return 0
	}
	if k.since.IsZero() {
		k.since = now
	}
	if wait := ChordWait - now.Sub(k.since); wait > 0 {
		return wait
	}
	k.Cancel()
	return 0
}

// Cancel 丢掉按了一半的和弦：第一个键以后点了、打了字、焦点走了，下一个键照它自己的意思算。
func (k *Keymap) Cancel() { k.On = false }

// Pending 是正等着第二个键的那个和弦的第一个键；没在等时 Key 为 0。
func (k *Keymap) Pending() Binding {
	if !k.On {
		return Binding{}
	}
	return k.Chord
}
