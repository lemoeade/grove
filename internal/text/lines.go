package text

import "strings"

// Lines 是缓冲区的每一行（不带换行）。行是缓冲区里那几块字的切片，不另拷一份正文（64 MB 的文件只多每行
// 16 字节的头）；跨两块的行才拼一份。
func Lines(b *Buffer) []string {
	snap := b.Snapshot()
	out := make([]string, 0, snap.LineCount())
	var part []byte // 跨块的那行已经读到的
	carry := false
	snap.Chunks(0, snap.Len(), func(s string) bool {
		for {
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				part, carry = append(part, s...), true
				return true
			}
			if carry {
				out = append(out, string(append(part, s[:i]...)))
				part, carry = part[:0], false
			} else {
				out = append(out, s[:i])
			}
			s = s[i+1:]
		}
	})
	if carry {
		out = append(out, string(part))
	} else {
		out = append(out, "")
	}
	return out
}
