package app

import (
	"context"
	"os"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是快速打开里的"名字@符号"：文件按名字打分取第一名（Sublime 的做法），第一行是那个文件，
// 下面是它大纲里模糊匹配"符号"的项，回车打开文件跳到那个符号。开着的文件用标签的大纲；没开的在后台读盘、
// 解析，结果按 abs + 大小 + 修改时间记在 olCache（最近用过的 maxOutlineCache 个）。
// 读盘、解析（statOutline / parseOutline）和工作区符号的索引（symindex.go）共用；缓存各记各的：这里要整棵树
// （"父 › 子"的路径给面板匹配），只记几个；索引记所有文件，只留拷出来的名字、小字和行号，省内存。

// maxOutlineCache 是记住几个没开着的文件的大纲。
const maxOutlineCache = 32

// olKey 认出磁盘上一个文件的一个版本：路径、大小、修改时间（纳秒）。
type olKey struct {
	abs   string
	size  int64
	mtime int64
}

// statOutline 看磁盘上的 abs：是普通文件、不超过 outline.MaxBytes 时给出它这一版的 olKey。
func statOutline(abs string) (olKey, bool) {
	fi, err := os.Stat(abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > outline.MaxBytes {
		return olKey{}, false
	}
	return olKey{abs, fi.Size(), fi.ModTime().UnixNano()}, true
}

// parseOutline 读盘、解码、解析 abs 的大纲（按 rel 认语言）；读不了、不是普通文件、太大、是二进制为 nil。在后台调。
func parseOutline(abs, rel string) *outline.Tree {
	data, _, err := files.ReadRegularInto(abs, new([]byte), outline.MaxBytes)
	if err != nil {
		return nil
	}
	dec := textenc.DecodeWith(data, "", true, false)
	if dec.Enc == textenc.Binary {
		return nil
	}
	return outline.Build(outline.Parse(rel, dec.Text))
}

// olCache 是没开着的文件的大纲（"名字@符号"读的），最近用过的在 keys 末尾；pending 是正在后台读的。
type olCache struct {
	keys    []olKey
	trees   map[olKey]*outline.Tree
	pending map[olKey]bool
}

// get 是 k 的大纲，有的话挪到最近用过。
func (c *olCache) get(k olKey) (*outline.Tree, bool) {
	t, ok := c.trees[k]
	if ok {
		i := slices.Index(c.keys, k)
		c.keys = append(slices.Delete(c.keys, i, i+1), k)
	}
	return t, ok
}

// put 记下 k 的大纲，多了丢掉最久没用的。
func (c *olCache) put(k olKey, t *outline.Tree) {
	if c.trees == nil {
		c.trees = map[olKey]*outline.Tree{}
	}
	if _, ok := c.trees[k]; ok {
		i := slices.Index(c.keys, k)
		c.keys = slices.Delete(c.keys, i, i+1)
	}
	c.trees[k] = t
	c.keys = append(c.keys, k)
	if len(c.keys) > maxOutlineCache {
		delete(c.trees, c.keys[0])
		c.keys = slices.Delete(c.keys, 0, 1)
	}
}

// splitAt 拆开"名字@符号"（按最后一个 @）；开头就是 @ 的（当前文件的符号）、没有 @ 的 ok 为假。
func splitAt(s string) (name, sym string, ok bool) {
	i := strings.LastIndexByte(s, '@')
	if i <= 0 {
		return s, "", false
	}
	return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
}

// fileSymbolItems 是"名字@符号"（text 是整段输入）：名字打分第一的文件和它大纲里匹配 sym 的符号。
// 第一名没有大纲（语言不认）时整段当文件名找（名字里本来就带 @ 的，如 logo@2x.png）；有大纲、一个符号都不匹配时
// 提示一句，下面也是整段当文件名找的结果。
func (pa PaletteMod) fileSymbolItems(text, name, sym string) ([]PaletteItem, string) {
	whole := func() ([]PaletteItem, string) {
		n, j, at := splitLine(text)
		return pa.fileItems(n, j, at)
	}
	files, note := pa.fileItems(name, docs.Jump{}, false)
	if len(files) == 0 {
		if items, n := whole(); len(items) > 0 {
			return items, n
		}
		return nil, note
	}
	top := files[0]
	top.Recent = false
	title := top.Text[top.Name:]
	if !outline.Supported(top.path) {
		return whole()
	}
	tree, loading := pa.outlineOf(top.repo, top.path)
	head := []PaletteItem{top}
	switch {
	case loading:
		return head, i18n.T("正在读大纲…")
	case tree == nil:
		return head, i18n.Tf("%s 没有大纲", title)
	case len(tree.Flat) == 0:
		return head, i18n.Tf("%s 里没有符号", title)
	}
	syms := symbolsOf(tree.Flat, sym, maxPaletteItems)
	if len(syms) == 0 {
		items, _ := whole()
		return items, i18n.Tf("%s 里没有匹配 %s 的符号", title, sym)
	}
	for i := range syms {
		syms[i].repo, syms[i].path, syms[i].Under = top.repo, top.path, true
	}
	return append(head, syms...), ""
}

// symbolsOf 是大纲 flat 里模糊匹配 q 的符号（匹配"父 › 子"，名字里命中的靠前），q 为空时按文件里的顺序；
// limit > 0 时最多返回前 limit 项（先零分配 Score 排序再对留下的算高亮下标与文案）。"@"（当前文件）和"名字@符号"共用。
func symbolsOf(flat []outline.Flat, q string, limit int) []PaletteItem {
	pat := fuzzy.New(q)
	if pat.Empty() {
		n := len(flat)
		if limit > 0 && n > limit {
			n = limit
		}
		items := make([]PaletteItem, n)
		for i := range n {
			f := flat[i]
			items[i] = PaletteItem{Kind: ItemSymbol, Text: f.Path, Name: len(f.Path) - len(f.Name),
				Detail: i18n.Tf("第 %d 行", f.Line+1), Sym: f.Kind, jump: docs.Jump{Line: f.Line}, at: true}
		}
		return items
	}
	type hit struct {
		idx   int
		name  int
		score int
	}
	var hs []hit
	for i, f := range flat {
		name := len(f.Path) - len(f.Name)
		if sc, ok := pat.Score(f.Path, name); ok {
			hs = append(hs, hit{idx: i, name: name, score: sc})
		}
	}
	slices.SortStableFunc(hs, func(x, y hit) int { return y.score - x.score })
	if limit > 0 && len(hs) > limit {
		hs = hs[:limit]
	}
	items := make([]PaletteItem, len(hs))
	for i, h := range hs {
		f := flat[h.idx]
		_, hits, _ := pat.Match(f.Path, h.name)
		items[i] = PaletteItem{Kind: ItemSymbol, Text: f.Path, Name: h.name, Hits: hits,
			Detail: i18n.Tf("第 %d 行", f.Line+1), Sym: f.Kind, jump: docs.Jump{Line: f.Line}, at: true}
	}
	return items
}

// outlineOf 是仓库 r 里 rel 这个文件的大纲：开着、读好了的用标签的（改了没存的也算）；没开的看 olCache，
// 没有就在后台读盘、解析（loading 为真，读完让面板重算）。超过 outline.MaxBytes、大文件、读不了的为 nil。
func (pa PaletteMod) outlineOf(r *Repo, rel string) (tree *outline.Tree, loading bool) {
	for _, d := range pa.ed().AllDocs() {
		if d.IsFile() && d.Root == r.Root && d.Rel == rel && d.Buf != nil {
			return d.Outline(), false
		}
	}
	abs := docs.NewFile(r.Root, rel).Abs
	k, ok := statOutline(abs)
	if !ok {
		return nil, false
	}
	c := &pa.a.Ws.Palette.olCache
	if t, ok := c.get(k); ok {
		return t, false
	}
	if c.pending[k] {
		return nil, true
	}
	if c.pending == nil {
		c.pending = map[olKey]bool{}
	}
	c.pending[k] = true
	core.Go(wsScope(pa.a), func(context.Context) (*outline.Tree, error) {
		return parseOutline(abs, rel), nil
	}, func(t *outline.Tree, err error) {
		delete(c.pending, k)
		if err != nil { // 换了工作区、关了窗口：c 是原来那个工作区的，不用再放
			return
		}
		c.put(k, t)
		if pa.a.Ws.Palette.Open {
			pa.a.Ws.Palette.sig = "\x00" // 下一帧重算
		}
	})
	return nil, true
}
