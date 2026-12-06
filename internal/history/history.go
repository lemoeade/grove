// Package history 是本地历史：每次保存留一份文件内容，删错、改错了能拿回来。
// 一个文件一个目录 <状态目录>/history/<Key(绝对路径)>/：index.json 记条目（时间、大小、内容的 sha、为什么记），
// 每条的内容是一个文件 <t>（写进磁盘的原始字节，编码照文件的）；“改名”条只是时间线上的标记，不另存内容。
// 没有总索引：清理、“从本地历史恢复文件”时把目录走一遍。纯文件操作，不碰界面；什么时候记、右栏时间线、
// 恢复在 app/localhist.go 和 ui。
package history

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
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

// 条目为什么记：保存、保存前磁盘上的那份、恢复前、改名（标记）、语言服务器的重构（改名符号、代码操作）写进去的那份。
const (
	WhySave     = "save"
	WhyDisk     = "disk"
	WhyRestore  = "restore"
	WhyRename   = "rename"
	WhyRefactor = "refactor"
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

func (s *Store) load(dir string) (Index, error) {
	b, err := os.ReadFile(filepath.Join(dir, indexName))
	if err != nil {
		return Index{}, err
	}
	return unmarshalIndex(b)
}

// loadInto 复用 buf 读并反序列化 dir 下的 index.json，避免批量遍历时反复 f.Stat 与分配读缓冲。
func (s *Store) loadInto(dir string, buf []byte) (Index, []byte, error) {
	b, err := readFileReuse(filepath.Join(dir, indexName), buf)
	if err != nil {
		return Index{}, b, err
	}
	x, err := unmarshalIndex(b)
	return x, b, err
}

// readFileReuse 复用 buf 读完整个文件，避免 os.ReadFile 每次额外 f.Stat 与分配缓冲区。
func readFileReuse(path string, buf []byte) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return buf[:0], err
	}
	defer f.Close()
	return readAllReuse(f, buf[:0])
}

func readAllReuse(f *os.File, buf []byte) ([]byte, error) {
	if cap(buf) < 4096 {
		next := make([]byte, len(buf), max(4096, len(buf)*2))
		copy(next, buf)
		buf = next
	}
	for {
		if len(buf) == cap(buf) {
			next := make([]byte, len(buf), cap(buf)*2)
			copy(next, buf)
			buf = next
		}
		n, err := f.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err != nil {
			if errors.Is(err, io.EOF) {
				return buf, nil
			}
			return buf, err
		}
	}
}

// readIndexFilePath 读 indexPath（index.json）的 Path：优先只读开头 512 字节提取 "path"，
// 非标准格式或超长路径再读完整个文件回退到 readIndexPath。
func readIndexFilePath(indexPath string, buf []byte) (string, []byte, bool) {
	f, err := os.Open(indexPath)
	if err != nil {
		return "", buf[:0], false
	}
	defer f.Close()
	if cap(buf) < 512 {
		buf = make([]byte, 0, 512)
	}
	n, rerr := f.Read(buf[:512])
	buf = buf[:n]
	if n > 0 {
		if p, ok := parseIndexPathPrefix(buf); ok {
			return p, buf, true
		}
	}
	if rerr != nil {
		if errors.Is(rerr, io.EOF) && n > 0 {
			p, ok := readIndexPath(buf)
			return p, buf, ok
		}
		return "", buf[:0], false
	}
	full, err := readAllReuse(f, buf)
	if err != nil {
		return "", full[:0], false
	}
	p, ok := readIndexPath(full)
	return p, full, ok
}

// readDirNames 列出 dir 下的文件名（不排序、不分配 fs.DirEntry）。
func readDirNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	_ = f.Close()
	return names, err
}

// parsePosInt64 零分配解析规范非负十进制整数（不接受前导零或符号，与 strconv.FormatInt 一致）。
func parsePosInt64(s string) (int64, bool) {
	if len(s) == 0 || len(s) > 19 {
		return 0, false
	}
	if s == "0" {
		return 0, true
	}
	if s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := int64(c - '0')
		if n > (math.MaxInt64-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

const hexDigits = "0123456789abcdef"

// safeJSONByte 标出可直接原样写入 JSON 字符串的 ASCII 字节（与 encoding/json 一致：转义控制字符、"、\、<、>、&）。
var safeJSONByte = [128]bool{
	' ': true, '!': true, '#': true, '$': true, '%': true, '\'': true, '(': true, ')': true,
	'*': true, '+': true, ',': true, '-': true, '.': true, '/': true,
	'0': true, '1': true, '2': true, '3': true, '4': true, '5': true, '6': true, '7': true,
	'8': true, '9': true, ':': true, ';': true, '=': true, '?': true, '@': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true,
	'I': true, 'J': true, 'K': true, 'L': true, 'M': true, 'N': true, 'O': true, 'P': true,
	'Q': true, 'R': true, 'S': true, 'T': true, 'U': true, 'V': true, 'W': true, 'X': true,
	'Y': true, 'Z': true, '[': true, ']': true, '^': true, '_': true, '`': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true,
	'i': true, 'j': true, 'k': true, 'l': true, 'm': true, 'n': true, 'o': true, 'p': true,
	'q': true, 'r': true, 's': true, 't': true, 'u': true, 'v': true, 'w': true, 'x': true,
	'y': true, 'z': true, '{': true, '|': true, '}': true, '~': true, 0x7f: true,
}

func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if safeJSONByte[b] {
				i++
				continue
			}
			dst = append(dst, s[start:i]...)
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xF])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			dst = append(dst, s[start:i]...)
			dst = append(dst, "\ufffd"...)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			dst = append(dst, s[start:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[c&0xF])
			i += size
			start = i
			continue
		}
		i += size
	}
	dst = append(dst, s[start:]...)
	return append(dst, '"')
}

// marshalIndex 无反射序列化 Index，输出与 encoding/json.Marshal 逐字节一致。
func marshalIndex(x Index) []byte {
	n := 32 + len(x.Path) + len(x.Entries)*56
	for i := range x.Entries {
		e := &x.Entries[i]
		n += len(e.SHA) + len(e.Why)
		if e.From != "" {
			n += 10 + len(e.From)
		}
	}
	b := make([]byte, 0, n)
	b = append(b, `{"path":`...)
	b = appendJSONString(b, x.Path)
	if x.Entries == nil {
		b = append(b, `,"entries":null}`...)
		return b
	}
	b = append(b, `,"entries":[`...)
	for i := range x.Entries {
		if i > 0 {
			b = append(b, ',')
		}
		e := &x.Entries[i]
		b = append(b, `{"t":`...)
		b = strconv.AppendInt(b, e.T, 10)
		b = append(b, `,"size":`...)
		b = strconv.AppendInt(b, e.Size, 10)
		b = append(b, `,"sha":`...)
		b = appendJSONString(b, e.SHA)
		b = append(b, `,"why":`...)
		b = appendJSONString(b, e.Why)
		if e.From != "" {
			b = append(b, `,"from":`...)
			b = appendJSONString(b, e.From)
		}
		b = append(b, '}')
	}
	b = append(b, "]}"...)
	return b
}

func trimPrefixBytes(b []byte, p string) ([]byte, bool) {
	if len(b) < len(p) || string(b[:len(p)]) != p {
		return nil, false
	}
	return b[len(p):], true
}

// scanJSONString 扫描 JSON 字符串字面量；遇到 \uXXXX、非法控制字符或无效 UTF-8 时返回 ok=false，由调用方回退到 encoding/json。
func scanJSONString(b []byte) (raw, rest []byte, hasEsc, ok bool) {
	if len(b) < 2 || b[0] != '"' {
		return nil, nil, false, false
	}
	nonASCII := false
	for i := 1; i < len(b); {
		c := b[i]
		if c == '"' {
			if nonASCII && !utf8.Valid(b[1:i]) {
				return nil, nil, false, false
			}
			return b[1:i], b[i+1:], hasEsc, true
		}
		if c == '\\' {
			if i+1 >= len(b) {
				return nil, nil, false, false
			}
			switch b[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				hasEsc = true
				i += 2
				continue
			default:
				return nil, nil, false, false
			}
		}
		if c < 0x20 {
			return nil, nil, false, false
		}
		if c >= utf8.RuneSelf {
			nonASCII = true
		}
		i++
	}
	return nil, nil, false, false
}

func unescapeJSONString(raw []byte) string {
	var stack [256]byte
	dst := stack[:0]
	if len(raw) > len(stack) {
		dst = make([]byte, 0, len(raw))
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			dst = append(dst, raw[i])
			continue
		}
		i++
		switch raw[i] {
		case '"', '\\', '/':
			dst = append(dst, raw[i])
		case 'b':
			dst = append(dst, '\b')
		case 'f':
			dst = append(dst, '\f')
		case 'n':
			dst = append(dst, '\n')
		case 'r':
			dst = append(dst, '\r')
		case 't':
			dst = append(dst, '\t')
		}
	}
	return string(dst)
}

func parseJSONInt64(b []byte) (int64, []byte, bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	if b[0] == '0' {
		if len(b) > 1 && b[1] >= '0' && b[1] <= '9' {
			return 0, nil, false
		}
		return 0, b[1:], true
	}
	if b[0] < '1' || b[0] > '9' {
		return 0, nil, false
	}
	var v int64
	i := 0
	for i < len(b) {
		c := b[i]
		if c < '0' || c > '9' {
			break
		}
		if i == 18 {
			return 0, nil, false
		}
		v = v*10 + int64(c-'0')
		i++
	}
	return v, b[i:], true
}

func internWhy(raw []byte, hasEsc bool) string {
	if !hasEsc {
		switch string(raw) {
		case WhySave:
			return WhySave
		case WhyDisk:
			return WhyDisk
		case WhyRestore:
			return WhyRestore
		case WhyRename:
			return WhyRename
		case WhyRefactor:
			return WhyRefactor
		}
		return string(raw)
	}
	return unescapeJSONString(raw)
}

// parseIndexPathPrefix 从 index.json 开头快速提取 "path"（允许只读了文件前缀）。
func parseIndexPathPrefix(b []byte) (string, bool) {
	rem, ok := trimPrefixBytes(b, `{"path":`)
	if !ok {
		return "", false
	}
	raw, rem, hasEsc, ok := scanJSONString(rem)
	if !ok || len(raw) == 0 || len(rem) == 0 || (rem[0] != ',' && rem[0] != '}') {
		return "", false
	}
	if hasEsc {
		return unescapeJSONString(raw), true
	}
	return string(raw), true
}

// readIndexPath 从完整 index.json 字节中快速提取 path，无需反序列化 entries；
// 非标准格式或转义字符透明回退到 encoding/json。
func readIndexPath(b []byte) (string, bool) {
	if len(b) > 0 && b[len(b)-1] == '}' {
		if p, ok := parseIndexPathPrefix(b); ok {
			return p, true
		}
	}
	var hdr struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(b, &hdr) != nil || hdr.Path == "" {
		return "", false
	}
	return hdr.Path, true
}

// unmarshalIndex 快速解析标准格式的 index.json；任何非标准格式、\u 转义或损坏均透明回退到 encoding/json，
// 保持完整兼容性与错误类型（isCorruptOrMissing）。
func unmarshalIndex(b []byte) (Index, error) {
	if x, ok := unmarshalIndexFast(b); ok {
		return x, nil
	}
	var x Index
	err := json.Unmarshal(b, &x)
	return x, err
}

func unmarshalIndexFast(b []byte) (Index, bool) {
	rem, ok := trimPrefixBytes(b, `{"path":`)
	if !ok {
		return Index{}, false
	}
	pathRaw, rem, pathEsc, ok := scanJSONString(rem)
	if !ok {
		return Index{}, false
	}
	rem, ok = trimPrefixBytes(rem, `,"entries":`)
	if !ok || len(rem) == 0 {
		return Index{}, false
	}
	var path string
	if pathEsc {
		path = unescapeJSONString(pathRaw)
	} else {
		path = string(pathRaw)
	}
	if rem[0] == 'n' {
		if len(rem) == 5 && string(rem) == "null}" {
			return Index{Path: path, Entries: nil}, true
		}
		return Index{}, false
	}
	if rem[0] != '[' {
		return Index{}, false
	}
	rem = rem[1:]
	if len(rem) == 0 {
		return Index{}, false
	}
	if rem[0] == ']' {
		if len(rem) == 2 && rem[1] == '}' {
			return Index{Path: path, Entries: []Entry{}}, true
		}
		return Index{}, false
	}

	capEst := bytes.Count(rem, []byte{'}'}) - 1
	if capEst < 1 {
		capEst = 1
	} else if maxCap := len(rem) / 20; capEst > maxCap {
		capEst = max(maxCap, 1)
	}
	entries := make([]Entry, 0, capEst)

	// 将最多 MaxEntries 条短未转义 SHA 拼进同一个 strings.Builder，把几十次小字符串分配合并为 1 次
	type span struct{ off, n int32 }
	var shaSpans [MaxEntries]span
	var shaBuf strings.Builder
	shaCount := 0

	for {
		var e Entry
		rem, ok = trimPrefixBytes(rem, `{"t":`)
		if !ok {
			return Index{}, false
		}
		e.T, rem, ok = parseJSONInt64(rem)
		if !ok {
			return Index{}, false
		}
		rem, ok = trimPrefixBytes(rem, `,"size":`)
		if !ok {
			return Index{}, false
		}
		e.Size, rem, ok = parseJSONInt64(rem)
		if !ok {
			return Index{}, false
		}
		rem, ok = trimPrefixBytes(rem, `,"sha":`)
		if !ok {
			return Index{}, false
		}
		shaRaw, nextRem, shaEsc, ok := scanJSONString(rem)
		if !ok {
			return Index{}, false
		}
		rem = nextRem
		if !shaEsc && len(shaRaw) > 0 && len(shaRaw) <= 64 && len(entries) < len(shaSpans) {
			if shaCount == 0 {
				shaBuf.Grow(min(capEst, len(shaSpans)) * len(shaRaw))
			}
			off := shaBuf.Len()
			shaBuf.Write(shaRaw)
			shaSpans[len(entries)] = span{off: int32(off), n: int32(len(shaRaw))}
			shaCount++
		} else if shaEsc {
			e.SHA = unescapeJSONString(shaRaw)
		} else if len(shaRaw) > 0 {
			e.SHA = string(shaRaw)
		}

		rem, ok = trimPrefixBytes(rem, `,"why":`)
		if !ok {
			return Index{}, false
		}
		whyRaw, nextRem, whyEsc, ok := scanJSONString(rem)
		if !ok {
			return Index{}, false
		}
		rem = nextRem
		e.Why = internWhy(whyRaw, whyEsc)

		if len(rem) == 0 {
			return Index{}, false
		}
		if rem[0] == ',' {
			rem, ok = trimPrefixBytes(rem, `,"from":`)
			if !ok {
				return Index{}, false
			}
			fromRaw, nextRem, fromEsc, ok := scanJSONString(rem)
			if !ok {
				return Index{}, false
			}
			rem = nextRem
			if fromEsc {
				e.From = unescapeJSONString(fromRaw)
			} else {
				e.From = string(fromRaw)
			}
		}
		if len(rem) < 2 || rem[0] != '}' {
			return Index{}, false
		}
		entries = append(entries, e)
		sep := rem[1]
		rem = rem[2:]
		if sep == ',' {
			continue
		}
		if sep == ']' {
			break
		}
		return Index{}, false
	}
	if len(rem) != 1 || rem[0] != '}' {
		return Index{}, false
	}
	if shaCount > 0 {
		allSHA := shaBuf.String()
		limit := min(len(entries), len(shaSpans))
		for i := range limit {
			if sp := shaSpans[i]; sp.n > 0 {
				entries[i].SHA = allSHA[sp.off : sp.off+sp.n]
			}
		}
	}
	return Index{Path: path, Entries: entries}, true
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

// linkOrCopy 把内容文件 src 放一份到 dst（同一个卷上是硬链接，不行就复制），src 不动。dst 已有（没被 index 引用的残留）先删掉。
func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		if err := os.Remove(dst); err != nil {
			return err
		}
		if os.Link(src, dst) == nil {
			return nil
		}
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeAtomic(dst, b)
}

// save 写 index.json（临时文件 + Sync + 改名）；没有条目了整个目录删掉。调用方已保证 dir 存在。
func (s *Store) save(dir string, x Index) error {
	if len(x.Entries) == 0 {
		return os.RemoveAll(dir)
	}
	return writeAtomic(filepath.Join(dir, indexName), marshalIndex(x))
}

func writeAtomic(path string, data []byte) error {
	// os.CreateTemp 在 Unix 上默认就是 0600 权限，无需再调一次 f.Chmod
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	closed, ok := false, false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	closed = true
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// removeEntries 在 index.json 已经落盘后删掉不再引用的旧内容文件。
func removeEntries(dir string, ts []int64) {
	for _, t := range ts {
		_ = os.Remove(filepath.Join(dir, strconv.FormatInt(t, 10)))
	}
}

// Record 给 abs 记一条内容 data（why 是 WhySave / WhyDisk / WhyRestore）。和最新一条内容一样不记；
// 保存和上一条保存相隔不到 MergeWindow 就替换那条。大于 MaxSnapshot 不记。返回记了没有。
func (s *Store) Record(abs string, data []byte, why string) (bool, error) {
	_, ok, err := s.RecordEntries(abs, data, why)
	return ok, err
}

// RecordEntries 与 Record 相同，同时返回 abs 更新后的条目列表（供调用方直接刷新界面，避免再读一次 index.json）。
// 大于 MaxSnapshot 或出错时条目列表为 nil；与最新一条内容相同时仍返回当前条目列表与 ok=false。
func (s *Store) RecordEntries(abs string, data []byte, why string) ([]Entry, bool, error) {
	if len(data) > MaxSnapshot {
		return nil, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.record(abs, data, why)
}

func (s *Store) record(abs string, data []byte, why string) ([]Entry, bool, error) {
	dir := s.dirOf(abs)
	x, err := s.load(dir)
	dirExists := err == nil
	if dirExists && x.Path != "" && x.Path != abs {
		return nil, false, ErrKeyCollision
	}
	x.Path = abs
	sum := Sum(data)
	t := s.now().UnixMilli()
	var stale []int64
	if last, ok := x.Latest(); ok {
		if last.SHA == sum {
			return x.Entries, false, nil
		}
		// 只有时钟没回拨（t >= last.T）且相隔不到 MergeWindow 才合并上一条保存
		if why == WhySave && last.Why == WhySave && t >= last.T && t-last.T < MergeWindow.Milliseconds() {
			stale = append(stale, last.T)
			x.Entries = x.Entries[:len(x.Entries)-1]
			if t <= last.T {
				t = last.T + 1 // 新内容用新文件名，避免先覆盖旧内容导致 save 失败丢快照
			}
		}
	}
	if last, ok := x.Latest(); ok && t <= last.T {
		t = last.T + 1
	}
	if !dirExists {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, err
		}
	}
	newPath := filepath.Join(dir, strconv.FormatInt(t, 10))
	if err := writeAtomic(newPath, data); err != nil {
		return nil, false, err
	}
	x.Entries = append(x.Entries, Entry{T: t, Size: int64(len(data)), SHA: sum, Why: why})
	stale = append(stale, trim(&x)...)
	if err := s.save(dir, x); err != nil {
		_ = os.Remove(newPath)
		return nil, false, err
	}
	s.grown += int64(len(data))
	removeEntries(dir, stale)
	return x.Entries, true, nil
}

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

// trim 裁剪到最多 MaxEntries 条（从最早的裁），找不到内容的改名条一起裁掉；
// 只返回需要删除的旧内容时间戳，由调用方在 save 成功后再删文件（save-before-delete）。
func trim(x *Index) []int64 {
	var dropped []int64
	for len(x.Entries) > MaxEntries {
		if x.Entries[0].Why != WhyRename {
			dropped = append(dropped, x.Entries[0].T)
		}
		x.Entries = x.Entries[1:]
	}
	for i := 0; i < len(x.Entries); i++ {
		if resolve(*x, i) < 0 {
			x.Entries = slices.Delete(x.Entries, i, i+1)
			i--
		}
	}
	return dropped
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
// 先把磁盘上的记一条 WhyDisk——第一次保存、别的程序改过的那份都留得住。
func (s *Store) BeforeWrite(abs string) (bool, error) {
	fi, err := os.Lstat(abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxSnapshot {
		return false, nil
	}
	// Lstat 和打开之间路径可能被换成符号链接 / FIFO：不跟链接、不阻塞地开，开了按句柄再看一次
	f, err := openNoFollow(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxSnapshot {
		return false, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxSnapshot+1))
	if err != nil {
		return false, err
	}
	if len(data) > MaxSnapshot {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// record 内部只读一次 index.json、算一次 sha256，与最新一条相同就直接返回 false
	_, ok, err := s.record(abs, data, WhyDisk)
	return ok, err
}

// contentPathLocked 在已持 s.mu 时查条目 e 对应的内容文件路径，同时核对目录归属防止哈希碰撞跨文件读取。
func (s *Store) contentPathLocked(abs string, e Entry) (string, error) {
	dir := s.dirOf(abs)
	x, err := s.load(dir)
	if err != nil {
		return "", err
	}
	if x.Path != "" && x.Path != abs {
		return "", fs.ErrNotExist
	}
	t := e.T
	if e.Why == WhyRename {
		i := slices.IndexFunc(x.Entries, func(o Entry) bool { return o.T == e.T })
		if i < 0 {
			return "", fs.ErrNotExist
		}
		r := resolve(x, i)
		if r < 0 {
			return "", fs.ErrNotExist
		}
		t = x.Entries[r].T
	}
	p := filepath.Join(dir, strconv.FormatInt(t, 10))
	if _, err := os.Stat(p); err != nil {
		return "", err
	}
	return p, nil
}

// ContentPath 是条目 e 的内容文件；改名条指向改名时最新的那份（resolve）。内容已经不在了（读出条目之后被清理、
// 删掉了）返回 fs.ErrNotExist，不给一个打不开的路径。
func (s *Store) ContentPath(abs string, e Entry) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.contentPathLocked(abs, e)
}

// Content 是条目 e 的内容；整个读取在 s.mu 保护下完成，避免与并发 Prune / Delete / Rename 竞争。
func (s *Store) Content(abs string, e Entry) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.contentPathLocked(abs, e)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// Rename 跟着应用里的重命名 / 移动：old 的目录改名成 new 的，Path 改掉，追加一条改名标记。old 没记过什么都不做；
// new 已经有记录（以前有过同名文件）就把两边的条目按时间合起来。若 od == nd 则原地更新，不删自己目录。
func (s *Store) Rename(old, new string) error {
	_, err := s.rename(old, new)
	return err
}

func (s *Store) rename(old, new string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	od, nd := s.dirOf(old), s.dirOf(new)
	x, err := s.load(od)
	if err != nil || len(x.Entries) == 0 || (x.Path != "" && x.Path != old) {
		return false, nil
	}
	last, _ := x.Latest()
	removeOldDir := false
	var mergedFiles []string // 合并时放进 nd 的内容文件：合起来的 index 没写成就删掉
	if od != nd {
		if y, yerr := s.load(nd); yerr == nil && len(y.Entries) > 0 {
			if y.Path != "" && y.Path != new {
				return false, ErrKeyCollision
			}
			// 两边都有：old 的内容文件放一份到 nd，条目合起来（同一毫秒的往后挪一毫秒）。
			// 先链接 / 复制、不挪：合起来的 index 写成之前 od 一直是完整的，中途失败把放过去的删掉，两边都还取得到
			used := make(map[int64]struct{}, len(y.Entries)+len(x.Entries))
			for _, o := range y.Entries {
				used[o.T] = struct{}{}
			}
			var placed []string
			undo := func() {
				for _, p := range placed {
					os.Remove(p)
				}
			}
			for i := range x.Entries {
				e := &x.Entries[i]
				t := e.T
				for _, dup := used[t]; dup; _, dup = used[t] {
					t++
				}
				if e.Why != WhyRename {
					dst := filepath.Join(nd, strconv.FormatInt(t, 10))
					if err := linkOrCopy(filepath.Join(od, strconv.FormatInt(e.T, 10)), dst); err != nil {
						undo()
						return false, err
					}
					placed = append(placed, dst)
				}
				used[t] = struct{}{}
				e.T = t
				y.Entries = append(y.Entries, *e)
			}
			slices.SortFunc(y.Entries, func(a, b Entry) int { return cmp.Compare(a.T, b.T) })
			x = y
			removeOldDir = true // save 成功后再删旧目录
			mergedFiles = placed
		} else {
			if yerr == nil && y.Path != "" && y.Path != new {
				return false, ErrKeyCollision
			}
			if yerr != nil && !isCorruptOrMissing(yerr) { // EACCES / EMFILE 等瞬时错误：读不出来不等于没有，不删 nd 的历史
				return false, yerr
			}
			os.RemoveAll(nd)
			if err := os.Rename(od, nd); err != nil {
				return false, err
			}
		}
	}
	x.Path = new
	t := s.now().UnixMilli()
	if l, ok := x.Latest(); ok && t <= l.T {
		t = l.T + 1
	}
	x.Entries = append(x.Entries, Entry{T: t, Size: last.Size, SHA: last.SHA, Why: WhyRename, From: old})
	dropped := trim(&x)
	if err := s.save(nd, x); err != nil {
		for _, p := range mergedFiles {
			os.Remove(p)
		}
		return false, err
	}
	if removeOldDir {
		_ = os.RemoveAll(od)
	}
	if len(x.Entries) > 0 {
		removeEntries(nd, dropped)
	}
	return true, nil
}

// Move 跟着应用里的重命名 / 移动：文件就是 Rename；目录（dir）是它下面记过的每个文件各 Rename 一次。目录的要走一遍
// 整个 history 目录、按路径前缀筛过再改名（没有总索引），记得多了要好一会儿：调用的人放到后台做。
// 返回挪了几个文件的历史，出错的接着挪别的、返回第一个错。
func (s *Store) Move(old, new string, dir bool) (int, error) {
	if !dir {
		moved, err := s.rename(old, new)
		if moved {
			return 1, nil
		}
		return 0, err
	}
	prefix := old + string(filepath.Separator)
	var olds []string
	var buf []byte
	s.eachPath(func(name, path string) {
		if !strings.HasPrefix(path, prefix) {
			return
		}
		s.mu.Lock()
		x, nextBuf, err := s.loadInto(filepath.Join(s.Dir, name), buf)
		s.mu.Unlock()
		buf = nextBuf
		if err == nil && len(x.Entries) > 0 && strings.HasPrefix(x.Path, prefix) {
			olds = append(olds, x.Path)
		}
	})
	var first error
	moved := 0
	for _, p := range olds {
		ok, err := s.rename(p, new+p[len(old):])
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
	var stale []int64
	if x.Entries[i].Why != WhyRename {
		stale = append(stale, t)
	}
	x.Entries = slices.Delete(x.Entries, i, i+1)
	stale = append(stale, trim(&x)...)
	if err := s.save(dir, x); err != nil {
		return err
	}
	if len(x.Entries) > 0 {
		removeEntries(dir, stale)
	}
	return nil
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
	var buf []byte
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		s.mu.Lock()
		x, nextBuf, err := s.loadInto(filepath.Join(s.Dir, d.Name()), buf)
		s.mu.Unlock()
		buf = nextBuf
		if err == nil && len(x.Entries) > 0 && x.Path != "" {
			fn(x)
		}
		s.step()
	}
}

// eachPath 走一遍 history 目录，只提取每个目录 index.json 的 Path 调一次 fn（读不出或空路径跳过）。
// mu 一个目录拿一次，fn 在锁外执行，参数 name 是子目录名（仅在命中时由调用方拼完整目录路径）。
func (s *Store) eachPath(fn func(name, path string)) {
	ents, _ := os.ReadDir(s.Dir)
	buf := make([]byte, 0, 512)
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		name := d.Name()
		idxPath := filepath.Join(s.Dir, name, indexName)
		s.mu.Lock()
		path, nextBuf, ok := readIndexFilePath(idxPath, buf)
		s.mu.Unlock()
		buf = nextBuf
		if ok {
			fn(name, path)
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
	var out []Index
	var buf []byte
	s.eachPath(func(name, path string) {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return
		}
		s.mu.Lock()
		x, nextBuf, err := s.loadInto(filepath.Join(s.Dir, name), buf)
		s.mu.Unlock()
		buf = nextBuf
		if err != nil || len(x.Entries) == 0 || x.Path == "" {
			return
		}
		if x.Path != path {
			if _, err := os.Lstat(x.Path); !errors.Is(err, fs.ErrNotExist) {
				return
			}
		}
		out = append(out, x)
	})
	slices.SortFunc(out, func(a, b Index) int {
		la, _ := a.Latest()
		lb, _ := b.Latest()
		return cmp.Compare(lb.T, la.T)
	})
	return out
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
	cut := s.now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	// pruneItem 无指针（24 字节），大幅降低 GC 扫描与排序开销；目录路径单独存 dirNames 按索引引用
	type pruneItem struct {
		dirIdx int32
		t      int64
		size   int64
	}
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	var removed int
	var total int64
	dirNames := make([]string, 0, len(ents))
	items := make([]pruneItem, 0, len(ents)*4)
	keepSet := make(map[int64]struct{}, MaxEntries)
	var loadBuf []byte

	// expire 清一个目录里过期的条目和没人引用的文件，返回存活条目在锁外记进 items
	expire := func(dir string) ([]Entry, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		x, nextBuf, err := s.loadInto(dir, loadBuf)
		loadBuf = nextBuf
		if err != nil {
			// 只在 index 缺失或 JSON 损坏时删目录；EACCES / EMFILE 等瞬时 I/O 错误绝不删历史
			if isCorruptOrMissing(err) {
				_ = os.RemoveAll(dir)
			}
			return nil, nil
		}
		n := len(x.Entries)
		x.Entries = slices.DeleteFunc(x.Entries, func(e Entry) bool { return e.T < cut })
		trim(&x)
		changed := len(x.Entries) != n
		removed += n - len(x.Entries)
		// 只在条目真的变了（或已清空需删目录）时重写 index.json，避免每次 Prune 空重写所有文件；先存索引再删孤儿文件
		if changed || len(x.Entries) == 0 {
			if err := s.save(dir, x); err != nil {
				return nil, err
			}
			if len(x.Entries) == 0 {
				return nil, nil
			}
		}
		clear(keepSet)
		for _, e := range x.Entries {
			if e.Why != WhyRename {
				keepSet[e.T] = struct{}{}
			}
		}
		if names, err := readDirNames(dir); err == nil {
			for _, name := range names {
				if name == indexName {
					continue
				}
				if t, ok := parsePosInt64(name); ok {
					if _, keep := keepSet[t]; keep {
						continue
					}
				}
				_ = os.RemoveAll(filepath.Join(dir, name))
			}
		}
		return x.Entries, nil
	}
	for _, d := range ents {
		dir := filepath.Join(s.Dir, d.Name())
		if !d.IsDir() {
			os.Remove(dir)
			continue
		}
		entries, err := expire(dir)
		if err != nil {
			return removed, err
		}
		if len(entries) > 0 {
			dirIdx := int32(len(dirNames))
			dirNames = append(dirNames, dir)
			for _, e := range entries {
				if e.Why != WhyRename {
					items = append(items, pruneItem{dirIdx: dirIdx, t: e.T, size: e.Size})
					total += e.Size
				}
			}
		}
		s.step()
	}
	limit := s.limit()
	if total <= limit {
		return removed, nil
	}
	// 先按时间从早到晚挑出要删的条目，再按目录分组：每个目录的 index.json 只重写一次（先写索引再删内容文件）
	slices.SortFunc(items, func(a, b pruneItem) int { return cmp.Compare(a.t, b.t) })
	dropSets := make([]map[int64]struct{}, len(dirNames))
	var dropDirs []int32
	for _, it := range items {
		if total <= limit {
			break
		}
		total -= it.size
		ds := dropSets[it.dirIdx]
		if ds == nil {
			ds = make(map[int64]struct{}, 4)
			dropSets[it.dirIdx] = ds
			dropDirs = append(dropDirs, it.dirIdx)
		}
		ds[it.t] = struct{}{}
	}
	dropDir := func(dir string, dropSet map[int64]struct{}) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		x, nextBuf, err := s.loadInto(dir, loadBuf)
		loadBuf = nextBuf
		if err != nil {
			return nil
		}
		before := len(x.Entries)
		var stale []int64
		x.Entries = slices.DeleteFunc(x.Entries, func(e Entry) bool {
			if _, ok := dropSet[e.T]; ok {
				if e.Why != WhyRename {
					stale = append(stale, e.T)
				}
				return true
			}
			return false
		})
		droppedCount := before - len(x.Entries)
		if droppedCount == 0 {
			return nil
		}
		stale = append(stale, trim(&x)...)
		if err := s.save(dir, x); err != nil {
			return err
		}
		if len(x.Entries) > 0 {
			removeEntries(dir, stale)
		}
		removed += droppedCount
		return nil
	}
	for _, idx := range dropDirs {
		if err := dropDir(dirNames[idx], dropSets[idx]); err != nil {
			return removed, err
		}
		s.step()
	}
	return removed, nil
}
