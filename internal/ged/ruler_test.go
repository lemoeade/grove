package ged

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
)

// TestRulerRunsMerge：概览标尺上挨着的改动并成一段：五万行全改了也只画几段，不是一行一个；离得远的还是分开。
func TestRulerRunsMerge(t *testing.T) {
	const n = 50000
	old, cur := make([]string, n), make([]string, n)
	for i := range n {
		old[i], cur[i] = "old "+strconv.Itoa(i), "new "+strconv.Itoa(i)
	}
	d := NewDiff()
	d.setLines(old, cur, d.lang)
	const h = 600
	scale := float32(h) / float32(d.nrows())
	runs := rulerRuns(d, 0, scale, max(2, scale))
	if len(runs[0]) != 1 || len(runs[1]) != 1 {
		t.Fatalf("全改了：删 %d 段、加 %d 段，应各 1 段", len(runs[0]), len(runs[1]))
	}
	if r := runs[1][0]; r.y0 != 0 || r.y1 < h-1 {
		t.Errorf("那一段 %v 该从顶到底", r)
	}

	// 只改头上一行和快到底的一行：两段
	cur = append([]string(nil), old...)
	cur[10], cur[n-100] = "changed", "changed"
	d = NewDiff()
	d.setLines(old, cur, d.lang)
	scale = float32(h) / float32(d.nrows())
	runs = rulerRuns(d, 0, scale, max(2, scale))
	if len(runs[0]) != 2 || len(runs[1]) != 2 {
		t.Errorf("两处改动：删 %d 段、加 %d 段，应各 2 段", len(runs[0]), len(runs[1]))
	}
}

// 概览标尺按改动算出来的段和逐行扫的一样：并排、统一、有折叠。
func TestRulerRunsMatchScan(t *testing.T) {
	var old, cur []string
	for i := range 120 {
		old = append(old, fmt.Sprintf("line %03d", i))
		cur = append(cur, fmt.Sprintf("line %03d", i))
	}
	cur[5] = "changed 5"
	cur[6] = "changed 6"
	cur = slices.Delete(cur, 40, 43)             // 纯删除块
	cur = slices.Insert(cur, 80, "ins1", "ins2") // 纯新增块

	scanRef := func(d *Diff, off, scale, minH float32) [2][]rulerRun {
		var runs [2][]rulerRun
		push := func(side int, y0, y1 float32) {
			rs := runs[side]
			if n := len(rs); n > 0 && y0 <= rs[n-1].y1 {
				if y1 > rs[n-1].y1 {
					rs[n-1].y1 = y1
				}
				return
			}
			runs[side] = append(rs, rulerRun{y0, y1})
		}
		for i := range d.nrows() {
			r := d.row(i)
			if r.Kind == Same || r.Kind == Fold {
				continue
			}
			y0 := off + float32(d.wrap.top(i))*scale
			y1 := max(off+float32(d.wrap.top(i+1))*scale, y0+minH)
			if r.Kind == Deleted || r.Kind == Changed {
				push(0, y0, y1)
			}
			if r.Kind == Added || r.Kind == Changed {
				push(1, y0, y1)
			}
		}
		return runs
	}

	for _, unified := range []bool{false, true} {
		d := NewDiff()
		d.SetLayout(layoutOf(unified))
		d.setLines(old, cur, nil)
		scale := float32(400) / float32(d.nrows())
		got := rulerRuns(d, 0, scale, max(2, scale))
		want := scanRef(d, 0, scale, max(2, scale))
		if !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
			t.Errorf("unified=%v：\n得到 %v\n要   %v", unified, got, want)
		}
	}
}

// TestPlainRuler：单栏编辑器的概览标尺分三道：改动按种类上色，查找到的一行只算一次，诊断后给的（重的）盖住先给的。
func TestPlainRuler(t *testing.T) {
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = "x"
	}
	lines[500], lines[900] = "hit hit", "hit"
	d := plainEd(t, lines)
	ct := DefaultTheme(wui.LightTheme())
	s := &Style{Code: ct, Font: wui.Font{Family: "monospace", Size: 13},
		Changes: []Change{{Start: 10, End: 20, Kind: ChangeAdded}, {Start: 20, End: 30, Kind: ChangeAdded}, {Start: 700, End: 700, Kind: ChangeDeleted}},
		Squiggles: []Squiggle{
			{Range: Range{AL: 40, BL: 40, BO: 1}, Color: ct.Warning}, {Range: Range{AL: 800, BL: 800, BO: 1}, Color: ct.Warning},
			{Range: Range{AL: 40, BL: 40, BO: 1}, Color: ct.Error}}}
	d.style = *s
	d.Find.Open = true
	d.search.Set("hit")
	lanes := d.plainRuler(rulerScale{d: d, k: 1, least: 1}, s)
	if l := lanes[0]; len(l) != 2 || l[0].col != ct.Added || len(l[0].runs) != 1 || l[0].runs[0] != (rulerRun{10, 30}) || l[1].col != ct.Deleted || l[1].runs[0].y0 != 700 {
		t.Errorf("改动那道：%+v", l)
	}
	if l := lanes[1]; len(l) != 1 || len(l[0].runs) != 2 || l[0].runs[0].y0 != 500 || l[0].runs[1].y0 != 900 {
		t.Errorf("查找那道：%+v", l)
	}
	if l := lanes[2]; len(l) != 2 || l[0].col != ct.Warning || len(l[0].runs) != 2 || l[1].col != ct.Error || l[1].runs[0].y0 != 40 {
		t.Errorf("诊断那道：%+v", l)
	}
}

// 侧栏的搜索找到的几处标在中间那道、涂在字上（跨行的一行一段）；查找条找着字时让给它。
func TestFound(t *testing.T) {
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = "a hit x"
	}
	d := plainEd(t, lines)
	ct := DefaultTheme(wui.LightTheme())
	s := &Style{Code: ct, Font: wui.Font{Family: "monospace", Size: 13},
		Found: []Range{{500, 0, 500, 1}, {500, 2, 500, 5}, {600, 2, 602, 1}}}
	d.style = *s
	on := func(line int) [][2]int { return (&cell{d: d, s: s, side: 1, line: line}).foundOn() }
	for line, want := range map[int][][2]int{499: nil, 500: {{0, 1}, {2, 5}}, 501: nil, 600: {{2, 7}}, 601: {{0, 7}}, 602: {{0, 1}}, 603: nil} {
		if got := on(line); !slices.Equal(got, want) {
			t.Errorf("第 %d 行涂 %v，要 %v", line, got, want)
		}
	}
	if l := d.plainRuler(rulerScale{d: d, k: 1, least: 1}, s)[1]; len(l) != 1 || !slices.Equal(l[0].runs, []rulerRun{{500, 501}, {600, 603}}) {
		t.Errorf("标尺中间那道：%+v", l)
	}
	d.Find.Open, d.Find.Text = true, "x"
	d.search.Set("x")
	if l := d.plainRuler(rulerScale{d: d, k: 1, least: 1}, s)[1]; on(500) != nil || len(l) != 1 || !slices.Equal(l[0].runs, []rulerRun{{0, 1000}}) {
		t.Errorf("查找条找着字：涂 %v，标尺 %+v", on(500), l)
	}
}

// TestFitGlyphs：行尾的淡字放得下就是整条，放不下截短、最后是“…”，不超过给的宽；只剩几个字宽就不画。
func TestFitGlyphs(t *testing.T) {
	f := wui.Font{Family: "monospace", Size: 13}
	txt := "    undefined: something quite long"
	full := glyphsW(wui.Shape(txt, f))
	if gs := fitGlyphs(txt, f, full); len(gs) != len(txt) {
		t.Errorf("放得下却截了：%d 个字", len(gs))
	}
	if gs := fitGlyphs(txt, f, full/2); len(gs) == 0 || len(gs) >= len(txt) || glyphsW(gs) > full/2 {
		t.Errorf("截短后 %d 个字、宽 %v，应不超过 %v", len(gs), glyphsW(gs), full/2)
	}
	if gs := fitGlyphs(txt, f, full/10); gs != nil {
		t.Errorf("几乎没地方还画了 %d 个字", len(gs))
	}
}

// 指针在行尾的淡字上：只认画出来的那段，截短以后省掉的、窄得整条没画的都不算。
func TestNoteHoverMatchesPaint(t *testing.T) {
	d, b := NewEditor(), text.NewBuffer("package main\n")
	d.SetBuffer(b, nil)
	note := Note{Line: 0, Text: "    undefined: something quite long"}
	for _, w := range []float32{800, 300, 170} {
		st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Notes: []Note{note}, NoteHover: func(int) {}, Buf: b}
		tt := mounted(d, func() Style { return st }, w, 100)
		tt.Frame()
		g := d.geomNow(&st)
		at, ok := d.CharBox(0, len("package main"))
		if !ok {
			t.Fatal("第 0 行没画")
		}
		drawn := glyphsW(g.note(note, at.X, &st))
		if full := glyphsW(wui.Shape(note.Text, st.Font)); (w == 800) != (drawn == full) || (w == 170) != (drawn == 0) {
			t.Fatalf("宽 %v 画出来 %v，整条 %v：三种情形没都测到", w, drawn, full)
		}
		for x := at.X + 4*g.cw + 1; x < w; x += 3 {
			if on := d.dwell.onNote(x, at.Y+2, 0, g, &st); on != (x < at.X+drawn) {
				t.Errorf("宽 %v，x=%v：在淡字上 = %v，画到 %v 为止", w, x, on, at.X+drawn)
				break
			}
		}
	}
}
