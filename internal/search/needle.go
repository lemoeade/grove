package search

import (
	"bytes"
	"regexp/syntax"
	"unicode/utf8"

	syntax2 "github.com/dlclark/regexp2/v2/syntax"
)

// needle 是要在文件里找的一段字节；fold 时不分 ASCII 字母的大小写，text 已经是小写。
type needle struct {
	text []byte
	fold bool
}

// in 是 b 里有没有 n。
func (n needle) in(b []byte) bool {
	found := false
	n.each(b, func(int) bool { found = true; return false })
	return found
}

// each 把 n 在 b 里的每一处（不重叠）按顺序交给 emit，emit 返回假就停。
func (n needle) each(b []byte, emit func(i int) bool) {
	if !n.fold {
		for at := 0; ; at += len(n.text) {
			i := bytes.Index(b[at:], n.text)
			if i < 0 || !emit(at+i) {
				return
			}
			at += i
		}
	}
	// 跳到首字母的小写或大写出现的地方再比。两个位置都记着：只有一种写法的文件里，不用每一处都把另一种找到文件尾。
	next := func(at int, c byte) int {
		if i := bytes.IndexByte(b[at:], c); i >= 0 {
			return at + i
		}
		return len(b)
	}
	lo, up := -1, -1
	for at := 0; at <= len(b)-len(n.text); {
		if lo < at {
			lo = next(at, n.text[0])
		}
		if up < at {
			up = next(at, upperASCII(n.text[0]))
		}
		at = min(lo, up)
		switch {
		case at > len(b)-len(n.text):
			return
		case !equalLower(b[at:at+len(n.text)], n.text):
			at++
		case !emit(at):
			return
		default:
			at += len(n.text)
		}
	}
}

// equalLower 是 b 里的 ASCII 字母转成小写后和 lower 一样（两边一样长）。
func equalLower(b, lower []byte) bool {
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func upperASCII(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - ('a' - 'A')
	}
	return c
}

// required 是 re 匹配到的文字里一定有的几段 ASCII 文字：文件里缺一段就不可能匹配。十万个文件都跑一遍正则要好几秒，
// 先这样筛掉绝大多数。只认一定要有的（分支、可有可无的、字符类里的都不算），没有时是空的。
func required(re *syntax.Regexp) (out []needle) {
	switch re.Op {
	case syntax.OpLiteral:
		return literalNeedles(re.Rune, re.Flags&syntax.FoldCase != 0)
	case syntax.OpCapture, syntax.OpPlus, syntax.OpConcat:
		for _, sub := range re.Sub {
			out = append(out, required(sub)...)
		}
	case syntax.OpRepeat:
		if re.Min > 0 {
			return required(re.Sub[0])
		}
	}
	return out
}

// requiredAdvanced 是 regexp2 的表达式的 required。它自己只会按开头的字面跳，`(\w+)=\1` 这样的每个文件都要回溯一遍。
// 环视里的不看：往后看的那种在树里是倒着的。
func requiredAdvanced(n *syntax2.RegexNode) (out []needle) {
	switch n.T {
	case syntax2.NtOne:
		return literalNeedles([]rune{n.Ch}, false)
	case syntax2.NtMulti:
		return literalNeedles(n.Str, false)
	case syntax2.NtLoop, syntax2.NtLazyloop:
		if n.M == 0 {
			return nil
		}
	case syntax2.NtCapture, syntax2.NtGroup, syntax2.NtAtomic, syntax2.NtConcatenate:
	default:
		return nil
	}
	for i := 0; i < len(n.Children); i++ {
		// 不区分大小写的 foo 在树里是 [Ff][Oo][Oo]，这里把它们合回一段小写的
		if n.T == syntax2.NtConcatenate {
			if ok, used, text := n.TryGetOrdinalCaseInsensitiveString(i, len(n.Children), false); ok {
				for part := range bytes.SplitSeq([]byte(text), []byte("\n")) {
					if len(part) > 0 {
						out = append(out, needle{part, true})
					}
				}
				i += used - 1
				continue
			}
		}
		out = append(out, requiredAdvanced(n.Children[i])...)
	}
	return out
}

// literalNeedles 把一段字面切成只有 ASCII 的几段。不区分大小写时 k 还配 K（U+212A）、s 还配 ſ（U+017F），从它们那里切开；
// 换行也切开：要筛的原文里它可能是 \r\n（lfText）。
func literalNeedles(text []rune, fold bool) (out []needle) {
	var part []byte
	for _, r := range append(text[:len(text):len(text)], utf8.MaxRune) { // 末尾加一个非 ASCII 的，收最后一段
		if r < utf8.RuneSelf && r != '\n' && !(fold && bytes.ContainsRune([]byte("kKsS"), r)) {
			part = append(part, byte(r))
			continue
		}
		if len(part) > 0 {
			if fold {
				part = bytes.ToLower(part)
			}
			out, part = append(out, needle{part, fold}), nil
		}
	}
	return out
}
