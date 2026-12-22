package ged

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// 在 Diff 里随便打字、换行、删、撤销（对齐是接着上次算的），改动、显示的行、行里配的对每步都和拿同样两份文字新开的 Diff 一样；
// 并排、统一、显示全文、忽略首尾空白都来一遍，中途放掉缓存（切走标签）也一样。
func TestDiffEditsMatchFreshDiff(t *testing.T) {
	lang := editor.LanguageFor("a.go")
	for seed := range uint64(24) {
		r := rand.New(rand.NewPCG(seed, 7))
		old := make([]string, 120)
		for i := range old {
			old[i] = strings.Repeat("\t", r.IntN(3)) + fmt.Sprintf("x%d()", r.IntN(30))
		}
		now := slices.Clone(old)
		for range 6 {
			now[r.IntN(len(now))] = "changed"
		}
		unified, full, trim := seed&1 > 0, seed&2 > 0, seed&4 > 0
		oldBuf, buf := text.NewBuffer(strings.Join(old, "\n")), text.NewBuffer(strings.Join(now, "\n"))
		setup := func(d *Diff) {
			d.SetLayout(layoutOf(unified))
			d.Collapse().SetFull(full)
			d.SetIgnoreTrim(trim)
		}
		d := NewDiff()
		setup(d)
		d.SetBuffers(oldBuf, buf, lang)
		st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf}
		tt := mounted(d, func() Style { return st }, 1000, 400)
		d.focus = true
		tt.Frame()
		for step := range 60 {
			g := d.geomNow(&st)
			if r.IntN(3) == 0 {
				l := r.IntN(len(d.lines[1]))
				d.PlaceCaret(l, r.IntN(len(d.lines[1][l])+1))
			}
			switch r.IntN(7) {
			case 0:
				d.editInput(InputEvent{Kind: InputText, Text: "\n"}, g, &st)
			case 1, 2:
				d.exec(editor.Backspace, d.sel.b, g, &st)
			case 3:
				d.exec(editor.Undo, d.sel.b, g, &st)
			case 4:
				TrimCaches(d)
			default:
				d.editInput(InputEvent{Kind: InputText, Text: string("a \t"[r.IntN(3)])}, g, &st)
			}
			d.SetBuffers(oldBuf, buf, lang)
			tt.Frame()
			fresh := NewDiff()
			setup(fresh)
			fresh.SetBuffers(text.NewBuffer(oldBuf.String()), text.NewBuffer(buf.String()), lang)
			fresh.coll.open = d.coll.open
			fresh.refold()
			if !slices.Equal(d.lines[1], fresh.lines[1]) || !slices.Equal(d.aligned, fresh.aligned) || !slices.Equal(d.Rows(), fresh.Rows()) ||
				!slices.Equal(d.Hunks(), fresh.Hunks()) || !slices.Equal(d.nav.of, fresh.nav.of) || !slices.Equal(d.nav.row, fresh.nav.row) {
				t.Fatalf("seed %d 第 %d 步和新开的不一样：\n%v\n%v", seed, step, d.Rows(), fresh.Rows())
			}
			d.pairOf(0, 0)
			fresh.pairOf(0, 0)
			if !reflect.DeepEqual(d.pairs, fresh.pairs) {
				t.Fatalf("seed %d 第 %d 步配的对不一样：%v，应为 %v", seed, step, d.pairs, fresh.pairs)
			}
		}
	}
}
