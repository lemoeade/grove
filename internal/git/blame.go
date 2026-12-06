package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
)

// 这个文件是 blame 装订线读的东西：`git blame --porcelain`（只读）。porcelain 里每个提交的头
// （author、author-mail、author-time、author-tz、summary、previous、boundary、filename）只在它第一次出现时给一次，
// 之后同一个提交的行只有 "<hash> <orig> <final> [<n>]" 一行，按哈希查。

// ZeroHash 是 blame 里"未提交"的行（工作区里改了还没提交）的哈希。
const ZeroHash = "0000000000000000000000000000000000000000"

// BlameMaxBytes / BlameMaxLines 是肯 blame 的最大文件：再大就不算（git blame 要把整个历史走一遍）。
const (
	BlameMaxBytes = 1 << 20
	BlameMaxLines = 20000
)

// ErrBlameTooBig 是文件太大不算 blame。
var ErrBlameTooBig = errors.New("blame: too big")

// Blame 是一个文件每一行最后是哪次提交改的。
type Blame struct {
	Lines   []BlameLine             // Lines[i] 是第 i 行（从 0 起）
	Commits map[string]*BlameCommit // 按完整哈希
	Hash    string                  // blame 的是哪一版：工作树为空

	segs     []BlameSeg // Segments 算过的（装订线每帧都要）
	segsFor  int        // 算 segs 时有几行（Lines 后来变了就重算）
	spanDone bool       // Span 是否已算过（装订线每帧都要）
	spanFor  int        // 算 Span 时的 Commits 个数（Commits 后来变了就重算）
	spanOld  time.Time
	spanNew  time.Time
}

// BlameLine 是一行：哪次提交、在那次提交里是第几行（从 1 起，git 的写法）。
type BlameLine struct {
	Hash string
	Orig int
}

// BlameCommit 是 blame 里出现的一次提交。未提交的（ZeroHash）Author、Email 为空。
type BlameCommit struct {
	Hash, Short   string
	Author, Email string
	Time          time.Time
	Summary       string
	Path          string // 这个文件在那次提交里叫什么（改过名时和现在的不一样）
	Previous      string // 这个文件的上一版在哪次提交里，没有（第一次加进来）为空
	PrevPath      string // 上一版里它叫什么（改过名时和现在的不一样）
	Boundary      bool   // 历史的边界（根提交，或 blame 的范围外）
}

// Uncommitted 是还没提交的改动。
func (c *BlameCommit) Uncommitted() bool { return c.Hash == ZeroHash }

// BlameSeg 是连着几行是同一次提交改的：[Start, End)。
type BlameSeg struct {
	Start, End int
	Commit     *BlameCommit
}

// Segments 把连续同一个提交的行归成一段；算一次存着（装订线每帧都要），调用方别改返回的切片。
func (b *Blame) Segments() []BlameSeg {
	if b.segs != nil && b.segsFor == len(b.Lines) {
		return b.segs
	}
	var segs []BlameSeg
	for i, l := range b.Lines {
		if n := len(segs); n > 0 && segs[n-1].Commit.Hash == l.Hash {
			segs[n-1].End = i + 1
			continue
		}
		segs = append(segs, BlameSeg{Start: i, End: i + 1, Commit: b.Commits[l.Hash]})
	}
	b.segs, b.segsFor = segs, len(b.Lines)
	return segs
}

// Span 是这个文件里提交的时间范围（不算未提交的），好按新旧给每一段染色；没有提交时为零值。
// 算一次存着（装订线每帧都要），Commits 数量变了再重算。
func (b *Blame) Span() (oldest, newest time.Time) {
	if b.spanDone && b.spanFor == len(b.Commits) {
		return b.spanOld, b.spanNew
	}
	for _, c := range b.Commits {
		if c.Uncommitted() {
			continue
		}
		if oldest.IsZero() || c.Time.Before(oldest) {
			oldest = c.Time
		}
		if c.Time.After(newest) {
			newest = c.Time
		}
	}
	b.spanOld, b.spanNew = oldest, newest
	b.spanFor, b.spanDone = len(b.Commits), true
	return oldest, newest
}

// ReadBlame 读 rel 的 blame（只读）：commit 为空时是工作树里磁盘上的那份（改了没提交的行是 ZeroHash），
// 否则是那次提交里的版本。git blame 不允许同时用 --end-of-options 和 "--"，所以直接拒掉 '-' 开头的 commit 防选项注入（如 --contents=）。
func ReadBlame(ctx context.Context, root, commit, rel string) (*Blame, error) {
	if HasDashPrefix(commit) {
		return nil, fmt.Errorf("blame: invalid revision %q", commit)
	}
	args := []string{"blame", "--porcelain"}
	if commit != "" {
		args = append(args, commit)
	}
	args = append(args, "--", rel)
	subctx, cancel := context.WithCancel(ctx)
	defer cancel()
	buf := &capBuffer{max: maxLsBytes, cancel: cancel}
	err := runTo(subctx, root, buf, args...)
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	if buf.over {
		return nil, ErrBlameTooBig
	}
	if err != nil {
		return nil, err
	}
	b, err := ParseBlame(buf.buf.Bytes())
	if b != nil {
		b.Hash = commit
	}
	return b, err
}

// ParseBlame 解析 `git blame --porcelain` 的输出。
// 直接在 []byte 上按行扫描，跳过 \t 源码行零分配，复用 BlameCommit.Hash、时区与作者/路径字符串，并按块分配提交对象。
func ParseBlame(out []byte) (*Blame, error) {
	commitCap := 16
	lineCap := 0
	if len(out) > 0 {
		lineCap = max(len(out)/120, 64)
		commitCap = max(len(out)/2000, 16)
	}
	b := &Blame{
		Lines:   make([]BlameLine, 0, lineCap),
		Commits: make(map[string]*BlameCommit, commitCap),
	}
	zones := make(map[string]*time.Location, 4)
	intern := make(map[string]string, 32)
	var strs strArena
	var commitSlab []BlameCommit
	var cur *BlameCommit  // 正在读的那一组的提交
	var last *BlameCommit // 上一行命中的提交：连续同提交行跳过 map 查找
	var tzBytes []byte
	var at int64
	rem := out
	for len(rem) > 0 {
		// 快路径：刚读完重复提交头后，下一行绝大多数就是 \t<源码行>，直接跳过到下一个 '\n'
		if cur != nil && rem[0] == '\t' {
			if cur.Time.IsZero() && at != 0 {
				cur.Time = time.Unix(at, 0).In(cachedZone(zones, tzBytes))
			}
			cur, at, tzBytes = nil, 0, nil
			if nl := bytes.IndexByte(rem, '\n'); nl >= 0 {
				rem = rem[nl+1:]
			} else {
				rem = nil
			}
			continue
		}
		var line []byte
		line, rem, _ = nextLine(rem)
		switch {
		case len(line) > 0 && line[0] == '\t': // 这一行的内容：一组结束，零分配跳过
			if cur != nil && cur.Time.IsZero() && at != 0 {
				cur.Time = time.Unix(at, 0).In(cachedZone(zones, tzBytes))
			}
			cur, at, tzBytes = nil, 0, nil
		case cur == nil:
			// 快路径：40 字节 SHA-1 + 单空格 + 十进制 orig + 单空格 + final
			var c *BlameCommit
			var orig int
			if len(line) >= 44 && line[40] == ' ' {
				i := 41
				v := 0
				for i < len(line) && line[i] >= '0' && line[i] <= '9' {
					v = v*10 + int(line[i]-'0')
					i++
				}
				if i > 41 && i+1 < len(line) && line[i] == ' ' && line[i+1] != ' ' && line[i+1] != '\t' {
					hBytes := line[:40]
					if last != nil && string(hBytes) == last.Hash {
						c, orig = last, v
					} else if existing := b.Commits[string(hBytes)]; existing != nil {
						c, last, orig = existing, existing, v
					} else if bytes.IndexByte(hBytes, ' ') < 0 && bytes.IndexByte(hBytes, '\t') < 0 {
						h := strs.copy(hBytes)
						if len(commitSlab) == cap(commitSlab) {
							commitSlab = make([]BlameCommit, 0, 64)
						}
						commitSlab = append(commitSlab, BlameCommit{Hash: h, Short: h[:7]})
						c = &commitSlab[len(commitSlab)-1]
						b.Commits[h] = c
						last, orig = c, v
					}
				}
			}
			if c == nil {
				hashBytes, o, ok := parseBlameHeaderSlow(line)
				if !ok {
					return nil, errors.New("blame: bad header: " + string(line))
				}
				orig = o
				c = b.Commits[string(hashBytes)]
				if c == nil {
					h := strs.copy(hashBytes)
					if len(commitSlab) == cap(commitSlab) {
						commitSlab = make([]BlameCommit, 0, 64)
					}
					commitSlab = append(commitSlab, BlameCommit{Hash: h, Short: h[:min(7, len(h))]})
					c = &commitSlab[len(commitSlab)-1]
					b.Commits[h] = c
				}
				last = c
			}
			cur = c
			b.Lines = append(b.Lines, BlameLine{Hash: c.Hash, Orig: orig})
		default:
			key, val, _ := cutByte(line, ' ')
			switch string(key) {
			case "author":
				if !cur.Uncommitted() {
					cur.Author = strs.intern(intern, val)
				}
			case "author-mail":
				if !cur.Uncommitted() {
					if len(val) > 0 && val[0] == '<' {
						val = val[1:]
					}
					if len(val) > 0 && val[len(val)-1] == '>' {
						val = val[:len(val)-1]
					}
					cur.Email = strs.intern(intern, val)
				}
			case "author-time":
				at, _ = parseInt64Bytes(val)
			case "author-tz":
				tzBytes = val
			case "summary":
				cur.Summary = strs.copy(val)
			case "previous":
				prev, prevPath, _ := cutByte(val, ' ')
				if pc := b.Commits[string(prev)]; pc != nil {
					cur.Previous = pc.Hash
				} else {
					cur.Previous = strs.copy(prev)
				}
				cur.PrevPath = strs.intern(intern, prevPath)
			case "boundary":
				cur.Boundary = true
			case "filename":
				if cur.Path == "" {
					cur.Path = strs.intern(intern, val)
				}
			}
		}
	}
	return b, nil
}

// parseBlameHeaderSlow 在 []byte 上解析非常规（如 SHA-256 或含多余空白的）"<hash> <orig> <final> [<n>]"。
func parseBlameHeaderSlow(line []byte) (hash []byte, orig int, ok bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	hStart := i
	for i < len(line) && line[i] != ' ' && line[i] != '\t' {
		i++
	}
	hash = line[hStart:i]
	if len(hash) < 40 {
		return nil, 0, false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	oStart := i
	for i < len(line) && line[i] != ' ' && line[i] != '\t' {
		i++
	}
	origBytes := line[oStart:i]
	if len(origBytes) == 0 {
		return nil, 0, false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return nil, 0, false
	}
	orig, _ = parseIntBytes(origBytes)
	return hash, orig, true
}

// cachedZone 解析 author-tz（"+0800"）并缓存在局部 map 里，认不出时返回本地时间。
func cachedZone(zones map[string]*time.Location, tz []byte) *time.Location {
	if len(tz) != 5 || (tz[0] != '+' && tz[0] != '-') {
		return time.Local
	}
	if loc, ok := zones[string(tz)]; ok {
		return loc
	}
	h, ok1 := parseIntBytes(tz[1:3])
	m, ok2 := parseIntBytes(tz[3:5])
	if !ok1 || !ok2 {
		return time.Local
	}
	off := h*3600 + m*60
	if tz[0] == '-' {
		off = -off
	}
	s := string(tz)
	loc := time.FixedZone(s, off)
	zones[s] = loc
	return loc
}
