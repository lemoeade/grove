package text

import "strings"

// Lines 是缓冲区的每一行（不带换行）。行是缓冲区里那几块字的切片，不另拷一份正文（64 MB 的文件只多每行
// 16 字节的头）；跨两块的行才拼一份。
func Lines(b *Buffer) []string {
	snap := b.Snapshot()
	return LinesRange(snap, 0, snap.LineCount())
}

// LinesRange 是快照 snap 的第 [from, to) 行（不带换行），和 Lines(b)[from:to] 一致；
// 直接按绳块切分，不先拼整段 Slice，跨块的行才复制。
func LinesRange(snap Snapshot, from, to int) []string {
	from = max(0, from)
	to = min(to, snap.LineCount())
	if from >= to {
		return nil
	}
	out := make([]string, 0, to-from)
	start, end := snap.LineStart(from), snap.LineEnd(to-1)
	var part []byte // 跨多块的行已经拼出来的字节
	var hold string // 只有一块、还没见到换行时暂存，避免多拷一次
	hasHold := false
	snap.Chunks(start, end, func(s string) bool {
		for len(s) > 0 {
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				if len(part) > 0 {
					part = append(part, s...)
				} else if hasHold {
					part = append(part, hold...)
					part = append(part, s...)
					hold, hasHold = "", false
				} else {
					hold, hasHold = s, true
				}
				return true
			}
			switch {
			case len(part) > 0:
				out = append(out, string(append(part, s[:i]...)))
				part = part[:0]
			case hasHold:
				if i == 0 {
					out = append(out, hold)
				} else {
					part = append(part, hold...)
					part = append(part, s[:i]...)
					out = append(out, string(part))
					part = part[:0]
				}
				hold, hasHold = "", false
			default:
				out = append(out, s[:i])
			}
			s = s[i+1:]
		}
		return true
	})
	switch {
	case len(part) > 0:
		out = append(out, string(part))
	case hasHold:
		out = append(out, hold)
	default:
		out = append(out, "")
	}
	return out
}
