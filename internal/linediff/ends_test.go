package linediff

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

// cut 把 s 切成 1..most 个字节一段（切在字符中间也行）。
func cut(r *rand.Rand, s string, most int) (out []string) {
	for s != "" {
		n := min(len(s), 1+r.IntN(most))
		out, s = append(out, s[:n]), s[n:]
	}
	return out
}

// Ends 不管两边怎么切段，都和整份按字符比的一样：两段一样、不重叠、不切开字符，也不能再长。
func TestEnds(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	words := []string{"a", "b", "\n", "中", "人", "一", "什", "é", "©", "😀", "😁"}
	text := func(n int) string {
		var sb strings.Builder
		for range n {
			sb.WriteString(words[r.IntN(len(words))])
		}
		return sb.String()
	}
	check := func(a, b string, pre, suf int) {
		t.Helper()
		wp := 0
		for wp < min(len(a), len(b)) {
			ra, n := utf8.DecodeRuneInString(a[wp:])
			if rb, _ := utf8.DecodeRuneInString(b[wp:]); ra != rb {
				break
			}
			wp += n
		}
		ws := 0
		for ws < min(len(a), len(b))-wp {
			ra, n := utf8.DecodeLastRuneInString(a[wp : len(a)-ws])
			if rb, _ := utf8.DecodeLastRuneInString(b[wp : len(b)-ws]); ra != rb {
				break
			}
			ws += n
		}
		if pre != wp || suf != ws {
			t.Fatalf("Ends(%q, %q) = %d, %d，要 %d, %d", a, b, pre, suf, wp, ws)
		}
	}
	for _, c := range [][2]string{
		{"", ""}, {"", "中"}, {"中", ""}, {"same 中", "same 中"}, {"a中b", "a人b"}, {"aéx", "a©x"}, {"a一b", "a什b"}, {"x😀y", "x😁y"},
		{"aaa", "aa"}, {"中文", "前面中文"}, {"中文", "中文后面"}, {"a中😀b", "ab"},
	} {
		for most := 1; most < 6; most++ {
			pre, suf := Ends(cut(r, c[0], most), cut(r, c[1], most))
			check(c[0], c[1], pre, suf)
		}
	}
	for range 5000 {
		head, tail := text(r.IntN(30)), text(r.IntN(30))
		a, b := head+text(r.IntN(4))+tail, head+text(r.IntN(4))+tail
		pre, suf := Ends(cut(r, a, 1+r.IntN(40)), cut(r, b, 1+r.IntN(40)))
		check(a, b, pre, suf)
	}
}
