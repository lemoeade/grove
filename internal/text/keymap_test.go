package text

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// ⌘K 后面跟什么，编辑器和 Diff 各认各的：⌘K ⌘0 折叠只在编辑器里，⌘K ⌥⌘S 暂存只在 Diff 里；改过的键先算，绑到
// NoCommand 的和弦算拿走了；没查到时带 ⌘ 的照自己的意思（NoCommand，交给别处），别的吃掉。等到 ChordWait 就不等了。
func TestKeymap(t *testing.T) {
	stage := Binding{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: ui.Cmd | ui.Alt, ThenKey: ui.KeyS}
	fold := Binding{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: ui.Cmd, ThenKey: ui.Key0}
	gone := []Binding{{Mods: ui.Cmd, Key: ui.KeyK, ThenMods: ui.Cmd | ui.Alt, ThenKey: ui.KeyS}} // 拿走暂存的键
	moved := append([]Binding{{Mods: ui.Ctrl, Key: ui.KeyS, Command: StageChange}}, gone...)
	for _, c := range []struct {
		name     string
		b        Binding
		bindings []Binding
		plain    bool
		want     Command
	}{
		{"Diff 里暂存", stage, nil, false, StageChange},
		{"编辑器里没有暂存", stage, nil, true, NoCommand},
		{"编辑器里折叠", fold, nil, true, FoldAll},
		{"Diff 里没有折叠", fold, nil, false, NoCommand},
		{"拿走了", stage, gone, false, NoCommand},
		{"没有的和弦", Binding{Mods: ui.Cmd, Key: ui.KeyK, ThenKey: ui.KeyZ}, nil, false, ChordDropped},
	} {
		var k Keymap
		if got := k.Lookup(c.b.Mods, c.b.Key, c.bindings, c.plain); got != ChordPending || k.Pending().Key != ui.KeyK {
			t.Errorf("%s：⌘K 查到 %v，在等 %v", c.name, got, k.Pending())
		}
		if got := k.Lookup(0, ui.KeyUnknown, c.bindings, c.plain); got != NoCommand || !k.On {
			t.Errorf("%s：只按修饰键打断了和弦", c.name)
		}
		if got := k.Lookup(c.b.ThenMods, c.b.ThenKey, c.bindings, c.plain); got != c.want || k.On {
			t.Errorf("%s：查到 %v，该是 %v（还在等 %v）", c.name, got, c.want, k.On)
		}
	}
	var k Keymap
	if got := k.Lookup(ui.Ctrl, ui.KeyS, moved, false); got != StageChange {
		t.Errorf("换成 ⌃S 以后查到 %v", got)
	}

	k.Lookup(ui.Cmd, ui.KeyK, nil, false)
	now := time.Now()
	if d := k.Tick(now); d != ChordWait {
		t.Errorf("刚按下要等 %v", d)
	}
	if d := k.Tick(now.Add(ChordWait - time.Second)); d != time.Second || !k.On {
		t.Errorf("还要等 %v", d)
	}
	if d := k.Tick(now.Add(ChordWait)); d != 0 || k.On || k.Pending() != (Binding{}) {
		t.Errorf("过了时候还在等：%v", d)
	}
}
