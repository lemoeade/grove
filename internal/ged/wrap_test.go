package ged

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// lineSums 和照着数的前缀和一样：随便改几行的数、换掉一段、按屏幕行找。
func TestLineSums(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	var ls lineSums
	var ref []int32
	check := func(step string) {
		t.Helper()
		if !slices.Equal(ls.n, ref) {
			t.Fatalf("%s：n %v，应为 %v", step, ls.n, ref)
		}
		sum := 0
		for i := 0; i <= len(ref); i++ {
			if got := ls.sum(i); got != sum {
				t.Fatalf("%s：sum(%d) = %d，应为 %d", step, i, got, sum)
			}
			if i < len(ref) {
				sum += int(ref[i])
			}
		}
		for v := -1; v <= sum+1; v++ {
			want := naiveFind(ref, v)
			if got := ls.find(v); got != want {
				t.Fatalf("%s：find(%d) = %d，应为 %d（%v）", step, v, got, want, ref)
			}
		}
	}
	check("空的")
	for range 300 {
		switch k := rnd.IntN(3); {
		case k == 0 && len(ref) > 0:
			i, v := rnd.IntN(len(ref)), int32(1+rnd.IntN(4))
			ls.set(i, v)
			ref[i] = v
		default:
			at := rnd.IntN(len(ref) + 1)
			del := rnd.IntN(len(ref) - at + 1)
			add := rnd.IntN(6)
			ls.splice(at, del, add)
			ref = slices.Replace(ref, at, at+del, slices.Repeat([]int32{1}, add)...)
		}
		check("改过以后")
	}
}

// naiveFind 是照着数的 find：第一个前缀和（含它自己）超过 v 的行。
func naiveFind(n []int32, v int) int {
	s := 0
	for i, x := range n {
		s += int(x)
		if s > v {
			return i
		}
	}
	return len(n)
}

// 自动换行、十万行的文件里打字：只换改了的那几行（不把整个文件再估一遍），三百个字很快；
// 按估的算的 etops 和整个重算的一样，tops 和 etops 都跟着行数走。
func TestWrapTypingBigFile(t *testing.T) {
	var b strings.Builder
	long := strings.Repeat("word ", 60)
	for i := range 100000 {
		if i%7 == 0 {
			b.WriteString("\t// " + long + "\n")
		} else {
			b.WriteString("\tx := y + z // 第几行\n")
		}
	}
	buf := text.NewBuffer(b.String())
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("main.go"))
	th := DefaultTheme(wui.LightTheme())
	const w, h = 600, 400
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Wrap: true, Buf: buf}
	tt := mounted(d, func() Style { return st }, w, h)
	tt.Frame()
	if !d.wrap.on || d.wrap.top(1) < 2 {
		t.Fatalf("没折行：第 0 行占 %d 行", d.wrap.top(1))
	}
	d.wrap.etop(1) // RowOf、LineAtRow 用的：建好了，打字时也跟着一行行改
	d.sel = selection{side: 1, a: pos{3, 1}, b: pos{3, 1}}
	start := time.Now()
	// 只算画：以前每帧都把十万行的 tops 重算好几遍（改了字以后把缓冲区重新切成行另算，不归这里）。
	// 量进程用掉的 CPU 时间、不量墙上时间：机器忙（别的包、别的程序抢核）时等核的那段不算进来，量的只是干了多少活
	var frames time.Duration
	for i := range 300 {
		ch := "a"
		if i%50 == 49 {
			ch = "\n" // 隔一阵换一行：行数变
		}
		d.typeText(&st, ch, editTyping)
		f := testutil.CPUTime(t)
		tt.Frame()
		frames += testutil.CPUTime(t) - f
	}
	// -race 下这段循环慢二十来倍，比 Budget 放宽的三倍多得多，量不出新旧之分：只量不带 -race 的，后面查 tops 的照样跑
	// 这样四五百毫秒（连 GC），每帧只重算一遍 tops 就两秒半往上，以前每帧算好几遍
	if !testutil.Race && frames > testutil.Budget(1200*time.Millisecond) {
		t.Errorf("打 300 个字，画用了 %v CPU（墙上一共 %v）", frames, time.Since(start))
	}
	if n := d.nrows(); len(d.wrap.tops.n) != n || len(d.wrap.etops.n) != n || n != 100000+6+1 {
		t.Fatalf("行 %d，tops %d，etops %d", n, len(d.wrap.tops.n), len(d.wrap.etops.n))
	}
	got := slices.Clone(d.wrap.etops.n)
	d.wrap.redo()
	if !slices.Equal(got, d.wrap.sums(&st, true).n) {
		t.Errorf("一行行改的 etops 和整个重算的不一样")
	}
}

// Diff 折行时排出来的行数和估的不一样，只改那一行的 tops，和整个重算的一样。
func TestDiffWrapShaped(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	long := strings.Repeat("token ", 50)
	var old, cur []string
	for i := range 200 {
		old = append(old, fmt.Sprintf("line %03d short", i))
		if i == 10 || i == 11 {
			cur = append(cur, fmt.Sprintf("line %03d %s", i, long))
		} else {
			cur = append(cur, fmt.Sprintf("line %03d short", i))
		}
	}
	for _, unified := range []bool{false, true} {
		d := NewDiff()
		d.SetLayout(layoutOf(unified))
		d.Set(1, func() ([]string, []string) { return old, cur }, nil)
		st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Wrap: true}
		tt := mounted(d, func() Style { return st }, 500, 300)
		tt.Frame()
		// 把第 10 行记成一行高，当它是估错了
		rowIdx := d.diffRow(1, 10)
		if rowIdx < 0 {
			t.Fatalf("unified=%v：diffRow(1, 10) < 0", unified)
		}
		d.wrap.sums(&st, false).set(rowIdx, 1)
		d.wrap.shaped(1, 10, &st)
		if d.wrap.tops.dirty {
			t.Errorf("unified=%v：shaped 让整个 tops 重算了", unified)
		}
		got := slices.Clone(d.wrap.tops.n)
		d.wrap.redo()
		if !slices.Equal(got, d.wrap.sums(&st, false).n) {
			t.Errorf("unified=%v：只改一行的 tops 和整个重算的不一样", unified)
		}
	}
}
