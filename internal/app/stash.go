package app

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是贮藏（git stash）：Git 栏里每个仓库段的贮藏列表上的应用 / 弹出 / 丢弃、展开看文件、只应用其中几个文件
// （贮藏改动、弹出时挑一条在 stashing.go），和仓库的网页（GitHub、GitLab、Bitbucket、Gitea 或通用，设置里能按主机指定）。列表本身是 git.ReadRefresh 只读读来的。

// StashApply 把一条贮藏的改动放回工作区，贮藏留着。按提交（s.Hash）应用，不按 stash@{n}：点下去到排到它之间
// 别处贮藏 / 弹出过，序号会挪，提交不会。
func (gm GitMod) StashApply(r *Repo, s git.Stash) {
	gm.a.Ops().putStash(r, &Op{Label: i18n.T("应用贮藏"), Args: []string{"stash", "apply", s.Hash}}, s, true)
}

// StashPopRef 把一条贮藏的改动放回工作区，成功了就删掉它（有冲突时 git 留着它）。pop 只认 stash@{n}：
// 排到它时先核对序号还指着这条（stashCheck），挪了就不跑。
func (gm GitMod) StashPopRef(r *Repo, s git.Stash) {
	gm.a.Ops().putStash(r, &Op{Label: i18n.T("弹出贮藏"), Args: []string{"stash", "pop", s.Ref}, Check: stashCheck(s)}, s, false)
}

// StashDrop 丢掉一条贮藏；先问，说里面有几个文件（没读过的先读）。排到它时再核对一次 stash@{n} 还指着它（stashCheck），
// 挪了就不丢。丢完的那句上能撤销：提交还在，git stash store 把它记回去。
func (gm GitMod) StashDrop(r *Repo, s git.Stash) {
	p := PanelOf(r)
	if peek, ok := p.StashPeek[s.Hash]; ok {
		gm.askDrop(r, s, peek)
		return
	}
	root := r.Root
	core.Go(repoScope(gm.a, r), func(ctx context.Context) (map[string]git.StashPeek, error) {
		return git.PeekStashes(ctx, root, []git.Stash{s})
	}, func(got map[string]git.StashPeek, _ error) { gm.askDrop(r, s, got[s.Hash]) }) // 读不了的照样问，不说几个
}

func (gm GitMod) askDrop(r *Repo, s git.Stash, peek git.StashPeek) {
	name, _ := stashName(s, peek)
	msg := i18n.T("里面的改动会丢掉，只能在丢完的提示上马上撤销。")
	if peek.N > 0 {
		msg = i18n.Tn("里面 %d 个文件的改动会丢掉，只能在丢完的提示上马上撤销。", peek.N)
	}
	gm.a.AskDanger(gm.a.inRepo(r, i18n.Tf("丢弃贮藏“%s”？", name)), msg, i18n.T("丢弃"), func() {
		o := &Op{Label: i18n.T("丢弃贮藏"), Args: []string{"stash", "drop", "-q", s.Ref}, Check: stashCheck(s)}
		o.Cmd = opCmdLine(o.Args)
		o.End = func(_ string, err error) Ending {
			if err != nil {
				return Ending{}
			}
			return Ending{Done: i18n.Tf("丢弃了贮藏“%s”", name), Action: i18n.T("撤销"), Do: func() { gm.undrop(r, s, name) }}
		}
		gm.a.Ops().enqueue(r, o)
	})
}

// undrop 把刚丢掉的贮藏记回去：成了最新的那条，名字照旧。
func (gm GitMod) undrop(r *Repo, s git.Stash, name string) {
	o := &Op{Label: i18n.T("撤销丢弃贮藏"), Args: []string{"stash", "store", "-q", "-m", s.Message, s.Hash}}
	o.Cmd = opCmdLine(o.Args)
	o.End = func(_ string, err error) Ending {
		if err != nil {
			return Ending{}
		}
		return Ending{Done: i18n.Tf("贮藏“%s”回来了", name)}
	}
	gm.a.Ops().enqueue(r, o)
}

// stashCheck 是排到命令、跑之前（后台）核对 s.Ref 还指着 s.Hash：问的时候到排到它之间，别处（终端、别的工具、
// 队列里排在前面的贮藏 / 弹出）可能挪了序号，按旧序号就弹出 / 丢掉了别的那条。
func stashCheck(s git.Stash) func(ctx context.Context, root string) error {
	return func(ctx context.Context, root string) error {
		return verifyRef(ctx, root, s.Ref, s.Hash, i18n.Tf("贮藏列表刚变过，%s 已经不是那一条了；看一眼再试", s.Ref))
	}
}

// StashFileRows 是右键贮藏里的文件 cr 时“应用”管哪些文件（见 actOn）：它在两行以上的选中里，就是选中的、同一条贮藏里的文件；不然只有它。
func (gm GitMod) StashFileRows(cr ChangeRow) []git.Change {
	return actOn(cr.Change, gm.st().Chosen.Has(cr.Key()), func() []git.Change {
		var out []git.Change
		for _, o := range gm.GitRows() {
			if o.Kind == RowStashFile && o.Repo == cr.Repo && o.Stash.Hash == cr.Stash.Hash && gm.st().Chosen.Has(o.Key()) {
				out = append(out, o.Change)
			}
		}
		return out
	})
}

// ApplyStashFiles 只把贮藏里的这几个文件放回工作区（git restore --source --worktree：暂存区不动，贮藏留着）。
// 跟踪的文件从贮藏的提交取，没跟踪的从它的第三个父提交取（Change.Commit 已经分好）；贮藏里删掉的文件不管，
// 改名的只放回新名字。工作区里这些文件已经有改动的（含未跟踪、被忽略的）先问，会覆盖掉。
func (gm GitMod) ApplyStashFiles(r *Repo, files []git.Change) {
	groups := map[string][]string{}
	var order, dirty []string
	n := 0
	for _, ch := range files {
		if ch.Code == 'D' {
			continue
		}
		if _, ok := groups[ch.Commit]; !ok {
			order = append(order, ch.Commit)
		}
		groups[ch.Commit] = append(groups[ch.Commit], ch.Path)
		n++
		_, changed := r.ChangeOf(ch.Path)
		if !changed && ch.Code == 'A' { // 那里有一个被忽略的文件时状态里没有它
			_, err := os.Lstat(filepath.Join(r.Root, ch.Path))
			changed = err == nil
		}
		if changed {
			dirty = append(dirty, ch.Path)
		}
	}
	if n == 0 {
		return
	}
	run := func() {
		for i, c := range order {
			o := pathOp(i18n.T("应用贮藏里的文件"), groups[c], "restore", "--source="+c, "--worktree")
			if i == len(order)-1 {
				o.Then = func(string) { gm.a.Say(i18n.Tn("已应用 %d 个文件", n)) }
			}
			gm.a.Ops().enqueue(r, o)
		}
	}
	if len(dirty) == 0 {
		run()
		return
	}
	gm.a.AskDanger(gm.a.inRepo(r, i18n.T("覆盖工作区的改动？")), i18n.Tf("会覆盖工作区里 %s 的改动，不能撤销。", i18n.List(dirty)), i18n.T("应用改动"), run)
}

// ToggleStash 展开 / 收起 Git 栏里的一条贮藏（点它、回车、点箭头、右键）：展开时在后台读它改了哪些文件（只读，读过的不再读），
// 下面一行一个；一个仓库可以同时展开好几条。Git 栏的选中停到这条贮藏上（点它的时候列表也在选它，别抢回去）。
func (gm GitMod) ToggleStash(r *Repo, s git.Stash) {
	gm.hold(ChangeRow{Kind: RowStash, Repo: r, Stash: s}.Key())
	p := PanelOf(r)
	if p.StashOpen[s.Hash] {
		delete(p.StashOpen, s.Hash)
		p.ver++
		gm.syncChangeSel()
		return
	}
	if p.StashOpen == nil {
		p.StashOpen = map[string]bool{}
	}
	p.StashOpen[s.Hash] = true
	p.ver++
	gm.syncChangeSel()
	if _, ok := p.StashFiles[s.Hash]; ok {
		return
	}
	root := r.Root
	core.Go(repoScope(gm.a, r), func(ctx context.Context) ([]git.Change, error) {
		return git.StashFiles(ctx, root, s)
	}, func(fs []git.Change, err error) {
		p := PanelOf(r)
		if !p.StashOpen[s.Hash] || r.Gone() { // 读的时候收起了、移除了仓库
			return
		}
		if err != nil {
			delete(p.StashOpen, s.Hash)
			p.ver++
			gm.syncChangeSel()
			gm.a.Fail(i18n.T("读贮藏的文件失败"), err)
			return
		}
		if p.StashFiles == nil {
			p.StashFiles = map[string][]git.Change{}
		}
		p.StashFiles[s.Hash] = fs
		p.ver++
		gm.syncChangeSel()
	})
}

// syncStashOpen 在重读了贮藏列表之后：不在了的贮藏（弹出、丢弃）收起，读过的文件、里面有什么也扔掉。
func syncStashOpen(r *Repo) {
	p := PanelOf(r)
	has := func(h string) bool {
		return slices.ContainsFunc(r.Extra.Stashes, func(s git.Stash) bool { return s.Hash == h })
	}
	changed := false
	for h := range p.StashOpen {
		if !has(h) {
			delete(p.StashOpen, h)
			changed = true
		}
	}
	for h := range p.StashFiles {
		if !has(h) {
			delete(p.StashFiles, h)
			changed = true
		}
	}
	maps.DeleteFunc(p.StashPeek, func(h string, _ git.StashPeek) bool { return !has(h) })
	if changed {
		p.ver++
	}
}

// InStash 是 ch 是读过的贮藏里的文件（贮藏的提交不推送，网页上没有）。
func (p *RepoPanel) InStash(ch git.Change) bool {
	if ch.Kind != git.InCommit {
		return false
	}
	for _, fs := range p.StashFiles {
		if slices.ContainsFunc(fs, func(f git.Change) bool { return f.Commit == ch.Commit }) {
			return true
		}
	}
	return false
}

// OpenWeb 用浏览器打开仓库在托管网站上的一个网页。
func (gm GitMod) OpenWeb(u string) {
	if err := gm.a.W.Host.OpenURL(u); err != nil {
		gm.a.Fail(i18n.T("打开网页失败"), err)
	}
}

// WebOf 是这个仓库的网页：从远程地址认出来的风格，设置 → Git 的"自建的 Git 网站"表里给这台主机指定了就按那个。
func (gm GitMod) WebOf(r *Repo) git.Web {
	w := r.Extra.Web
	return w.With(git.WebKind(gm.a.W.Shared.Settings.WebKindFor(w.Host)))
}

// WebLines 是编辑器右键"在 … 打开这几行"的网页：选区（没选就是光标那行）在网页上的那几行，钉在 WebRef。
// 文件没保存、工作区里有改动、没提交过时行号对不上网页，why 是原因（菜单项灰）；没有网页时 u 也是空的。
func (gm GitMod) WebLines(d *docs.Doc) (u, why string) {
	r := gm.a.RepoFor(d.Root)
	if r == nil || !d.IsFile() || d.Rel == "" || !r.Extra.Web.OK() {
		return "", ""
	}
	sel := d.Selection()
	from, to := min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)
	l0, l1 := d.Buf.Pos(from).Line, d.Buf.Pos(to).Line
	if l1 > l0 && d.Buf.Pos(to).Col == 0 {
		l1-- // 选到下一行行首的不算那一行
	}
	u = gm.WebOf(r).Lines(r.WebRef(), d.Rel, l0+1, l1+1)
	switch code := ChangedIn(r, d.Rel); {
	case d.Modified():
		why = i18n.T("先保存")
	case code == 'A' || Untracked(r)(d.Rel):
		why = i18n.T("还没有提交过")
	case code != 0:
		why = i18n.T("工作区里有改动，行号对不上")
	}
	return u, why
}
