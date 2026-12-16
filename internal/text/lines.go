package text

import "strings"

// Lines 是缓冲区的每一行（不带换行）。行是缓冲区里那几块字的切片，不另拷一份正文（64 MB 的文件只多每行
// 16 字节的头）；跨两块的行才拼一份。
func Lines(b *Buffer) []string {
	snap := b.Snapshot()
	return LinesRange(snap, 0, snap.LineCount())
}

// LinesRange 是快照 snap 的第 [from, to) 行，和 Lines(b)[from:to] 一样；超出的夹住。
func LinesRange(snap Snapshot, from, to int) []string {
	from, to = max(0, from), min(to, snap.LineCount())
	if from >= to {
		return nil
	}
	out := make([]string, 0, to-from)
	var part []byte // 跨块的那行已经读到的
	snap.Chunks(snap.LineStart(from), snap.LineEnd(to-1), func(s string) bool {
		for {
			line, rest, ok := strings.Cut(s, "\n")
			if !ok {
				part = append(part, s...)
				return true
			}
			if len(part) > 0 {
				line = string(append(part, line...))
				part = part[:0]
			}
			out = append(out, line)
			s = rest
		}
	})
	return append(out, string(part))
}
