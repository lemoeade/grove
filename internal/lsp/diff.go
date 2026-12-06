package lsp

import (
	"encoding/json"
	"sync"
	"unicode/utf8"
)

// 增量同步：服务器的 textDocumentSync.change 是 2 时，每次冲刷只发一处改动，范围是上次发给这个 URI 的文本
// 和新文本的公共前缀、公共后缀之间那段。
//
// 代价：mygo 的 editor.Snapshot 底下是 rope（4 KB 的叶子，改一处只换掉一路叶子，其余叶子新旧版本共用），
// 用 Chunks 逐块比；共用的叶子是同一个字符串，Go 比字符串时指针相同直接算相等，不读内容。所以 2 MB 的文档
// 改一个字，比较只读改动附近的一两个叶子，不用拼全文（String() 要复制 2 MB）。没有 Chunks 的 Text 退到
// String() 或按 64 KB 切 Slice，照样对，只是慢些。比较在连接的写 goroutine 里做（见 changeWire），不占主线程。

// chunker 是能按块读的 Text（mygo 的 editor.Snapshot 有这个方法，块就是 rope 的叶子，不复制）。
type chunker interface {
	Chunks(start, end int, fn func(text string) bool)
}

// pieceBytes 是 Text 既没有 Chunks 也没有 String 时按多大切 Slice。
const pieceBytes = 64 << 10

const maxPooledPiecesCap = 2048

// piecesCollector 复用传给 chunker.Chunks 的方法值与底层切片，避免每次 Diff 在 2 MB 文档上重复分配切片。
type piecesCollector struct {
	out []string
	fn  func(string) bool
}

var piecesCollectorPool = sync.Pool{
	New: func() any {
		pc := &piecesCollector{}
		pc.fn = pc.add
		return pc
	},
}

func (pc *piecesCollector) add(s string) bool {
	if s != "" {
		pc.out = append(pc.out, s)
	}
	return true
}

// acquirePieces 收集 t 的所有非空段，用于 Diff 内部临时比较；用完须传给 releasePieces 归还。
func acquirePieces(t Text) (ps []string, pooled *piecesCollector) {
	n := t.Len()
	if n == 0 {
		return nil, nil
	}
	switch v := t.(type) {
	case *StringText:
		return []string{v.s}, nil
	case *contentText:
		return []string{v.s}, nil
	}
	if c, ok := t.(chunker); ok {
		pc := piecesCollectorPool.Get().(*piecesCollector)
		want := n/2048 + 2
		if cap(pc.out) < want {
			pc.out = make([]string, 0, want)
		} else {
			pc.out = pc.out[:0]
		}
		c.Chunks(0, n, pc.fn)
		return pc.out, pc
	}
	if s, ok := t.(interface{ String() string }); ok {
		return []string{s.String()}, nil
	}
	out := make([]string, 0, (n+pieceBytes-1)/pieceBytes)
	for i := 0; i < n; i += pieceBytes {
		out = append(out, t.Slice(i, min(n, i+pieceBytes)))
	}
	return out, nil
}

func releasePieces(pc *piecesCollector) {
	if pc == nil {
		return
	}
	clear(pc.out)
	if cap(pc.out) > maxPooledPiecesCap {
		pc.out = nil
	} else {
		pc.out = pc.out[:0]
	}
	piecesCollectorPool.Put(pc)
}

// pieces 把 t 切成若干段，按顺序拼起来就是全文；没有空段（返回调用方独立拥有的切片）。
func pieces(t Text) []string {
	n := t.Len()
	if n == 0 {
		return nil
	}
	switch v := t.(type) {
	case *StringText:
		return []string{v.s}
	case *contentText:
		return []string{v.s}
	}
	if c, ok := t.(chunker); ok {
		pc := piecesCollectorPool.Get().(*piecesCollector)
		pc.out = make([]string, 0, n/2048+2)
		c.Chunks(0, n, pc.fn)
		out := pc.out
		pc.out = nil
		piecesCollectorPool.Put(pc)
		return out
	}
	if s, ok := t.(interface{ String() string }); ok {
		return []string{s.String()}
	}
	out := make([]string, 0, (n+pieceBytes-1)/pieceBytes)
	for i := 0; i < n; i += pieceBytes {
		out = append(out, t.Slice(i, min(n, i+pieceBytes)))
	}
	return out
}

// commonPrefix 是两组段拼成的文本的公共前缀字节数。
func commonPrefix(a, b []string) int {
	n := 0
	i, x, j, y := 0, 0, 0, 0 // a[i][x:]、b[j][y:] 是还没比的部分
	for i < len(a) && j < len(b) {
		sa, sb := a[i][x:], b[j][y:]
		k := min(len(sa), len(sb))
		if sa[:k] != sb[:k] { // 共用的叶子指针相同，这里不读内容
			for q := 0; q < k; q++ {
				if sa[q] != sb[q] {
					return n + q
				}
			}
		}
		n += k
		if x += k; x == len(a[i]) {
			i, x = i+1, 0
		}
		if y += k; y == len(b[j]) {
			j, y = j+1, 0
		}
	}
	return n
}

// commonSuffix 是两组段拼成的文本的公共后缀字节数，最多 limit。
func commonSuffix(a, b []string, limit int) int {
	n := 0
	i, j := len(a)-1, len(b)-1
	x, y := 0, 0 // a[i][:x]、b[j][:y] 是还没比的部分
	if i >= 0 {
		x = len(a[i])
	}
	if j >= 0 {
		y = len(b[j])
	}
	for i >= 0 && j >= 0 && n < limit {
		k := min(x, y, limit-n)
		sa, sb := a[i][x-k:x], b[j][y-k:y]
		if sa != sb {
			for q := 1; q <= k; q++ {
				if sa[k-q] != sb[k-q] {
					return n + q - 1
				}
			}
		}
		n += k
		if x -= k; x == 0 {
			if i--; i >= 0 {
				x = len(a[i])
			}
		}
		if y -= k; y == 0 {
			if j--; j >= 0 {
				y = len(b[j])
			}
		}
	}
	return n
}

// byteAtPieces 直接在已切好的段里读 off 处的字节，避免调 t.Slice(off, off+1) 分配和下降 rope。
func byteAtPieces(ps []string, off int) byte {
	for _, s := range ps {
		if off < len(s) {
			return s[off]
		}
		off -= len(s)
	}
	return 0
}

// midCharPieces 是 off 落在 ps 对应文本里一个字符的中间（off 处是 UTF-8 的后续字节）。
func midCharPieces(ps []string, totalLen, off int) bool {
	if off <= 0 || off >= totalLen {
		return false
	}
	return !utf8.RuneStart(byteAtPieces(ps, off))
}

// Diff 是从 old 改成 cur 的一处改动：Range 按 enc 数、在 old 里有效，Text 是新内容。两边一样时是一处空改动
// （空范围、空文本）。改动占了大半个文件（含 old 为空）时给整份文本（Range 为 nil）。
// 范围的两头都落在字符边界上：不切开 UTF-8 的多字节字符，所以 UTF-16 下也不会切开代理对。
func Diff(old, cur Text, enc Encoding) ContentChange {
	la, lb := old.Len(), cur.Len()
	pa, pca := acquirePieces(old)
	defer releasePieces(pca)
	pb, pcb := acquirePieces(cur)
	defer releasePieces(pcb)
	p := commonPrefix(pa, pb)
	// 退到字符开头：两边的前 p 个字节一样，第 p 个字节在任何一边是后续字节，就是切开了那边的一个字符
	for p > 0 && (midCharPieces(pa, la, p) || midCharPieces(pb, lb, p)) {
		p--
	}
	s := commonSuffix(pa, pb, min(la, lb)-p)
	// 后缀一样，old 的 la-s 处和 cur 的 lb-s 处是同一个字节，看一边就够
	for s > 0 && midCharPieces(pa, la, la-s) {
		s--
	}
	if (la-p-s)+(lb-p-s) > (la+lb)/2 {
		return ContentChange{Text: textString(cur)}
	}
	r := Range{Start: ToPos(old, p, enc), End: ToPos(old, la-s, enc)}
	var text string
	if p < lb-s {
		text = cur.Slice(p, lb-s)
	}
	return ContentChange{Range: &r, Text: text}
}

// Apply 把 c 用到 t 上（按 enc 解范围），返回新文本。Range 为 nil 时就是 c.Text。测试和假服务器用来核对
// 两边的文本一样。
func Apply(t Text, c ContentChange, enc Encoding) string {
	if c.Range == nil {
		return c.Text
	}
	a, b := ToOff(t, c.Range.Start, enc), ToOff(t, c.Range.End, enc)
	b = max(a, b)
	return t.Slice(0, a) + c.Text + t.Slice(b, t.Len())
}

// changeWire 是 didChange 里的一处改动，编码时（在连接的写 goroutine 里）才算：old 为 nil 时是整份 cur，
// 否则是 Diff(old, cur, enc)。
type changeWire struct {
	old, cur Text
	enc      Encoding
}

func (c changeWire) MarshalJSON() ([]byte, error) {
	if c.old == nil {
		return json.Marshal(ContentChange{Text: textString(c.cur)})
	}
	return json.Marshal(Diff(c.old, c.cur, c.enc))
}
