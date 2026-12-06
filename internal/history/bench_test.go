package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// benchFixture 描述基准测试用的预填充仓库布局。
type benchFixture struct {
	store   *Store
	wsDir   string
	paths   []string
	baseT   int64
	payload []byte
}

// buildBenchFixture 直接写磁盘构造 nFiles × nVersions 的本地历史（跳过 Record 的 fsync 以便快速建夹具）。
// deletedCount 个文件不在磁盘上创建，其余文件在 wsDir 下创建真实文件。
func buildBenchFixture(tb testing.TB, nFiles, nVersions, deletedCount int, createDiskFiles bool) *benchFixture {
	tb.Helper()
	root := tb.TempDir()
	wsDir := filepath.Join(root, "ws")
	histDir := filepath.Join(root, "history")
	if err := os.MkdirAll(histDir, 0o700); err != nil {
		tb.Fatal(err)
	}
	payload := []byte(strings.Repeat("func example() { return 42 }\n", 36)) // ~1 KB
	baseT := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	paths := make([]string, nFiles)

	// 按 50 个文件一个子目录分布，贴近真实代码库
	for i := range nFiles {
		sub := filepath.Join(wsDir, fmt.Sprintf("pkg%02d", i/50))
		if i%50 == 0 && createDiskFiles {
			if err := os.MkdirAll(sub, 0o755); err != nil {
				tb.Fatal(err)
			}
		}
		abs := filepath.Join(sub, fmt.Sprintf("file_%04d.go", i))
		paths[i] = abs
		if createDiskFiles && i >= deletedCount {
			if err := os.WriteFile(abs, payload, 0o644); err != nil {
				tb.Fatal(err)
			}
		}
		dir := filepath.Join(histDir, Key(abs))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			tb.Fatal(err)
		}
		entries := make([]Entry, nVersions)
		for v := range nVersions {
			// 时间戳按版本交错，使跨目录排序真正打乱
			t := baseT + int64(v)*1_000_000 + int64(i)
			sha := fmt.Sprintf("%08x%08x", i, v)
			why := WhySave
			if v == 0 {
				why = WhyDisk
			}
			entries[v] = Entry{
				T:    t,
				Size: int64(len(payload)),
				SHA:  sha,
				Why:  why,
			}
			if err := os.WriteFile(filepath.Join(dir, strconv.FormatInt(t, 10)), payload, 0o600); err != nil {
				tb.Fatal(err)
			}
		}
		idx := Index{Path: abs, Entries: entries}
		b, err := json.Marshal(idx)
		if err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, indexName), b, 0o600); err != nil {
			tb.Fatal(err)
		}
	}

	now := time.UnixMilli(baseT + int64(nVersions+1)*1_000_000)
	s := New(histDir)
	s.Now = func() time.Time { return now }
	return &benchFixture{
		store:   s,
		wsDir:   wsDir,
		paths:   paths,
		baseT:   baseT,
		payload: payload,
	}
}

func BenchmarkHistoryPrune_1000x20(b *testing.B) {
	b.Run("NoEvict", func(b *testing.B) {
		fx := buildBenchFixture(b, 1000, 20, 0, false)
		fx.store.Limit = 200 << 20
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			n, err := fx.store.Prune(30)
			if err != nil || n != 0 {
				b.Fatalf("Prune: n=%d err=%v", n, err)
			}
		}
	})

	b.Run("Evict", func(b *testing.B) {
		// 500×20 = 10,000 快照，总量 ~10 MB，Limit 设为 ~9 MB 每次淘汰最老约 10%（约 1,000 条）
		const nFiles, nVersions = 500, 20
		fx := buildBenchFixture(b, nFiles, nVersions, 0, false)
		totalBytes := int64(nFiles * nVersions * len(fx.payload))
		fx.store.Limit = totalBytes * 9 / 10

		// 缓存初始各目录的 index.json 字节，每轮在 StopTimer 内恢复被淘汰的目录
		origIdx := make([][]byte, nFiles)
		dirs := make([]string, nFiles)
		for i, p := range fx.paths {
			dirs[i] = filepath.Join(fx.store.Dir, Key(p))
			data, err := os.ReadFile(filepath.Join(dirs[i], indexName))
			if err != nil {
				b.Fatal(err)
			}
			origIdx[i] = data
		}

		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			n, err := fx.store.Prune(30)
			if err != nil || n == 0 {
				b.Fatalf("Prune(Evict): n=%d err=%v", n, err)
			}
			b.StopTimer()
			// 恢复所有被裁掉的前几版内容文件与 index.json
			for i := range nFiles {
				dir := dirs[i]
				for v := range 4 {
					t := fx.baseT + int64(v)*1_000_000 + int64(i)
					p := filepath.Join(dir, strconv.FormatInt(t, 10))
					if _, err := os.Stat(p); os.IsNotExist(err) {
						if err := os.WriteFile(p, fx.payload, 0o600); err != nil {
							b.Fatal(err)
						}
					}
				}
				if err := os.WriteFile(filepath.Join(dir, indexName), origIdx[i], 0o600); err != nil {
					b.Fatal(err)
				}
			}
			b.StartTimer()
		}
	})
}

func BenchmarkHistoryDeleted_1000x20(b *testing.B) {
	fx := buildBenchFixture(b, 1000, 20, 5, true)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := fx.store.Deleted()
		if len(got) != 5 {
			b.Fatalf("Deleted: got %d, want 5", len(got))
		}
	}
}

func BenchmarkHistoryRecord(b *testing.B) {
	fx := buildBenchFixture(b, 1, 20, 0, false)
	abs := fx.paths[0]
	dir := filepath.Join(fx.store.Dir, Key(abs))
	idxPath := filepath.Join(dir, indexName)
	origIdx, err := os.ReadFile(idxPath)
	if err != nil {
		b.Fatal(err)
	}
	now := time.UnixMilli(fx.baseT + 30*1_000_000)
	fx.store.Now = func() time.Time { return now }
	body := []byte(strings.Repeat("package demo\n// updated line content here\n", 100)) // ~4 KB

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		now = now.Add(time.Minute)
		body[0] = byte('a' + i%26)
		ok, err := fx.store.Record(abs, body, WhySave)
		if err != nil || !ok {
			b.Fatalf("Record: ok=%v err=%v", ok, err)
		}
		b.StopTimer()
		_ = os.Remove(filepath.Join(dir, strconv.FormatInt(now.UnixMilli(), 10)))
		if err := os.WriteFile(idxPath, origIdx, 0o600); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

func makeBenchIndex50() Index {
	baseT := int64(1762000000000)
	entries := make([]Entry, 50)
	for i := range entries {
		e := Entry{
			T:    baseT + int64(i)*60_000,
			Size: int64(2048 + i*137),
			SHA:  fmt.Sprintf("a1b2c3d4%08x", i),
			Why:  WhySave,
		}
		if i == 0 {
			e.Why = WhyDisk
		} else if i == 25 {
			e.Why = WhyRename
			e.From = "/Users/dev/workspace/project/internal/old_service.go"
		} else if i == 40 {
			e.Why = WhyRefactor
		}
		entries[i] = e
	}
	return Index{
		Path:    "/Users/dev/workspace/project/internal/history/service_impl.go",
		Entries: entries,
	}
}

func BenchmarkHistoryIndexCodec(b *testing.B) {
	idx := makeBenchIndex50()
	raw, err := json.Marshal(idx)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("Marshal", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))
		for range b.N {
			out := marshalIndex(idx)
			if len(out) == 0 {
				b.Fatal("empty marshal output")
			}
		}
	})

	b.Run("Unmarshal", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(raw)))
		for range b.N {
			got, err := unmarshalIndex(raw)
			if err != nil || len(got.Entries) != 50 {
				b.Fatalf("unmarshalIndex: len=%d err=%v", len(got.Entries), err)
			}
		}
	})
}

func BenchmarkHistoryMoveDir_1000x20(b *testing.B) {
	// 1000×20 中只有 1 个子目录 pkg00 下的 50 个文件（实际匹配 0 个文件测纯扫描，或者 5 个文件测过滤）
	fx := buildBenchFixture(b, 1000, 20, 0, false)
	oldDir := filepath.Join(fx.wsDir, "nonexistent_dir")
	newDir := filepath.Join(fx.wsDir, "moved_dir")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		n, err := fx.store.Move(oldDir, newDir, true)
		if err != nil || n != 0 {
			b.Fatalf("Move: n=%d err=%v", n, err)
		}
	}
}
