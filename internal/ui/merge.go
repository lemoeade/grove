package ui

import (
	"path"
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

// mergeBar 显示在 conflictBar 下面：还有几处冲突、上一处 / 下一处、解决这一处（用我的 / 用他们的 / 两个都要），右边是全部用某边、
// 两边的 diff。标记都处理完了、仓库还把它当冲突时，换成"标记为已解决"；标记了以后还留着，接着去下一个冲突文件、继续。
// 没有冲突时什么都不画（自己跟着状态出现、消失）。始终一行，放不下的收进"更多"。
func mergeBar(actGit app.GitMod, actOps app.OpsMod, actEd app.EdMod, d *docs.Doc) {
	p := mergeParts{ops: actOps, d: d,
		repo:    func() *app.Repo { return actEd.RepoOf(d) },
		count:   func() int { blocks, _ := actOps.Conflicted(d); return len(blocks) },
		flagged: func() bool { _, on := actOps.Conflicted(d); return on },
	}
	done := func() bool { return actOps.ConflictDone(d) }
	when(func() bool { return p.count() > 0 || p.flagged() || done() }, func() {
		bar := wui.Row().Style(barLook(barAlert, false), s.Gap(mergeGap))
		size := bar.Size()
		p.room = func() float32 {
			if w := size.Get().Width; w > 0 {
				return max(1, w-2*barPadX-iconRow-2*mergeGap-mergeIconGap)
			}
			return 0
		}
		bar.Children(func() {
			when(done, func() {
				p.icon(iconCheck)
				mergeNext(stopButtons{ops: actOps, git: actGit, r: p.repo(), tab: d})
			}, func() {
				p.icon(iconAlert)
				when(func() bool { return p.count() > 0 }, func() {
					remake(func() conflictSides { return conflictSidesOf(actOps, p.repo(), d) }, p.buttons)
				}, func() {
					remake(func() app.Whole { return actOps.WholeOf(d).Shape() }, func(w app.Whole) {
						if w.Kind == app.NotWhole {
							p.mark()
						} else {
							p.whole(w)
						}
					})
				})
			})
		})
	})
}

// 冲突条上的间隔：动作之间、图标和字之间另加的。
const (
	mergeGap     = 2
	mergeIconGap = 6
)

// mergeParts 是冲突条上的东西。
type mergeParts struct {
	ops     app.OpsMod
	d       *docs.Doc
	repo    func() *app.Repo
	count   func() int     // 还有几处冲突标记
	flagged func() bool    // 仓库把它当冲突：有"两边的 diff"
	room    func() float32 // 图标后面还有多宽，0 是还不知道
}

func (p mergeParts) icon(ic *wui.SVG) {
	wui.Icon(ic).Style(s.FontSize(iconRow), s.TextColor(barAlert.ink(theme())), s.Margin(0, mergeIconGap, 0, 0), s.NoShrink(true))
}

// mark 是冲突标记都处理完了时的条：剩下的就这一步，标签在眼前时它是主按钮，横幅上的让位（app.PrimaryStep）。
func (p mergeParts) mark() {
	wui.Text(i18n.T("冲突标记都处理完了")).Style(s.FontSize(noteFont), oneLine(), s.Grow(1))
	p.resolve(i18n.T("标记为已解决"))
	p.stages()
}

// resolve 是“标记为已解决”的按钮。
func (p mergeParts) resolve(label string) {
	liveBannerButton(func() bannerLook {
		r := p.repo()
		return bannerLook{label: label, tip: i18n.T("保存并 git add：这个文件的冲突算解决了"),
			primary: r == nil || p.ops.PrimaryStep(r, p.d)}
	}, func() { p.ops.MarkResolved(p.d) })
}

// mergeNext 是 b.tab 这个文件标记为已解决以后的条：还有几个文件有冲突，按钮打开下一个；都解决了就是继续。
func mergeNext(b stopButtons) {
	left := func() int { return b.r.Status.Conflicts }
	wui.Text(read(func() string {
		if left() == 0 {
			return i18n.T("冲突都解决了")
		}
		if b.ops.ConflictDropped(b.tab) {
			return i18n.Tf("%s 删掉了", path.Base(b.tab.Rel))
		}
		return i18n.Tf("%s 已解决", path.Base(b.tab.Rel))
	})).Style(s.FontSize(noteFont), s.FontWeight(600), oneLine())
	wui.Text(read(func() string {
		if left() == 0 {
			return ""
		}
		return i18n.Tn("还有 %d 个文件有冲突", left())
	})).Style(s.FontSize(noteFont), s.TextColor(theme().TextMuted), oneLine(), s.Grow(1), s.Margin(0, 0, 0, mergeIconGap))
	remake(func() git.Ongoing { return b.r.Extra.Ongoing }, func(op git.Ongoing) { b.step(op) })
}

// buttons 是还有冲突标记时的条。解决这一处的写字，前面的点是编辑器里那一段的颜色（我的绿、他们的蓝，conflictFill）；
// 提示说是哪个分支的、哪一段跟着换。
func (p mergeParts) buttons(side conflictSides) {
	c, d := wui.Current(), p.d
	words := read(func() string {
		n := p.count()
		if done := p.ops.ConflictsSolved(d); done > 0 {
			return i18n.Tf("已解决 %d 处，还有 %d 处", done, n)
		}
		return i18n.Tn("%d 处冲突", n)
	})
	wui.Text(words).Style(s.FontSize(noteFont), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true), s.Margin(0, mergeIconGap, 0, 0))
	rowButton(iconChevronUp, i18n.T("上一处冲突"), app.Tip(i18n.T("上一处冲突"), "merge.prev"), func() { p.ops.GoToConflict(d, -1) })
	rowButton(iconChevron, i18n.T("下一处冲突"), app.Tip(i18n.T("下一处冲突"), "merge.next"), func() { p.ops.GoToConflict(d, 1) })

	one := func(how docs.Take) func() { return func() { p.ops.ResolveCurrent(d, how) } }
	all := func(how docs.Take) func() { return func() { p.ops.ResolveAll(d, how) } }
	mine, theirs, both := i18n.T("用我的"), i18n.T("用他们的"), i18n.T("两个都要")
	allMine, allTheirs := i18n.T("全部用我的"), i18n.T("全部用他们的")
	mineTip, theirTip := i18n.T("留下我们这边（<<<<<<< 和 ======= 之间）"), i18n.T("留下他们那边（======= 和 >>>>>>> 之间）")
	if side.below {
		mineTip = i18n.T("留下我们这边（======= 和 >>>>>>> 之间：变基和放回贮藏时，我们的在下半）")
		theirTip = i18n.T("留下他们那边（<<<<<<< 和 ======= 之间：变基和放回贮藏时，他们的在上半）")
	}
	barItems(func() float32 {
		w := p.room()
		if w <= 0 {
			return 0
		}
		return max(1, w-textWidth(words.Get(), s.FontSize(noteFont), s.FontWeight(600))-mergeIconGap-2*(rowToolSize+mergeGap))
	}, mergeGap, []barItem{
		{
			width: func() float32 { return markedActionW(mine) }, fold: 1,
			draw: func() {
				markedAction(theme().Success, mine, side.tip(app.Tip(mineTip, "merge.ours"), true), nil, one(docs.TakeOurs))
			},
			item: func(m menu) { shortcut(m.Item(mine), "merge.ours").Do(one(docs.TakeOurs)) },
		},
		{
			width: func() float32 { return markedActionW(theirs) }, fold: 2,
			draw: func() {
				markedAction(modifiedColor(theme()), theirs, side.tip(app.Tip(theirTip, "merge.theirs"), false), nil, one(docs.TakeTheirs))
			},
			item: func(m menu) { shortcut(m.Item(theirs), "merge.theirs").Do(one(docs.TakeTheirs)) },
		},
		{
			width: func() float32 { return linkActionW(both) }, fold: 3,
			draw: func() {
				linkAction(both, app.Tip(i18n.T("我的在前、他们的在后；⌥点是他们的在前"), "merge.both"), nil, func() {
					how := docs.TakeBoth
					if c.Modifiers()&wui.Alt != 0 {
						how = docs.TakeBothReversed
					}
					p.ops.ResolveCurrent(d, how)
				})
			},
			item: func(m menu) { shortcut(m.Item(both), "merge.both").Do(one(docs.TakeBoth)) },
		},
		{ // 把后面的推到右边
			width: func() float32 { return 0 },
			draw:  func() { wui.Spacer() },
			item:  func(menu) {},
		},
		{ // 两个一起收，不留半对。只有一处时就是“用我的”，不画
			show:  func() bool { return p.count() > 1 },
			width: func() float32 { return linkActionW(allMine) + mergeGap + linkActionW(allTheirs) }, fold: 5,
			draw: func() {
				linkAction(allMine, i18n.T("每处冲突都留下我们这边，能撤销"), nil, all(docs.TakeOurs))
				linkAction(allTheirs, i18n.T("每处冲突都留下他们那边，能撤销"), nil, all(docs.TakeTheirs))
			},
			item: func(m menu) {
				m.Item(allMine).Do(all(docs.TakeOurs))
				m.Item(allTheirs).Do(all(docs.TakeTheirs))
			},
		},
		{
			show:  p.flagged,
			width: func() float32 { return rowToolSize }, fold: 4,
			draw: p.stages,
			item: func(m menu) { m.Item(i18n.T("两边的 diff")).Do(func() { p.ops.OpenStagesDiff(p.repo(), d.Rel) }) },
		},
	})
}

// stages 是冲突条最右边的“两边的 diff”。
func (p mergeParts) stages() {
	iconAction(iconDiff, i18n.T("两边的 diff"), stagesTip(p.repo()), nil, s.Color{}, func() { p.ops.OpenStagesDiff(p.repo(), p.d.Rel) })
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

// sideNotes 把 blocks 每一块两头是谁的（side）用 ink 色写在标记行的行尾，和 notes（按行排的，标记行上的让给它）合在一起。
func sideNotes(notes []ged.Note, blocks []docs.ConflictBlock, side conflictSides, ink s.Color) []ged.Note {
	if len(blocks) == 0 {
		return notes
	}
	out := make([]ged.Note, 0, len(notes)+2*len(blocks))
	for _, b := range blocks {
		for _, n := range [...]ged.Note{{Line: b.Start, Text: sideGap + side.upper, Color: ink}, {Line: b.End, Text: sideGap + side.lower, Color: ink}} {
			i, ok := noteOn(notes, n.Line)
			out = append(append(out, notes[:i]...), n)
			if ok {
				i++
			}
			notes = notes[i:]
		}
	}
	return append(out, notes...)
}

// sideGap 隔开标记行和行尾那句。
const sideGap = "    "
