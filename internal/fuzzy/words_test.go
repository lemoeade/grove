package fuzzy

import (
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for _, c := range []struct {
		q, s string
		hits []int // nil = 对不上
	}{
		{"push", "Push", []int{0, 1, 2, 3}},
		{"push", "Force Push (--force-with-lease)…", []int{6, 7, 8, 9}},
		{"pull", "Sync (Pull, then Push)", []int{6, 7, 8, 9}},
		{"stall", "Stage All", []int{0, 1, 6, 7, 8}},
		{"foldall", "foldAll", []int{0, 1, 2, 3, 4, 5, 6}},
		{"all stage", "Stage All", []int{0, 1, 2, 3, 4, 6, 7, 8}},
		{"推送", "强制推送…", []int{6, 9}},
		{"切到", "切到仓库 web", []int{0, 3}},
		{"web", "切到仓库 web", []int{13, 14, 15}},
		{"gc", "Git Commit", []int{0, 4}},
		{"push", "Pop Up Shell", nil},         // 四个字拆三截
		{"ush", "Push", nil},                  // 半个词
		{"main", "Markdown Preview Pin", nil}, // 零散凑齐的
		{"cap", "Commit and Push", nil},       // 三个字拆三截，太碎
		{"push main", "Push", nil},
		{"", "Push", nil},
	} {
		_, hits, ok := Words(c.q, c.s)
		if ok != (c.hits != nil) || !slices.Equal(hits, c.hits) {
			t.Errorf("Words(%q, %q) = %v %v，应是 %v", c.q, c.s, hits, ok, c.hits)
		}
	}
	// 名字就是查询的排最前，开头的在中间的前面，省略号不算
	order := []string{"Push", "Push Tags", "Force Push", "Commit and Pushing"}
	last := 1 << 20
	for _, s := range order {
		sc, _, ok := Words("push", s)
		if !ok || sc >= last {
			t.Errorf("%q 的分 %d 没有比前一个低（%d）", s, sc, last)
		}
		last = sc
	}
	for q, s := range map[string]string{"new branch": "New Branch…", "fetch": "Fetch (--prune)", "抓取": "抓取（fetch --prune）", "force push": "Force Push (--force-with-lease)…"} {
		if sc, _, _ := Words(q, s); sc < WordsExact {
			t.Errorf("%q 就是 %q，省略号和括号里的说明不该算：%d", q, s, sc)
		}
	}
}

// 拆开存的名字（macOS 的目录名）照样对得上，下标是原来的里的；一大段粘进来的字不去拆。
func TestWordsNFD(t *testing.T) {
	const name = "cafe\u0301-app" // café-app
	for q, want := range map[string][]int{"café": {0, 1, 2, 3}, "café app": {0, 1, 2, 3, 7, 8, 9}, "caféa": {0, 1, 2, 3, 7}} {
		_, hits, ok := Words(q, name)
		if !ok || !slices.Equal(hits, want) {
			t.Errorf("Words(%q) = %v %v，应是 %v", q, hits, ok, want)
		}
	}
	if sc, _, _ := Words("café-app", name); sc < WordsExact {
		t.Errorf("整个名字都敲了：%d", sc)
	}
	if !Tight(name, []int{0, 1, 2, 3}) || !Tight("e\u0301e\u0301e\u0301e\u0301.go", []int{0, 3, 6, 9}) {
		t.Error("拆开存的字连着命中，不该算拆碎了")
	}
	long := strings.Repeat("push ", 100000)
	if n := testing.AllocsPerRun(1, func() { Words(long, "Push") }); n > 0 {
		t.Errorf("粘进来的长文字还在拆：分配了 %v 次", n)
	}
}

func TestTight(t *testing.T) {
	for _, c := range []struct {
		q, s string
		want bool
	}{
		{"util", "one/x/util.go", true},
		{"til", "one/x/util.go", true},
		{"two util", "two/y/util.go", true},
		{"appgo", "one/internal/app/app.go", true},
		{"commit", "src/core/memory/limits.ts", false},
		{"推送", "docs/推送说明.md", true},
		{"push", "web/page/user/shell.ts", false}, // 每一截都在词首，但太碎
	} {
		_, hits, ok := New(c.q).Match(c.s, 0)
		if !ok {
			t.Fatalf("%q 对不上 %q", c.q, c.s)
		}
		if got := Tight(c.s, hits); got != c.want {
			t.Errorf("Tight(%q, %q) = %v（命中 %v）", c.q, c.s, got, hits)
		}
	}
}
