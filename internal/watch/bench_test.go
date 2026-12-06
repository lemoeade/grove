package watch

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/testutil"
)

// makeBurstBatches 造出 10 批共 2000 条 FSEvents：1950 条分布在 200 个目录（含重复与子目录），外加 50 条 .git 事件。
func makeBurstBatches(withDot bool) [][]mygo.FileEvent {
	const (
		batches  = 10
		perBatch = 200
		numDirs  = 200
	)
	dirs := make([]string, numDirs)
	for i := range numDirs {
		// 混有两层、三层目录，模拟真实仓库的目录树深度
		if i%5 == 0 {
			dirs[i] = fmt.Sprintf("pkg/mod%02d/sub%02d/deep", i/10, i%10)
		} else {
			dirs[i] = fmt.Sprintf("pkg/mod%02d/sub%02d", i/10, i%10)
		}
	}
	gitPaths := []string{
		".git/index",
		".git/HEAD",
		".git/refs/heads/main",
		".git/packed-refs",
		".git/refs/remotes/origin/main",
	}
	out := make([][]mygo.FileEvent, batches)
	dirIdx := 0
	for b := range batches {
		evs := make([]mygo.FileEvent, 0, perBatch)
		if withDot {
			for i := range 5 {
				evs = append(evs, mygo.FileEvent{Path: ".", Op: mygo.FileWrite})
				_ = i
			}
			for len(evs) < perBatch {
				evs = append(evs, mygo.FileEvent{Path: dirs[dirIdx%numDirs], Op: mygo.FileWrite})
				dirIdx++
			}
		} else {
			// 每批 5 条 .git 事件 + 195 条工作区目录事件，共 50 条 .git + 1950 条目录
			for i := range 5 {
				evs = append(evs, mygo.FileEvent{Path: gitPaths[i%len(gitPaths)], Op: mygo.FileWrite})
			}
			for len(evs) < perBatch {
				evs = append(evs, mygo.FileEvent{Path: dirs[dirIdx%numDirs], Op: mygo.FileWrite})
				dirIdx++
			}
		}
		out[b] = evs
	}
	return out
}

// makeDirsOnlyBatches 造出 10 批共 2000 条纯工作区目录事件（覆盖 200 个不重复目录与重复/子目录）。
func makeDirsOnlyBatches() [][]mygo.FileEvent {
	const (
		batches  = 10
		perBatch = 200
		numDirs  = 200
	)
	dirs := make([]string, numDirs)
	for i := range numDirs {
		if i%4 == 0 {
			dirs[i] = fmt.Sprintf("src/area%02d/pkg%02d/internal", i/10, i%10)
		} else {
			dirs[i] = fmt.Sprintf("src/area%02d/pkg%02d", i/10, i%10)
		}
	}
	out := make([][]mygo.FileEvent, batches)
	k := 0
	for b := range batches {
		evs := make([]mygo.FileEvent, perBatch)
		for i := range perBatch {
			evs[i] = mygo.FileEvent{Path: dirs[k%numDirs], Op: mygo.FileWrite}
			k++
		}
		out[b] = evs
	}
	return out
}

// BenchmarkWatchBurst_2000 测 2000 条 FSEvents 风暴（200 目录 + 50 条 .git 事件）在 read + merge 路径上的归并开销。
func BenchmarkWatchBurst_2000(b *testing.B) {
	r := testutil.NewRepo(b, "burst")
	r.Write("a.txt", "1\n")
	r.Commit("init")
	gitDir := filepath.Join(r.Root, ".git")

	burstBatches := makeBurstBatches(false)
	dotBatches := makeBurstBatches(true)
	dirsBatches := makeDirsOnlyBatches()

	b.Run("FullBurst_200Dirs_50Git", func(b *testing.B) {
		bc := newGitRootClassifier(gitDir)
		var readIdx, mergeIdx dirIndex
		b.ReportAllocs()
		b.ResetTimer()
		var sink Change
		for b.Loop() {
			var pending Change
			mergeIdx.reset()
			for _, evs := range burstBatches {
				c := bc.classify(evs, &readIdx)
				mergeIdx.addChange(&pending, c)
			}
			sink = pending
		}
		if !sink.Git || !sink.Files || len(sink.Dirs) != MaxDirs {
			b.Fatalf("unexpected result: git=%v files=%v full=%v dirs=%d", sink.Git, sink.Files, sink.Full, len(sink.Dirs))
		}
	})

	b.Run("DirsOnly_2000Events_200Dirs", func(b *testing.B) {
		var bc batchClassifier
		var readIdx, mergeIdx dirIndex
		b.ReportAllocs()
		b.ResetTimer()
		var sink Change
		for b.Loop() {
			var pending Change
			mergeIdx.reset()
			for _, evs := range dirsBatches {
				c := bc.classify(evs, &readIdx)
				mergeIdx.addChange(&pending, c)
			}
			sink = pending
		}
		if !sink.Files || sink.Full || len(sink.Dirs) != MaxDirs {
			b.Fatalf("unexpected result: files=%v full=%v dirs=%d", sink.Files, sink.Full, len(sink.Dirs))
		}
	})

	b.Run("WithDot_2000Events", func(b *testing.B) {
		bc := newGitRootClassifier(gitDir)
		var readIdx, mergeIdx dirIndex
		b.ReportAllocs()
		b.ResetTimer()
		var sink Change
		for b.Loop() {
			var pending Change
			mergeIdx.reset()
			for _, evs := range dotBatches {
				c := bc.classify(evs, &readIdx)
				mergeIdx.addChange(&pending, c)
			}
			sink = pending
		}
		if !sink.Files || !sink.Full || sink.Dirs != nil {
			b.Fatalf("unexpected result: %+v", sink)
		}
	})

	b.Run("GitStamp", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink string
		for b.Loop() {
			sink = gitStamp(gitDir)
		}
		if sink == "" {
			b.Fatal("empty gitStamp")
		}
	})
}
