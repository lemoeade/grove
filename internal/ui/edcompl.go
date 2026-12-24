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

// edComplKey 是补全列表开着时编辑器先接的键：↑ ↓ 选、PageUp / PageDown 翻一页（page 是露着几行）、回车 / Tab 接受（accept）、
// Esc 关（cancel 告诉语言服务器）。列表关着（pop.Compl 为 nil）时键都归编辑器。
func edComplKey(pop *langclient.Popups, list []text.Completion, page int, ev ged.InputEvent, accept func(text.Completion), cancel func()) bool {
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
	case wui.KeyPageDown:
		cl.Page(page, len(list))
		return true
	case wui.KeyPageUp:
		cl.Page(-page, len(list))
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

// edCompletions 是补全列表这一帧给的项：按光标前打的字筛，对得好的在前（complFilter）。又打了字，选中回到第一项；
// 字没动、只是候选换了一批（语言服务器回来了），用户挪到的那一项还选着。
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
		was, list := m.key, m.list
		typed := edTyped(d)
		m.key, m.list = k, complFilter(cl.Items, typed, cl.Extra)
		m.rows = make([]complRow, len(m.list))
		for i, it := range m.list {
			m.rows[i] = complRow{i: i, it: it, typed: typed}
		}
		switch {
		case was.of == nil || was.of.Start != cl.Start:
		case was.ver != k.ver || was.caret != k.caret:
			if was.of == cl {
				cl.Pick(0)
			}
		case was.of.Sel > 0 && was.of.Sel < len(list):
			cl.Pick(max(0, slices.Index(m.list, list[was.of.Sel])))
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
	rows []complRow // list 的每一项在界面上的那一行
}

type complKey struct {
	of    *docs.Completions
	ver   uint64
	caret int
}

// complFilter 是 items 里对得上 typed 的，分四档，每档里保持原来的先后：开头连大小写都对得上的、开头对得上的、里面某个词
// （驼峰、下划线隔开的）开头对得上的、只是字按顺序出现的。最后 extra 项是垫在语言服务器给的后面的词，大小写对上了也只算第二档：
// 在 Go 里打 fmt.pr 要的是 Println，不是文件里哪儿写过的 print。typed 空着时原样给回。
func complFilter(items []text.Completion, typed string, extra int) []text.Completion {
	if typed == "" {
		return items
	}
	low := strings.ToLower(typed)
	var tiers [4][]text.Completion
	for i, it := range items {
		key := cmp.Or(it.FilterText, it.Label)
		tier := 3
		switch {
		case foldPrefix(key, low):
			tier = 1
			if i < len(items)-extra && strings.HasPrefix(key, typed) {
				tier = 0
			}
		case wordPrefix(key, low):
			tier = 2
		case !subsequence(key, low):
			continue
		}
		tiers[tier] = append(tiers[tier], it)
	}
	return slices.Concat(tiers[:]...)
}

// foldPrefix 是 w 不分大小写以 q 开头（q 已经是小写）。
func foldPrefix(w, q string) bool {
	for _, c := range q {
		r, n := utf8.DecodeRuneInString(w)
		if n == 0 || unicode.ToLower(r) != c {
			return false
		}
		w = w[n:]
	}
	return true
}

// wordPrefix 是 w 里第一个词以后的某个词以 q 开头（q 已经是小写）。
func wordPrefix(w, q string) bool {
	for i := range w {
		if i > 0 && wordStarts(w, i) && foldPrefix(w[i:], q) {
			return true
		}
	}
	return false
}

// wordStarts 是名字 w 的第 i 个字节（i > 0）起了一个新的词：getContext 的 C、snake_case 的 c、HTTPServer 的 S（后面是小写）。
func wordStarts(w string, i int) bool {
	prev, _ := utf8.DecodeLastRuneInString(w[:i])
	r, n := utf8.DecodeRuneInString(w[i:])
	switch {
	case !isWordRune(r) || r == '_':
		return false
	case !isWordRune(prev) || prev == '_':
		return true
	case !unicode.IsUpper(r):
		return false
	case !unicode.IsUpper(prev):
		return true
	}
	next, _ := utf8.DecodeRuneInString(w[i+n:])
	return unicode.IsLower(next)
}

// subsequence 是 q 的字按顺序出现在 w 里，不分大小写（q 已经是小写）。
func subsequence(w, q string) bool {
	for _, r := range w {
		if q == "" {
			return true
		}
		if c, n := utf8.DecodeRuneInString(q); unicode.ToLower(r) == c {
			q = q[n:]
		}
	}
	return q == ""
}

// complHits 是名字 label 里对得上 typed 的字（每个字的字节位置）：连着出现的先算（有几处时要在词的开头的那处），
// 没有就照 subsequence 一个个往后找。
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
	q, run := []rune(strings.ToLower(typed)), -1
	for i := 0; i+len(q) <= len(lower); i++ {
		if !slices.Equal(lower[i:i+len(q)], q) {
			continue
		}
		if i == 0 || wordStarts(label, at[i]) {
			return at[i : i+len(q)]
		}
		if run < 0 {
			run = i
		}
	}
	if run >= 0 {
		return at[run : run+len(q)]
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
