package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/search"
)

// 这个文件是搜索结果跟着磁盘变：监听报来文件变了、保存了开着的文件（含自动保存），结果里有的那些文件
// 过 FollowDelay 重读重搜，换进结果（splice）。结果外面新配上的文件不管，摘要那一行的"重新搜索"整个再搜。

// FollowDelay 是文件变了之后等多久重搜结果里的这些文件：这段时间里又变的并成一次。
const FollowDelay = 300 * time.Millisecond

// searchTouch 是搜着的时候来的一次 SearchFilesChanged。
type searchTouch struct {
	r    *Repo
	dirs []string
	full bool
}

// SearchFilesChanged 是仓库 r 里 dirs 底下（仓库内路径，文件或目录；full 是整个仓库）的文件变了：
// 结果里有的这些文件记下来，FollowDelay 后重搜。正在搜的等搜完再看（变的时候可能已经读过了）；出错了、还没搜的、不是搜出来的（服务器给的引用）不管。
func (sm SearchMod) SearchFilesChanged(r *Repo, dirs []string, full bool) {
	sm.filesChanged(r, dirs, full)
	sm.Places().filesChanged(r, dirs, full)
}

func (sm SearchMod) filesChanged(r *Repo, dirs []string, full bool) {
	s := sm.st()
	if s.Running {
		s.touched = append(s.touched, searchTouch{r, dirs, full})
		return
	}
	if !s.Done || s.matcher == nil || s.Res.Err != nil {
		return
	}
	ms := s.Res.Matches
	for i := 0; i < len(ms); {
		_, j := s.fileRange(i)
		m := ms[i]
		if m.Root == r.Root && (full || slices.ContainsFunc(dirs, func(d string) bool { return files.Under(m.Path, d) })) {
			if s.follow == nil {
				s.follow = map[fileKey]bool{}
			}
			s.follow[fileKey{m.Root, m.Path}] = true
		}
		i = j
	}
	sm.followLater()
}

// followLater 在记了要重搜的文件、又没有在等或在读的时候起一个 FollowDelay 的定时器。
func (sm SearchMod) followLater() {
	s := sm.st()
	if len(s.follow) == 0 || s.followTimer != nil || s.following {
		return
	}
	gen, up, ws := s.gen.Count(), sm.a.W.Update, wsScope(sm.a)
	s.followTimer = time.AfterFunc(FollowDelay, func() {
		up(func() {
			if ws.Alive() {
				sm.followSearch(gen)
			}
		})
	})
}

// stopFollow 是开始新的一次搜索：等着重搜的文件丢掉（新的结果就是新读的），在读的那次回来也作废（gen 变了）。
func (s *SearchState) stopFollow() {
	if s.followTimer != nil {
		s.followTimer.Stop()
		s.followTimer = nil
	}
	s.follow, s.following, s.touched = nil, false, nil
}

// followSearch 在后台重读重搜记下的文件，读完回主线程 searchFollowed。
func (sm SearchMod) followSearch(gen int) {
	s := sm.st()
	if !s.gen.Is(gen) {
		return
	}
	s.followTimer = nil
	keys := s.follow
	s.follow = nil
	if len(keys) == 0 || !s.Done || s.matcher == nil {
		return
	}
	repos := map[string]string{} // 仓库根 → 名字，从原来的结果里拿
	for _, m := range s.Res.Matches {
		repos[m.Root] = m.Repo
	}
	m, limit, ver, up, ws := s.matcher, s.resQ.MaxSize(), s.ver, sm.a.W.Update, wsScope(sm.a)
	s.following = true
	core.Spawn(func() {
		fresh := make(map[fileKey][]search.Match, len(keys))
		var buf []byte
		for k := range keys {
			ms := m.FindFile(filepath.Join(k.root, filepath.FromSlash(k.path)), limit, &buf)
			for i := range ms {
				ms[i].Repo, ms[i].Root, ms[i].Path = repos[k.root], k.root, k.path
			}
			fresh[k] = ms
		}
		up(func() {
			if ws.Alive() {
				sm.searchFollowed(gen, ver, fresh)
			}
		})
	})
}

// searchFollowed 把重搜的结果换进来：和原来一样的文件不动（不然 ver 变了，问着的"全部替换？"会作废）；
// 读的时候结果或排除变了（替换了、排除了）就按现在的样子再读一次。排除了的几处跟着挪（carryDismissed）。
func (sm SearchMod) searchFollowed(gen, ver int, fresh map[fileKey][]search.Match) {
	s := sm.st()
	if !s.gen.Is(gen) {
		return
	}
	s.following = false
	if s.ver != ver {
		if s.follow == nil {
			s.follow = map[fileKey]bool{}
		}
		for k := range fresh {
			s.follow[k] = true
		}
		sm.followLater()
		return
	}
	old := s.fileMatches()
	changed := map[fileKey][]search.Match{}
	for k, f := range fresh {
		if o, ok := old[k]; ok && !slices.Equal(o, f) {
			changed[k] = f
		}
	}
	if len(changed) > 0 {
		s.carryDismissed(old, changed)
		s.splice(changed)
		if c := s.resQ.MatchCap(); len(s.Res.Matches) > c {
			// 截在上限的最后一个文件重读出来可能更多：照旧只留前 c 处
			s.Res.Matches, s.Res.Truncated = s.Res.Matches[:c], true
			s.splice(nil) // 重算文件数和行
		}
	}
	sm.followLater()
}

// fileMatches 是结果里每个文件的几处。
func (s *SearchState) fileMatches() map[fileKey][]search.Match {
	out := map[fileKey][]search.Match{}
	ms := s.Res.Matches
	for i := 0; i < len(ms); {
		_, j := s.fileRange(i)
		out[fileKey{ms[i].Root, ms[i].Path}] = ms[i:j]
		i = j
	}
	return out
}

// carryDismissed 在 fresh 里的文件重搜之后，让排除了的几处跟着它自己走：排除按（行，列）记，上面多一行，下面的就都
// 变了，照旧认会落到别的一处上，全部替换就换掉了排除的、留下了没排除的。原来的几处（old）和新的按预览对齐，
// 一样的对一样的，中间改了的几处前后数目相同时一个对一个；对不上的看原来的（行，列）上还有没有，也没有就丢掉。
func (s *SearchState) carryDismissed(old, fresh map[fileKey][]search.Match) {
	files := map[fileKey]map[matchKey]int{} // 每个文件里排除了的
	for k, step := range s.dismissed {
		f := fileKey{k.root, k.path}
		if _, ok := fresh[f]; !ok {
			continue
		}
		if files[f] == nil {
			files[f] = map[matchKey]int{}
		}
		files[f][k] = step
	}
	for f, left := range files {
		was, now := old[f], fresh[f]
		moved := map[matchKey]int{}
		free := map[matchKey]bool{} // 新的里没有和原来哪一处对上的
		o, n := 0, 0
		pair := func(to int) { // 从 o、n 起一处对一处，直到原来的第 to 处
			for ; o < to; o, n = o+1, n+1 {
				if k := keyOf(was[o]); left[k] > 0 {
					moved[keyOf(now[n])] = left[k]
					delete(left, k)
				}
			}
		}
		for _, h := range linediff.DiffHunks(looks(was), looks(now), false) {
			pair(h.OldStart)
			if h.OldEnd-h.OldStart == h.NewEnd-h.NewStart {
				pair(h.OldEnd)
			}
			for ; n < h.NewEnd; n++ {
				free[keyOf(now[n])] = true
			}
			o = h.OldEnd
		}
		pair(len(was))
		for k, step := range left {
			if free[k] {
				moved[k] = step
			}
		}
		s.setDismissedIn(f.root, f.path, moved)
	}
}

// looks 是几处结果的样子（预览和标在哪），对齐用。
func looks(ms []search.Match) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = strconv.Itoa(m.PreviewCol) + "+" + strconv.Itoa(m.Len) + " " + m.Preview
	}
	return out
}
