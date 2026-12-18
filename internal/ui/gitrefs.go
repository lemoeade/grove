package ui

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// refDialog 是新建分支、分支改名、新建 / 删除标签、远程改名 / 添加共用的对话框（app.OpsMod.RefDlg，走 dialogFrame）：
// 标题、一句说明、一两个输入框（删标签是"同时删除远程上的"勾选和红按钮）、底下是会跑的命令。
func refDialog(wsp *app.Workspace, actOps app.OpsMod, actWin app.WinMod, actApp repoForActs, d *app.RefDialog) {
	gone := func(r *app.Repo) bool { return r == nil || actApp.RepoFor(r.Root) != r }
	repo := func() *app.Repo {
		if d.Kind == app.DlgNewBranch && gone(d.Repo) { // 新建分支开着时它的仓库关了：换成当前仓库
			return wsp.Current()
		}
		return d.Repo
	}
	cancel := func() { actWin.Dismiss(d) }
	if closeWhen(func() bool { return gone(repo()) }, cancel) {
		return
	}
	// plan 每次现算：打的字、仓库的分支和标签都会变
	plan := func() refPlan {
		if r := repo(); !gone(r) {
			return refPlanOf(actOps, r, d)
		}
		return refPlan{}
	}
	submit := func() {
		if p := plan(); p.ok {
			cancel()
			p.run()
		}
	}
	now := plan() // 标题和按钮上的字开着时不变
	o := dialogOpts{Title: now.title, LiveNote: func() string { return plan().note }, Hint: now.button}
	if len(wsp.Repos) > 1 && d.Kind != app.DlgAddRemote && d.Kind != app.DlgNewBranch { // 添加远程、新建分支的说明里有仓库名
		o.Repo = d.Repo.Name
	}
	kind, del := btnPrimary, d.Kind == app.DlgDeleteTag
	if del { // 没有输入框：⏎ 直接删，按钮是红的
		o.Kind, o.Enter, kind = dlgDanger, submit, btnDanger
	}
	dialogFrame(o, cancel, func() {
		refFields(d, repo, func() string { return plan().err }, submit)
		when(func() bool { return plan().ok }, func() { dlgCommand(read(func() string { return plan().cmd })) })
	}, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, cancel)
		dlgButton(now.button, kind, func() bool { return !plan().ok }, del, submit)
	})
}

// refPlan 是对话框按现在填的会做什么：err 是名字框下面的红字，ok 时按钮能点、底下写着 cmd，点了跑 run。
type refPlan struct {
	title, note, button, err, cmd string
	ok                            bool
	run                           func()
}

func refPlanOf(actOps app.OpsMod, r *app.Repo, d *app.RefDialog) refPlan {
	name, text, from := strings.TrimSpace(d.Name), strings.TrimSpace(d.Text), d.From
	var p refPlan
	var cmd []string
	switch d.Kind {
	case app.DlgNewBranch:
		p.title, p.button = i18n.T("新建分支"), i18n.T("新建")
		at := r.Status.Branch
		if from != "" {
			at = i18n.Tf("提交 %s", from)
		}
		p.note = i18n.Tf("在 %s 里从 %s 新建并切换过去", r.Name, at)
		p.ok = name != ""
		cmd = []string{"git switch -c", name, from}
		p.run = func() { actOps.CreateBranch(r, name, from) }
	case app.DlgRenameBranch:
		p.title, p.button = i18n.Tf("重命名分支 %s", d.Old), i18n.T("改名")
		p.note = i18n.T("只改本地分支名；有上游的话上游会取消，推送时在 origin 上新建。")
		p.err = refNameErr(name, d.Old, slices.ContainsFunc(r.Branches, func(b git.Branch) bool { return !b.Remote && b.Name == name }))
		p.ok = name != "" && name != d.Old && p.err == ""
		cmd = []string{"git branch -m", d.Old, name}
		p.run = func() { actOps.RenameBranch(r, d.Old, name) }
	case app.DlgNewTag:
		p.title, p.button = i18n.T("新建标签"), i18n.T("新建")
		p.note = i18n.Tf("打在 %s 上；写了信息是附注标签，不写是轻量标签。", tagFrom(r, from))
		p.err = refNameErr(name, "", slices.ContainsFunc(r.Tags, func(x git.Tag) bool { return x.Name == name }))
		p.ok = name != "" && p.err == ""
		cmd = []string{"git tag", name, from}
		if text != "" {
			cmd = []string{"git tag -a", name, "-m …", from}
		}
		p.run = func() { actOps.NewTag(r, name, d.Text, from) }
	case app.DlgDeleteTag:
		p.title, p.button = i18n.Tf("删除标签 %s？", d.Old), i18n.T("删除标签")
		rm := app.TagRemote(r)
		p.note = i18n.T("只删本地的（git tag -d）；推送过的话远程上还在，要一起删就勾上下面那项。")
		if rm == "" { // 没有远程就没有那个勾选框
			p.note = i18n.T("只删本地的（git tag -d）。")
		}
		p.ok = true
		cmd = []string{"git tag -d", d.Old}
		if d.Also && rm != "" {
			cmd = append(cmd, "&& git push", rm, "--delete", "refs/tags/"+d.Old)
		}
		p.run = func() { actOps.DeleteTag(r, d.Old, d.Also) }
	case app.DlgRenameRemote:
		p.title, p.button = i18n.Tf("远程 %s 改名", d.Old), i18n.T("改名")
		p.note = i18n.Tf("远程分支的本地引用（%d 个）和用到它的上游设置 git 会一起改。", app.RemoteRefs(r, d.Old))
		p.err = refNameErr(name, d.Old, app.HasRemote(r, name))
		p.ok = name != "" && name != d.Old && p.err == ""
		cmd = []string{"git remote rename", d.Old, name}
		p.run = func() { actOps.RenameRemote(r, d.Old, name) }
	case app.DlgAddRemote:
		p.title, p.button = i18n.T("添加远程"), i18n.T("添加")
		p.note = i18n.Tf("给 %s 加一个远程，加好后接着抓取它。", r.Name)
		p.err = refNameErr(name, "", app.HasRemote(r, name))
		p.ok = name != "" && p.err == "" && text != ""
		cmd = []string{"git remote add", name, app.RedactURL(text)}
		p.run = func() { actOps.AddRemote(r, name, text) }
	}
	p.cmd = strings.TrimSuffix(strings.Join(cmd, " "), " ") // 没有 from 时末尾多一个空格
	return p
}

// refFields 是对话框里要填的：一两个输入框，删标签是一个勾。
func refFields(d *app.RefDialog, repo func() *app.Repo, nameErr func() string, submit func()) {
	in := d.Inputs()
	input := func(p *string) *wui.TextInputElement {
		return dlgInput(wui.TextInput(bound(func() *string { return p }, nil)).OnSubmit(submit))
	}
	// name 是填分支、标签、远程名字的框：只用 ASCII，开着中文输入法时也从英文模式起（离开框还原）
	name := func(p *string) *wui.TextInputElement { return input(p).Keyboard(wui.KeyboardASCII) }
	err := read(nameErr)
	switch d.Kind {
	case app.DlgNewBranch:
		dlgField(i18n.T("分支名"), "", func() { name(in.Name).Placeholder(i18n.T("分支名")).Label(i18n.T("分支名")).AutoFocus() })
	case app.DlgDeleteTag:
		if rm := app.TagRemote(repo()); rm != "" {
			wui.Checkbox(bound(func() *bool { return in.Also }, nil), i18n.Tf("同时删除 %s 上的", rm)).Style(s.FontSize(noteFont)).
				Tooltip(i18n.Tf("本地删掉后再跑 git push %s --delete", rm))
		}
	case app.DlgNewTag:
		dlgField(i18n.T("标签名"), err, func() { name(in.Name).Placeholder(i18n.T("如 v1.2.0")).Label(i18n.T("标签名")).AutoFocus() })
		dlgField(i18n.T("信息"), "", func() { input(in.Text).Placeholder(i18n.T("可不填")).Label(i18n.T("标签信息")) })
	case app.DlgAddRemote: // 名字默认填了 origin 时光标直接在地址框
		dlgField(i18n.T("名字"), err, func() {
			el := name(in.Name).Placeholder("origin").Label(i18n.T("远程名"))
			if !d.Prefilled {
				el.AutoFocus()
			}
		})
		dlgField(i18n.T("地址"), "", func() {
			el := input(in.Text).Keyboard(wui.KeyboardURL).Placeholder("git@github.com:me/repo.git").Label(i18n.T("远程地址"))
			if d.Prefilled {
				el.AutoFocus()
			}
		})
	default:
		dlgField(i18n.T("新的名字"), err, func() { name(in.Name).Label(i18n.T("新的名字")).AutoFocus() })
	}
}

// refNameErr 是名字框下面的红字：已经有了、或 git 一定不收的名字（照 git check-ref-format 的规则）；
// 空、和原来一样不算错（按钮灰着就行）。
func refNameErr(name, old string, exists bool) string {
	switch {
	case name == "" || name == old:
		return ""
	case exists:
		return i18n.T("已经有这个名字了")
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

// tagFrom 是"打在 … 上"的那个："main 的 HEAD"或"提交 abc1234"。
func tagFrom(r *app.Repo, from string) string {
	if from != "" {
		return i18n.Tf("提交 %s", from)
	}
	if b, ok := app.CurrentBranch(r); ok {
		return i18n.Tf("%s 的 HEAD", b.Name)
	}
	return "HEAD"
}
