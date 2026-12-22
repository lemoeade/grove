package app

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是撤销上次替换：替换时没开着、直接写了盘的文件记下替换前的字节，"撤销上次替换"问过之后
// 把还是替换完那个样子的写回去（替换之后又被改过的不动）。开着的文件改的是缓冲区，在编辑器里 ⌘Z。
// 语言服务器的重构（改名符号、代码操作，langclient 的 lspedit.go）直接写了盘的文件也记在这里，同一条命令撤销（"撤销上次替换或重构"）：
// 替换和重构谁在后记谁。只记最近一次，在这个窗口里（不存进 state.json）。

// MaxUndoReplace 是一次替换最多记多少字节的原文件，再多这次就不能撤销。
const MaxUndoReplace = 20 << 20

// replaceUndo 是一次替换（或重构）能撤销的部分。
type replaceUndo struct {
	at       time.Time
	files    []undoFile
	open     int  // 这次改的是编辑器缓冲区的文件数（撤销时提醒在编辑器里 ⌘Z）
	refactor bool // 是语言服务器的重构（langhost.go 的 reportRefactor），不是搜索页的替换：说法不同，写回时记本地历史
}

// undoFile 是一个直接写了盘的文件：替换前的字节、写进去的字节的摘要、权限。
type undoFile struct {
	root, rel string
	before    []byte
	edits     []search.Edit // 替换时在 before 解出来的文字上做的改动：撤销后排除了的几处按它挪回来；重构的没有
	afterSum  [sha256.Size]byte
	mode      os.FileMode
}

// noteUndo 在一次替换之后记下能撤销的：什么都没换的不算一次。big 见 remember。
func (s *SearchState) noteUndo(results []replaced) (big bool) {
	u := &replaceUndo{at: time.Now()}
	done := 0
	for _, r := range results {
		done += r.done
		switch {
		case r.undo != nil:
			u.files = append(u.files, *r.undo)
		case r.buf && r.done > 0:
			u.open++
		}
	}
	return done > 0 && s.remember(u)
}

// noteRefactor 在语言服务器的一次重构写了盘之后记下能撤销的。
func (sm SearchMod) noteRefactor(files []undoFile, open int) (big bool) {
	return sm.st().remember(&replaceUndo{at: time.Now(), files: files, open: open, refactor: true})
}

// remember 用 u 盖掉上一次能撤销的；没有文件写过盘（只改了缓冲区）的清掉。原文件合计超过 MaxUndoReplace 的也清掉，
// big 为 true（报告里说）。
func (s *SearchState) remember(u *replaceUndo) (big bool) {
	size := 0
	for _, f := range u.files {
		size += len(f.before)
	}
	s.lastReplace = nil
	if big = size > MaxUndoReplace; !big && len(u.files) > 0 {
		s.lastReplace = u
	}
	return big
}

// CanUndoReplace 是有能撤销的替换或重构（摘要行的"撤销上次替换"、命令面板）。
func (s *SearchState) CanUndoReplace() bool { return s.lastReplace != nil && s.replaceRun == nil } // 写着的时候不撤（会和它抢着写同几个文件）

// UndoIsRefactor 是能撤销的那次是重构（摘要行的链接写"撤销上次重构"）。
func (s *SearchState) UndoIsRefactor() bool { return s.lastReplace != nil && s.lastReplace.refactor }

// UndoReplaceTip 是"撤销上次替换"的提示：哪一次、几个文件。
func (s *SearchState) UndoReplaceTip() string {
	u := s.lastReplace
	if u == nil {
		return ""
	}
	if u.refactor {
		return i18n.Tn("把 %s 那次重构直接写进磁盘的 %d 个文件写回重构前的内容（先问）", u.at.Format("15:04"), len(u.files))
	}
	return i18n.Tn("把 %s 那次替换直接写进磁盘的 %d 个文件写回替换前的内容（先问）", u.at.Format("15:04"), len(u.files))
}

// UndoReplace 问过之后撤销上次替换：直接写了盘的文件写回替换前的内容。
func (sm SearchMod) UndoReplace() {
	s := sm.st()
	u := s.lastReplace
	if u == nil || s.replaceRun != nil {
		return
	}
	title, msg := i18n.T("撤销上次替换？"), i18n.Tn("把 %d 个文件写回替换前的内容", len(u.files))
	if u.refactor {
		title, msg = i18n.T("撤销上次重构？"), i18n.Tn("把 %d 个文件写回重构前的内容", len(u.files))
	}
	if u.open > 0 {
		msg += i18n.Tn("（开着的 %d 个文件请在编辑器里 ⌘Z）", u.open)
	}
	if u.refactor {
		msg += i18n.T("。重构之后又改过的文件不动。")
	} else {
		msg += i18n.T("。替换之后又改过的文件不动。")
	}
	sm.a.Ask(title, msg, i18n.T("撤销"), func() {
		if sm.st().lastReplace != u || sm.st().replaceRun != nil {
			sm.a.SayNot(i18n.T("问的时候又替换或重构了一次，没有撤销"))
			return
		}
		sm.undoReplace(u)
	})
}

// undoReplace 写回 u 里还是替换完那个样子的文件，刷新这些仓库，结果里重搜这些文件（不在结果里了的插回去）。
func (sm SearchMod) undoReplace(u *replaceUndo) {
	s := sm.st()
	if s.replaceRun != nil {
		return
	}
	s.lastReplace = nil
	logs := fileLogs{all: sm.a.Ws.Repos}
	var restored, changed int
	fresh, moved := map[fileKey][]search.Match{}, map[fileKey][]matchKey{}
	wants := s.wants()
	var buf []byte
	for _, f := range u.files {
		r := sm.a.RepoFor(f.root)
		if r == nil {
			changed++
			continue
		}
		real, err := f.untouched()
		switch {
		case err != nil && u.refactor:
			changed++
			logs.add(r, i18n.Tf("%s：重构之后改过了，没动", f.rel))
			continue
		case err != nil:
			changed++
			logs.add(r, i18n.Tf("%s：替换之后改过了，没动", f.rel))
			continue
		case sm.openDocModified(f.root, f.rel):
			changed++
			logs.add(r, i18n.Tf("%s：在编辑器里改了还没保存，没动", f.rel))
			continue
		}
		write := func() error { return files.WriteAtomicNoSync(real, f.before, f.mode) }
		if u.refactor { // 重构写进去的那份记过本地历史；写回的这份也记一条
			err = sm.a.Hist().recorded(f.abs(), history.WhyRefactor, write)
		} else {
			err = write()
		}
		if err != nil {
			logs.fail(r, f.rel, err)
			continue
		}
		restored++
		logs.add(r, i18n.Tf("%s：写回了", f.rel)).n++
		if wants(r, f.rel) {
			ms := s.matcher.FindFile(real, s.resQ.MaxSize(), &buf)
			for i := range ms {
				ms[i].Repo, ms[i].Root, ms[i].Path = r.Name, f.root, f.rel
			}
			fresh[fileKey{f.root, f.rel}] = ms
			if ks := s.dismissedIn(f.root, f.rel); len(ks) > 0 && len(f.edits) > 0 {
				text, _, _ := textenc.Decode(f.before)
				was := []byte(text)
				moved[fileKey{f.root, f.rel}] = shiftDismissed(s.matcher, ks, search.Apply(was, f.edits), was, search.Inverse(was, f.edits))
			}
		}
	}
	if len(fresh) > 0 {
		sm.spliceBack(fresh, moved)
	}
	sm.reportUndo(u.refactor, &logs, restored, changed)
}

// wants 返回的函数是仓库 r 里的 rel 归不归现在这份结果管：替换之后可能换了条件、换了范围再撤销，
// 不在里面的不能插进结果（接着全部替换会改到它）。没有搜完的结果时都不归。
func (s *SearchState) wants() func(r *Repo, rel string) bool {
	filter, err := s.resQ.Filter()
	if !s.Done || s.matcher == nil || err != nil {
		return func(*Repo, string) bool { return false }
	}
	sc := s.Scope
	return func(r *Repo, rel string) bool {
		return filter(r.Name, rel) && (sc == nil || sc.Root == r.Root && (sc.Dir == "" || files.Under(rel, sc.Dir)))
	}
}

// abs 是这个文件的绝对路径。
func (f *undoFile) abs() string { return filepath.Join(f.root, filepath.FromSlash(f.rel)) }

// untouched 核对磁盘上的还是写进去的那份，返回解开符号链接的路径。写的是仓库里的普通文件：现在成了符号链接、
// 不是普通文件就是之后换过了，不跟着链接读或写。
func (f *undoFile) untouched() (real string, err error) {
	real, _, err = files.ConfinedPath(f.root, f.abs())
	if err != nil {
		return "", err
	}
	if fi, err := os.Lstat(f.abs()); err != nil || !fi.Mode().IsRegular() {
		return "", files.ErrNotRegular
	}
	cur, _, err := files.ReadRegular(real, max(MaxUndoReplace*4, 64<<20))
	if err != nil {
		return "", err
	}
	if sha256.Sum256(cur) != f.afterSum {
		return "", errors.New("changed on disk")
	}
	return real, nil
}

// reportUndo 说撤销了多少（提示）：写回 restored 个，changed 个之后改过了没动；记进输出栏，刷新写过盘的仓库，出错的弹出来。
func (sm SearchMod) reportUndo(refactor bool, logs *fileLogs, restored, changed int) {
	for _, l := range logs.repos {
		if l.n > 0 {
			sm.a.Repos().RefreshRepo(l.repo, WhyFileOp)
		}
		title := i18n.Tn("撤销替换：写回 %d 个文件", l.n)
		if refactor {
			title = i18n.Tn("撤销重构：写回 %d 个文件", l.n)
		}
		sm.a.Log(l.repo, title, l.text(), l.failed)
	}
	switch {
	case restored > 0 && refactor:
		sm.a.Say(i18n.Tn("撤销了重构，写回 %d 个文件", restored))
		if changed > 0 {
			sm.a.SayMore(i18n.Tn("；%d 个文件重构之后改过了，没动（见输出栏）", changed))
		}
	case restored > 0:
		sm.a.Say(i18n.Tn("撤销了替换，写回 %d 个文件", restored))
		if changed > 0 {
			sm.a.SayMore(i18n.Tn("；%d 个文件替换之后改过了，没动（见输出栏）", changed))
		}
	case changed > 0 && refactor:
		sm.a.SayNot(i18n.Tn("这 %d 个文件重构之后都改过了，没动（见输出栏）", changed))
	case changed > 0:
		sm.a.SayNot(i18n.Tn("这 %d 个文件替换之后都改过了，没动（见输出栏）", changed))
	}
	if err := logs.err(); err != nil {
		title := i18n.T("撤销替换失败")
		if refactor {
			title = i18n.T("撤销重构失败")
		}
		sm.a.Fail(title, err)
	}
}

// openDocModified 是这个文件开着、改了还没保存（撤销替换不写它的磁盘，不然保存时冲突）。
func (sm SearchMod) openDocModified(root, rel string) bool {
	d := sm.openDocAt(root, rel)
	return d != nil && d.Modified()
}

// spliceBack 同 splice，结果里没有了的文件（替换之后没有配上的、撤销后又配上了）按仓库的顺序和路径插回去，
// 和搜出来的顺序一样；排除了的几处跟着挪：moved 是按写回的改动算好的，别的照 carryDismissed；超过上限的截掉。
func (sm SearchMod) spliceBack(fresh map[fileKey][]search.Match, moved map[fileKey][]matchKey) {
	s := sm.st()
	old := s.fileMatches()
	var add []search.Match
	for k, f := range fresh {
		if _, in := old[k]; !in {
			add = append(add, f...)
		}
	}
	s.carryDismissed(old, fresh)
	for f, ks := range moved {
		s.setDismissedIn(f.root, f.path, ks)
	}
	if len(add) > 0 {
		rank := map[string]int{}
		for i, r := range sm.a.Ws.Repos {
			rank[r.Root] = i
		}
		ms := append(slices.Clip(s.Res.Matches), add...)
		// 同一个文件里的几处本来就是按顺序的：只按仓库、路径稳定排
		slices.SortStableFunc(ms, func(x, y search.Match) int {
			return cmp.Or(cmp.Compare(rank[x.Root], rank[y.Root]), strings.Compare(x.Path, y.Path))
		})
		s.Res.Matches = ms
	}
	s.splice(fresh)
	if c := s.resQ.MatchCap(); len(s.Res.Matches) > c {
		s.Res.Matches, s.Res.Truncated = s.Res.Matches[:c], true
		s.splice(nil)
	}
}
