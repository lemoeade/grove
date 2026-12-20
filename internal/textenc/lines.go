package textenc

// 这个文件是把字节读成文字时几件小事的唯一定义：开头的 BOM。别的包照这里的说法，不各写一份。

// BOM 是 UTF-8 的 BOM（U+FEFF 编成 UTF-8 的三个字节）。
const BOM = "\xef\xbb\xbf"

// BOMLen 是 data 开头 UTF-8 BOM 的长度：有是 3，没有是 0。
func BOMLen[T ~string | ~[]byte](data T) int {
	if len(data) >= len(BOM) && data[0] == BOM[0] && data[1] == BOM[1] && data[2] == BOM[2] {
		return len(BOM)
	}
	return 0
}
