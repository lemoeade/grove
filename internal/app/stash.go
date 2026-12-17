package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是贮藏（git stash）：贮藏改动、Git 栏里每个仓库段的贮藏列表上的应用 / 弹出 / 丢弃、展开看文件、只应用其中几个文件，
// 和仓库的网页（GitHub、GitLab、Bitbucket、Gitea 或通用，设置里能按主机指定）。列表本身是 git.ReadRefresh 只读读来的。

// Stash 贮藏改动。
func (gm GitMod) Stash(r *Repo) {
	if gm.opsQueue().Blocked(StashWhy(r)) {
		return
	}
	gm.opsQueue().RunOp(r, i18n.T("贮藏"), "stash", "push", "-q")
}

// StashPop 弹出最新的贮藏。
func (gm GitMod) StashPop(r *Repo) {
	if gm.opsQueue().Blocked(StashPopWhy(r)) {
		return
	}
	gm.opsQueue().RunOp(r, i18n.T("弹出贮藏"), "stash", "pop", "-q")
}

// StashApply 把一条贮藏的改动放回工作区，贮藏留着。按提交（s.Hash）应用，不按 stash@{n}：点下去到排到它之间
// 别处贮藏 / 弹出过，序号会挪，提交不会。
func (gm GitMod) StashApply(r *Repo, s git.Stash) {
	gm.opsQueue().RunOp(r, i18n.T("应用贮藏"), "stash", "apply", "-q", s.Hash)
}

// StashPopRef 把一条贮藏的改动放回工作区，成功了就删掉它（有冲突时 git 留着它）。pop 只认 stash@{n}：
// 排到它时先核对序号还指着这条（stashCheck），挪了就不跑。
func (gm GitMod) StashPopRef(r *Repo, s git.Stash) {
	gm.opsQueue().runChecked(r, i18n.T("弹出贮藏"), stashCheck(s), nil, "stash", "pop", "-q", s.Ref)
}

// StashDrop 丢掉一条贮藏；先问。排到它时再核对一次 stash@{n} 还指着它（stashCheck），挪了就不丢。
func (gm GitMod) StashDrop(r *Repo, s git.Stash) {
	gm.a.AskDanger(gm.a.inRepo(r, i18n.Tf("丢弃贮藏 %s？", s.Ref)), i18n.Tf("“%s”里的改动会丢掉，不能撤销。", s.Message), i18n.T("丢弃"), func() {
		gm.opsQueue().runChecked(r, i18n.T("丢弃贮藏"), stashCheck(s), nil, "stash", "drop", "-q", s.Ref)
	})
}

// stashCheck 是排到命令、跑之前（后台）核对 s.Ref 还指着 s.Hash：问的时候到排到它之间，别处（终端、别的工具、
// 队列里排在前面的贮藏 / 弹出）可能挪了序号，按旧序号就弹出 / 丢掉了别的那条。
func stashCheck(s git.Stash) func(ctx context.Context, root string) error {
	return func(ctx context.Context, root string) error {
		out, err := git.RunCtx(ctx, root, "rev-parse", "-q", "--verify", "--end-of-options", s.Ref)
		if err != nil {
			if errors.Is(err, git.ErrCanceled) || ctx.Err() != nil {
				return git.ErrCanceled
			}
			return humanErr(i18n.Tf("贮藏列表刚变过，%s 已经不是那一条了；看一眼再试", s.Ref))
		}
		if strings.TrimSpace(string(out)) != s.Hash {
			return humanErr(i18n.Tf("贮藏列表刚变过，%s 已经不是那一条了；看一眼再试", s.Ref))
		}
		return nil
	}
}

// StashFileRows 是右键贮藏里的文件 cr 时“应用”管哪些文件（见 actOn）：它在两行以上的选中里，就是选中的、同一条贮藏里的文件；不然只有它。
func (gm GitMod) StashFileRows(cr ChangeRow) []git.Change {
	return actOn(cr.Change, gm.a.Ws.Git.Chosen.Has(cr.Key()), func() []git.Change {
		var out []git.Change
		for _, o := range gm.GitRows() {
			if o.Kind == RowStashFile && o.Repo == cr.Repo && o.Stash.Hash == cr.Stash.Hash && gm.a.Ws.Git.Chosen.Has(o.Key()) {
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
			var then func(string)
			if i == len(order)-1 {
				then = func(string) { gm.a.Ws.Toast = i18n.Tn("已应用 %d 个文件", n) }
			}
			gm.opsQueue().RunOpThen(r, i18n.T("应用贮藏里的文件"), then, onPaths(groups[c], "restore", "--source="+c, "--worktree")...)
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
	gm.a.Ws.Git.wt, gm.a.Ws.Git.stash, gm.a.Ws.Git.stashDoc = "", s.Hash, gm.ed().CurrentDoc()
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

// StashLoading 是这条贮藏展开着、文件还在读。
func (p *RepoPanel) StashLoading(hash string) bool {
	_, ok := p.StashFiles[hash]
	return p.StashOpen[hash] && !ok
}

// syncStashOpen 在重读了贮藏列表之后：不在了的贮藏（弹出、丢弃）收起，读过的文件也扔掉。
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

// WebOf 是这个仓库的网页：从远程地址认出来的风格，设置 → Git 的"网页风格"表里给这台主机指定了就按那个。
func (gm GitMod) WebOf(r *Repo) git.Web {
	w := r.Extra.Web
	return w.With(git.WebKind(gm.a.W.Shared.Settings.WebKindFor(w.Host)))
}

// WebLines 是编辑器右键"在 … 打开这几行"的网页：选区（没选就是光标那行）在网页上的那几行，钉在 WebRef。
// 文件没保存、工作区里有改动、没跟踪时行号对不上网页，ok 为 false（菜单项灰）；没有网页时 u 也是空的。
func (gm GitMod) WebLines(d *docs.Doc) (u string, ok bool) {
	r := gm.a.RepoFor(d.Root)
	if r == nil || !d.IsFile() || d.Rel == "" || !r.Extra.Web.OK() {
		return "", false
	}
	sel := d.Selection()
	from, to := min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)
	l0, l1 := d.Buf.Pos(from).Line, d.Buf.Pos(to).Line
	if l1 > l0 && d.Buf.Pos(to).Col == 0 {
		l1-- // 选到下一行行首的不算那一行
	}
	u = gm.WebOf(r).Lines(r.WebRef(), d.Rel, l0+1, l1+1)
	_, dirty := r.Status.ChangeAt(d.Rel)
	return u, !d.Modified() && !dirty
}
