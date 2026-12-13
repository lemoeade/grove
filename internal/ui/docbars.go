package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/textenc"
)

// 标签内容上面的几种提示条：冲突、编码、大文件、终端输出、设置、搜索结果、替换预览。

// docBanner 是编辑器顶栏通用横幅：图标、单行省略文案、右侧动作。msgCol 是字的颜色。
func docBanner[V wui.StringValue](padY float32, bg style.Color, ic *wui.SVG, icCol style.Color, msg V, msgCol style.Color, right func()) {
	wui.Row().Style(style.Padding(padY, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Background(bg),
		style.BorderColor(theme().Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		wui.Icon(ic).Style(style.FontSize(iconRow), style.TextColor(icCol))
		wui.Text(msg).Style(style.FontSize(11.5), style.TextColor(msgCol), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		if right != nil {
			right()
		}
	})
}

// warnBanner 是警告色的那种。
func warnBanner[V wui.StringValue](msg V, right func()) {
	t := theme()
	docBanner(5, t.Warning.Alpha(0.14), iconAlert, t.Warning, msg, t.Text, right)
}

// faintLine 是淡淡的一句（没有底色和边框）。
func faintLine[V wui.StringValue](msg V) {
	wui.Text(msg).Style(style.FontSize(11), style.TextColor(theme().TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.Padding(3, 10), style.NoShrink(true))
}

// saveBars 是源码和预览都有的两条：磁盘上被改过、编码只读。
func (m *area) saveBars(d *docs.Doc) {
	when(func() bool { return d.Conflict }, func() { conflictBar(m.ed.KeepMine, m.ed.Reload, d) })
	when(func() bool { return encodingReadOnly(d) }, func() { encodingBar(m.ed.ReopenWithEncoding, m.ed.ConvertUTF8, d) })
}

// textBars 是编辑器上面按标签种类的那一条。
func (m *area) textBars(d *docs.Doc) {
	type bar uint8
	const (
		none bar = iota
		hex
		big
		noBase
	)
	remake(func() bar {
		switch {
		case d.Hex:
			return hex
		case d.Big:
			return big
		case d.NoBase:
			return noBase
		}
		return none
	}, func(b bar) {
		switch b {
		case hex:
			hexBar(m.md, d)
		case big:
			bigBar(d)
		case noBase: // 超过 docs.MaxDiffBaseBytes
			faintLine(i18n.T("文件较大，不和 HEAD 对比"))
		}
	})
	m.kindBar(d)
}

// conflictBar 在文件被别处改过、这里也改了时显示：重读丢掉这里的，或留着这里的。
func conflictBar(keepMine func(d *docs.Doc), reload func(d *docs.Doc), d *docs.Doc) {
	warnBanner(i18n.T("这个文件在磁盘上被改过了，这里的改动还没保存"), func() {
		linkButton(i18n.T("重新读取"), i18n.T("丢掉这里的改动，读磁盘上的")).OnClick(func() { reload(d) })
		linkButton(i18n.T("保留我的"), i18n.T("下次保存直接覆盖磁盘上的")).OnClick(func() { keepMine(d) })
	})
}

// diffConflict 是 Diff 里改着、还没保存的文件在磁盘上又被改了：上面放 conflictBar（和文件标签一样）。
func (m *area) diffConflict(d *docs.Doc) {
	remake(func() *docs.Doc {
		if f := d.EditDoc; f != nil && f.Conflict {
			return f
		}
		return nil
	}, func(f *docs.Doc) {
		if f != nil {
			conflictBar(m.ed.KeepMine, m.ed.Reload, f)
		}
	})
}

// encodingReadOnly 是文件标签因为编码只读（要在上面放 encodingBar）：编码不能写回，或老编码编不回原样、选的编码解不通。
func encodingReadOnly(d *docs.Doc) bool {
	return d.IsFile() && !d.Hex && (!d.Enc.Writable() || d.Lossy || d.Broken)
}

// encodingBar 在编码只读的文件标签上面：说清楚为什么只读，"换编码…"按别的编码重新打开，解得通的可以转成 UTF-8（先问）。
func encodingBar(reopenWithEncoding func(d *docs.Doc, enc textenc.Encoding), convertUTF8 func(d *docs.Doc), d *docs.Doc) {
	warnBanner(read(func() string {
		switch {
		case d.Broken:
			return i18n.Tf("按 %s 解码有解不出来的字节，只读", d.Enc.Label())
		case d.Lossy:
			return i18n.Tf("按 %s 解码显示，有编回去和原来不一样的字节，只读", d.Enc.Label())
		case d.Enc != textenc.Unknown:
			return i18n.Tf("按 %s 解码显示，只读", d.Enc.Label())
		}
		return i18n.T("编码不明（不是 UTF-8），按原样显示、只读")
	}), func() {
		menuButton(linkButton(i18n.T("换编码…"), i18n.T("用别的编码重新打开")), func(m menu) { encodingChoices(reopenWithEncoding, m, d) })
		when(d.Convertible, func() {
			linkButton(i18n.T("转成 UTF-8…"), i18n.T("按 UTF-8 重写这个文件，之后可以编辑")).OnClick(func() { convertUTF8(d) })
		})
	})
}

// bigBar 是大文件（超过 8 MB，只读打开）标签上面淡淡的一条：说清楚关掉了哪些。
func bigBar(d *docs.Doc) {
	t := theme()
	msg := read(func() string {
		return i18n.Tf("大文件（%s），只读：不和 HEAD 对比，没有大纲、冲突检查和 blame", docs.HumanSize(d.Size))
	})
	docBanner(5, t.TextMuted.Alpha(0.08), iconLock, t.TextMuted, msg, t.TextMuted, nil)
}

// termTextBar 是终端输出标签上面的一条：几行、什么时候取的、只读，右边刷新（重新取那一格的内容）和复制全部。
func termTextBar(act app.TermMod, d *docs.Doc) {
	t := theme()
	msg := read(func() string {
		return i18n.Tn("终端输出的快照（%d 行，%s），只读", d.Lines, app.TermTextTaken(d).Format("15:04:05"))
	})
	docBanner(5, bannerFill(t), iconTerminal, t.TextMuted, msg, t.TextMuted, func() {
		gone := read(func() bool { return !act.CanRefreshTermText(d) })
		squareButton(iconRefresh, i18n.T("刷新"), func() string {
			if gone.Get() {
				return i18n.T("这个终端已经关了")
			}
			return i18n.T("重新取这一格终端现在的内容")
		}, toolSize, iconTool, gone.Get, func() { act.RefreshTermText(d) })
		squareButton(iconCopy, i18n.T("复制全部"), i18n.T("把这个标签里的全部内容复制到剪贴板"), toolSize, iconTool, nil, func() { act.CopyTermText(d) })
	})
}

// settingsDocBar 是设置文档（settings.json，app.OpenSettingsDoc）顶上的一行：⌘S 是套用设置，右边“恢复成现在的设置”。
func settingsDocBar(regenSettingsDoc func(d *docs.Doc), d *docs.Doc) {
	t := theme()
	docBanner(3, bannerFill(t), iconSettings, t.TextMuted,
		app.KeyHint("file.save", "这是 state.json 里的 settings；%s 保存即生效，不认识的键或值不对会报错不保存",
			"这是 state.json 里的 settings；保存即生效，不认识的键或值不对会报错不保存"), t.TextMuted, func() {
			linkButton(i18n.T("恢复成现在的设置"), i18n.T("内容换回现在的设置（这里没保存的改动先问）")).OnClick(func() { regenSettingsDoc(d) })
		})
}

// searchDocBar 是搜索编辑器（app.OpenSearchEditor）顶上的一行：怎么打开一处，"上下文 N 行"菜单，重新搜索。
func searchDocBar(act app.SearchMod, d *docs.Doc) {
	t := theme()
	running := read(func() bool { return app.SearchDocRunning(d) })
	docBanner(3, bannerFill(t), iconSearchDoc, t.TextMuted, i18n.T("双击、回车或 ⌘点一行，打开那个文件到那一行"), t.TextMuted, func() {
		remake(func() int { return app.SearchDocLines(d) }, func(n int) {
			menuButton(linkButton(i18n.Tn("上下文 %d 行", n), i18n.T("每处前后显示几行（之后开的搜索编辑器也用它）")), func(m menu) {
				for _, k := range app.SearchContexts {
					m.Item(i18n.Tn("%d 行", k)).Checked(k == n).Do(func() { act.SetSearchLines(d, k) })
				}
			})
		})
		wui.Show(running, func() { wui.Spinner() })
		squareButton(iconRefresh, i18n.T("重新搜索"), i18n.T("按这个标签的条件和范围再搜一遍，重写内容"), toolSize, iconTool, running.Get,
			func() { act.ResearchSearchDoc(d) })
	})
}

// searchDocKeys 给搜索编辑器加上 ⏎ 和双击：打开光标那一行指向的文件（双击等编辑器先把光标放到点的地方）。
func searchDocKeys(openSearchHit func(d *docs.Doc, offset int), d *docs.Doc, next func(ged.InputEvent) bool) func(ged.InputEvent) bool {
	h := hook()
	open := func() { openSearchHit(d, d.Caret()) }
	return func(ev ged.InputEvent) bool {
		switch {
		case ev.Kind == ged.InputKeyDown && ev.Key == wui.KeyEnter && ev.Mods == 0:
			open()
			return true
		case ev.Kind == ged.InputPointerDown && ev.Button == 0 && ev.Clicks == 2 && ev.Mods == 0:
			h.c.Post(h.act(open))
		}
		return next(ev)
	}
}

// replaceBar 是替换预览上面的一条：按当前搜索与替换生成、没有写盘，右边“替换这个文件（N 处）”（和结果右键一样不问，换完关掉预览）。
// 结果变了（重搜、排除了几处、改了替换词）就说预览旧了、替换灰掉，旁边“重新生成”。
func replaceBar(search *app.SearchState, act app.SearchMod, d *docs.Doc) {
	type state struct {
		stale, can bool
		n          int
	}
	t := theme()
	remake(func() state { return state{act.PreviewStale(d), search.CanReplace(), act.PreviewCount(d)} }, func(st state) {
		buttons := func() {
			if st.stale && st.can {
				iconAction(iconRefresh, i18n.T("重新生成"), i18n.T("按现在的搜索结果和替换词再生成这个预览"), nil, style.Transparent, func() { act.RegenPreview(d) })
			}
			why := ""
			switch {
			case st.stale:
				why = i18n.T("搜索结果变了，这个预览是旧的")
			case st.n == 0:
				why = i18n.T("没有要替换的")
			}
			iconAction(iconReplace, i18n.Tf("替换这个文件（%d 处）", st.n),
				i18n.T("换掉这个文件里没排除的几处（开着的改编辑器里的，没开的直接写盘），换完关掉预览"), func() string { return why }, t.Accent, func() { act.ReplaceFromPreview(d) })
		}
		if st.stale {
			warnBanner(i18n.T("搜索结果变了，这个预览是旧的"), buttons)
			return
		}
		docBanner(5, bannerFill(t), iconReplace, t.TextMuted, i18n.T("按当前搜索与替换生成，没有写盘"), t.Text, buttons)
	})
}
