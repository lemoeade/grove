package text

import "strings"

// 这个文件是看一个文件里用的缩进。编辑器里按 Tab 打什么（ged）、状态栏写的、交给格式化和片段的（app）都从这里来，
// 三处才不会说的不一样。

// IndentScan 是看头几行。
const IndentScan = 2001

// indentHead 是一行最多看开头几个字节：再深的缩进、压成一行的文件不用把整行取出来。
const indentHead = 128

// IndentIn 是自动时的缩进：一级几格、是不是 Tab。先看文件里用的（guessIndent），看不出来（新文件、没有缩进的行）按语言的习惯，
// 再没有是 4 个空格；用 Tab 时的几格是语言说的。n 是行数，line 取第几行（只看开头的空白）。
func IndentIn(l *Language, n int, line func(i int) string) (size int, tabs bool) {
	size = 4
	if k, hard, ok := LanguageIndent(l); ok {
		if k > 0 {
			size = k
		}
		tabs = hard
	}
	switch k, hard, ok := guessIndent(n, line); {
	case ok && hard:
		return size, true
	case ok:
		return k, false
	}
	return size, tabs
}

// guessIndent 看头 IndentScan 行里用的是 Tab 还是几个空格；看不出来 ok 为 false。空格的一级几格数的是每次往里缩了几格，
// 最多的那个：只看最浅的会被对齐的续行、块注释里的 " * " 带偏。2 格的文件里续行常常缩 4 格，所以两样都多时算 2。
func guessIndent(n int, line func(i int) string) (size int, tabs, ok bool) {
	var in [9]int // 往里缩了 k 格的有几次
	tab, space, last := 0, 0, 0
	for i := range min(n, IndentScan) {
		t := line(i)
		rest := strings.TrimLeft(t, " \t")
		switch {
		case rest == "": // 空行，或者前 indentHead 个字节全是空白
			continue
		case t[0] == '\t':
			tab++
			last = -1
			continue
		}
		k := len(t) - len(strings.TrimLeft(t, " "))
		if k > 1 { // 一格的是块注释的 " * "
			space++
		}
		if d := k - last; last >= 0 && d > 1 && d < len(in) {
			in[d]++
		}
		last = k
	}
	if tab > space {
		return 0, true, true
	}
	for _, k := range [...]int{2, 4, 8, 3, 6, 5, 7} { // 一样多时按常见的
		if in[k] > in[size] {
			size = k
		}
	}
	if size == 4 && in[2]*2 >= in[4] {
		size = 2
	}
	return size, false, size > 0
}

// Indent 是自动时 b 的缩进，见 IndentIn。要看头两千行，调用方按 Version 和语言记着。
func (b *Buffer) Indent() (size int, tabs bool) {
	heads := b.Snapshot().lineHeads(IndentScan)
	return IndentIn(b.Language(), len(heads), func(i int) string { return heads[i] })
}

// lineHeads 是头 n 行每行开头的 indentHead 个字节：顺着走一遍，比一行行从树里取快得多（敲一下字就要看一遍）。
func (s Snapshot) lineHeads(n int) []string {
	heads := make([]string, 0, min(n, 256))
	head, cut := "", false // 还没到换行的这一行；cut 是已经够长了
	s.Chunks(0, s.Len(), func(t string) bool {
		for len(heads) < n {
			i := strings.IndexByte(t, '\n')
			part := t
			if i >= 0 {
				part = t[:i]
			}
			if !cut {
				if head += part[:min(len(part), indentHead-len(head))]; len(head) == indentHead {
					cut = true
				}
			}
			if i < 0 {
				return true
			}
			heads = append(heads, head)
			head, cut, t = "", false, t[i+1:]
		}
		return false
	})
	if len(heads) < n {
		heads = append(heads, head)
	}
	return heads
}
