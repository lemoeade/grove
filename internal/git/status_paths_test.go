package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

func assertStatusEqual(t *testing.T, label string, got, want Status) {
	t.Helper()
	if got.Branch != want.Branch || got.HeadOID != want.HeadOID ||
		got.Ahead != want.Ahead || got.Behind != want.Behind || got.HasAB != want.HasAB ||
		got.Count != want.Count || got.Conflicts != want.Conflicts ||
		got.Staged != want.Staged || got.Unstaged != want.Unstaged || got.Untracked != want.Untracked ||
		got.HasDirs() != want.HasDirs() || !slices.Equal(got.Changes, want.Changes) {
		t.Fatalf("%s 不一致:\n got: %+v\nwant: %+v", label, got, want)
	}
	for _, ch := range want.Changes {
		gc, gok := got.ChangeAt(ch.Path)
		wc, wok := want.ChangeAt(ch.Path)
		if gok != wok || gc != wc {
			t.Fatalf("%s ChangeAt(%q) 不一致: got=(%+v,%v) want=(%+v,%v)", label, ch.Path, gc, gok, wc, wok)
		}
	}
	if _, ok := got.ChangeAt("__nonexistent__"); ok {
		t.Fatalf("%s ChangeAt 不存在路径应返回 false", label)
	}
}

// TestReadStatusPathsOracle 把 ReadStatusPaths 在各种工作区/暂存/未跟踪/删除/嵌套/重命名/冲突变更下
// 的输出与全量 ReadStatus 逐字段对比。
func TestReadStatusPathsOracle(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "status-oracle")
	t.Cleanup(func() { ClosePool(r.Root) })

	r.Write("root.txt", "root-v1\n")
	r.Write("a/one.txt", "one-v1\n")
	r.Write("a/two.txt", "two-v1\n")
	r.Write("b/sub/deep.txt", "deep-v1\n")
	r.Write("c/stay.txt", "stay-v1\n")
	r.Commit("init")

	prev, err := ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}

	check := func(label string, paths []string) {
		t.Helper()
		got, err := ReadStatusPaths(ctx, r.Root, prev, paths)
		if err != nil {
			t.Fatalf("%s ReadStatusPaths: %v", label, err)
		}
		want, err := ReadStatus(ctx, r.Root)
		if err != nil {
			t.Fatalf("%s ReadStatus: %v", label, err)
		}
		assertStatusEqual(t, label, got, want)
		prev = got
	}

	// 1. 修改已跟踪的嵌套文件
	r.Write("a/one.txt", "one-v2\n")
	check("修改已跟踪嵌套文件", []string{"a/one.txt"})

	// 2. 暂存 + 再修改同一文件（MM：同时存在 Staged 与 Unstaged）
	r.Git("add", "a/one.txt")
	r.Write("a/one.txt", "one-v3\n")
	check("暂存后又修改同文件", []string{"a"})

	// 3. 把工作区改回与索引一致（只剩 Staged）
	r.Write("a/one.txt", "one-v2\n")
	check("工作区改回与索引一致", []string{"a/one.txt"})

	// 4. 删除已跟踪文件
	if err := os.Remove(filepath.Join(r.Root, "b/sub/deep.txt")); err != nil {
		t.Fatal(err)
	}
	check("删除已跟踪文件", []string{"b/sub/deep.txt"})

	// 5. 顶层未跟踪文件：新建、修改、删除
	r.Write("top-untracked.txt", "u1\n")
	check("新建顶层未跟踪文件", []string{"top-untracked.txt"})
	r.Write("top-untracked.txt", "u2\n")
	check("修改顶层未跟踪文件", []string{"top-untracked.txt"})
	if err := os.Remove(filepath.Join(r.Root, "top-untracked.txt")); err != nil {
		t.Fatal(err)
	}
	check("删除顶层未跟踪文件", []string{"top-untracked.txt"})

	// 6. 已跟踪目录里新建未跟踪文件，随后修改与删除
	r.Write("a/extra.txt", "extra-1\n")
	check("已跟踪目录新建未跟踪文件", []string{"a/extra.txt"})
	r.Write("a/extra.txt", "extra-2\n")
	check("已跟踪目录修改未跟踪文件", []string{"a/extra.txt"})
	if err := os.Remove(filepath.Join(r.Root, "a/extra.txt")); err != nil {
		t.Fatal(err)
	}
	check("已跟踪目录删除未跟踪文件", []string{"a/extra.txt"})

	// 7. 全新未跟踪目录：按文件路径触发折叠（必须回退并折叠成 newdir/），再修改其内文件，最后删掉
	r.Write("newdir/sub/f.txt", "nd-1\n")
	check("全新未跟踪目录(文件路径)", []string{"newdir/sub/f.txt"})
	if !prev.HasDirs() {
		t.Fatalf("期望折叠为未跟踪目录 newdir/，实际 %+v", prev.Changes)
	}
	// 同时改一个无关已跟踪文件（不命中 newdir/，仍可走增量快路径）
	r.Write("c/stay.txt", "stay-v2\n")
	check("存在未跟踪目录时改无关文件", []string{"c/stay.txt"})
	// 改未跟踪目录内的文件
	r.Write("newdir/sub/f.txt", "nd-2\n")
	check("改未跟踪目录内文件", []string{"newdir/sub/f.txt"})
	if err := os.RemoveAll(filepath.Join(r.Root, "newdir")); err != nil {
		t.Fatal(err)
	}
	check("删掉未跟踪目录", []string{"newdir"})

	// 8. 多路径与非法路径回退
	r.Write("root.txt", "root-v2\n")
	r.Write("a/two.txt", "two-v2\n")
	check("多路径增量", []string{"root.txt", "a/two.txt", "a"})
	check("非法路径回退", []string{"../escape"})
	check("超过 8 个路径回退", []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8", "p9"})

	// 9. 重命名（git mv -> scoped.hasRenames 与 prev.hasRenames 回退）
	r.Git("mv", "c/stay.txt", "c/moved.txt")
	check("重命名触发回退", []string{"c"})
	r.Write("root.txt", "root-v3\n")
	check("prev 含重命名触发回退", []string{"root.txt"})

	// 10. HEAD 变动（commit 后 prev.HeadOID 变化，自动回退）
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "second")
	check("提交后 HEAD 变化回退", []string{"root.txt"})

	// 11. 合并冲突（scoped.Conflicts > 0 与 prev.Conflicts > 0 均自动回退）
	cr := testutil.ConflictRepo(t, "status-conflict", "c.txt", "1\n2\n3\n", "1\nours\n3\n", "1\ntheirs\n3\n")
	t.Cleanup(func() { ClosePool(cr.Root) })
	cleanBase := Status{Branch: "main", HeadOID: "0000000000000000000000000000000000000000"}
	gotConflict, err := ReadStatusPaths(ctx, cr.Root, cleanBase, []string{"c.txt"})
	if err != nil {
		t.Fatal(err)
	}
	wantConflict, err := ReadStatus(ctx, cr.Root)
	if err != nil {
		t.Fatal(err)
	}
	assertStatusEqual(t, "冲突首次读", gotConflict, wantConflict)
	gotConflict2, err := ReadStatusPaths(ctx, cr.Root, gotConflict, []string{"c.txt"})
	if err != nil {
		t.Fatal(err)
	}
	assertStatusEqual(t, "prev 含冲突回退", gotConflict2, wantConflict)
}

// TestReadStatusPathsSubmodule：提示路径落在子模块里面时（局部 pathspec 匹配不到 gitlink 那一项），
// ReadStatusPaths 要回退全量，子模块变脏、变干净都和全量 ReadStatus 一致。
func TestReadStatusPathsSubmodule(t *testing.T) {
	ctx := context.Background()
	main, _ := testutil.SubmoduleRepo(t, "status-sub")
	t.Cleanup(func() { ClosePool(main.Root) })

	prev, err := ReadStatus(ctx, main.Root)
	if err != nil {
		t.Fatal(err)
	}
	check := func(label string, paths []string) {
		t.Helper()
		got, err := ReadStatusPaths(ctx, main.Root, prev, paths)
		if err != nil {
			t.Fatalf("%s ReadStatusPaths: %v", label, err)
		}
		want, err := ReadStatus(ctx, main.Root)
		if err != nil {
			t.Fatalf("%s ReadStatus: %v", label, err)
		}
		assertStatusEqual(t, label, got, want)
		prev = got
	}
	write := func(rel, s string) {
		t.Helper()
		p := filepath.Join(main.Root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("vendor/lib/a.txt", "changed\n")
	check("子模块里改已跟踪文件", []string{"vendor/lib/a.txt"})
	if _, ok := prev.ChangeAt("vendor/lib"); !ok {
		t.Fatal("子模块改了之后应该列出 vendor/lib")
	}
	write("vendor/lib/a.txt", "a\n")
	check("子模块改回干净", []string{"vendor/lib"})
	write("vendor/lib/deep/new.txt", "n\n")
	check("子模块深层目录新文件", []string{"vendor/lib/deep"})
	write("vendor/lib 2/x.txt", "x\n")
	check("deinit 了的子模块里新文件", []string{"vendor/lib 2/x.txt"})

	if !pathsInNestedRepo(main.Root, []string{"README.md", "vendor/lib/deep"}) {
		t.Error("vendor/lib/deep 在子模块里，应该认出来")
	}
	if !pathsInNestedRepo(main.Root, []string{"vendor/lib 2"}) {
		t.Error("deinit 了的子模块（只在 .gitmodules 里）也该认出来")
	}
	if pathsInNestedRepo(main.Root, []string{"README.md", "vendor"}) {
		t.Error("README.md / vendor 不在子模块里")
	}
}

// BenchmarkReadStatusPaths 对比大工作树下限定路径增量 ReadStatusPaths 与全量 ReadStatus 的耗时。
func BenchmarkReadStatusPaths(b *testing.B) {
	r := testutil.NewRepo(b, "bench-status-paths")
	b.Cleanup(func() { ClosePool(r.Root) })

	for dir := range 25 {
		for f := range 20 {
			name := fmt.Sprintf("pkg_%02d/file_%02d.go", dir, f)
			r.Write(name, fmt.Sprintf("package pkg_%02d\n\nfunc F_%02d() int { return %d }\n", dir, f, f))
		}
	}
	r.Commit("init")

	ctx := context.Background()
	target := "pkg_00/file_00.go"
	r.Write(target, "package pkg_00\n\nfunc F_00() int { return 999 }\n")
	prev, err := ReadStatus(ctx, r.Root)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("Scoped_1Path", func(b *testing.B) {
		b.ReportAllocs()
		paths := []string{target}
		for b.Loop() {
			st, err := ReadStatusPaths(ctx, r.Root, prev, paths)
			if err != nil || st.Unstaged != 1 {
				b.Fatalf("ReadStatusPaths: st=%+v err=%v", st, err)
			}
		}
	})

	b.Run("Full", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			st, err := ReadStatus(ctx, r.Root)
			if err != nil || st.Unstaged != 1 {
				b.Fatalf("ReadStatus: st=%+v err=%v", st, err)
			}
		}
	})
}
