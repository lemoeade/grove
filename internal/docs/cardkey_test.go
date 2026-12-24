package docs

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
)

// 没有文字的 Diff（图片、子模块、改动已经不在了的）键盘在标签的卡片上：J / K、⌘K ⌥⌘S 这些一样认，和弦等着时
// 状态栏写得出来（Chord），菜单栏先接到第二个键时由 ChordKey 接；编辑器的命令不归它。
func TestCardKey(t *testing.T) {
	d := &Doc{Document: &Document{}}
	var got []text.Command
	run := func(cmd text.Command) bool { got = append(got, cmd); return true }
	press := func(m ui.Modifiers, k ui.Key) bool { return d.CardKey(text.Binding{Mods: m, Key: k}, nil, run) }

	walk := []text.Binding{{Key: ui.KeyJ, Command: text.NextHunk}}
	if !d.CardKey(walk[0], walk, run) || press(0, ui.KeyX) || press(ui.Cmd, ui.KeyD) {
		t.Error("该接 J，不接 X 和 ⌘D")
	}
	if !press(ui.Cmd, ui.KeyK) || d.Chord().Key != ui.KeyK || !press(ui.Cmd|ui.Alt, ui.KeyS) || d.Chord() != (text.Binding{}) {
		t.Errorf("⌘K ⌥⌘S 没走完，还在等 %v", d.Chord())
	}
	press(ui.Cmd, ui.KeyK)
	if !d.ChordKey(text.Binding{Mods: ui.Cmd, Key: ui.KeyN}) || d.Chord() != (text.Binding{}) || d.ChordKey(text.Binding{Mods: ui.Cmd, Key: ui.KeyN}) {
		t.Error("⌘K 后面菜单栏接到的 ⌘N 该给它，只给一次")
	}
	press(ui.Cmd, ui.KeyK)
	if d.ChordKey(text.Binding{Mods: ui.Cmd, Key: ui.KeyP}) || d.Chord() != (text.Binding{}) {
		t.Error("没有 ⌘K ⌘P：交回去，也不等了")
	}
	if want := []text.Command{text.NextHunk, text.StageChange, text.UnstageChange}; !slices.Equal(got, want) {
		t.Errorf("做了 %v，该是 %v", got, want)
	}
}
