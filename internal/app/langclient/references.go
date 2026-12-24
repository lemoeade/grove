package langclient

import (
	"context"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是查找引用（⇧F12、编辑器右键）：语言服务器就绪时问它；没有，或者它没给出来，就拿光标处的名字搜整个工作区——
// 整词、区分大小写、只搜同一种语言的文件（langFamily 那几种扩展名；没有扩展名的文件不限）。
// 两种都列在侧栏的搜索页（places.go），写着是谁给的；用户自己的搜索不动。

// familyExts 是一种语言（langFamily）的扩展名，只有一个扩展名的不在这里。
var familyExts = map[string][]string{
	"js":   {".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte"},
	"c":    {".c", ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx", ".m", ".mm"},
	"py":   {".py", ".pyw", ".pyi"},
	"kt":   {".kt", ".kts"},
	"yaml": {".yaml", ".yml"},
}

// referenceGlobs 是查找引用时搜索的"包含"：和 name 同一种语言的扩展名，逗号隔开；没有扩展名为 ""（不限）。
// 点文件（.zshrc、.env）也算没有扩展名：path.Ext 把整个名字当扩展名，那样只搜得到同名的文件。
func referenceGlobs(name string) string {
	base := path.Base(filepath.ToSlash(name))
	if ext := path.Ext(base); ext == "" || ext == base {
		return ""
	}
	fam := langFamily(name)
	exts, ok := familyExts[fam]
	if !ok {
		exts = []string{fam}
	}
	globs := make([]string, len(exts))
	for i, e := range exts {
		globs[i] = "*" + e
	}
	return strings.Join(globs, ",")
}

// FindReferences 找 d 里 off 处的名字的引用，列在侧栏的搜索页：语言服务器开着、就绪时问它，不然在整个工作区里搜这个名字。
func (lm Mod) FindReferences(d *docs.Doc, off int) {
	if !CanGoToDefinition(d) {
		return
	}
	word, from, _ := identAt(d.Buf, off)
	if word == "" {
		lm.h.SayNot(i18n.T("光标不在名字上"))
		return
	}
	lm.DropPlaces()
	pl := lm.placesAsk(References, d, off, word, from, func(off int) { lm.FindReferences(d, off) })
	if !lm.lspReferences(pl, d, off) {
		lm.findByName(pl)
	}
}

// findByName 是没有服务器（或它没给出来）时的查找引用。
func (lm Mod) findByName(pl *PlacesAsk) {
	pl.Server = ""
	lm.h.FindByName(pl)
	lm.markNamedDecls(pl)
}

// LSPRefTimeout 是等服务器给引用的时限（测试改）。
var LSPRefTimeout = 5 * time.Second

const lspMaxRefs = 1000 // 引用最多列这么多处

// lspReferences 问服务器 d 里 off 处的引用（FindReferences）：服务器没就绪、不支持返回 false（调用的走按名字搜）。
// 等的时候搜索页就开着，写着正在找。回来时工作区换了、又查了一次、用户回去搜索了就丢掉；d 改了（位置对不上了）也不列，
// 列表那里说一声、能再找一次；只是光标挪了照样列（查的是按下时那个名字）。出错、空、超时走按名字搜。
func (lm Mod) lspReferences(pl *PlacesAsk, d *docs.Doc, off int) bool {
	reg := lm.lspReady(d)
	if reg == nil || !reg.srv.Features().References {
		return false
	}
	doc, open, near := lm.lspDoc(d, reg), lm.openTexts(), lm.nearness(d)
	srv, asked := reg.srv, d.Stamp()
	pl.Server = srv.Name()
	lm.h.FindingPlaces(pl)
	ask(lm, &lm.st().refSeq, LSPRefTimeout, func(ctx context.Context) (foundPlaces, error) {
		res, err := srv.References(ctx, doc, off, true)
		return resolvePlaces(&locReader{server: srv.Name(), enc: res.Encoding, open: open}, pl.Word, res.Locations, near, lspMaxRefs), err
	}, func(found foundPlaces, err error) {
		switch {
		case !asked.Same():
			lm.h.PlacesStale(pl, i18n.Tf("等 %s 的时候 %s 改了，位置对不上了", srv.Name(), d.Title))
		case err != nil || len(found.ms) == 0:
			lm.findByName(pl)
			lm.h.Say(i18n.Tf("%s 没给出引用，改为按名字搜（文本匹配）", srv.Name())) // 说清楚下面的不是服务器的结果
		default:
			lm.h.ShowPlaces(pl, lm.settlePlaces(found.ms), found.more)
		}
	})
	lm.markServerDecls(pl, srv, doc, off)
	return true
}
