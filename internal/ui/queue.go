package ui

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 git 写命令队列（app/queue.go）在界面上的样子：状态栏左边正在跑的几项（runStatus）、Git 栏段头上转圈的
// 队列按钮，点开都是队列菜单（取消正在跑的、把排着的移出队列、停止全部抓取 / 拉取）。

// queueButton 是仓库有 git 写命令在跑或排队时的按钮：转圈，排着的有几条就写"排队 n"。点开是队列菜单。
func queueButton(net *app.NetJobs, act app.OpsMod, r *app.Repo) {
	waiting := read(func() int { return len(r.Ops.Queue) })
	b := wui.ButtonBase().Label(i18n.Tf("%s 的 git 队列", r.Name)).Tooltip(read(func() string {
		tip := ""
		if o := r.Running(); o != nil {
			tip = i18n.Tf("正在%s…", o.Label) + "\n"
		}
		if n := len(r.Ops.Queue); n > 0 {
			tip += i18n.Tf("排队 %d 条", n) + "\n"
		}
		return tip + i18n.T("点开可以取消")
	})).Style(s.Height(rowToolSize), s.Padding(0, 4), s.Gap(4), s.Radius(ctlRadius), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true), s.Hover(s.Background(gray(theme(), grayHover))))
	b.Children(func() {
		spinner(iconRow)
		wui.Show(func() bool { return waiting.Get() > 0 }, func() {
			wui.Text(func() string { return i18n.Tf("排队 %d", waiting.Get()) }).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Margin(0, 0, textNudge, 0))
		})
	})
	menuButton(b, func(m menu) { queueMenu(net, act, m, r) })
}

// queueMenu 是仓库 r 的 git 队列：正在跑的那条（能取消）、排着的（能移出队列），全部抓取 / 拉取在跑时还能停止。
// r 是 nil（全部抓取在两个仓库之间）时只有最后那一项。
// 菜单开着时队列照样往前走：点的时候那条已经跑完、轮到了，就什么都不做。
func queueMenu(net *app.NetJobs, act app.OpsMod, m menu, r *app.Repo) {
	if r == nil {
		r = &app.Repo{}
	}
	if o := r.Running(); o != nil {
		m.Item(i18n.Tf("正在跑：%s", o.Cmd)).Disabled(true)
		m.Item(i18n.Tf("取消%s", o.Label)).Do(func() {
			if r.Running() == o {
				act.CancelOp(r)
			}
		})
	}
	if len(r.Ops.Queue) > 0 {
		m.Separator()
		m.Item(i18n.Tf("排队 %d 条", len(r.Ops.Queue))).Disabled(true)
		for i, o := range r.Ops.Queue {
			m.Item(strconv.Itoa(i+1) + ". " + i18n.Tf("移出队列：%s", o.Label)).Do(func() {
				act.Dequeue(r, slices.Index(r.Ops.Queue, o))
			})
		}
	}
	if b := net.Batch; b != nil {
		m.Separator()
		m.Item(i18n.Tf("停止全部%s", b.Label)).Do(func() {
			act.StopBatch()
		})
	}
}

// runLine 是状态栏上正在跑的一件事：写着什么、悬停说什么、× 停的是什么。
type runLine struct {
	text, tip     string
	stop, stopTip string
}

// runStatus 是状态栏左边正在跑的 git 写命令，标题栏上不再写：克隆的进度，全部抓取 / 拉取的进度，再是每个有命令在跑的仓库一项
// （"infra 正在推送… · 还有 2 条"，只有一个仓库时不写名字）。点字是队列菜单，× 是取消。GitRepo 的排最前；
// 摆不下几项，多出来的合成一句，点了去 Git 栏看（openGit），那里每个仓库的段头上都有。
func runStatus(act app.OpsMod, ws func() *app.Workspace, openGit func(), fit *wui.Memo[statusFit]) {
	batch := func() *app.Batch { return ws().NetView().Batch }
	clones := func() []*app.Clone { return ws().NetView().Clones }
	when(func() bool { return len(clones()) > 0 }, func() {
		runItem(func() runLine { return cloneLine(clones()) }, func(m menu) {
			for _, cl := range clones() {
				m.Item(i18n.Tf("取消克隆 %s", cl.Name)).Do(func() { act.CancelClone(cl) })
			}
		}, func() {
			for _, cl := range clones() {
				act.CancelClone(cl)
			}
		})
	})
	when(func() bool { return batch() != nil }, func() {
		runItem(func() runLine { return batchLine(batch()) }, func(m menu) {
			var r *app.Repo
			if b := batch(); b != nil {
				r = b.Cur
			}
			queueMenu(ws().NetView(), act, m, r)
		}, act.StopBatch)
	})
	busy := readList(func() []*app.Repo { return busyRepos(ws().Repos, ws().GitRepo(), batch()) })
	most := func() int { // 一共写两件，窄时一件
		n := 1
		if fit.Get() == statusFull {
			n++
		}
		if batch() != nil {
			n--
		}
		if len(clones()) > 0 {
			n--
		}
		return max(n, 0)
	}
	wui.For(func() []*app.Repo { return busy.Get()[:min(len(busy.Get()), most())] }, func(r *app.Repo) *app.Repo { return r }, func(r *app.Repo) {
		runItem(func() runLine { return opLine(r, ws().OneRepo() != nil) }, func(m menu) { queueMenu(ws().NetView(), act, m, r) }, func() { act.CancelOp(r) })
	})
	rest := func() []*app.Repo { return busy.Get()[min(len(busy.Get()), most()):] }
	wui.Show(func() bool { return len(rest()) > 0 }, func() {
		statusItem(true).Tooltip(func() string {
			var lines []string
			for _, r := range rest() {
				lines = append(lines, opLine(r, false).text)
			}
			return strings.Join(lines, "\n")
		}).OnClick(openGit).Children(func() {
			statusText(func() string { return i18n.Tn("另有 %d 个仓库在跑", len(rest())) })
		})
	})
}

// busyRepos 是有 git 写命令在跑的仓库，first 排最前；在跑的就是全部抓取 / 拉取的那条的不算，进度里写着了。
func busyRepos(rs []*app.Repo, first *app.Repo, b *app.Batch) []*app.Repo {
	var out []*app.Repo
	for _, r := range rs {
		switch o := r.Running(); {
		case o == nil || b.Runs(o):
		case r == first:
			out = slices.Insert(out, 0, r)
		default:
			out = append(out, r)
		}
	}
	return out
}

// opLine 是仓库 r 正在跑的那条和后面排着几条；one 为工作区里只有这一个仓库。
func opLine(r *app.Repo, one bool) runLine {
	o := r.Running()
	if o == nil {
		return runLine{}
	}
	l := runLine{text: i18n.Tf("正在%s…", o.Label), tip: o.Cmd + "\n" + i18n.T("点开看队列"), stop: i18n.Tf("取消%s", o.Label)}
	if !one {
		l.text = i18n.Tf("%s 正在%s…", r.Name, o.Label)
	}
	if n := len(r.Ops.Queue); n > 0 {
		l.text += " · " + i18n.Tf("还有 %d 条", n)
	}
	l.stopTip = l.stop
	return l
}

// batchLine 是全部抓取 / 拉取的进度："抓取 2/5：kero…"。
func batchLine(b *app.Batch) runLine {
	if b == nil {
		return runLine{}
	}
	l := runLine{text: i18n.Tf("%s %d/%d", b.Label, min(b.Done+1, b.Total), b.Total), tip: i18n.T("点开看队列"), stop: i18n.Tf("停止全部%s", b.Label)}
	if b.Cur != nil {
		l.text += i18n.Colon() + b.Cur.Name + "…"
	}
	l.stopTip = l.stop + i18n.T("（正在跑的那个仓库取消，后面的不跑了）")
	return l
}

// runItem 画正在跑的一件事：转圈和一句话（点开是 build 的菜单），紧跟着一个 ×。地方不够时话缩短，× 一直在。
func runItem(line func() runLine, build func(m menu), stop func()) {
	v := read(line)
	it := statusItem(true).Style(s.NoShrink(false), s.MinWidth(0), s.Shrink(1)).Label(func() string { return v.Get().text }).Tooltip(func() string { return v.Get().tip })
	menuButton(it, build)
	it.Children(func() {
		spinner(iconInline).Style(s.NoShrink(true))
		wui.Text(func() string { return v.Get().text }).Style(s.FontSize(capFont), oneLine(), s.Shrink(1))
	})
	statusItem(true).Label(func() string { return v.Get().stop }).Tooltip(func() string { return v.Get().stopTip }).OnClick(stop).Children(func() {
		wui.Icon(iconClose).Style(s.FontSize(iconInline))
	})
}
