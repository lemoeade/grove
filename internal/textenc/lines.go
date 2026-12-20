package textenc

import "strings"

// 这个文件是把字节读成文字时几件小事的唯一定义：开头的 BOM、换行怎么认。别的包照这里的说法，不各写一份；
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
