package git

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// ReadStatus：分离 HEAD 直接取 # branch.oid；2 RM / 2 RD 不把旧路径错挂到未暂存项上；冲突记录解析子模块字段。
func TestReadStatusRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := testutil.NewRepo(t, "stfix")
	r.Write("old.txt", "1\n2\n3\n4\n5\n6\n7\n8\n")
	r.Commit("init")
	head := r.Git("rev-parse", "HEAD")

	// 分离 HEAD 直接从 # branch.oid 解析
	r.Git("checkout", "-q", "--detach", head)
	st, err := ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if want := "(detached " + Short(head) + ")"; st.Branch != want {
		t.Errorf("分离 HEAD：%q，应为 %q", st.Branch, want)
	}

	// 2 RM：先暂存重命名，再在工作区修改新文件 —— 未暂存项的 Orig 必须为空，LoadDiffContent 才能读 :new.txt
	r.Git("mv", "old.txt", "new.txt")
	r.Write("new.txt", "1\n2\n3\n4\n5\n6\n7\n改了\n")
	st, err = ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	var stagedCh, unstagedCh *Change
	for i := range st.Changes {
		switch st.Changes[i].Kind {
		case Staged:
			stagedCh = &st.Changes[i]
		case Unstaged:
			unstagedCh = &st.Changes[i]
		}
	}
	if stagedCh == nil || stagedCh.Code != 'R' || stagedCh.Path != "new.txt" || stagedCh.Orig != "old.txt" {
		t.Fatalf("2 RM 已暂存项不对：%+v", stagedCh)
	}
	if unstagedCh == nil || unstagedCh.Code != 'M' || unstagedCh.Path != "new.txt" || unstagedCh.Orig != "" {
		t.Fatalf("2 RM 未暂存项不应带 Orig：%+v", unstagedCh)
	}
	dc, err := LoadDiffContent(ctx, r.Root, *unstagedCh, MaxDiffBytes)
	if err != nil {
		t.Fatalf("2 RM 未暂存 LoadDiffContent 失败：%v", err)
	}
	if string(dc.Old) != "1\n2\n3\n4\n5\n6\n7\n8\n" || string(dc.New) != "1\n2\n3\n4\n5\n6\n7\n改了\n" {
		t.Errorf("2 RM 未暂存内容不对：%q → %q", dc.Old, dc.New)
	}

	// 2 RD：暂存重命名后在工作区删掉新文件
	if err := os.Remove(filepath.Join(r.Root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	st, err = ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	unstagedCh = nil
	for i := range st.Changes {
		if st.Changes[i].Kind == Unstaged {
			unstagedCh = &st.Changes[i]
		}
	}
	if unstagedCh == nil || unstagedCh.Code != 'D' || unstagedCh.Orig != "" {
		t.Fatalf("2 RD 未暂存项不对：%+v", unstagedCh)
	}
	if dc, err := LoadDiffContent(ctx, r.Root, *unstagedCh, MaxDiffBytes); err != nil || string(dc.Old) != "1\n2\n3\n4\n5\n6\n7\n8\n" || len(dc.New) != 0 {
		t.Errorf("2 RD 未暂存 diff：%+v %v", dc, err)
	}

	// u 冲突记录解析 Sub 字段
	raw := []byte("# branch.oid 0123456789abcdef0123456789abcdef01234567\x00# branch.head (detached)\x00" +
		"u UU SC.. 160000 160000 160000 160000 aaa bbb ccc vendor/sub\x00")
	parsed := parseStatus(raw)
	if parsed.Branch != "(detached 0123456)" || len(parsed.Changes) != 1 || parsed.Changes[0].Kind != Conflict ||
		parsed.Changes[0].Path != "vendor/sub" || parsed.Changes[0].Sub != "C.." {
		t.Errorf("u 冲突子模块解析不对：%+v", parsed)
	}
}

// 冲突记录里看得出是哪一种：两边都有的（都改了、都加了）有标记；只有一边有的 OneSide；工作区里没有的 Gone。
func TestConflictSides(t *testing.T) {
	t.Parallel()
	r := testutil.NewRepo(t, "sides")
	for _, f := range []string{"both.txt", "ours-gone.txt", "theirs-gone.txt", "moved.txt"} {
		r.Write(f, "1\n2\n3\n4\n5\n6\n")
	}
	r.Commit("init")
	r.Git("checkout", "-q", "-b", "side")
	r.Write("both.txt", "side\n")
	r.Write("added.txt", "side\n")
	r.Write("ours-gone.txt", "side\n")
	r.Git("rm", "-q", "theirs-gone.txt")
	r.Git("mv", "moved.txt", "side.txt")
	r.Commit("side")
	r.Git("checkout", "-q", "-")
	r.Write("both.txt", "main\n")
	r.Write("added.txt", "main\n")
	r.Write("theirs-gone.txt", "main\n")
	r.Git("rm", "-q", "ours-gone.txt")
	r.Git("mv", "moved.txt", "main.txt")
	r.Commit("main")
	r.GitFails("merge", "side")

	read := func() map[string][2]bool {
		st, err := ReadStatus(context.Background(), r.Root)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][2]bool{}
		for _, ch := range st.Changes {
			if ch.Kind == Conflict {
				got[ch.Path] = [2]bool{ch.OneSide, ch.Gone}
			}
		}
		return got
	}
	want := map[string][2]bool{
		"both.txt": {false, false}, "added.txt": {false, false},
		"ours-gone.txt": {true, false}, "theirs-gone.txt": {true, false},
		"moved.txt": {true, true}, "main.txt": {true, false}, "side.txt": {true, false},
	}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Errorf("合并停下: %v，应为 %v", got, want)
	}
	if err := os.Remove(filepath.Join(r.Root, "both.txt")); err != nil {
		t.Fatal(err)
	}
	want["both.txt"] = [2]bool{false, true}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Errorf("删了 both.txt: %v，应为 %v", got, want)
	}
}
