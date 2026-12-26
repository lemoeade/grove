package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// 会话里的编辑器标签：工作区模块存会话时（SpaceMod.session）由 saveTabs 记下打开的标签和编辑器组的布局，
// 打开工作区时（SpaceMod.restoreTabs）由 restoreTabs 照记的重开。

// saveTabs 把打开的标签（最多 workspace.MaxTabs 个）、当前标签和编辑器组的布局记进 s。
func (em EdMod) saveTabs(s *workspace.Session) {
	cur := em.CurrentDoc()
	idx := map[*docs.Doc]int{}
	for _, d := range em.AllDocs() {
		t, ok := sessionTab(d)
		if !ok || len(s.Tabs) == workspace.MaxTabs {
			continue
		}
		if d == cur {
			s.Active = len(s.Tabs)
		}
		idx[d] = len(s.Tabs)
		s.Tabs = append(s.Tabs, t)
	}
	s.Layout = em.layout(idx)
}

// sessionTab 是标签存进会话的样子；不记的（终端输出、变基向导、提交或改动不在了的 Diff 和历史版本、工作树里没提交的改动）ok 为假。
func sessionTab(d *docs.Doc) (t workspace.Tab, ok bool) {
	t = workspace.Tab{Pinned: d.Pinned, Preview: d.Preview, Top: d.Top}
	switch {
	case d.IsFile() && d.Abs != "" && d.Snapshot == 0:
		t.Path = d.Abs
	case isEdTerm(d) && d.Root != "": // 编辑器区的终端：Terms 里记着它（InEditor、Num），这里只记位置
		return workspace.Tab{Path: d.Root, Kind: workspace.TabTerm, Repo: d.Root, TermNum: d.TermNum, Pinned: true}, true
	case d.FromGit() && d.Root != "" && !d.Gone && d.Info != GoneNote && d.Change.Work == "": // 工作树磁盘上的：下次工作树多半已经变了、没了
		ch := d.Change
		t.Path, t.Repo, t.Change = d.Root, d.Root, &workspace.TabChange{Kind: changeKinds[ch.Kind], Path: ch.Path, Orig: ch.Orig,
			Sub: ch.Sub, Commit: ch.Commit, Parent: ch.Parent, Range: ch.Range}
		if ch.Code != 0 {
			t.Change.Code = string(rune(ch.Code))
		}
		t.Kind = workspace.TabVersion
		if d.IsChangeDiff() { // Diff 不记滚动：两个编辑器，重开时还会重排
			t.Kind, t.Preview, t.Top = workspace.TabDiff, false, 0
			return t, true
		}
	default:
		return t, false
	}
	t.Enc, t.Hex = string(d.ForcedEnc), d.Hex
	if d.IsFile() {
		t.Lang, t.Indent, t.Copy = d.Lang, d.Indent, d.Copy
	}
	if p, ok := d.Cursor(); ok {
		t.Line, t.Col = p.Line, p.Col
	} else if d.Pending != nil {
		t.Line, t.Col = d.Pending.Line, d.Pending.Col
	}
	if first, last := d.VisibleLines(); last > 0 { // 画过：以画出来的为准
		t.Top = first
	}
	return t, true
}

// changeKinds 是 git.Kind 在会话里的写法。
var changeKinds = map[git.Kind]string{git.Staged: "staged", git.Unstaged: "unstaged", git.Untracked: "untracked",
	git.InCommit: "commit", git.Conflict: "conflict"}

// gitTab 重开会话里的一个历史版本或 Diff 标签；仓库不在列表里、不是 Git 仓库、记的东西不全的为 nil。
func (em EdMod) gitTab(t workspace.Tab) *docs.Doc {
	r, c := em.a.RepoFor(t.Repo), t.Change
	if r == nil || r.Plain || c == nil || c.Path == "" || len(c.Code) > 1 || !inGit(r.Root) {
		return nil
	}
	ch := git.Change{Path: c.Path, Orig: c.Orig, Sub: c.Sub, Commit: c.Commit, Parent: c.Parent, Range: c.Range}
	if c.Code != "" {
		ch.Code = c.Code[0]
	}
	kind := -1
	for k, name := range changeKinds {
		if name == c.Kind {
			kind = int(k)
		}
	}
	if kind < 0 || git.Kind(kind) == git.InCommit && c.Commit == "" {
		return nil
	}
	ch.Kind = git.Kind(kind)
	switch {
	case t.Kind == workspace.TabVersion && ch.Kind == git.InCommit:
		return em.OpenVersion(r, ch)
	case t.Kind == workspace.TabDiff:
		return em.OpenDiff(r, ch, true)
	}
	return nil
}

// inGit 是 dir 或它上面哪一层有 .git（目录，或工作树、子模块里的文件）：和 git 自己找仓库一样往上找，只 stat、不跑 git。
// 重开会话时仓库的状态还没读，Repo.Plain 还不知道。
func inGit(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		up := filepath.Dir(dir)
		if up == dir {
			return false
		}
		dir = up
	}
}

// restoreTabs 重新打开上次的标签（Start 里）：磁盘上已经没有的文件、仓库不在了的历史版本和 Diff 跳过；光标读完再放，
// 滚动等编辑器第一次排好版再滚（界面里看 Doc.Top）。‹ › 的历史从当前标签重新开始，
// "最近打开"的顺序不因为这次重开而变。编辑器区的终端按号对上仓库的 Terms，对不上的标签丢掉、对不上的终端放回底栏。
func (em EdMod) restoreTabs(s *workspace.Session) {
	defer em.a.Term().settleEdTerms()
	defer em.hotOrphans()
	if s == nil || len(s.Tabs) == 0 {
		return
	}
	opened, active := em.openTabs(s)
	em.restoreLayout(s.Layout, opened)
	em.st().restored(active)
	if d := em.CurrentDoc(); d != nil {
		em.visit(d.Key())
		em.a.Git().syncChangeSel()
	}
}

// addTabs 把会话 s 里的标签开在现在的后面，选中 s 里选中的那个：从空工作区带过来的文件（SpaceMod.keepOpen）。
func (em EdMod) addTabs(s *workspace.Session) {
	if len(s.Tabs) == 0 {
		return
	}
	if _, active := em.openTabs(s); active != nil {
		em.SelectDoc(em.st().index(active))
	}
}

// openTabs 照 s 里记的一个个打开，"最近打开"的顺序不变；opened 和 s.Tabs 一一对着，没开成的是 nil。
func (em EdMod) openTabs(s *workspace.Session) (opened []*docs.Doc, active *docs.Doc) {
	recent := slices.Clone(em.a.W.Shared.Recent)
	opened = make([]*docs.Doc, len(s.Tabs))
	seen := map[string]*docs.Doc{} // 文件标签的路径 → 第一次开的那份：再出现就是它的镜像
	for i, t := range s.Tabs {
		var d *docs.Doc
		if t.Kind == workspace.TabTerm {
			if d = em.a.Term().restoreTermDoc(t); d != nil {
				opened[i] = d
				if i == s.Active {
					active = d
				}
			}
			continue
		}
		mirror := false
		switch first := seen[t.Path]; {
		case t.Kind != "":
			d = em.gitTab(t)
		case first != nil && !first.Hex && first.IsFile():
			d, mirror = em.mirrorOf(first), true
		default:
			if fi, err := os.Stat(t.Path); err == nil && !fi.IsDir() || errors.Is(err, fs.ErrNotExist) && em.hotHas(t.Path) {
				d = em.OpenPath(t.Path)
				seen[t.Path] = d
			}
		}
		if d == nil {
			continue
		}
		opened[i] = d
		if !mirror { // 镜像的编码、十六进制跟着第一份
			em.reopenAs(d, textenc.Encoding(t.Enc))
			if t.Hex && !d.Hex && d.WholeFile() { // 照十六进制开（二进制读好了自己就是）
				d.Hex, d.Buf, d.Image = true, nil, nil
				em.readDoc(d, true)
			}
		}
		restoreLook(d, t.Lang, t.Indent)
		d.Pinned = t.Pinned
		d.Preview = t.Preview && (docs.IsMarkdown(d.Name()) || docs.IsSVG(d.Name()))
		if t.Line > 0 || t.Col > 0 {
			d.JumpTo(docs.Jump{Line: t.Line, Col: t.Col})
		}
		d.Top = t.Top
		if i == s.Active {
			active = d
		}
	}
	em.a.W.Shared.Recent = recent
	return opened, active
}
