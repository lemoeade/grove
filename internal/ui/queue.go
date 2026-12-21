package ui

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 git 写命令队列（app/queue.go）在界面上的样子：Git 栏段头和标题栏上转圈的队列按钮，
// 点开是队列菜单（取消正在跑的、把排着的移出队列、停止全部抓取 / 拉取）；状态栏上全部抓取 / 拉取的进度。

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
	})).Style(s.Height(20), s.Padding(0, 4), s.Gap(4), s.Radius(ctlRadius), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true), s.Hover(s.Background(toolFill(theme(), 0.06))))
	b.Children(func() {
		wui.Spinner().Style(s.Width(13), s.Height(13))
		wui.Show(func() bool { return waiting.Get() > 0 }, func() {
			wui.Text(func() string { return i18n.Tf("排队 %d", waiting.Get()) }).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Margin(0, 0, textNudge, 0))
		})
	})
	menuButton(b, func(m menu) { queueMenu(net, act, m, r) })
}

// queueMenu 是仓库的 git 队列：正在跑的那条（能取消）、排着的（能移出队列），全部抓取 / 拉取在跑时还能停止。
// 菜单开着时队列照样往前走：点的时候那条已经跑完、轮到了，就什么都不做。
func queueMenu(net *app.NetJobs, act app.OpsMod, m menu, r *app.Repo) {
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

// batchStatus 是状态栏左边全部抓取 / 拉取的进度："抓取 2/5：kero…"，后面一个停止的 ×。
func batchStatus(stopBatch func(), batch func() *app.Batch) {
	label := func() string {
		if b := batch(); b != nil {
			return b.Label
		}
		return ""
	}
	wui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		wui.Spinner().Style(s.Width(11), s.Height(11))
		wui.Text(read(func() string {
			b := batch()
			if b == nil {
				return ""
			}
			text := i18n.Tf("%s %d/%d", b.Label, min(b.Done+1, b.Total), b.Total)
			if b.Cur != nil {
				text += i18n.Colon() + b.Cur.Name + "…"
			}
			return text
		})).Style(s.FontSize(capFont), s.FontWeight(500), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)) // 不加 Label：读屏读的就是这段进度
		stop := read(func() string { return i18n.Tf("停止全部%s", label()) })
		squareButton(iconClose, stop, func() string { return stop.Get() + i18n.T("（正在跑的那个仓库取消，后面的不跑了）") }, tinyToolSize, iconInline, nil, stopBatch)
	})
}
