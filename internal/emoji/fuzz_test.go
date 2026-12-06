package emoji

import (
	"strings"
	"testing"
)

// FuzzEmoji 对 Replace 做模糊测试：保证任意输入都不 panic 且严格保持行数不变。
func FuzzEmoji(f *testing.F) {
	f.Add("done :tada: https://example.com/:id:/x")
	f.Add("<style>\n.a{content:\":tada:\"}\n</style>\n:fire:")
	f.Add("$a :smile: b$ $$:rocket:$$ `a :tada:`")
	f.Add("```a ``b `c <a <b $1 $2 :tada:")
	f.Add("<a href=\"https://x.com/:id:\" title=\"a>b :smile:\">:tada:</a>")

	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 32<<10 {
			return
		}
		got := Replace(src)
		if strings.Count(got, "\n") != strings.Count(src, "\n") {
			t.Fatalf("Replace 改了行数：%d -> %d", strings.Count(src, "\n"), strings.Count(got, "\n"))
		}
	})
}
