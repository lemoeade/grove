package app

import (
	"context"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是分支和标签的 Git 日常操作：分支改名 / 删除 / 删远程分支 / 发布，标签新建 / 推送 / 删除，
// 远程添加 / 改名 / 删除。都排进仓库的队列；删东西的先问，问话里带数出来的提交数。

// RefDlgKind 是 RefDialog 在做哪一样。
type RefDlgKind int

const (
	DlgRenameBranch RefDlgKind = iota // 名字框，默认填当前分支名
	DlgNewTag                         // 名字 + 信息（空 = 轻量标签），打在 From 上
	DlgDeleteTag                      // 只有一句问话和"同时删除远程上的"勾选
	DlgRenameRemote                   // 名字框，默认填旧名
	DlgAddRemote                      // 名字 + 地址
	DlgNewBranch                      // 新建分支：名字框，从 From（空 = 当前 HEAD）新建并切过去
)

// RefDlg 是开着的分支 / 标签 / 远程对话框，没开为 nil。
func (om OpsMod) RefDlg() *RefDialog { return Top[*RefDialog](om.a) }

// RefDialog 是新建分支、分支改名、新建 / 删除标签、远程改名 / 添加共用的窗口内对话框，和里面填的东西。
type RefDialog struct {
	Kind RefDlgKind
	Repo *Repo
	Old  string // 改名前的名字；删标签时是标签名
	From string // 新建分支 / 新建标签的起点（短哈希；空 = HEAD）
	Name string
	Text string // 标签信息 / 远程地址
	Also bool   // 删标签时同时删远程上的

	Prefilled bool // 添加远程时名字已经填了 origin（光标放地址框）
}

// TagRemote 是推送 / 删除标签用的远程：有 origin 用 origin，没有就用第一个；一个远程都没有为空。
func TagRemote(r *Repo) string {
	rs := r.Extra.Remotes
	if HasRemote(r, "origin") {
		return "origin"
	}
	if len(rs) > 0 {
		return rs[0].Name
	}
	return ""
}

// splitRemote 把 "origin/feature" 拆成远程名和分支名（远程名按已有的远程认，名字里带 / 的也对）。
func splitRemote(r *Repo, name string) (remote, branch string) {
	for _, x := range r.Extra.Remotes {
		if strings.HasPrefix(name, x.Name+"/") && len(x.Name) > len(remote) {
			remote = x.Name
		}
	}
	if remote == "" {
		remote, branch, _ = strings.Cut(name, "/")
		return remote, branch
	}
	return remote, name[len(remote)+1:]
}

// HasBranch 是本地有这个名字的分支。
func HasBranch(r *Repo, name string) bool {
	return slices.ContainsFunc(r.Branches, func(b git.Branch) bool { return !b.Remote && b.Name == name })
}

// BranchNameErr 是新建、改名分支的名字框下面的红字：RefNameErr 那些，加上和已有的分支一个是另一个的上级
// （有 feature 就不能有 feature/x，git 存成同名的文件和目录）。old 是改名前的，新建时是空的。
func BranchNameErr(r *Repo, name, old string) string {
	if msg := RefNameErr(name, old, HasBranch(r, name)); msg != "" || name == "" {
		return msg
	}
	for _, b := range r.Branches {
		if !b.Remote && b.Name != old && (strings.HasPrefix(name, b.Name+"/") || strings.HasPrefix(b.Name, name+"/")) {
			return i18n.Tf("和已有的分支 %s 冲突", b.Name)
		}
	}
	return ""
}

// RefNameErr 是分支、标签、远程的名字框下面的红字：已经有了、或 git 一定不收的名字（照 git check-ref-format 的规则）；
// 空、和原来一样不算错（按钮灰着就行）。
func RefNameErr(name, old string, exists bool) string {
	switch {
	case name == "" || name == old:
		return ""
	case exists:
		return i18n.T("已经有这个名字了")
	case name == "HEAD": // check-ref-format 放行，git branch、git tag 不收
		return i18n.T("不能叫 HEAD")
	case strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) }):
		return i18n.T("名字里不能有空格、控制字符和 ~^:?*[\\")
	case strings.HasPrefix(name, "-"):
		return i18n.T("名字不能以 - 开头")
	case strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, "."):
		return i18n.T("名字不能以 / 开头，不能以 / 或 . 结尾")
	}
	for _, seq := range []string{"..", "//", "@{"} {
		if strings.Contains(name, seq) {
			return i18n.Tf("名字里不能有 %s", seq)
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return i18n.T("用 / 隔开的每一段不能以 . 开头、以 .lock 结尾")
		}
	}
	return ""
}

// OpenNewBranch 开"新建分支"对话框：建在 r 里（nil = Git 命令管的那个，GitRepo），从 from 起（空 = 那个仓库的 HEAD）。
// 菜单栏、各仓库的分支 / Git 菜单、历史里"从这里新建分支"都走这里，哪个仓库的菜单就建在哪个仓库。
func (om OpsMod) OpenNewBranch(r *Repo, from string) {
	if r == nil {
		r = om.a.Ws.GitRepo()
	}
	if r == nil {
		return
	}
	om.a.Win().ShowDialog(&RefDialog{Kind: DlgNewBranch, Repo: r, From: from})
}

// OpenRenameBranch 打开"重命名当前分支…"，名字框里是当前名。
func (om OpsMod) OpenRenameBranch(r *Repo) {
	if om.Blocked(RenameBranchWhy(r)) {
		return
	}
	b, _ := CurrentBranch(r)
	om.a.Win().ShowDialog(&RefDialog{Kind: DlgRenameBranch, Repo: r, Old: b.Name, Name: b.Name})
}

// RenameBranch 把分支 old 改名为 name（git branch -m）。有上游时上游跟着取消：远程上的分支名没变，
// 留着的话 git push 会因为名字对不上而拒绝；取消后推送按钮走"推送并设置上游"，在远程上新建 name。
func (om OpsMod) RenameBranch(r *Repo, old, name string) {
	name = strings.TrimSpace(name)
	if name == "" || name == old {
		return
	}
	var up string
	if i := slices.IndexFunc(r.Branches, func(b git.Branch) bool { return !b.Remote && b.Name == old }); i >= 0 {
		up = r.Branches[i].Upstream
	}
	om.RunOpThen(r, i18n.Tf("把分支 %s 改名为 %s", old, name), func(string) {
		if up == "" {
			return
		}
		rm, _ := splitRemote(r, up)
		om.RunOpThen(r, i18n.Tf("取消 %s 的上游", name), func(string) {
			om.a.Say(i18n.Tf("远程分支名没变，推送时会新建 %s", rm+"/"+name))
		}, "branch", "--unset-upstream", "--end-of-options", name)
	}, "branch", "-m", "--end-of-options", old, name)
}

// DeleteBranch 删本地分支：先在后台数它上面不在 HEAD 里的提交、其中没推送过的，问过再 git branch -d；
// git 说没合并时再问一次强制删除（worktrees.go 的 deleteBranch）。
func (om OpsMod) DeleteBranch(r *Repo, b git.Branch) {
	if b.Remote || om.Blocked(DeleteBranchWhy(r, b)) {
		return
	}
	root := r.Root
	revs := "HEAD..refs/heads/" + b.Name
	core.Go(repoScope(om.a, r), func(ctx context.Context) (revCounts, error) {
		n, err := git.Count(ctx, root, revs)
		local := 0
		if err == nil {
			local, err = git.CountUnpushed(ctx, root, revs)
		}
		return revCounts{n: n, local: local}, err
	}, func(c revCounts, err error) {
		n, local := c.n, c.local
		if r.Gone() {
			return
		}
		if err != nil {
			om.a.Fail(i18n.T("数提交失败"), err)
			return
		}
		var msg string
		switch {
		case n == 0:
			msg = i18n.Tf("%s 上的提交都已经在当前分支里了。", b.Name)
		case local == 0:
			msg = i18n.Tn("%s 上有 %d 个提交不在当前分支里，都已经推送过。", b.Name, n)
		default:
			msg = i18n.Tn("%s 上有 %d 个提交不在当前分支里，其中 %d 个没推送过，删掉后只能从 reflog 找回。", b.Name, n, local)
		}
		if b.Upstream != "" {
			msg = i18n.Sentences(msg, i18n.Tf("远程上的 %s 不会删。", b.Upstream))
		}
		om.a.AskDanger(om.a.inRepo(r, i18n.Tf("删除分支 %s？", b.Name)), msg, i18n.T("删除分支"), func() { om.a.Wt().deleteBranch(r, b.Name, false) })
	})
}

// DeleteRemoteBranch 删远程分支（git push 远程 --delete 分支）：先数它上面不在 HEAD 里的提交，问过再删。带着 lease：
// 远程上的已经不是数的那个提交（上次抓取之后别人又推了）就不删。
func (om OpsMod) DeleteRemoteBranch(r *Repo, b git.Branch) {
	if !b.Remote {
		return
	}
	remote, branch := splitRemote(r, b.Name)
	root := r.Root
	core.Go(repoScope(om.a, r), func(ctx context.Context) (int, error) {
		return git.Count(ctx, root, "HEAD.."+b.Hash)
	}, func(n int, err error) {
		if r.Gone() {
			return
		}
		if err != nil {
			om.a.Fail(i18n.T("数提交失败"), err)
			return
		}
		msg := i18n.Tf("会在 %s 上删掉分支 %s，别人抓取后也就没了。", remote, branch)
		if n > 0 {
			msg = i18n.Sentences(msg, i18n.Tn("上面有 %d 个提交不在当前分支里。", n))
		}
		if i := slices.IndexFunc(r.Branches, func(x git.Branch) bool { return !x.Remote && x.Upstream == b.Name }); i >= 0 {
			msg = i18n.Sentences(msg, i18n.Tf("本地分支 %s 留着，只是没了上游。", r.Branches[i].Name))
		}
		om.a.AskDanger(om.a.inRepo(r, i18n.Tf("删除远程分支 %s？", b.Name)), msg, i18n.T("删除远程分支"), func() {
			om.RunOp(r, i18n.Tf("删除远程分支 %s", b.Name), "push", "--delete",
				"--force-with-lease=refs/heads/"+branch+":"+b.Hash, "--end-of-options", remote, "refs/heads/"+branch)
		})
	})
}

// HasRemote 是仓库有叫 name 的远程（"发布到 origin"只在有 origin 时出现，添加远程时查重名）。
func HasRemote(r *Repo, name string) bool {
	return slices.ContainsFunc(r.Extra.Remotes, func(x git.Remote) bool { return x.Name == name })
}

// OpenNewTag 打开"新建标签…"；from 空打在 HEAD，否则是那个提交的短哈希。
func (om OpsMod) OpenNewTag(r *Repo, from string) {
	om.a.Win().ShowDialog(&RefDialog{Kind: DlgNewTag, Repo: r, From: from})
}

// NewTag 打标签：有信息是附注标签（tag -a -m），没有是轻量的。
func (om OpsMod) NewTag(r *Repo, name, msg, from string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	var args []string
	if msg = strings.TrimSpace(msg); msg != "" {
		args = []string{"tag", "-a", "-m", msg, "--end-of-options", name}
	} else {
		args = []string{"tag", "--end-of-options", name}
	}
	if from != "" {
		args = append(args, from)
	}
	om.RunOp(r, i18n.Tf("新建标签 %s", name), args...)
}

// PushTag 把一个标签推到 TagRemote；name 空推全部（--tags）。
func (om OpsMod) PushTag(r *Repo, name string) {
	if om.Blocked(PushTagWhy(r)) {
		return
	}
	remote := TagRemote(r)
	if name == "" {
		om.RunOp(r, i18n.Tf("推送全部标签到 %s", remote), "push", "--tags", "--end-of-options", remote)
		return
	}
	om.RunOp(r, i18n.Tf("推送标签 %s", name), "push", "--end-of-options", remote, "refs/tags/"+name)
}

// OpenDeleteTag 打开删标签的问话（带"同时删除远程上的"勾选，所以不是 Ask）。
func (om OpsMod) OpenDeleteTag(r *Repo, t git.Tag) {
	om.a.Win().ShowDialog(&RefDialog{Kind: DlgDeleteTag, Repo: r, Old: t.Name})
}

// DeleteTag 删本地标签（tag -d）；remote 为真时成功后再排一条 push 远程 --delete。
func (om OpsMod) DeleteTag(r *Repo, name string, remote bool) {
	rm := TagRemote(r)
	om.RunOpThen(r, i18n.Tf("删除标签 %s", name), func(string) {
		if remote && rm != "" {
			om.RunOp(r, i18n.Tf("删除 %s 上的标签 %s", rm, name), "push", "--delete", "--end-of-options", rm, "refs/tags/"+name)
		}
	}, "tag", "-d", "--end-of-options", name)
}

// OpenRenameRemote 打开远程"重命名…"。
func (om OpsMod) OpenRenameRemote(r *Repo, name string) {
	om.a.Win().ShowDialog(&RefDialog{Kind: DlgRenameRemote, Repo: r, Old: name, Name: name})
}

// RenameRemote 远程改名（git remote rename）：远程分支的本地引用和上游设置 git 一起改。
func (om OpsMod) RenameRemote(r *Repo, old, name string) {
	name = strings.TrimSpace(name)
	if name == "" || name == old {
		return
	}
	om.RunOp(r, i18n.Tf("把远程 %s 改名为 %s", old, name), "remote", "rename", "--end-of-options", old, name)
}

// RemoteRefs 是远程 name 的远程分支在本地的引用有几个（删远程时一起没）。
func RemoteRefs(r *Repo, name string) int {
	n := 0
	for _, b := range r.Branches {
		if b.Remote {
			if rm, _ := splitRemote(r, b.Name); rm == name {
				n++
			}
		}
	}
	return n
}

// DeleteRemote 删远程（git remote remove）：先问，说一起删的远程分支引用有几个、当前分支的上游会不会没。
func (om OpsMod) DeleteRemote(r *Repo, name string) {
	msg := i18n.Tn("远程仓库本身不受影响；本地的 %d 个远程分支引用（%s/…）会一起删。", RemoteRefs(r, name), name)
	if up := Upstream(r); up != "" {
		if rm, _ := splitRemote(r, up); rm == name {
			msg = i18n.Sentences(msg, i18n.Tf("当前分支的上游 %s 也会没有。", up))
		}
	}
	om.a.AskDanger(om.a.inRepo(r, i18n.Tf("删除远程 %s？", name)), msg, i18n.T("删除远程"), func() {
		om.RunOp(r, i18n.Tf("删除远程 %s", name), "remote", "remove", "--end-of-options", name)
	})
}

// OpenAddRemote 打开"添加远程…"：还没有 origin 时名字默认填 origin。
func (om OpsMod) OpenAddRemote(r *Repo) {
	d := &RefDialog{Kind: DlgAddRemote, Repo: r}
	if !HasRemote(r, "origin") {
		d.Name, d.Prefilled = "origin", true
	}
	om.a.Win().ShowDialog(d)
}

// AddRemote 添加远程（git remote add），成功后接着抓取它（fetch --prune 名字）。
func (om OpsMod) AddRemote(r *Repo, name, url string) {
	name, url = strings.TrimSpace(name), strings.TrimSpace(url)
	if name == "" || url == "" {
		return
	}
	om.RunOpThen(r, i18n.Tf("添加远程 %s", name), func(string) { om.FetchRemote(r, name) }, "remote", "add", "--", name, url)
}
