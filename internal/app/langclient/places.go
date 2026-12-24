package langclient

import (
	"bytes"
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是找到的几处（引用、不止一处的实现）怎么交给侧栏的搜索页：服务器给的位置读成和搜索结果一样的一处处
// （search.Match），按搜索的顺序排好。列表、回到自己的搜索在 app 的 places.go。

// PlaceKind 是找的是什么。
type PlaceKind int

const (
	References PlaceKind = iota
	Implementations
)

// PlacesAsk 是一次查找引用、实现。侧栏认的是这个指针：又找了一次、用户回到自己的搜索了，旧的那次回来什么都不做。
type PlacesAsk struct {
	Kind    PlaceKind
	Word    string
	Server  string       // 问的是哪个语言服务器；空的是按名字搜
	Include string       // 按名字搜时搜哪些文件（“包含”那一栏）
	From    search.Match // 按下时光标处的那个名字（只有在哪）：列出来时选中它
	Here    func() bool  // 还停在按下时的地方：标签、内容、光标都没变
	Again   func() bool  // 再找一次；那个标签已经关了就返回 false
}

// PlaceLine 是一个文件里的一行；仓库外的文件，Root 是它所在的目录。
type PlaceLine struct {
	Root, Path string
	Line       int
}

// placesAsk 是找 d 里 off 处的 word（从 from 起）的这一次；again 是在哪里再找一次。
func (lm Mod) placesAsk(kind PlaceKind, d *docs.Doc, off int, word string, from int, again func(off int)) *PlacesAsk {
	buf, was, p := d.Buf, d.Buf.Snapshot(), d.Buf.Pos(from)
	repo, root, path := lm.placeOf(d.Abs)
	asked, cur := d.Stamp(), d.Caret()
	return &PlacesAsk{Kind: kind, Word: word, Include: referenceGlobs(d.Name()),
		From: search.Match{Repo: repo, Root: root, Path: path, Line: p.Line, Col: p.Col, Len: len(word), Span: len(word)},
		Here: func() bool { return lm.h.CurrentDoc() == d && asked.Same() && d.Caret() == cur },
		Again: func() bool {
			if d.Buf != buf || !lm.h.Live(d) {
				return false
			}
			again(buf.Snapshot().Since(was).At(off))
			return true
		}}
}

// placeOf 是 abs 在哪个仓库的哪里；不在工作区的仓库里时 repo 为空，root 是它的目录、path 是文件名。
func (lm Mod) placeOf(abs string) (repo, root, path string) {
	if r, rel := lm.h.RepoOfPath(abs); r != nil {
		return r.Name, r.Root, rel
	}
	return "", filepath.Dir(abs), filepath.Base(abs)
}

// foundPlaces 是读好的几处；它们的文件还是绝对路径，写在 Path 里（settlePlaces 在主线程上换成仓库和仓库内的路径）。
type foundPlaces struct {
	ms   []search.Match
	more bool // 还有，没列全
}

// locReader 把服务器给的一批位置读成编辑器里的行列（后台，一批用一个）：开着的文件用 open 里的快照，没开的以普通文件安全读盘
// （同一个文件只读一次，超过 lspMaxBytes 不读）。
type locReader struct {
	server string
	enc    lsp.Encoding
	open   map[string]lsp.Text
	files  map[string]*locFile
}

type locFile struct {
	text lsp.Text // nil 是读不了
	bom  bool     // 没开着的、开头有 BOM（text 里去掉了）
	pos  *lsp.PosMapper
}

func (lr *locReader) file(abs string) *locFile {
	f, ok := lr.files[abs]
	if ok {
		return f
	}
	f = &locFile{}
	if t, ok := lr.open[abs]; ok {
		f.text = t
	} else if b, _, err := files.ReadRegular(abs, lspMaxBytes); err == nil && utf8.Valid(b) {
		s, bom := strings.CutPrefix(string(b), textenc.BOM)
		f.text, f.bom = lsp.TextOf(textenc.LF(s)), bom // 同打开后的缓冲区
	}
	if f.text != nil {
		f.pos = lsp.NewPosMapper(f.text, lr.enc)
	}
	if lr.files == nil {
		lr.files = map[string]*locFile{}
	}
	lr.files[abs] = f
	return f
}

// at 是 f 里的位置 p 在第几个字节、哪一行哪一列；f 读得了才能问。
func (lr *locReader) at(f *locFile, p lsp.Position) (off, line, col int) {
	if f.bom {
		p = lsp.TrimBOM(lr.server, p, lr.enc)
	}
	return f.pos.ToOffLineCol(p)
}

// nearness 是列不下时先留哪些文件的：d 自己、它的仓库、别的仓库、仓库外（主线程上取，后台用）。
func (lm Mod) nearness(d *docs.Doc) func(abs string) int {
	self, own, roots := d.Abs, d.Root, []string{}
	for _, r := range lm.h.Repos() {
		roots = append(roots, r.Root)
	}
	in := func(root, abs string) bool { return root != "" && files.Under(abs, root) }
	return func(abs string) int {
		switch {
		case abs == self:
			return 0
		case in(own, abs):
			return 1
		case slices.ContainsFunc(roots, func(root string) bool { return in(root, abs) }):
			return 2
		}
		return 3
	}
}

// resolvePlaces 把服务器给的一批位置读成一处处（后台）：重复的去掉，读不了、太大的文件只有行号；多于 limit 处时留近的（near 小的）。
// word 是找的名字：服务器只给了开头时按它算长短。
func resolvePlaces(lr *locReader, word string, locs []lsp.Location, near func(abs string) int, limit int) foundPlaces {
	type loc struct {
		abs  string
		near int
		r    lsp.Range
	}
	all := make([]loc, 0, len(locs))
	for _, l := range locs {
		if abs, ok := l.URI.Path(); ok {
			abs = filepath.Clean(abs)
			all = append(all, loc{abs, near(abs), l.Range})
		}
	}
	slices.SortStableFunc(all, func(x, y loc) int {
		a, b := x.r.Start, y.r.Start
		return cmp.Or(x.near-y.near, strings.Compare(x.abs, y.abs), a.Line-b.Line, a.Character-b.Character)
	})
	var out foundPlaces
	var text []byte // 上一处所在的那一行：压成一行的文件里上万处，不每处都拷一遍
	for _, l := range all {
		f := lr.file(l.abs)
		line, col, to := l.r.Start.Line, l.r.Start.Character, 0
		if f.text != nil {
			off, end := 0, 0
			off, line, col = lr.at(f, l.r.Start)
			end, _, _ = lr.at(f, l.r.End)
			to = end - (off - col)
		}
		n := len(out.ms)
		same := n > 0 && out.ms[n-1].Path == l.abs && out.ms[n-1].Line == line
		if same && out.ms[n-1].Col == col {
			continue
		}
		if n == limit {
			out.more = true
			break
		}
		if f.text == nil {
			out.ms = append(out.ms, search.Match{Path: l.abs, Line: line, Col: col})
			continue
		}
		if !same {
			text = []byte(f.text.Slice(f.text.LineStart(line), f.text.LineEnd(line)))
		}
		if to = min(to, len(text)); to <= col && bytes.HasPrefix(text[col:], []byte(word)) {
			to = col + len(word)
		}
		m := search.LineMatch(text, line, col, max(to, col))
		m.Path = l.abs
		out.ms = append(out.ms, m)
	}
	return out
}

// settlePlaces 把读好的几处放到各自的仓库里，按搜索的顺序排：工作区里仓库的先后、路径、位置，仓库外的在最后。
func (lm Mod) settlePlaces(ms []search.Match) []search.Match {
	order := map[string]int{}
	for i, r := range lm.h.Repos() {
		order[r.Root] = i - len(lm.h.Repos())
	}
	abs, repo, root, path := "", "", "", ""
	for i := range ms {
		m := &ms[i]
		if m.Path != abs {
			abs = m.Path
			repo, root, path = lm.placeOf(abs)
		}
		m.Repo, m.Root, m.Path = repo, root, path
	}
	slices.SortStableFunc(ms, func(x, y search.Match) int {
		return cmp.Or(order[x.Root]-order[y.Root], strings.Compare(x.Root, y.Root), strings.Compare(x.Path, y.Path), x.Line-y.Line, x.Col-y.Col)
	})
	return ms
}

// markServerDecls 另外问服务器 word 的定义在哪，标在 pl 的列表里；没给就不标。
func (lm Mod) markServerDecls(pl *PlacesAsk, srv *lsp.Server, doc lsp.Doc, off int) {
	open := lm.openTexts()
	ask(lm, &lm.st().declSeq, LSPRefTimeout, func(ctx context.Context) ([]lspTarget, error) {
		res, err := srv.Locate(ctx, lsp.AtDefinition, doc, off)
		return resolveLSPLocations(srv.Name(), res.Locations, res.Encoding, open, lspMaxTargets), err
	}, func(ts []lspTarget, err error) {
		lines := make([]PlaceLine, 0, len(ts))
		for _, t := range ts {
			_, root, path := lm.placeOf(t.abs)
			lines = append(lines, PlaceLine{root, path, t.line})
		}
		lm.h.MarkDecls(pl, lines)
	})
}

// markNamedDecls 在按名字搜的 pl 的列表里标出同名的声明；符号索引还没建好就等它（defIndexed）。
func (lm Mod) markNamedDecls(pl *PlacesAsk) {
	lm.st().declWait = nil
	for _, r := range lm.h.Repos() {
		lm.h.EnsureFiles(r)
	}
	lm.refreshSymbols()
	if lm.defPending() {
		lm.st().declWait = pl
		return
	}
	lm.markIndexed(pl)
}

func (lm Mod) markIndexed(pl *PlacesAsk) {
	sites := lm.definitions(pl.Word)
	lines := make([]PlaceLine, len(sites))
	for i, s := range sites {
		lines[i] = PlaceLine{s.r.Root, s.rel, s.line}
	}
	lm.h.MarkDecls(pl, lines)
}

// DropPlaces 是用户不看找到的几处了：还没回来的不等了。
func (lm Mod) DropPlaces() {
	lm.st().refSeq.Cancel()
	lm.st().declSeq.Cancel()
	lm.st().declWait = nil
}
