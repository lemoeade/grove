package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是搜索页的替换（⇧⌘H）：结果的预览里画出换成什么，可以排除某几处，逐处 / 逐个文件 / 全部替换。
// 开着的文件改编辑器的缓冲区（本来没改过的顺手存盘，改过没存的只改不存，⌘Z 一步撤销），没开的直接读盘、换好写回；
// 搜索的位置是解码后的文字里的（= 缓冲区里的），不是 UTF-8 的文件也在文字上换、按原来的编码写回。全部替换先问。每一处换之前都核对它还在原位（internal/search 的 Plan），搜完之后改过的不动。
// 换完在内存里重搜改过的文件，结果列表跟着变。

// ShowReplace 打开搜索页并显示替换那一行（⇧⌘H）：搜索框里有字就把焦点给替换框。
func (sm SearchMod) ShowReplace() {
	sm.ShowSearch()
	s := &sm.a.Ws.Search
	s.Replacing = true
	if s.Query.Text != "" {
		sm.win().RequestFocus(FocusReplace)
	}
}

// CanReplace 是现在能不能替换：搜完了、没出错、不在搜，上一次替换也写完了（replaceRun）。
func (s *SearchState) CanReplace() bool {
	return s.Done && !s.Running && s.Res.Err == nil && s.matcher != nil && s.replaceRun == nil
}

// replaceRun 是在后台写盘的一次替换（没开着的文件）：跑着时不能再替换，退出、换工作区等它写完（WritesRunning）。
type replaceRun struct {
	files int // 要写的文件数
}

// replacing 是在后台写盘的替换（WritesRunning 列它）：没有为空。
func (sm SearchMod) replacing() string {
	if r := sm.a.Ws.Search.replaceRun; r != nil {
		return i18n.Tn("替换 %d 个文件", r.files)
	}
	return ""
}

// CancelReplace 中断正在后台写盘的替换（退出 / 换工作区选"中断"时由 stopWrites 调）。
func (sm SearchMod) CancelReplace() { sm.a.Ws.Search.cancelReplace() }

// Preview 是第 i 处换成 Replace 之后的字（正则展开 $1，预览里对不上时原样给 Replace），换行画成 ⏎。
func (s *SearchState) Preview(i int) string {
	text := s.Replace
	if s.matcher != nil && i >= 0 && i < len(s.Res.Matches) {
		text, _ = s.matcher.Expand(s.Res.Matches[i], s.Replace)
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "⏎"), "\n", "⏎")
}

// ReplaceOne 换掉第 i 处（行上的按钮、⌘↩、右键菜单），不问。
func (sm SearchMod) ReplaceOne(i int) { sm.ReplaceMatches([]int{i}) }

// ReplaceFile 换掉第 i 处所在的文件里没排除的全部，不问。
func (sm SearchMod) ReplaceFile(i int) {
	s := &sm.a.Ws.Search
	if i < 0 || i >= len(s.Res.Matches) {
		return
	}
	lo, hi := s.fileRange(i)
	sm.ReplaceMatches(s.kept(lo, hi))
}

// FileCount 是第 i 处所在的文件里没排除的有几处。
func (s *SearchState) FileCount(i int) int {
	if i < 0 || i >= len(s.Res.Matches) {
		return 0
	}
	return len(s.kept(s.fileRange(i)))
}

// kept 是 [lo, hi) 里没排除的那几处的下标。
func (s *SearchState) kept(lo, hi int) []int {
	var idx []int
	for k := lo; k < hi; k++ {
		if !s.dismissed[keyOf(s.Res.Matches[k])] {
			idx = append(idx, k)
		}
	}
	return idx
}

// ReplaceAll 把没排除的全部换掉（"全部替换"按钮、替换框里回车）：先问，说清几处、几个文件、几个仓库，没开着的直接写盘。
func (sm SearchMod) ReplaceAll() {
	s := &sm.a.Ws.Search
	if !s.CanReplace() {
		return
	}
	idx := s.kept(0, len(s.Res.Matches))
	if len(idx) == 0 {
		return
	}
	files, repos := map[fileKey]bool{}, map[string]bool{}
	for _, i := range idx {
		m := s.Res.Matches[i]
		files[fileKey{m.Root, m.Path}], repos[m.Root] = true, true
	}
	title := i18n.Tn("把 %d 处换成 “%s”？", len(idx), strings.ReplaceAll(s.Replace, "\n", "⏎"))
	if s.Replace == "" {
		title = i18n.Tn("删掉这 %d 处？", len(idx))
	}
	ver, repl := s.ver, s.Replace
	sm.a.Ask(title, i18n.Tn("%d 个文件，%d 个仓库。没开着的文件直接写进磁盘：换完可以点摘要行的“撤销上次替换”写回，或用 Git 栏的 diff 看、不要了就丢弃。", len(files), len(repos)),
		i18n.T("全部替换"), func() {
			if sm.a.Ws.Search.ver != ver || sm.a.Ws.Search.Replace != repl {
				sm.a.Ws.Toast = i18n.T("搜索结果变了，没有替换；再看一眼再换")
				return
			}
			sm.ReplaceMatches(idx)
		})
}

// replaced 是一个文件替换的结果。
type replaced struct {
	repo        *Repo
	root        string
	path        string
	done, stale int
	fresh       []search.Match // 换完重搜的结果；nil 且 keep 时留着原来的
	keep        bool           // 没读到内容（只读、出错）：结果列表里照旧
	dirty       bool           // 只改了编辑器里的缓冲区（本来就改过没存）
	readonly    bool
	enc         textenc.Encoding // readonly 是因为编码（只读的编码、编不回原样的老编码）：报告里说是哪种
	lossy       bool             // enc 是编不回原样（Doc.Lossy）
	wrote       bool             // 写了磁盘
	buf         bool             // 改的是编辑器的缓冲区（撤销是编辑器里的 ⌘Z）
	undo        *undoFile        // 没开着、直接写了盘：撤销上次替换按它写回
	err         error
}

// ReplaceMatches 把 Res.Matches 里下标为 idx 的几处（排除了的跳过）换成 Replace，按文件一个个来，一个出错接着换别的。
func (sm SearchMod) ReplaceMatches(idx []int) {
	s := &sm.a.Ws.Search
	if !s.CanReplace() {
		return
	}
	type group struct {
		root, path string
		ms         []search.Match
	}
	var groups []*group
	byFile := map[fileKey]*group{}
	for _, i := range idx {
		if i < 0 || i >= len(s.Res.Matches) || s.dismissed[keyOf(s.Res.Matches[i])] {
			continue
		}
		m := s.Res.Matches[i]
		k := fileKey{m.Root, m.Path}
		g := byFile[k]
		if g == nil {
			g = &group{root: m.Root, path: m.Path}
			byFile[k] = g
			groups = append(groups, g)
		}
		g.ms = append(g.ms, m)
	}
	if len(groups) == 0 {
		return
	}
	// 开着的文件在主线程上改缓冲区；没开着的读盘、换、编码、写回放到后台一起做（几千个文件在主线程上要卡好几秒），
	// 写完回主线程合在一起：重搜的结果换进列表、记撤销、报告。跑着时不能再替换（CanReplace），退出、换工作区等它写完。
	results := make([]replaced, len(groups))
	var jobs []diskJob
	for i, g := range groups {
		repo := sm.a.RepoFor(g.root)
		if repo == nil || sm.openDocAt(g.root, g.path) != nil {
			results[i] = sm.replaceIn(g.root, g.path, g.ms)
			continue
		}
		jobs = append(jobs, diskJob{i: i, repo: repo, name: repo.Name, root: g.root, rel: g.path, ms: g.ms, dismissed: s.dismissedIn(g.root, g.path)})
	}
	what := replaceWhat{query: s.resQ.Text, repl: s.Replace}
	if len(jobs) == 0 {
		sm.finishReplace(results, true, what)
		return
	}
	gen, m, repl, maxSize := s.gen.Count(), s.matcher, s.Replace, s.resQ.MaxSize()
	rctx, rcancel := context.WithCancel(wsScope(sm.a).Ctx)
	s.replaceRun = &replaceRun{files: len(jobs)}
	s.replaceCancel = rcancel
	sm.a.Ws.Toast = i18n.Tn("正在替换 %d 个文件…", len(jobs))
	core.Go(wsScope(sm.a), func(ctx context.Context) ([]diskDone, error) {
		done := make([]diskDone, 0, len(jobs))
		for _, j := range jobs {
			if ctx.Err() != nil || rctx.Err() != nil { // 关了窗口或用户中断：后面的不写了
				break
			}
			done = append(done, replaceOnDisk(j, m, repl, maxSize))
		}
		return done, nil
	}, func(done []diskDone, err error) {
		rcancel()
		s.replaceRun = nil
		s.replaceCancel = nil
		if err != nil { // 工作区切换取消了 wsScope：不再动新工作区的状态，也不触发新工作区的 writesStopped
			return
		}
		same := s.gen.Is(gen) // 还是同一次搜索的结果（重搜了变了的文件不算换了一次）：排除了的跟着挪
		for _, d := range done {
			results[d.i] = d.res
			if same && d.changed {
				s.setDismissedIn(d.root, d.rel, d.moved)
			}
		}
		if len(done) < len(jobs) { // 中断了：没轮到的那几个文件没动，不是失败（它们在 results 里还是零值）
			skip := make(map[int]bool, len(jobs)-len(done))
			for _, j := range jobs[len(done):] {
				skip[j.i] = true
			}
			kept := results[:0]
			for i, r := range results {
				if !skip[i] {
					kept = append(kept, r)
				}
			}
			results = kept
		}
		sm.finishReplace(results, same, what)
		sm.space().writesStopped() // 在等写完的退出 / 换工作区接着走
	})
}

// replaceWhat 是一次替换开始时的搜索词和替换成的字：后台写着时用户可能已经开了新搜索，报告和日志用开始时的。
type replaceWhat struct{ query, repl string }

// finishReplace 是替换做完以后：重搜的结果换进列表（same：列表还是这次搜索的结果时；
// 期间开了新搜索就不换，旧查询的匹配不能混进新结果）、记撤销、报告。
func (sm SearchMod) finishReplace(results []replaced, same bool, what replaceWhat) {
	s := &sm.a.Ws.Search
	if same {
		fresh := map[fileKey][]search.Match{}
		for _, res := range results {
			if !res.keep && res.repo != nil {
				fresh[fileKey{res.root, res.path}] = res.fresh
			}
		}
		s.splice(fresh)
	}
	big := s.noteUndo(results)
	sm.reportReplace(results, what)
	if big {
		sm.a.Ws.Toast += i18n.Tf("；这次太大（原文件合计超过 %d MB），不能撤销", MaxUndoReplace>>20)
	}
}

// diskJob 是一个没开着的文件要在后台换的几处。只带主线程上取好的值，后台不碰 App 的状态。
type diskJob struct {
	i          int // 在 results 里的位置
	repo       *Repo
	name, root string
	rel        string
	ms         []search.Match
	dismissed  []matchKey // 这个文件里排除了的几处：换完跟着挪
}

// diskDone 是 diskJob 做完：结果、排除了的几处挪到了哪（changed：文件改了，原来的换成 moved）。
type diskDone struct {
	i         int
	root, rel string
	res       replaced
	moved     []matchKey
	changed   bool
}

// replaceIn 换掉一个文件里的 ms：开着、能编辑的改缓冲区，否则读盘、换好写回；换完在内存里重搜这个文件。
func (sm SearchMod) replaceIn(root, rel string, ms []search.Match) replaced {
	s := &sm.a.Ws.Search
	res := replaced{repo: sm.a.RepoFor(root), root: root, path: rel}
	if res.repo == nil {
		res.keep, res.err = true, errors.New(i18n.Tf("%s 已经不在列表里了", ms[0].Repo))
		return res
	}
	var (
		data, out []byte
		edits     []search.Edit
	)
	abs := filepath.Join(root, filepath.FromSlash(rel))
	link := errors.New(i18n.T("是符号链接，没替换（会改到它指向的文件）"))
	d := sm.openDocAt(root, rel)
	if fi, err := os.Lstat(abs); d != nil && err == nil && fi.Mode()&os.ModeSymlink != 0 {
		// 在编辑器里开着的符号链接也一样不换：改缓冲区、存盘都是改它指向的文件（可能在工作区外面）
		res.keep, res.err = true, link
		return res
	}
	if d != nil {
		if _, _, err := files.ConfinedPath(root, abs); err != nil {
			res.keep, res.err = true, err
			return res
		}
	}
	switch {
	case d != nil && !d.Editable():
		res.keep, res.readonly = true, true
		if !d.Enc.Writable() || d.Lossy || d.Broken {
			res.enc, res.lossy = d.Enc, d.Lossy
		}
		return res
	case d != nil && textenc.Unencodable(s.Replace, d.Enc) > 0:
		res.keep, res.err = true, errors.New(i18n.Tn("替换成的文字有 %d 个字 %s 写不了", textenc.Unencodable(s.Replace, d.Enc), d.Enc.Label()))
		return res
	case d != nil && (d.Modified() || !d.NeedsOverwrite()):
		// 编辑器里的就是最新的：改缓冲区（一步撤销）；本来没改过的顺手存盘（Write 按 d.Enc 编回），改过没存的只改不存
		data = []byte(d.Buf.String())
		edits, res.stale = s.matcher.Plan(data, ms, s.Replace)
		if len(edits) > 0 {
			clean := !d.Modified()
			res.buf = true
			d.Buf.Edit(bufEdits(edits)...)
			if clean {
				res.err = d.Write()
				res.wrote = res.err == nil
			}
			res.dirty = !clean || res.err != nil
		}
	default:
		// 开着没改、但磁盘上已经被别的程序改了（编辑器里那份是旧的）：直接改磁盘，和没开着的一样
		d := replaceOnDisk(diskJob{repo: res.repo, name: res.repo.Name, root: root, rel: rel, ms: ms, dismissed: s.dismissedIn(root, rel)},
			s.matcher, s.Replace, s.resQ.MaxSize())
		if d.changed {
			s.setDismissedIn(root, rel, d.moved)
		}
		return d.res
	}
	res.done = len(edits)
	if out == nil {
		out = search.Apply(data, edits)
	}
	s.moveDismissed(root, rel, data, out, edits)
	res.fresh = s.matcher.Find(out)
	for k := range res.fresh {
		res.fresh[k].Repo, res.fresh[k].Root, res.fresh[k].Path = res.repo.Name, root, rel
	}
	return res
}

// replaceOnDisk 换掉一个没开着的文件里的 j.ms：读盘、在解出来的文字上换、按原来的编码写回；换完在内存里重搜。
// 可以在后台调：只用 j 和传进来的值，不碰 App 的状态（排除了的几处算好挪到哪，主线程上再放回去）。
func replaceOnDisk(j diskJob, m *search.Matcher, repl string, maxSize int64) diskDone {
	res := replaced{repo: j.repo, root: j.root, path: j.rel}
	done := func() diskDone { return diskDone{i: j.i, root: j.root, rel: j.rel, res: res} }
	ms, root, rel := j.ms, j.root, j.rel
	abs := filepath.Join(root, filepath.FromSlash(rel))
	link := errors.New(i18n.T("是符号链接，没替换（会改到它指向的文件）"))
	var (
		data, out []byte
		edits     []search.Edit
	)
	fi, err := os.Lstat(abs)
	if err != nil {
		res.keep, res.err = true, err
		return done()
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		// 符号链接：写盘会改到它指向的文件（可能在工作区外面），确认框和 Git 面板说的却是这个链接（M26）
		res.keep, res.err = true, link
		return done()
	}
	realAbs, _, err := files.ConfinedPath(root, abs)
	if err != nil {
		res.keep, res.err = true, err
		return done()
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxSize {
		res.stale = len(ms)
		return done()
	}
	fp, _, err := files.OpenRegular(realAbs)
	if err != nil {
		if errors.Is(err, files.ErrNotRegular) {
			res.stale = len(ms)
			return done()
		}
		res.keep, res.err = true, err
		return done()
	}
	raw, err := io.ReadAll(io.LimitReader(fp, maxSize+1))
	_ = fp.Close()
	if err != nil {
		res.keep, res.err = true, err
		return done()
	}
	if int64(len(raw)) > maxSize {
		res.stale = len(ms)
		return done()
	}
	// 和打开时一样认编码（老编码编回去比对过）：在解出来的文字上换，按原来的编码写回（BOM 补回）；写不回的编码不动
	text, enc, editable := textenc.Decode(raw)
	if enc == textenc.Binary {
		res.stale = len(ms)
		return done()
	}
	if !editable {
		res.keep, res.readonly, res.enc, res.lossy = true, true, enc, enc.Writable() // 能写的编码还不能编辑 = 编不回原样
		return done()
	}
	if n := textenc.Unencodable(repl, enc); n > 0 {
		res.keep, res.err = true, errors.New(i18n.Tn("替换成的文字有 %d 个字 %s 写不了", n, enc.Label()))
		return done()
	}
	data = []byte(text)
	edits, res.stale = m.Plan(data, ms, repl)
	if len(edits) > 0 {
		out = search.Apply(data, edits)
		b := textenc.Encode(string(out), enc)
		if b == nil {
			res.keep, res.err = true, errors.New(i18n.Tf("编不回 %s", enc.Label()))
			return done()
		}
		if err := files.WriteAtomicNoSync(realAbs, b, fi.Mode().Perm()); err != nil {
			res.keep, res.err = true, err
			return done()
		}
		res.wrote = true
		res.undo = &undoFile{root: root, rel: rel, before: raw, afterSum: sha256.Sum256(b), mode: fi.Mode().Perm()}
	}
	res.done = len(edits)
	if out == nil {
		out = search.Apply(data, edits)
	}
	res.fresh = m.Find(out)
	for k := range res.fresh {
		res.fresh[k].Repo, res.fresh[k].Root, res.fresh[k].Path = j.name, root, rel
	}
	d := done()
	if len(edits) > 0 {
		d.moved, d.changed = shiftDismissed(j.dismissed, data, out, edits), true
	}
	return d
}

// openDocAt 是开着的、读好了的这个文件：标签，或 Diff 里改着的。
func (sm SearchMod) openDocAt(root, rel string) *docs.Doc {
	for _, d := range sm.edTabs().LiveDocs() {
		if d.IsFile() && d.Root == root && d.Rel == rel && d.Buf != nil {
			return d
		}
	}
	return nil
}

func bufEdits(edits []search.Edit) []text.Edit {
	out := make([]text.Edit, len(edits))
	for i, e := range edits {
		out[i] = text.Edit{Start: e.Start, End: e.End, Text: e.Text}
	}
	return out
}

// moveDismissed 让这个文件里排除了的几处跟着改动挪位置（同一行前面换长了、多了行），重搜之后还是排除着。
func (s *SearchState) moveDismissed(root, rel string, data, out []byte, edits []search.Edit) {
	if len(s.dismissed) == 0 || len(edits) == 0 {
		return
	}
	s.setDismissedIn(root, rel, shiftDismissed(s.dismissedIn(root, rel), data, out, edits))
}

// dismissedIn 是这个文件里排除了的几处。
func (s *SearchState) dismissedIn(root, rel string) []matchKey {
	var ks []matchKey
	for k := range s.dismissed {
		if k.root == root && k.path == rel {
			ks = append(ks, k)
		}
	}
	return ks
}

// setDismissedIn 把这个文件里排除了的几处换成 ks。
func (s *SearchState) setDismissedIn(root, rel string, ks []matchKey) {
	for k := range s.dismissed {
		if k.root == root && k.path == rel {
			delete(s.dismissed, k)
		}
	}
	for _, k := range ks {
		if s.dismissed == nil {
			s.dismissed = map[matchKey]bool{}
		}
		s.dismissed[k] = true
	}
}

// shiftDismissed 是排除了的几处 ks 在 data 按 edits 改成 out 之后挪到哪（那一处被换掉了的不要）。不碰状态，后台可以调。
func shiftDismissed(ks []matchKey, data, out []byte, edits []search.Edit) []matchKey {
	var moved []matchKey
	for _, k := range ks {
		if line, col, ok := search.Shift(data, out, edits, k.line, k.col); ok {
			moved = append(moved, matchKey{k.root, k.path, line, col})
		}
	}
	return moved
}

// splice 把重搜的几个文件的结果换进 Res.Matches（顺序不变，没有结果了的文件去掉），重算文件数和列表的行。
// 选中留在原来的位置（换掉一处后就是同一个文件的下一处，文件换完了是下一个文件）。
func (s *SearchState) splice(fresh map[fileKey][]search.Match) {
	ms := s.Res.Matches
	out := make([]search.Match, 0, len(ms))
	files := 0
	for i := 0; i < len(ms); {
		_, j := s.fileRange(i)
		group := ms[i:j]
		if f, ok := fresh[fileKey{ms[i].Root, ms[i].Path}]; ok {
			group = f
		}
		if len(group) > 0 {
			out = append(out, group...)
			files++
		}
		i = j
	}
	s.Res.Matches, s.Res.Files = out, files
	s.rebuild()
}

// reportReplace 说换了多少（提示），记进输出栏（每个仓库一条），刷新写过盘的仓库的 Git 状态；有出错的弹出来。
func (sm SearchMod) reportReplace(results []replaced, what replaceWhat) {
	var done, files, stale, dirty, readonly int
	var fails, encs []string // encs：因为编码只读的文件各是哪种（去重，按出现的顺序）
	encRO := 0
	type repoLog struct {
		n, files int
		lines    []string
		failed   bool
	}
	logs := map[*Repo]*repoLog{}
	var order []*Repo
	for _, r := range results {
		done, stale = done+r.done, stale+r.stale
		if r.done > 0 {
			files++
		}
		if r.dirty && r.err == nil {
			dirty++
		}
		switch {
		case r.readonly && r.enc != "":
			encRO++
			l := r.enc.Label()
			if r.lossy {
				l = i18n.Tf("%s 编不回原样", l)
			}
			if !slices.Contains(encs, l) {
				encs = append(encs, l)
			}
		case r.readonly:
			readonly++
		}
		if r.repo == nil {
			fails = append(fails, fmt.Sprintf("%s%s%v", r.path, i18n.Colon(), r.err))
			continue
		}
		l := logs[r.repo]
		if l == nil {
			l = &repoLog{}
			logs[r.repo] = l
			order = append(order, r.repo)
		}
		switch {
		case r.err != nil:
			fails = append(fails, fmt.Sprintf("%s/%s%s%v", r.repo.Name, r.path, i18n.Colon(), r.err))
			l.lines, l.failed = append(l.lines, fmt.Sprintf("%s%s%v", r.path, i18n.Colon(), r.err)), true
		case r.done > 0:
			l.n, l.files = l.n+r.done, l.files+1
			l.lines = append(l.lines, i18n.Tf("%s：%d 处", r.path, r.done))
		}
		if r.wrote && !r.repo.Gone() { // 后台写的时候移除了的仓库不刷新
			sm.repos().RefreshRepo(r.repo, WhyFileOp)
		}
	}
	for _, r := range order {
		if l := logs[r]; len(l.lines) > 0 {
			sm.a.Log(r, i18n.Tn("替换 “%s” → “%s”：%d 处 / %d 个文件", what.query, what.repl, l.n, l.files), strings.Join(l.lines, "\n"), l.failed)
		}
	}
	switch {
	case done > 0:
		sm.a.Ws.Toast = i18n.Tn("替换了 %d 处，%d 个文件", done, files)
	case stale > 0:
		sm.a.Ws.Toast = i18n.Tn("这 %d 处在搜完后变了，没动", stale)
		stale = 0
	case encRO > 0:
		sm.a.Ws.Toast = i18n.Tn("%d 个文件因为编码只读（%s），没换", encRO, i18n.List(encs))
		encRO = 0
	case readonly > 0:
		sm.a.Ws.Toast = i18n.T("只读的文件没动")
		readonly = 0
	default:
		sm.a.Ws.Toast = ""
	}
	if stale > 0 {
		sm.a.Ws.Toast += i18n.Tn("；%d 处在搜完后变了，没动", stale)
	}
	if encRO > 0 {
		sm.a.Ws.Toast += i18n.Tn("；%d 个文件因为编码只读（%s），没换", encRO, i18n.List(encs))
	}
	if readonly > 0 {
		sm.a.Ws.Toast += i18n.Tn("；%d 个文件只读，没动", readonly)
	}
	if dirty > 0 {
		sm.a.Ws.Toast += i18n.Tn("；%d 个文件在编辑器里改了，还没保存", dirty)
	}
	if len(fails) > 0 {
		slices.Sort(fails)
		sm.a.Fail(i18n.T("替换失败"), errors.New(strings.Join(fails, "\n")))
	}
}
