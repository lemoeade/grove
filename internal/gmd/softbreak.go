package gmd

import (
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// softBreak 是 in[k] 这个换行（段落里只为源码好读折的行）显示成什么：西文的两行之间是一个空格；中文、日文的字和标点之间
// 本来就不空，什么都不加。韩文词间有空格，和西文一样。
func softBreak(in []parser.Inline, k int) string {
	before, after := beforeBreak(in, k), afterBreak(in, k)
	if unspaced(before) && (unspaced(after) || wideQuote(after)) || wideQuote(before) && unspaced(after) {
		return ""
	}
	return " "
}

// beforeBreak 是 in[k] 前面挨着的字，挨着的是代码、图片这些时是 0。粗体、链接这些外壳略过，看里面的字。
func beforeBreak(in []parser.Inline, k int) rune {
	for k--; k >= 0 && shell(&in[k]); k-- {
	}
	if k < 0 || in[k].Kind != parser.Text {
		return 0
	}
	r, _ := utf8.DecodeLastRuneInString(in[k].Text)
	return r
}

func afterBreak(in []parser.Inline, k int) rune {
	for k++; k < len(in) && shell(&in[k]); k++ {
	}
	if k == len(in) || in[k].Kind != parser.Text {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(in[k].Text)
	return r
}

// shell 判断 n 是不是只包着字的外壳。
func shell(n *parser.Inline) bool {
	switch n.Kind {
	case parser.Emphasis, parser.Strong, parser.Strikethrough, parser.Link:
		return true
	}
	return false
}

// unspaced 判断 r 是不是前后不空格的字：汉字、假名和全角的标点。
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) ||
		r >= 0x3000 && r <= 0x303f || r >= 0xff00 && r <= 0xff60
}

// wideQuote 判断 r 是不是中文和西文共用的标点，挨着中文时按全角的算。
func wideQuote(r rune) bool {
	switch r {
	case '“', '”', '‘', '’', '—', '…', '·':
		return true
	}
	return false
}
