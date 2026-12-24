// Package history 是本地历史：每次保存留一份文件内容，删错、改错了能拿回来。
// 一个文件一个目录 <状态目录>/history/<Key(绝对路径)>/：index.json 记条目（时间、大小、内容的 sha、为什么记），
// 每条的内容是一个文件 <t>（写进磁盘的原始字节，编码照文件的）；“改名”条只是时间线上的标记，不另存内容。
// 记和读在 history.go，跟着改名挪在 move.go，清理在 prune.go。
// 没有总索引：清理、“从本地历史恢复文件”时把目录走一遍。纯文件操作，不碰界面；什么时候记、右栏时间线、
// 恢复在 app/localhist.go 和 ui。
package history

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/lemoeade/grove/internal/safefile"
)

// ErrKeyCollision 是两个不同路径哈希到了同一个目录键（48 位碰撞），拒绝覆盖另一个文件的历史。
var ErrKeyCollision = errors.New("history: path key collision")

const (
	MaxSnapshot = 256 << 10        // 比这大的文件不记
	MaxEntries  = 50               // 每个文件最多几条，多了删最早的
	MaxTotal    = 200 << 20        // 所有文件加起来最多多大，清理时从最早的删起
	DefaultDays = 30               // 保留天数的默认（设置里存 0）
	MergeWindow = 10 * time.Second // 和上一条“保存”相隔不到这么久就替换它（自动保存不刷出几十条）
	indexName   = "index.json"
)

// 条目为什么记：保存、保存前磁盘上的那份、恢复前、改名（标记）、语言服务器的重构（改名符号、代码操作）写进去的那份、
// 搜索页的替换写进去的那份。
const (
	WhySave     = "save"
	WhyDisk     = "disk"
	WhyRestore  = "restore"
	WhyRename   = "rename"
	WhyRefactor = "refactor"
	WhyReplace  = "replace"
)

// Entry 是一条。T 是 unix 毫秒，同一个文件里严格递增，也是内容文件的名字。
type Entry struct {
	T    int64  `json:"t"`
	Size int64  `json:"size"`
	SHA  string `json:"sha"`
	Why  string `json:"why"`
	From string `json:"from,omitempty"` // 改名条：改名前的绝对路径
}

// Time 是 T 的时间。
func (e Entry) Time() time.Time { return time.UnixMilli(e.T) }

// Index 是一个文件的 index.json：Path 是现在的绝对路径，Entries 按时间升序。
type Index struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
}

// Latest 是最新一条，没有条目时 ok 为假。
func (x Index) Latest() (Entry, bool) {
	if len(x.Entries) == 0 {
		return Entry{}, false
	}
	return x.Entries[len(x.Entries)-1], true
}

// Store 是一个状态目录下的本地历史。方法可以从几个 goroutine 调（保存在界面线程，清理、挪目录在后台）。
// mu 一次只护着一个文件的目录：要走遍整个 history 目录的（Prune、All、目录的 Move）一个目录拿一次、放一次，
// 界面线程上的保存最多等一个目录，不等走完。
type Store struct {
	Dir     string           // <状态目录>/history
	Now     func() time.Time // 测试换掉它；nil 是 time.Now
	Limit   int64            // 总量上限，0 是 MaxTotal（测试改小）
	mu      sync.Mutex
	pruning sync.Mutex    // 一次只跑一个 Prune（它自己不拿着 mu 做完全部）
	grown   int64         // 上次 Due 说"该清理了"之后又记进来多少字节
	moved   chan struct{} // 最后排上的那次挪动（Mover）做完了关掉；nil 是没排过
	between func()        // 测试看的：走遍目录时每做完一个目录调一次，这时没拿着 mu
}

// New 是 dir 下的本地历史（目录第一次记的时候才建）。
func New(dir string) *Store { return &Store{Dir: dir} }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Key 是绝对路径的目录名：sha256 的前 12 个十六进制。
func Key(abs string) string {
	h := sha256.Sum256([]byte(abs))
	return hex.EncodeToString(h[:6])
}

// Sum 是内容的 sha：sha256 的前 16 个十六进制。
func Sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:8])
}

func (s *Store) dirOf(abs string) string { return filepath.Join(s.Dir, Key(abs)) }

func (s *Store) limit() int64 {
	if s.Limit > 0 {
		return s.Limit
	}
	return MaxTotal
}

// contentName 是条目 t 的内容文件在它那个目录里的名字。
func contentName(t int64) string { return strconv.FormatInt(t, 10) }

// step 是走遍目录时做完了一个目录（没拿着 mu）。
func (s *Store) step() {
	if s.between != nil {
		s.between()
	}
}

// Load 读 abs 的条目；没有记过（或目录键撞到了别的文件）是空的 Index（Path 是 abs）。
func (s *Store) Load(abs string) Index {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.load(s.dirOf(abs))
	if err != nil || (x.Path != "" && x.Path != abs) {
		return Index{Path: abs}
	}
	if x.Path == "" {
		x.Path = abs
	}
	return x
}

// load 读目录 dir 的 index.json。Path 的键不是这个目录的，是挪到一半断了留下的（Rename 先把目录改到新路径的键下、
// 再写索引，中间退出了、崩了）：这些条目归新路径，Path 当成没记（空的归来问的那个路径）。照旧当成撞了键的另一个文件，
// 新路径读不到它们、也一条都记不进去，要等它们全过期。
func (s *Store) load(dir string) (Index, error) {
	var x Index
	b, err := os.ReadFile(filepath.Join(dir, indexName))
	if err != nil {
		return x, err
	}
	err = json.Unmarshal(b, &x)
	if x.Path != "" && Key(x.Path) != filepath.Base(dir) {
		x.Path = ""
	}
	return x, err
}

// isCorruptOrMissing 判断读 index.json 失败是因为文件不存在或 JSON 已损坏（可安全清理目录），
// 而不是 EACCES / EMFILE 等瞬时 I/O 错误（绝不能误删历史目录）。
func isCorruptOrMissing(err error) bool {
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	return errors.As(err, &syn) || errors.As(err, &typ)
}

// Record 给 abs 记一条内容 data（why 是 WhySave / WhyDisk / WhyRestore），返回 abs 现在的条目和记了没有。
// 和最新一条内容一样不记；保存和上一条保存相隔不到 MergeWindow 就替换那条。大于 MaxSnapshot 的不记，条目是 nil。
func (s *Store) Record(abs string, data []byte, why string) ([]Entry, bool, error) {
	return s.record(abs, data, why, safefile.Replace)
}

// RecordNoSync 同 Record，不等每个文件落到盘上：一次记几千个文件的（搜索页的替换）用，每个都等的话要几十秒。
func (s *Store) RecordNoSync(abs string, data []byte, why string) ([]Entry, bool, error) {
	return s.record(abs, data, why, safefile.ReplaceNoSync)
}

// replaceFile 是 safefile.Replace 或 ReplaceNoSync。
type replaceFile func(path string, data []byte, mode os.FileMode) error

func (s *Store) record(abs string, data []byte, why string, write replaceFile) ([]Entry, bool, error) {
	if len(data) > MaxSnapshot {
		return nil, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.dirOf(abs)
	x, err := s.load(dir)
	switch {
	case err != nil && !isCorruptOrMissing(err): // 一时读不出来：当成空的会写一份新索引，把原来的历史都盖掉
		return nil, false, err
	case err == nil && x.Path != "" && x.Path != abs:
		return nil, false, ErrKeyCollision
	}
	x.Path = abs
	e := Entry{T: s.nextT(x), Size: int64(len(data)), SHA: Sum(data), Why: why}
	var replaced []int64
	if last, ok := x.Latest(); ok {
		if last.SHA == e.SHA {
			return x.Entries, false, nil
		}
		// 时钟回拨过（现在比上一条还早）的不合并。新内容用新的文件名，索引没写成时旧的还在
		since := s.now().UnixMilli() - last.T
		if why == WhySave && last.Why == WhySave && since >= 0 && since < MergeWindow.Milliseconds() {
			replaced = append(replaced, last.T)
			x.Entries = x.Entries[:len(x.Entries)-1]
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	content := filepath.Join(dir, contentName(e.T))
	if err := write(content, data, 0o600); err != nil {
		return nil, false, err
	}
	x.Entries = append(x.Entries, e)
	if err := commit(dir, &x, replaced, write); err != nil {
		os.Remove(content)
		return nil, false, err
	}
	s.grown += e.Size
	return x.Entries, true, nil
}

// nextT 是接在 x 后面的条目的 T：现在；同一毫秒、时钟回拨的排在最新一条后面一毫秒。
func (s *Store) nextT(x Index) int64 {
	t := s.now().UnixMilli()
	if last, ok := x.Latest(); ok {
		t = max(t, last.T+1)
	}
	return t
}

// commit 把 x 裁到上限、写成 dir 的 index.json，写成了再删 gone 和裁掉的那几条的内容文件：中途失败时旧索引指着的都还在。
// 一条不剩就把整个目录删掉。
func commit(dir string, x *Index, gone []int64, write replaceFile) error {
	gone = append(gone, trim(x)...)
	if len(x.Entries) == 0 {
		return os.RemoveAll(dir)
	}
	b, err := json.Marshal(x)
	if err != nil {
		return err
	}
	if err := write(filepath.Join(dir, indexName), b, 0o600); err != nil {
		return err
	}
	for _, t := range gone {
		os.Remove(filepath.Join(dir, contentName(t)))
	}
	return nil
}

// trim 把 x 裁到最多 MaxEntries 条（从最早的裁），找不到内容的改名条一起裁掉；返回裁掉的内容文件。
// 最新的那份内容不裁：它后面全是改名条时（存过一次、之后改了 50 次名）从最早的裁会裁到它，改名条跟着都没了内容，
// 这个文件的历史就一条不剩。轮到它时留下它，改裁剩下的里最早的那条改名条。
func trim(x *Index) (gone []int64) {
	over := max(len(x.Entries)-MaxEntries, 0)
	newest := len(x.Entries) - 1 // 最新的那份内容是第几条，没有是 -1
	for newest >= 0 && x.Entries[newest].Why == WhyRename {
		newest--
	}
	for i, e := range x.Entries[:over] {
		if e.Why != WhyRename && i != newest {
			gone = append(gone, e.T)
		}
	}
	if newest >= 0 && newest < over {
		x.Entries[over] = x.Entries[newest]
	}
	x.Entries = x.Entries[over:]
	for i := 0; i < len(x.Entries); {
		if resolve(*x, i) < 0 {
			x.Entries = slices.Delete(x.Entries, i, i+1)
		} else {
			i++
		}
	}
	return gone
}

// resolve 是第 i 条的内容在哪一条：不是改名条就是它自己；改名条是它前面最近的、sha 一样的有内容的那条，没有是 -1。
func resolve(x Index, i int) int {
	e := x.Entries[i]
	if e.Why != WhyRename {
		return i
	}
	for j := i - 1; j >= 0; j-- {
		if c := x.Entries[j]; c.Why != WhyRename && c.SHA == e.SHA {
			return j
		}
	}
	return -1
}

// BeforeWrite 在写 abs 之前调：磁盘上有这个普通文件（不跟符号链接）、不超过 MaxSnapshot，而且还没记过它现在的内容，
// 先把磁盘上的记一条 WhyDisk——第一次保存、别的程序改过的那份都留得住。返回记了没有。
func (s *Store) BeforeWrite(abs string) (bool, error) {
	fi, err := os.Lstat(abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxSnapshot {
		return false, nil
	}
	// Lstat 和打开之间路径可能被换成符号链接、管道：开了按句柄再看一次
	f, err := safefile.OpenNoFollow(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return false, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxSnapshot+1)) // 这期间变大了的 Record 不记
	if err != nil {
		return false, err
	}
	_, ok, err := s.Record(abs, data, WhyDisk)
	return ok, err
}

// ContentPath 是条目 e 的内容文件；改名条指向改名时最新的那份（resolve）。内容已经不在了（读出条目之后被清理、
// 删掉了）返回 fs.ErrNotExist，不给一个打不开的路径。
func (s *Store) ContentPath(abs string, e Entry) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.contentPath(abs, e)
}

// Content 是条目 e 的内容。读完才放开 mu：不和清理、挪动撞上。
func (s *Store) Content(abs string, e Entry) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.contentPath(abs, e)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// contentPath 是 ContentPath；调用时拿着 mu。
func (s *Store) contentPath(abs string, e Entry) (string, error) {
	dir := s.dirOf(abs)
	x, err := s.load(dir)
	if err != nil {
		return "", err
	}
	if x.Path != "" && x.Path != abs { // 目录键撞到了别的文件
		return "", fs.ErrNotExist
	}
	t := e.T
	if e.Why == WhyRename {
		i := slices.IndexFunc(x.Entries, func(o Entry) bool { return o.T == e.T })
		if i < 0 {
			return "", fs.ErrNotExist
		}
		if i = resolve(x, i); i < 0 {
			return "", fs.ErrNotExist
		}
		t = x.Entries[i].T
	}
	p := filepath.Join(dir, contentName(t))
	_, err = os.Stat(p)
	return p, err
}

// Delete 删 abs 的一条（按 T）。指着它的内容的改名条（没有别的同样内容的）一起删。
func (s *Store) Delete(abs string, t int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.dirOf(abs)
	x, err := s.load(dir)
	if err != nil {
		return err
	}
	if x.Path != "" && x.Path != abs {
		return ErrKeyCollision
	}
	i := slices.IndexFunc(x.Entries, func(e Entry) bool { return e.T == t })
	if i < 0 {
		return nil
	}
	var gone []int64
	if x.Entries[i].Why != WhyRename {
		gone = append(gone, t)
	}
	x.Entries = slices.Delete(x.Entries, i, i+1)
	x.Path = abs
	return commit(dir, &x, gone, safefile.Replace)
}

// Clear 删掉 abs 的全部本地历史（先核对路径防哈希碰撞误删别的文件）。
func (s *Store) Clear(abs string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.dirOf(abs)
	if x, err := s.load(dir); err == nil && x.Path != "" && x.Path != abs {
		return ErrKeyCollision
	}
	return os.RemoveAll(dir)
}

// ClearAll 删掉整个 history 目录。
func (s *Store) ClearAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(s.Dir)
}

// each 走一遍 history 目录，记过的每个文件调一次 fn（读不出 index、没有条目的跳过）。mu 一个目录拿一次。
func (s *Store) each(fn func(x Index)) {
	ents, _ := os.ReadDir(s.Dir)
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		s.mu.Lock()
		x, err := s.load(filepath.Join(s.Dir, d.Name()))
		s.mu.Unlock()
		if err == nil && len(x.Entries) > 0 && x.Path != "" {
			fn(x)
		}
		s.step()
	}
}

// All 是记过的所有文件（走一遍目录；读不出 index 的跳过），按最新一条的时间降序。
func (s *Store) All() []Index {
	var out []Index
	s.each(func(x Index) { out = append(out, x) })
	slices.SortFunc(out, func(a, b Index) int {
		la, _ := a.Latest()
		lb, _ := b.Latest()
		return cmp.Compare(lb.T, la.T)
	})
	return out
}

// Deleted 是记过、但磁盘上已经没有的文件（“从本地历史恢复文件…”列的），按最新一条的时间降序。
func (s *Store) Deleted() []Index {
	return slices.DeleteFunc(s.All(), func(x Index) bool {
		_, err := os.Lstat(x.Path)
		return !errors.Is(err, fs.ErrNotExist)
	})
}

// Usage 是占了多少字节、记了几个文件。只看目录项和大小，不拿 mu（走的时候正好在记的那个文件差一份，不要紧）。
func (s *Store) Usage() (bytes int64, files int) {
	filepath.WalkDir(s.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != s.Dir {
				files++
			}
			return nil
		}
		if fi, err := d.Info(); err == nil {
			bytes += fi.Size()
		}
		return nil
	})
	return bytes, files
}
