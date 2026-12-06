package git

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 这个文件是标签和远程：分支菜单里的"标签"、仓库菜单里的"远程"，都只读。

// Tag 是一个标签。Hash 是它指着的提交：附注标签是解开一层的 *objectname，轻量标签就是它自己指着的。
type Tag struct {
	Name      string
	Hash      string
	Date      time.Time // creatordate：附注标签是打标签的时间，轻量标签是那个提交的时间
	Annotated bool
}

// MaxTags 是最多读几个标签（新的在前）。
const MaxTags = 200

var (
	prefixRefsTags = []byte("refs/tags/")
	bytesTagType   = []byte("tag")
	bytesRemoteSep = []byte(" (")
	bytesFetchEnd  = []byte("fetch)")
	bytesPushEnd   = []byte("push)")
)

// ReadTags 列出标签，新的在前，最多 MaxTags 个。用完整的 %(refname) 剥 "refs/tags/"（避免同名分支导致歧义），%00 分隔。
func ReadTags(ctx context.Context, root string) ([]Tag, error) {
	out, err := RunCtx(ctx, root, "for-each-ref", "--sort=-creatordate", "--count="+strconv.Itoa(MaxTags),
		"--format=%(refname)%00%(objectname)%00%(*objectname)%00%(creatordate:unix)%00%(objecttype)%00", "refs/tags")
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	ts := make([]Tag, 0, bytes.Count(out, refsRecSep))
	rem := out
	for len(rem) > 0 {
		var rec []byte
		if i := bytes.Index(rem, refsRecSep); i >= 0 {
			rec, rem = rem[:i], rem[i+2:]
		} else {
			rec, rem = bytes.TrimSuffix(rem, []byte{0}), nil
		}
		if len(rec) == 0 {
			continue
		}
		f0, r, ok0 := cutByte(rec, 0) // %(refname)
		f1, r, ok1 := cutByte(r, 0)   // %(objectname)
		f2, r, ok2 := cutByte(r, 0)   // %(*objectname)
		f3, f4, ok3 := cutByte(r, 0)  // %(creatordate:unix), %(objecttype)
		if !(ok0 && ok1 && ok2 && ok3) || !bytes.HasPrefix(f0, prefixRefsTags) {
			continue
		}
		hashB := f1
		if len(f2) > 0 {
			hashB = f2
		}
		ts = append(ts, Tag{
			Name:      string(f0[len(prefixRefsTags):]),
			Hash:      string(hashB),
			Date:      parseUnixOrRFC3339(f3),
			Annotated: bytes.Equal(f4, bytesTagType),
		})
	}
	return ts, nil
}

// Remote 是一个远程：名字和抓取地址；推送地址和抓取的不一样时是 Push，一样时为空。
type Remote struct {
	Name, URL, Push string
}

// ReadRemotes 列出远程（git remote -v，按名字排），读不了时为空。
func ReadRemotes(ctx context.Context, root string) []Remote {
	out, err := RunCtx(ctx, root, "remote", "-v")
	if err != nil {
		return nil
	}
	var rs []Remote
	rem := out
	for len(rem) > 0 {
		var line []byte
		line, rem, _ = nextLine(rem)
		nameB, rest, ok := cutByte(line, '\t')
		if !ok {
			continue
		}
		i := bytes.LastIndex(rest, bytesRemoteSep)
		if i < 0 {
			continue
		}
		u, kind := rest[:i], rest[i+2:]
		if len(rs) == 0 || rs[len(rs)-1].Name != string(nameB) {
			rs = append(rs, Remote{Name: string(nameB)})
		}
		r := &rs[len(rs)-1]
		switch {
		case bytes.Equal(kind, bytesFetchEnd):
			r.URL = string(u)
		case bytes.Equal(kind, bytesPushEnd):
			r.Push = string(u)
		}
	}
	for i := range rs {
		if rs[i].Push == rs[i].URL {
			rs[i].Push = ""
		}
	}
	return rs
}

// RangeCount 是 base..HEAD 的提交数（重置 / 变基到 base 时会离开当前分支或被重写的那些），
// pushed 是其中已经在某个远程分支里的（之后要强制推送）。两次独立只读 rev-list --count 并发执行。
func RangeCount(ctx context.Context, root, base string) (n, pushed int, err error) {
	var (
		wg       sync.WaitGroup
		local    int
		errN     error
		errLocal error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		// --not --remotes --not 把所有远程分支标为排除、再切回包含模式，随后 --end-of-options 防止 base 注入选项
		local, errLocal = countArgs(ctx, root, "--not", "--remotes", "--not", "--end-of-options", base+"..HEAD", "--")
	}()
	n, errN = countArgs(ctx, root, "--end-of-options", base+"..HEAD", "--")
	wg.Wait()
	if errN != nil {
		return 0, 0, errN
	}
	if errLocal != nil {
		return 0, 0, errLocal
	}
	return n, n - local, nil
}

// Count 是 rev-list --count 数出来的提交数（只读），revs 是范围和允许的选择项（--not、--remotes）。
func Count(ctx context.Context, root string, revs ...string) (int, error) {
	hasFlag := false
	for _, r := range revs {
		if r == "--not" || r == "--remotes" {
			hasFlag = true
		}
	}
	if !hasFlag {
		args := make([]string, 0, len(revs)+2)
		args = append(args, "--end-of-options")
		args = append(args, revs...)
		args = append(args, "--")
		return countArgs(ctx, root, args...)
	}
	// 带 --not / --remotes 时，其余参数不允许以 '-' 开头，避免选项注入
	for _, r := range revs {
		if r != "--not" && r != "--remotes" && HasDashPrefix(r) {
			return 0, fmt.Errorf("rev-list: invalid revision %q", r)
		}
	}
	args := make([]string, 0, len(revs)+1)
	args = append(args, revs...)
	args = append(args, "--")
	return countArgs(ctx, root, args...)
}

func countArgs(ctx context.Context, root string, extra ...string) (int, error) {
	out, err := RunCtx(ctx, root, append([]string{"rev-list", "--count"}, extra...)...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}
