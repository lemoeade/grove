package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/watch"
)

// BenchmarkFileHintsNote_200 测 200 目录变化记入 FileHints（上限内、超上限与已 Full 短路）。
func BenchmarkFileHintsNote_200(b *testing.B) {
	dirs200 := make([]string, watch.MaxDirs)
	for i := range dirs200 {
		dirs200[i] = fmt.Sprintf("pkg/mod%02d/sub%02d", i/10, i%10)
	}
	dirs250 := make([]string, watch.MaxDirs+50)
	for i := range dirs250 {
		dirs250[i] = fmt.Sprintf("pkg/mod%02d/sub%02d", i/10, i%10)
	}
	burst200 := watch.Change{Files: true, Dirs: dirs200}
	burstFirst100 := watch.Change{Files: true, Dirs: dirs200[:100]}
	burstNext100 := watch.Change{Files: true, Dirs: dirs200[100:]}
	burst250 := watch.Change{Files: true, Dirs: dirs250}
	burstGit := watch.Change{Git: true, Files: true, Dirs: dirs200}

	b.Run("UnderCap_200Dirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink FileHints
		for b.Loop() {
			var h FileHints
			h.Note(burst200)
			sink = h
		}
		if sink.Full || len(sink.Dirs) != watch.MaxDirs {
			b.Fatalf("unexpected hints: full=%v dirs=%d", sink.Full, len(sink.Dirs))
		}
	})

	b.Run("UnderCap_100Plus100", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink FileHints
		for b.Loop() {
			var h FileHints
			h.Note(burstFirst100)
			h.Note(burstNext100)
			sink = h
		}
		if sink.Full || len(sink.Dirs) != watch.MaxDirs {
			b.Fatalf("unexpected hints: full=%v dirs=%d", sink.Full, len(sink.Dirs))
		}
	})

	b.Run("OverCap_250Dirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink FileHints
		for b.Loop() {
			var h FileHints
			h.Note(burst250)
			sink = h
		}
		if !sink.Full || sink.Dirs != nil {
			b.Fatalf("expected Full: %+v", sink)
		}
	})

	b.Run("AlreadyFull_200Dirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		h := FileHints{Full: true}
		for b.Loop() {
			h.Note(burst200)
		}
		if !h.Full || h.Dirs != nil {
			b.Fatalf("expected Full: %+v", h)
		}
	})

	b.Run("GitFlag_200Dirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink FileHints
		for b.Loop() {
			var h FileHints
			h.Note(burstGit)
			sink = h
		}
		if !sink.Full || sink.Dirs != nil {
			b.Fatalf("expected Full: %+v", sink)
		}
	})

	b.Run("NoteFile_AlreadyFull", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		h := FileHints{Full: true}
		for b.Loop() {
			h.NoteFile("pkg/mod00/a.go")
		}
		if !h.Full || h.Files != nil {
			b.Fatalf("expected Full: %+v", h)
		}
	})
}

// makeStatus5000 构造带 5000 条真实 git status 记录的仓库，确保 Status.byPath 已建立。
func makeStatus5000(tb testing.TB) (noDir git.Status, withDir git.Status, dualPath, stagedOnlyPath, unstagedOnlyPath, untrackedPath, dirFilePath string) {
	tb.Helper()
	tr := testutil.NewRepo(tb, "status5k")
	writeRaw := func(rel, content string) {
		p := filepath.Join(tr.Root, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	for d := range 10 {
		for _, base := range []string{"tracked", "staged"} {
			if err := os.MkdirAll(filepath.Join(tr.Root, base, fmt.Sprintf("d%02d", d)), 0o755); err != nil {
				tb.Fatal(err)
			}
		}
	}
	// 1000 个已提交文件
	for i := range 1000 {
		writeRaw(fmt.Sprintf("tracked/d%02d/t%04d.txt", i%10, i), "v1\n")
	}
	tr.Commit("init")

	// 前 500 个先改并暂存，再改工作区（MM：500 已暂存 + 500 未暂存 = 1000）
	for i := range 500 {
		writeRaw(fmt.Sprintf("tracked/d%02d/t%04d.txt", i%10, i), "v2\n")
	}
	// 1500 个新建并暂存（A：1500 已暂存）
	for i := range 1500 {
		writeRaw(fmt.Sprintf("staged/d%02d/s%04d.txt", i%10, i), "s1\n")
	}
	tr.Git("add", "-A")

	// 再次修改前 500 个（形成 MM），以及修改后 500 个（仅未暂存）
	for i := range 1000 {
		writeRaw(fmt.Sprintf("tracked/d%02d/t%04d.txt", i%10, i), "v3\n")
	}
	// 2000 个放在已跟踪目录下的未跟踪文件（逐条列出，不折叠成目录）
	for i := range 2000 {
		writeRaw(fmt.Sprintf("tracked/d%02d/u%04d.txt", i%10, i), "u1\n")
	}

	ctx := context.Background()
	st, err := git.ReadStatus(ctx, tr.Root)
	if err != nil {
		tb.Fatal(err)
	}
	if len(st.Changes) != 5000 {
		tb.Fatalf("expected 5000 changes, got %d (staged=%d unstaged=%d untracked=%d)",
			len(st.Changes), st.Staged, st.Unstaged, st.Untracked)
	}
	noDir = st

	// 再加一个未跟踪目录并列目录内文件
	dirFilePath = "z_untracked_dir/deep/file.txt"
	tr.Write(dirFilePath, "x\n")
	st2, err := git.ReadStatus(ctx, tr.Root)
	if err != nil {
		tb.Fatal(err)
	}
	df, dm, err := git.ListUntrackedDirs(ctx, tr.Root, st2)
	if err != nil {
		tb.Fatal(err)
	}
	st2.DirFiles, st2.DirMore = df, dm
	withDir = st2

	dualPath = "tracked/d09/t0499.txt"
	stagedOnlyPath = "staged/d09/s1499.txt"
	unstagedOnlyPath = "tracked/d09/t0999.txt"
	untrackedPath = "tracked/d09/u1999.txt"
	return
}

// BenchmarkRepoChangeLookups_5000 测 5000 条变更下 ChangeOf、HasChange 与 UntrackedDirOf 的查询开销。
func BenchmarkRepoChangeLookups_5000(b *testing.B) {
	noDir, withDir, dualPath, stagedOnlyPath, unstagedOnlyPath, untrackedPath, dirFilePath := makeStatus5000(b)
	rNoDir := &Repo{Status: noDir}
	rWithDir := &Repo{Status: withDir}
	cleanPath := "clean/not_modified.txt"

	b.Run("ChangeOf_DualMM_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			_, ok = rNoDir.ChangeOf(dualPath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("ChangeOf_StagedOnly_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			_, ok = rNoDir.ChangeOf(stagedOnlyPath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("ChangeOf_CleanMiss_NoDirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			_, ok = rNoDir.ChangeOf(cleanPath)
		}
		if ok {
			b.Fatal("expected miss")
		}
	})

	b.Run("ChangeOf_UntrackedDirFile", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			_, ok = rWithDir.ChangeOf(dirFilePath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("HasChange_Unstaged_DualMM_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Unstaged, dualPath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("HasChange_Staged_DualMM_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Staged, dualPath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("HasChange_Unstaged_OnStagedOnly_Miss", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Unstaged, stagedOnlyPath)
		}
		if ok {
			b.Fatal("expected miss")
		}
	})

	b.Run("HasChange_Staged_CleanMiss", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Staged, cleanPath)
		}
		if ok {
			b.Fatal("expected miss")
		}
	})

	b.Run("HasChange_Untracked_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Untracked, untrackedPath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("HasChange_Untracked_CleanMiss_NoDirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Untracked, cleanPath)
		}
		if ok {
			b.Fatal("expected miss")
		}
	})

	b.Run("HasChange_UnstagedOnly_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var ok bool
		for b.Loop() {
			ok = rNoDir.HasChange(git.Unstaged, unstagedOnlyPath)
		}
		if !ok {
			b.Fatal("expected hit")
		}
	})

	b.Run("UntrackedDirOf_NoDirs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var got string
		for b.Loop() {
			got = rNoDir.UntrackedDirOf(cleanPath)
		}
		if got != "" {
			b.Fatalf("expected empty, got %q", got)
		}
	})

	b.Run("UntrackedDirOf_WithDir_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var got string
		for b.Loop() {
			got = rWithDir.UntrackedDirOf(dirFilePath)
		}
		if got != "z_untracked_dir/" {
			b.Fatalf("expected z_untracked_dir/, got %q", got)
		}
	})
}
