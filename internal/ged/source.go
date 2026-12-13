package ged

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// 行从哪来：文件标签、Diff 把缓冲区交给 ged（SetBuffer / SetBuffers），ged 按缓冲区的版本号自己决定要不要重新取行，
// 调用方不再每帧自己拷一份行。单栏编辑器在 ged 自己改缓冲区（打字、粘贴、删）时直接就地修改行切片
// （同格打字 0 B 切片分配，增删行优先复用冗余容量或几何扩容），并直接走 applyPlainEdit 跳过整篇 diff 扫描；
// 下一帧调用方再交来同一个缓冲区时版本号已经对上，快速路径零分配直接返回。
//
// 每行常驻的开销（预算）：行本身（一份正文 + 每行 16 字节的头）、rows（每行一个 Row）、每边的分词状态和括号层数
// （各 8 字节，只算到画过的最后一行）。

// bufKey 是 SetBuffer 的 key：缓冲区和版本。
type bufKey struct {
	buf *text.Buffer
	ver uint64
}

// bufsKey 是 SetBuffers 的 key：两边的缓冲区和版本。
type bufsKey struct {
	old, new       *text.Buffer
	oldVer, newVer uint64
}

// verifySplice 为真时每次拼完都和缓冲区整篇比一遍，对不上就 panic（测试里打开）。
var verifySplice bool

// SetBuffer 换上缓冲区 b 的内容（单栏编辑器用）：版本号和上次一样就什么都不做（快路不装箱 key、不分配闭包），返回内容变了没有。
func (d *Diff) SetBuffer(b *text.Buffer, lang *editor.Language) bool {
	if d.aligned != nil && d.lang == lang {
		if k, ok := d.key.(bufKey); ok && k.buf == b && k.ver == b.Version() {
			return false
		}
	}
	return d.SetText(bufKey{b, b.Version()}, func() []string { return linesOf(b) }, lang)
}

// SetBuffers 换上两边缓冲区的内容（Diff 用）：两边的版本号都和上次一样就什么都不做（快路零分配），返回重新对齐了没有。
func (d *Diff) SetBuffers(old, new *text.Buffer, lang *editor.Language) bool {
	if d.aligned != nil && d.lang == lang {
		if k, ok := d.key.(bufsKey); ok && k.old == old && k.new == new && k.oldVer == old.Version() && k.newVer == new.Version() {
			return false
		}
	}
	return d.Set(bufsKey{old, new, old.Version(), new.Version()}, func() (o, n []string) {
		return linesOf(old), linesOf(new)
	}, lang)
}

// synced 说新的一边的行是不是缓冲区 b 的第 ver 版（key 记着的就是它）。
func (d *viewCore) synced(b *text.Buffer, ver uint64) bool {
	switch k := d.key.(type) {
	case bufKey:
		return k.buf == b && k.ver == ver
	case bufsKey:
		return k.new == b && k.newVer == ver
	}
	return false
}

// keyTo 在新的一边的行已经和缓冲区 b 现在的样子一样以后，把 key 记的版本跟上（下一帧 SetBuffer 就不再重取）。
func (d *viewCore) keyTo(b *text.Buffer) {
	switch k := d.key.(type) {
	case bufKey:
		if k.buf == b {
			k.ver = b.Version()
			d.key = k
		}
	case bufsKey:
		if k.new == b {
			k.newVer = b.Version()
			d.key = k
		}
	}
}

// spliceLines 是把 lines 里 [a, b) 换成 text 以后的行（纯函数，不改输入）：改的那几行重新切，别的行原样留着（同一个 string）。
func spliceLines(lines []string, a, b pos, text string) []string {
	mid := strings.Split(lines[a.line][:a.off]+text+lines[b.line][b.off:], "\n")
	out := make([]string, 0, len(lines)-(b.line-a.line+1)+len(mid))
	out = append(out, lines[:a.line]...)
	out = append(out, mid...)
	return append(out, lines[b.line+1:]...)
}

// spliceLinesBatch 一次把多处按位置排好、互不重叠的改动拼进 lines，只扫一遍、分配一次行切片；
// 不含换行的单行插入跳过 strings.Split。
func spliceLinesBatch(lines []string, edits []batchEdit) []string {
	if len(edits) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	curLine := 0
	for i := 0; i < len(edits); {
		e := edits[i]
		if e.a.line > curLine {
			out = append(out, lines[curLine:e.a.line]...)
		}
		var b strings.Builder
		hasNL := strings.IndexByte(e.ins, '\n') >= 0
		endPos := e.b
		nextIdx := i + 1
		// 绝大多数多光标场景是每行一处单行插入：预估最终长度避免 Builder 反复扩容
		if !hasNL && e.a.line == endPos.line && (nextIdx >= len(edits) || edits[nextIdx].a.line != endPos.line) {
			b.Grow(len(lines[e.a.line]) - (endPos.off - e.a.off) + len(e.ins))
		}
		b.WriteString(lines[e.a.line][:e.a.off])
		b.WriteString(e.ins)
		i = nextIdx
		for i < len(edits) && edits[i].a.line == endPos.line {
			nx := edits[i]
			if !hasNL && strings.IndexByte(nx.ins, '\n') >= 0 {
				hasNL = true
			}
			b.WriteString(lines[endPos.line][endPos.off:nx.a.off])
			b.WriteString(nx.ins)
			endPos = nx.b
			i++
		}
		b.WriteString(lines[endPos.line][endPos.off:])
		s := b.String()
		if hasNL {
			out = append(out, strings.Split(s, "\n")...)
		} else {
			out = append(out, s)
		}
		curLine = endPos.line + 1
	}
	if curLine < len(lines) {
		out = append(out, lines[curLine:]...)
	}
	return out
}

// editedBatch 在多光标批量改完缓冲区后一次拼出新行并只触发一次 update / refold / search。
func editedBatch(d *Diff, s *Style, pre uint64, edits []batchEdit) {
	if !d.synced(s.Buf, pre) || len(d.lines[1]) == 0 {
		d.reload(s)
		return
	}
	now := spliceLinesBatch(d.lines[1], edits)
	if verifySplice {
		if want := linesOf(s.Buf); !slices.Equal(now, want) {
			panic(fmt.Sprintf("ged: batch spliced lines differ from the buffer: %q vs %q", now, want))
		}
	}
	d.update(d.lines[0], now)
	d.keyTo(s.Buf)
}

// edited 在 ged 自己把 s.Buf 从第 pre 版改成现在（[a, b) 换成了 text）以后更新新的一边：
// 非多光标循环时就地修改 d.lines[1] 并直通 applyPlainEdit / applyDiffEdit（零 []string 拷贝、跳过整篇比较）；
// 其他情况走纯 spliceLines + update；版本对不上时整篇重取。
func (d *Diff) edited(s *Style, pre uint64, a, b pos, text string) {
	if !d.synced(s.Buf, pre) || len(d.lines[1]) == 0 {
		d.reload(s)
		return
	}
	if !d.inMulti && d.aligned != nil {
		apply := applyDiffEdit
		if d.plain {
			apply = applyPlainEdit
		}
		if a.line == b.line && strings.IndexByte(text, '\n') < 0 {
			old := d.lines[1][a.line]
			next := old[:a.off] + text + old[b.off:]
			if next != old {
				d.lines[1][a.line] = next
				if verifySplice {
					if want := linesOf(s.Buf); !slices.Equal(d.lines[1], want) {
						panic(fmt.Sprintf("ged: in-place line edit differs from the buffer: %q vs %q", d.lines[1], want))
					}
				}
				apply(d, a.line, 1, 1)
			}
			d.keyTo(s.Buf)
			return
		}
		lines := d.lines[1]
		del := b.line - a.line + 1
		mid := strings.Split(lines[a.line][:a.off]+text+lines[b.line][b.off:], "\n")
		add := len(mid)
		n := len(lines)
		newLen := n - del + add
		if add > del {
			if cap(lines) >= newLen {
				lines = lines[:newLen]
				copy(lines[a.line+add:], lines[b.line+1:n])
				copy(lines[a.line:], mid)
			} else {
				// 几何扩容，后续连续换行不再反复整表拷贝
				newCap := max(newLen, n+n/4+16)
				out := make([]string, newLen, newCap)
				copy(out, lines[:a.line])
				copy(out[a.line:], mid)
				copy(out[a.line+add:], lines[b.line+1:])
				lines = out
			}
		} else {
			copy(lines[a.line:], mid)
			if add < del {
				copy(lines[a.line+add:], lines[b.line+1:])
				clear(lines[newLen:n]) // 清空尾部旧 string 引用，避免内存滞留
				lines = lines[:newLen]
			}
		}
		d.lines[1] = lines
		if d.plain {
			d.lines[0] = lines
		}
		if verifySplice {
			if want := linesOf(s.Buf); !slices.Equal(d.lines[1], want) {
				panic(fmt.Sprintf("ged: in-place spliced lines differ from the buffer: %q vs %q", d.lines[1], want))
			}
		}
		apply(d, a.line, del, add)
		d.keyTo(s.Buf)
		return
	}
	now := spliceLines(d.lines[1], a, b, text)
	if verifySplice {
		if want := linesOf(s.Buf); !slices.Equal(now, want) {
			panic(fmt.Sprintf("ged: spliced lines differ from the buffer: %q vs %q", now, want))
		}
	}
	d.update(d.lines[0], now)
	d.keyTo(s.Buf)
}
