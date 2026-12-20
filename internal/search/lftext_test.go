package search

import (
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
)

// breaks 和 lf 是为了保住字节位置另写的换行读法：表达式自己不要 \r 时，合起来读出的文字和 textenc.LF 一样
// （生成的文字里 \n、\r\n、单独的 \r、空行、没有最后的换行混着），breaks 不改长度。
func TestBreaksLikeLF(t *testing.T) {
	texts := testutil.BreakTexts(3000)
	for _, q := range []Query{{Text: "a"}, {Text: `a$`, Regexp: true}, {Text: "a\nb"}} {
		m, err := Compile(q)
		if err != nil || m.wantsCR() {
			t.Fatalf("%+v：%v %v", q, err, m.wantsCR())
		}
		for _, s := range texts {
			b := m.breaks([]byte(s))
			if len(b) != len(s) {
				t.Fatalf("%+v %q：breaks 改了长度 %q", q, s, b)
			}
			if got, want := string(m.lf(b).text), textenc.LF(s); got != want {
				t.Fatalf("%+v %q：lf(breaks) 是 %q，textenc.LF 是 %q", q, s, got, want)
			}
		}
	}
	t.Logf("比了 %d 段 × 3 种表达式", len(texts))
}
