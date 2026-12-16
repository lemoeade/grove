package linediff

import "unicode/utf8"

// Ends 是两份文字开头、结尾各有多少字节一样：两段不重叠，都落在字符边界上（中 → 人 开头的字节一样，不从字符中间切开）。
//
// a、b 是顺着拼起来的几段，没有空段，多半是绳子的叶子：改一处时新旧两版共用其余的叶子，同一个字符串比的时候只看指针，
// 几 MB 的文字也只读改动附近那一两段。
func Ends(a, b []string) (pre, suf int) {
	la, lb := size(a), size(b)
	for pre = prefix(a, b); pre > 0 && (inChar(a, pre) || inChar(b, pre)); {
		pre--
	}
	// 后缀的第一个字节两边一样，看一边就够
	for suf = suffix(a, b, min(la, lb)-pre); suf > 0 && inChar(a, la-suf); {
		suf--
	}
	return pre, suf
}

func size(ps []string) (n int) {
	for _, s := range ps {
		n += len(s)
	}
	return n
}

// inChar 是第 off 个字节在一个字符中间；off 是结尾时不算。
func inChar(ps []string, off int) bool {
	for _, s := range ps {
		if off < len(s) {
			return !utf8.RuneStart(s[off])
		}
		off -= len(s)
	}
	return false
}

// prefix 是 a、b 开头一样的字节数。
func prefix(a, b []string) (n int) {
	var sa, sb string // 各自手上这段还没比的
	for {
		if sa == "" {
			if len(a) == 0 {
				return n
			}
			sa, a = a[0], a[1:]
		}
		if sb == "" {
			if len(b) == 0 {
				return n
			}
			sb, b = b[0], b[1:]
		}
		k := min(len(sa), len(sb))
		if sa[:k] != sb[:k] {
			for i := 0; sa[i] == sb[i]; i++ {
				n++
			}
			return n
		}
		n, sa, sb = n+k, sa[k:], sb[k:]
	}
}

// suffix 是 a、b 结尾一样的字节数，最多 limit。
func suffix(a, b []string, limit int) (n int) {
	var sa, sb string
	for n < limit {
		if sa == "" {
			sa, a = a[len(a)-1], a[:len(a)-1]
		}
		if sb == "" {
			sb, b = b[len(b)-1], b[:len(b)-1]
		}
		k := min(len(sa), len(sb), limit-n)
		ta, tb := sa[len(sa)-k:], sb[len(sb)-k:]
		if ta != tb {
			for i := k - 1; ta[i] == tb[i]; i-- {
				n++
			}
			return n
		}
		n, sa, sb = n+k, sa[:len(sa)-k], sb[:len(sb)-k]
	}
	return n
}
