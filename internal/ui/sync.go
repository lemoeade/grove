package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是拉取、推送按钮：标题栏的、Git 栏段头的、Git 栏顶上“全部拉取”的都是它。没东西可拉、可推时按钮不在
// （菜单和命令面板里一直有）；在的时候后面写着几个提交，别处就不再写领先、落后。

// syncState 是一个仓库的拉取 / 推送按钮该怎么画：在不在、悬停提示（带 git 命令和领先 / 落后的数）、灰不灰。
type syncState struct {
	pullTip, pushTip string
	pullOff, pushOff bool // 灰着、点了没反应
	pulling, pushing bool // 这个仓库的拉取 / 推送在跑或在排队：按钮在，灰着
	pullRun, pushRun bool // 在跑：图标换成转圈
	noUpstream       bool
	publish          bool // 远端还没有这个分支，但推得出去；没有上游的，推送会顺便设上游
	rewrote          bool // 推送过的提交改写过了：两个按钮换成一个"强制推送…"
	forceTip         string
	forceOff         bool
	ahead, behind    int
}

func syncOf(set *workspace.Settings, r *app.Repo) syncState {
	s := syncState{
		pullTip:    i18n.Tf("拉取（git %s）", strings.Join(app.PullArgs(set.PullMode), " ")),
		pushTip:    i18n.T("推送（git push）"),
		noUpstream: app.Upstream(r) == "",
		ahead:      r.Status.Ahead,
		behind:     r.Status.Behind,
		pulling:    app.Pulling(r),
		pushing:    app.Pushing(r),
		pullRun:    app.Pulling(r) && !app.PullWaits(r),
		pushRun:    app.Pushing(r) && !app.PushWaits(r),
	}
	_, branch := app.CurrentBranch(r)
	switch committed := branch && r.Extra.Head != ""; {
	case s.noUpstream:
		s.pushTip = i18n.T("推送并设置上游（git push -u origin）")
		s.publish = committed && app.HasRemote(r, "origin")
	case app.UpstreamMissing(r):
		s.pushTip = i18n.T("推送（git push），远端还没有这个分支")
		s.publish = committed
	}
	if s.behind > 0 {
		s.pullTip += i18n.Tf("，落后 %s", strconv.Itoa(s.behind))
	}
	if s.ahead > 0 {
		s.pushTip += i18n.Tf("，领先 %s", strconv.Itoa(s.ahead))
	}
	// 不能做的原因都从 app 的 PullWhy / PushWhy 来（和菜单、命令面板同一处）
	if why := app.PullWhy(r); why != "" {
		s.pullTip, s.pullOff = withWhy(i18n.T("拉取"), why), true
	}
	if why := app.PushWhy(r); why != "" {
		s.pushTip, s.pushOff = withWhy(i18n.T("推送"), why), true
	}
	if s.rewrote = app.Rewrote(r); s.rewrote {
		s.forceTip = i18n.Tf("推送过的提交改写过了：远端的 %d 个换成本地的 %d 个（git push --force-with-lease）", s.behind, s.ahead)
		if why := app.PushForceWhy(r); why != "" {
			s.forceTip, s.forceOff = withWhy(i18n.T("强制推送"), why), true
		}
	}
	switch {
	case s.pullRun:
		s.pullTip = i18n.Tf("正在%s…", i18n.T("拉取"))
	case s.pulling:
		s.pullTip = i18n.Tf("%s在排队", i18n.T("拉取"))
	}
	switch {
	case s.pushRun:
		s.pushTip = i18n.Tf("正在%s…", i18n.T("推送"))
	case s.pushing:
		s.pushTip = i18n.Tf("%s在排队", i18n.T("推送"))
	}
	return s
}

// canPull / canPush 是按钮在不在：有落后 / 领先的提交、没推过的分支，或者正在拉 / 推。
// 推送过的提交改写过了的只有一个 canForce：拉取会把改写之前的合回来，推送远端不收，亮着一个点不成的、灰着一个都没用。
func (st syncState) canPull() bool  { return st.behind > 0 && !st.rewrote || st.pulling }
func (st syncState) canPush() bool  { return (st.ahead > 0 || st.publish) && !st.rewrote || st.pushing }
func (st syncState) canForce() bool { return st.rewrote && !st.pulling && !st.pushing }

// syncPair 画仓库 r 的拉取、推送两个按钮（推送过的提交改写过了的是一个"强制推送…"，点了先问），h 高。named 时名字带仓库名（Git 栏每个仓库一对，读屏和测试按它找），
// 不然名字就是提示。before 是点了以后、跑之前要做的（Git 栏里先切到这个仓库），可以是 nil。
func syncPair(set *workspace.Settings, ops app.OpsMod, r *app.Repo, h float32, named bool, before func()) {
	sync := read(func() syncState { return syncOf(set, r) })
	label := func(name string, tip func() string) func() string {
		if named {
			return func() string { return name }
		}
		return tip
	}
	run := func(fn func(r *app.Repo)) func() {
		return func() {
			if before != nil {
				before()
			}
			fn(r)
		}
	}
	wui.Show(func() bool { return sync.Get().canPull() }, func() {
		tip := func() string { return sync.Get().pullTip }
		syncButton(iconPull, h, label(i18n.Tf("拉取 %s", r.Name), tip), tip, func() int { return sync.Get().behind },
			func() bool { return sync.Get().pullOff }, func() bool { return sync.Get().pullRun }, run(ops.Pull))
	})
	wui.Show(func() bool { return sync.Get().canPush() }, func() {
		tip := func() string { return sync.Get().pushTip }
		push := syncButton(iconPush, h, label(i18n.Tf("推送 %s", r.Name), tip), tip, func() int { return sync.Get().ahead },
			func() bool { return sync.Get().pushOff }, func() bool { return sync.Get().pushRun }, run(ops.Push))
		ctxMenu(push, func(m menu) { pushMenu(ops, m, r) })
	})
	wui.Show(func() bool { return sync.Get().canForce() }, func() {
		tip := func() string { return sync.Get().forceTip }
		forceButton(h, label(i18n.Tf("强制推送 %s", r.Name), tip), tip, func() bool { return sync.Get().forceOff }, run(ops.PushForce))
	})
}

// syncPad 是拉取 / 推送按钮左右的留白。
const syncPad = 4

// syncButton 是一个拉取 / 推送按钮：图标后面跟着几个提交（0 不写），busy（这一条在跑）时图标换成转圈，在排队的只是灰着。
// 图标和数字跟着 h：标题栏上（toolSize）和旁边的图标、分支名一样大，段头里小一号。
// off 时画灰、点了没反应，但照样接住这一下：不然落到段头上，把这一段收起来了。
func syncButton(ic *wui.SVG, h float32, label, tip func() string, n func() int, off, busy func() bool, fn func()) wui.Element {
	icon, count, spin := s.FontSize(iconRow), s.FontSize(capFont), float32(iconInline)
	if h == toolSize {
		icon, count, spin = s.FontSize(iconTool), s.FontSize(noteFont), iconRow
	}
	return syncBase(h, label, tip, off, fn).Children(func() {
		wui.Show(busy, func() { spinner(spin) }, func() { wui.Icon(ic).Style(icon) })
		wui.Show(func() bool { return n() > 0 }, func() {
			// NoWrap 而不是 SingleLine：SingleLine 的字算成能缩到 0，标题栏挤的时候就少给它留一截
			wui.Text(func() string { return strconv.Itoa(n()) }).Style(count, s.FontWeight(500), s.NoWrap(true), s.FontFeatures("tnum"), s.Margin(0, 0, textNudge, 0))
		})
	})
}

// forceButton 是"强制推送…"：写成字，不和推送用同一个图标，点之前就看得出它不一样。标题栏上前面有推送的图标，段头里窄，只有字。
func forceButton(h float32, label, tip func() string, off func() bool, fn func()) wui.Element {
	return syncBase(h, label, tip, off, fn).Children(func() {
		size := s.FontSize(capFont)
		if h == toolSize {
			size = s.FontSize(noteFont)
			wui.Icon(iconPush).Style(s.FontSize(iconTool))
		}
		wui.Text(i18n.T("强制推送…")).Style(size, s.FontWeight(500), s.NoWrap(true), s.Margin(0, 0, textNudge, 0))
	})
}

// syncBase 是标题栏、段头里这几个按钮的底：off 时画灰、点了没反应。
func syncBase(h float32, label, tip func() string, off func() bool, fn func()) wui.Element {
	b := wui.Row().Label(label).Style(s.Height(h), s.MinWidth(h), s.Padding(0, syncPad), s.Gap(2), s.NoShrink(true), s.Dynamic(func() s.Attr {
		if off() {
			return toolOff()
		}
		return toolStyle(false)
	})).AccessDisabled(off)
	tooltip(b, tip)
	return b.OnClick(func() {
		if !off() {
			fn()
		}
	})
}

// pushMenu 是推送按钮的右键菜单：强制推送、同步。
func pushMenu(ops app.OpsMod, m menu, r *app.Repo) {
	whyItem(m, i18n.T("强制推送（--force-with-lease）…"), app.PushForceWhy(r)).Danger().Do(func() {
		ops.PushForce(r)
	})
	whyItem(m, i18n.T("同步（拉取再推送）"), app.SyncWhy(r)).Do(func() {
		ops.Sync(r)
	})
}
