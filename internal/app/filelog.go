package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// fileLogs 是一次改了好些文件（替换、撤销替换、重构）之后要报告的：每个仓库一条输出栏记录，加上出错的。
type fileLogs struct {
	all   []*Repo    // 工作区的仓库，写路径用（repo.Path）
	repos []*fileLog // 按第一次出现的顺序
	fails []string   // "仓库/路径：原因"
}

// fileLog 是其中一个仓库的。
type fileLog struct {
	repo   *Repo
	lines  []string
	n      int // 改了几处 / 几个文件
	files  int
	failed bool
}

// of 是仓库 r 的那条，没有就加。
func (ls *fileLogs) of(r *Repo) *fileLog {
	if i := slices.IndexFunc(ls.repos, func(l *fileLog) bool { return l.repo == r }); i >= 0 {
		return ls.repos[i]
	}
	l := &fileLog{repo: r}
	ls.repos = append(ls.repos, l)
	return l
}

// add 给仓库 r 记一行。
func (ls *fileLogs) add(r *Repo, line string) *fileLog {
	l := ls.of(r)
	l.lines = append(l.lines, line)
	return l
}

// fail 记下仓库 r 的 rel 没写成。
func (ls *fileLogs) fail(r *Repo, rel string, err error) {
	ls.add(r, rel+i18n.Colon()+err.Error()).failed = true
	ls.skip(r, rel, err.Error())
}

// skip 只在弹出来的错误里说 rel 怎么了，不记进输出栏。
func (ls *fileLogs) skip(r *Repo, rel, why string) {
	ls.fails = append(ls.fails, repo.Path(ls.all, r.Name, rel)+i18n.Colon()+why)
}

// text 是这条记录的正文。
func (l *fileLog) text() string { return strings.Join(l.lines, "\n") }

// err 是出错的合成的一个错误，都写成了为 nil。
func (ls *fileLogs) err() error {
	if len(ls.fails) == 0 {
		return nil
	}
	return errors.New(strings.Join(ls.fails, "\n"))
}
