package app

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件按工作区记住上次的样子：打开的文件标签（固定没有、光标、滚到哪）、当前仓库、
// 文件树里展开的仓库和目录、Git 栏里点过箭头的仓库段和收起的分组、展开的"工作树"块、底栏的终端标签（名字、顺序和目录）、三栏的开关和大小。关窗口和窗口切走时随 SaveState 存进 state.json，下次打开
// 同一个工作区文件时 New（展开状态）和 Start（标签）里放回去。历史版本和 Diff 标签也记（按提交的 SHA
// 重开；提交不在了、改动不在了的不再记），终端输出和变基向导的不记。

// sessionKey 是这个工作区在 state.json 里的键：工作区文件的绝对路径；空工作区没有路径，是 ""，它的会话记在 loose 里（looseFiles）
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
	s := &workspace.Session{Active: -1, Added: slices.Clone(sp.a.Ws.Added), Hidden: slices.Clone(sp.a.Ws.Hidden), Order: slices.Clone(sp.st().order)}
	sp.a.Ed().saveTabs(s)
	p := sp.a.keptPanels()
	s.Panels = &p
	if r := sp.a.Ws.Current(); r != nil {
		s.Repo = r.Root
	}
	for _, r := range sp.a.Ws.Repos {
		sp.a.Tree().saveRepoTree(s, r)
		sp.a.Git().savePanel(s, r)
		if ts := sp.a.Term().sessionTerms(r); ts != nil {
			if s.Terms == nil {
				s.Terms = map[string]*workspace.Terms{}
			}
			s.Terms[r.Root] = ts
		}
	}
	return s
}

// keepOrder 记下文件夹里的仓库现在的先后 roots（拖过、上移下移过的）：文件夹没有地方写顺序，往里面放文件又是动用户的东西，
// 所以记在会话里。移除了的（不在 roots 里）留在原来的位置。
func (sp SpaceMod) keepOrder(roots []string) {
	all, k := slices.Clone(sp.a.Ws.WsRoots), 0
	for i, root := range all {
		if slices.Contains(roots, root) {
			all[i] = roots[k]
			k++
		}
	}
	sp.a.Ws.WsRoots, sp.st().order = all, all
	if slices.IsSorted(all) { // 又排回按名字的了，和没排过一样：以后多出来的仓库照名字插进去
		sp.st().order = nil
	}
	sp.a.MarkDirty()
}

// ordered 是文件夹里找到的仓库 roots 照会话 s 里记的先后排好的；没记过的（后来才有的）排在后面。
func (sp SpaceMod) ordered(roots []string, s *workspace.Session) []string {
	if s == nil || len(s.Order) == 0 {
		return roots
	}
	sp.st().order = s.Order
	at := func(root string) int {
		if i := slices.Index(s.Order, root); i >= 0 {
			return i
		}
		return len(s.Order)
	}
	out := slices.Clone(roots)
	slices.SortStableFunc(out, func(x, y string) int { return at(x) - at(y) })
	return out
}

// restoreTree 放回当前仓库和文件树的展开状态（New 里，仓库列表建好之后）。
func (sp SpaceMod) restoreTree(s *workspace.Session) {
	if i := slices.IndexFunc(sp.a.Ws.Repos, func(r *Repo) bool { return r.Root == s.Repo }); i >= 0 {
		sp.a.Ws.Selected = i
	}
	for _, r := range sp.a.Ws.Repos {
		sp.a.Tree().restoreRepoTree(s, r)
		sp.a.Git().restorePanel(s, r)
		sp.a.Term().restoreTerms(r, s.Terms[r.Root])
	}
}

// readSession 取出 st 里这个工作区的会话，记着给 restoreTabs 用；空工作区的是 st.Loose 的第一份。没有时是 nil。
func (sp SpaceMod) readSession(st workspace.State) *workspace.Session {
	s := &sp.st().saved
	if sp.a.Ws.WsPath != "" {
		*s = st.Sessions[sp.sessionKey()]
	} else if len(st.Loose) > 0 {
		*s = st.Loose[0]
	}
	return *s
}

// restoreTabs 重新打开上次的标签（Start 里）：照这个工作区的会话交给编辑器模块（EdMod.restoreTabs）。
func (sp SpaceMod) restoreTabs() { sp.a.Ed().restoreTabs(sp.st().saved) }

// sessionSaveGap 是会话隔多久兜底存一次。
const sessionSaveGap = 2 * time.Second

// saveTick 是每拍的兜底存盘（EndFrame 调）：会话里的东西（开着的标签、展开的目录、当前仓库……）不是每处改动都 MarkDirty，
// 以前这些只在关窗口、退出时才写进 state.json，崩溃、被强杀、断电之后重开回到的是很久以前的样子。
// 现在离上一次存盘过了 sessionSaveGap 的那一拍存一次：内容没变不写盘（Store.Save 比过字节），所以平时只是编一遍 JSON；
// 没有输入就没有拍，也就不存——最多丢最后这一段里的改动。
func (sp SpaceMod) saveTick() {
	if sp.a.W.StateDir == "" {
		return
	}
	now := sp.a.Win().now()
	if sp.a.W.save.at.IsZero() { // 还没存过（刚开的窗口）：从现在算起
		sp.a.W.save.at = now
		return
	}
	if now.Sub(sp.a.W.save.at) >= sessionSaveGap {
		sp.a.Flush()
	}
}
