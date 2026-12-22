package ui

import (
	"sort"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 冲突：有冲突标记的文件标签上面一条 mergeBar，编辑器里按块染底色、<<<<<<< 行的槽里一个红点，
// 右键菜单里解决光标所在的那块，⌃⌥1 / 2 / 3、⌥F7 之类由 docKeys 接。解决的动作在 app/conflicts.go。

// mergeBar 显示在 conflictBar 下面：第几处冲突、解决这一处（用我的 / 用他们的 / 两个都要）、上一处 / 下一处、
// 全部用某边、两边的 diff。标记都处理完了、仓库还把它当冲突时，换成"标记为已解决"。没有冲突时什么都不画（自己跟着
// 状态出现、消失）。
func mergeBar(actOps app.OpsMod, actEd app.EdMod, d *docs.Doc) {
	count := func() int { blocks, _ := actOps.Conflicted(d); return len(blocks) }
	flagged := func() bool { _, on := actOps.Conflicted(d); return on }
	when(func() bool { return count() > 0 || flagged() }, func() {
		wui.Row().Style(barLook(barAlert, false), s.Gap(2), s.Wrap(true)).Children(func() {
			wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(barAlert.ink(theme())), s.Margin(0, 4, 0, 0))
			when(func() bool { return count() > 0 }, func() {
				remake(func() bool { return actOps.MineBelow(d) }, func(below bool) { mergeButtons(actOps, d, count, below) })
			}, func() { mergeDone(actOps, d) })
			when(flagged, func() {
				tip := stagesTip(actEd.RepoOf(d))
				iconAction(iconDiff, i18n.T("两边的 diff"), tip, nil, s.Color{}, func() { actOps.OpenStagesDiff(actEd.RepoOf(d), d.Rel) })
			})
		})
	})
}

// mergeDone 是冲突标记都处理完了时的条。
func mergeDone(actOps app.OpsMod, d *docs.Doc) {
	wui.Text(i18n.T("冲突标记都处理完了")).Style(s.FontSize(noteFont), oneLine(), s.Grow(1))
	iconAction(iconCheck, i18n.T("标记为已解决"), i18n.T("保存并 git add：这个文件的冲突算解决了；冲突都解决了就在 Git 栏的横幅上继续"), nil, s.Color{}, func() { actOps.MarkResolved(d) })
}

// mergeButtons 是还有 count 处冲突时的条：都是图标按钮（iconAction），读屏名和测试按的名字是原来按钮上的字。
// 我的绿、他们的强调色，和编辑器里两块的底色一样；below 是我的在下半（MineBelow），箭头朝哪边、提示说的是哪一段跟着换。
func mergeButtons(actOps app.OpsMod, d *docs.Doc, count func() int, below bool) {
	c := wui.Current()
	ours, theirs, plain := s.Palette.Success, modifiedColor(theme()), s.Color{}
	one := func(how docs.Take) func() { return func() { actOps.ResolveCurrent(d, how) } }
	all := func(how docs.Take) func() { return func() { actOps.ResolveAll(d, how) } }
	wui.Text(read(func() string { return i18n.Tf("第 %d / %d 处冲突", actOps.CurrentConflict(d)+1, count()) })).
		Style(s.FontSize(noteFont), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true), s.Margin(0, 4, 0, 0))
	mineIcon, theirIcon, allMine, allTheirs := iconTakeUpper, iconTakeLower, iconChevronsUp, iconChevronsDn
	mineTip, theirTip := i18n.T("留下我们这边（<<<<<<< 和 ======= 之间）"), i18n.T("留下他们那边（======= 和 >>>>>>> 之间）")
	if below {
		mineIcon, theirIcon, allMine, allTheirs = theirIcon, mineIcon, allTheirs, allMine
		mineTip = i18n.T("留下我们这边（======= 和 >>>>>>> 之间：变基和放回贮藏时，我们的在下半）")
		theirTip = i18n.T("留下他们那边（<<<<<<< 和 ======= 之间：变基和放回贮藏时，他们的在上半）")
	}
	iconAction(mineIcon, i18n.T("用我的"), app.Tip(mineTip, "merge.ours"), nil, ours, one(docs.TakeOurs))
	iconAction(theirIcon, i18n.T("用他们的"), app.Tip(theirTip, "merge.theirs"), nil, theirs, one(docs.TakeTheirs))
	iconAction(iconTakeBoth, i18n.T("两个都要"), app.Tip(i18n.T("我的在前、他们的在后；⌥点是他们的在前"), "merge.both"), nil, plain, func() {
		how := docs.TakeBoth
		if c.Modifiers()&wui.Alt != 0 {
			how = docs.TakeBothReversed
		}
		actOps.ResolveCurrent(d, how)
	})
	rowButton(iconChevronUp, i18n.T("上一处冲突"), app.Tip(i18n.T("上一处冲突"), "merge.prev"), func() { actOps.GoToConflict(d, -1) })
	rowButton(iconChevron, i18n.T("下一处冲突"), app.Tip(i18n.T("下一处冲突"), "merge.next"), func() { actOps.GoToConflict(d, 1) })
	wui.Spacer()
	iconAction(allMine, i18n.T("全部用我的"), i18n.T("每处冲突都留下我们这边，先问一声"), nil, ours, all(docs.TakeOurs))
	iconAction(allTheirs, i18n.T("全部用他们的"), i18n.T("每处冲突都留下他们那边，先问一声"), nil, theirs, all(docs.TakeTheirs))
}

// stagesTip 是"两边的 diff"的工具提示；变基时 HEAD 那边是上游，说一声。
func stagesTip(r *app.Repo) string {
	tip := i18n.T("只读：索引里 HEAD 那边（:2）和合进来的（:3）两个版本比一比")
	if r != nil && r.Extra.Ongoing == git.Rebasing {
		tip += "\n" + i18n.T("变基时 HEAD 那边是上游，合进来的是你的提交")
	}
	return tip
}

// mergeKeys 是有冲突块时编辑器先接的键：⌥F7 / ⌥⇧F7、⌃⌥↓ / ⌃⌥↑ 下一处 / 上一处，⌃⌥1 / 2 / 3 用我的 / 他们的 / 两个都要
// （键从命令注册表里取，和快捷键文档一致）；接了返回 true，编辑器不再处理。
func mergeKeys(actOps app.OpsMod, d *docs.Doc, ev ged.InputEvent) bool {
	if ev.Kind != ged.InputKeyDown || len(d.ConflictBlocks()) == 0 {
		return false
	}
	for _, k := range mergeActions {
		if keyIs(ev.Key, ev.Physical, ev.Mods, app.Find(k.id)) {
			k.run(actOps, d)
			return true
		}
	}
	return false
}

// docKeys 是文件标签的编辑器先接的键：代码片段跳位会话里的 Tab / ⇧Tab（Esc 结束会话），⇧⌥F 格式化
// （editor.format 的键不在窗口上登记，这里接；⌥ 打出的那个字 Ï 由 ged 丢掉），再是冲突块的键（mergeKeys）。
func docKeys(actLSP langclient.Mod, actOps app.OpsMod, d *docs.Doc) func(ged.InputEvent) bool {
	return func(ev ged.InputEvent) bool {
		if ev.Kind != ged.InputKeyDown {
			return false
		}
		if ev.Key == wui.KeyTab && langclient.SnippetsOf(d).Active != nil {
			switch ev.Mods {
			case 0:
				return actLSP.SnipJump(d, 1)
			case wui.Shift:
				return actLSP.SnipJump(d, -1)
			}
		}
		if ev.Key == wui.KeyEscape && ev.Mods == 0 {
			actLSP.EndSnippet(d) // 不吞：编辑器照样关补全、查找、多光标
		}
		if langclient.CanFormat(d) && keyIs(ev.Key, ev.Physical, ev.Mods, app.Find("editor.format")) {
			actLSP.Format(d)
			return true
		}
		return mergeKeys(actOps, d, ev)
	}
}

// keyIs 是按下的键是不是命令 cmd 的快捷键（键盘布局打不出那个键时按位置 physical 认）。
func keyIs(key, physical wui.Key, mods wui.Modifiers, cmd *app.Command) bool {
	return cmd.Key != 0 && mods == cmd.Mods && (key == cmd.Key || key == wui.KeyUnknown && physical == cmd.Key)
}

var mergeActions = []struct {
	id  string
	run func(ops app.OpsMod, d *docs.Doc)
}{
	{"merge.next", func(ops app.OpsMod, d *docs.Doc) { ops.GoToConflict(d, 1) }},
	{"merge.prev", func(ops app.OpsMod, d *docs.Doc) { ops.GoToConflict(d, -1) }},
	{"merge.nextAlt", func(ops app.OpsMod, d *docs.Doc) { ops.GoToConflict(d, 1) }},
	{"merge.prevAlt", func(ops app.OpsMod, d *docs.Doc) { ops.GoToConflict(d, -1) }},
	{"merge.ours", func(ops app.OpsMod, d *docs.Doc) { ops.ResolveCurrent(d, docs.TakeOurs) }},
	{"merge.theirs", func(ops app.OpsMod, d *docs.Doc) { ops.ResolveCurrent(d, docs.TakeTheirs) }},
	{"merge.both", func(ops app.OpsMod, d *docs.Doc) { ops.ResolveCurrent(d, docs.TakeBoth) }},
}

// mergeMenu 是编辑器右键菜单里冲突的几项（在"保存"上面）：光标在块里时解决这一块，有块时上一处 / 下一处。
// 哪一块在点的时候再看：菜单开着时文件可能在磁盘上改了、重读过，按开菜单时的序号就解决了别的块。
func mergeMenu(ops app.OpsMod, m menu, d *docs.Doc) {
	if len(d.ConflictBlocks()) == 0 {
		return
	}
	resolve := func(how docs.Take) func() {
		return func() { ops.ResolveConflict(d, ops.ConflictAtCursor(d), how) }
	}
	m.Separator()
	if ops.ConflictAtCursor(d) >= 0 {
		shortcut(m.Item(i18n.T("用我的")), "merge.ours").Do(resolve(docs.TakeOurs))
		shortcut(m.Item(i18n.T("用他们的")), "merge.theirs").Do(resolve(docs.TakeTheirs))
		shortcut(m.Item(i18n.T("两个都要")), "merge.both").Do(resolve(docs.TakeBoth))
		m.Item(i18n.T("两个都要（他们的在前）")).Do(resolve(docs.TakeBothReversed))
	}
	shortcut(m.Item(i18n.T("下一处冲突")), "merge.next").Do(func() {
		ops.GoToConflict(d, 1)
	})
	shortcut(m.Item(i18n.T("上一处冲突")), "merge.prev").Do(func() {
		ops.GoToConflict(d, -1)
	})
}

// conflictFill 是 ged 编辑器的 Style.LineFill：我的绿、他们的蓝、底的灰（和 Diff 同一套淡底，标记行深一档），<<<<<<< 那行左边一道红条；below 是我的在下半（MineBelow）。
// 只问画出来的行，按块的起点二分找；没有块为 nil。
func conflictFill(t *wui.Theme, blocks []docs.ConflictBlock, below bool) func(line int) (back, bar s.Color) {
	if len(blocks) == 0 {
		return nil
	}
	upper, lower, base := t.Success, modifiedColor(t), t.TextMuted
	if below {
		upper, lower = lower, upper
	}
	return func(line int) (back, bar s.Color) {
		k := sort.Search(len(blocks), func(i int) bool { return blocks[i].End >= line })
		if k == len(blocks) || !blocks[k].Contains(line) {
			return
		}
		b := blocks[k]
		switch {
		case line == b.Start:
			return changeWord(t, upper), t.Danger
		case line < b.OursEnd():
			return changeLine(t, upper), bar
		case line == b.Base:
			return changeWord(t, base), bar
		case b.Base >= 0 && line < b.Mid:
			return changeLine(t, base), bar
		case line == b.Mid:
			return changeWord(t, base), bar
		case line < b.End:
			return changeLine(t, lower), bar
		}
		return changeWord(t, lower), bar
	}
}
