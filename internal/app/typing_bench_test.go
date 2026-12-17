package app

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/repo"
)

// BenchmarkPaletteFileItems50k 量 3 个仓库共 50,000 个文件在 ⌘P 敲 "sub/handler" 时 fileItems 的开销。
func BenchmarkPaletteFileItems50k(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)

	dirs := []string{"pkg", "internal", "cmd", "sub", "api", "core", "web", "svc"}
	files := []string{"handler", "service", "model", "controller", "util", "router"}
	exts := []string{".go", ".ts", ".py"}
	counts := []int{16667, 16667, 16666}
	names := []string{"alpha", "beta", "gamma"}

	for ri, name := range names {
		r := repo.New(filepath.Join("/tmp/bench", name))
		r.Name = name
		paths := make([]string, counts[ri])
		for i := range counts[ri] {
			d1 := dirs[i%len(dirs)]
			d2 := "sub" + strconv.Itoa((i/len(dirs))%20)
			fn := files[(i/160)%len(files)] + "_" + strconv.Itoa(i) + exts[i%len(exts)]
			paths[i] = d1 + "/" + d2 + "/" + fn
		}
		f := FilesOf(r)
		f.Paths = paths
		f.Loaded = true
		f.Count = len(paths)
		a.Ws.Repos = append(a.Ws.Repos, r)
	}
	// 放 10 个最近打开的文件，顺带覆盖 recentBonus 路径
	for i := range 10 {
		r := a.Ws.Repos[i%3]
		a.W.Shared.Recent = append(a.W.Shared.Recent, filepath.Join(r.Root, filepath.FromSlash(FilesOf(r).Paths[i*137])))
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		items, _ := a.Palette().fileItems("sub/handler", docs.Jump{}, false)
		sink += len(items)
	}
	if sink == 0 {
		b.Fatal("应有匹配项")
	}
}
