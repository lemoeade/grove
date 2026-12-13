package text

import "strings"

// 这个文件是看一个文件里用的缩进。编辑器里按 Tab 打什么（ged）、状态栏写的、交给格式化和片段的（app）都从这里来，
// 三处才不会说的不一样。

// IndentScan 是看头几行。
const IndentScan = 2001

// indentHead 是一行最多看开头几个字节：再深的缩进、压成一行的文件不用把整行取出来。
const indentHead = 128

// IndentIn 是自动时的缩进：一级几格、是不是 Tab。先看文件里用的（indentCount），看不出来（新文件、没有缩进的行）按语言的习惯，
// 再没有是 4 个空格；用 Tab 时的几格是语言说的。n 是行数，line 取第几行（只看开头的空白）。
func IndentIn(l *Language, n int, line func(i int) string) (size int, tabs bool) {
	var c indentCount
	for i := range min(n, IndentScan) {
		c.add(line(i))
	}
	return c.indent(l)
}

// indentCount 一行行数头 IndentScan 行里用的是 Tab 还是几个空格。空格的一级几格数的是每次往里缩了几格，最多的那个：
// 只看最浅的会被对齐的续行、块注释里的 " * " 带偏。
type indentCount struct {
	in               [9]int // 往里缩了 k 格的有几次
	tab, space, last int
}

// add 数一行：t 是它的开头（最多看 indentHead 个字节）。
func (c *indentCount) add(t string) {
	rest := strings.TrimLeft(t, " \t")
	switch {
	case rest == "": // 空行，或者前 indentHead 个字节全是空白
		return
	case t[0] == '\t':
		c.tab++
		c.last = -1
		return
	}
	k := len(t) - len(strings.TrimLeft(t, " "))
	if k > 1 { // 一格的是块注释的 " * "
		c.space++
	}
	if d := k - c.last; c.last >= 0 && d > 1 && d < len(c.in) {
		c.in[d]++
	}
	c.last = k
}

// guess 是数出来的；看不出来 ok 为 false。2 格的文件里续行常常缩 4 格，所以两样都多时算 2。
func (c *indentCount) guess() (size int, tabs, ok bool) {
	if c.tab > c.space {
		return 0, true, true
	}
	for _, k := range [...]int{2, 4, 8, 3, 6, 5, 7} { // 一样多时按常见的
		if c.in[k] > c.in[size] {
			size = k
		}
	}
	if size == 4 && c.in[2]*2 >= c.in[4] {
		size = 2
	}
	return size, false, size > 0
}

// indent 是 l 的文件数成这样时用的缩进，见 IndentIn。
func (c *indentCount) indent(l *Language) (size int, tabs bool) {
	size = 4
	if k, hard, ok := LanguageIndent(l); ok {
		if k > 0 {
			size = k
		}
		tabs = hard
	}
	switch k, hard, ok := c.guess(); {
	case ok && hard:
		return size, true
	case ok:
		return k, false
	}
	return size, tabs
}

// Indent 是自动时 b 的缩进，见 IndentIn。要看头两千行，调用方按 Version 和语言记着。
func (b *Buffer) Indent() (size int, tabs bool) {
	var c indentCount
	b.Snapshot().eachHead(IndentScan, c.add)
	return c.indent(b.Language())
}

// eachHead 把头 n 行每行开头的 indentHead 个字节交给 fn：顺着走一遍，比一行行从树里取快得多（敲一下字就要看一遍），
// 也不把它们攒成一张表。
func (s Snapshot) eachHead(n int, fn func(head string)) {
	head, cut, left := "", false, n // head 是还没到换行的这一行；cut 是已经够长了
	s.Chunks(0, s.Len(), func(t string) bool {
		for left > 0 {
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
			fn(head)
			left--
			head, cut, t = "", false, t[i+1:]
		}
		return false
	})
	if left > 0 {
		fn(head)
	}
}
