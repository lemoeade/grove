package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// ReadStatus：分离 HEAD 直接取 # branch.oid；2 RM / 2 RD 不把旧路径错挂到未暂存项上；冲突记录解析子模块字段。
func TestReadStatusRecords(t *testing.T) {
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

// Status.ChangeAt：同一个路径既有已暂存又有未暂存时给未暂存的那项。
func TestStatusChangeAt(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "changeat")
	r.Write("both.txt", "v1\n")
	r.Write("staged.txt", "v1\n")
	r.Commit("init")

	// both.txt 既有已暂存又有未暂存改动；staged.txt 只有已暂存；new.txt 未跟踪
	r.Write("both.txt", "v2\n")
	r.Write("staged.txt", "v2\n")
	r.Git("add", "both.txt", "staged.txt")
	r.Write("both.txt", "v3\n")
	r.Write("new.txt", "hello\n")

	st, err := ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if ch, ok := st.ChangeAt("both.txt"); !ok || ch.Kind != Unstaged || ch.Path != "both.txt" {
		t.Errorf("both.txt 应优先返回未暂存：%+v ok=%v", ch, ok)
	}
	if ch, ok := st.ChangeAt("staged.txt"); !ok || ch.Kind != Staged {
		t.Errorf("staged.txt：%+v ok=%v", ch, ok)
	}
	if ch, ok := st.ChangeAt("new.txt"); !ok || ch.Kind != Untracked {
		t.Errorf("new.txt：%+v ok=%v", ch, ok)
	}
	if _, ok := st.ChangeAt("missing.txt"); ok {
		t.Error("不存在的路径不应命中")
	}
}
