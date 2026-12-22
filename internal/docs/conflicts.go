package docs

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// ConflictBlock 是文本里的一处冲突标记块（git 合并 / 变基 / 拣选留下的），行号从 0 起：
// Start 是 `<<<<<<< ` 行，Base 是 diff3 的 `||||||| ` 行（没有这一段为 -1），Mid 是 `=======` 行，End 是 `>>>>>>> ` 行。
// 上半 = Start 和 Base（或 Mid）之间，基础 = Base 和 Mid 之间，下半 = Mid 和 End 之间，都不含标记行。
// 上半是 HEAD 那边：合并、拣选时是我的，变基时是上游的（app 的 MineBelow）。
type ConflictBlock struct {
	Start, Mid, Base, End  int
	OursLabel, TheirsLabel string // 标记后面的名字，如 HEAD、feature
}

// OursEnd 是上半（git 的 ours）后面的标记行（Base 或 Mid）。
func (b ConflictBlock) OursEnd() int {
	if b.Base >= 0 {
		return b.Base
	}
	return b.Mid
}

// Contains 是第 line 行在这一块里（含标记行）。
func (b ConflictBlock) Contains(line int) bool { return line >= b.Start && line <= b.End }

// ParseConflicts 按行扫出冲突块。只有 `<<<<<<< ` 打开一块之后，`|||||||`（可带后缀）、独立一行的 `=======`、`>>>>>>> `
// 才算标记，所以 Markdown 标题下面的 `=======` 在块外不算；到文件尾也没闭合的块丢掉；块里再出现的 `<<<<<<<` 当普通行。
// 行尾的 \r 去掉再比（CRLF 的文件）。
func ParseConflicts(text string) []ConflictBlock {
	if !strings.Contains(text, "<<<<<<<") {
		return nil
	}
	var blocks []ConflictBlock
	var sc conflictScan
	for line := range strings.SplitSeq(text, "\n") {
		if sc.line(line) {
			blocks = append(blocks, sc.cur)
		}
	}
	return blocks
}

// CountConflicts 数 r 里有几处冲突（同 ParseConflicts），一行一行地读，多大的文件都不整个放进内存。
// 二进制的不数：git 不往里写标记。
func CountConflicts(ctx context.Context, r io.Reader) (n int, binary bool, err error) {
	br := bufio.NewReaderSize(r, 64<<10)
	if head, _ := br.Peek(textenc.BinaryProbe); textenc.IsBinary(head) {
		return 0, true, nil
	}
	var sc conflictScan
	for whole := true; ; {
		line, more, err := br.ReadLine() // 一行太长分几段给：标记行都短，只看第一段
		if whole && err == nil && sc.line(string(line)) {
			n++
		}
		whole = !more
		switch {
		case errors.Is(err, io.EOF):
			return n, false, nil
		case err != nil:
			return n, false, err
		case ctx.Err() != nil:
			return n, false, ctx.Err()
		}
	}
}

// conflictScan 按行认冲突块：line 喂进下一行，这一行收住了一块就为 true，那一块在 cur 里。
type conflictScan struct {
	at  conflictPart
	i   int // 下一行是第几行
	cur ConflictBlock
}

// conflictPart 是扫到了块的哪一段。
type conflictPart int

const (
	outside conflictPart = iota
	inOurs
	inBase
	inTheirs
)

func (sc *conflictScan) line(s string) (closed bool) {
	s = strings.TrimSuffix(s, "\r")
	switch sc.at {
	case outside:
		if label, ok := marker(s, "<<<<<<<"); ok {
			sc.cur, sc.at = ConflictBlock{Start: sc.i, Base: -1, Mid: -1, OursLabel: label}, inOurs
		}
	case inOurs:
		if _, ok := marker(s, "|||||||"); ok {
			sc.cur.Base, sc.at = sc.i, inBase
		} else if s == "=======" {
			sc.cur.Mid, sc.at = sc.i, inTheirs
		}
	case inBase:
		if s == "=======" {
			sc.cur.Mid, sc.at = sc.i, inTheirs
		}
	case inTheirs:
		if label, ok := marker(s, ">>>>>>>"); ok {
			sc.cur.End, sc.cur.TheirsLabel, sc.at = sc.i, label, outside
			closed = true
		}
	}
	sc.i++
	return closed
}

// marker 是 line 是不是以七个 m 打头的标记行（后面没有东西，或空格加名字），返回名字。
func marker(line, m string) (string, bool) {
	rest, ok := strings.CutPrefix(line, m)
	if !ok {
		return "", false
	}
	if rest == "" {
		return "", true
	}
	if rest[0] != ' ' {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

// Take 是一块冲突怎么解决。Resolved 按位置认：ours 是上半，theirs 是下半；界面上的“用我的”先经过 app 的 mineTake。
type Take int

const (
	TakeOurs         Take = iota // 用上半
	TakeTheirs                   // 用下半
	TakeBoth                     // 两个都要，上半在前
	TakeBothReversed             // 两个都要，下半在前
)

// Flip 是上下两半对调的 t。
func (t Take) Flip() Take {
	switch t {
	case TakeOurs:
		return TakeTheirs
	case TakeTheirs:
		return TakeOurs
	case TakeBoth:
		return TakeBothReversed
	}
	return TakeBoth
}

// Resolved 是块 b 解决成 how 之后的文字，和它替换的字节范围 [start, end)：从 Start 行行首到 End 行的换行之后
// （End 是最后一行、后面没有换行时到文本尾，换上的文字也不带最后那个换行）。
func Resolved(text string, b ConflictBlock, how Take) (start, end int, repl string) {
	return resolved(text, lineOffsets(text), b, how)
}

// ResolvedAll 是把 s 里的 blocks（ParseConflicts(s) 给的）每一块都解决成 how 的编辑，位置都按 s 算（Buffer.Edit 一次改完）。
// 每行行首在哪只算一遍：一块块调 Resolved 的话每块都把整篇的重算一遍，一万多块就是十几秒。
func ResolvedAll(s string, blocks []ConflictBlock, how Take) []text.Edit {
	offs := lineOffsets(s)
	edits := make([]text.Edit, len(blocks))
	for i, b := range blocks {
		start, end, repl := resolved(s, offs, b, how)
		edits[i] = text.Edit{Start: start, End: end, Text: repl}
	}
	return edits
}

// resolved 是 Resolved，offs 是 lineOffsets(text)。
func resolved(text string, offs []int, b ConflictBlock, how Take) (start, end int, repl string) {
	at := func(line int) int {
		if line >= len(offs) {
			return len(text)
		}
		return offs[line]
	}
	section := func(first, stop int) string { return text[at(first):at(stop)] } // 行 [first, stop)，带各自的换行
	mine, theirs := section(b.Start+1, b.OursEnd()), section(b.Mid+1, b.End)
	switch how {
	case TakeOurs:
		repl = mine
	case TakeTheirs:
		repl = theirs
	case TakeBoth:
		repl = mine + theirs
	case TakeBothReversed:
		repl = theirs + mine
	}
	start, end = at(b.Start), at(b.End+1)
	if !strings.HasSuffix(text[start:end], "\n") { // 文件最后一行就是 >>>>>>>，后面没有换行：换上去的也不加
		repl = strings.TrimSuffix(repl, "\n")
	}
	return start, end, repl
}

// lineOffsets 是每一行行首的字节位置。
func lineOffsets(text string) []int {
	offs := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			offs = append(offs, i+1)
		}
	}
	return offs
}

// CurrentConflict 是光标在第 line 行时冲突条说的"第几处"：光标所在的那块；不在块里是光标后面的第一块，
// 后面没有了是最后一块。没有块为 -1。
func CurrentConflict(blocks []ConflictBlock, line int) int {
	for i, b := range blocks {
		if line <= b.End {
			return i
		}
	}
	return len(blocks) - 1
}

// NextConflict 是从第 line 行往 dir 方向（1 下、-1 上）的下一块，不算光标所在的那块；走到头绕回另一头。没有块为 -1。
func NextConflict(blocks []ConflictBlock, line, dir int) int {
	if len(blocks) == 0 {
		return -1
	}
	if dir > 0 {
		for i, b := range blocks {
			if b.Start > line {
				return i
			}
		}
		return 0
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].End < line {
			return i
		}
	}
	return len(blocks) - 1
}

// OnConflict 是 d 就是处理冲突 ch 的标签（App.OpenConflict 打开的那个）：文件标签；工作区里没有这个文件时是它的 Diff。
// 文件还在时看着它的 Diff、"两边的 diff"都不算：那里改不了标记。
func (d *Doc) OnConflict(ch git.Change) bool {
	if d.Rel != ch.Path {
		return false
	}
	return d.IsFile() || ch.Gone && d.Kind == Diff && d.Change.Kind == git.Conflict && d.Change.Code != 'S'
}
