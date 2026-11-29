package app

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件按工作区记住上次的样子：打开的文件标签（固定没有、光标、滚到哪）、当前仓库、
// 文件树里展开的仓库和目录、Git 栏里点过箭头的仓库段和收起的分组、展开的"工作树"块、底栏的终端标签（名字、顺序和目录）、三栏的开关和大小。关窗口和窗口切走时随 SaveState 存进 state.json，下次打开
// 同一个工作区文件时 New（展开状态）和 Start（标签）里放回去。历史版本和 Diff 标签也记（按提交的 SHA
// 重开；提交不在了、改动不在了的不再记），终端输出和变基向导的不记。

// sessionKey 是这个工作区在 state.json 里的键：工作区文件的绝对路径；空工作区没有会话，是 ""
// （filepath.Abs("") 是当前目录，会撞上把它当工作区打开过的会话）。
func (sp SpaceMod) sessionKey() string {
	if sp.a.Ws.WsPath == "" {
		return ""
	}
	if abs, err := filepath.Abs(sp.a.Ws.WsPath); err == nil {
		return abs
	}
	return filepath.Clean(sp.a.Ws.WsPath)
}

// session 是现在的样子。
func (sp SpaceMod) session() *workspace.Session {
	s := &workspace.Session{Active: -1, Added: slices.Clone(sp.a.Ws.Added), Hidden: slices.Clone(sp.a.Ws.Hidden)}
	sp.edTabs().saveTabs(s)
	p := sp.a.keptPanels()
	s.Panels = &p
	if r := sp.a.Ws.Current(); r != nil {
		s.Repo = r.Root
	}
	for _, r := range sp.a.Ws.Repos {
		if TreeOf(r).Expanded {
			s.Open = append(s.Open, r.Root)
		}
		if dirs := slices.Sorted(maps.Keys(FilesOf(r).Open)); len(dirs) > 0 {
			if s.Dirs == nil {
				s.Dirs = map[string][]string{}
			}
			s.Dirs[r.Root] = dirs
		}
		PanelOf(r).save(s, r.Root)
		if ts := sp.term().sessionTerms(r); ts != nil {
			if s.Terms == nil {
				s.Terms = map[string]*workspace.Terms{}
			}
			s.Terms[r.Root] = ts
		}
	}
	return s
}

// restoreTree 放回当前仓库和文件树的展开状态（New 里，仓库列表建好之后）。
func (sp SpaceMod) restoreTree(s *workspace.Session) {
	if i := slices.IndexFunc(sp.a.Ws.Repos, func(r *Repo) bool { return r.Root == s.Repo }); i >= 0 {
		sp.a.Ws.Selected = i
	}
	for _, r := range sp.a.Ws.Repos {
		TreeOf(r).Expanded = slices.Contains(s.Open, r.Root)
		for _, d := range s.Dirs[r.Root] {
			FilesOf(r).SetOpen(d, true)
		}
		PanelOf(r).restore(s, r.Root)
		TermsOf(r).restore(s.Terms[r.Root])
	}
}

// restoreTabs 重新打开上次的标签（Start 里）：照这个工作区的会话交给编辑器模块（EdMod.restoreTabs）。
func (sp SpaceMod) restoreTabs() { sp.edTabs().restoreTabs(sp.a.Ws.saved) }
