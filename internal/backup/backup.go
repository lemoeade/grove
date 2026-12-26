// Package backup 存没保存的改动：文件标签里改了还没存的文字，在状态目录的 backup 下留一份，退出不用问、崩溃了也拿得回来。
// 一份一个文件 <状态目录>/backup/<Key(工作区, 绝对路径)>：第一行是 JSON 的头（Head），后面是文字（UTF-8，换行照每行原来的）。
// 用户的文件从来不碰。什么时候写、什么时候放回标签在 app/hotexit.go。
package backup

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/safefile"
)

const (
	version = 1
	maxFile = 64 << 20 // 能编辑的文件最多 8 MB，改完也到不了这么大：再大的不是我们写的
	maxHead = 64 << 10
)

// Head 是一份备份的头：哪个工作区里的哪个文件，改动是对着磁盘上哪一版做的。
type Head struct {
	V      int    `json:"v"`
	Ws     string `json:"ws"`               // 工作区的绝对路径，空工作区是 ""
	Path   string `json:"path"`             // 文件的绝对路径
	Mtime  int64  `json:"mtime,omitempty"`  // 标签上次读 / 写这个文件时它的修改时间（unix 纳秒）；0 是那时磁盘上没有
	Size   int64  `json:"size,omitempty"`   // 和大小
	Enc    string `json:"enc,omitempty"`    // 编码
	Forced string `json:"forced,omitempty"` // 手动选的编码（docs.Doc.ForcedEnc）
	At     int64  `json:"at"`               // 什么时候备份的（unix 毫秒）
	Sum    string `json:"sum"`              // 文字的 sha256：写坏了、被改过的不放回标签
}

// Copy 是一份备份：头和文字。
type Copy struct {
	Head
	Text string
}

// ModTime 是 Mtime 的时间；那时磁盘上没有这个文件是零值。
func (h Head) ModTime() time.Time {
	if h.Mtime == 0 {
		return time.Time{}
	}
	return time.Unix(0, h.Mtime)
}

// Store 是一个状态目录下的备份。方法哪个 goroutine 都能调。
type Store struct {
	Dir string // <状态目录>/backup

	mu   sync.Mutex
	next uint64
	last map[string]uint64 // 每个文件做到了第几号
}

// New 是 dir 下的备份（目录第一次写的时候才建）。
func New(dir string) *Store { return &Store{Dir: dir, last: map[string]uint64{}} }

// Key 是备份的文件名：同一个文件在两个工作区里各改各的，各有一份。
func Key(ws, path string) string {
	h := sha256.Sum256([]byte(ws + "\x00" + path))
	return hex.EncodeToString(h[:16])
}

// Next 排一个号：在主线程上决定写还是删的时候取，后台做得有先有后，号旧的到了什么都不做（不会把刚删掉的又写回来）。
func (s *Store) Next() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return s.next
}

// stale 是这个文件已经做过比 n 新的；不是就记下 n。拿着 mu 调。
func (s *Store) stale(key string, n uint64) bool {
	if n < s.last[key] {
		return true
	}
	s.last[key] = n
	return false
}

// Put 写一份备份（n 是 Next 给的号）。只有自己能读：没保存的可能是密钥。
func (s *Store) Put(c Copy, n uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := Key(c.Ws, c.Path)
	if s.stale(key, n) {
		return nil
	}
	c.V, c.Sum = version, sum(c.Text)
	head, err := json.Marshal(c.Head)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return safefile.Replace(filepath.Join(s.Dir, key), slices.Concat(head, []byte("\n"), []byte(c.Text)), 0o600)
}

// Drop 删掉一份备份（没有也不算错）。
func (s *Store) Drop(ws, path string, n uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := Key(ws, path)
	if s.stale(key, n) {
		return nil
	}
	if err := os.Remove(filepath.Join(s.Dir, key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Get 读一份备份；没有、写坏了的 ok 为假（坏的留在那里，不删）。
func (s *Store) Get(ws, path string) (c Copy, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, _, err := files.ReadRegular(filepath.Join(s.Dir, Key(ws, path)), maxFile)
	if err != nil {
		return c, false
	}
	line, text, found := bytes.Cut(data, []byte("\n"))
	if !found || json.Unmarshal(line, &c.Head) != nil || !c.is(ws, path) {
		return Copy{}, false
	}
	if c.Text = string(text); sum(c.Text) != c.Sum {
		return Copy{}, false
	}
	return c, true
}

func (h Head) is(ws, path string) bool { return h.V == version && h.Ws == ws && h.Path == path }

// Has 是这个文件有没有备份（只看头）。
func (s *Store) Has(ws, path string) bool {
	h, ok := readHead(filepath.Join(s.Dir, Key(ws, path)))
	return ok && h.is(ws, path)
}

// List 是工作区 ws 的全部备份，早备份的在前。
func (s *Store) List(ws string) (out []Head) {
	es, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	for _, e := range es {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") { // 点开头的是写到一半的临时文件
			continue
		}
		if h, ok := readHead(filepath.Join(s.Dir, e.Name())); ok && h.Ws == ws && Key(h.Ws, h.Path) == e.Name() {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b Head) int {
		if a.At != b.At {
			return int(a.At - b.At)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

// readHead 只读一份备份的头。
func readHead(name string) (h Head, ok bool) {
	f, err := safefile.OpenNoFollow(name)
	if err != nil {
		return h, false
	}
	defer f.Close()
	line, err := bufio.NewReaderSize(f, maxHead).ReadSlice('\n')
	if err != nil || json.Unmarshal(line, &h) != nil || h.V != version {
		return Head{}, false
	}
	return h, true
}

func sum(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}
