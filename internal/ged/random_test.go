package ged

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// 单栏编辑器里一个接一个随便做命令、打字（带着接着写记号、补标签、挪缩进）、复制剪切粘贴、拖字、放几个光标、折叠：
// 每步以后显示的行就是缓冲区的行，光标都在行里、不落在字中间、互不重叠，不是主光标的也不留在藏着的行里；
// 最后一直撤销回到最初的字，再一直重做回到撤销前的字。
func TestRandomCommands(t *testing.T) {
	cmds := []editor.Command{editor.SelectNext, editor.SelectAllMatches, editor.AddCursorAbove, editor.AddCursorBelow, editor.SplitSelectionIntoLines,
		editor.SelectLarger, editor.SelectSmaller, editor.UndoSelection, editor.DuplicateSelection, editor.ToggleFold, editor.FoldAll, editor.FoldSelection}
	for c := editor.Command(1); c < 400; c++ {
		if cursorCmd(c) || blockCmd(c) || mutating(c) {
			cmds = append(cmds, c)
		}
	}
	bits := []string{"\t", "  ", "{", "}", "(", ")", "foo", "Bar", "e\u0301", "👩‍👩‍👧", "中文", " ", "//", `"`, "[", "]", "<div>", "</p>", "- ", "1. ", "> ", "/* ", " * ", "*/", "else", "case x:", "end"}
	typed := []string{"x", "\n", "(", "}", `"`, "中", "👍🏽", "\t", "a\nb", "e\u0301", "a\rb", ">", "/", ":", "e", " "}
	now := "" // 正在做的那一步，崩了也看得到
	defer func() {
		if e := recover(); e != nil {
			t.Log(now)
			panic(e)
		}
	}()
	for seed := range uint64(600) {
		r := rand.New(rand.NewPCG(seed, 11))
		ls := make([]string, 1+r.IntN(14))
		for i := range ls {
			for range r.IntN(5) {
				ls[i] += bits[r.IntN(len(bits))]
			}
		}
		src := strings.Join(ls, "\n")
		buf, lang := text.NewBuffer(src), editor.LanguageFor([]string{"a.go", "a.txt", "a.py", "a.md", "a.html", "a.tsx", "a.rb"}[r.IntN(7)])
		clip := text.Copied{Text: "x"}
		s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Wrap: r.IntN(3) == 0,
			Copy: func(c text.Copied) { clip = c }, Paste: func() text.Copied { return clip }}
		s.Continue, s.CloseTags, s.PasteIndent = true, true, true
		d := NewEditor()
		tt := mounted(d, func() Style { d.SetBuffer(buf, lang); return s }, 300, 200)
		d.PlaceCaret(0, 0) // ui 一打开就放
		tt.Frame()
		for step := range 40 {
			g, did := d.geomNow(&s), ""
			before := fmt.Sprintf("%q %v 折着 %v", buf, d.Selections(), d.Folded())
			now = fmt.Sprintf("seed %d 第 %d 步以前 %s，剪贴板 %+v", seed, step, before, clip)
			switch r.IntN(10) {
			case 0:
				var rs []Range
				for range 1 + r.IntN(4) {
					l := r.IntN(len(d.lines[1]))
					a := Range{AL: l, AO: r.IntN(len(d.lines[1][l]) + 1)}
					if a.BL, a.BO = a.AL, a.AO; r.IntN(2) == 0 {
						a.BL = r.IntN(len(d.lines[1]))
						a.BO = r.IntN(len(d.lines[1][a.BL]) + 1)
					}
					rs = append(rs, a)
				}
				did = fmt.Sprint("放光标 ", rs)
				d.SetSelections(rs, true)
			case 1, 2:
				ch := typed[r.IntN(len(typed))]
				did = fmt.Sprintf("打 %q", ch)
				d.editInput(InputEvent{Kind: InputText, Text: ch}, g, &s)
			case 3:
				did = []string{"copy", "cut", "paste", "paste"}[r.IntN(4)]
				d.editInput(InputEvent{Kind: InputCommand, Text: did}, g, &s)
			case 4: // 别处一次改几处（格式化、重命名）
				var es []text.Edit
				for at := 0; len(es) < 4; {
					a := runeFloor(buf.String(), at+r.IntN(12))
					b := runeFloor(buf.String(), a+r.IntN(3)*r.IntN(6))
					if a < at || a > buf.Len() || b < a {
						break
					}
					es = append(es, text.Edit{Start: a, End: b, Text: strings.Repeat(typed[r.IntN(len(typed))], r.IntN(3))})
					if at = b + 1; at > buf.Len() {
						break
					}
				}
				did = fmt.Sprintf("别处改了 %+v", es)
				buf.Edit(es...)
				d.SetBuffer(buf, lang)
			case 5: // 选中的字拖到别处，或者别的应用拖来的字
				l := r.IntN(len(d.lines[1]))
				to := d.clampPos(pos{l, r.IntN(len(d.lines[1][l]) + 1)})
				a, b := d.sel.span()
				if d.sel.empty() || len(d.extra) > 0 {
					did = fmt.Sprint("拖来一段字放到 ", to)
					d.take(to, typed[r.IntN(len(typed))], nil)
				} else if to.less(a) || b.less(to) { // 放回自己里面放不下（carryAim）
					cp := r.IntN(2) == 0
					did = fmt.Sprint("拖到 ", to, " 复制 ", cp)
					d.carry, d.land = carry{armed: true, on: true, copy: cp, over: d}, landAt{on: true, p: to}
					d.letGo()
				}
			default:
				cmd := cmds[r.IntN(len(cmds))]
				did = fmt.Sprint("命令 ", cmd)
				d.exec(cmd, d.sel.b, g, &s)
			}
			bad := ""
			if !slices.Equal(d.lines[1], text.Lines(buf)) {
				bad = "行和缓冲区不一样"
			}
			for i, c := range d.snapSel() {
				if d.clampPos(c.a) != c.a || d.clampPos(c.b) != c.b {
					bad = "光标不在行里、在字中间"
				}
				if _, hid := d.fold.hiddenBy(c.b.line); hid && i < len(d.extra) {
					bad = "光标在藏着的行里"
				}
			}
			if all, _ := d.cursors(); len(all) != len(d.extra)+1 {
				bad = "光标重叠了"
			}
			if bad != "" {
				t.Fatalf("seed %d 第 %d 步 %s：%s\n%s\n%q %v 折着 %v", seed, step, did, bad, before, buf, d.Selections(), d.Folded())
			}
			tt.Frame()
		}
		all := func(cmd editor.Command, more func() bool) string {
			for n := 0; more(); n++ {
				if n > 1000 {
					t.Fatalf("seed %d %v 做不完", seed, cmd)
				}
				d.exec(cmd, d.sel.b, d.geomNow(&s), &s)
			}
			return buf.String()
		}
		end := all(editor.Redo, buf.CanRedo) // 最后几步是撤销时，后面还有能重做的
		if got := all(editor.Undo, buf.CanUndo); got != src {
			t.Fatalf("seed %d 都撤销了：%q，应为 %q", seed, got, src)
		}
		if got := all(editor.Redo, buf.CanRedo); got != end {
			t.Fatalf("seed %d 都重做了：%q，应为 %q", seed, got, end)
		}
	}
}
