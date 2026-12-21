package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
)

// sayViewport 放窗口底下弹的提示（app/feedback.go 的 Say、SayNot、SayFailed）：底部居中，让出状态栏；一条的样子是 sayBox。
func sayViewport() {
	wui.ToastViewportBase(func(v wui.Element) {
		v.Style(s.AlignSelf(s.Center), s.Margin(s.AutoMargin, 16, statusHeight+cardGap+8, 16), s.Gap(8), s.Align(s.Center))
	}, sayBox)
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
	fg := th.InverseText
	if !fg.IsSet() {
		fg = th.Background
	}
	t.Root.Style(tipStyle(th), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(7, 12), s.Radius(cardRadius), s.MaxWidth(480),
		s.FontSize(bodyFont), shadowFloat())
	switch t.Type {
	case sayNot:
		wui.Icon(iconInfo).Style(s.FontSize(iconRow), s.TextColor(fg.Alpha(0.65)), s.Shrink(0))
	case sayFailed:
		c := th.Danger
		if !vscode() { // 反色的底上主题的红太暗
			c = c.Mix(fg, 0.35)
		}
		wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(c), s.Shrink(0))
	}
	wui.Text(t.Title).Style(s.MinWidth(0), s.Shrink(1))
	if t.Action != "" {
		t.ActionButton().Style(s.Padding(3, 8), s.Margin(-2, -5, -2, 4), s.Radius(ctlRadius), s.Shrink(0), s.Background(fg.Alpha(0.1)),
			s.Hover(s.Background(fg.Alpha(0.18))), s.Pressed(s.Background(fg.Alpha(0.26)))).
			Children(func() { wui.Text(t.Action).Style(s.FontWeight(s.Medium), oneLine()) })
	}
}
