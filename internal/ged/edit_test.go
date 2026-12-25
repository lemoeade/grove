package ged

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

func TestAfter(t *testing.T) {
	for _, c := range []struct {
		p    pos
		text string
		want pos
	}{
		{pos{2, 3}, "ab", pos{2, 5}},
		{pos{2, 3}, "a\nbc", pos{3, 2}},
		{pos{0, 0}, "\n\n", pos{2, 0}},
		{pos{1, 4}, "", pos{1, 4}},
		{pos{0, 1}, "你", pos{0, 4}},
	} {
		if got := after(c.p, c.text); got != c.want {
			t.Errorf("after(%v, %q) = %v，应为 %v", c.p, c.text, got, c.want)
		}
	}
}

// 撤销、重做后光标放到变了的那段末尾。
func TestChangedEnd(t *testing.T) {
	for _, c := range []struct {
		name        string
		before, now []string
		want        pos
	}{
		{"行尾打的字撤掉", []string{"a", "return 100", "}"}, []string{"a", "return 1", "}"}, pos{1, 8}},
		{"重做回来", []string{"a", "return 1", "}"}, []string{"a", "return 100", "}"}, pos{1, 10}},
		{"行中间加字", []string{"foo()"}, []string{"foo(x, y)"}, pos{0, 8}},
		{"整行删掉", []string{"a", "b", "c"}, []string{"a", "c"}, pos{1, 0}},
		{"加一行", []string{"a", "c"}, []string{"a", "b", "c"}, pos{1, 1}},
		{"汉字不切半", []string{"你好"}, []string{"你们好"}, pos{0, 6}},
		{"全删空", []string{"x"}, []string{""}, pos{0, 0}},
	} {
		b := text.NewBuffer(strings.Join(c.before, "\n"))
		was := b.Snapshot()
		b.Set(strings.Join(c.now, "\n"))
		es := b.Snapshot().Since(was)
		if got := changedEnd(b.Snapshot(), es[len(es)-1]); got != c.want {
			t.Errorf("%s：changedEnd = %v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestWordMoves(t *testing.T) {
	d := NewDiff()
	d.lines[1] = []string{"\treturn fmt.Errorf(x)  // 注释", "next"}
	line := d.lines[1][0]
	at := func(s string) int { // s 在第一行第一次出现的字节位置
		for i := range len(line) - len(s) + 1 {
			if line[i:i+len(s)] == s {
				return i
			}
		}
		t.Fatalf("没有 %q", s)
		return 0
	}
	// 从 return 开头往右：return 尾、fmt 尾（跳过空格）、“.” 尾、Errorf 尾
	p := pos{0, 1}
	for _, want := range []int{at("return") + 6, at("fmt") + 3, at(".") + 1, at("Errorf") + 6} {
		if p = d.wordRight(p, false); p.off != want {
			t.Fatalf("⌥→ 到了 %d，应为 %d", p.off, want)
		}
	}
	if got := d.wordRight(pos{0, len(line)}, false); got != (pos{1, 0}) {
		t.Errorf("行尾 ⌥→ 该到下一行行首：%v", got)
	}
	if got := d.wordLeft(pos{0, at("fmt") + 2}, false); got != (pos{0, at("fmt")}) {
		t.Errorf("词中间 ⌥← 到词头：%v", got)
	}
	if got := d.wordLeft(pos{0, at("return")}, false); got != (pos{0, 0}) {
		t.Errorf("缩进后 ⌥← 到行首：%v", got)
	}
	if got := d.wordLeft(pos{0, at("//")}, false); got.off >= at("//") || got.off < at(")") {
		t.Errorf("跳过空白：%v", got)
	}
	if got := d.wordLeft(pos{1, 0}, false); got != (pos{0, len(line)}) {
		t.Errorf("行首 ⌥← 该到上一行行尾：%v", got)
	}
}

// 折叠条后面写的是下面那处改动在旧的一边的哪一行：改的、删的是它自己那行，加的是插在前一行后面。
func TestChangeAfter(t *testing.T) {
	var old []string
	for i := range 20 {
		old = append(old, string(rune('a'+i)))
	}
	d := NewDiff()
	changed := append([]string{}, old...)
	changed[10] = "改"
	d.lines = [2][]string{old, changed}
	d.aligned = linediff.Align(old, changed)
	d.refold()
	if d.rows[0].Kind != Fold || ChangeAfter(d.rows, 0) != 10 {
		t.Fatalf("改了第 10 行：%v → %d", d.rows[0], ChangeAfter(d.rows, 0))
	}
	if last := len(d.rows) - 1; d.rows[last].Kind != Fold || ChangeAfter(d.rows, last) != -1 {
		t.Errorf("最后一段后面没有改动了：%d", ChangeAfter(d.rows, last))
	}
	added := append(append(append([]string{}, old[:10]...), "加"), old[10:]...)
	d.lines = [2][]string{old, added}
	d.aligned = linediff.Align(old, added)
	d.refold()
	if got := ChangeAfter(d.rows, 0); got != 10 {
		t.Errorf("第 9 行后面加了一行：%d", got)
	}
}

// 三击最后一行不越界 panic，正确选中整行（覆盖单行、多行、空文件）。
func TestTripleClickLastLine(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	for _, src := range []string{"only", "first\nlast", ""} {
		buf := text.NewBuffer(src)
		d := NewEditor()
		d.SetBuffer(buf, editor.LanguageFor("a.txt"))
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf}
		tt := mounted(d, func() Style { return st }, 400, 200)
		tt.Frame()
		g := d.geomNow(&st)
		last := len(d.lines[1]) - 1
		ev := InputEvent{
			Kind:   InputPointerDown,
			Button: 0,
			Clicks: 3,
			X:      g.paneX[1] + g.textX + 2,
			Y:      float32(last)*g.lh + g.lh/2,
		}
		if !d.input(ev, &st) {
			t.Fatalf("%q：三击未处理", src)
		}
		wantEnd := pos{last, len(d.lines[1][last])}
		if d.sel.a != (pos{last, 0}) || d.sel.b != wantEnd {
			t.Errorf("%q：三击选区 = %v..%v，要 %v..%v", src, d.sel.a, d.sel.b, pos{last, 0}, wantEnd)
		}
	}
}

// ⇧ 点从光标选到点的地方（还没选字时也是），再 ⇧ 点起点不动；没点过的视图里 ⇧ 点就是点一下。
func TestShiftClick(t *testing.T) {
	buf := text.NewBuffer("hello world\nsecond line")
	d := NewEditor()
	d.SetBuffer(buf, nil)
	st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf}
	tt := mounted(d, func() Style { return st }, 400, 200)
	tt.Frame()
	g := d.geomNow(&st)
	click := func(mods wui.Modifiers, line, off int) {
		x := d.cache.line(1, line, &st).l.Caret(off).X
		d.input(InputEvent{Kind: InputPointerDown, Clicks: 1, Mods: mods, X: g.paneX[1] + g.textX + x + 1, Y: (float32(line) + 0.5) * g.lh}, &st)
		d.input(InputEvent{Kind: InputPointerUp, Clicks: 1}, &st)
	}
	click(wui.Shift, 1, 2)
	if want := (selection{side: 1, a: pos{1, 2}, b: pos{1, 2}}); d.sel != want {
		t.Errorf("没点过就 ⇧ 点：%v，要 %v", d.sel, want)
	}
	click(0, 0, 6)
	for _, p := range []pos{{1, 3}, {0, 2}} {
		click(wui.Shift, p.line, p.off)
		if want := (selection{side: 1, a: pos{0, 6}, b: p}); d.sel != want {
			t.Errorf("⇧ 点 %v：%v，要 %v", p, d.sel, want)
		}
	}
}

// 光标按看得见的字走、删：一家人的 emoji、带肤色的、旗帜、带变体选择符的、字母加组合记号都是一个字，光标不停在中间；
// 退格把 emoji 整个删掉，组合记号一个个删（和 VS Code 一样）。
func TestWholeCharacters(t *testing.T) {
	g := geom{h: 400, lh: 20}
	for _, c := range []struct{ name, char, back string }{
		{"家庭", "👨‍👩‍👧", ""},
		{"肤色", "👍🏽", ""},
		{"旗帜", "🇨🇳", ""},
		{"红心", "❤️", ""},
		{"组合记号", "é", "e"},
		{"汉字", "字", ""},
	} {
		for _, k := range []struct {
			cmd      editor.Command
			in, want string
		}{
			{editor.MoveRight, "a|" + c.char + "b", "a" + c.char + "|b"},
			{editor.MoveLeft, "a" + c.char + "|b", "a|" + c.char + "b"},
			{editor.Delete, "a|" + c.char + "b", "a|b"},
			{editor.Backspace, "a" + c.char + "|b", "a" + c.back + "|b"},
			{editor.Transpose, "a" + c.char + "|", c.char + "a|"},
			{editor.Transpose, "x\n" + c.char + "|", "x\n" + c.char + "|"},
		} {
			d, s := editState(t, k.in, "a.txt")
			d.runEdit(k.cmd, d.sel.b, g, s)
			if got := editText(d); got != k.want {
				t.Errorf("%s，命令 %v：%q 得到 %q，要 %q", c.name, k.cmd, k.in, got, k.want)
			}
		}
	}
	d, s := editState(t, "🇨🇳🇯🇵|", "a.txt")
	if d.runEdit(editor.Backspace, d.sel.b, g, s); editText(d) != "🇨🇳|" {
		t.Errorf("两面旗删一面：%q", editText(d))
	}
	d, s = editState(t, "un cafés| x", "a.txt")
	if d.runEdit(editor.DeleteWordLeft, d.sel.b, g, s); editText(d) != "un | x" {
		t.Errorf("带组合记号的词：%q", editText(d))
	}
}
