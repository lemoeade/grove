package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是 blame 装订线读的东西：`git blame --porcelain`（只读）。porcelain 里每个提交的头
// （author、author-mail、author-time、author-tz、summary、previous、boundary、filename）只在它第一次出现时给一次，
// 之后同一个提交的行只有 "<hash> <orig> <final> [<n>]" 一行，按哈希查。

// zeroHash 是 git 用全 0 的哈希说的"没有提交"：blame 里没提交的行、还没有提交的工作树的 HEAD（SHA-1 的仓库 40 个 0，
// SHA-256 的 64 个）。
func zeroHash(h string) bool { return strings.Trim(h, "0") == "" }

// BlameMaxBytes / BlameMaxLines 是肯 blame 的最大文件：再大就不算（git blame 要把整个历史走一遍）。
const (
	BlameMaxBytes = 1 << 20
	BlameMaxLines = 20000
)

// ErrBlameTooBig 是文件太大不算 blame。
var ErrBlameTooBig = errors.New("blame: too big")

// Blame 是一个文件每一行最后是哪次提交改的。
type Blame struct {
	Lines   []BlameLine             // Lines[i] 是编辑器里的第 i 行（从 0 起，见 shownLines）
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

// BlameCommit 是 blame 里出现的一次提交。未提交的 Author、Email 为空。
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
func (c *BlameCommit) Uncommitted() bool { return zeroHash(c.Hash) }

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

// ReadBlame 读 rel 的 blame（只读）：commit 为空时是工作树里磁盘上的那份（改了没提交的行的哈希全是 0），
// 否则是那次提交里的版本。git blame 不允许同时用 --end-of-options 和 "--"，所以直接拒掉 '-' 开头的 commit 防选项注入（如 --contents=）。
func ReadBlame(ctx context.Context, root, commit, rel string) (*Blame, error) {
	if HasDashPrefix(commit) {
		return nil, fmt.Errorf("blame: invalid revision %q", commit)
	}
	args := []string{"blame", "--porcelain", "--no-textconv"} // 默认按 diff.*.textconv 转换以后的内容数行，和文件里的对不上
	if commit != "" {
		args = append(args, commit)
	}
	args = append(args, "--", rel)
	out, over, err := runCapped(ctx, root, maxLsBytes, args...)
	if over {
		return nil, ErrBlameTooBig
	}
	if err != nil {
		return nil, err
	}
	b, err := ParseBlame(out)
	if b != nil {
		b.Hash = commit
	}
	return b, err
}

// ParseBlame 解析 `git blame --porcelain` 的输出。
func ParseBlame(out []byte) (*Blame, error) {
	b := &Blame{Commits: map[string]*BlameCommit{}}
	var cur *BlameCommit // 正在读的那一组的提交；nil 是等下一组的头
	var at, tz string
	var data []byte // 整个文件
	var ends []int  // git 的每一行到 data 的哪儿为止
	for line := range bytes.Lines(out) {
		if line[0] == '\t' { // 这一行的内容：一组结束，提交的头也读完了
			data = append(data, line[1:]...)
			ends = append(ends, len(data))
			if cur != nil && cur.Time.IsZero() && at != "" {
				cur.Time = unixTime(at).In(zone(tz))
			}
			cur, at, tz = nil, "", ""
			continue
		}
		line := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		if cur == nil { // "<哈希> <在那次提交里第几行> <现在第几行> [<这组几行>]"
			f := strings.Fields(line)
			if len(f) < 3 || len(f[0]) < 40 {
				return nil, errors.New("blame: bad header: " + line)
			}
			if cur = b.Commits[f[0]]; cur == nil {
				cur = &BlameCommit{Hash: f[0], Short: Short(f[0])}
				b.Commits[f[0]] = cur
			}
			orig, _ := strconv.Atoi(f[1])
			b.Lines = append(b.Lines, BlameLine{Hash: cur.Hash, Orig: orig})
			continue
		}
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "author":
			if !cur.Uncommitted() {
				cur.Author = val
			}
		case "author-mail":
			if !cur.Uncommitted() {
				cur.Email = strings.TrimSuffix(strings.TrimPrefix(val, "<"), ">")
			}
		case "author-time":
			at = val
		case "author-tz":
			tz = val
		case "summary":
			cur.Summary = val
		case "previous":
			cur.Previous, cur.PrevPath, _ = strings.Cut(val, " ")
			cur.PrevPath = unquotePath(cur.PrevPath)
		case "boundary":
			cur.Boundary = true
		case "filename":
			if cur.Path == "" {
				cur.Path = unquotePath(val)
			}
		}
	}
	b.Lines = shownLines(b.Lines, ends, data)
	return b, nil
}

// shownLines 把 git 的行（只认 \n 这一个字节）换成编辑器里的行（textenc.SplitLines）：单独的 \r 也换行，一行 git 的是好几行；
// UTF-16 解码以后再数，一个字里也可能有 0x0A 这个字节（"上" 是 U+4E0A），好几行 git 的是一行。data 是整个文件，
// ends[i] 是 git 的第 i 行在里面到哪儿为止。
func shownLines(lines []BlameLine, ends []int, data []byte) []BlameLine {
	if len(ends) != len(lines) {
		return lines
	}
	// 不是 \n 这个字节结尾的，git 在后面补一个：UTF-16 的就多出半个字
	text, enc, ok := textenc.DecodeUTF16(data[:len(data)&^1])
	bom := 0
	size := func(line string) int { return len(textenc.EncodeUTF16(line, enc)) - bom }
	if enc == "" || !ok {
		text, size = string(data), func(line string) int { return len(line) }
	} else {
		bom = len(textenc.EncodeUTF16("", enc))
	}
	at := bom
	shown := make([]BlameLine, 0, len(lines))
	i := 0
	for _, line := range textenc.SplitLines(text) {
		if line == "" { // 最后一个换行后面
			break
		}
		for i < len(ends)-1 && ends[i] <= at {
			i++
		}
		shown = append(shown, lines[i])
		at += size(line)
	}
	return shown
}

// unquotePath 是 git 写的文件名 p 的原样：里面有引号、反斜杠、制表符、换行的，不带 -z 的输出（blame）给它加引号、像 C 那样转义，
// core.quotePath=false 只管得到中文这些。
func unquotePath(p string) string {
	if strings.HasPrefix(p, `"`) {
		if s, err := strconv.Unquote(p); err == nil {
			return s
		}
	}
	return p
}

// zone 是 author-tz（"+0800"）的时区，认不出时是本地时间。
func zone(tz string) *time.Location {
	t, err := time.Parse("-0700", tz)
	if err != nil {
		return time.Local
	}
	_, off := t.Zone()
	return time.FixedZone(tz, off)
}
