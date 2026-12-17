package ged

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// 行从哪来：文件标签、Diff 把缓冲区交给 ged（SetBuffer / SetBuffers），ged 按缓冲区的版本号自己决定要不要重新取行。
// ged 自己改缓冲区（打字、粘贴、删）时跟着只换改了的那几行（edited），版本号也跟上（keyTo），不整篇重取、重比。
// 换了行以后，跟着行走的东西分两步跟上：分词状态每改一次就更新（touch，后面的改动要用），别的（对齐、折叠、排好的字、
// 显示的行、查找）等 flush：几个光标一起改字时都改完了才做一次。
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

// verifyLines 为真时每次改完字都和缓冲区整篇比一遍，对不上就 panic（测试里打开）。
var verifyLines bool

// SetBuffer 换上缓冲区 b 的内容（单栏编辑器用）：版本号和上次一样就什么都不做，返回内容变了没有。
func (d *Diff) SetBuffer(b *text.Buffer, lang *editor.Language) bool {
	return d.SetText(bufKey{b, b.Version()}, func() []string { return text.Lines(b) }, lang)
}

// SetBuffers 换上两边缓冲区的内容（Diff 用）：两边的版本号都和上次一样就什么都不做，返回重新对齐了没有。
func (d *Diff) SetBuffers(old, new *text.Buffer, lang *editor.Language) bool {
	return d.Set(bufsKey{old, new, old.Version(), new.Version()}, func() (o, n []string) {
		return text.Lines(old), text.Lines(new)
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

// edited 在 ged 自己把 s.Buf 从第 pre 版改成现在（[a, b) 换成了 text）以后更新新的一边；版本对不上（别处也改过）时
// 整篇重取。
func (d *Diff) edited(s *Style, pre uint64, a, b pos, text string) {
	if d.aligned == nil || !d.synced(s.Buf, pre) || len(d.lines[1]) == 0 {
		d.reload(s)
		return
	}
	lines := d.lines[1]
	now := strings.Split(lines[a.line][:a.off]+text+lines[b.line][b.off:], "\n")
	e := lineEdit{at: a.line, del: b.line - a.line + 1, add: len(now)}
	d.lines[1] = slices.Replace(lines, e.at, e.at+e.del, now...)
	if d.plain {
		d.lines[0] = d.lines[1]
	}
	d.keyTo(s.Buf)
	d.search.follow(change{a, b, after(a, text)}.mapPos)
	d.pending = append(d.pending, d.touch(e))
	if !d.inMulti { // 几个光标一起改字：都改完了再 flush
		d.verify(s.Buf)
		d.flush()
	}
}

// verify 在测试里（verifyLines）看新的一边的行和缓冲区一样不一样。
func (d *diffLayer) verify(b *text.Buffer) {
	if !verifyLines {
		return
	}
	if want := text.Lines(b); !slices.Equal(d.lines[1], want) {
		panic(fmt.Sprintf("ged: edited lines differ from the buffer: %q vs %q", d.lines[1], want))
	}
}

// lineEdit 是新的一边第 at 行起的 del 行换成了 add 行；换完以后从第 same 行起颜色没变（touch 填）。
type lineEdit struct{ at, del, add, same int }

// then 把 e 和它之后的 n（n 的行号是 e 以后的）合成一次，盖住两处和它们中间的行。
func (e lineEdit) then(n lineEdit) lineEdit {
	above, below := max(e.at-n.at, 0), max(n.at+n.del-e.at-e.add, 0)
	return lineEdit{at: e.at - above, del: e.del + above + below, add: e.add + above + below + n.add - n.del}
}

// touch 在新的一边的行（d.lines[1]）按 e 换好以后更新分词状态，返回填好 same 的 e；别的记在 pending 里等 flush。
func (d *diffLayer) touch(e lineEdit) lineEdit {
	e.same = d.resync(1, e.at, e.del, e.add)
	return e
}

// flush 让别的跟着行走的东西跟上 pending 里的改动；旧的一边、折叠的展开、滚动位置都不动。
func (d *Diff) flush() {
	edits := d.pending
	if len(edits) == 0 {
		return
	}
	d.pending = nil
	e := edits[0] // 盖住每一处的一次改动
	for _, next := range edits[1:] {
		e = e.then(next)
	}
	if d.plain {
		d.fold.shift(edits)
	} else { // 接着上次的对齐重算改动
		if d.al == nil {
			d.al = linediff.NewAligner(d.lines[0], d.lines[1], d.trim)
		} else {
			d.al.Edit(d.lines[1], e.at, e.del, e.add)
		}
		d.setAligned(d.al.Rows(d.lines[0], d.lines[1]))
		d.nav.clamp()
	}
	d.cache.edited(edits)
	d.guide.last = block{}
	d.clampCursors()
	flat := d.plain && d.rows == nil
	d.layRows()
	if flat && d.rows == nil { // 前后都没折：每行占几个屏幕行只换改了的那几行
		d.wrap.edited(e)
	} else {
		d.wrap.redo()
	}
	d.search.edited(e)
}
