package history

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/safefile"
)

// Rename 跟着应用里的重命名 / 移动：old 的目录改名成 new 的，Path 改掉，追加一条改名标记。old 没记过什么都不做；
// new 已经有记录（以前有过同名文件）就把两边的条目按时间合起来。出错时两边的历史都还取得到。返回挪了没有。
func (s *Store) Rename(old, new string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	from, to := s.dirOf(old), s.dirOf(new)
	x, err := s.load(from)
	if err != nil || len(x.Entries) == 0 || (x.Path != "" && x.Path != old) {
		return false, nil
	}
	last, _ := x.Latest()
	done, undo := func() {}, func() {} // 索引写成了、没写成时各收拾什么
	if from != to {
		y, err := s.load(to)
		switch {
		case err == nil && y.Path != "" && y.Path != new:
			return false, ErrKeyCollision
		case err != nil && !isCorruptOrMissing(err): // 一时读不出来不等于没有：不删 to 的历史
			return false, err
		case len(y.Entries) > 0:
			if x, undo, err = merge(from, to, x, y); err != nil {
				return false, err
			}
			done = func() { os.RemoveAll(from) }
		default:
			os.RemoveAll(to)
			if err := os.Rename(from, to); err != nil {
				return false, err
			}
			undo = func() { os.Rename(to, from) }
		}
	}
	x.Path = new
	x.Entries = append(x.Entries, Entry{T: s.nextT(x), Size: last.Size, SHA: last.SHA, Why: WhyRename, From: old})
	if err := commit(to, &x, nil, safefile.Replace); err != nil {
		undo()
		return false, err
	}
	done()
	return true, nil
}

// merge 把目录 from 里 x 的内容文件放一份到 to，条目和 to 的 y 合起来（T 一样的往后挪一毫秒）。from 不动：合起来的索引
// 写成之前它一直是完整的。undo 删掉放过去的；出错时已经删了。
func merge(from, to string, x, y Index) (merged Index, undo func(), err error) {
	var placed []string
	undo = func() {
		for _, p := range placed {
			os.Remove(p)
		}
	}
	used := map[int64]bool{}
	for _, e := range y.Entries {
		used[e.T] = true
	}
	for _, e := range x.Entries {
		t := e.T
		for used[e.T] {
			e.T++
		}
		used[e.T] = true
		if e.Why != WhyRename {
			dst := filepath.Join(to, contentName(e.T))
			if err := linkOrCopy(filepath.Join(from, contentName(t)), dst); err != nil {
				undo()
				return Index{}, nil, err
			}
			placed = append(placed, dst)
		}
		y.Entries = append(y.Entries, e)
	}
	slices.SortFunc(y.Entries, func(a, b Entry) int { return cmp.Compare(a.T, b.T) })
	return y, undo, nil
}

// linkOrCopy 把内容文件 src 放一份到 dst（同一个卷上是硬链接，不行就复制），src 不动。dst 已有的（没被索引引用的残留）换掉。
func linkOrCopy(src, dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if os.Link(src, dst) == nil {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return safefile.Replace(dst, b, 0o600)
}

// Move 跟着应用里的重命名 / 移动：文件就是 Rename；目录（dir）是它下面记过的每个文件各 Rename 一次。目录的要走一遍
// 整个 history 目录、每个 index.json 都读（没有总索引），记得多了要好一会儿：调用的人放到后台做。
// 返回挪了几个文件的历史，出错的接着挪别的、返回第一个错。
func (s *Store) Move(old, new string, dir bool) (int, error) {
	if !dir {
		moved, err := s.Rename(old, new)
		if moved {
			return 1, nil
		}
		return 0, err
	}
	prefix := old + string(filepath.Separator)
	var olds []string
	s.each(func(x Index) {
		if strings.HasPrefix(x.Path, prefix) {
			olds = append(olds, x.Path)
		}
	})
	var first error
	moved := 0
	for _, p := range olds {
		ok, err := s.Rename(p, new+p[len(old):])
		if err != nil && first == nil {
			first = err
		}
		if ok {
			moved++
		}
	}
	return moved, first
}

// Mover 排上一次 Move，返回做它的函数：调用的人放到后台调（一定要调，后面排的在等它）。它先等前面排上的都挪完：
// 先把目录 a 改成 b、再把 b/x 改成 b/y，后一次要在前一次把 a/x 挪成 b/x 之后才找得到它。排的顺序就是做的顺序。
func (s *Store) Mover(old, new string, dir bool) func() (int, error) {
	s.mu.Lock()
	prev, done := s.moved, make(chan struct{})
	s.moved = done
	s.mu.Unlock()
	return func() (int, error) {
		defer close(done)
		if prev != nil {
			<-prev
		}
		return s.Move(old, new, dir)
	}
}
