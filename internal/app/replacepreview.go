package app

import (
	"cmp"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
)

// 替换预览：替换之前，把一个文件按当前的搜索结果和替换词换好的样子和现在的文字放进一个只读的 diff 标签
// （docs.NewReplacePreview），不写盘、不记会话。一个窗口只有一个：看另一个文件的就地换过去，换掉这个文件里的之后接着是
// 下一个文件的。标签记着按哪一版结果生成的：重搜、排除了几处、改了替换词，画它之前重新生成（SyncPreview）。

// PreviewReplace 打开第 i 处所在文件的替换预览（结果右键“预览替换…”）；at 时滚到这一处所在的那块改动。
func (sm SearchMod) PreviewReplace(i int, at bool) {
	s := sm.st()
	if !s.CanReplace() || i < 0 || i >= len(s.Res.Matches) {
		return
	}
	m := s.Res.Matches[i]
	if sm.a.RepoFor(m.Root) == nil {
		return
	}
	d := sm.showPreview(m.Root, m.Path)
	if at && d.DiffModel != nil {
		d.Replace.Hunk, d.ToHunk = hunkAt(d.DiffModel, m.Line)+1, true
	}
	sm.a.Win().RequestFocus(FocusEditor)
}

// showPreview 把替换预览切到 root 里的 rel：已经开着的那个就地换过去，没有就开一个。
func (sm SearchMod) showPreview(root, rel string) *docs.Doc {
	em := sm.a.Ed()
	d := docs.NewReplacePreview(root, rel)
	if old := em.reuse(d.Key(), true); old != nil {
		d = old
	} else if i := slices.IndexFunc(em.AllDocs(), (*docs.Doc).IsReplacePreview); i >= 0 {
		em.swapDoc(em.AllDocs()[i], d)
	} else {
		em.addDoc(d, true)
	}
	sm.fillPreview(d)
	return d
}

// PreviewReplaceSelected 是替换行“全部替换”右边的“预览”：列表里选中的那个文件的（选中的是一处就滚到它），没选就是第一个
// 有（没排除的）结果的文件的。
func (sm SearchMod) PreviewReplaceSelected() {
	s := sm.st()
	if !s.CanReplace() {
		return
	}
	if row, ok := s.CurRow(); ok {
		sm.PreviewReplace(row.Match, !row.File)
	} else if idx := s.kept(0, len(s.Res.Matches)); len(idx) > 0 {
		sm.PreviewReplace(idx[0], false)
	}
}

// SyncPreview 在画替换预览 d 之前调：不是按现在的结果和替换词生成的就重新生成。正在搜、正在写盘的等它完。
func (sm SearchMod) SyncPreview(d *docs.Doc) {
	s := sm.st()
	if !sm.previewStale(d) || !s.CanReplace() && s.Done && s.matcher != nil {
		return
	}
	jump := d.ToHunk
	sm.fillPreview(d)
	d.ToHunk = jump // 跟着变的不滚走
}

// previewStale 是替换预览 d 不是按现在的搜索结果和替换词生成的。
func (sm SearchMod) previewStale(d *docs.Doc) bool {
	return d.Replace.Ver != sm.st().ver || d.Replace.Text != sm.st().Replace || d.Replace.KeepCase != sm.KeepCase()
}

// PreviewPlace 是替换预览 d 的文件里现在没排除的有几处（n），它是有得换的文件里的第几个（at，从 1 起，0 是不在里面），
// 一共几个。每帧都算，不分配。
func (sm SearchMod) PreviewPlace(d *docs.Doc) (n, at, files int) {
	s := sm.st()
	ms := s.Res.Matches
	for i := 0; i < len(ms); {
		_, j := s.fileRange(i)
		kept := 0
		for k := i; k < j; k++ {
			if len(s.dismissed) == 0 || s.dismissed[keyOf(ms[k])] == 0 {
				kept++
			}
		}
		if kept > 0 {
			files++
			if ms[i].Root == d.Root && ms[i].Path == d.Rel {
				n, at = kept, files
			}
		}
		i = j
	}
	return n, at, files
}

// PreviewStep 是替换预览顶栏的 ↑ ↓：换到上一个（dir < 0）、下一个有得换的文件的预览。
func (sm SearchMod) PreviewStep(d *docs.Doc, dir int) {
	s := sm.st()
	if !s.CanReplace() {
		return
	}
	i := sm.previewNext(d, dir)
	if i < 0 {
		sm.a.Ops().sayNoFile(dir)
		return
	}
	sm.PreviewReplace(i, false)
}

// previewNext 是 d 往 dir 那头下一个有得换的文件里的一处，没有是 -1。
func (sm SearchMod) previewNext(d *docs.Doc, dir int) int {
	s := sm.st()
	lo, hi := sm.previewAt(d)
	if dir > 0 {
		for i := hi; i < len(s.Res.Matches); i++ {
			if s.dismissed[keyOf(s.Res.Matches[i])] == 0 {
				return i
			}
		}
		return -1
	}
	for i := lo - 1; i >= 0; i-- {
		if s.dismissed[keyOf(s.Res.Matches[i])] == 0 {
			return i
		}
	}
	return -1
}

// previewAt 是 d 的文件在结果里的那几处；换完了、磁盘上改了，已经不在结果里的，是它本来该在的位置（仓库的顺序，然后按路径）。
func (sm SearchMod) previewAt(d *docs.Doc) (lo, hi int) {
	s := sm.st()
	rank := func(root string) int {
		return slices.IndexFunc(sm.a.Ws.Repos, func(r *Repo) bool { return r.Root == root })
	}
	own, at := rank(d.Root), -1
	for i, m := range s.Res.Matches {
		if m.Root == d.Root && m.Path == d.Rel {
			return s.fileRange(i)
		}
		if at < 0 && cmp.Or(cmp.Compare(rank(m.Root), own), strings.Compare(m.Path, d.Rel)) > 0 {
			at = i
		}
	}
	if at < 0 {
		at = len(s.Res.Matches)
	}
	return at, at
}

// ReplaceFromPreview 是替换预览顶栏的“换掉这个文件里的 N 处”：和结果右键一样换掉这个文件里没排除的全部（不问），
// 接着看下一个文件的预览；后面没有了就关掉。
func (sm SearchMod) ReplaceFromPreview(d *docs.Doc) {
	s := sm.st()
	if !s.CanReplace() || sm.previewStale(d) {
		return
	}
	idx := s.fileKept(d.Root, d.Rel)
	if len(idx) == 0 {
		return
	}
	var next search.Match
	i := sm.previewNext(d, 1)
	if i >= 0 {
		next = s.Res.Matches[i] // 换完结果就变了，先记下
	}
	sm.ReplaceMatches(idx)
	if i < 0 || sm.a.RepoFor(next.Root) == nil {
		sm.a.Ed().RemoveDoc(d)
		return
	}
	sm.showPreview(next.Root, next.Path)
	sm.a.Win().RequestFocus(FocusEditor)
}

// fillPreview 按现在的结果和替换词（重新）生成 d 的两边：旧的一边是现在的文字（和 replaceIn 认的一样：开着的用缓冲区，
// 没开的、或磁盘上被别处改过的读盘解码），新的一边是 Plan 核对过还在原位的几处换好的。读不了的在标签里写一句。
func (sm SearchMod) fillPreview(d *docs.Doc) {
	s := sm.st()
	old, err := sm.textNow(d.Root, d.Rel)
	if err != nil {
		d.Gen.Cancel()
		d.Loading, d.Info, d.DiffModel = false, err.Error(), nil
		d.Replace.Ver, d.Replace.Text, d.Replace.KeepCase = s.ver, s.Replace, sm.KeepCase()
		return
	}
	var ms []search.Match
	for _, i := range s.fileKept(d.Root, d.Rel) {
		ms = append(ms, s.Res.Matches[i])
	}
	edits, _ := sm.replacer().Plan(old, ms, s.Replace)
	d.SetReplacePreview(old, search.Apply(old, edits), docs.ReplaceInfo{Ver: s.ver, Text: s.Replace, KeepCase: sm.KeepCase()})
}

// textNow 是仓库 root 里 rel 现在的文字（替换按它换）：开着、编辑器里是最新的用缓冲区，否则读盘按认出的编码解码。
func (sm SearchMod) textNow(root, rel string) ([]byte, error) {
	if d := sm.openDocAt(root, rel); d != nil && (d.Modified() || !d.NeedsOverwrite()) {
		return []byte(d.Buf.String()), nil
	}
	// 主线程上读：和 replaceIn 一样先限域并用 OpenRegular 避开 FIFO，搜索之后长过了搜索上限的不读（替换也不会动它）
	abs := filepath.Join(root, filepath.FromSlash(rel))
	real, _, err := files.ConfinedPath(root, abs)
	if err != nil {
		return nil, errors.New(i18n.Tf("读取失败：%s", err.Error()))
	}
	fp, fi, err := files.OpenRegular(real)
	if err != nil {
		return nil, errors.New(i18n.Tf("读取失败：%s", err.Error()))
	}
	defer fp.Close()
	maxSize := sm.st().resQ.MaxSize()
	if fi.Size() > maxSize {
		return nil, errors.New(i18n.T("文件比搜索时大了，超过上限，不替换"))
	}
	raw, err := io.ReadAll(io.LimitReader(fp, maxSize+1))
	if err != nil {
		return nil, errors.New(i18n.Tf("读取失败：%s", err.Error()))
	}
	if int64(len(raw)) > maxSize {
		return nil, errors.New(i18n.T("文件比搜索时大了，超过上限，不替换"))
	}
	text, enc, _ := textenc.Decode(raw)
	if enc == textenc.Binary {
		return nil, errors.New(i18n.T("二进制文件，不显示 diff"))
	}
	return []byte(text), nil
}

// fileKept 是结果里 root/rel 这个文件没排除的那几处的下标。
func (s *SearchState) fileKept(root, rel string) []int {
	for i, m := range s.Res.Matches {
		if m.Root == root && m.Path == rel {
			return s.kept(s.fileRange(i))
		}
	}
	return nil
}

// hunkAt 是 diff 里旧的一边第 line 行（从 0 起）所在、或它后面最近的那块改动；都在它前面就是最后一块。
func hunkAt(st *docs.DiffModel, line int) int {
	hs := st.Hunks()
	for i, h := range hs {
		if h.OldEnd > line || h.OldStart >= line {
			return i
		}
	}
	return max(len(hs)-1, 0)
}
