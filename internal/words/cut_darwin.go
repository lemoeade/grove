package words

import (
	"runtime"
	"sync"
	"unicode/utf16"

	"github.com/ebitengine/purego"

	"github.com/lemoeade/grove/internal/linediff"
)

// 系统的分词：CFStringTokenizer，按词的边界切。不说是哪种语言（locale 给 NULL）：它自己看字，简体、繁体、日文、韩文都分得对，
// 说成 zh-Hans 时繁体反而分错。头一次用要读词典（几毫秒），以后一次远不到一毫秒。

type cfRange struct{ loc, n int }

// cf 是用到的几个 CoreFoundation 函数；没装上时 ok 为 false。
type cf struct {
	ok      bool
	str     func(alloc uintptr, chars *uint16, n int) uintptr
	create  func(alloc, str uintptr, r cfRange, options uint, locale uintptr) uintptr
	next    func(tok uintptr) uint
	current func(tok uintptr) cfRange
	release func(uintptr)
}

const unitWordBoundary = 4 // kCFStringTokenizerUnitWordBoundary

var load = sync.OnceValue(func() (f cf) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return cf{}
	}
	for name, fn := range map[string]any{
		"CFStringCreateWithCharacters":          &f.str,
		"CFStringTokenizerCreate":               &f.create,
		"CFStringTokenizerAdvanceToNextToken":   &f.next,
		"CFStringTokenizerGetCurrentTokenRange": &f.current,
		"CFRelease":                             &f.release,
	} {
		sym, err := purego.Dlsym(lib, name)
		if err != nil {
			return cf{}
		}
		purego.RegisterFunc(fn, sym)
	}
	f.ok = true
	return f
})

// cut 把一串中日韩的字分成词，返回每个词几个字节（加起来是整串）。
func cut(s string) []int {
	f := load()
	u := utf16.Encode([]rune(s))
	if !f.ok || len(u) < 2 {
		return chars(s)
	}
	str := f.str(0, &u[0], len(u))
	runtime.KeepAlive(u)
	if str == 0 {
		return chars(s)
	}
	defer f.release(str)
	tok := f.create(0, str, cfRange{0, len(u)}, unitWordBoundary, 0)
	if tok == 0 {
		return chars(s)
	}
	defer f.release(tok)
	ends := make(map[int]bool) // 在第几个 UTF-16 单元后面切
	for f.next(tok) != 0 {
		r := f.current(tok)
		if r.loc < 0 || r.n <= 0 {
			break
		}
		ends[r.loc], ends[r.loc+r.n] = true, true
	}
	var out []int
	from, unit := 0, 0
	for at := 0; at < len(s); { // 只在整个字的边界上切：系统会把假名和它后面单写的浊点切开
		end := linediff.CharEnd(s, at)
		for _, r := range s[at:end] {
			unit += utf16.RuneLen(r)
		}
		if at = end; ends[unit] || at == len(s) {
			out = append(out, at-from)
			from = at
		}
	}
	return out
}
