package linediff

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Aligner 一次次改下来，每次排出来的行都和从头 AlignTrim 的一样。
func TestAlignerMatchesAlignTrim(t *testing.T) {
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 1))
		// 词少的时候一堆一样的行（滑动、Myers 都走得到），多的时候大多各不相同
		words := []int{2, 5, 40, 1000}[seed%4]
		trim := seed%8 >= 4
		line := func() string {
			return strings.Repeat(" ", r.IntN(3)) + fmt.Sprint(r.IntN(words)) + strings.Repeat("\t", r.IntN(2))
		}
		lines := func(n int) []string {
			out := make([]string, n)
			for i := range out {
				out[i] = line()
			}
			return out
		}
		old := lines(r.IntN(60))
		now := slices.Clone(old)
		for range r.IntN(5) {
			if len(now) > 0 {
				now[r.IntN(len(now))] = line()
			}
		}
		al := NewAligner(old, now, trim)
		for step := range 40 {
			if got, want := al.Rows(old, now), AlignTrim(old, now, trim); !slices.Equal(got, want) {
				t.Fatalf("seed %d 第 %d 步（trim %v）：\n旧 %q\n新 %q\n得到 %v\n应为 %v", seed, step, trim, old, now, got, want)
			}
			at := r.IntN(len(now) + 1)
			del := r.IntN(min(len(now)-at, 4) + 1)
			ins := lines(r.IntN(5))
			switch r.IntN(6) {
			case 0: // 改回旧的一边那几行
				if at < len(old) {
					ins = slices.Clone(old[at:min(at+3, len(old))])
				}
			case 1: // 整篇换掉
				at, del, ins = 0, len(now), lines(r.IntN(60))
			}
			now = slices.Concat(now[:at], ins, now[at+del:])
			al.Edit(now, at, del, len(ins))
		}
	}
}

// 同一行改上几千次：编号攒多了重编，结果不变。
func TestAlignerRenumbers(t *testing.T) {
	old := []string{"a", "b", "c", "b", "d"}
	now := slices.Clone(old)
	al := NewAligner(old, now, false)
	for i := range 5000 {
		now[2] = fmt.Sprint("c", i)
		al.Edit(now, 2, 1, 1)
		if i%100 == 0 && !slices.Equal(al.Rows(old, now), AlignTrim(old, now, false)) {
			t.Fatalf("第 %d 次和从头对齐的不一样", i)
		}
	}
	if al.Rows(old, now); len(al.ids) > 2000 {
		t.Errorf("攒着 %d 个编号，没有重编", len(al.ids))
	}
}

func BenchmarkAlignerEdit50k(b *testing.B) {
	old := make([]string, 50000)
	for i := range old {
		old[i] = fmt.Sprintf("line %d", i)
	}
	now := slices.Clone(old)
	for i := 25; i < len(now); i += 50 {
		now[i] += " changed"
	}
	al := NewAligner(old, now, false)
	al.Rows(old, now)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		now[30000] = fmt.Sprint("typed ", i%10)
		al.Edit(now, 30000, 1, 1)
		al.Rows(old, now)
	}
}
