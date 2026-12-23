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
	for q, s := range map[string]string{"cafe": name, "éééé": "e\u0301e\u0301e\u0301e\u0301.go", "eeee": "e\u0301e\u0301e\u0301e\u0301.go"} {
		if _, tight, ok := New(q).Rank(s, 0); !ok || !tight {
			t.Errorf("%q 在 %q 里：拆开存的字连着命中，不该算拆碎了", q, s)
		}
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
		{"util two", "two/y/util.go", true},
		{"utl two", "two/y/util.go", false}, // 有一个词是凑的
		{"appgo", "one/internal/app/app.go", true},
		{"commit", "src/core/memory/limits.ts", false},
		{"推送", "docs/推送说明.md", true},
		{"推明", "docs/推送说明.md", true},              // 中文每个字都算词首
		{"push", "web/page/user/shell.ts", false}, // 每一截都在词首，但太碎
		{"index", "src/index.ts", true},
		{"index", "src/OrderList/index.ts", true},
		{"index", "src/CreditCardExpirationDateInput.tsx", false},
		// 名字里只凑得齐，目录里、更后面有对得齐的
		{"api", "web/api/CreditCardExpirationDateInput.tsx", true},
		{"list", "lib/test/list/a.ts", true},
		{"接口", "接一下口/接口/说明.md", true},
	} {
		if _, tight, ok := New(c.q).Rank(c.s, nameAt(c.s)); !ok || tight != c.want {
			t.Errorf("%q 在 %q 里：匹配 %v，对得齐 %v，该是 %v", c.q, c.s, ok, tight, c.want)
		}
	}
	// 挑的是对得齐的那段，标字也标在那里
	if _, hits, _ := New("api").MatchPath("web/api/CreditCardExpirationDateInput.tsx", 8); !slices.Equal(hits, []int{4, 5, 6}) {
		t.Errorf("api 标在 %v，该是目录那里", hits)
	}
}

// 敲了几个词：先后不管，每个词都要有；名字里都有的、先后一样的在前面。
func TestAnyOrder(t *testing.T) {
	for _, c := range []struct {
		q, s string
		hits []int
	}{
		{"button design", "design/Button.tsx", []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 12}},
		{"design button", "design/Button.tsx", []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 12}},
		{"tsx  but ", "design/Button.tsx", []int{7, 8, 9, 14, 15, 16}},
		{"bu butt", "design/Button.tsx", []int{7, 8, 9, 10}}, // 两个词命中同一处，字只标一次
		{"文件 树", "界面/树和文件.md", []int{7, 13, 16}},
		{"button list", "design/Button.tsx", nil},
	} {
		sc, hits, ok := New(c.q).MatchPath(c.s, nameAt(c.s))
		if ok != (c.hits != nil) || !slices.Equal(hits, c.hits) {
			t.Errorf("%q 在 %q 里：%v %v，该是 %v", c.q, c.s, hits, ok, c.hits)
		}
		if got, _, rok := New(c.q).RankPathBytes([]byte(c.s), nameAt(c.s)); got != sc || rok != ok {
			t.Errorf("%q 在 %q 里：RankPathBytes %d %v，MatchPath %d %v", c.q, c.s, got, rok, sc, ok)
		}
	}
	if got := rank("user list", []string{"src/ListUser.tsx", "src/UserListRow.tsx", "user/x/list.tsx", "src/UserList.tsx"}); !slices.Equal(got,
		[]string{"src/UserList.tsx", "src/UserListRow.tsx", "user/x/list.tsx", "src/ListUser.tsx"}) {
		t.Errorf("user list：%v", got)
	}
}
