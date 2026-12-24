package app

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是贮藏之前和弹出之前的两个框，和贮藏那条命令：贮藏先开一个小框（说明可以不填，新文件默认一起），只贮藏选中的几个
// 文件走同一个框；弹出时有好几条就先挑一条。贮藏列表本身和它上面的操作在 stash.go。

// StashDialog 是"贮藏改动…"开的框：Message 可以不填；New 是连未跟踪的文件一起（git stash push -u）。
type StashDialog struct {
	Message string
	New     bool
	parts   []stashPart
}

// stashPart 是贮藏里一个仓库的那份：paths 是只贮藏的这几个文件（右键选中的），nil 是全部改动。
type stashPart struct {
	repo  *Repo
	paths map[string]bool
}

// StashPick 是弹出时有好几条贮藏的框：Hash 是挑中的那条，开的时候是最新的。
type StashPick struct {
	Repo *Repo
	Hash string
}

// stashable 是能贮藏的改动：冲突的（git 整个不肯）、子模块的（git stash 不管它们）不算。
func stashable(ch git.Change) bool { return ch.Kind != git.Conflict && ch.Sub == "" }

// onlyNamed 是 git add -N 只记了名字的新文件（没暂存的改名也是：旧的删了、新名字只记了名）。
func onlyNamed(ch git.Change) bool {
	return ch.IntentToAdd() || ch.Kind == git.Unstaged && ch.Code == 'R' && ch.Sub == ""
}

// changes 是这一份现在会贮藏的改动：选中的里已经没有改动了的不算，选的是没跟踪的目录里的文件时只有那几个。
func (p stashPart) changes() []git.Change {
	var out []git.Change
	for _, ch := range p.repo.Status.Changes {
		switch {
		case !stashable(ch):
		case p.paths == nil || p.paths[ch.Path]:
			out = append(out, ch)
		case ch.Dir:
			for _, f := range p.repo.Status.DirFiles[ch.Path] {
				if p.paths[f] {
					out = append(out, git.Change{Kind: git.Untracked, Path: f, Code: '?'})
				}
			}
		}
	}
	return out
}

// count 是这一份有几个文件，其中 fresh 个是新文件；整个没跟踪的目录按里面的文件数算（没列到的算一个）。
func (p stashPart) count() (n, fresh int) {
	seen := map[string]bool{}
	for _, ch := range p.changes() {
		if seen[ch.Path] { // 暂存了一半的列着两行
			continue
		}
		seen[ch.Path] = true
		k := max(len(p.repo.Status.DirFiles[ch.Path]), 1)
		if n += k; ch.Kind == git.Untracked || onlyNamed(ch) {
			fresh += k
		}
	}
	return n, fresh
}

// Stash 开"贮藏改动…"的框，贮藏仓库 r 的全部改动。
func (gm GitMod) Stash(r *Repo) {
	if gm.a.Ops().Blocked(StashWhy(r)) {
		return
	}
	gm.a.Win().ShowDialog(&StashDialog{New: true, parts: []stashPart{{repo: r}}})
}

// StashChanges 开同一个框，只贮藏 rows 里的文件；跨仓库的每个仓库各贮藏一份。
func (gm GitMod) StashChanges(rows []ChangeRow) {
	d := &StashDialog{New: true}
	repos, paths := byRepo(rows, stashable)
	for _, r := range repos {
		if gm.a.Ops().Blocked(StashWhy(r)) {
			return
		}
		p := stashPart{repo: r, paths: map[string]bool{}}
		for _, x := range paths[r] {
			p.paths[x] = true
		}
		d.parts = append(d.parts, p)
	}
	if len(d.parts) > 0 {
		gm.a.Win().ShowDialog(d)
	}
}

// CanStash 是 rows 里能贮藏的有几个文件；why 是"贮藏选中的 N 个文件…"不能做的原因：没有能贮藏的，或哪个仓库现在贮藏不了。
func CanStash(rows []ChangeRow) (n int, why string) {
	repos, paths := byRepo(rows, stashable)
	for _, r := range repos {
		slices.Sort(paths[r])
		n += len(slices.Compact(paths[r])) // 暂存了一半的选了两行，还是一个文件
		why = cmp.Or(why, StashWhy(r))
	}
	if len(repos) == 0 {
		why = i18n.T("没有可贮藏的改动")
	}
	return n, why
}

// Repos 是框里要贮藏的仓库。
func (d *StashDialog) Repos() []*Repo {
	rs := make([]*Repo, len(d.parts))
	for i, p := range d.parts {
		rs[i] = p.repo
	}
	return rs
}

// Chosen 是只贮藏选中的文件：新文件是自己选的，不再问要不要带上。
func (d *StashDialog) Chosen() bool { return len(d.parts) > 0 && d.parts[0].paths != nil }

// Count 是照现在填的会贮藏几个文件，fresh 是改动里有几个新文件（没勾 New 时不在 n 里）。
func (d *StashDialog) Count() (n, fresh int) {
	for _, p := range d.parts {
		a, b := p.count()
		if fresh += b; !d.New {
			a -= b
		}
		n += a
	}
	return n, fresh
}

// Command 是框底下写的那条命令；选中的文件不写出来，只写几个。
func (d *StashDialog) Command() string {
	args := []string{"git stash push"}
	n, fresh := d.Count()
	if d.New && fresh > 0 {
		args = append(args, "-u")
	}
	if msg := strings.TrimSpace(d.Message); msg != "" {
		args = append(args, `-m "`+msg+`"`)
	}
	if d.Chosen() {
		args = append(args, "--", i18n.Tn("（%d 个文件）", n))
	}
	return strings.Join(args, " ")
}

// RunStash 照框 d 里填的贮藏，每个仓库一条。改了没保存的先存盘（git 贮藏的是磁盘上的）。
func (gm GitMod) RunStash(d *StashDialog) {
	msg := strings.TrimSpace(d.Message)
	for _, p := range d.parts {
		n, fresh := p.count()
		if !d.New {
			n -= fresh
		}
		if n == 0 {
			continue
		}
		var paths []string
		for _, ch := range p.changes() {
			paths = append(paths, ch.Path)
		}
		gm.a.Ops().savedFirst(p.repo, paths, func() { gm.pushStash(p, msg, d.New && fresh > 0, n) })
	}
}

// pushStash 排贮藏那几条命令：先把 git stash 应付不了的从暂存区里拿出来，再贮藏，说贮藏了几个文件，按钮弹回来。
//
// git stash 应付不了的：暂存区里有 git add -N 记的名字时它整个不肯（"Entry … not uptodate"），不管贮藏的是不是那个；
// 只贮藏几个文件时，暂存了的删除、改名的旧名字不在暂存区里，它说没有这个文件（还留下一条存了一半的贮藏）。
// 拿出来以后前一种是未跟踪的，后一种是没暂存的删除，都贮藏得了。
func (gm GitMod) pushStash(p stashPart, msg string, fresh bool, n int) {
	r, om := p.repo, gm.a.Ops()
	if r.Gone() {
		return
	}
	var out, paths []string
	for _, ch := range p.changes() {
		names := []string{ch.Path}
		if ch.Code == 'R' && ch.Orig != "" {
			names = append(names, ch.Orig)
		}
		paths = append(paths, names...)
		if p.paths != nil && ch.Kind == git.Staged && (ch.Code == 'D' || ch.Code == 'R') {
			out = append(out, names...)
		}
	}
	named := namesOnly(r)
	om.dropNames(r, append(out, named...))
	named = slices.DeleteFunc(named, func(x string) bool { return fresh && slices.Contains(paths, x) }) // 这次贮藏走的不用记回去
	args := []string{"stash", "push", "-q"}
	if fresh || p.paths != nil { // 只贮藏几个文件时 -u 也只管这几个；拿出暂存区的改名，新名字是未跟踪的
		args = append(args, "-u")
	}
	if msg != "" {
		args = append(args, "-m", msg)
	}
	o := &Op{Label: i18n.T("贮藏"), Args: args, Cmd: opCmdLine(args)}
	if p.paths != nil {
		slices.Sort(paths)
		paths = slices.Compact(paths)
		o = pathOp(o.Label, paths, args...)
		gm.markGitAfter(r, paths)
	}
	var before, after string // refs/stash：git 没有可贮藏的时候也算做成了，看它挪没挪
	o.Check = func(ctx context.Context, root string) error { before = topStash(ctx, root); return nil }
	o.Rest = func(ctx context.Context, root string) ([]string, error) { after = topStash(ctx, root); return nil, nil }
	o.End = func(_ string, err error) Ending {
		e := Ending{Next: om.backNames(r, named)}
		switch {
		case err != nil:
		case after == before:
			e.Stopped = i18n.T("没有可贮藏的改动")
		default:
			e.Done, e.Action = i18n.Tn("贮藏了 %d 个文件", n), i18n.T("弹出")
			e.Do = func() { gm.popHash(r, after) }
		}
		return e
	}
	om.enqueue(r, o)
}

// topStash 是最新那条贮藏的提交，没有是空的（后台，只读）。
func topStash(ctx context.Context, root string) string {
	out, _ := git.RunCtx(ctx, root, "rev-parse", "--verify", "-q", "refs/stash")
	return strings.TrimSpace(string(out))
}

// popHash 弹出提交是 hash 的那条贮藏；已经不在了就说一句。
func (gm GitMod) popHash(r *Repo, hash string) {
	for _, s := range r.Extra.Stashes {
		if s.Hash == hash {
			gm.StashPopRef(r, s)
			return
		}
	}
	gm.a.SayNot(gm.a.inRepo(r, i18n.T("那条贮藏已经不在了")))
}

// StashPop 弹出贮藏：只有一条就弹它；有好几条先开框挑一条，默认是最新的。
func (gm GitMod) StashPop(r *Repo) {
	if gm.a.Ops().Blocked(StashPopWhy(r)) {
		return
	}
	if ss := r.Extra.Stashes; len(ss) > 1 {
		gm.peekStashes(r)
		gm.a.Win().ShowDialog(&StashPick{Repo: r, Hash: ss[0].Hash})
		return
	}
	gm.StashPopRef(r, r.Extra.Stashes[0])
}

// PopPicked 弹出框 d 里挑中的那条。
func (gm GitMod) PopPicked(d *StashPick) { gm.popHash(d.Repo, d.Hash) }

// peekStashes 读仓库 r 的贮藏里各有几个文件、叫什么（没写说明的按文件名认）：读过的不再读，正在读的不重读。
func (gm GitMod) peekStashes(r *Repo) {
	p := PanelOf(r)
	if p.peeking || !p.peekMissing(r.Extra.Stashes) {
		return
	}
	p.peeking = true
	ss := slices.Clone(r.Extra.Stashes)
	root := r.Root
	core.Go(repoScope(gm.a, r), func(ctx context.Context) (map[string]git.StashPeek, error) {
		return git.PeekStashes(ctx, root, ss)
	}, func(got map[string]git.StashPeek, _ error) {
		p.peeking = false
		if p.StashPeek == nil {
			p.StashPeek = map[string]git.StashPeek{}
		}
		for _, s := range ss { // 读不了的记成空的：名字用 git 起的，不一遍遍重读
			p.StashPeek[s.Hash] = got[s.Hash]
		}
		p.ver++
	})
}

// peekMissing 是 ss 里有没读过的。
func (p *RepoPanel) peekMissing(ss []git.Stash) bool {
	return slices.ContainsFunc(ss, func(s git.Stash) bool { _, ok := p.StashPeek[s.Hash]; return !ok })
}

// SyncStashPeek 每跳对一次：贮藏那一组展开着的仓库，贮藏里有什么没读过的在后台读。
func (gm GitMod) SyncStashPeek() {
	if !gm.a.W.Shared.Settings.ShowStashes {
		return
	}
	for _, r := range gm.a.Ws.Repos {
		if len(r.Extra.Stashes) > 0 && PanelOf(r).GroupOpen(GroupStash) {
			gm.peekStashes(r)
		}
	}
}

// StashName 是贮藏在界面里叫什么：贮藏时写的说明；没写就是里面的文件名（"cart.ts、login.ts"、"cart.ts 等 3 个文件"），
// own 为假；文件还没读到、读不了的是 git 起的名字里的提交标题。
func StashName(r *Repo, s git.Stash) (name string, own bool) {
	return stashName(s, PanelOf(r).StashPeek[s.Hash])
}

func stashName(s git.Stash, peek git.StashPeek) (name string, own bool) {
	if note := s.Note(); note != "" {
		return note, true
	}
	switch {
	case len(peek.Names) == 0:
		_, title, _ := strings.Cut(s.Message, ": ") // "WIP on main: 1a2b3c4 标题"
		if _, rest, ok := strings.Cut(title, " "); ok {
			title = rest
		}
		if title == "" {
			title = s.Message
		}
		return title, false
	case peek.N > len(peek.Names):
		return i18n.Tn("%s 等 %d 个文件", peek.Names[0], peek.N), false
	}
	return i18n.List(peek.Names), false
}
