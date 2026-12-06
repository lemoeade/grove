package git

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// 这个文件是块级（hunk）暂存 / 取消暂存 / 丢弃用的补丁。Diff 视图按行（"\n" 分开，CRLF 当一行）
// 给出每一块改动的位置；把那一块套到一边上得到另一份全文，再和原来的比出只有这一块的补丁，交给
// git apply（--cached 改索引，-R 反着打）。git apply 要上下文对得上才打，所以磁盘上的文件在
// 读 diff 之后又被改过时，它会失败而不是乱改。

// HunkContext 是补丁里改动上下各带几行没改的，和 git diff 默认的一样。
const HunkContext = 3

// ReplaceLines 把 text 的第 from 到 to 行（从 0 起，不含 to；按 "\n" 分行，和 Diff 视图的行号一样）
// 换成 with 的第 wFrom 到 wTo 行，返回新的全文。行号超出范围时 ok 为 false。
// 直接在 []byte 上按行定位切片拼接，仅分配一次准确大小的输出缓冲。
func ReplaceLines(text []byte, from, to int, with []byte, wFrom, wTo int) (out []byte, ok bool) {
	pEnd, _, _, sStart, hasSuffix, ok1 := lineSpan(text, from, to)
	if !ok1 {
		return nil, false
	}
	_, mStart, mEnd, _, _, ok2 := lineSpan(with, wFrom, wTo)
	if !ok2 {
		return nil, false
	}
	hasP := from > 0
	hasM := wFrom < wTo
	hasS := hasSuffix

	n := 0
	parts := 0
	if hasP {
		n += pEnd
		parts++
	}
	if hasM {
		n += mEnd - mStart
		parts++
	}
	if hasS {
		n += len(text) - sStart
		parts++
	}
	if parts > 1 {
		n += parts - 1
	}
	out = make([]byte, 0, n)
	wrote := false
	if hasP {
		out = append(out, text[:pEnd]...)
		wrote = true
	}
	if hasM {
		if wrote {
			out = append(out, '\n')
		}
		out = append(out, with[mStart:mEnd]...)
		wrote = true
	}
	if hasS {
		if wrote {
			out = append(out, '\n')
		}
		out = append(out, text[sStart:]...)
	}
	return out, true
}

// lineSpan 在 data 中定位第 [from, to) 行的字节边界（按 '\n' 分行，与 strings.Split 一致）：
// data[:pEnd] 是 a[:from]，data[mStart:mEnd] 是 a[from:to]，data[sStart:] 是 a[to:]（hasSuffix 为真时存在）。
func lineSpan(data []byte, from, to int) (pEnd, mStart, mEnd, sStart int, hasSuffix, ok bool) {
	if from < 0 || from > to {
		return 0, 0, 0, 0, false, false
	}
	if to == 0 {
		return 0, 0, 0, 0, true, true
	}
	nl := 0
	pos := 0
	for pos < len(data) {
		i := bytes.IndexByte(data[pos:], '\n')
		if i < 0 {
			break
		}
		at := pos + i
		nl++
		if nl == from {
			pEnd = at
			mStart = at + 1
		}
		if nl == to {
			mEnd = at
			sStart = at + 1
			return pEnd, mStart, mEnd, sStart, true, true
		}
		pos = at + 1
	}
	if to != nl+1 {
		return 0, 0, 0, 0, false, false
	}
	if from == to {
		pEnd = len(data)
	}
	mEnd = len(data)
	return pEnd, mStart, mEnd, len(data), false, true
}

// HunkPatch 是把 path 从 from 改成 to 的补丁（git diff 的格式，一个文件一块，上下各带 HunkContext 行），
// 两份一样时为 ""。from 和 to 应只差连续的一段：直接在 []byte 上定位公共前后缀行，避免整文件分行拷贝。
func HunkPatch(path string, from, to []byte) string {
	n := min(len(from), len(to))
	pref := 0
	for pref+8 <= n && binary.NativeEndian.Uint64(from[pref:]) == binary.NativeEndian.Uint64(to[pref:]) {
		pref += 8
	}
	for pref < n && from[pref] == to[pref] {
		pref++
	}
	if pref == len(from) && pref == len(to) {
		return ""
	}
	// 退回首个差异行的行首（若某侧恰好在 '\n' 后结束，则整段前缀都是完整公共行）
	linePref := pref
	if !((pref == len(from) || pref == len(to)) && (pref == 0 || from[pref-1] == '\n')) {
		if nl := bytes.LastIndexByte(from[:pref], '\n'); nl >= 0 {
			linePref = nl + 1
		} else {
			linePref = 0
		}
	}

	fRem, tRem := from[linePref:], to[linePref:]
	m := min(len(fRem), len(tRem))
	suf := 0
	for suf+8 <= m && binary.NativeEndian.Uint64(fRem[len(fRem)-suf-8:]) == binary.NativeEndian.Uint64(tRem[len(tRem)-suf-8:]) {
		suf += 8
	}
	for suf < m && fRem[len(fRem)-1-suf] == tRem[len(tRem)-1-suf] {
		suf++
	}
	fs, ts := len(fRem)-suf, len(tRem)-suf
	if suf > 0 && !((fs == 0 || fRem[fs-1] == '\n') && (ts == 0 || tRem[ts-1] == '\n')) {
		if nl := bytes.IndexByte(fRem[fs:], '\n'); nl >= 0 {
			fs += nl + 1
			ts += nl + 1
		} else {
			fs, ts = len(fRem), len(tRem)
		}
	}

	fMid, tMid, fSuf := fRem[:fs], tRem[:ts], fRem[fs:]
	// 向前取最多 HunkContext 行上下文
	ctxStart, nBefore := linePref, 0
	for nBefore < HunkContext && ctxStart > 0 {
		if nl := bytes.LastIndexByte(from[:ctxStart-1], '\n'); nl >= 0 {
			ctxStart = nl + 1
		} else {
			ctxStart = 0
		}
		nBefore++
	}
	ctxBefore := from[ctxStart:linePref]

	// 向后取最多 HunkContext 行上下文
	ctxEnd, nAfter := 0, 0
	for nAfter < HunkContext && ctxEnd < len(fSuf) {
		if nl := bytes.IndexByte(fSuf[ctxEnd:], '\n'); nl >= 0 {
			ctxEnd += nl + 1
		} else {
			ctxEnd = len(fSuf)
		}
		nAfter++
	}
	ctxAfter := fSuf[:ctxEnd]

	p := bytes.Count(from[:linePref], []byte{'\n'})
	fromLine := p - nBefore
	oldN := nBefore + gitLineCount(fMid) + nAfter
	newN := nBefore + gitLineCount(tMid) + nAfter

	var w strings.Builder
	w.Grow(len(path)*4 + 96 + len(ctxBefore) + len(fMid) + len(tMid) + len(ctxAfter) + (oldN+newN)*2)
	writePatchHeader(&w, path)
	writeHunkHeader(&w, fromLine, oldN, fromLine, newN)
	writePatchBytes(&w, ' ', ctxBefore)
	writePatchBytes(&w, '-', fMid)
	writePatchBytes(&w, '+', tMid)
	writePatchBytes(&w, ' ', ctxAfter)
	return w.String()
}

// writePatchHeader 零额外分配写入 diff --git / --- / +++ 三行头。
func writePatchHeader(w *strings.Builder, path string) {
	if !pathNeedsQuote(path) {
		w.WriteString("diff --git a/")
		w.WriteString(path)
		w.WriteString(" b/")
		w.WriteString(path)
		w.WriteString("\n--- a/")
		w.WriteString(path)
		w.WriteString("\n+++ b/")
		w.WriteString(path)
		w.WriteByte('\n')
		return
	}
	an, bn := patchName("a/", path), patchName("b/", path)
	w.WriteString("diff --git ")
	w.WriteString(an)
	w.WriteByte(' ')
	w.WriteString(bn)
	w.WriteString("\n--- ")
	w.WriteString(an)
	w.WriteString("\n+++ ")
	w.WriteString(bn)
	w.WriteByte('\n')
}

// writeHunkHeader 零分配写入 "@@ -a,b +c,d @@\n"。
func writeHunkHeader(w *strings.Builder, oldStart, oldN, newStart, newN int) {
	var buf [64]byte
	b := append(buf[:0], "@@ -"...)
	b = appendHunkRange(b, oldStart, oldN)
	b = append(b, " +"...)
	b = appendHunkRange(b, newStart, newN)
	b = append(b, " @@\n"...)
	w.Write(b)
}

func appendHunkRange(b []byte, start, n int) []byte {
	switch n {
	case 0:
		b = strconv.AppendInt(b, int64(start), 10)
		return append(b, ",0"...)
	case 1:
		return strconv.AppendInt(b, int64(start+1), 10)
	}
	b = strconv.AppendInt(b, int64(start+1), 10)
	b = append(b, ',')
	return strconv.AppendInt(b, int64(n), 10)
}

// gitLineCount 按 gitLines 的规则数 data 有几行（空切片为 0，末尾无 '\n' 的最后一行照算）。
func gitLineCount(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// writePatchBytes 把 data 里的每一行加上 prefix 写进 w；末尾没有 '\n' 时补 Git 的无换行标记。
func writePatchBytes(w *strings.Builder, prefix byte, data []byte) {
	for len(data) > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			w.WriteByte(prefix)
			w.Write(data[:i+1])
			data = data[i+1:]
		} else {
			w.WriteByte(prefix)
			w.Write(data)
			w.WriteString("\n\\ No newline at end of file\n")
			return
		}
	}
}

// LineEdit 是按行的一处改动（行级暂存）：把第 Start 到 End 行（从 0 起，不含 End，和 Diff 视图的行号一样）
// 换成 With。With 的每行带着自己的换行（git 分行的算法，见 gitLines）；为空是删掉这几行，Start == End 是插在第 Start 行前面。
type LineEdit struct {
	Start, End int
	With       []string
}

// LinesPatch 是把 edits 套到 path 的 old 上的补丁（git diff 的格式）：每处改动一块，上下各带 HunkContext 行，
// 隔得近（中间没改的不超过 2×HunkContext 行）的并成一块。edits 要按 Start 排好、互不重叠，行号超出 old 时为 ""；
// 什么都没改也是 ""。套完以后除了最后一行都得有换行：没有换行的最后一行后面插了东西，就把它也算进改动、补上换行。
func LinesPatch(path string, old []byte, edits []LineEdit) string {
	return linesPatch(path, gitLines(old), edits)
}

// LinesPatchFrom 同 LinesPatch，直接复用调用方已经用 Lines 分好的行切片，避免对大文件重复分行。
func LinesPatchFrom(path string, lines []string, edits []LineEdit) string {
	return linesPatch(path, lines, edits)
}

func linesPatch(path string, a []string, edits []LineEdit) string {
	var es []LineEdit
	for _, e := range edits {
		if e.Start < 0 || e.Start > e.End || e.End > len(a) || len(es) > 0 && e.Start < es[len(es)-1].End {
			return ""
		}
		if e.Start == e.End && len(e.With) == 0 {
			continue
		}
		if k := len(es) - 1; k >= 0 && es[k].End == e.Start { // 挨着的并起来
			es[k].End, es[k].With = e.End, append(es[k].With, e.With...)
			continue
		}
		e.With = slices.Clone(e.With)
		es = append(es, e)
	}
	// 保留 CRLF 文件的换行风格（原本有 \r\n 或改动行带 \r\n 时补 \r\n，不硬补裸 \n）
	eol := detectEOL(a, es)
	// 没换行的最后一行后面接着写：把它也算进改动、补上换行（这样可能和前一处挨上）
	if k, n := len(es)-1, len(a); k >= 0 && es[k].Start == n && n > 0 && !strings.HasSuffix(a[n-1], "\n") {
		e := &es[k]
		e.Start--
		e.With = append([]string{a[n-1] + eol}, e.With...)
		if k > 0 && es[k-1].End == e.Start {
			es[k-1].End, es[k-1].With = e.End, append(es[k-1].With, e.With...)
			es = es[:k]
		}
	}
	for i := range es { // 后面还有行的，自己的最后一行要有换行
		e := &es[i]
		for j, l := range e.With {
			if !strings.HasSuffix(l, "\n") && (j < len(e.With)-1 || e.End < len(a)) {
				e.With[j] = l + eol
			}
		}
	}
	if len(es) == 0 {
		return ""
	}
	var w strings.Builder
	an, bn := patchName("a/", path), patchName("b/", path)
	fmt.Fprintf(&w, "diff --git %s %s\n--- %s\n+++ %s\n", an, bn, an, bn)
	line := func(prefix byte, l string) {
		w.WriteByte(prefix)
		w.WriteString(l)
		if !strings.HasSuffix(l, "\n") {
			w.WriteString("\n\\ No newline at end of file\n")
		}
	}
	delta := 0 // 前面的块让新的一边多了（少了）几行
	for i := 0; i < len(es); {
		j := i + 1
		for j < len(es) && es[j].Start-es[j-1].End <= 2*HunkContext {
			j++
		}
		group := es[i:j]
		from := max(0, group[0].Start-HunkContext)
		to := min(len(a), group[len(group)-1].End+HunkContext)
		grow := 0
		for _, e := range group {
			grow += len(e.With) - (e.End - e.Start)
		}
		fmt.Fprintf(&w, "@@ -%s +%s @@\n", hunkRange(from, to-from), hunkRange(from+delta, to-from+grow))
		pos := from
		for _, e := range group {
			for _, l := range a[pos:e.Start] {
				line(' ', l)
			}
			for _, l := range a[e.Start:e.End] {
				line('-', l)
			}
			for _, l := range e.With {
				line('+', l)
			}
			pos = e.End
		}
		for _, l := range a[pos:to] {
			line(' ', l)
		}
		delta += grow
		i = j
	}
	return w.String()
}

// Lines 按 git 的算法分行（LineEdit.With 要的那种）：每行带着自己的 "\n"，最后一行没有 "\n" 时就是没有。
// 以 "\n" 结尾的文件比 Diff 视图少一行（视图把最后那个换行后面的空行也算一行）。
func Lines(data []byte) []string { return gitLines(data) }

// gitLines 按 git 的算法分行：每行带着自己的 "\n"，最后一行没有 "\n" 时就是没有。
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

// detectEOL 从原文件或改动行里判断换行符（CRLF 文件补 "\r\n"，其余 "\n"）。
func detectEOL(a []string, es []LineEdit) string {
	for _, l := range a {
		if strings.HasSuffix(l, "\r\n") {
			return "\r\n"
		}
		if strings.HasSuffix(l, "\n") {
			return "\n"
		}
	}
	for _, e := range es {
		for _, l := range e.With {
			if strings.HasSuffix(l, "\r\n") {
				return "\r\n"
			}
			if strings.HasSuffix(l, "\n") {
				return "\n"
			}
		}
	}
	return "\n"
}

// pathNeedsQuote 是补丁头路径是否需要引号转义（含引号、反斜杠、控制字符、" b/" 或尾随空格）。
func pathNeedsQuote(path string) bool {
	if strings.Contains(path, " b/") || strings.HasSuffix(path, " ") {
		return true
	}
	for i := 0; i < len(path); i++ {
		if ch := path[i]; ch == '"' || ch == '\\' || ch < 0x20 || ch == 0x7f {
			return true
		}
	}
	return false
}

// patchName 是补丁头里的文件名：有引号、反斜杠、控制字符，或含 " b/" / 尾随空格（git apply 解析易歧义）时加引号转义。
func patchName(prefix, path string) string {
	name := prefix + path
	if !pathNeedsQuote(path) && !pathNeedsQuote(prefix) {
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
