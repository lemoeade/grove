package lsp

import (
	"encoding/json"

	"github.com/lemoeade/grove/internal/linediff"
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

// pieces 把 t 切成若干段，按顺序拼起来就是全文；没有空段。
func pieces(t Text) []string {
	n := t.Len()
	if n == 0 {
		return nil
	}
	var out []string
	if c, ok := t.(chunker); ok {
		c.Chunks(0, n, func(s string) bool {
			if s != "" {
				out = append(out, s)
			}
			return true
		})
		return out
	}
	if s, ok := t.(interface{ String() string }); ok {
		return []string{s.String()}
	}
	for i := 0; i < n; i += pieceBytes {
		out = append(out, t.Slice(i, min(n, i+pieceBytes)))
	}
	return out
}

// Diff 是从 old 改成 cur 的一处改动：Range 按 enc 数、在 old 里有效，Text 是新内容。两边一样时是一处空改动
// （空范围、空文本）。改动占了大半个文件（含 old 为空）时给整份文本（Range 为 nil）。
// 范围的两头都落在字符边界上：不切开 UTF-8 的多字节字符，所以 UTF-16 下也不会切开代理对。
func Diff(old, cur Text, enc Encoding) ContentChange {
	la, lb := old.Len(), cur.Len()
	p, s := linediff.Ends(pieces(old), pieces(cur))
	if (la-p-s)+(lb-p-s) > (la+lb)/2 {
		return ContentChange{Text: textString(cur)}
	}
	r := Range{Start: ToPos(old, p, enc), End: ToPos(old, la-s, enc)}
	return ContentChange{Range: &r, Text: cur.Slice(p, lb-s)}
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
