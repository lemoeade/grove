// Package words 说编辑器里一个词从哪到哪：⌥← / ⌥→、双击、按词删都问它。连着的字母、数字、下划线是一个词，连着的标点是一个词
// （`});`、`:=`），连着的空白是一个词；中日韩的字按系统的分词（macOS 的 CFStringTokenizer），别的系统上一个字一个词。
// Diff 里标改了哪几个字的分法是另一套（linediff.Tokens：标点、汉字都一个字一个词），那边要的是标得细，不是走得远。
package words

import (
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/linediff"
)

// kind 是一个字归哪类：同一类连着的是一个词。
type kind int

const (
	single kind = iota // 自己就是一个词：emoji 这些
	name               // 字母、数字、下划线
	blank
	punct
	east // 中日韩的字：连着的一串再交给系统分
)

func kindAt(s string, at int) kind {
	switch linediff.Class(s, at) {
	case 1:
		return name
	case 2:
		return blank
	}
	r, _ := utf8.DecodeRuneInString(s[at:])
	switch {
	case unicode.IsLetter(r):
		return east
	case unicode.IsPunct(r), unicode.In(r, unicode.Sm, unicode.Sc, unicode.Sk):
		return punct
	}
	return single
}

// eastMax 是中日韩的一串字最多往两边看几个字节：没有标点的一大段（压成一行的文章）里只分光标旁边的。
const eastMax = 600

// At 是 s 里 at 处（要在一个字的开头，at < len(s)）的那个词 [from, to)。
func At(s string, at int) (from, to int) {
	k := kindAt(s, at)
	from, to = at, linediff.CharEnd(s, at)
	if k == single {
		return from, to
	}
	lo, hi := 0, len(s)
	if k == east {
		lo, hi = at-eastMax, at+eastMax
	}
	for from > max(lo, 0) {
		p := linediff.CharStart(s, from)
		if kindAt(s, p) != k {
			break
		}
		from = p
	}
	for to < min(hi, len(s)) && kindAt(s, to) == k {
		to = linediff.CharEnd(s, to)
	}
	if k != east {
		return from, to
	}
	base := from
	for _, n := range cut(s[from:to]) {
		if at < base+n {
			return base, base + n
		}
		base += n
	}
	return at, linediff.CharEnd(s, at)
}

// Start 是 s 里在 end 结束的那个词从哪起（end > 0）；End 是从 at 起（或者 at 在它中间）的那个词到哪（at < len(s)）。
func Start(s string, end int) int {
	from, _ := At(s, linediff.CharStart(s, end))
	return from
}

func End(s string, at int) int {
	_, to := At(s, at)
	return to
}

// Named 是 s 的 at 处是名字里的字或者中日韩的字，不是标点、空白。
func Named(s string, at int) bool {
	k := kindAt(s, at)
	return k == name || k == east
}

// Whole 是 s[a:b] 两头都断在词的边上：外面挨着的字和里面的不连成一个名字、一串标点。中日韩的字旁边总算断开：
// 系统在不同的句子里分的词不一样，照它的算会漏掉看着一样的词。
func Whole(s string, a, b int) bool {
	joined := func(at int) bool {
		if at <= 0 || at >= len(s) {
			return false
		}
		k := kindAt(s, at)
		return (k == name || k == punct) && k == kindAt(s, linediff.CharStart(s, at))
	}
	return a < b && !joined(a) && !joined(b)
}

// PartStart、PartEnd 同 Start、End，走的是一个名字里的一段：getUserName_byId 是 get、User、Name、_by、Id。不是名字的照整个词走。
func PartStart(s string, end int) int {
	from := Start(s, end)
	if kindAt(s, from) != name {
		return from
	}
	for p := linediff.CharStart(s, end); p > from; p = linediff.CharStart(s, p) {
		if partAt(s, p) {
			return p
		}
	}
	return from
}

func PartEnd(s string, at int) int {
	to := End(s, at)
	if kindAt(s, at) != name {
		return to
	}
	for p := linediff.CharEnd(s, at); p < to; p = linediff.CharEnd(s, p) {
		if partAt(s, p) {
			return p
		}
	}
	return to
}

// partAt 是名字里的 at 处起了新的一段：驼峰，或者一串下划线的头一个（下划线跟着后面的字）。
func partAt(s string, at int) bool {
	prev, _ := utf8.DecodeLastRuneInString(s[:at])
	r, _ := utf8.DecodeRuneInString(s[at:])
	if r == '_' {
		return prev != '_'
	}
	return prev != '_' && Hump(s, at)
}

// Hump 是 s 的 at 处（0 < at < len(s)）是驼峰：大写字母，前面不是大写（getUser 的 U）或者后面是小写（HTTPServer 的 S）。
func Hump(s string, at int) bool {
	r, n := utf8.DecodeRuneInString(s[at:])
	if !unicode.IsUpper(r) {
		return false
	}
	if prev, _ := utf8.DecodeLastRuneInString(s[:at]); !unicode.IsUpper(prev) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(s[at+n:])
	return unicode.IsLower(next)
}

// chars 是 s 一个字一段的长度（字节）：系统分不了的时候用。
func chars(s string) []int {
	var out []int
	for at := 0; at < len(s); {
		end := linediff.CharEnd(s, at)
		out = append(out, end-at)
		at = end
	}
	return out
}
