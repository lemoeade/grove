package app

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
)

// 随机地写、删、改名、建目录、建链接（文件换成目录、目录换成文件和链接都有），每批之后增量刷新出来的树和整棵重读的一样：
// 行（文件、目录、空目录、展开的链接）、文件列表和个数。算不了、自己说要整棵读的不比。
func TestTreeDiffRandom(t *testing.T) {
	for seed := range uint64(2) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { treeDiffRandom(t, rand.New(rand.NewPCG(seed, 1))) })
	}
}

func treeDiffRandom(t *testing.T, rng *rand.Rand) {
	m := testutil.NewRepo(t, "random")
	m.Write(".gitignore", "*.log\nig/\n")
	for _, p := range []string{"a/one.go", "a/b/two.go", "a/b/c/three.go", "d/four.go"} {
		m.Write(p, "1")
	}
	m.Commit("初始")
	root, err := filepath.EvalSymlinks(m.Root)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := newTestApp(t, testutil.Workspace(t, m.Root))
	r := a.Ws.Repos[0]
	f := FilesOf(r)
	load := func() { // LoadFiles 做的，不分前后台
		t.Helper()
		ld := a.Tree().planFiles(r)
		rd, err := ld.read()
		if err != nil {
			t.Fatal(err)
		}
		ld.apply(rd, nil, true)
		f.SetEmpty(ld.gen, ld.empty(rd))
	}
	dirs := []string{"a", "a/b", "a/b/c", "d"}
	names := []string{"one.go", "two.go", "x", "y", "z.log", "ig", "link", "b", "c", "é"}
	dump := func() string {
		for _, d := range dirs {
			f.SetOpen(d, true)
			for _, n := range names {
				f.SetOpen(d+"/"+n, true)
			}
		}
		f.ReadLazy(r.Root)
		var b strings.Builder
		for _, row := range f.Rows(0, nil, nil, nil) {
			fmt.Fprintf(&b, "%d %s 目录 %v 链接里 %v\n", row.Depth, row.Path, row.Dir, row.Linked)
		}
		fmt.Fprintln(&b, f.Count, slices.Sorted(slices.Values(f.Paths)))
		return b.String()
	}
	// change 在 dir 里随便做一件事，返回做了什么；没做是空的
	change := func(dir string) string {
		if real, err := filepath.EvalSymlinks(filepath.Join(root, dir)); err != nil || real != filepath.Join(root, dir) {
			return "" // 目录没了，或者是链接：变的是别处
		}
		name, to := names[rng.IntN(len(names))], names[rng.IntN(len(names))]
		ignored := func(n string) bool { return n == "z.log" || n == "ig" }
		if ents, _ := os.ReadDir(filepath.Join(root, dir)); len(ents) < 2 && (ignored(name) || ignored(to)) {
			return "" // 空目录里只多了被忽略的：增量留着它（磁盘上还在），整棵读不列
		}
		abs, tracked := filepath.Join(root, dir, name), strings.HasSuffix(name, ".go")
		fi, err := os.Lstat(abs)
		switch op := rng.IntN(6); {
		case op == 0 && (err != nil || fi.Mode().IsRegular()):
			err = os.WriteFile(abs, []byte("2"), 0o644)
			return fmt.Sprint("写 ", dir, "/", name, err)
		case op == 1 && err == nil:
			return fmt.Sprint("删 ", dir, "/", name, os.RemoveAll(abs))
		case op == 2 && err != nil:
			return fmt.Sprint("建目录 ", dir, "/", name, os.Mkdir(abs, 0o755))
		case op == 3 && err != nil && !tracked: // 跟踪的普通文件换成链接的，整棵读也不去看它是不是链接
			return fmt.Sprint("建链接 ", dir, "/", name, os.Symlink([]string{"../d", "nowhere", "."}[rng.IntN(3)], abs))
		case op == 4 && err == nil && fi.Mode()&os.ModeSymlink == 0:
			return fmt.Sprint("改名 ", dir, "/", name, " → ", to, os.Rename(abs, filepath.Join(root, dir, to)))
		case op == 5 && err != nil:
			os.Mkdir(abs, 0o755)
			return fmt.Sprint("建目录和文件 ", dir, "/", name, os.WriteFile(filepath.Join(abs, "in.txt"), []byte("1"), 0o644))
		}
		return ""
	}
	load()
	diffed := 0
	for range 40 {
		var did, hints []string
		for range 1 + rng.IntN(3) {
			dir := dirs[rng.IntN(len(dirs))]
			if what := change(dir); what != "" {
				did, hints = append(did, what), append(hints, dir)
			}
		}
		slices.Sort(hints)
		var top []string // 监听报的：祖先在就不记子孙
		for _, d := range hints {
			if !slices.ContainsFunc(top, func(o string) bool { return files.Under(d, o) }) {
				top = append(top, d)
			}
		}
		if len(top) == 0 {
			continue
		}
		before := dump()
		d := a.Tree().startTreeDiff(r, repo.FileHints{Dirs: top})
		if d == nil {
			t.Fatalf("没走增量：%v", top)
		}
		if d.run(context.Background(), r.Root); d.full {
			load()
			continue
		}
		diffed++
		a.Tree().applyTreeDiff(r, d)
		got := dump()
		load()
		if want := dump(); got != want {
			t.Fatalf("%v（报的是 %v）\n之前\n%s\n增量\n%s\n整棵读\n%s", did, top, before, got, want)
		}
	}
	if diffed < 10 {
		t.Errorf("只比了 %d 次增量", diffed)
	}
}
