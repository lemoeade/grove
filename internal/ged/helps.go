package ged

import (
	"cmp"
	"slices"
	"sort"

	"github.com/lemoeade/grove/internal/text"
)

// 打字、回车、粘贴以后编辑器自己接着做的几下：接着写注释和列表（goon.go）、补上结束标签（tags.go）、把 else / end / case 退一档
// （outdent.go）、把贴来的几行挪到那里的缩进（clip.go）。每个光标上先做完按键本来的那一下，再从头走一轮做这些：它们另成一步撤销，不合意按一次 ⌘Z 只撤掉它们。

// Typing 是打字、回车以后要接着做哪几下（设置里各有开关），和这个文件里的标签怎么写。
type Typing struct {
	Continue  bool    // 在注释、Markdown 的列表和引用里回车时接着写它的记号
	CloseTags bool    // 打完开始标签的 > 就补上结束标签
	Tags      TagKind // 见 TagsIn
	// PasteIndent 是贴几行代码时整块挪到那里的缩进（clip.go）
	PasteIndent bool
}

// helping 是正在做、刚做完的这几下。
type helping struct {
	turn     int      // 这一轮正在第几个光标上（按位置排）
	helps    []help   // 这一轮记下的，从下往上
	paired   []paired // 这一轮补了右括号、引号的光标
	closers  closers
	helped   []selection     // 上一次接着做以前的光标，撤掉那一步时放回去，接着打
	helpedAt uint64          // 那次做完缓冲区是哪一版
	dedents  []dedent        // 刚退过缩进的几行，接着打的字不再是那个词时退回去
	dedVer   uint64          // 退完缓冲区是哪一版：中间改过别的就不管了
	opened   map[string]bool // 这一轮里哪些标签还没关（openTag）
}

// help 是第 i 个光标上接着做的一下。做的时候 d.sel 是那个光标。
type help struct {
	i  int
	do func()
}

// later 记下在现在这个光标上接着做的一下。
func (d *editLayer) later(do func()) { d.helps = append(d.helps, help{d.turn, do}) }

// typeIn 在每个光标上打 t（一个字，或输入法上屏的一段）。
func (d *Diff) typeIn(s *Style, t string) {
	d.closers.follow(d.at[1])
	d.helps, d.paired, d.opened = d.helps[:0], d.paired[:0], nil
	if d.dedVer != s.Buf.Version() {
		d.dedents = nil
	}
	n := len(d.extra) + 1
	d.eachCursor(s, func(i int) {
		d.turn = i
		d.typeChar(s, t)
	})
	d.keepPairs(n)
	d.dedents = nil
	d.helpOut(s, n)
	d.dedVer = s.Buf.Version()
}

// helpOut 做掉这一轮记下的那几下。n 是按键前有几个光标：并掉了几个就对不上谁是谁，都不做。
func (d *Diff) helpOut(s *Style, n int) {
	hs := d.helps
	d.helps = nil
	if len(hs) == 0 || len(d.extra)+1 != n {
		return
	}
	before, ver := d.snapSel(), s.Buf.Version()
	d.eachCursor(s, func(i int) { // 也是从下往上
		if len(hs) > 0 && hs[0].i == i {
			d.turn = i
			hs[0].do()
			hs = hs[1:]
		}
	})
	if v := s.Buf.Version(); v != ver {
		d.helped, d.helpedAt = before, v
	}
}

// paired 是第 i 个光标上刚补了右边那个，左边那个占 n 个字节。
type paired struct{ i, n int }

// closers 记着打左括号、引号时自动补上的右边那个：打字时只有它们能跳过去，文件里本来就有的照常打。
// 记的是在 at 那一版里的位置，用的时候才挪到现在（几千个光标时不能每改一处挪一遍）。
type closers struct {
	at  text.Snapshot
	all []autoPair // 按右边那个的位置排
}

type autoPair struct{ open, close int }

// follow 挪到 now 那一版；左右哪个改掉了就不记了。
func (c *closers) follow(now text.Snapshot) {
	if len(c.all) == 0 {
		c.at = text.Snapshot{}
		return
	}
	es := now.Since(c.at)
	c.at = now
	if len(es) == 0 {
		return
	}
	left := c.all[:0]
	for _, p := range c.all {
		open, ok := es.Kept(p.open, p.open+1)
		if close, ok2 := es.Kept(p.close, p.close+1); ok && ok2 {
			left = append(left, autoPair{open, close})
		}
	}
	c.all = left
}

// has 是 p 后面正好是自动补上的那个。p 在 at 那一版里：几个光标从下往上打，下面打的字不挪上面的。
func (c *closers) has(p pos) bool {
	if len(c.all) == 0 {
		return false
	}
	_, ok := slices.BinarySearchFunc(c.all, offsetIn(c.at, p), func(p autoPair, off int) int { return cmp.Compare(p.close, off) })
	return ok
}

// offsetIn 是新的一边的 p 在 at 那一版里的偏移。
func offsetIn(at text.Snapshot, p pos) int { return at.LineStart(p.line) + p.off }

// keepPairs 记下这一轮补的：光标现在就停在右边那个前面。
func (d *Diff) keepPairs(n int) {
	d.closers.follow(d.at[1])
	if len(d.paired) == 0 || len(d.extra)+1 != n {
		return
	}
	d.closers.at = d.at[1]
	all, _ := d.cursors()
	for _, p := range d.paired {
		off := offsetIn(d.at[1], all[p.i].b)
		d.closers.all = append(d.closers.all, autoPair{off - p.n, off})
	}
	slices.SortFunc(d.closers.all, func(a, b autoPair) int { return cmp.Compare(a.close, b.close) })
}

// leavePairs 在接了一个输入以后把光标走出去了的那些忘掉（像 VS Code）：回头再来，那个右括号就是文件里的字了。
func (d *Diff) leavePairs() {
	if len(d.closers.all) == 0 || len(d.lines[1]) == 0 {
		return
	}
	d.closers.follow(d.at[1])
	all, _ := d.cursors()
	offs := make([]int, len(all))
	for i, c := range all {
		offs[i] = offsetIn(d.at[1], d.clampPos(c.b))
	}
	slices.Sort(offs)
	d.closers.all = slices.DeleteFunc(d.closers.all, func(p autoPair) bool {
		i := sort.SearchInts(offs, p.open+1)
		return i == len(offs) || offs[i] > p.close
	})
}
