package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是搜索页的替换（⇧⌘H）：结果的预览里画出换成什么，可以排除某几处，逐处 / 逐个文件 / 全部替换。
// 开着的文件改编辑器的缓冲区（本来没改过的顺手存盘，改过没存的只改不存，⌘Z 一步撤销），没开的直接读盘、换好写回，
// 写之前和写进去的那份记进本地历史，写回的能一次次撤销（replaceundo.go），换过的文件列在结果列表那里（replacechanged.go）；
// 搜索的位置是解码后的文字里的（= 缓冲区里的），不是 UTF-8 的文件也在文字上换、按原来的编码写回。全部替换先问。每一处换之前都核对它还在原位（internal/search 的 Plan），搜完之后改过的不动。
// 换完在内存里重搜改过的文件，结果列表跟着变。

// ShowReplace 打开搜索页并显示替换那一行（⇧⌘H）：搜索框里有字就把焦点给替换框。
func (sm SearchMod) ShowReplace() {
	sm.ShowSearch()
	s := sm.st()
	s.Replacing = true
	if s.Query.Text != "" {
		sm.a.Win().RequestFocus(FocusReplace)
	}
}

// CanReplace 是现在能不能替换：搜完了、没出错、不在搜，上一次替换也写完了（replaceRun）。
func (s *SearchState) CanReplace() bool {
	return s.Done && !s.Running && s.Res.Err == nil && s.matcher != nil && s.replaceRun == nil
}

// ReplaceWhy 是现在不能替换的原因（结果的右键菜单）；能替换为空。
func (s *SearchState) ReplaceWhy() string {
	switch {
	case s.CanReplace():
		return ""
	case s.replaceRun != nil:
		return i18n.T("上一次替换还没写完")
	case s.Running || !s.Done:
		return i18n.T("还没搜完")
	}
	return i18n.T("没有要替换的")
}

// replaceRun 是在后台写盘的一次替换（没开着的文件）：跑着时不能再替换，退出、换工作区先问要不要中断（WritesRunning、CancelReplace）。
type replaceRun struct {
	files int // 要写的文件数
}

// replacing 是在后台写盘的替换（WritesRunning 列它）：没有为空。
func (sm SearchMod) replacing() string {
	if r := sm.st().replaceRun; r != nil {
		return i18n.Tn("替换 %d 个文件", r.files)
	}
	return ""
}

// CancelReplace 中断正在后台写盘的替换（退出 / 换工作区选"中断"时由 stopWrites 调）。
func (sm SearchMod) CancelReplace() { sm.st().cancelReplace() }

// KeepCase 是替换时保留大小写（替换框里的开关，查找条的替换也听它）：DISCOUNT 换成 REBATE，Discount 换成 Rebate。
func (sm SearchMod) KeepCase() bool { return sm.a.W.Shared.KeepCase }

// SetKeepCase 开、关保留大小写，记住（每个窗口、查找条都是它）。
func (sm SearchMod) SetKeepCase(on bool) {
	if sm.a.W.Shared.KeepCase != on {
		sm.a.W.Shared.KeepCase = on
		sm.a.MarkDirty()
	}
}

// replacer 是换字用的 matcher：听保留大小写的开关。没有搜完的结果时是 nil。
func (sm SearchMod) replacer() *search.Matcher { return sm.st().matcher.KeepCase(sm.KeepCase()) }

// Preview 是第 i 处换成 Replace 之后的字（正则展开 $1、保留大小写，预览里对不上时原样给 Replace），换行画成 ⏎。
func (sm SearchMod) Preview(i int) string {
	s := sm.st()
	text := s.Replace
	if s.matcher != nil && i >= 0 && i < len(s.Res.Matches) {
		text, _ = sm.replacer().Expand(s.Res.Matches[i], s.Replace)
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "⏎"), "\n", "⏎")
}

// ReplaceLine 换掉第 i 处那一行的几处（行上的按钮、⌘↩、右键菜单），不问。
func (sm SearchMod) ReplaceLine(i int) { sm.ReplaceMatches(sm.st().LineHits(i)) }

// ReplaceFile 换掉第 i 处所在的文件里没排除的全部，不问。
func (sm SearchMod) ReplaceFile(i int) {
	s := sm.st()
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
func (s *SearchState) kept(lo, hi int) []int { return s.keptTo(nil, lo, hi) }

// keptTo 是 kept，接在 idx 后面。
func (s *SearchState) keptTo(idx []int, lo, hi int) []int {
	for k := lo; k < hi; k++ {
		if len(s.dismissed) == 0 || s.dismissed[keyOf(s.Res.Matches[k])] == 0 {
			idx = append(idx, k)
		}
	}
	return idx
}

// ReplaceAll 把没排除的全部换掉（"全部替换"按钮、替换框里回车）：先问，说清几处、几个文件、几个仓库（不止一个时），没开着的直接写盘。
func (sm SearchMod) ReplaceAll() {
	s := sm.st()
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
	ver, what := s.ver, sm.what()
	where := i18n.Tn("%d 个文件，%d 个仓库。", len(files), len(repos))
	if sm.a.Ws.OneRepo() != nil {
		where = i18n.Tn("%d 个文件。", len(files))
	}
	sm.a.Ask(title, where+i18n.T("没开着的文件直接写进磁盘，换完可以撤销。"),
		i18n.T("全部替换"), func() {
			if sm.st().ver != ver || sm.what() != what {
				sm.a.SayNot(i18n.T("搜索结果变了，没有替换；再看一眼再换"))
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
	local       []history.Entry  // 直接写了盘的，本地历史现在的条目（recordWrite）；不记的是 nil
	err         error
}

// ReplaceMatches 把 Res.Matches 里下标为 idx 的几处（排除了的跳过）换成 Replace，按文件一个个来，一个出错接着换别的。
func (sm SearchMod) ReplaceMatches(idx []int) {
	s := sm.st()
	if !s.CanReplace() {
		return
	}
	groups := s.byFile(idx)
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
		j := sm.diskJob(repo, g.path, g.ms)
		j.i = i
		jobs = append(jobs, j)
	}
	what := sm.what()
	if len(jobs) == 0 {
		sm.finishReplace(results, true, what)
		return
	}
	gen, m, repl, maxSize := s.gen.Count(), sm.replacer(), s.Replace, s.resQ.MaxSize()
	unsaved := sm.a.Ed().unsavedFiles()
	rctx, rcancel := context.WithCancel(wsScope(sm.a).Ctx)
	run := &replaceRun{files: len(jobs)}
	s.replaceRun, s.replaceCancel = run, rcancel
	sm.a.SayWhile(replaceTopic, i18n.Tn("正在替换 %d 个文件…", len(jobs)), func() bool { return s.replaceRun == run })
	core.Go(wsScope(sm.a), func(ctx context.Context) ([]diskDone, error) {
		done := make([]diskDone, 0, len(jobs))
		for _, j := range jobs {
			if ctx.Err() != nil || rctx.Err() != nil { // 关了窗口或用户中断：后面的不写了
				break
			}
			done = append(done, replaceOnDisk(j, m, repl, maxSize, unsaved))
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
		// 中断了：没轮到的那几个文件没动，不是失败（它们在 results 里还是零值）
		for _, j := range slices.Backward(jobs[len(done):]) {
			results = slices.Delete(results, j.i, j.i+1)
		}
		sm.finishReplace(results, same, what)
		sm.a.Space().writesStopped() // 在等写完的退出 / 换工作区接着走
	})
}

// fileMatches 是一个文件里要替换的几处。
type fileMatches struct {
	root, path string
	ms         []search.Match
}

// byFile 把结果里的第 idx 处（排除了的不算）按文件分开，文件的顺序照 idx 里先后。
func (s *SearchState) byFile(idx []int) []*fileMatches {
	var groups []*fileMatches
	at := map[fileKey]*fileMatches{}
	for _, i := range idx {
		if i < 0 || i >= len(s.Res.Matches) || s.dismissed[keyOf(s.Res.Matches[i])] > 0 {
			continue
		}
		m := s.Res.Matches[i]
		k := fileKey{m.Root, m.Path}
		g := at[k]
		if g == nil {
			g = &fileMatches{root: m.Root, path: m.Path}
			at[k] = g
			groups = append(groups, g)
		}
		g.ms = append(g.ms, m)
	}
	return groups
}

// replaceWhat 是一次替换开始时的搜索词、替换成的字和保不保留大小写：后台写着时用户可能已经开了新搜索，报告、日志、撤销用开始时的。
type replaceWhat struct {
	query, repl string
	keepCase    bool
}

func (sm SearchMod) what() replaceWhat {
	return replaceWhat{query: sm.st().resQ.Text, repl: sm.st().Replace, keepCase: sm.KeepCase()}
}

// replaceTopic 是替换和撤销替换的提示（App.About）：“正在替换…”就地换成结果，不摞两条。
const replaceTopic = "search.replace"

// finishReplace 是替换做完以后：重搜的结果换进列表（same：列表还是这次搜索的结果时；
// 期间开了新搜索就不换，旧查询的匹配不能混进新结果）、记撤销、报告。
func (sm SearchMod) finishReplace(results []replaced, same bool, what replaceWhat) {
	s := sm.st()
	if same {
		fresh := map[fileKey][]search.Match{}
		for _, res := range results {
			if !res.keep && res.repo != nil {
				fresh[fileKey{res.root, res.path}] = res.fresh
			}
		}
		s.splice(fresh)
	}
	local := map[string][]history.Entry{}
	for _, res := range results {
		if res.local != nil {
			local[res.undo.abs()] = res.local
		}
	}
	sm.a.Hist().batchRecorded(local)
	u, big := s.noteUndo(results, what)
	if same {
		s.noteChanged(results, u)
	}
	sm.reportReplace(results, what, u)
	if big {
		sm.a.SayMore(i18n.Tf("；这次太大（原文件合计超过 %d MB），不能撤销", MaxUndoReplace>>20))
	}
	sm.a.About(replaceTopic)
}

// diskJob 是一个没开着的文件要在后台换的几处。只带主线程上取好的值，后台不碰 App 的状态。
type diskJob struct {
	i          int // 在 results 里的位置
	repo       *Repo
	name, root string
	rel        string
	ms         []search.Match
	dismissed  map[matchKey]int // 这个文件里排除了的几处：换完跟着挪
	hist       *history.Store   // 记进哪个本地历史，不记的是 nil
}

// diskJob 是换掉 repo 里没开着的 rel 的几处 ms 要带到后台的。
func (sm SearchMod) diskJob(repo *Repo, rel string, ms []search.Match) diskJob {
	return diskJob{repo: repo, name: repo.Name, root: repo.Root, rel: rel, ms: ms, dismissed: sm.st().dismissedIn(repo.Root, rel),
		hist: sm.a.Hist().batchFor(filepath.Join(repo.Root, filepath.FromSlash(rel)))}
}

// diskDone 是 diskJob 做完：结果、排除了的几处挪到了哪（changed：文件改了，原来的换成 moved）。
type diskDone struct {
	i         int
	root, rel string
	res       replaced
	moved     map[matchKey]int
	changed   bool
}

// replaceIn 换掉文件 root/rel 里的 ms：在编辑器里开着的改缓冲区，没开着的写盘。
func (sm SearchMod) replaceIn(root, rel string, ms []search.Match) replaced {
	s := sm.st()
	res := replaced{repo: sm.a.RepoFor(root), root: root, path: rel}
	if res.repo == nil {
		return res.fail(errors.New(i18n.Tf("%s 已经不在列表里了", ms[0].Repo)))
	}
	d := sm.openDocAt(root, rel)
	if d != nil {
		if _, err := replaceablePath(root, rel); err != nil { // 改缓冲区、存盘也都是改链接指向的文件
			return res.fail(err)
		}
		if !d.Editable() {
			res.keep, res.readonly = true, true
			if !d.Enc.Writable() || d.Lossy || d.Broken {
				res.enc, res.lossy = d.Enc, d.Lossy
			}
			return res
		}
		if err := encodable(s.Replace, d.Enc); err != nil {
			return res.fail(err)
		}
	}
	if d == nil || !d.Modified() && d.NeedsOverwrite() {
		// 开着没改、但磁盘上已经被别的程序改了（编辑器里那份是旧的）：直接改磁盘，和没开着的一样
		done := replaceOnDisk(sm.diskJob(res.repo, rel, ms), sm.replacer(), s.Replace, s.resQ.MaxSize(), sm.a.Ed().unsavedFiles())
		if done.changed {
			s.setDismissedIn(root, rel, done.moved)
		}
		return done.res
	}
	// 编辑器里的就是最新的：改缓冲区（一步撤销）；本来没改过的顺手存盘（Write 按 d.Enc 编回），改过没存的只改不存
	data := []byte(d.Buf.String())
	edits, stale := sm.replacer().Plan(data, ms, s.Replace)
	res.stale = stale
	if len(edits) > 0 {
		clean := !d.Modified()
		res.buf = true
		d.Buf.Edit(bufEdits(edits)...)
		if clean {
			res.err = sm.a.Hist().diskWrite(d, d.Write)
			res.wrote = res.err == nil
		}
		res.dirty = !clean || res.err != nil
	}
	out := search.Apply(data, edits)
	s.moveDismissed(root, rel, data, out, edits)
	res.refind(s.matcher, res.repo.Name, out, len(edits))
	return res
}

// fail 是没换成的结果：列表里照旧。
func (r replaced) fail(err error) replaced {
	r.keep, r.err = true, err
	return r
}

// refind 记下换了 n 处，在换完的文字 out 里重搜；name 是仓库的名字（后台不读 repo）。
func (r *replaced) refind(m *search.Matcher, name string, out []byte, n int) {
	r.done, r.fresh = n, m.Find(out)
	for k := range r.fresh {
		r.fresh[k].Repo, r.fresh[k].Root, r.fresh[k].Path = name, r.root, r.path
	}
}

// replaceablePath 是文件 root/rel 的真实路径；不能换的报错：它自己是符号链接（写盘会改到它指向的文件，可能在工作区外面，
// 确认框和 Git 面板说的却是这个链接），或者落在仓库外面、.git 里。
func replaceablePath(root, rel string) (string, error) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if fi, err := os.Lstat(abs); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", errors.New(i18n.T("是符号链接，没替换（会改到它指向的文件）"))
	}
	real, _, err := files.ConfinedPath(root, abs)
	return real, err
}

// encodable 看 enc 写不写得了替换成的 repl。
func encodable(repl string, enc textenc.Encoding) error {
	if n := textenc.Unencodable(repl, enc); n > 0 {
		return errors.New(i18n.Tn("替换成的文字有 %d 个字 %s 写不了", n, enc.Label()))
	}
	return nil
}

// replaceOnDisk 换掉一个没开着的文件里的 j.ms：读盘、在解出来的文字上换、按原来的编码写回；换完在内存里重搜。
// unsaved 是编辑器里改了还没保存的（unsavedFiles）：别的窗口开着、这个窗口经符号链接开着的也不写，写了那边保存时就冲突。
// 可以在后台调：只用 j 和传进来的值，不碰 App 的状态（排除了的几处算好挪到哪，主线程上再放回去）。
func replaceOnDisk(j diskJob, m *search.Matcher, repl string, maxSize int64, unsaved []os.FileInfo) diskDone {
	d := diskDone{i: j.i, root: j.root, rel: j.rel, res: replaced{repo: j.repo, root: j.root, path: j.rel}}
	fail := func(err error) diskDone {
		d.res = d.res.fail(err)
		return d
	}
	real, err := replaceablePath(j.root, j.rel)
	if err != nil {
		return fail(err)
	}
	raw, fi, err := files.ReadRegular(real, maxSize)
	// 和打开时一样认编码（老编码编回去比对过）：在解出来的文字上换，按原来的编码写回（BOM 补回）；写不回的编码不动
	text, enc, editable := textenc.Decode(raw)
	switch {
	case errors.Is(err, files.ErrNotRegular), errors.Is(err, files.ErrTooLarge), err == nil && enc == textenc.Binary:
		d.res.stale = len(j.ms) // 搜过之后换成了搜索不看的那种
		return d
	case err != nil:
		return fail(err)
	case isUnsaved(unsaved, fi):
		return fail(errors.New(i18n.T("在编辑器里改了还没保存")))
	case !editable:
		d.res.keep, d.res.readonly, d.res.enc, d.res.lossy = true, true, enc, enc.Writable() // 能写的编码还不能编辑 = 编不回原样
		return d
	}
	if err := encodable(repl, enc); err != nil {
		return fail(err)
	}
	data := []byte(text)
	edits, stale := m.Plan(data, j.ms, repl)
	d.res.stale = stale
	out := search.Apply(data, edits)
	if len(edits) > 0 {
		b := textenc.Encode(string(out), enc)
		if b == nil {
			return fail(errors.New(i18n.Tf("编不回 %s", enc.Label())))
		}
		undo := &undoFile{root: j.root, rel: j.rel, before: raw, edits: edits, afterSum: sha256.Sum256(b), mode: fi.Mode().Perm()}
		d.res.local, err = recordWrite(j.hist, undo.abs(), raw, b, history.WhyReplace, func() error {
			return files.WriteAtomicNoSync(real, b, fi.Mode().Perm())
		})
		if err != nil {
			return fail(err)
		}
		d.res.wrote, d.res.undo = true, undo
		d.moved, d.changed = shiftDismissed(m, j.dismissed, data, out, edits), true
	}
	d.res.refind(m, j.name, out, len(edits))
	return d
}

// openDocAt 是开着的、读好了的这个文件：标签，或 Diff 里改着的。
func (sm SearchMod) openDocAt(root, rel string) *docs.Doc {
	for _, d := range sm.a.Ed().LiveDocs() {
		if r, p := fileOf(d); d.IsFile() && r == root && p == rel && d.Buf != nil {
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
	s.setDismissedIn(root, rel, shiftDismissed(s.matcher, s.dismissedIn(root, rel), data, out, edits))
}

// dismissedIn 是这个文件里排除了的几处。
func (s *SearchState) dismissedIn(root, rel string) map[matchKey]int {
	ks := map[matchKey]int{}
	for k, step := range s.dismissed {
		if k.root == root && k.path == rel {
			ks[k] = step
		}
	}
	return ks
}

// setDismissedIn 把这个文件里排除了的几处换成 ks。
func (s *SearchState) setDismissedIn(root, rel string, ks map[matchKey]int) {
	maps.DeleteFunc(s.dismissed, func(k matchKey, _ int) bool { return k.root == root && k.path == rel })
	if s.dismissed == nil {
		s.dismissed = map[matchKey]int{}
	}
	maps.Copy(s.dismissed, ks)
}

// shiftDismissed 是排除了的几处 ks 在 data 按 edits 改成 out 之后挪到哪（那一处被换掉了的不要）。不碰状态，后台可以调。
func shiftDismissed(m *search.Matcher, ks map[matchKey]int, data, out []byte, edits []search.Edit) map[matchKey]int {
	if len(ks) == 0 {
		return nil
	}
	moved := map[matchKey]int{}
	data, out = m.Breaks(data), m.Breaks(out)
	for k, step := range ks {
		if line, col, ok := search.Shift(data, out, edits, k.line, k.col); ok {
			moved[matchKey{k.root, k.path, line, col}] = step
		}
	}
	return moved
}

// splice 把重搜的几个文件的结果换进 Res.Matches（顺序不变，没有结果了的文件去掉），重算文件数和列表的行。
// 选中的那一处还在就跟着它，换掉了就是顶上来的那一行：同一个文件的下一处，文件换完了是下一个文件（keepSel）。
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
func (sm SearchMod) reportReplace(results []replaced, what replaceWhat, undo *replaceUndo) {
	var done, files, stale, dirty, readonly int
	logs := fileLogs{all: sm.a.Ws.Repos}
	var encs []string // 因为编码只读的文件各是哪种（去重，按出现的顺序）
	encRO := 0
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
			logs.fails = append(logs.fails, fmt.Sprintf("%s%s%v", r.path, i18n.Colon(), r.err))
			continue
		}
		switch {
		case r.err != nil:
			logs.fail(r.repo, r.path, r.err)
		case r.done > 0:
			l := logs.add(r.repo, i18n.Tf("%s：%d 处", r.path, r.done))
			l.n, l.files = l.n+r.done, l.files+1
		}
		if r.wrote && !r.repo.Gone() { // 后台写的时候移除了的仓库不刷新
			sm.a.Repos().RefreshRepo(r.repo, WhyFileOp)
		}
	}
	for _, l := range logs.repos {
		sm.a.Log(l.repo, i18n.Tn("替换 “%s” → “%s”：%d 处 / %d 个文件", what.query, what.repl, l.n, l.files), l.text(), l.failed)
	}
	switch {
	case done > 0:
		sm.a.Say(i18n.Tn("替换了 %d 处，%d 个文件", done, files))
	case stale > 0:
		sm.a.SayNot(i18n.Tn("这 %d 处在搜完后变了，没动", stale))
		stale = 0
	case encRO > 0:
		sm.a.SayNot(i18n.Tn("%d 个文件因为编码只读（%s），没换", encRO, i18n.List(encs)))
		encRO = 0
	case readonly > 0:
		sm.a.SayNot(i18n.T("只读的文件没动"))
		readonly = 0
	default:
		sm.a.Say("")
	}
	if stale > 0 {
		sm.a.SayMore(i18n.Tn("；%d 处在搜完后变了，没动", stale))
	}
	if encRO > 0 {
		sm.a.SayMore(i18n.Tn("；%d 个文件因为编码只读（%s），没换", encRO, i18n.List(encs)))
	}
	if readonly > 0 {
		sm.a.SayMore(i18n.Tn("；%d 个文件只读，没动", readonly))
	}
	if dirty > 0 {
		sm.a.SayMore(i18n.Tn("；%d 个文件在编辑器里改了，还没保存", dirty))
	}
	if undo != nil {
		sm.offerUndo(undo)
	}
	slices.Sort(logs.fails)
	if err := logs.err(); err != nil {
		sm.a.Fail(i18n.T("替换失败"), err)
	}
}
