package app

// 最大化底栏（view.maximizeBottom ⇧⌘J）：底栏占掉编辑区那块地方（ui/view.go 的 center），再按一下回到原来的高度 / 宽度。
// 每个窗口各自的，只在内存里，不存 state.json；最大化时 Lay.BottomH / Lay.TermW 不动。
// 底栏关掉、切到或打开编辑器标签（SelectDoc / FocusGroup / MoveDocTo）、进禅模式时自动还原。

// BottomMaxed 是现在底栏开着并且最大化了（布局、菜单的勾、标题行按钮的图标都看它）。
func (wi WinMod) BottomMaxed() bool { return wi.a.Ws.BottomMax && wi.a.W.Lay.BottomBar }

// ToggleBottomMax 最大化 / 还原底栏；底栏没开时打开并直接最大化。
func (wi WinMod) ToggleBottomMax() {
	if wi.BottomMaxed() {
		wi.a.Ws.BottomMax = false
		return
	}
	if !wi.a.W.Lay.BottomBar {
		wi.ToggleArea(&wi.a.W.Lay.BottomBar)
	}
	wi.a.Ws.BottomMax = true
}

// showEditor 是要让编辑器区看得见（打开、切到编辑器标签）：底栏最大化着就还原。
func (wi WinMod) showEditor() { wi.a.Ws.BottomMax = false }

// ToggleSidebarMode 是 ⇧⌘E / ⌃⇧G：侧栏已经开在这个模式就关上，否则打开并切过去（⇧⌘F 总是打开搜索页、焦点给搜索框）。
func (wi WinMod) ToggleSidebarMode(mode string) {
	lay := &wi.a.W.Lay
	if lay.Sidebar && lay.SidebarMode == mode {
		lay.Sidebar = false
	} else {
		lay.Sidebar, lay.SidebarMode = true, mode
	}
	wi.a.MarkDirty()
}

// ToggleArea 开关侧栏 / 右栏 / 底栏（⌘B / ⌥⌘B / ⌘J、标题栏按钮）。
func (wi WinMod) ToggleArea(area *bool) {
	*area = !*area
	if area == &wi.a.W.Lay.BottomBar {
		if *area {
			wi.a.Term().fillEmpty()
		} else {
			wi.a.Ws.BottomMax = false // 关了底栏，下次打开是普通高度
		}
	}
	if area == &wi.a.W.Lay.RightBar && *area {
		if r := wi.a.Ws.Current(); r != nil {
			wi.a.Hist().EnsureHistory(r)
		}
	}
	wi.a.MarkDirty()
}

// OutputShown 是底栏开着、停在"输出"。
func (wi WinMod) OutputShown() bool {
	return wi.a.W.Lay.BottomBar && wi.a.W.BottomTab == BottomOutput
}

// ToggleOutput 是 ⇧⌘U：底栏停在"输出"就收起，否则打开、翻过去（和问题面板的 ⇧⌘M 一样）。
func (wi WinMod) ToggleOutput() {
	if wi.OutputShown() {
		wi.ToggleArea(&wi.a.W.Lay.BottomBar)
		return
	}
	wi.ShowOutput()
}

// Close 关掉这个窗口（⇧⌘W）；没保存的照样问。
func (wi WinMod) Close() {
	if wi.a.W.Win != nil {
		wi.a.W.Win.Close()
	}
}

// ShowOutput 打开底栏、翻到"输出"。
func (wi WinMod) ShowOutput() {
	wi.a.W.BottomTab = BottomOutput
	if !wi.a.W.Lay.BottomBar {
		wi.ToggleArea(&wi.a.W.Lay.BottomBar)
	}
}
