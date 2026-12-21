package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// agent 状态的符号：终端标签上、后面 Git 栏的工作树行上用同一套，不加别的颜色。
//   - 等你：7px 的琥珀色圆点（浅色 #E8950C，深色 #F2A93B）；
//   - 运行中：10px 的灰色圆环，中间一个点（次要文字色），不动：agent 一跑就是几个小时，转着的圈让窗口一直出帧；
//   - 空闲、没有 agent：不画。

// agentWaitColor 是"等你"圆点的琥珀色。
func agentWaitColor(t *wui.Theme) s.Color { return pick(t, s.Hex("#E8950C"), s.Hex("#F2A93B")) }

// agentMark 画 agent 状态的符号（没有就不画）；kind 在绑定里读，状态变了跟着换。
func agentMark(kind func() app.AgentKind) { remake(kind, agentGlyph) }

// agentGlyph 是状态 k 的符号：在等你是琥珀色的点，运行中是中间有点的灰圆环，空闲不画。
func agentGlyph(k app.AgentKind) {
	switch k {
	case app.AgentWaiting:
		wui.Box().Style(s.Width(7), s.Height(7), s.Radius(pillRadius), s.NoShrink(true), s.Background(agentWaitColor(theme()))).
			Label(i18n.T("agent 在等你")).Tooltip(i18n.T("agent 在等你"))
	case app.AgentRunning:
		c := theme().TextMuted
		wui.Box().Style(s.Width(10), s.Height(10), s.Radius(pillRadius), s.BorderWidth(1.5), s.BorderColor(c), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
			Label(i18n.T("agent 运行中")).Tooltip(i18n.T("agent 运行中")).Children(func() {
			wui.Box().Style(s.Width(4), s.Height(4), s.Radius(pillRadius), s.Background(c))
		})
	}
}
