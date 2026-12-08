package ged

import (
	"fmt"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// benchGoLines 生成 n 行较真实的 Go 代码（含缩进、注释、字符串、括号与标识符）。
func benchGoLines(n int) []string {
	lines := make([]string, 0, n)
	lines = append(lines, "package bench", "", "import \"fmt\"", "")
	for fn := 0; len(lines) < n; fn++ {
		block := []string{
			fmt.Sprintf("// processItem%d handles item transformation and validation.", fn),
			fmt.Sprintf("func processItem%d(value int, label string) (int, error) {", fn),
			"\tif value < 0 {",
			"\t\treturn 0, fmt.Errorf(\"invalid value %d for %s\", value, label)",
			"\t}",
			"\ttotal := value * 2",
			"\tfor i := 0; i < 10; i++ {",
			"\t\t// accumulate weighted value",
			"\t\ttotal += (value + i) * (i + 1)",
			"\t\tif total > 1000 && label != \"\" {",
			"\t\t\tvalue = total - i",
			"\t\t}",
			"\t}",
			"\treturn total + value, nil",
			"}",
			"",
		}
		for _, l := range block {
			if len(lines) >= n {
				break
			}
			lines = append(lines, l)
		}
	}
	return lines
}

// benchType50k 是 50,000 行 Go 文件中间单字符编辑（不换行 / 自动换行共用）。
func benchType50k(b *testing.B, wrap bool) {
	prevVerify := verifySplice
	verifySplice = false
	defer func() { verifySplice = prevVerify }()

	const totalLines = 50000
	const editLine = 25000
	src := strings.Join(benchGoLines(totalLines), "\n")
	buf := text.NewBuffer(src)
	lang := editor.LanguageFor("main.go")
	th := DefaultTheme(wui.LightTheme())
	d := NewEditor()
	d.SetBuffer(buf, lang)
	st := Style{
		Code:     th,
		Font:     wui.Font{Family: "monospace", Size: 13},
		Buf:      buf,
		Wrap:     wrap,
		Guides:   true,
		Minimap:  true,
		Brackets: []wui.Color{th.Added, th.Modified, th.Deleted},
	}
	const w, h = 900, 600
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(w).Height(h).Children(func() { View(c, "ed", d, st) })
	}, w, h)
	d.focus = true
	d.PlaceCaret(editLine, min(10, len(d.lines[1][editLine])))
	// 预热整篇分词与排版，使基准测到稳态下修改中段行的真实增量路径。
	d.stateAt(1, totalLines-1)
	tt.Frame()
	tt.Frame()
	if wrap {
		d.wrap.etop(1)
	}
	g := d.geomNow(&st)
	evType := wui.InputEvent{Kind: wui.InputText, Text: "a"}

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		if i&1 == 0 {
			d.editInput(evType, g, &st)
		} else {
			d.exec(editor.Backspace, d.sel.b, g, &st)
		}
		d.SetBuffer(buf, lang)
		tt.Frame()
		i++
	}
}

func BenchmarkType50kEditor(b *testing.B)     { benchType50k(b, false) }
func BenchmarkType50kEditorWrap(b *testing.B) { benchType50k(b, true) }

func BenchmarkShapeWideLine(b *testing.B) {
	// 构造 5,000 字节的 Go 代码行（含标识符、运算符、逗号与括号）。
	var sb strings.Builder
	sb.WriteString("\tresult := ")
	for i := 0; sb.Len() < 5000; i++ {
		if i > 0 {
			sb.WriteString(" + ")
		}
		fmt.Fprintf(&sb, "computeValue%03d(alpha_%d, beta_%d)", i, i, i+1)
	}
	wideLine := sb.String()
	buf := text.NewBuffer(wideLine)
	lang := editor.LanguageFor("main.go")
	th := DefaultTheme(wui.LightTheme())
	d := NewEditor()
	d.SetBuffer(buf, lang)
	st := Style{
		Code:     th,
		Font:     wui.Font{Family: "monospace", Size: 13},
		Buf:      buf,
		Brackets: []wui.Color{th.Added, th.Modified, th.Deleted},
	}
	d.cache.restyle(&st)
	d.stateAt(1, 0)
	midPos := pos{0, 2000}

	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for b.Loop() {
		d.cache.reset()
		l := d.cache.line(1, 0, &st)
		u := l.u16At(2000)
		sink += l.byteAt(u)
		w := d.wordAt(1, midPos)
		wl := d.wordLeft(midPos)
		wr := d.wordRight(midPos)
		sink += w.b.off + wl.off + wr.off
	}
	_ = sink
}

func BenchmarkPaint20kEditor(b *testing.B) {
	const totalLines = 20000
	const viewLine = 10000
	lines := benchGoLines(totalLines)
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	lang := editor.LanguageFor("main.go")
	th := DefaultTheme(wui.LightTheme())
	d := NewEditor()
	d.SetBuffer(buf, lang)

	// 构造覆盖全文件的诊断、行尾 blame 注释与 Git 改动标记（刻意含乱序以检验缓存效果）。
	squiggles := make([]Squiggle, 0, 64)
	notes := make([]Note, 0, 64)
	changes := make([]Change, 0, 64)
	for i := 0; i < 64; i++ {
		ln := viewLine - 20 + i*2
		if ln >= 0 && ln < totalLines {
			squiggles = append(squiggles, Squiggle{
				Range: Range{AL: ln, AO: 2, BL: ln, BO: min(12, len(lines[ln]))},
				Color: th.Warning,
			})
			notes = append(notes, Note{Line: ln, Text: "   alice, 2 days ago · refactor"})
			kind := ChangeModified
			if i%3 == 0 {
				kind = ChangeAdded
			} else if i%3 == 2 {
				kind = ChangeDeleted
			}
			end := ln + 1
			if kind == ChangeDeleted {
				end = ln
			}
			changes = append(changes, Change{Start: ln, End: end, Kind: kind})
		}
	}
	// 故意交换头尾两条，验证乱序输入不会每帧重排分配。
	if len(squiggles) > 1 {
		squiggles[0], squiggles[len(squiggles)-1] = squiggles[len(squiggles)-1], squiggles[0]
	}
	if len(notes) > 1 {
		notes[0], notes[len(notes)-1] = notes[len(notes)-1], notes[0]
	}

	st := Style{
		Code:      th,
		Font:      wui.Font{Family: "monospace", Size: 13},
		Buf:       buf,
		Minimap:   true,
		Guides:    true,
		Brackets:  []wui.Color{th.Added, th.Modified, th.Deleted},
		Squiggles: squiggles,
		Notes:     notes,
		NoteColor: th.LineNumber,
		Changes:   changes,
		Sticky: func(side int, rowLine func(k int) int, max int) []int {
			top := rowLine(0)
			if top < 3 {
				return nil
			}
			return []int{0, maxInt(1, top-16), maxInt(2, top-4)}
		},
		StickyShadow: th.LineNumber,
	}
	const w, h = 1000, 640
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(w).Height(h).Children(func() { View(c, "ed", d, st) })
	}, w, h)
	d.focus = true
	d.stateAt(1, totalLines-1)
	// 选中当前可见行里的 "value" 触发全屏同词高亮。
	selLine := viewLine + 2
	for selLine < totalLines && !strings.Contains(lines[selLine], "value") {
		selLine++
	}
	idx := strings.Index(lines[selLine], "value")
	d.Select(1, selLine, idx, selLine, idx+len("value"))
	d.Viewport().ScrollToLine(viewLine)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.SetBuffer(buf, lang)
		tt.Frame()
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func BenchmarkPaint20kSideBySideDiff(b *testing.B) {
	const totalLines = 20000
	oldLines := benchGoLines(totalLines)
	newLines := make([]string, 0, totalLines+200)
	// 每隔 200 行造一处改动（含 Changed 词级差异、Added/Deleted 造成的斜线填充块），中间留出大段 Fold 条。
	for i := 0; i < len(oldLines); i++ {
		blockPos := i % 200
		switch {
		case blockPos == 10 || blockPos == 11:
			newLines = append(newLines, strings.Replace(oldLines[i], "value", "amount", 1))
		case blockPos >= 12 && blockPos < 18:
			// 删除 6 行：新的一边形成连续 6 行斜线填充
			continue
		case blockPos == 18:
			newLines = append(newLines, oldLines[i])
			for k := range 8 {
				newLines = append(newLines, fmt.Sprintf("\taddedMetric%d := total + %d // new line", k, k))
			}
		default:
			newLines = append(newLines, oldLines[i])
		}
	}
	oldBuf := text.NewBuffer(strings.Join(oldLines, "\n"))
	newBuf := text.NewBuffer(strings.Join(newLines, "\n"))
	lang := editor.LanguageFor("main.go")
	th := DefaultTheme(wui.LightTheme())
	d := NewDiff()
	d.SetBuffers(oldBuf, newBuf, lang)
	d.stateAt(0, len(oldLines)-1)
	d.stateAt(1, len(newLines)-1)

	st := Style{
		Code:        th,
		Font:        wui.Font{Family: "monospace", Size: 13},
		UIFont:      wui.Font{Family: "sans-serif", Size: 12},
		AddedLine:   th.Added.Alpha(0.15),
		DeletedLine: th.Deleted.Alpha(0.15),
		AddedWord:   th.Added.Alpha(0.35),
		DeletedWord: th.Deleted.Alpha(0.35),
		AddedMark:   th.Added,
		DeletedMark: th.Deleted,
		Filler:      th.LineNumber.Alpha(0.2),
		FoldBack:    th.ActiveLine,
		FoldText:    th.LineNumber,
		FoldHover:   th.Selection,
		Divider:     th.IndentGuide,
		Ruler:       th.ActiveLine,
		FoldLabel:   func(n int) string { return fmt.Sprintf("%d unmodified lines", n) },
		FoldScope:   func(old int) (string, string) { return "fn", "func processItem()" },
	}
	const w, h = 1200, 700
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(w).Height(h).Children(func() { View(c, "diff", d, st) })
	}, w, h)
	// 滚到中间一处 hunk 附近，同时看见 Fold 条、Changed 词级差异和连续斜线填充行。
	if len(d.Hunks()) > 10 {
		d.HunkNav().GoTo(len(d.Hunks()) / 2)
	}
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.SetBuffers(oldBuf, newBuf, lang)
		tt.Frame()
	}
}

// BenchmarkType20kDiff 是在 2 万行、每 200 行一处改动的并排 Diff 里打一个字到画出来。
func BenchmarkType20kDiff(b *testing.B) {
	old := benchGoLines(20000)
	new := append([]string(nil), old...)
	for i := 10; i < len(new); i += 200 {
		new[i] += " // changed"
	}
	oldBuf, buf := text.NewBuffer(strings.Join(old, "\n")), text.NewBuffer(strings.Join(new, "\n"))
	lang := editor.LanguageFor("main.go")
	d := NewDiff()
	d.SetBuffers(oldBuf, buf, lang)
	st := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Guides: true}
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(1200).Height(600).Children(func() { View(c, "diff", d, st) })
	}, 1200, 600)
	d.focus = true
	d.PlaceCaret(10000, 0)
	d.stateAt(1, len(new)-1)
	tt.Frame()
	tt.Frame()
	g := d.geomNow(&st)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if i&1 == 0 {
			d.editInput(wui.InputEvent{Kind: wui.InputText, Text: "a"}, g, &st)
		} else {
			d.exec(editor.Backspace, d.sel.b, g, &st)
		}
		d.SetBuffers(oldBuf, buf, lang)
		tt.Frame()
	}
}
