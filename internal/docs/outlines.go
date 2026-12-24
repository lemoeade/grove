package docs

import (
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
)

// parsedOutline 是一个缓冲区解析出来的大纲：普通标签一个（Derived.ol），Diff 两边各一个（Doc.dol）。
// 换了缓冲区、改了字才重新解析。零值可用。
type parsedOutline struct {
	tree *outline.Tree
	buf  *text.Buffer // tree 是哪个缓冲区的；nil 是要重新解析（换了语言、改了名）
	ver  uint64
	cost time.Duration // 上一次解析花了多久：超过 StickySlow 的，粘性滚动停手了再重新解析
	seen uint64        // 粘性滚动（old）见过的最新版本
	edit time.Time     // 和它第一次见到的时间
}

// outlines 是按文件名 name，b 该有大纲：有这种语言的、不太大。
func outlines(b *text.Buffer, name string) bool {
	return outline.Supported(name) && b.Len() <= outline.MaxBytes
}

// of 是 b 现在的大纲（按文件名 name 认语言）。
func (o *parsedOutline) of(b *text.Buffer, name string) *outline.Tree {
	if v := b.Version(); b != o.buf || v != o.ver {
		t0 := time.Now()
		o.tree, o.buf, o.ver = outline.Build(outline.Parse(name, b.String())), b, v
		o.cost = time.Since(t0)
		outlineParses.Add(1)
	}
	return o.tree
}

// old 是大的、解析慢的 b 改着的时候先用着的旧的那棵，wait > 0 时过这么久再来问；ok 为假是该用现在的（of）。
func (o *parsedOutline) old(b *text.Buffer, now time.Time) (t *outline.Tree, wait time.Duration, ok bool) {
	if o.buf != b || b.Len() <= StickyQuick && o.cost < StickySlow {
		return nil, 0, false
	}
	v := b.Version()
	if v == o.ver {
		return o.tree, 0, true
	}
	if v != o.seen {
		o.seen, o.edit = v, now
	}
	wait = o.edit.Add(StickyPause).Sub(now)
	return o.tree, wait, wait > 0
}

// outlineParses 数 Outline 真解析了几次（测试看打字时是不是每个键都整篇解析）。
var outlineParses atomic.Int64

// OutlineParses 是到现在为止大纲整篇解析的次数（只给测试用）。
func OutlineParses() int64 { return outlineParses.Load() }

// 粘性滚动用的大纲：大于 StickyQuick 的文件，或上次解析超过 StickySlow 的，敲字的时候先用旧的，停手 StickyPause 再重新解析
// （900 KB 的 Go 文件解析一遍 20 多 ms，200 KB 的也要几 ms，每敲一个字在主线程上来一遍会掉帧）。几百行的小文件解析远不到 1 ms，照旧每次都算。
const (
	StickyQuick = 256 << 10
	StickyPause = 500 * time.Millisecond
)

// StickySlow 是解析多慢就算“慢”（120 Hz 一帧 8.3 ms，留给光栅化）。变量只为测试能改小。
var StickySlow = time.Millisecond
