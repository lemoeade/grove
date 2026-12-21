package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// agent 的状态写成字，终端标签和 Git 栏的工作树用同一套：
//   - 等你：琥珀色的实心块“等你”（waitBlock）；
//   - 运行中：次级色的字，不动：agent 一跑就是几个小时，转着的圈让窗口一直出帧；
//   - 空闲、没有 agent：不画。

// agentMark 写 agent 的状态（没有就不画）；kind 在绑定里读，状态变了跟着换。on 见 listLook.on。
func agentMark(kind func() app.AgentKind, on func() bool) {
	remake(kind, func(k app.AgentKind) { agentWord(k, on) })
}

// agentWord 是状态 k 的字。
func agentWord(k app.AgentKind, on func() bool) {
	switch k {
	case app.AgentWaiting:
		waitBlock(i18n.T("等你")).Label(i18n.T("agent 在等你")).Tooltip(i18n.T("agent 在等你"))
	case app.AgentRunning:
		stateWord(i18n.T("运行中"), on).Label(i18n.T("agent 运行中")).Tooltip(i18n.T("agent 运行中"))
	}
}

// stateWord 是次级色的一个状态词：“运行中”“可合并”“做完了”。
func stateWord(text string, on func() bool) wui.Element {
	return wui.Text(text).Style(s.FontSize(capFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
}
