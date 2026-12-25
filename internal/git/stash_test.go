package git

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 一次看完好几条贮藏里有几个文件、前两个叫什么：连没跟踪的，改名的只算新名字，有中文和空格的名字照旧，空的贮藏是 0。
func TestPeekStashes(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "st")
	r.Write("a.txt", "1\n")
	r.Write("dir/长 名字.txt", "一\n二\n三\n四\n五\n六\n七\n八\n")
	r.Commit("base")
	r.Write("a.txt", "x\n") // 暂存了又改回去：和 HEAD 一样，是空的
	r.Git("add", "a.txt")
	r.Write("a.txt", "1\n")
	r.Git("stash", "push", "-q")
	r.Git("mv", "dir/长 名字.txt", "dir/新 名字.txt")
	r.Git("stash", "push", "-q", "-m", "改名")
	r.Write("a.txt", "2\n")
	r.Write("n1.txt", "n\n")
	r.Write("sub/n2.txt", "n\n")
	r.Git("stash", "push", "-q", "-u")
	ctx := context.Background()
	ss, more, err := readStashes(ctx, r.Root)
	if err != nil || more != 0 || len(ss) != 3 {
		t.Fatalf("%+v %d %v", ss, more, err)
	}
	if ss[0].New == "" || ss[1].New != "" || ss[0].Note() != "" || ss[1].Note() != "改名" {
		t.Errorf("新文件的提交、说明：%+v", ss)
	}
	got, err := PeekStashes(ctx, r.Root, ss)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []StashPeek{{3, []string{"a.txt", "n1.txt"}}, {1, []string{"新 名字.txt"}}, {0, nil}} {
		if p := got[ss[i].Hash]; p.N != want.N || !slices.Equal(p.Names, want.Names) {
			t.Errorf("第 %d 条 %+v，该是 %+v", i, p, want)
		}
	}
	if got, err := PeekStashes(ctx, r.Root, nil); got != nil || err != nil {
		t.Errorf("没有贮藏：%v %v", got, err)
	}
}

// 列出来的只有最近 MaxStashes 条，剩下的有几条照样数得出来。
func TestStashMore(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "st")
	r.Write("a.txt", "1\n")
	r.Commit("base")
	for i := range MaxStashes + 3 {
		if i == MaxStashes { // 正好 50 条：一条不少
			if ss, more, err := readStashes(context.Background(), r.Root); len(ss) != MaxStashes || more != 0 || err != nil {
				t.Fatalf("%d 条，还有 %d 条，%v", len(ss), more, err)
			}
		}
		r.Write("a.txt", fmt.Sprintf("改 %d\n", i))
		r.Git("stash", "push", "-q")
	}
	ss, more, err := readStashes(context.Background(), r.Root)
	if err != nil || len(ss) != MaxStashes || more != 3 {
		t.Fatalf("%d 条，还有 %d 条，%v", len(ss), more, err)
	}
	if x := (Extra{Stashes: ss, StashMore: more}); x.StashCount() != MaxStashes+3 {
		t.Errorf("数是 %d", x.StashCount())
	}
}
