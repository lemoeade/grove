package ui

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/text"
)

// 补全列表的筛选和按键：光标前打了什么、哪些项对得上、列表开着时哪些键归它。画在 edpopup.go、lspcompl.go。

// edComplete 在光标处要补全（敲字时 explicit 是 false，⌃Space 是 true）：词、片段和服务器的由 complete（langclient.Mod.Complete）给。
func edComplete(complete func(d *docs.Doc, req text.CompletionRequest), d *docs.Doc, explicit bool) {
	if !d.IsFile() || !edWritable(d) || len(d.Selections()) > 1 {
		return
	}
	cur := d.Caret()
	p := d.Buf.Pos(cur)
	line := d.Buf.Line(p.Line)
	start := p.Col
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:start])
		if !isWordRune(r) {
			break
		}
		start -= n
	}
	complete(d, text.CompletionRequest{Offset: cur, Prefix: line[start:p.Col], Version: d.Buf.Version(), Explicit: explicit})
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func isWordText(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isWordRune(r) {
			return false
		}
	}
	return true
}

// edComplKey 是补全列表开着时编辑器先接的键：↑ ↓ 选、回车 / Tab 接受（accept）、Esc 关（cancel 告诉语言服务器）。
// 列表关着（pop.Compl 为 nil）时键都归编辑器。
func edComplKey(pop *langclient.Popups, list []text.Completion, ev ged.InputEvent, accept func(text.Completion), cancel func()) bool {
	cl := pop.Compl
	if cl == nil || len(list) == 0 || ev.Kind != ged.InputKeyDown || ev.Mods&(wui.Super|wui.Ctrl|wui.Alt) != 0 {
		return false
	}
	switch ev.Key {
	case wui.KeyDown:
		cl.Step(1, len(list))
		return true
	case wui.KeyUp:
		cl.Step(-1, len(list))
		return true
	case wui.KeyEnter, wui.KeyTab:
		if ev.Mods == 0 {
			accept(list[min(cl.Sel, len(list)-1)])
			return true
		}
	case wui.KeyEscape:
		pop.CloseCompl()
		cancel()
		return true
	}
	return false
}

// edCompletions 是补全列表这一帧给的项：按光标前打的字筛（字按顺序出现、不分大小写，开头对得上的在前）。
// 光标出了那个词、换了行、多光标、筛完没了，列表关掉。
func edCompletions(d *docs.Doc) []text.Completion {
	pop := langclient.PopupsOf(d)
	cl := pop.Compl
	if cl == nil {
		return nil
	}
	cur, n := d.Caret(), d.Buf.Len()
	if cur < cl.Start || cl.Start > n || len(d.Selections()) > 1 || d.Buf.Pos(cur).Line != d.Buf.Pos(cl.Start).Line {
		pop.CloseCompl()
		return nil
	}
	m := &edViewOf(d).compl
	if k := (complKey{of: cl, ver: d.Buf.Version(), caret: cur}); m.key != k {
		m.key, m.list = k, cl.Items
		if typed := edTyped(d); typed != "" {
			m.list = complFilter(cl.Items, typed)
		}
	}
	if len(m.list) == 0 {
		pop.CloseCompl()
		return nil
	}
	cl.Clamp(len(m.list))
	return m.list
}

// edTyped 是补全的词在光标前已经打了的字；列表没开、光标到了词前面是空的。
func edTyped(d *docs.Doc) string {
	cl, cur := langclient.PopupsOf(d).Compl, d.Caret()
	if cl == nil || cur <= cl.Start {
		return ""
	}
	return d.Buf.Slice(cl.Start, cur)
}

// complMemo 是补全列表上次筛好的项：列表、文字、光标都没变就还是它（一次按键里要问好几回）。
type complMemo struct {
	key  complKey
	list []text.Completion
}

type complKey struct {
	of    *docs.Completions
	ver   uint64
	caret int
}

// complFilter 是 items 里对得上 typed 的：开头对得上的在前，字按顺序出现的在后，各自保持原来的先后。
func complFilter(items []text.Completion, typed string) []text.Completion {
	typed = strings.ToLower(typed)
	var head, rest []text.Completion
	for _, it := range items {
		key := strings.ToLower(cmp.Or(it.FilterText, it.Label))
		switch {
		case strings.HasPrefix(key, typed):
			head = append(head, it)
		case subsequence(key, typed):
			rest = append(rest, it)
		}
	}
	return append(head, rest...)
}

// subsequence 是 q 的字按顺序出现在 w 里（两个都已经是小写）。
func subsequence(w, q string) bool {
	for _, c := range q {
		i := strings.IndexRune(w, c)
		if i < 0 {
			return false
		}
		w = w[i+utf8.RuneLen(c):]
	}
	return true
}

// complHits 是名字 label 里对得上 typed 的字（每个字的字节位置）：连着出现的先算，没有就照 subsequence 一个个往后找。
// 按别的字（FilterText）筛出来的，名字里可能凑不齐，那就不标。
func complHits(label, typed string) []int {
	if typed == "" {
		return nil
	}
	at := make([]int, 0, len(label)) // 每个字从哪起
	lower := make([]rune, 0, len(label))
	for i, r := range label {
		at, lower = append(at, i), append(lower, unicode.ToLower(r))
	}
	q := []rune(strings.ToLower(typed))
	for i := 0; i+len(q) <= len(lower); i++ {
		if slices.Equal(lower[i:i+len(q)], q) {
			return at[i : i+len(q)]
		}
	}
	hits := make([]int, 0, len(q))
	for i := 0; i < len(lower) && len(hits) < len(q); i++ {
		if lower[i] == q[len(hits)] {
			hits = append(hits, at[i])
		}
	}
	if len(hits) < len(q) {
		return nil
	}
	return hits
}

// completionMark 是补全项前面的小记号：片段是 {}，别的（词、符号）是 ab。
func completionMark(k text.CompletionKind) string {
	if k == text.CompletionSnippet {
		return "{}"
	}
	return "ab"
}
