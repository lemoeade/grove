package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是贮藏的两个框：贮藏之前（说明、新文件带不带上），弹出之前有好几条时挑一条。

// stashDialog 是"贮藏改动…"、"贮藏选中的 N 个文件…"的框：标题是几个文件（跟着勾选变），说明可以不填，⏎ 直接贮藏。
func stashDialog(wsp *app.Workspace, actGit app.GitMod, actWin app.WinMod, actApp repoForActs, d *app.StashDialog) {
	cancel := func() { actWin.Dismiss(d) }
	gone := func() bool {
		for _, r := range d.Repos() {
			if actApp.RepoFor(r.Root) != r {
				return true
			}
		}
		return false
	}
	if closeWhen(gone, cancel) {
		return
	}
	none := func() bool { n, _ := d.Count(); return n == 0 }
	submit := func() {
		if !none() {
			cancel()
			actGit.RunStash(d)
		}
	}
	repos := d.Repos()
	title := func() string {
		name := i18n.T("贮藏改动")
		if n, _ := d.Count(); n > 0 {
			name = i18n.Tn("贮藏 %d 个文件", n)
		}
		if len(repos) == 1 {
			name = wsp.InRepo(repos[0], name)
		}
		return name
	}
	o := dialogOpts{Title: i18n.T("贮藏改动"), LiveTitle: title, Enter: submit}
	if len(repos) > 1 {
		names := make([]string, len(repos))
		for i, r := range repos {
			names[i] = r.Name
		}
		o.Note = i18n.Tf("%s 各贮藏一份", i18n.List(names))
	}
	in := d.Inputs()
	dialogFrame(o, cancel, func() {
		dlgField(i18n.T("说明"), "", func() {
			textField(bound(func() *string { return in.Message }, nil)).Placeholder(i18n.T("可不填")).Label(i18n.T("说明")).AutoFocus()
		})
		if !d.Chosen() { // 选中的文件是自己选的，不再问
			remake(func() int { _, fresh := d.Count(); return fresh }, func(fresh int) {
				if fresh > 0 {
					checkBox(bound(func() *bool { return in.New }, nil), i18n.Tn("连 %d 个新文件一起", fresh)).Style(s.FontSize(noteFont)).
						Tooltip(i18n.T("不勾的话新文件留在原处（git stash 平时不管没跟踪的文件）"))
				}
			})
		}
		dlgCommand(read(d.Command))
	}, func() {
		dlgCancel(cancel)
		dlgButton(i18n.T("贮藏"), btnPrimary, none, false, submit)
	})
}

// stashPickMax 是挑贮藏的列表最多露出几行，再多在里面滚。
const stashPickMax = 8

// stashPickDialog 是"弹出贮藏"有好几条时的框：列出每一条，最新的先选着，⏎ 或双击弹出它。
func stashPickDialog(wsp *app.Workspace, set *workspace.Settings, actGit app.GitMod, actWin app.WinMod, actApp repoForActs, d *app.StashPick) {
	r := d.Repo
	cancel := func() { actWin.Dismiss(d) }
	if closeWhen(func() bool { return actApp.RepoFor(r.Root) != r || len(r.Extra.Stashes) == 0 }, cancel) {
		return
	}
	stashes := readList(func() []git.Stash { return r.Extra.Stashes })
	sel := bound(func() *string { return d.Inputs() }, nil)
	picked := func() (git.Stash, bool) { // 框开着时挑中的那条可能已经没了
		hash := sel.Get()
		for _, st := range stashes.Get() {
			if st.Hash == hash {
				return st, true
			}
		}
		return git.Stash{}, false
	}
	submit := func() {
		if _, ok := picked(); ok {
			cancel()
			actGit.PopPicked(d)
		}
	}
	o := dialogOpts{Title: wsp.InRepo(r, i18n.T("弹出哪条贮藏？")), Note: i18n.T("改动放回工作区，放回后这条贮藏就删掉。"), Enter: submit}
	dialogFrame(o, cancel, func() {
		lk := newListLook(set)
		lk.inset = true
		list := wui.List(stashes, func(st git.Stash) string { return st.Hash }, func(st git.Stash, row wui.ListRow) {
			lk.row(row, func() { stashPickRow(r, st, lk.on(row)) })
		}).Select(sel).OnActivate(func(git.Stash) { submit() }).RowHeight(paletteRowH).RowLabel(func(st git.Stash) string {
			name, _ := app.StashName(r, st)
			return name
		})
		list.Label(i18n.T("贮藏")).AutoFocus()
		lookList(lk, list, true).Style(s.Margin(0, -8), s.Height(func() float32 { return float32(min(len(stashes.Get()), stashPickMax) * paletteRowH) }), s.NoShrink(true))
		dlgCommand(read(func() string {
			st, ok := picked()
			return "git stash pop " + orBlank(st.Ref, ok)
		}))
	}, func() {
		dlgCancel(cancel)
		dlgButton(i18n.T("弹出"), btnPrimary, func() bool { _, ok := picked(); return !ok }, false, submit)
	})
}

// stashPickRow 是框里的一条：说明（没写的是灰的文件名）、多久以前。
func stashPickRow(r *app.Repo, st git.Stash, on func() bool) {
	wui.Row().Style(s.Height(paletteRowH), s.Padding(0, 8), s.Gap(8), s.Align(s.Center)).Tooltip(stashTip(st)).Children(func() {
		stashLabel(r, st, on)
		wui.Text(read(func() string { return agoNow(st.Date) })).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
	})
}

// stashLabel 是一条贮藏的名字（app.StashName），撑满剩下的宽：自己写的说明是正文，没写的是灰的文件名。
func stashLabel(r *app.Repo, st git.Stash, on func() bool) {
	type label struct {
		name string
		own  bool
	}
	l := read(func() label { name, own := app.StashName(r, st); return label{name, own} })
	wui.Text(func() string { return l.Get().name }).Style(s.FontSize(bodyFont), oneLine(), s.Grow(1), s.Dynamic(func() s.Attr {
		if l.Get().own {
			return onAccentText(on, theme().Text)
		}
		return mutedText(on)
	}))
}

// stashTip 是一条贮藏的提示：序号和 git 起的名字，在哪天。
func stashTip(st git.Stash) string {
	return strings.Join([]string{st.Ref + "  " + st.Message, st.Date.Local().Format("2006-01-02 15:04")}, "\n")
}
