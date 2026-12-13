package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// agent 状态的符号：终端标签上、后面 Git 栏的工作树行上用同一套，不加别的颜色。
//   - 等你：7px 的琥珀色圆点（浅色 #E8950C，深色 #F2A93B）；
//   - 运行中：13px 的灰色转圈（次要文字色，3/4 圈弧线加 22% 的底圈，慢慢转）；
//   - 空闲、没有 agent：不画。

// iconAgentSpin 是运行中的转圈：22% 的底圈加从 12 点顺时针 3/4 圈的弧。
var iconAgentSpin = icon("spinner-ring")

// agentWaitColor 是"等你"圆点的琥珀色。
func agentWaitColor(t *wui.Theme) s.Color {
	if t.Dark {
		return s.Hex("#F2A93B")
	}
	return s.Hex("#E8950C")
}

// agentMark 画 agent 状态的符号（没有就不画）；kind 在绑定里读，状态变了跟着换。
func agentMark(kind func() app.AgentKind) { remake(kind, agentGlyph) }

// agentGlyph 是状态 k 的符号：在等你是琥珀色的点，运行中是转着的圈，空闲不画。
func agentGlyph(k app.AgentKind) {
	switch k {
	case app.AgentWaiting:
		wui.Box().Style(s.Width(7), s.Height(7), s.Radius(999), s.NoShrink(true), s.Background(agentWaitColor(theme()))).
			Label(i18n.T("agent 在等你")).Tooltip(i18n.T("agent 在等你"))
	case app.AgentRunning:
		turn := wui.Loop(1600*time.Millisecond, wui.Linear)
		wui.Icon(iconAgentSpin).Style(s.FontSize(iconRow), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			wui.LivePose(func() s.Transform { return s.Transform{Rotate: turn.Get() * 360} })).
			Label(i18n.T("agent 运行中")).Tooltip(i18n.T("agent 运行中"))
	}
}
