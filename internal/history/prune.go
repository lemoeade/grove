package history

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lemoeade/grove/internal/safefile"
)

// Due 是该再清理一次了：上次说"该"之后新记进来的内容超过了总量上限的八分之一。启动后清理过一次、之后一直开着的
// 进程靠它守住总量（调用的人接着在后台 Prune）。返回真的同时从头数。
func (s *Store) Due() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grown <= s.limit()/8 {
		return false
	}
	s.grown = 0
	return true
}

// Prune 是在后台跑的清理：删超过 days 天的条目（days ≤ 0 是 DefaultDays）、目录里没被条目引用的文件，
// 总量还超过 Limit（MaxTotal）就从最早的条目删起。没有条目的目录整个删掉。返回删了几条。
// mu 一个目录拿一次（读它的 index、删、写回），不是从头拿到尾：这期间界面线程上的保存只等一个目录。
// 两步之间别的调用记进来、挪走的不在这一趟的账里，留给下一趟。
func (s *Store) Prune(days int) (int, error) {
	if days <= 0 {
		days = DefaultDays
	}
	s.pruning.Lock()
	defer s.pruning.Unlock()
	ents, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	oldest := s.now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	removed, total := 0, int64(0)
	var left []snapshot
	for _, d := range ents {
		dir := filepath.Join(s.Dir, d.Name())
		if !d.IsDir() {
			os.Remove(dir)
			continue
		}
		n, kept, err := s.expire(dir, oldest)
		removed += n
		if err != nil {
			return removed, err
		}
		for _, k := range kept {
			total += k.size
		}
		left = append(left, kept...)
		s.step()
	}

	// 总量还超：从最早的挑起，够了为止；按目录分好，一个目录的索引只重写一次
	slices.SortFunc(left, func(a, b snapshot) int { return cmp.Compare(a.t, b.t) })
	drop := map[string][]int64{}
	var dirs []string // drop 的键，有最早的条目的在前
	for _, k := range left {
		if total <= s.limit() {
			break
		}
		total -= k.size
		if drop[k.dir] == nil {
			dirs = append(dirs, k.dir)
		}
		drop[k.dir] = append(drop[k.dir], k.t)
	}
	for _, dir := range dirs {
		n, err := s.dropFrom(dir, drop[dir])
		removed += n
		if err != nil {
			return removed, err
		}
		s.step()
	}
	return removed, nil
}

// snapshot 是一条的内容：在哪个目录、T、大小。
type snapshot struct {
	dir     string
	t, size int64
}

// expire 清目录 dir 里早于 oldest 的条目和没人引用的文件，返回删了几条、剩下哪些内容。
func (s *Store) expire(dir string, oldest int64) (removed int, kept []snapshot, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.load(dir)
	if err != nil {
		if isCorruptOrMissing(err) { // 别的错（没权限、打开的文件太多）下次再说，不能删历史
			os.RemoveAll(dir)
		}
		return 0, nil, nil
	}
	n := len(x.Entries)
	x.Entries = slices.DeleteFunc(x.Entries, func(e Entry) bool { return e.T < oldest })
	trim(&x)
	if removed = n - len(x.Entries); removed > 0 || n == 0 { // 没变的不重写索引
		if err := commit(dir, &x, nil, safefile.Replace); err != nil || len(x.Entries) == 0 {
			return removed, nil, err
		}
	}
	used := map[string]bool{indexName: true}
	for _, e := range x.Entries {
		if e.Why != WhyRename {
			used[contentName(e.T)] = true
			kept = append(kept, snapshot{dir, e.T, e.Size})
		}
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if !used[f.Name()] {
			os.RemoveAll(filepath.Join(dir, f.Name()))
		}
	}
	return removed, kept, nil
}

// dropFrom 删目录 dir 里 T 在 ts 里的条目，返回删了几条。
func (s *Store) dropFrom(dir string, ts []int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.load(dir)
	if err != nil {
		return 0, nil // 这期间整个目录被清掉或挪走了
	}
	n := len(x.Entries)
	x.Entries = slices.DeleteFunc(x.Entries, func(e Entry) bool { return slices.Contains(ts, e.T) })
	removed := n - len(x.Entries)
	if removed == 0 {
		return 0, nil
	}
	if err := commit(dir, &x, ts, safefile.Replace); err != nil {
		return 0, err
	}
	return removed, nil
}
