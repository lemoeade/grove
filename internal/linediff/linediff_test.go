package linediff

import (
	"math/rand/v2"
	"reflect"
	"slices"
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
		got, _ := myers(a, b, diffMax)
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
		for _, r := range Align(la, lb) {
			if r.Kind != Same {
				continue
			}
			if r.Old <= pi || r.New <= pj || la[r.Old] != lb[r.New] {
				t.Fatalf("%v %v：histogram 配对不对", a, b)
			}
			pi, pj = r.Old, r.New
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

// folded 是折过的行；open 里的段整段展开。
func folded(rows []Row, context int, open ...int) []Row {
	rv := map[int]Reveal{}
	for _, k := range open {
		rv[k] = Reveal{All: true}
	}
	out, _ := FoldRows(rows, context, rv)
	return out
}

func TestFolded(t *testing.T) {
	var old, new []string
	for i := range 20 {
		old = append(old, string(rune('a'+i)))
	}
	new = append(new, old...)
	new[10] = "改"
	rows := Align(old, new)
	got := folded(rows, 3)
	// 0..6 折（7 行），7 8 9 留着，10 改，11 12 13 留着，14..19 折（6 行）
	want := []Row{{Fold, 0, 0, 7}, {Same, 7, 7, 0}, {Same, 8, 8, 0}, {Same, 9, 9, 0}, {Changed, 10, 10, 0},
		{Same, 11, 11, 0}, {Same, 12, 12, 0}, {Same, 13, 13, 0}, {Fold, 14, 14, 6}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Folded =\n%v\n应为\n%v", got, want)
	}
	// 展开开头那段
	if got := folded(rows, 3, 0); got[0] != (Row{Same, 0, 0, 0}) || len(got) != 15 {
		t.Errorf("展开开头：%v", got)
	}
	// 没有改动不折；只多一行的不折
	if got := folded(Align(old, old), 3); len(got) != 20 {
		t.Errorf("没有改动也折了：%v", got)
	}
	if got := folded(Align(old[:5], append(append([]string{}, old[:4]...), "改")), 3); got[0].Kind != Same {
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
	// 几乎全不一样、一边是空行：不标，整行的底色已经说了
	for _, c := range [][2]string{{"alpha beta", "gamma delta"}, {"", "x"}, {"\talpha", "\tgamma delta "}} {
		if o, n := Words(c[0], c[1]); o != nil || n != nil {
			t.Errorf("%q → %q：%v %v，都不该标", c[0], c[1], o, n)
		}
	}
	// 一样的结尾不标，碰巧一样的 = 不拿去配
	for _, c := range [][2]string{
		{"if (items.[length] === 0) {", "if (items.[every((i) => i.quantity] === 0[)]) {"},
		{"return items.[length] === 0;", "return items.[every((i) => i.quantity] === 0[)];"},
		{"Sprintf(\"%d items\", len(items)), [nil]", "Sprintf(\"%d [of %d ]items\"[, done], len(items)), [err]"},
	} {
		plain := func(s string) string { return strings.NewReplacer("[", "", "]", "").Replace(s) }
		mark := func(s string, ps []Span) string {
			for _, p := range slices.Backward(ps) {
				s = s[:p.Start] + "[" + s[p.Start:p.End] + "]" + s[p.End:]
			}
			return s
		}
		o, n := Words(plain(c[0]), plain(c[1]))
		if got := [2]string{mark(plain(c[0]), o), mark(plain(c[1]), n)}; got != c {
			t.Errorf("标的是 %q，应为 %q", got, c)
		}
	}
}

// 整段一样的配法：位置递增、两边相等，换成一段一段地数，分不比 Myers 配出来的低。
func TestRuns(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	score := func(ps [][2]int) (n int) {
		for i, p := range ps {
			if n += 10; i == 0 || ps[i-1] != [2]int{p[0] - 1, p[1] - 1} {
				n -= runOpen
			}
		}
		return n
	}
	for range 2000 {
		a, b := make([]int32, r.IntN(12)), make([]int32, r.IntN(12))
		for i := range a {
			a[i] = int32(r.IntN(4))
		}
		for i := range b {
			b[i] = int32(r.IntN(4))
		}
		got := runs(a, b, func(int) int32 { return 10 })
		pi, pj := -1, -1
		for _, p := range got {
			if p[0] <= pi || p[1] <= pj || a[p[0]] != b[p[1]] {
				t.Fatalf("%v %v：配对不对 %v", a, b, got)
			}
			pi, pj = p[0], p[1]
		}
		if m, _ := myers(a, b, diffMax); score(got) < max(score(m), 0) {
			t.Fatalf("%v %v：%v 是 %d 分，%v 有 %d 分", a, b, got, score(got), m, score(m))
		}
	}
}

// 一处改动里像的行对在一起，插了、删了一行后面的不错开；都不像时按先后凑对，空着的在后面；太大的也按先后。
func TestPairRows(t *testing.T) {
	show := func(rows []Row) string {
		var b strings.Builder
		for _, r := range rows {
			b.WriteString(map[RowKind]string{Changed: "=", Deleted: "-", Added: "+"}[r.Kind])
		}
		return b.String()
	}
	for _, c := range []struct {
		old, new []string
		want     string
	}{
		{[]string{"x"}, []string{"y"}, "="},
		{[]string{"q", "w"}, []string{"e", "r", "t"}, "==+"},
		{[]string{"q", "w", "z"}, []string{"e"}, "=--"},
		{[]string{"total := sum(items)", "return total, nil"}, []string{"if len(items) == 0 {", "total := sum(items, tax)", "return total, err"}, "+=="},
		{[]string{"// 旧的说明", "a.Tree().chooseOnly(i)"}, []string{"a.Tree().choose(i)"}, "-="},
		{[]string{"\t\treturn total, nil"}, []string{"check(q)", "return total, err"}, "+="},
	} {
		rows := PairRows(c.old, c.new)
		if got := show(rows); got != c.want {
			t.Errorf("%q → %q：%s，应为 %s", c.old, c.new, got, c.want)
		}
	}
	r := rand.New(rand.NewPCG(8, 9))
	for range 500 {
		lines := func(n int) []string {
			out := make([]string, n)
			for i := range out {
				out[i] = "call(" + strings.Repeat(strconv.Itoa(r.IntN(5)), 1+r.IntN(6)) + ")"
			}
			return out
		}
		old, now := lines(r.IntN(80)), lines(r.IntN(80))
		o, n, pairs := 0, 0, 0
		for _, row := range PairRows(old, now) {
			if row.Old >= 0 && row.Old != o || row.New >= 0 && row.New != n || (row.Kind == Changed) != (row.Old >= 0 && row.New >= 0) {
				t.Fatalf("行乱了：%+v（到了 %d、%d）", row, o, n)
			}
			if row.Old >= 0 {
				o++
			}
			if row.New >= 0 {
				n++
			}
			if row.Kind == Changed {
				pairs++
			}
		}
		if o != len(old) || n != len(now) {
			t.Fatalf("%d、%d 行只排了 %d、%d 行", len(old), len(now), o, n)
		}
		if len(old)*len(now) > pairMax && pairs != min(len(old), len(now)) {
			t.Fatalf("太大的应按先后凑对：%d、%d 行凑了 %d 对", len(old), len(now), pairs)
		}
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
	got := Unified(folded(Align(a, b), 3))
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
	// 再从下面往上露 20 行：剩的不够再折，整段展开
	out, _ = FoldRows(rows, 3, map[int]Reveal{31: {Top: 20, Bottom: 20}})
	for _, r := range out {
		if r.Kind == Fold && r.Old >= 31 && r.Old < 71 {
			t.Errorf("两头都露了还折着：%v", r)
		}
	}
}

// 藏的不到 FoldMin 行的不折：折叠条自己占一行，为两三行打断一次不值。
func TestFoldMin(t *testing.T) {
	for _, c := range []struct{ same, folds int }{{2*3 + FoldMin - 1, 0}, {2*3 + FoldMin, 1}} {
		old := []string{"头"}
		for i := range c.same {
			old = append(old, strconv.Itoa(i))
		}
		old = append(old, "尾")
		new := slices.Clone(old)
		new[0], new[len(new)-1] = "改了头", "改了尾"
		n := 0
		for _, r := range folded(Align(old, new), 3) {
			if r.Kind == Fold {
				n++
			}
		}
		if n != c.folds {
			t.Errorf("两处改动之间 %d 行没改（各留 3 行）：折了 %d 段，应 %d", c.same, n, c.folds)
		}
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
		for _, r := range AlignTrim(old, nw, true) {
			if r.Kind == Same && strings.TrimSpace(old[r.Old]) != strings.TrimSpace(nw[r.New]) {
				t.Fatalf("忽略首尾空白时 Same 行不相等：%q vs %q", old[r.Old], nw[r.New])
			}
		}
		_ = Unified(folded(rows, 2))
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

func TestTokens(t *testing.T) {
	if got := Tokens(""); got != nil {
		t.Fatalf("空串 Tokens = %v, 应为 nil", got)
	}
	s := "foo_123  \t中文+=bar_9\n"
	var got []string
	for _, sp := range Tokens(s) {
		got = append(got, s[sp.Start:sp.End])
	}
	if want := []string{"foo_123", "  \t", "中", "文", "+", "=", "bar_9", "\n"}; !slices.Equal(got, want) {
		t.Errorf("Tokens(%q) = %q，应为 %q", s, got, want)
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

// 一个个字从前往后走（CharEnd）和从后往前走（CharStart）停在一样的地方；带组合记号、零宽不连字符的词还是一个词。
func TestChars(t *testing.T) {
	chars := []string{"a", "👨‍👩‍👧", "ẹ́", "🇨🇳", "🇯🇵", "👍🏽", "❤️", "字", "กี้", " ", "🏴\U000E0067\U000E0062\U000E007F", "\xff", "_"}
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		var s string
		ends := []int{0}
		for range r.IntN(8) {
			s += chars[r.IntN(len(chars))]
			ends = append(ends, len(s))
		}
		for i := 1; i < len(ends); i++ {
			if got := CharEnd(s, ends[i-1]); got != ends[i] {
				t.Fatalf("CharEnd(%q, %d) = %d，要 %d", s, ends[i-1], got, ends[i])
			}
			if got := CharStart(s, ends[i]); got != ends[i-1] {
				t.Fatalf("CharStart(%q, %d) = %d，要 %d", s, ends[i], got, ends[i-1])
			}
		}
	}
	for _, w := range []string{"cafés", "हिन्दी", "می‌خواهم"} {
		if got := Tokens(w); len(got) != 1 {
			t.Errorf("%q 切成了 %v", w, got)
		}
	}
}
