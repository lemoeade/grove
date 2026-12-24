package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/i18n"
)

// 全部替换以后结果列表空了，那里列出换过的文件和处数，点开看 Diff：换了什么一眼看得到。只记这次搜索里换的，
// 换个词搜就清掉；撤销了的那次从里面去掉。

// changedFiles 是这次搜索替换过的文件，一次次替换累加。
type changedFiles struct {
	all   []changedIn
	files []ChangedFile // all 按文件合好的，nil 是要重算
	n     int           // 一共几处
}

// changedIn 是一次替换在一个文件里换了 n 处；undo 是能撤销它的那次，nil 是改的编辑器里的（在编辑器里 ⌘Z）。
type changedIn struct {
	undo *replaceUndo
	repo *Repo
	rel  string
	n    int
}

// ChangedFile 是换过的一个文件，N 是换了几处。
type ChangedFile struct {
	Repo *Repo
	Rel  string
	N    int
}

func (c *changedFiles) clear() { *c = changedFiles{} }

// list 是换过的文件，按第一次换到的顺序。
func (c *changedFiles) list() []ChangedFile {
	if c.files == nil && len(c.all) > 0 {
		c.n = 0
		at := map[fileKey]int{}
		for _, x := range c.all {
			k := fileKey{x.repo.Root, x.rel}
			i, ok := at[k]
			if !ok {
				i = len(c.files)
				at[k] = i
				c.files = append(c.files, ChangedFile{Repo: x.repo, Rel: x.rel})
			}
			c.files[i].N += x.n
			c.n += x.n
		}
	}
	return c.files
}

// noteChanged 记下一次替换换了哪些文件；u 是能撤销它的那次。
func (s *SearchState) noteChanged(results []replaced, u *replaceUndo) {
	for _, r := range results {
		if r.done == 0 || r.err != nil || r.repo == nil {
			continue
		}
		in := changedIn{repo: r.repo, rel: r.path, n: r.done}
		if r.undo != nil {
			in.undo = u
		}
		s.changed.all = append(s.changed.all, in)
	}
	s.changed.files = nil
}

// dropChanged 去掉撤销了的那次 u 换的。
func (s *SearchState) dropChanged(u *replaceUndo) {
	s.changed.all = slices.DeleteFunc(s.changed.all, func(x changedIn) bool { return x.undo == u })
	s.changed.files = nil
}

// ShowsChanged 是结果列表那里列的是换过的文件：换完了，一行结果都不剩。
func (s *SearchState) ShowsChanged() bool {
	return s.Done && s.Res.Err == nil && len(s.Rows) == 0 && len(s.changed.all) > 0
}

// Changed 是这次搜索里换过的文件。
func (s *SearchState) Changed() []ChangedFile { return s.changed.list() }

// changedSummary 是列着换过的文件时摘要行写的。
func (s *SearchState) changedSummary() string {
	files := s.changed.list()
	return i18n.Tn("换了 %d 处，%d 个文件", s.changed.n, len(files))
}

// UndoesChanged 是能撤销的那次就在列着的里面：链接写"撤销"就行。
func (s *SearchState) UndoesChanged() bool {
	u := s.lastUndo()
	return u != nil && s.ShowsChanged() && slices.ContainsFunc(s.changed.all, func(x changedIn) bool { return x.undo == u })
}

// OpenChanged 打开换过的文件 f：有没提交的改动就是它的 Diff，没有（不是仓库、被忽略的、改回了提交的样子）就是文件本身。
func (sm SearchMod) OpenChanged(f ChangedFile) {
	if sm.a.RepoFor(f.Repo.Root) == nil {
		sm.a.SayNot(i18n.Tf("%s 已经不在列表里了", f.Repo.Name))
		return
	}
	if _, ok := f.Repo.ChangeOf(f.Rel); ok {
		sm.a.Ed().ShowDiffFor(f.Repo, f.Rel)
		return
	}
	sm.a.Ed().OpenFile(f.Repo, f.Rel, false)
}
