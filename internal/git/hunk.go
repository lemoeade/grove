package git

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是块级（hunk）、行级暂存 / 取消暂存 / 丢弃用的补丁：Diff 视图按编辑器的行（\r\n、单独的 \r、\n 都是换行）
// 给出改动的位置，ReplaceLines 把要的那几处套到一边上得到另一份全文，Patch 再按 git 的行（只认 \n）比两份全文出补丁，
// 交给 git apply（--cached 改索引，-R 反着打）。git apply 要上下文对得上才打，所以磁盘上的文件在读 diff 之后
// 又被改过时，它会失败而不是乱改。

// HunkContext 是补丁里改动上下各带几行没改的，和 git diff 默认的一样。
const HunkContext = 3

// LineEdit 是按行的一处改动：一边的第 Start 到 End 行（从 0 起，不含 End，和 Diff 视图的行号一样）换成另一边的
// 第 From 到 To 行。From == To 是删掉，Start == End 是插在第 Start 行前面。
type LineEdit struct{ Start, End, From, To int }

// ReplaceLines 把 text 的 edits 这几处换成 with 里的行，返回新的全文。edits 要按 Start 排好、互不重叠；排错了、行号超出范围时
// ok 为 false。两行之间总有换行、最后一行没有：原来是最后一行、后面接上了别的行的，补后面那一行在自己那一边前面的那个换行，
// 那边它是第一行时照两边多数行的。空的 text 当一行空的，整个换成 with 时（编辑器里的改动标记把它当一行也没有）就是 with。
// UTF-16 的解了码再换、编回去；一边是一边不是的换不了，ok 也为 false。
func ReplaceLines(text, with []byte, edits ...LineEdit) (out []byte, ok bool) {
	ta, ea, oka := textenc.DecodeUTF16(text)
	tb, eb, okb := textenc.DecodeUTF16(with)
	if ea != "" || eb != "" {
		if enc := cmp.Or(ea, eb); !oka || !okb || len(text) > 0 && ea != enc || len(with) > 0 && eb != enc {
			return nil, false
		} else if out, ok = ReplaceLines([]byte(ta), []byte(tb), edits...); !ok {
			return nil, false
		} else if string(out) == tb { // 整个换成了 with（它是空的时编回去会多出 BOM）
			return with, true
		} else {
			return textenc.EncodeUTF16(string(out), enc), true
		}
	}
	a, b := textenc.SplitLines(string(text)), textenc.SplitLines(string(with))
	if len(text) == 0 && len(edits) == 1 && edits[0] == (LineEdit{To: len(b)}) {
		return with, true
	}
	last := "" // 上一行，还没写它的换行
	n := 0
	add := func(side []string, from, to int) {
		for i := from; i < to; i++ {
			if n > 0 {
				words := strings.TrimRight(last, "\r\n")
				eol := last[len(words):]
				if eol == "" && i > 0 {
					eol = side[i-1][len(strings.TrimRight(side[i-1], "\r\n")):]
				}
				if eol == "" {
					eol = textenc.LineEnding(slices.Concat(text, with))
				}
				if words == "" && eol == "\n" && len(out) > 0 && out[len(out)-1] == '\r' {
					eol = "\r" // 接在单独的 \r 后面的空行：写 \n 就和它并成一个换行了
				}
				out = append(append(out, words...), eol...)
			}
			last = side[i]
			n++
		}
	}
	at := 0
	for _, e := range edits {
		if e.Start < at || e.Start > e.End || e.End > len(a) || e.From < 0 || e.From > e.To || e.To > len(b) {
			return nil, false
		}
		add(a, at, e.Start)
		add(b, e.From, e.To)
		at = e.End
	}
	add(a, at, len(a))
	return append(out, strings.TrimRight(last, "\r\n")...), true
}

// HashAdded 是 git add 把内容是 data 的 path 放进暂存区后的哈希：按 .gitattributes、配置转换过（编码、换行、filter），
// 只看不到暂存区里原来是不是 CRLF。HashRaw 是原样放的哈希。都只算，不写对象。
func HashAdded(ctx context.Context, root, path string, data []byte) (string, error) {
	return hashObject(ctx, root, data, "--path="+path)
}

func HashRaw(ctx context.Context, root string, data []byte) (string, error) {
	return hashObject(ctx, root, data, "--no-filters")
}

func hashObject(ctx context.Context, root string, data []byte, how string) (string, error) {
	var out bytes.Buffer
	err := runPipe(ctx, root, bytes.NewReader(data), &out, "hash-object", "--stdin", how)
	return strings.TrimSpace(out.String()), err
}

// Patch 是把 path 从 from 改成 to 的补丁（git diff 的格式）：每处改动一块，上下各带 HunkContext 行，隔得近
// （中间没改的不超过 2×HunkContext 行）的并成一块。两份一样时为 ""。
func Patch(path string, from, to []byte) string {
	a, b := gitLines(from), gitLines(to)
	hs := linediff.DiffHunks(a, b, false)
	if len(hs) == 0 {
		return ""
	}
	var w strings.Builder
	an, bn := patchName("a/", path), patchName("b/", path)
	fmt.Fprintf(&w, "diff --git %s %s\n--- %s\n+++ %s\n", an, bn, an, bn)
	for len(hs) > 0 {
		n := 1
		for n < len(hs) && hs[n].OldStart-hs[n-1].OldEnd <= 2*HunkContext {
			n++
		}
		writeHunk(&w, a, b, hs[:n])
		hs = hs[n:]
	}
	return w.String()
}

// writeHunk 写一块：hs 这几处改动连同上下文。
func writeHunk(w *strings.Builder, a, b []string, hs []linediff.Hunk) {
	write := func(prefix byte, lines []string) {
		for _, l := range lines {
			w.WriteByte(prefix)
			w.WriteString(l)
			if !strings.HasSuffix(l, "\n") {
				w.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	first, last := hs[0], hs[len(hs)-1]
	before := min(first.OldStart, HunkContext) // 改动前后没改的行两边一样多
	after := min(len(a)-last.OldEnd, HunkContext)
	from, to := first.OldStart-before, last.OldEnd+after
	bfrom := first.NewStart - before
	fmt.Fprintf(w, "@@ -%s +%s @@\n", hunkRange(from, to-from), hunkRange(bfrom, last.NewEnd+after-bfrom))
	pos := from
	for _, h := range hs {
		write(' ', a[pos:h.OldStart])
		write('-', a[h.OldStart:h.OldEnd])
		write('+', b[h.NewStart:h.NewEnd])
		pos = h.OldEnd
	}
	write(' ', a[pos:to])
}

// gitLines 按 git 的算法分行（只认 "\n"）：每行带着自己的 "\n"，最后一行没有 "\n" 时就是没有。以 "\n" 结尾的文件比
// Diff 视图少一行（视图把最后那个换行后面的空行也算一行）。
func gitLines(data []byte) []string {
	lines := strings.SplitAfter(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// hunkRange 是块头里一边的 "起始行,行数"（从 1 起；没有行时起始写它前面那一行）。
func hunkRange(start, n int) string {
	switch n {
	case 0:
		return strconv.Itoa(start) + ",0"
	case 1:
		return strconv.Itoa(start + 1)
	}
	return strconv.Itoa(start+1) + "," + strconv.Itoa(n)
}

// patchName 是补丁头里的文件名：有引号、反斜杠、控制字符时像 git 一样加引号转义；有 " b/" 或以空格结尾的也加，
// 不然 git apply 分不清文件名到哪为止。
func patchName(prefix, path string) string {
	name := prefix + path
	if !strings.Contains(path, " b/") && !strings.HasSuffix(path, " ") &&
		!strings.ContainsFunc(path, func(r rune) bool { return r == '"' || r == '\\' || r < 0x20 || r == 0x7f }) {
		return name
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(name); i++ {
		switch ch := name[i]; ch {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(ch)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		default:
			if ch < 0x20 || ch == 0x7f {
				fmt.Fprintf(&b, `\%03o`, ch)
			} else {
				b.WriteByte(ch)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
