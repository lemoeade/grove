package ged

import (
	"fmt"
	"github.com/lemoeade/grove/internal/text"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// 行从哪来：文件标签、Diff 把缓冲区交给 ged（SetBuffer / SetBuffers），ged 按缓冲区的版本号自己决定要不要重新取行，
// 调用方不再每帧自己拷一份行。ged 自己改缓冲区（打字、粘贴、删）时直接把改的那段拼进已有的行里（spliceLines），
// 不再整篇重新取一遍：没改的行还是原来那些 string，一次键入只挪一遍行切片的头（每行 16 字节），不再给每行分配一份；
// 下一帧调用方再交来同一个缓冲区时版本号已经对上，什么都不做。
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

// SetBuffer 换上缓冲区 b 的内容（单栏编辑器用）：版本号和上次一样就什么都不做，返回内容变了没有。
func (d *Diff) SetBuffer(b *text.Buffer, lang *editor.Language) bool {
	return d.SetText(bufKey{b, b.Version()}, func() []string { return linesOf(b) }, lang)
}

// SetBuffers 换上两边缓冲区的内容（Diff 用）：两边的版本号都和上次一样就什么都不做，返回重新对齐了没有。
func (d *Diff) SetBuffers(old, new *text.Buffer, lang *editor.Language) bool {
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

// spliceLines 是把 lines 里 [a, b) 换成 text 以后的行：改的那几行重新切，别的行原样留着（同一个 string）。
func spliceLines(lines []string, a, b pos, text string) []string {
	mid := strings.Split(lines[a.line][:a.off]+text+lines[b.line][b.off:], "\n")
	out := make([]string, 0, len(lines)-(b.line-a.line+1)+len(mid))
	out = append(out, lines[:a.line]...)
	out = append(out, mid...)
	return append(out, lines[b.line+1:]...)
}

// edited 在 ged 自己把 s.Buf 从第 pre 版改成现在（[a, b) 换成了 text）以后更新新的一边：行本来就是第 pre 版的就拼，
// 不是（别处也改过）就整篇重取。
func (d *Diff) edited(s *Style, pre uint64, a, b pos, text string) {
	if !d.synced(s.Buf, pre) || len(d.lines[1]) == 0 {
		d.reload(s)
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
