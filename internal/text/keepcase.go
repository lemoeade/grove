package text

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// KeepCase 把 repl 的大小写配成 found（被换掉的那几个字）的样子，「保留大小写」用它：
//
//	DISCOUNT → REBATE    全大写的换成全大写（只有一个字母时只算首字母大写）
//	Discount → Rebate    首字母跟着走，后面的照 repl 写的（discount → priceCut 不变，Discount → PriceCut）
//	max-Discount → min-Rebate    用同一种连接符（- _ 空格）分成一样多段的，一段一段配
//
// repl 自己是全大写的，先当小写看，不然 discount → REBATE 看不出该是什么。found 里没有分大小写的字母时 repl 原样返回。
func KeepCase(found, repl string) string {
	upper, lower := cased(found)
	if upper+lower == 0 {
		return repl
	}
	if lower == 0 && upper > 1 {
		return strings.ToUpper(repl)
	}
	for _, sep := range []string{"-", "_", " "} {
		fs := strings.Split(found, sep)
		if len(fs) < 2 {
			continue
		}
		if rs := strings.Split(repl, sep); len(rs) == len(fs) {
			for i := range rs {
				rs[i] = KeepCase(fs[i], rs[i])
			}
			return strings.Join(rs, sep)
		}
	}
	if u, l := cased(repl); l == 0 && u > 1 {
		repl = strings.ToLower(repl)
	}
	at := strings.IndexFunc(repl, isCased)
	if at < 0 {
		return repl
	}
	r, n := utf8.DecodeRuneInString(repl[at:])
	first, _ := utf8.DecodeRuneInString(found[strings.IndexFunc(found, isCased):])
	to := unicode.ToLower(r)
	if unicode.IsUpper(first) {
		to = unicode.ToUpper(r)
	}
	if to == r {
		return repl
	}
	return repl[:at] + string(to) + repl[at+n:]
}

func isCased(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) }

// cased 数 s 里大写和小写的字母，不分大小写的（数字、中文）不算。
func cased(s string) (upper, lower int) {
	for _, r := range s {
		switch {
		case unicode.IsUpper(r):
			upper++
		case unicode.IsLower(r):
			lower++
		}
	}
	return upper, lower
}
