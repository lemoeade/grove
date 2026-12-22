package git

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestStatusByPath：ByPath 查到的和 ChangeAt 一条条查的一样（同一个路径上有几条时也是）。
func TestStatusByPath(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(1))
	kinds := []Kind{Staged, Unstaged, Untracked, Conflict}
	for range 500 {
		var st Status
		for range rng.Intn(12) {
			st.Changes = append(st.Changes, Change{Path: fmt.Sprintf("d/f%d", rng.Intn(5)), Kind: kinds[rng.Intn(len(kinds))], Code: byte('A' + rng.Intn(4))})
		}
		by := st.ByPath()
		for i := range 6 {
			p := fmt.Sprintf("d/f%d", i)
			want, ok := st.ChangeAt(p)
			got, has := by[p]
			if ok != has || got != want {
				t.Fatalf("%s：ByPath %+v（%v），ChangeAt %+v（%v）\n%+v", p, got, has, want, ok, st.Changes)
			}
		}
	}
}

// TestCanMergeManyUntracked：限定路径读回来几万个单独列着的未跟踪文件（没进 .gitignore 的产物目录）时，核对能不能拼回去
// 不是文件数的平方（以前每个文件扫一遍上次的状态，四万个要十秒）。
func TestCanMergeManyUntracked(t *testing.T) {
	const n = 40000
	var prev Status
	for i := range n {
		prev.Changes = append(prev.Changes, Change{Path: fmt.Sprintf("out/f%05d.o", i), Kind: Untracked, Code: '?'})
	}
	prev.Untracked = n
	scoped := Status{Changes: prev.Changes[n/2:], Untracked: n - n/2}
	start := testutil.CPUTime(t) // 按 CPU 时间算：机器忙时墙上时间慢好几倍
	ok := canMerge(prev, scoped)
	if el := testutil.CPUTime(t) - start; el > testutil.Budget(300*time.Millisecond) {
		t.Errorf("核对 %d 个未跟踪文件用了 %v CPU", n, el)
	}
	if !ok {
		t.Error("上次就单独列着的未跟踪文件，应该能拼回去")
	}
	scoped.Changes = append(scoped.Changes[:len(scoped.Changes):len(scoped.Changes)], Change{Path: "out/new.o", Kind: Untracked, Code: '?'})
	if canMerge(prev, scoped) {
		t.Error("上次没有的未跟踪文件可能折叠在上层目录里，不该拼")
	}
}
