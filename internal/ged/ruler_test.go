package ged

import (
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
