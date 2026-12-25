package app

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/globs"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是 LoadFiles 整棵读一次文件列表的几步：planFiles 在主线程定下读什么，read 在后台读，apply 在主线程贴上去，
// 空目录（empty）随后再补。

// treeLoad 是一次整棵读。字段在 planFiles 里定好，之后只读。
type treeLoad struct {
	tr  TreeMod
	r   *Repo
	gen int // files.Tree.Start 给的编号：中间又读了一次的话，这次的不放

	plain       bool
	nested      []string // 底下别的仓库的根，它们的文件不归这棵树
	showIgnored bool
	base        []string        // 设置和工作区里的 files.exclude（文件夹自己的在后台读）
	extra       map[string]bool // Tree.Extra 的副本

	// 包级开关在主线程上读好，后台只用这里的：测试会换，上一个测试的 goroutine 可能还在跑
	ls      func(context.Context, string) (git.Listing, error)
	maxScan int
}

// treeRead 是后台读到的。
type treeRead struct {
	plain       bool
	paths, dirs []string // dirs 是另外要有的空目录
	ignored     []string // 目录名后面带 /
	ignoredDirs []string // git 说被忽略的目录，haveIgnored 时才算数（找空目录不往里走）
	haveIgnored bool
	cands       []string // 可能是符号链接的
	links       map[string]files.Link
	extra       map[string]bool
	list        *files.Listed // paths、dirs、ignored 建成的树

	exclude    globs.Set // files.exclude 合起来的，excludeKey 是它的模式
	excludeKey string
	hide       *globs.Matcher
	hidden     int // 按它藏掉了几个

	took time.Duration
}

// LoadFiles 在后台（重）读仓库的文件列表，并上应用里新建的空目录和被忽略的文件（Files.Extra）。
// 普通文件夹（还没读状态的也是：ls-files 失败了再看）直接列目录。
func (tr TreeMod) LoadFiles(r *Repo) {
	ld := tr.planFiles(r)
	up := tr.a.W.Update
	// 不用 core.Go：回主线程两次（先贴文件列表，再补空目录）
	core.Spawn(func() {
		rd, err := ld.read()
		scan := err == nil && !rd.plain && len(rd.paths) <= ld.maxScan // 普通文件夹的空目录 Walk 已经列了
		up(func() { ld.apply(rd, err, scan) })
		if !scan {
			return
		}
		t0 := time.Now()
		dirs := ld.empty(rd) // 树先画出来，空目录随后补上
		took := time.Since(t0)
		up(func() {
			FilesOf(r).SetEmpty(ld.gen, dirs)
			tr.a.Repos().readyStep(r, readyEmpty, took)
		})
	})
}

// planFiles 定下这次读什么（主线程）。
func (tr TreeMod) planFiles(r *Repo) *treeLoad {
	ld := &treeLoad{tr: tr, r: r, gen: FilesOf(r).Start(), plain: r.Plain, nested: r.Wt.Nested(),
		showIgnored: tr.a.W.Shared.Settings.ShowIgnored, base: tr.excludeBase(), extra: maps.Clone(FilesOf(r).Extra),
		ls: tr.a.W.Proc.LsFiles, maxScan: files.MaxEmptyScan}
	tr.st().ignoredOn = ld.showIgnored
	tr.a.Repos().readyAsk(r, readyTree)
	return ld
}

// read 在后台读文件列表。
func (ld *treeLoad) read() (rd *treeRead, err error) {
	t0 := time.Now()
	rd = &treeRead{plain: ld.plain}
	rd.exclude, rd.excludeKey = repoExclude(ld.r.Root, ld.base)
	rd.hide = rd.exclude.Matcher()
	if !rd.plain {
		err = ld.readGit(rd)
	}
	if rd.plain {
		// 不往里走的 node_modules、点开头的目录当被忽略的目录列（不管"显示被忽略的文件"）
		rd.paths, rd.dirs, rd.cands, rd.ignored, err = files.Walk(ld.r.Ctx(), ld.r.Root)
	}
	if err == nil {
		ld.trim(rd)
		rd.list = files.List(rd.paths, rd.ignored, rd.dirs...)
	}
	rd.took = time.Since(t0)
	return rd, err
}

// readGit 问 git 要文件列表和被忽略的；不是仓库时把 rd.plain 改成 true。
func (ld *treeLoad) readGit(rd *treeRead) error {
	ctx, root := ld.r.Ctx(), ld.r.Root
	l, err := ld.ls(ctx, root)
	if err != nil {
		rd.plain = ctx.Err() == nil && git.NotRepo(root)
		return err
	}
	rd.paths, rd.cands = l.Paths, slices.Concat(l.Links, l.Others) // 符号链接：已跟踪的看索引，未跟踪的才看磁盘
	if ld.showIgnored {
		if ig, err := git.LsIgnored(ctx, root); err == nil { // 读不到只是不显示
			rd.ignored, rd.haveIgnored = ig, true
			for _, p := range ig {
				if strings.HasSuffix(p, "/") {
					rd.ignoredDirs = append(rd.ignoredDirs, p)
				}
			}
		}
	}
	// 未跟踪的嵌套仓库（不在工作区里的那种）不归这个仓库管：像被忽略的目录那样灰着列，展开时从磁盘读一层
	for _, d := range l.Nested {
		if !slices.Contains(rd.ignored, d+"/") {
			rd.ignored = append(rd.ignored, d+"/")
		}
	}
	rd.ignored = dropNested(rd.ignored, ld.nested)
	return nil
}

// trim 并上 extra，去掉归别的仓库的和 files.exclude 藏的（exclude.go），再看剩下的哪些是符号链接。
func (ld *treeLoad) trim(rd *treeRead) {
	var more []string
	rd.paths, more, rd.extra = files.WithExtra(ld.r.Root, rd.paths, ld.extra)
	rd.paths, rd.dirs = dropNested(rd.paths, ld.nested), dropNested(append(rd.dirs, more...), ld.nested)
	for _, list := range []*[]string{&rd.paths, &rd.dirs, &rd.ignored} { // 目录合了，底下整棵去掉
		var n int
		*list, n = rd.hide.Filter(*list)
		rd.hidden += n
	}
	rd.cands, _ = rd.hide.Filter(rd.cands)
	rd.links = files.ReadLinks(ld.r.Root, dropNested(rd.cands, ld.nested))
}

// empty 在后台整棵找空目录。
func (ld *treeLoad) empty(rd *treeRead) []string {
	dirs, _ := rd.hide.Filter(emptyDirs(ld.r.Ctx(), ld.r.Root, ld.nested, ld.showIgnored, rd.ignoredDirs, rd.haveIgnored))
	return dirs
}

// apply 把读到的贴上去（主线程），再做等着文件列表的事；scan 是空目录还在后面找。
func (ld *treeLoad) apply(rd *treeRead, err error, scan bool) {
	tr, r := ld.tr, ld.r
	f, st := FilesOf(r), tr.st()
	old, had := f.Paths, f.Loaded && f.Err == nil
	if !f.Done(ld.gen, rd.list, err) {
		return
	}
	if err == nil {
		f.Extra, f.Links = rd.extra, rd.links
		rt := TreeOf(r)
		rt.exclude, rt.excludeKey, rt.Excluded = rd.exclude, rd.excludeKey, rd.hidden
		if had {
			tr.a.LSP().LSPFilesListed(r, old, f.Paths)
			tr.selNeighbor(r)
		}
	}
	if st.Edit != nil && st.Edit.Repo == r {
		tr.selectEditRow() // 输入框是在文件列表读到之前开的
	}
	tr.a.LSP().FilesLoaded() // 跳到定义在等文件列表
	if q := st.revealLater; q != nil && q.repo == r {
		st.revealLater = nil
		switch {
		case !q.follow:
			tr.Reveal(r, q.rel)
		case tr.treeShown() && st.Edit == nil && f.Has(q.rel):
			tr.revealIn(r, q.rel, true)
		}
	}
	tr.a.Repos().readyTreeDone(r, rd.took, f.Count, rd.hidden, scan)
}

// EnsureAllFiles 读各仓库里还没读过的文件列表（收着的仓库展开前不读）。
func (tr TreeMod) EnsureAllFiles() {
	for _, r := range tr.a.Ws.Repos {
		tr.EnsureFiles(r)
	}
}

// AllListed 是各仓库的文件列表都读过了。
func (tr TreeMod) AllListed() bool {
	return !slices.ContainsFunc(tr.a.Ws.Repos, func(r *Repo) bool { return !FilesOf(r).Loaded })
}

// Languages 是工作区里有哪些语言的文件（名字同 text.LanguageName）：设置里的格式化、检查命令先列这些。只看扩展名（没有的看文件名），
// 不读文件；还没列出文件的仓库不算（EnsureAllFiles、AllListed）。
func (tr TreeMod) Languages() map[string]bool {
	seen, out := map[string]bool{}, map[string]bool{}
	for _, r := range tr.a.Ws.Repos {
		for _, p := range FilesOf(r).Paths {
			name := path.Base(p)
			if ext := path.Ext(name); ext != "" {
				name = "x" + ext
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			if l := highlight.LanguageFor(name); l != nil {
				out[text.LanguageName(l)] = true
			}
		}
	}
	return out
}
