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

// 冲突记录里看得出是哪一种：两边都有（都改了、都加了）、只有一边有（另一边删了、改了名）、哪边都没有；工作区里没有的是 Gone。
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

	type sides struct {
		noHead, noIn, one, gone bool
	}
	read := func() map[string]sides {
		st, err := ReadStatus(context.Background(), r.Root)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]sides{}
		for _, ch := range st.Changes {
			if ch.Kind == Conflict {
				got[ch.Path] = sides{ch.NoHead(), ch.NoIn(), ch.OneSide(), ch.Gone}
			}
		}
		return got
	}
	want := map[string]sides{
		"both.txt": {}, "added.txt": {},
		"ours-gone.txt": {noHead: true, one: true}, "theirs-gone.txt": {noIn: true, one: true},
		"moved.txt": {noHead: true, noIn: true, gone: true},
		"main.txt":  {noIn: true, one: true}, "side.txt": {noHead: true, one: true},
	}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Errorf("合并停下: %v，应为 %v", got, want)
	}
	if err := os.Remove(filepath.Join(r.Root, "both.txt")); err != nil {
		t.Fatal(err)
	}
	want["both.txt"] = sides{gone: true}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Errorf("删了 both.txt: %v，应为 %v", got, want)
	}
}

// ReadConflict 认得出工作区里现在的是哪一份：git 停下来时写的、整个换成一边的都不算手工改过；改了一个字、手工解决了的算。
func TestReadConflict(t *testing.T) {
	t.Parallel()
	const file = "1 冲突:的.txt" // 名字像 pathspec、像 rev:path 的
	r := testutil.ConflictRepo(t, "copies", file, "1\n2\n", "1\n我的\n", "1\n他们的\n")
	read := func(when string) ConflictCopies {
		t.Helper()
		c, ok, err := ReadConflict(t.Context(), r.Root, file)
		if err != nil || !ok || c.Base == "" || c.Head == "" || c.In == "" {
			t.Fatalf("%s: %+v %v %v", when, c, ok, err)
		}
		return c
	}
	if c := read("停下时"); c.Work == "" || c.Work == c.Head || c.Work == c.In || c.Touched() {
		t.Errorf("git 写的带标记的那份不算手工改过：%+v", c)
	}
	r.Git("checkout", "-q", "--ours", "--", file)
	if c := read("用 HEAD 的"); c.Work != c.Head || c.Touched() {
		t.Errorf("换成了 HEAD 那边的：%+v", c)
	}
	r.Git("checkout", "-q", "--theirs", "--", file)
	if c := read("用合进来的"); c.Work != c.In || c.Touched() {
		t.Errorf("换成了合进来的：%+v", c)
	}
	r.Write(file, "1\n手工\n")
	if c := read("手工改了"); !c.Touched() {
		t.Errorf("手工改过：%+v", c)
	}
	if err := os.Remove(filepath.Join(r.Root, file)); err != nil {
		t.Fatal(err)
	}
	if c := read("删了"); c.Work != "" || c.Touched() {
		t.Errorf("工作区里没有了：%+v", c)
	}
	r.Git("add", "-A")
	if c, ok, err := ReadConflict(t.Context(), r.Root, file); ok || err != nil {
		t.Errorf("已经不是冲突了：%+v %v", c, err)
	}
}
