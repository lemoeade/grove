package git

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 这个文件是分支、标签和远程：分支菜单、仓库菜单里的"远程"用，都只读。

// Branch 是一个本地或远程分支。
type Branch struct {
	Name     string // 本地名，或 origin/x
	Remote   bool
	Current  bool
	Upstream string
	Push     string // 当前分支推到哪（origin/main），和上游可以不是一个；别的分支为空，git 会拒绝推的也为空
	Hash     string
	Date     time.Time
	Tagged   bool   // 有同名的标签（ReadRefresh 填的）：短名字 git 先认成那个标签
	Worktree string // 检出在哪个工作树（绝对路径）；没在任何地方检出为空，在 root 自己这里检出就是 root 的路径
}

// CheckedOutElsewhere 是这个本地分支检出在 root 以外的工作树里（git switch 过去会被拒绝）。
func (b Branch) CheckedOutElsewhere(root string) bool {
	return !b.Remote && b.Worktree != "" && !SamePath(b.Worktree, root)
}

// RefsResult 是 ReadRefs 一次 for-each-ref 读出的分支列表与头部/远程/贮藏摘要。
type RefsResult struct {
	Branches       []Branch
	Head           string // 当前分支（%(HEAD) == "*"）的完整提交哈希；分离 HEAD 或空仓库为空
	HeadRoot       bool   // 当前分支指向根提交（无父提交）
	HasRemote      bool   // 存在任意 refs/remotes/* 引用（含 origin/HEAD 这类符号引用）
	HasStash       bool   // 存在 refs/stash（兼容松散引用、packed-refs 与 reftable）
	UpstreamRemote bool   // 当前分支的原始 %(upstream) 以 "refs/remotes/" 开头
	CurrentBranch  string // 当前分支短名（%(HEAD) == "*"）；分离 HEAD 为空
}

// refFormat 里名字用完整的 %(refname) 自己去掉前缀：有同名标签时 %(refname:short) 会变成
// "heads/…"；用 %00 隔开：工作树的路径里可以有换行。最后三个字段推送用，只问当前分支的：别的分支用不着，一个个算要时间。
const refFormat = "--format=%(refname)%00%(objectname:short)%00%(upstream)%00%(committerdate:unix)%00%(HEAD)%00%(symref)%00%(worktreepath)%00%(objectname)%00%(parent)%00" +
	"%(if)%(HEAD)%(then)%(push)%(end)%00%(if)%(HEAD)%(then)%(push:remotename)%(end)%00%(if)%(HEAD)%(then)%(upstream:remotename)%(end)%00"

// ReadRefs 一条 for-each-ref 列出本地和远程分支（最近提交的在前），顺带认出当前分支的提交、有没有远程分支和贮藏。
func ReadRefs(ctx context.Context, root string) (RefsResult, error) {
	out, err := RunCtx(ctx, root, "for-each-ref", "--sort=-committerdate", refFormat, "refs/heads", "refs/remotes", "refs/stash")
	if err != nil {
		return RefsResult{}, err
	}
	return parseRefs(out), nil
}

func parseRefs(out []byte) RefsResult {
	var res RefsResult
	for _, f := range refRecords(out, 12) {
		if f[0] == "refs/stash" {
			res.HasStash = true
			continue
		}
		name, local := strings.CutPrefix(f[0], "refs/heads/")
		if !local {
			name = strings.TrimPrefix(f[0], "refs/remotes/")
			res.HasRemote = true
		}
		if f[5] != "" { // origin/HEAD 这种符号引用
			continue
		}
		b := Branch{Name: name, Hash: f[1], Remote: !local, Current: f[4] == "*", Date: unixTime(f[3]),
			Upstream: strings.TrimPrefix(strings.TrimPrefix(f[2], "refs/remotes/"), "refs/heads/")}
		if f[6] != "" {
			b.Worktree = filepath.Clean(f[6])
		}
		if b.Current {
			res.CurrentBranch, res.Head, res.HeadRoot = name, f[7], f[8] == ""
			res.UpstreamRemote = strings.HasPrefix(f[2], "refs/remotes/")
			b.Push = pushTarget(name, f[9], f[10], f[11])
		}
		res.Branches = append(res.Branches, b)
	}
	return res
}

// pushTarget 是 git push 会把分支 branch 推到哪个远程分支：push 是 git 照 push.default、remote.*.push 算的（%(push)），
// pushRemote、upRemote 是推到、拉自哪个远程。两个远程不一样（remote.pushDefault 指着自己的 fork）时 git 推到同名的分支，
// 但 %(push) 不说。认不出的、git 会拒绝的为空。
func pushTarget(branch, push, pushRemote, upRemote string) string {
	if push == "" && pushRemote != upRemote {
		return pushRemote + "/" + branch
	}
	if name, ok := strings.CutPrefix(push, "refs/remotes/"); ok && strings.HasPrefix(name, pushRemote+"/") {
		return name
	}
	return ""
}

// refRecords 拆 for-each-ref 的输出：每条 n 个字段，每个后面一个 NUL，条与条之间是换行。
func refRecords(out []byte, n int) [][]string {
	var recs [][]string
	for rec := range strings.SplitSeq(string(out), "\x00\n") {
		if f := strings.Split(rec, "\x00"); len(f) == n {
			recs = append(recs, f)
		}
	}
	return recs
}

// Tag 是一个标签。Hash 是它指着的提交：附注标签是解开一层的 *objectname，轻量标签就是它自己指着的。
type Tag struct {
	Name      string
	Hash      string
	Date      time.Time // creatordate：附注标签是打标签的时间，轻量标签是那个提交的时间
	Annotated bool
}

// MaxTags 是 ReadRefresh 最多留几个标签（新的在前）。
const MaxTags = 200

// ReadTags 列出标签，新的在前。名字用完整的 %(refname)，同 refFormat。
func ReadTags(ctx context.Context, root string) ([]Tag, error) {
	out, err := RunCtx(ctx, root, "for-each-ref", "--sort=-creatordate",
		"--format=%(refname)%00%(objectname)%00%(*objectname)%00%(creatordate:unix)%00%(objecttype)%00", "refs/tags")
	if err != nil {
		return nil, err
	}
	var ts []Tag
	for _, f := range refRecords(out, 5) {
		ts = append(ts, Tag{Name: strings.TrimPrefix(f[0], "refs/tags/"), Hash: cmp.Or(f[2], f[1]), Date: unixTime(f[3]), Annotated: f[4] == "tag"})
	}
	return ts, nil
}

// markTagged 在 branches 里标出有同名标签的。
func markTagged(branches []Branch, tags []Tag) {
	names := make(map[string]bool, len(tags))
	for _, t := range tags {
		names[t.Name] = true
	}
	for i := range branches {
		branches[i].Tagged = names[branches[i].Name]
	}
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
	for line := range strings.Lines(string(out)) { // "名字\t地址 (fetch)"，部分克隆的后面还有 " [blob:none]"
		name, rest, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		if i := strings.LastIndex(rest, " ["); i >= 0 && strings.HasSuffix(rest, "]") {
			rest = rest[:i]
		}
		i := strings.LastIndex(rest, " (")
		if i < 0 {
			continue
		}
		u, kind := rest[:i], rest[i+2:]
		if len(rs) == 0 || rs[len(rs)-1].Name != name {
			rs = append(rs, Remote{Name: name})
		}
		switch r := &rs[len(rs)-1]; kind {
		case "fetch)":
			r.URL = u
		case "push)":
			r.Push = u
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
// pushed 是其中已经在某个远程分支里的（之后要强制推送）。只读的两次 rev-list --count，一起跑。
func RangeCount(ctx context.Context, root, base string) (n, pushed int, err error) {
	var local int
	var errLocal error
	var wg sync.WaitGroup
	wg.Go(func() { local, errLocal = CountUnpushed(ctx, root, base+"..HEAD") })
	n, err = Count(ctx, root, base+"..HEAD")
	wg.Wait()
	if err = cmp.Or(err, errLocal); err != nil {
		return 0, 0, err
	}
	return n, n - local, nil
}

// ResetOverwrites 是硬重置到 commit 会盖掉的没跟踪的文件（被忽略的也算）：那个提交里有、暂存区里没有、磁盘上有，
// 内容又不一样。git reset --hard 不说一声就盖。只读。
func ResetOverwrites(ctx context.Context, root, commit string) ([]string, error) {
	out, err := RunCtx(ctx, root, "diff", "--cached", "--name-only", "-z", "--no-renames", "--diff-filter=D", "--end-of-options", commit, "--")
	if err != nil {
		return nil, err
	}
	return overwrites(ctx, root, commit, splitZ(out))
}

// AddOverwrites 是把 revs（"a..b"，或 "a...b"：从两边分开的地方到 b）的改动并进来会盖掉的没跟踪的文件：里面新加的、这里
// 没跟踪而磁盘上有，内容又不一样。合并、变基、拣选时 git 只拦未跟踪的，被忽略的不说一声就盖。只读。
func AddOverwrites(ctx context.Context, root, revs string) ([]string, error) {
	out, err := RunCtx(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=A", "--end-of-options", revs, "--")
	if err != nil {
		return nil, err
	}
	return overwrites(ctx, root, revs[strings.LastIndex(revs, "..")+2:], splitZ(out))
}

// overwrites 是 paths 里没跟踪、磁盘上有、内容和提交 commit 里的不一样的。
func overwrites(ctx context.Context, root, commit string, paths []string) ([]string, error) {
	var onDisk, others []string
	for _, p := range paths {
		if _, err := os.Lstat(filepath.Join(root, p)); err == nil {
			onDisk = append(onDisk, p)
		}
	}
	for _, ps := range ArgBatches(onDisk) { // 磁盘上有的也可能跟踪着：只改了大小写
		out, err := RunCtx(ctx, root, append([]string{"--literal-pathspecs", "ls-files", "-z", "--others", "--"}, ps...)...)
		if err != nil {
			return nil, err
		}
		others = append(others, splitZ(out)...)
	}
	return slices.DeleteFunc(others, func(p string) bool {
		b, err := readWorkFile(root, p, MaxDiffBytes)
		old := Blob(root, commit, p)
		return err == nil && old != nil && bytes.Equal(b, old)
	}), nil
}

// Count 是范围 revs（"a..b"）里有几个提交（rev-list --count，只读）。
func Count(ctx context.Context, root, revs string) (int, error) {
	return revCount(ctx, root, "--end-of-options", revs)
}

// CountUnpushed 同 Count，只数不在任何远程分支里的。
func CountUnpushed(ctx context.Context, root, revs string) (int, error) {
	// --not 管它后面的所有版本，第二个 --not 再反回来；--end-of-options 只能在选项都写完之后
	return revCount(ctx, root, "--not", "--remotes", "--not", "--end-of-options", revs)
}

// CountLoose 是 rev 往前有几个提交不在任何分支、标签和远程分支里：没有别的东西指着它们，只剩 reflog。
func CountLoose(ctx context.Context, root, rev string) (int, error) {
	return revCount(ctx, root, "--not", "--branches", "--tags", "--remotes", "--not", "--end-of-options", rev)
}

func revCount(ctx context.Context, root string, args ...string) (int, error) {
	out, err := RunCtx(ctx, root, slices.Concat([]string{"rev-list", "--count"}, args, []string{"--"})...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// StagedEdits 是暂存区里改了、删了的文件（新加的不算，改名算删了一个；相对仓库根）。
func StagedEdits(ctx context.Context, root string) ([]string, error) {
	out, err := RunCtx(ctx, root, "diff", "--cached", "--name-only", "-z", "--no-renames", "--diff-filter=MDT", "--")
	return splitZ(out), err
}

// UnstagedPaths 是工作区里和暂存区不一样的已跟踪文件（相对仓库根），不看子模块里面。
func UnstagedPaths(ctx context.Context, root string) ([]string, error) {
	out, err := RunCtx(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--ignore-submodules=all", "--")
	if err != nil {
		return nil, err
	}
	return splitZ(out), nil
}
