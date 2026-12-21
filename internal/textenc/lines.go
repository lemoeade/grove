package textenc

import (
	"strings"
	"unsafe"
)

// 这个文件是把字节读成文字时几件小事的唯一定义：开头的 BOM、换行怎么认、一个文件用的是哪种换行。别的包照这里的说法，不各写一份；
// 为了保住字节位置另写的（search 的 breaks / lf、lsp 的 contentText）由各自的测试和这里比对，
// 这里又由 internal/text 的测试和编辑器的缓冲区比对。

// BOM 是 UTF-8 的 BOM（U+FEFF 编成 UTF-8 的三个字节）。
const BOM = "\xef\xbb\xbf"

// BOMLen 是 data 开头 UTF-8 BOM 的长度：有是 3，没有是 0。
func BOMLen[T ~string | ~[]byte](data T) int {
	if len(data) >= len(BOM) && data[0] == BOM[0] && data[1] == BOM[1] && data[2] == BOM[2] {
		return len(BOM)
	}
	return 0
}

// LF 是 s 的每个换行都写成 \n：\r\n 和单独的 \r 各算一个换行，和编辑器的缓冲区读文字时一样。
// s 里没有 \r 时返回 s 本身，不分配。
func LF(s string) string {
	i := strings.IndexByte(s, '\r')
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for ; i >= 0; i = strings.IndexByte(s, '\r') {
		b.WriteString(s[:i])
		b.WriteByte('\n')
		if i+1 < len(s) && s[i+1] == '\n' {
			i++
		}
		s = s[i+1:]
	}
	b.WriteString(s)
	return b.String()
}

// SplitLines 是 s 的每一行，带着自己的换行（照 LF 的认法），拼起来就是 s：最后一行是最后一个换行后面的字，没有换行，可能是空的。
// 行号和编辑器的缓冲区、Diff 视图一样。
func SplitLines(s string) []string {
	var out []string
	for {
		i := strings.IndexAny(s, "\r\n")
		if i < 0 {
			return append(out, s)
		}
		if i++; s[i-1] == '\r' && i < len(s) && s[i] == '\n' {
			i++
		}
		out, s = append(out, s[:i]), s[i:]
	}
}

// LineEnding 是 text 这个文件用的换行：多数行用的那种（\r\n、\r 或 \n），和第一行的一样多时取第一行的，只有一行的是 \n。
// 换行照 LF 的认法。这就是编辑器缓冲区的 LineEnding（状态栏显示的那种）；没打开的文件（全部替换、语言服务器的改动）
// 插进去的换行照它写。编辑器里新打的换行跟的是被拆开的那一行：换行都是一种的文件里两边一样（internal/text 的测试比着），
// 混着的文件里可以不一样。
func LineEnding[T ~string | ~[]byte](text T) string {
	s := view(text)
	r := strings.IndexByte(s, '\r')
	if r < 0 {
		return "\n"
	}
	ends := [...]string{"\n", "\r\n", "\r"} // 和缓冲区一样，一样多的按这个先后
	crlf := strings.Count(s, "\r\n")
	n := [...]int{strings.Count(s, "\n") - crlf, crlf, strings.Count(s, "\r") - crlf}
	best := 0 // 第一行的换行
	switch {
	case strings.IndexByte(s[:r], '\n') >= 0:
	case r+1 < len(s) && s[r+1] == '\n':
		best = 1
	default:
		best = 2
	}
	for i := range ends {
		if n[i] > n[best] {
			best = i
		}
	}
	return ends[best]
}

// view 是 data 当字符串读：[]byte 借用同一块内存，不拷（只读）。
func view[T ~string | ~[]byte](data T) string {
	switch v := any(data).(type) {
	case string:
		return v
	case []byte:
		return unsafe.String(unsafe.SliceData(v), len(v))
	}
	return string(data) // 以 string、[]byte 为底的别的类型
}
