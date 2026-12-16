package ged

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
)

// TestRulerRunsMerge：概览标尺上挨着的改动并成一段：五万行全改了也只画几段，不是一行一个；离得远的还是分开。
func TestRulerRunsMerge(t *testing.T) {
	const n = 50000
	old, cur := make([]string, n), make([]string, n)
	for i := range n {
		old[i], cur[i] = "old "+strconv.Itoa(i), "new "+strconv.Itoa(i)
	}
	d := NewDiff()
	d.update(old, cur)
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
	d.update(old, cur)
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
		d.SetUnified(unified)
		d.Set(1, func() ([]string, []string) { return old, cur }, nil)
		scale := float32(400) / float32(d.nrows())
		got := rulerRuns(d, 0, scale, max(2, scale))
		want := scanRef(d, 0, scale, max(2, scale))
		if !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
			t.Errorf("unified=%v：\n得到 %v\n要   %v", unified, got, want)
		}
	}
}
