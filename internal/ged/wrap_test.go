package ged

import (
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
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(w).Height(h).Children(func() { View(c, "ed", d, st) })
	}, w, h)
	tt.Frame()
	if !d.wrap.on || d.wrap.top(1) < 2 {
		t.Fatalf("没折行：第 0 行占 %d 行", d.wrap.top(1))
	}
	d.wrap.etop(1) // RowOf、LineAtRow 用的：建好了，打字时也跟着一行行改
	d.sel = selection{side: 1, a: pos{3, 1}, b: pos{3, 1}}
	start := time.Now()
	// 只算画：以前每帧都把十万行的 tops 重算好几遍（改了字以后把缓冲区重新切成行另算，不归这里）。
	// 比中位数不比总和：整套测试并行跑时别的包抢 CPU，几帧被拖慢就能把总和顶过线
	frames := make([]time.Duration, 0, 300)
	for i := range 300 {
		ch := "a"
		if i%50 == 49 {
			ch = "\n" // 隔一阵换一行：行数变
		}
		d.typeText(&st, ch, editTyping)
		f := time.Now()
		tt.Frame()
		frames = append(frames, time.Since(f))
	}
	slices.Sort(frames)
	if med := frames[len(frames)/2]; med*300 > testutil.Budget(500*time.Millisecond) { // 这样一帧零点几毫秒，以前七毫秒上下
		t.Errorf("打 300 个字，一帧中位数 %v、最慢 %v（一共 %v）", med, frames[len(frames)-1], time.Since(start))
	}
	if n := d.nrows(); d.wrap.tops.len() != n || d.wrap.etops.len() != n || n != 100000+6+1 {
		t.Fatalf("行 %d，tops %d，etops %d", n, d.wrap.tops.len(), d.wrap.etops.len())
	}
	got := slices.Clone(d.wrap.etops.n)
	d.wrap.etopsDirty = true
	d.wrap.ensureETops()
	if !slices.Equal(got, d.wrap.etops.n) {
		t.Errorf("一行行改的 etops 和整个重算的不一样")
	}
}
