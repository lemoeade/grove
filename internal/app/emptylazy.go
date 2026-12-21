package app

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
)

// 大仓库（文件数超过 files.MaxEmptyScan）不整棵 find 空目录，展开到哪一层读哪一层：展开着的目录
// （仓库展开着时含根）后台 ReadDir 一层，树里没有的子目录去掉嵌套仓库、files.exclude 藏的、被忽略的，
// 剩下的当空目录放进树（Files.AddEmpty）。每个目录每次读文件列表只读一次（Repo.emptyRead）。

// lazyEmpty 在 TreeRows 里每帧调：树或展开状态变了时找出这次文件列表还没读过一层的展开着的目录，后台串行各读一层。
func (tr TreeMod) lazyEmpty(r *Repo) {
	if tr.a.W.Update == nil {
		return
	}
	t := FilesOf(r)
	at := [2]int{t.Gen.Count(), t.Version}
	if TreeOf(r).emptyAt == at {
		return
	}
	TreeOf(r).emptyAt = at
	if r.Plain || !t.Loaded || t.Loading || t.Err != nil || t.Root == nil || t.Count <= files.MaxEmptyScan {
		return
	}
	if TreeOf(r).emptyRead == nil {
		TreeOf(r).emptyRead = map[string]int{}
	}
	type layer struct {
		dir   string
		known map[string]bool // 树里已经有的子目录（Files 和 Extra 里的都在树里）
	}
	var todo []layer
	dirs := slices.Sorted(maps.Keys(t.Open))
	if TreeOf(r).Expanded {
		dirs = append([]string{""}, dirs...)
	}
	for _, d := range dirs {
		n := t.Dir(d)
		if TreeOf(r).emptyRead[d] == t.Gen.Count() || n == nil || n.Ignored || (d != "" && (!t.Open[d] || t.DirLink(d))) {
			continue
		}
		TreeOf(r).emptyRead[d] = t.Gen.Count()
		l := layer{d, map[string]bool{}}
		for _, c := range n.Dirs {
			l.known[c.Name] = true
		}
		todo = append(todo, l)
	}
	if len(todo) == 0 {
		return
	}
	root, nested, hide, gen, ctx, up := r.Root, r.Wt.Nested(), TreeOf(r).exclude.Matcher(), t.Gen.Count(), r.Ctx(), tr.a.W.Update
	showIgnored := tr.a.W.Shared.Settings.ShowIgnored
	// 不用 core.Go：没找到空目录时不回主线程（core.Go 总要回一次，多画一帧）
	core.Spawn(func() {
		var cands []string
		for _, l := range todo {
			if ctx.Err() != nil {
				return
			}
			ents, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(l.dir)))
			if err != nil {
				continue
			}
			for _, e := range ents {
				if name := e.Name(); e.IsDir() && name != ".git" && !l.known[name] && !l.known[files.GitName(name)] { // 符号链接不是 IsDir
					cands = append(cands, files.JoinPath(l.dir, files.GitName(name)))
				}
			}
		}
		cands, _ = hide.Filter(dropNested(cands, nested))
		if !showIgnored {
			cands = notIgnored(ctx, root, cands)
		}
		if len(cands) == 0 || ctx.Err() != nil {
			return
		}
		up(func() {
			if !r.Gone() && FilesOf(r).Gen.Is(gen) {
				FilesOf(r).AddEmpty(cands)
			}
		})
	})
}
