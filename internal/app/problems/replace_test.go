package problems

import (
	"cmp"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// rows 是 n 条只差行号的问题。
func rows(n int) []Problem {
	ps := make([]Problem, n)
	for i := range ps {
		ps[i] = Problem{Line: i + 1, Msg: "x"}
	}
	return ps
}

// countOf 是来源 lang 下文件 rel 留着的问题数（所有仓库）。
func countOf(p *State, lang, rel string) int {
	n := 0
	for s, files := range p.byFile {
		if s.lang == lang {
			n += len(files[rel])
		}
	}
	return n
}

// 到了上限，刚报的文件优先：腾掉别的文件（按仓库、文件倒着整个拿掉），而不是把新报的截没。
func TestReplaceFileCap(t *testing.T) {
	const lang, limit = "lsp:x", 10
	a, b := lintSet{"/r/a", lang}, lintSet{"/r/b", lang}
	other := lintSet{"/r/a", "lsp:y"}
	p := &State{}
	p.replaceFile(a, "a1.go", rows(4), limit)
	p.replaceFile(a, "a2.go", rows(3), limit)
	p.replaceFile(b, "b1.go", rows(3), limit)
	p.replaceFile(other, "a1.go", rows(5), limit) // 别的来源不占这个来源的额度
	if n := countOf(p, lang, "b1.go"); n != 3 {
		t.Fatalf("b1.go = %d, want 3", n)
	}

	// 新文件报 2 条：总数 12 > 10，倒着第一个是 /r/b 的 b1.go，整个腾掉
	changed, ev := p.replaceFile(a, "a3.go", rows(2), limit)
	if !changed {
		t.Fatal("changed = false")
	}
	if n := countOf(p, lang, "a3.go"); n != 2 {
		t.Fatalf("new file a3.go = %d, want 2 (it must not be dropped at the cap)", n)
	}
	if n := countOf(p, lang, "b1.go"); n != 0 || !ev[filepath.Join("/r/b", "b1.go")] || len(ev) != 1 {
		t.Fatalf("b1.go = %d, evicted %v; want b1.go evicted", n, ev)
	}
	if countOf(p, lang, "a1.go") != 4 || countOf(p, lang, "a2.go") != 3 || countOf(p, "lsp:y", "a1.go") != 5 {
		t.Fatalf("other files changed: %v", p.byFile)
	}

	// 已有的文件变多：腾倒着最后的 a3.go（2 条）还不够，再腾 a2.go
	_, ev = p.replaceFile(a, "a1.go", rows(8), limit)
	if n := countOf(p, lang, "a1.go"); n != 8 {
		t.Fatalf("growing a1.go = %d, want 8", n)
	}
	if !ev[filepath.Join("/r/a", "a3.go")] || !ev[filepath.Join("/r/a", "a2.go")] || len(ev) != 2 {
		t.Fatalf("evicted %v, want a3.go and a2.go", ev)
	}

	// 一个文件自己就超过上限时才截它
	p.replaceFile(b, "big.go", rows(limit+5), limit)
	if n := countOf(p, lang, "big.go"); n != limit {
		t.Fatalf("big.go = %d, want %d", n, limit)
	}
	total := 0
	for s, cnt := range p.counts {
		if s.lang == lang {
			total += cnt
		}
	}
	if total != limit {
		t.Fatalf("total = %d, want %d", total, limit)
	}

	// 清空一个文件：没有腾别的
	if changed, ev := p.replaceFile(b, "big.go", nil, limit); !changed || ev != nil || countOf(p, lang, "big.go") != 0 {
		t.Fatalf("clearing: changed=%v evicted=%v", changed, ev)
	}
	if changed, _ := p.replaceFile(b, "big.go", nil, limit); changed {
		t.Fatal("clearing again changed")
	}
}

// 一个服务器的问题到了上限以后，每再报一个文件都要腾掉一个。不能每次都把这个来源所有有问题的文件收齐、排一遍：
// 一万个文件各一条时一次要几毫秒，在主线程上，服务器接着把剩下的几千上万个文件报完就是十几秒到几十秒。
// 腾的还是按 仓库、文件 倒着数的头几个，和每次都排一遍的一样。
func TestReplaceFileCapFlood(t *testing.T) {
	// 结果：小上限下随机地报、清空、整个仓库拿掉，每一步留下的文件和条数都和“收齐、排序、从后面腾”的一样
	const lang, limit = "lsp:x", 40
	type key struct{ root, rel string }
	ref := map[key]int{}
	refReplace := func(k key, n int) {
		delete(ref, k)
		if n == 0 {
			return
		}
		n = min(n, limit)
		over := n - limit
		var keys []key
		for q, c := range ref {
			over += c
			keys = append(keys, q)
		}
		slices.SortFunc(keys, func(x, y key) int { return cmp.Or(cmp.Compare(y.root, x.root), cmp.Compare(y.rel, x.rel)) })
		for _, q := range keys {
			if over <= 0 {
				break
			}
			over -= ref[q]
			delete(ref, q)
		}
		ref[k] = n
	}
	p := &State{}
	rng := rand.New(rand.NewSource(5))
	roots := []string{"/r/a", "/r/b", "/r/c"}
	for step := range 4000 {
		k := key{roots[rng.Intn(len(roots))], fmt.Sprintf("d%d/f%02d.go", rng.Intn(3), rng.Intn(30))}
		switch r := rng.Intn(100); {
		case r < 1: // 这个服务器在一个仓库里的都拿掉（停了、重启）
			p.drop(lang, k.root, false)
			for q := range ref {
				if q.root == k.root {
					delete(ref, q)
				}
			}
		case r < 15:
			p.replaceFile(lintSet{k.root, lang}, k.rel, nil, limit)
			refReplace(k, 0)
		default:
			n := 1 + rng.Intn(6)
			if r == 99 {
				n = limit + 3 // 一个文件自己就超了
			}
			p.replaceFile(lintSet{k.root, lang}, k.rel, rows(n), limit)
			p.replaceFile(lintSet{k.root, "lsp:y"}, k.rel, rows(n), limit) // 别的来源各算各的
			refReplace(k, n)
		}
		got := map[key]int{}
		for s, files := range p.byFile {
			if s.lang == lang {
				for rel, ps := range files {
					got[key{s.root, rel}] = len(ps)
				}
			}
		}
		if len(got) != len(ref) {
			t.Fatalf("第 %d 步：留着 %d 个文件，该是 %d 个", step, len(got), len(ref))
		}
		for q, n := range ref {
			if got[q] != n {
				t.Fatalf("第 %d 步：%s 里的 %s 留着 %d 条，该是 %d 条", step, q.root, q.rel, got[q], n)
			}
		}
	}

	// 花的工夫：真的上限，一个文件一条，报满以后再报 1500 个文件
	const more = 1500
	p = &State{}
	set := lintSet{"/r/monorepo", "lsp:gopls"}
	rel := func(i int) string { return fmt.Sprintf("services/pkg%03d/internal/handlers/handler_%05d.go", i%977, i) }
	start := testutil.CPUTime(t) // 不用墙上时间：机器忙时等核的那段会算进来
	for i := range lspMaxPerSrv + more {
		p.replaceFile(set, rel(i), rows(1), lspMaxPerSrv)
	}
	el := testutil.CPUTime(t) - start
	if n := p.counts[set]; n != lspMaxPerSrv || len(p.byFile[set]) != lspMaxPerSrv || len(p.byFile[set][rel(lspMaxPerSrv+more-1)]) != 1 {
		t.Fatalf("留着 %d 条、%d 个文件，该是 %d；刚报的那个文件要留着", n, len(p.byFile[set]), lspMaxPerSrv)
	}
	t.Logf("报满 %d 条以后再报 %d 个文件：%v", lspMaxPerSrv, more, el)
	if budget := testutil.Budget(500 * time.Millisecond); el > budget {
		t.Fatalf("报满 %d 条以后再报 %d 个文件花了 %v，超过预算 %v", lspMaxPerSrv, more, el, budget)
	}
}
