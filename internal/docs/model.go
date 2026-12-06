package docs

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/text"
)

// 编辑模型：文件标签的光标、选择、只读、诊断和编辑器选项，Grove 自己记（不靠 mygo 的 editor.State）。画的是 ui 的
// ged 编辑器，ged 改了光标推过来、App 挪了光标 ged 下一帧拉过去（ui/gedfile.go 的 edPull / edPush）。
//
// 位置都是缓冲区的字节偏移，记着是按哪一版文字算的（rev / ver）。之后缓冲区被别处改了（格式化、重命名、撤销、
// 语言服务器的编辑……），读的时候拿那一版和现在的比出改了哪一段（前后相同的部分之外），把位置挪过来：
// 在改动前面的不动，在后面的跟着挪，在改动里面的夹进改了的那段。

// Revision 是一版文字：text.Snapshot，或者 StringRev（检查、语言服务器按它算位置的那份字）。
type Revision interface {
	Len() int
	Slice(start, end int) string
}

// chunkRev 是能按底层块零拷贝遍历的 Revision（text.Snapshot 和 StringRev 都实现它）。
type chunkRev interface {
	Revision
	Chunks(start, end int, fn func(string) bool)
}

// StringRev 是一段字当 Revision 用。
type StringRev string

func (s StringRev) Len() int                    { return len(s) }
func (s StringRev) Slice(start, end int) string { return string(s)[start:end] }
func (s StringRev) Chunks(start, end int, fn func(string) bool) {
	start = max(0, min(start, len(s)))
	end = max(start, min(end, len(s)))
	if start < end {
		fn(string(s)[start:end])
	}
}

// editModel 是 Doc 里的编辑模型。
type editModel struct {
	sels    []text.Selection // 主选择最后（不一定按位置排）；空为光标在开头
	selRev  Revision         // sels 按哪一版文字算的
	selBuf  *text.Buffer
	selVer  uint64
	diags   []text.Diagnostic
	diagRev Revision
	diagBuf *text.Buffer
	diagVer uint64
	opts    EditorOpts
}

// rebase 是 rev 那一版里的偏移在 now 里挪到哪：前面 pre 个字节、后面 suf 个字节两版一样，中间换了。
type rebase struct {
	pre, oldEnd, newEnd int // 改动在旧的一版是 [pre, oldEnd)，在新的一版是 [pre, newEnd)
}

func (r rebase) at(off int) int {
	switch {
	case off < r.pre:
		return off
	case off >= r.oldEnd: // 纯插入（pre == oldEnd）时插在它前面的字把它往后推
		return off + r.newEnd - r.oldEnd
	case off == r.pre:
		return off
	}
	return min(off, r.newEnd)
}

// diffRevs 比出 old 和 now 前后相同的部分。两边都能按块读时直接走 Chunks（共享绳叶 O(1) 指针相等跳过、零分配），
// 否则回退到按 64 KB 切片比；两版一样时 pre 是全长。
func diffRevs(old, now Revision) rebase {
	if a, ok := old.(text.Snapshot); ok {
		if b, ok := now.(text.Snapshot); ok {
			return diffSnapRevs(a, b)
		}
	}
	if a, ok := old.(chunkRev); ok {
		if b, ok := now.(chunkRev); ok {
			return diffChunkRevs(a, b)
		}
	}
	return diffRevsSlice(old, now)
}

// firstDiffByte 返回等长但内容不同的 a、b 的第一个差异字节位置。
func firstDiffByte(a, b string) int {
	lo, hi := 0, len(a)
	for hi-lo > 32 {
		mid := lo + (hi-lo)/2
		if a[lo:mid] == b[lo:mid] {
			lo = mid
		} else {
			hi = mid
		}
	}
	for lo < hi && a[lo] == b[lo] {
		lo++
	}
	return lo
}

// lastDiffByte 返回等长但内容不同的 a、b 的最后一个差异字节位置。
func lastDiffByte(a, b string) int {
	lo, hi := 0, len(a)
	for hi-lo > 32 {
		mid := lo + (hi-lo)/2
		if a[mid:hi] == b[mid:hi] {
			hi = mid
		} else {
			lo = mid
		}
	}
	for i := hi - 1; i >= lo; i-- {
		if a[i] != b[i] {
			return i
		}
	}
	return lo
}

// diffSnapRevs 是 (text.Snapshot, text.Snapshot) 的具体类型快路径：避免接口分派导致闭包逃逸，实现全程零分配。
func diffSnapRevs(old, now text.Snapshot) rebase {
	const blk = 64 << 10
	n, m := old.Len(), now.Len()
	lim := min(n, m)

	// 1. 公共前缀：按绳块流式比对，共享的叶节点靠字符串底指针相等直接跳过
	pre := 0
	var curA string
	mismatch := false
	var preOldByte, preNewByte byte
	old.Chunks(0, lim, func(sa string) bool {
		curA = sa
		now.Chunks(pre, pre+len(sa), func(sb string) bool {
			k := len(sb)
			if curA[:k] == sb {
				pre += k
				curA = curA[k:]
				return true
			}
			i := firstDiffByte(curA[:k], sb)
			preOldByte, preNewByte = curA[i], sb[i]
			pre += i
			mismatch = true
			return false
		})
		return !mismatch
	})
	// 退回到合法的 UTF-8 字符边界：换掉同首字节的多字节字符（如 中→人 共用 0xE4）时不把偏移劈在字符中间
	if pre > 0 && pre < lim && (!utf8.RuneStart(preOldByte) || !utf8.RuneStart(preNewByte)) {
		lo := max(0, pre-utf8.UTFMax)
		var win [utf8.UTFMax]byte
		pos := 0
		old.Chunks(lo, pre, func(s string) bool {
			pos += copy(win[pos:], s)
			return true
		})
		pre--
		for pre > lo && !utf8.RuneStart(win[pre-lo]) {
			pre--
		}
	}

	// 2. 公共后缀：按 64 KB 块倒着走，块内按 Chunks 扫，整块一致直接跳过，遇到首个不一致块记下最靠右的差异字节
	suf := 0
	rem := lim - pre
	var rel, lastDiff, blkNewStart int
	for suf < rem {
		k := min(blk, rem-suf)
		a0 := n - suf - k
		blkNewStart = m - suf - k
		rel, lastDiff = 0, -1
		old.Chunks(a0, a0+k, func(sa string) bool {
			curA = sa
			now.Chunks(blkNewStart+rel, blkNewStart+rel+len(sa), func(sb string) bool {
				c := len(sb)
				if curA[:c] != sb {
					lastDiff = rel + lastDiffByte(curA[:c], sb)
				}
				rel += c
				curA = curA[c:]
				return true
			})
			return true
		})
		if lastDiff < 0 {
			suf += k
			continue
		}
		suf += k - 1 - lastDiff
		break
	}
	if suf > 0 {
		var b byte
		for suf > 0 {
			old.Chunks(n-suf, n-suf+1, func(s string) bool {
				if len(s) > 0 {
					b = s[0]
				}
				return false
			})
			bo := b
			now.Chunks(m-suf, m-suf+1, func(s string) bool {
				if len(s) > 0 {
					b = s[0]
				}
				return false
			})
			if utf8.RuneStart(bo) && utf8.RuneStart(b) {
				break
			}
			suf--
		}
	}
	return rebase{pre: pre, oldEnd: n - suf, newEnd: m - suf}
}

// diffChunkRevs 通过 chunkRev 接口按块比对（如 StringRev 与 text.Snapshot 之间）。
func diffChunkRevs(old, now chunkRev) rebase {
	const blk = 64 << 10
	n, m := old.Len(), now.Len()
	lim := min(n, m)

	pre := 0
	var curA string
	mismatch := false
	var preOldByte, preNewByte byte
	innerPre := func(sb string) bool {
		k := len(sb)
		if curA[:k] == sb {
			pre += k
			curA = curA[k:]
			return true
		}
		i := firstDiffByte(curA[:k], sb)
		preOldByte, preNewByte = curA[i], sb[i]
		pre += i
		mismatch = true
		return false
	}
	old.Chunks(0, lim, func(sa string) bool {
		curA = sa
		now.Chunks(pre, pre+len(sa), innerPre)
		return !mismatch
	})
	if pre > 0 && pre < lim && (!utf8.RuneStart(preOldByte) || !utf8.RuneStart(preNewByte)) {
		lo := max(0, pre-utf8.UTFMax)
		var win [utf8.UTFMax]byte
		pos := 0
		old.Chunks(lo, pre, func(s string) bool {
			pos += copy(win[pos:], s)
			return true
		})
		pre--
		for pre > lo && !utf8.RuneStart(win[pre-lo]) {
			pre--
		}
	}

	suf := 0
	rem := lim - pre
	var rel, lastDiff, blkNewStart int
	innerSuf := func(sb string) bool {
		k := len(sb)
		if curA[:k] != sb {
			lastDiff = rel + lastDiffByte(curA[:k], sb)
		}
		rel += k
		curA = curA[k:]
		return true
	}
	outerSuf := func(sa string) bool {
		curA = sa
		now.Chunks(blkNewStart+rel, blkNewStart+rel+len(sa), innerSuf)
		return true
	}
	for suf < rem {
		k := min(blk, rem-suf)
		a0 := n - suf - k
		blkNewStart = m - suf - k
		rel, lastDiff = 0, -1
		old.Chunks(a0, a0+k, outerSuf)
		if lastDiff < 0 {
			suf += k
			continue
		}
		suf += k - 1 - lastDiff
		break
	}
	if suf > 0 {
		var b byte
		readByte := func(s string) bool {
			if len(s) > 0 {
				b = s[0]
			}
			return false
		}
		for suf > 0 {
			old.Chunks(n-suf, n-suf+1, readByte)
			bo := b
			now.Chunks(m-suf, m-suf+1, readByte)
			if utf8.RuneStart(bo) && utf8.RuneStart(b) {
				break
			}
			suf--
		}
	}
	return rebase{pre: pre, oldEnd: n - suf, newEnd: m - suf}
}

// diffRevsSlice 是未实现 Chunks 的自定义 Revision 的兜底实现。
func diffRevsSlice(old, now Revision) rebase {
	const blk = 64 << 10
	n, m := old.Len(), now.Len()
	lim := min(n, m)
	pre := 0
	for pre < lim {
		e := min(pre+blk, lim)
		a, b := old.Slice(pre, e), now.Slice(pre, e)
		if a == b {
			pre = e
			continue
		}
		for i := 0; i < len(a); i++ {
			if a[i] != b[i] {
				pre += i
				break
			}
		}
		break
	}
	// 退回到合法的 UTF-8 字符边界：换掉同首字节的多字节字符（如 中→人 共用 0xE4）时不把偏移劈在字符中间
	if pre > 0 && pre < lim {
		tail := old.Slice(max(0, pre-utf8.UTFMax), pre)
		for pre > 0 && len(tail) > 0 && !utf8.RuneStart(old.Slice(pre, pre+1)[0]) {
			pre--
			tail = tail[:len(tail)-1]
		}
	}
	suf := 0
	for suf < lim-pre {
		k := min(blk, lim-pre-suf)
		a, b := old.Slice(n-suf-k, n-suf), now.Slice(m-suf-k, m-suf)
		if a == b {
			suf += k
			continue
		}
		for i := len(a) - 1; i >= 0; i-- {
			if a[i] != b[i] {
				suf += len(a) - 1 - i
				break
			}
		}
		break
	}
	for suf > 0 && (!utf8.RuneStart(old.Slice(n-suf, n-suf+1)[0]) || !utf8.RuneStart(now.Slice(m-suf, m-suf+1)[0])) {
		suf--
	}
	return rebase{pre: pre, oldEnd: n - suf, newEnd: m - suf}
}

// current 是 buf 现在的那一版；rev / buf / ver 记的和它不是一版时返回把位置挪过来的 rebase（ok 为 true）。
func current(buf *text.Buffer, rev Revision, rbuf *text.Buffer, ver uint64) (now text.Snapshot, r rebase, moved bool) {
	now = buf.Snapshot()
	if rbuf == buf && ver == now.Version() || rev == nil {
		return now, rebase{}, false
	}
	return now, diffRevs(rev, now), true
}

// syncSelections 把选择同步到缓冲区现在那一版并返回内部切片（只读，调用方不要改它）；
// 缓冲区与版本都没变时直接返回，不克隆切片也不重新装箱 selRev。
func (d *Doc) syncSelections() []text.Selection {
	if d.Buf == nil {
		return nil
	}
	m := &d.model
	if m.selBuf == d.Buf && len(m.sels) > 0 && m.selVer == d.Buf.Version() {
		return m.sels
	}
	now, r, moved := current(d.Buf, m.selRev, m.selBuf, m.selVer)
	if moved {
		for i, s := range m.sels {
			m.sels[i] = text.Selection{Anchor: r.at(s.Anchor), Head: r.at(s.Head)}
		}
	}
	n := now.Len()
	for i, s := range m.sels {
		m.sels[i] = text.Selection{Anchor: max(0, min(s.Anchor, n)), Head: max(0, min(s.Head, n))}
	}
	m.selRev, m.selBuf, m.selVer = now, d.Buf, now.Version()
	if len(m.sels) == 0 {
		m.sels = []text.Selection{{}}
	}
	return m.sels
}

// selections 是现在的选择（挪到缓冲区现在的那一版，夹进全长），主选择最后；没有记过是开头一个光标。
func (d *Doc) selections() []text.Selection {
	if d.Buf == nil {
		return []text.Selection{{}}
	}
	return slices.Clone(d.syncSelections())
}

// setSelections 换上选择（主选择最后），按缓冲区现在的那一版记。
func (d *Doc) setSelections(sels []text.Selection) {
	if len(sels) == 0 {
		return
	}
	m := &d.model
	m.sels = slices.Clone(sels)
	if d.Buf == nil {
		m.selRev, m.selBuf = nil, nil
		return
	}
	now := d.Buf.Snapshot()
	n := now.Len()
	for i, s := range m.sels {
		m.sels[i] = text.Selection{Anchor: max(0, min(s.Anchor, n)), Head: max(0, min(s.Head, n))}
	}
	m.selRev, m.selBuf, m.selVer = now, d.Buf, now.Version()
}

// sorted 是按位置排好的选择（Doc.Selections 的顺序）。
func sorted(sels []text.Selection) []text.Selection {
	slices.SortStableFunc(sels, func(a, b text.Selection) int { return a.Start() - b.Start() })
	return sels
}

// insert 用 s 换掉每个选择里的字，一步撤销；光标落在换上的字后面。几个选择、s 正好那么多行时一个选择一行。
func (d *Doc) insert(s string) {
	if d.Buf == nil || d.readOnly {
		return
	}
	sels := sorted(d.selections())
	parts := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	each := len(sels) > 1 && len(parts) == len(sels)
	edits := make([]text.Edit, len(sels))
	for i, c := range sels {
		t := s
		if each {
			t = parts[i]
		}
		edits[i] = text.Edit{Start: c.Start(), End: c.End(), Text: t}
	}
	d.Buf.Edit(edits...)
	out := make([]text.Selection, len(sels))
	shift := 0
	for i, e := range edits {
		at := e.Start + shift + len(e.Text)
		out[i] = text.Selection{Anchor: at, Head: at}
		shift += len(e.Text) - (e.End - e.Start)
	}
	d.setSelections(out)
}

// diagnostics 是现在的诊断（挪到缓冲区现在的那一版；整个被改掉的丢掉）。
func (d *Doc) diagnostics() []text.Diagnostic {
	m := &d.model
	if d.Buf == nil || len(m.diags) == 0 {
		return nil
	}
	now, r, moved := current(d.Buf, m.diagRev, m.diagBuf, m.diagVer)
	if moved {
		m.diags = r.diags(m.diags[:0], m.diags)
		m.diagRev, m.diagBuf, m.diagVer = now, d.Buf, now.Version()
	}
	return slices.Clone(m.diags)
}

// diags 把 ds 挪过来追加到 out 后面（out 可以和 ds 共用底层数组）；整个落在改了的那段里的丢掉。
func (r rebase) diags(out, ds []text.Diagnostic) []text.Diagnostic {
	for _, g := range ds {
		if g.Start > r.pre && g.End < r.oldEnd { // 整个在改了的那段里
			continue
		}
		g.Start, g.End = r.at(g.Start), r.at(g.End)
		out = append(out, g)
	}
	return out
}

// MoveDiagnostics 把对着 rev 那一版文字的诊断 ds 挪到 buf 现在的那一版（整个落在之后改了的那段里的丢掉），返回新的一份。
// rev 是 buf 自己的快照、而且就是现在这一版时原样复制。
func MoveDiagnostics(buf *text.Buffer, rev Revision, ds []text.Diagnostic) []text.Diagnostic {
	if len(ds) == 0 {
		return nil
	}
	now := buf.Snapshot()
	if sn, ok := rev.(text.Snapshot); ok && sn.Version() > 0 && sn.Version() == now.Version() && sn.Len() == now.Len() {
		// 两个不同的新缓冲区都可能是 Version()==0 且同长，再抽查头尾避免误判
		const probe = 64
		if sn.Len() == 0 || (sn.Slice(0, min(probe, sn.Len())) == now.Slice(0, min(probe, now.Len())) &&
			sn.Slice(max(0, sn.Len()-probe), sn.Len()) == now.Slice(max(0, now.Len()-probe), now.Len())) {
			return slices.Clone(ds)
		}
	}
	return diffRevs(rev, now).diags(make([]text.Diagnostic, 0, len(ds)), ds)
}
