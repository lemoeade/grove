package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
)

// sayings 弹这个窗口该说的提示（app/feedback.go 的 Say、SayNot、SayFailed；take 是 TakeSaid 或 TakeSaidAtSettings）：底部居中，
// 离窗口底边 bottom（工作台窗口让出状态栏）；一条的样子是 sayBox。
func sayings(h *winHook, bottom float32, take func() app.Saying) {
	wui.ToastViewportBase(func(v wui.Element) {
		v.Style(s.AlignSelf(s.Center), s.Margin(s.AutoMargin, 16, bottom, 16), s.Gap(8), s.Align(s.Center))
	}, sayBox)
	onBeat(func() {
		if n := take(); n.Text != "" {
			showSaying(h, n)
		}
	})
}

// 提示的三种（wui.Toast.Type）：sayBox 照它给图标。
const (
	sayDone   = ""      // 做成了：没有图标，话自己说得清
	sayNot    = "not"   // 什么都没做：淡的圈 i
	sayFailed = "error" // 没做成：红的叹号
)

// sayActionTime 是带按钮的提示留多久（没按钮的是 mygo 的 4 秒）：来得及看完再点。
const sayActionTime = 8 * time.Second

// showSaying 弹 n；同一句正显示着的重新计时。
func showSaying(h *winHook, n app.Saying) {
	t := wui.Toast{ID: n.Text, Title: n.Text, Type: map[app.SayingKind]string{app.SayingNot: sayNot, app.SayingFailed: sayFailed}[n.Kind]}
	if n.Action != "" {
		t.Action, t.OnAction, t.Timeout = n.Action, h.act(n.Run), sayActionTime
	}
	h.c.AddToast(t)
}

// sayBox 是一条提示：和悬停提示一套底和框（tipStyle），字大一号；图标、话、按钮。
func sayBox(t wui.ToastParts) {
	th := theme()
	t.Root.Style(tipStyle(th), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(8, 12), s.MaxWidth(480),
		s.FontSize(bodyFont), floatFrame(th, floatPanel))
	switch t.Type {
	case sayNot:
		wui.Icon(iconInfo).Style(s.FontSize(iconRow), s.TextColor(th.TextMuted), s.Shrink(0))
	case sayFailed:
		wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(th.Danger), s.Shrink(0))
	}
	wui.Text(t.Title).Style(s.MinWidth(0), s.Shrink(1))
	if t.Action != "" {
		t.ActionButton().Style(s.Padding(4, 8), s.Margin(-4, -4, -4, 4), s.Radius(ctlRadius), s.Shrink(0), s.Background(gray(th, grayOn)),
			s.Hover(s.Background(gray(th, grayPress))), s.Pressed(s.Background(gray(th, grayNow)))).
			Children(func() { wui.Text(t.Action).Style(s.FontWeight(s.Medium), oneLine()) })
	}
}
