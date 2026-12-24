package app

import (
	"context"
	"path/filepath"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是空工作区里开着的文件：退出时记下、下次重开（looseFiles）；它在哪个仓库里（AroundRepo，侧栏给个打开的按钮）；
// 打开了那个仓库它接着开着（keepOpen）。

// looseFiles 是空工作区里开着的文件和布局；有工作区、没开着文件时为 nil。
func (sp SpaceMod) looseFiles() *workspace.Session {
	if sp.a.Ws.WsPath != "" {
		return nil
	}
	s := sp.session()
	if len(s.Tabs) == 0 {
		return nil
	}
	s.Added, s.Hidden = nil, nil // 老版本顶层的，归给下一个打开的工作区
	return s
}

// aroundRepo 是目录 dir 所在的仓库的根；不在仓库里、还没问到时 root 为空。
type aroundRepo struct {
	dir, root string
	ask       core.Latest
}

// syncAround 每一拍看一眼空工作区里开着哪个文件：换了目录就在后台问 git 它在哪个仓库里。
func (sp SpaceMod) syncAround() {
	if sp.a.Ws.WsPath != "" {
		return
	}
	ar, dir := &sp.st().around, ""
	if d := sp.a.Ed().CurrentDoc(); d != nil && d.IsFile() && d.Abs != "" {
		dir = filepath.Dir(d.Abs)
	}
	if dir == ar.dir {
		return
	}
	ar.dir = dir
	if dir == "" || !inGit(dir) {
		ar.root = ""
		ar.ask.Cancel()
		return
	}
	core.GoLatest(&ar.ask, wsScope(sp.a), func(context.Context) (string, error) { return git.Toplevel(dir) },
		func(root string, err error) { ar.root = root }) // 出错时 root 是空的
}

// AroundRepo 是空工作区里开着的文件和它所在的仓库；没开着文件、不在仓库里时 root 为空。
func (sp SpaceMod) AroundRepo() (file, root string) {
	ar := &sp.st().around
	if d := sp.a.Ed().CurrentDoc(); ar.root != "" && d != nil && sp.a.Ws.WsPath == "" {
		return d.Title, ar.root
	}
	return "", ""
}

// OpenAround 打开那个仓库；开着的文件接着开着（switchTo 里的 keepOpen）。
func (sp SpaceMod) OpenAround() {
	if _, root := sp.AroundRepo(); root != "" {
		sp.OpenWorkspace(root)
	}
}

// keepOpen 从空工作区换过来以后，把那时开着的文件里属于这个工作区的重新开上：打开一个文件、再打开它的仓库，文件不该没了。
// 仓库外的不带过来，和换工作区时一样。
func (sp SpaceMod) keepOpen(s *workspace.Session) {
	if s == nil {
		return
	}
	in := func(t workspace.Tab) bool {
		r, rel := sp.a.MD().linkRepo(t.Path)
		return r != nil && rel != "" && t.Kind == ""
	}
	if s.Active >= 0 && s.Active < len(s.Tabs) && !in(s.Tabs[s.Active]) {
		s.Active = -1
	}
	was := s.Active
	var tabs []workspace.Tab
	for i, t := range s.Tabs {
		if in(t) {
			if i == was {
				s.Active = len(tabs)
			}
			tabs = append(tabs, t)
		}
	}
	s.Tabs, s.Layout = tabs, nil
	sp.a.Ed().addTabs(s)
}
