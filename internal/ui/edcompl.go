package ui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/text"
)

// 补全列表的筛选和按键：光标前打了什么、哪些项对得上、列表开着时哪些键归它。画在 edpopup.go、lspcompl.go。

// edComplete 在光标处要补全（敲字时 explicit 是 false，⌃Space 是 true）：词、片段由 App 给（a.Complete → d.ShowCompletions）。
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
func edComplKey(pop *app.Popups, list []text.Completion, ev ged.InputEvent, accept func(text.Completion), cancel func()) bool {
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
	pop := app.PopupsOf(d)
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
	if k := (complKey{of: cl, ver: d.Buf.Version(), caret: cur, items: len(cl.Items)}); m.key != k {
		m.key, m.list = k, cl.Items
		if cur > cl.Start {
			m.list = complFilter(cl.Items, d.Buf.Slice(cl.Start, cur))
		}
	}
	if len(m.list) == 0 {
		pop.CloseCompl()
		return nil
	}
	cl.Clamp(len(m.list))
	return m.list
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
	items int
}

// complFilter 是 items 里对得上 typed 的：开头对得上的在前，字按顺序出现的在后，各自保持原来的先后。
func complFilter(items []text.Completion, typed string) []text.Completion {
	ascii := complIsASCII(typed)
	if !ascii {
		typed = strings.ToLower(typed)
	}
	// 一次分配：开头对得上的从前往后放，别的从后往前放，最后把后一半倒过来
	out := make([]text.Completion, len(items))
	head, tail := 0, len(items)
	for _, it := range items {
		key := it.FilterText
		if key == "" {
			key = it.Label
		}
		switch {
		case complHasPrefixFold(key, typed, ascii):
			out[head] = it
			head++
		case complSubseqFold(key, typed, ascii):
			tail--
			out[tail] = it
		}
	}
	rest := out[tail:]
	slices.Reverse(rest)
	return append(out[:head], rest...)
}

func complIsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func complASCIILower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// complHasPrefixFold 忽略大小写判断 key 是否以 q 开头（ASCII 快路径零分配，含非 ASCII 时退回 strings.ToLower）。
func complHasPrefixFold(key, q string, asciiQ bool) bool {
	if !asciiQ {
		return strings.HasPrefix(strings.ToLower(key), q)
	}
	if len(key) < len(q) {
		return false
	}
	for i := 0; i < len(q); i++ {
		c := key[i]
		if c >= utf8.RuneSelf {
			return strings.HasPrefix(strings.ToLower(key), strings.ToLower(q))
		}
		if c != q[i] && complASCIILower(c) != complASCIILower(q[i]) {
			return false
		}
	}
	return true
}

// complSubseqFold 忽略大小写判断 q 的字符是否按顺序出现在 key 里（ASCII 快路径零分配）。
func complSubseqFold(key, q string, asciiQ bool) bool {
	if !asciiQ {
		return subsequence(strings.ToLower(key), q)
	}
	if len(q) == 0 {
		return true
	}
	qi := 0
	want := complASCIILower(q[0])
	var mask byte
	if want >= 'a' && want <= 'z' {
		mask = 0x20
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c >= utf8.RuneSelf {
			return subsequence(strings.ToLower(key[i:]), strings.ToLower(q[qi:]))
		}
		if (c | mask) == want {
			qi++
			if qi == len(q) {
				return true
			}
			want = complASCIILower(q[qi])
			if want >= 'a' && want <= 'z' {
				mask = 0x20
			} else {
				mask = 0
			}
		}
	}
	return false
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

// completionMark 是补全项前面的小记号：片段是 {}，别的（词、符号）是 ab。
func completionMark(k text.CompletionKind) string {
	if k == text.CompletionSnippet {
		return "{}"
	}
	return "ab"
}
