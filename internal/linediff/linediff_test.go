package linediff

import (
	"math/rand/v2"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/testutil"
)

// Myers 找到的是最长公共子序列：和动态规划算的一样长，配上的位置递增、两边相等。histogram 配上的位置也递增、
// 两边相等（不一定最长）。
func TestMyersLCS(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		a, b := make([]int32, r.IntN(30)), make([]int32, r.IntN(30))
		for i := range a {
			a[i] = int32(r.IntN(4))
		}
		for i := range b {
			b[i] = int32(r.IntN(4))
		}
		got := matches(a, b)
		pi, pj := -1, -1
		for _, p := range got {
			if p[0] <= pi || p[1] <= pj || a[p[0]] != b[p[1]] {
				t.Fatalf("%v %v：配对不对 %v", a, b, got)
			}
			pi, pj = p[0], p[1]
		}
		if want := lcs(a, b); len(got) != want {
			t.Fatalf("%v %v：配了 %d 个，最长公共子序列是 %d", a, b, len(got), want)
		}
		la, lb := make([]string, len(a)), make([]string, len(b))
		for i := range a {
			la[i] = strconv.Itoa(int(a[i]))
		}
		for i := range b {
			lb[i] = strconv.Itoa(int(b[i]))
		}
		pi, pj = -1, -1
		for _, p := range lineMatches(a, b, 4, la, lb) {
			if p[0] <= pi || p[1] <= pj || a[p[0]] != b[p[1]] {
				t.Fatalf("%v %v：histogram 配对不对", a, b)
			}
			pi, pj = p[0], p[1]
		}
	}
}

// 一堆一样的行里改了一行：对成改一行（histogram 锚在函数头上），不是这里加一行、几十行后删一行。
func TestHistogramAnchors(t *testing.T) {
	var old []string
	for f := range 5 {
		old = append(old, "func F"+strconv.Itoa(f)+"() {")
		for range 40 {
			old = append(old, "\tprintln(1)")
		}
		old = append(old, "}", "")
	}
	nw := append([]string(nil), old...)
	nw[44] = "\tprintln(3)" // F1 的第一行
	hs := Hunks(Align(old, nw))
	if len(hs) != 1 || hs[0].OldStart != 44 || hs[0].OldEnd != 45 || hs[0].NewStart != 44 || hs[0].NewEnd != 45 {
		t.Fatalf("块 %+v", hs)
	}
	// 在两个空行之间加一个函数：加的那段停在空行后面、以空行结尾（缩进启发式）
	o := []string{"a()", "", "b()", ""}
	n := []string{"a()", "", "x()", "", "b()", ""}
	if hs := Hunks(Align(o, n)); len(hs) != 1 || hs[0].NewStart != 2 || hs[0].NewEnd != 4 {
		t.Fatalf("空行之间：%+v", hs)
	}
}

func lcs(a, b []int32) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

func TestAlign(t *testing.T) {
	old := strings.Split("a b c d e", " ")
	new := strings.Split("a B c X Y e f", " ")
	want := []Row{
		{Kind: Same, Old: 0, New: 0},
		{Kind: Changed, Old: 1, New: 1},
		{Kind: Same, Old: 2, New: 2},
		{Kind: Changed, Old: 3, New: 3}, // d → X Y：配一对，多的一行对面留空
		{Kind: Added, Old: -1, New: 4},
		{Kind: Same, Old: 4, New: 5},
		{Kind: Added, Old: -1, New: 6},
	}
	if got := Align(old, new); !reflect.DeepEqual(got, want) {
		t.Errorf("Align =\n%v\n应为\n%v", got, want)
	}
	if got := Align([]string{"x", "y"}, nil); !reflect.DeepEqual(got, []Row{{Deleted, 0, -1, 0}, {Deleted, 1, -1, 0}}) {
		t.Errorf("整个删掉：%v", got)
	}
}

func TestFolded(t *testing.T) {
	var old, new []string
	for i := range 20 {
		old = append(old, string(rune('a'+i)))
	}
	new = append(new, old...)
	new[10] = "改"
	rows := Align(old, new)
	got := Folded(rows, 3, nil)
	// 0..6 折（7 行），7 8 9 留着，10 改，11 12 13 留着，14..19 折（6 行）
	want := []Row{{Fold, 0, 0, 7}, {Same, 7, 7, 0}, {Same, 8, 8, 0}, {Same, 9, 9, 0}, {Changed, 10, 10, 0},
		{Same, 11, 11, 0}, {Same, 12, 12, 0}, {Same, 13, 13, 0}, {Fold, 14, 14, 6}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Folded =\n%v\n应为\n%v", got, want)
	}
	// 展开开头那段
	if got := Folded(rows, 3, map[int]bool{0: true}); got[0] != (Row{Same, 0, 0, 0}) || len(got) != 15 {
		t.Errorf("展开开头：%v", got)
	}
	// 没有改动不折；只多一行的不折
	if got := Folded(Align(old, old), 3, nil); len(got) != 20 {
		t.Errorf("没有改动也折了：%v", got)
	}
	if got := Folded(Align(old[:5], append(append([]string{}, old[:4]...), "改")), 3, nil); got[0].Kind != Same {
		t.Errorf("只多一行的折了：%v", got)
	}
}

func TestWords(t *testing.T) {
	o, n := Words("\tn += 20 // 第 20 步", "\tn *= 20 // 第 20 步，翻倍")
	if want := []Span{{3, 4}}; !reflect.DeepEqual(o, want) {
		t.Errorf("旧：%v", o)
	}
	// 新：* 和 “，翻倍”
	if len(n) != 2 || "\tn *= 20 // 第 20 步，翻倍"[n[0].Start:n[0].End] != "*" ||
		"\tn *= 20 // 第 20 步，翻倍"[n[1].Start:n[1].End] != "，翻倍" {
		t.Errorf("新：%v", n)
	}
	// 中间只隔着一两个碰巧一样的字：并成一段，不碎
	for _, c := range [][4]string{
		{"x(v-if=1, keep)", "x(w-of=2, keep)", "v-if=1", "w-of=2"},
		{"// 播报态保留，这里一样的说明文字", "// 持久播报嘴巴，这里一样的说明文字", "播报态保留", "持久播报嘴巴"},
	} {
		o, n := Words(c[0], c[1])
		if len(o) != 1 || len(n) != 1 || c[0][o[0].Start:o[0].End] != c[2] || c[1][n[0].Start:n[0].End] != c[3] {
			t.Errorf("%q → %q：%v %v", c[0], c[1], o, n)
		}
	}
	// 隔得远的还是各是各的
	if o, _ := Words("a := load(first)", "b := load(second)"); len(o) != 2 {
		t.Errorf("隔得远的不该并：%v", o)
	}
	// 几乎全不一样：整行
	if o, n := Words("alpha beta", "gamma delta"); !reflect.DeepEqual(o, []Span{{0, 10}}) || !reflect.DeepEqual(n, []Span{{0, 11}}) {
		t.Errorf("全不一样：%v %v", o, n)
	}
	if o, n := Words("", "x"); o != nil || !reflect.DeepEqual(n, []Span{{0, 1}}) {
		t.Errorf("空行变 x：%v %v", o, n)
	}
	// 整行算改了时不涂缩进
	if o, n := Words("\talpha", "\tgamma delta "); !reflect.DeepEqual(o, []Span{{1, 6}}) || !reflect.DeepEqual(n, []Span{{1, 12}}) {
		t.Errorf("整行不涂缩进：%v %v", o, n)
	}
}

// 很大、几乎全换了的也不卡：超过 diffMax 后中间不配，照样一行行对齐。
func TestAlignHuge(t *testing.T) {
	var a, b []string
	for i := range 20000 {
		a = append(a, "a"+strings.Repeat("x", i%7))
		b = append(b, "b"+strings.Repeat("y", i%5))
	}
	rows := Align(a, b)
	if len(rows) != 20000 || rows[0].Kind != Changed {
		t.Fatalf("%d 行，第一行 %v", len(rows), rows[0])
	}
}

func TestHunks(t *testing.T) {
	old := strings.Split("a b c d e", " ")
	new := strings.Split("a B c X Y e f", " ")
	got := Hunks(Align(old, new))
	want := []Hunk{
		{Row0: 1, Row1: 2, OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 2}, // b → B
		{Row0: 3, Row1: 5, OldStart: 3, OldEnd: 4, NewStart: 3, NewEnd: 5}, // d → X Y
		{Row0: 6, Row1: 7, OldStart: 5, OldEnd: 5, NewStart: 6, NewEnd: 7}, // 末尾加 f：旧的一边插在最后
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Hunks =\n%v\n应为\n%v", got, want)
	}
	if got := Hunks(Align([]string{"x", "y", "z"}, []string{"x", "z"})); !reflect.DeepEqual(got, []Hunk{{1, 2, 1, 2, 1, 1}}) {
		t.Errorf("删一行：%v", got)
	}
}

func TestUnified(t *testing.T) {
	old := strings.Split("a b c d e", " ")
	new := strings.Split("a B c X Y e f", " ")
	want := []Row{
		{Kind: Same, Old: 0, New: 0},
		{Kind: Deleted, Old: 1, New: -1}, {Kind: Added, Old: -1, New: 1}, // b → B
		{Kind: Same, Old: 2, New: 2},
		{Kind: Deleted, Old: 3, New: -1}, {Kind: Added, Old: -1, New: 3}, {Kind: Added, Old: -1, New: 4}, // d → X Y：先删后加
		{Kind: Same, Old: 4, New: 5},
		{Kind: Added, Old: -1, New: 6},
	}
	if got := Unified(Align(old, new)); !reflect.DeepEqual(got, want) {
		t.Errorf("Unified =\n%v\n应为\n%v", got, want)
	}
	// 折叠照旧
	var a, b []string
	for i := range 20 {
		a = append(a, string(rune('a'+i)))
	}
	b = append(b, a...)
	b[10] = "改"
	got := Unified(Folded(Align(a, b), 3, nil))
	if len(got) != 10 || got[0].Kind != Fold || got[4] != (Row{Deleted, 10, -1, 0}) || got[5] != (Row{Added, -1, 10, 0}) || got[9].Kind != Fold {
		t.Errorf("折过的再排成一栏：%v", got)
	}
}

// 折叠条往下 / 往上露几行：开头那段只能往上露（接着下面的改动），中间的两头都能，露到剩的不多时整段展开。
func TestFoldReveal(t *testing.T) {
	var old []string
	for i := range 100 {
		old = append(old, strconv.Itoa(i))
	}
	new := append([]string{}, old...)
	new[30], new[70] = "改", "又改"
	rows := Align(old, new)
	out, infos := FoldRows(rows, 3, nil)
	var folds []Row
	for _, r := range out {
		if r.Kind == Fold {
			folds = append(folds, r)
		}
	}
	// 0..26 折（27 行），34..66 折（33 行），74..99 折（26 行）
	if len(folds) != 3 || folds[0].N != 27 || folds[1].Old != 34 || folds[1].N != 33 || folds[2].N != 26 {
		t.Fatalf("折出来的段：%v", folds)
	}
	if f := infos[0]; f.Up || !f.Down || f.Key != 0 {
		t.Errorf("开头那段：%+v", f)
	}
	if f := infos[34]; !f.Up || !f.Down || f.Key != 31 {
		t.Errorf("中间那段：%+v", f)
	}
	if f := infos[74]; !f.Up || f.Down || f.Key != 71 {
		t.Errorf("结尾那段：%+v", f)
	}
	// 中间那段接着上面的改动往下露 20 行：折的从 54 起、剩 13 行
	out, _ = FoldRows(rows, 3, map[int]Reveal{31: {Top: 20}})
	for _, r := range out {
		if r.Kind == Fold && r.Old >= 31 && r.Old < 71 && (r.Old != 54 || r.N != 13) {
			t.Errorf("往下露 20 行后：%v", r)
		}
	}
	// 再从下面往上露 20 行：剩的不到两行，整段展开
	out, _ = FoldRows(rows, 3, map[int]Reveal{31: {Top: 20, Bottom: 20}})
	for _, r := range out {
		if r.Kind == Fold && r.Old >= 31 && r.Old < 71 {
			t.Errorf("两头都露了还折着：%v", r)
		}
	}
}

// 10,000 行里 500 处分散改动：histogram 尾循环不再递增 depth，不会在 256 处后退回 Myers 把剩余未改行整片标成改了。
func TestHistogramManyScatteredHunks(t *testing.T) {
	const total = 10000
	const step = 20 // 500 处分散改动
	old := make([]string, total)
	nw := make([]string, total)
	for i := range total {
		old[i] = "line " + strconv.Itoa(i)
		nw[i] = old[i]
		if i%step == 5 {
			nw[i] = "MODIFIED " + strconv.Itoa(i)
		}
	}
	start := time.Now()
	rows := Align(old, nw)
	elapsed := time.Since(start)
	if elapsed > testutil.Budget(500*time.Millisecond) {
		t.Errorf("500 处分散改动用了 %v", elapsed)
	}
	same := 0
	for _, r := range rows {
		if r.Kind == Same {
			same++
		}
	}
	if wantSame := total - total/step; same != wantSame {
		t.Fatalf("保留未改行 %d，应为 %d（histogram depth 溢出退化了）", same, wantSame)
	}
	if hs := Hunks(rows); len(hs) != total/step {
		t.Fatalf("块数 %d，应为 %d", len(hs), total/step)
	}
}

func FuzzLineDiff(f *testing.F) {
	f.Add("a\nb\nc\n", "a\nB\nc\nd\n")
	f.Add("", "x\ny")
	f.Add("hello world 中文", "hello  WORLD 中华")
	f.Fuzz(func(t *testing.T, a, b string) {
		old := strings.Split(a, "\n")
		nw := strings.Split(b, "\n")
		rows := Align(old, nw)
		var gotOld, gotNew []string
		for _, r := range rows {
			if r.Old >= 0 {
				gotOld = append(gotOld, old[r.Old])
			}
			if r.New >= 0 {
				gotNew = append(gotNew, nw[r.New])
			}
			if r.Kind == Same && old[r.Old] != nw[r.New] {
				t.Fatalf("Same 行不相等：%q vs %q", old[r.Old], nw[r.New])
			}
		}
		if !reflect.DeepEqual(gotOld, old) || !reflect.DeepEqual(gotNew, nw) {
			t.Fatalf("Align 还原不回原输入")
		}
		trimRows := AlignTrim(old, nw, true)
		if got, want := DiffHunks(old, nw, false), Hunks(rows); !reflect.DeepEqual(got, want) {
			t.Fatalf("DiffHunks(false) = %+v, want %+v", got, want)
		}
		if got, want := DiffHunks(old, nw, true), Hunks(trimRows); !reflect.DeepEqual(got, want) {
			t.Fatalf("DiffHunks(true) = %+v, want %+v", got, want)
		}
		folded, _ := FoldRows(rows, 2, nil)
		_ = Unified(folded)
		if utf8.ValidString(a) && utf8.ValidString(b) {
			lo := a
			if len(lo) > 512 {
				lo = lo[:512]
			}
			ln := b
			if len(ln) > 512 {
				ln = ln[:512]
			}
			oSpans, nSpans := Words(lo, ln)
			for _, sp := range oSpans {
				if sp.Start < 0 || sp.End < sp.Start || sp.End > len(lo) {
					t.Fatalf("旧行 Span 越界：%v (len %d)", sp, len(lo))
				}
			}
			for _, sp := range nSpans {
				if sp.Start < 0 || sp.End < sp.Start || sp.End > len(ln) {
					t.Fatalf("新行 Span 越界：%v (len %d)", sp, len(ln))
				}
			}
		}
	})
}

func TestMyersExported(t *testing.T) {
	pairs, ok := Myers([]string{"a", "b", "c", "d"}, []string{"a", "x", "c", "y", "d"})
	if !ok || !reflect.DeepEqual(pairs, [][2]int{{0, 0}, {2, 2}, {3, 4}}) {
		t.Fatalf("Myers 正常情况 = %v %v", pairs, ok)
	}
	if pairs, ok := Myers([]string{"x", "y"}, []string{"p", "q"}); !ok || len(pairs) != 0 {
		t.Fatalf("Myers 全部不同但在上限内 = %v %v，要 nil true", pairs, ok)
	}
	if pairs, ok := Myers(nil, []string{"a", "b"}); !ok || len(pairs) != 0 {
		t.Fatalf("Myers 空边在上限内 = %v %v，要 nil true", pairs, ok)
	}
	bigA := make([]string, diffMax+10)
	bigB := make([]string, diffMax+10)
	for i := range bigA {
		bigA[i] = "a" + strconv.Itoa(i)
		bigB[i] = "b" + strconv.Itoa(i)
	}
	if pairs, ok := Myers(bigA, bigB); ok || pairs != nil {
		t.Fatalf("Myers 超出 diffMax = %v %v，要 nil false", pairs, ok)
	}
}

// 验证剥离公共前后缀 + 边界 compact 与全量编号 + compact 逐行完全一致，以及 DiffHunks 与 Hunks(AlignTrim) 一致。
func TestStripPrefixSuffixExact(t *testing.T) {
	// 无前后缀剥离的全量参照实现
	refAlign := func(old, nw []string, trim bool) []Row {
		ko, kn := old, nw
		if trim {
			ko, kn = trimmed(old), trimmed(nw)
		}
		ia, ib, numIDs := intern(ko, kn)
		pairs := lineMatches(ia, ib, numIDs, old, nw)
		rows := make([]Row, 0, max(len(old), len(nw)))
		i, j := 0, 0
		gap := func(ti, tj int) {
			for i < ti || j < tj {
				switch {
				case i < ti && j < tj:
					rows = append(rows, Row{Kind: Changed, Old: i, New: j})
					i, j = i+1, j+1
				case i < ti:
					rows = append(rows, Row{Kind: Deleted, Old: i, New: -1})
					i++
				default:
					rows = append(rows, Row{Kind: Added, Old: -1, New: j})
					j++
				}
			}
		}
		for _, p := range pairs {
			gap(p[0], p[1])
			rows = append(rows, Row{Kind: Same, Old: i, New: j})
			i, j = i+1, j+1
		}
		gap(len(ia), len(ib))
		return rows
	}

	r := rand.New(rand.NewPCG(7, 11))
	vocab := []string{"", " ", "\t", "a()", " a() ", "\ta()", "b()", "}", "\t}", "x()", "  x()  ", "y()"}
	for iter := range 1000 {
		nOld, nNew := r.IntN(25), r.IntN(25)
		old, nw := make([]string, nOld), make([]string, nNew)
		for i := range old {
			old[i] = vocab[r.IntN(len(vocab))]
		}
		// 一半情况从 old 派生，刻意制造长前后缀与纯插入/纯删除
		if iter%2 == 0 {
			nw = append([]string(nil), old...)
			if len(nw) > 0 {
				pos := r.IntN(len(nw) + 1)
				switch r.IntN(3) {
				case 0: // 插入 1-3 行（含空行与重复行）
					k := 1 + r.IntN(3)
					ins := make([]string, k)
					for i := range ins {
						ins[i] = vocab[r.IntN(len(vocab))]
					}
					nw = append(nw[:pos], append(ins, nw[pos:]...)...)
				case 1: // 删除 1-3 行
					end := min(len(nw), pos+1+r.IntN(3))
					nw = append(nw[:pos], nw[end:]...)
				case 2: // 修改 1-2 行
					if pos < len(nw) {
						nw[pos] = vocab[r.IntN(len(vocab))]
					}
				}
			}
		} else {
			for i := range nw {
				nw[i] = vocab[r.IntN(len(vocab))]
			}
		}
		for _, trim := range []bool{false, true} {
			got := AlignTrim(old, nw, trim)
			want := refAlign(old, nw, trim)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("#%d trim=%v:\nold=%q\nnew=%q\ngot =%v\nwant=%v", iter, trim, old, nw, got, want)
			}
			gh := DiffHunks(old, nw, trim)
			wh := Hunks(got)
			if !reflect.DeepEqual(gh, wh) {
				t.Fatalf("#%d trim=%v DiffHunks = %+v, want %+v", iter, trim, gh, wh)
			}
		}
	}
}

// 验证 Tokens 的 ASCII 查表快路径与 runeClass 逐字节等价。
func TestTokensASCIIExact(t *testing.T) {
	for b := range 128 {
		if got, want := asciiClass[b], runeClass(rune(b)); got != want {
			t.Fatalf("byte %d (%q): asciiClass=%d, runeClass=%d", b, rune(b), got, want)
		}
	}
	if got := Tokens(""); got != nil {
		t.Fatalf("空串 Tokens = %v, 应为 nil", got)
	}
	s := "foo_123  \t中文+=bar_9\n"
	ts := Tokens(s)
	var recon strings.Builder
	for _, sp := range ts {
		recon.WriteString(s[sp.Start:sp.End])
	}
	if recon.String() != s {
		t.Fatalf("Tokens 拼不回原串：%q vs %q", recon.String(), s)
	}
}

// 十万行每隔 3 行改一行：一样好的锚取离中间最近的，两半一样大，O(N log N)。以前取最左边的，每轮只削掉一小段，
// 要几秒（UI 线程上比 Diff）；也不能靠层数上限退回 Myers，那会把剩下的未改行整片标成改了。
func TestHistogramScatteredBalanced(t *testing.T) {
	const total, step = 100000, 3
	old := make([]string, total)
	nw := make([]string, total)
	for i := range total {
		old[i] = "line " + strconv.Itoa(i)
		nw[i] = old[i]
		if i%step == 1 {
			nw[i] = "X " + strconv.Itoa(i)
		}
	}
	start, cpu := time.Now(), testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍，量不出算法的快慢
	rows := Align(old, nw)
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(300*time.Millisecond) {
		t.Errorf("十万行分散改动用了 %v CPU（墙上 %v）", el, time.Since(start))
	}
	same := 0
	for _, r := range rows {
		if r.Kind == Same {
			same++
		}
	}
	if want := total - (total+1)/step; same != want {
		t.Fatalf("保留未改行 %d，应为 %d", same, want)
	}
}
