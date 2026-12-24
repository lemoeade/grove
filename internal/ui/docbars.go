package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/textenc"
)

// 标签内容上面的几种提示条：冲突、编码、大文件、终端输出、设置、搜索结果、替换预览。

// saveBars 是源码和预览都有的两条：磁盘上被改过、编码只读。
func (m *area) saveBars(d *docs.Doc) {
	when(func() bool { return d.Conflict }, func() { m.conflictBar(d) })
	when(func() bool { return encodingReadOnly(d) }, func() { m.encodingBar(d) })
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
			noticeBar(barNote, iconInfo, i18n.T("文件较大，不和 HEAD 对比"), nil)
		}
	})
	m.kindBar(d)
}

// conflictBar 在文件被别处改过、这里也改了时显示：重读丢掉这里的，或留着这里的。
func (m *area) conflictBar(d *docs.Doc) {
	noticeBar(barAlert, iconAlert, i18n.T("这个文件在磁盘上被改过了，这里的改动还没保存"), func() {
		linkButton(i18n.T("重新读取"), i18n.T("丢掉这里的改动，读磁盘上的")).OnClick(func() { m.ed.Reload(d) })
		linkButton(i18n.T("保留我的"), i18n.T("下次保存直接覆盖磁盘上的")).OnClick(func() { m.ed.KeepMine(d) })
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
			m.conflictBar(f)
		}
	})
}

// encodingReadOnly 是文件标签因为编码只读（要在上面放 encodingBar）：编码不能写回，或老编码编不回原样、选的编码解不通。
func encodingReadOnly(d *docs.Doc) bool {
	return d.IsFile() && !d.Hex && (!d.Enc.Writable() || d.Lossy || d.Broken)
}

// encodingBar 在编码只读的文件标签上面：说清楚为什么只读，"换编码…"按别的编码重新打开，解得通的可以转成 UTF-8（先问）。
func (m *area) encodingBar(d *docs.Doc) {
	noticeBar(barNote, iconAlert, read(func() string {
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
		menuButton(linkButton(i18n.T("换编码…"), i18n.T("用别的编码重新打开")), func(mn menu) { encodingChoices(m.ed, mn, d) })
		when(d.Convertible, func() {
			linkButton(i18n.T("转成 UTF-8…"), i18n.T("按 UTF-8 重写这个文件，之后可以编辑")).OnClick(func() { m.ed.ConvertUTF8(d) })
		})
	})
}

// bigBar 是大文件（超过 8 MB，只读打开）标签上面淡淡的一条：说清楚关掉了哪些。
func bigBar(d *docs.Doc) {
	msg := read(func() string {
		return i18n.Tf("大文件（%s），只读：不和 HEAD 对比，没有大纲、冲突检查和 blame", docs.HumanSize(d.Size))
	})
	noticeBar(barNote, iconLock, msg, nil)
}

// termTextBar 是终端输出标签上面的一条：几行、什么时候取的、只读，右边刷新（重新取那一格的内容）和复制全部。
func termTextBar(act app.TermMod, d *docs.Doc) {
	msg := read(func() string {
		return i18n.Tn("终端输出的快照（%d 行，%s），只读", d.Lines, app.TermTextTaken(d).Format("15:04:05"))
	})
	noticeBar(barNote, iconTerminal, msg, func() {
		linkAction(i18n.T("刷新"), i18n.T("重新取这一格终端现在的内容"), func() string {
			if !act.CanRefreshTermText(d) {
				return i18n.T("这个终端已经关了")
			}
			return ""
		}, func() { act.RefreshTermText(d) })
		linkAction(i18n.T("复制全部"), i18n.T("把这个标签里的全部内容复制到剪贴板"), nil, func() { act.CopyTermText(d) })
	})
}

// settingsDocBar 是设置文档（settings.json，app.OpenSettingsDoc）顶上的一行：⌘S 是套用设置，右边“恢复成现在的设置”。
func settingsDocBar(regenSettingsDoc func(d *docs.Doc), d *docs.Doc) {
	noticeBar(barNote, iconSettings,
		app.KeyHint("file.save", "这是 state.json 里的 settings；%s 保存即生效，不认识的键或值不对会报错不保存",
			"这是 state.json 里的 settings；保存即生效，不认识的键或值不对会报错不保存"), func() {
			linkButton(i18n.T("恢复成现在的设置"), i18n.T("内容换回现在的设置（这里没保存的改动先问）")).OnClick(func() { regenSettingsDoc(d) })
		})
}

// searchDocBar 是搜索编辑器（app.OpenSearchEditor）顶上的一行：怎么打开一处，"上下文 N 行"菜单，重新搜索。
func searchDocBar(act app.SearchMod, d *docs.Doc) {
	running := read(func() bool { return app.SearchDocRunning(d) })
	noticeBar(barNote, iconSearchDoc, i18n.T("双击、回车或 ⌘点一行，打开那个文件到那一行"), func() {
		remake(func() int { return app.SearchDocLines(d) }, func(n int) {
			menuButton(linkButton(i18n.Tn("上下文 %d 行", n), i18n.T("每处前后显示几行（之后开的搜索编辑器也用它）")), func(m menu) {
				for _, k := range app.SearchContexts {
					m.Item(i18n.Tn("%d 行", k)).Checked(k == n).Do(func() { act.SetSearchLines(d, k) })
				}
			})
		})
		wui.Show(running, func() { spinner(iconRow) })
		linkAction(i18n.T("重新搜索"), i18n.T("按这个标签的条件和范围再搜一遍，重写内容"), func() string {
			switch by := app.SearchDocGiven(d); {
			case running.Get():
				return i18n.T("等搜索完成")
			case by != "":
				return i18n.Tf("这里列的是 %s 给的，不是搜出来的：在文件里再找一次", by)
			}
			return ""
		}, func() { act.ResearchSearchDoc(d) })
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

// replaceBar 是替换预览上面的一条：有得换的文件里的第几个，↑ ↓ 换到别的，右边“换掉这个文件里的 N 处”（和结果右键一样不问，
// 换完接着是下一个文件）。结果、替换词变了预览自己跟着变；这个文件里没有要换的了就说一声。
func replaceBar(search *app.SearchState, act app.SearchMod, d *docs.Doc) {
	type state struct {
		n, at, files int
		can          bool
	}
	remake(func() state {
		n, at, files := act.PreviewPlace(d)
		return state{n, at, files, search.CanReplace()}
	}, func(st state) {
		text := i18n.T("这个文件里没有要换的了")
		if st.n > 0 {
			text = i18n.Tf("第 %d 个文件，共 %d 个", st.at, st.files)
		}
		noticeBar(barNote, iconReplace, text, func() {
			if st.files > 0 {
				off := func() bool { return !st.can || st.files == 1 && st.at == 1 }
				toolButton(iconChevronUp, i18n.T("上一个文件的预览"), off, func() { act.PreviewStep(d, -1) })
				toolButton(iconChevron, i18n.T("下一个文件的预览"), off, func() { act.PreviewStep(d, 1) })
			}
			if st.n == 0 {
				return
			}
			why := ""
			if !st.can {
				why = i18n.T("等搜索完成")
			}
			bannerButton(i18n.Tf("换掉这个文件里的 %d 处", st.n), i18n.T("换掉这个文件里没排除的几处（开着的改编辑器里的，没开的直接写盘），接着看下一个文件"),
				func() string { return why }, true, func() { act.ReplaceFromPreview(d) })
		})
	})
}
