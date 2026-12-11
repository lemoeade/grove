package git

import (
	"bytes"
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 这个文件是 git worktree 的读取：主仓库和它链接的工作树、每个有几处改动、和主仓库的 HEAD 比领先 / 落后多少。
// 都是只读的；新建、移除、清理、锁定是 app 里经 RunOp 跑的写命令。

// Worktree 是 `git worktree list --porcelain` 的一块。
type Worktree struct {
	Path        string // 绝对路径，Clean 过（git 给的原样，没解符号链接）
	Head        string // 完整哈希；bare 为空
	Branch      string // 短名（去掉 refs/heads/），分离 HEAD 为空
	Detached    bool
	Bare        bool
	Main        bool // 第一块：主工作树（或 bare 仓库本身）
	Locked      bool
	LockReason  string // "locked" 后面的原因，可能为空
	Prunable    bool   // 目录没了，git worktree prune 会清掉它的记录
	PruneReason string
}

// Name 是工作树在列表里的名字：分支，分离 HEAD 时是目录名。
func (w Worktree) Name() string {
	if w.Branch != "" {
		return w.Branch
	}
	return filepath.Base(w.Path)
}

// Worktrees 列出仓库的所有工作树（主的在最前），root 可以是其中任何一个。
func Worktrees(ctx context.Context, root string) ([]Worktree, error) {
	out, err := RunCtx(ctx, root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return ParseWorktrees(out), nil
}

// ParseWorktrees 解析 `git worktree list --porcelain`：带 -z 的（字段以 NUL 结尾、块之间多一个 NUL）
// 和不带的（换行、块之间空行）都认。路径到字段末尾（可以有空格），不认识的键不要。
func ParseWorktrees(out []byte) []Worktree {
	if len(out) == 0 {
		return nil
	}
	sep := byte('\n')
	if bytes.IndexByte(out, 0) >= 0 {
		sep = 0
	}
	var wts []Worktree
	var cur *Worktree
	rem := out
	for len(rem) > 0 {
		var line []byte
		if i := bytes.IndexByte(rem, sep); i >= 0 {
			line, rem = rem[:i], rem[i+1:]
		} else {
			line, rem = rem, nil
		}
		if sep == '\n' && len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) == 0 {
			cur = nil
			continue
		}
		key, val, _ := cutByte(line, ' ')
		if string(key) == "worktree" {
			wts = append(wts, Worktree{Path: filepath.Clean(string(val)), Main: len(wts) == 0})
			cur = &wts[len(wts)-1]
			continue
		}
		if cur == nil {
			continue
		}
		switch string(key) {
		case "HEAD":
			cur.Head = string(val)
		case "branch":
			cur.Branch = string(bytes.TrimPrefix(val, prefixRefsHeads))
		case "detached":
			cur.Detached = true
		case "bare":
			cur.Bare = true
		case "locked":
			cur.Locked, cur.LockReason = true, string(val)
		case "prunable":
			cur.Prunable, cur.PruneReason = true, string(val)
		}
	}
	return wts
}

// SamePath 是两个路径指的是同一个目录：两边都解开符号链接再比（工作区所在的目录可能是链接，
// 临时目录 /var → /private/var），APFS 默认不分大小写，大小写不同也算。
func SamePath(a, b string) bool {
	a, b = RealPath(a), RealPath(b)
	return a == b || strings.EqualFold(a, b)
}

// RealPath 是解开符号链接、Clean 过的路径；它自己不在了（可清理的工作树）就解开还在的那层上级再接回去。
func RealPath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(RealPath(parent), filepath.Base(p))
}

// Under 是 p 在 root 下面（不含 root 本身）时 p 相对 root 的路径（斜杠分隔），否则为空。符号链接解开了比。
func Under(root, p string) string {
	root, p = RealPath(root), RealPath(p)
	rel, err := filepath.Rel(root, p)
	if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	// macOS / Windows 大小写不敏感，路径大小写不同时 filepath.Rel 不会报错而是返回 "../..."：
	// 按小写再比一次，按段数取 p 尾部保留原始大小写。
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		lowRel, lowErr := filepath.Rel(strings.ToLower(root), strings.ToLower(p))
		if lowErr == nil && lowRel != "." && lowRel != ".." && !strings.HasPrefix(lowRel, ".."+string(filepath.Separator)) {
			n := strings.Count(lowRel, string(filepath.Separator)) + 1
			return filepath.ToSlash(tailComponents(p, n))
		}
	}
	return ""
}

// tailComponents 取已 Clean 的路径 p 末尾 n 段（保留原始大小写）。
func tailComponents(p string, n int) string {
	sep := byte(filepath.Separator)
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == sep {
			n--
			if n == 0 {
				return p[i+1:]
			}
		}
	}
	return p
}

// WorktreeDirty 是工作树里有几处未提交的改动：`git status --porcelain` 的条数（未跟踪的目录算一条），零分配扫描。
func WorktreeDirty(ctx context.Context, wt string) (int, error) {
	out, err := RunCtx(ctx, wt, "status", "--porcelain", "-z")
	if err != nil {
		return 0, err
	}
	n := 0
	rem := out
	for len(rem) > 0 {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		if len(rec) < 3 {
			continue
		}
		n++
		if rec[0] == 'R' || rec[0] == 'C' || rec[1] == 'R' || rec[1] == 'C' { // 改名、复制（已暂存或未暂存）：下一条是原来的路径
			if len(rem) > 0 {
				_, rem, _ = nextNul(rem)
			}
		}
	}
	return n, nil
}

// AheadBehind 是 head 比 base 多几个提交（领先）、少几个（落后），在 root 里跑
// `rev-list --left-right --count base...head`。两个都是同一个对象库里的哈希（主仓库和它的工作树共用一个）。
func AheadBehind(ctx context.Context, root, base, head string) (ahead, behind int, err error) {
	if base == "" || head == "" || base == ZeroHash || head == ZeroHash {
		return 0, 0, nil
	}
	out, err := RunCtx(ctx, root, "rev-list", "--left-right", "--count", "--end-of-options", base+"..."+head, "--")
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return 0, 0, nil
	}
	behind, _ = strconv.Atoi(f[0])
	ahead, _ = strconv.Atoi(f[1])
	return ahead, behind, nil
}

// ReadWorktreeInfo 并发读取单个工作树的改动条数和（needAB 为真时）相对 base 的领先 / 落后提交数。
// 可清理或 bare 工作树直接返回零值；两个命令都报错时优先返回 WorktreeDirty 的错误。
func ReadWorktreeInfo(ctx context.Context, root, base string, w Worktree, needAB bool) (dirty, ahead, behind int, err error) {
	if w.Prunable || w.Bare {
		return 0, 0, 0, nil
	}
	if !needAB || w.Main || base == "" || base == ZeroHash || w.Head == "" || w.Head == ZeroHash || w.Head == base {
		dirty, err = WorktreeDirty(ctx, w.Path)
		return dirty, 0, 0, err
	}
	var (
		wg    sync.WaitGroup
		abErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ahead, behind, abErr = AheadBehind(ctx, root, base, w.Head)
	}()
	dirty, err = WorktreeDirty(ctx, w.Path)
	wg.Wait()
	if err == nil {
		err = abErr
	}
	return dirty, ahead, behind, err
}

// CommitTimes 是这些提交的提交时间（一条 `git log --no-walk`），读不出来的不在里面。
func CommitTimes(ctx context.Context, root string, hashes []string) map[string]time.Time {
	ts := map[string]time.Time{}
	valid := make([]string, 0, len(hashes))
	for _, h := range hashes {
		if h != "" && h != ZeroHash {
			valid = append(valid, h)
		}
	}
	if len(valid) == 0 {
		return ts
	}
	args := make([]string, 0, len(valid)+5)
	args = append(args, "log", "--no-walk=unsorted", "--format=%H%x1f%ct", "--end-of-options")
	args = append(args, valid...)
	args = append(args, "--")
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return ts
	}
	rem := out
	for len(rem) > 0 {
		var line []byte
		line, rem, _ = nextLine(rem)
		h, ct, ok := cutByte(line, 0x1f)
		if !ok {
			continue
		}
		if unix, ok := parseInt64Bytes(ct); ok {
			ts[string(h)] = time.Unix(unix, 0)
		}
	}
	return ts
}

// PruneList 是 git worktree prune 会清掉的记录（`--dry-run -v`，git 写在 stderr 上），一条一行，如
// "Removing worktrees/x: gitdir file points to non-existent location"。只看不清。
func PruneList(ctx context.Context, root string) ([]string, error) {
	out, err := RunOp(ctx, root, "", "worktree", "prune", "--dry-run", "-v")
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// BranchFiles 是 head 比 base 多出来的改动（`git diff base...head`，只读）：先求两边的 merge-base，再列
// merge-base → head 改了的文件（带行数，Range 为真、Parent 是 merge-base）和中间的提交数。base 后来多出的提交不算。
func BranchFiles(ctx context.Context, root, base, head string) (mb string, files []Change, commits int, err error) {
	if base == "" || head == "" || base == ZeroHash || head == ZeroHash {
		return "", nil, 0, nil
	}
	out, err := RunCtx(ctx, root, "merge-base", "--end-of-options", base, head)
	if err != nil {
		return "", nil, 0, err
	}
	mb = strings.TrimSpace(string(out))
	// DiffFiles 与 Count 互相独立，拿到 merge-base 后并发执行
	var (
		wg       sync.WaitGroup
		errFiles error
		errCount error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		commits, errCount = Count(ctx, root, mb+".."+head)
	}()
	files, errFiles = DiffFiles(ctx, root, mb, head)
	wg.Wait()
	if errFiles != nil {
		return mb, nil, 0, errFiles
	}
	return mb, files, commits, errCount
}

// WorktreeFiles 是一个工作树比主分支多出来的全部改动：提交了的，加上还没提交的。
type WorktreeFiles struct {
	Files       []Change // 按路径排；有没提交改动的 Work 是工作树的目录，新的一边读磁盘上的
	Commits     int      // merge-base..head 的提交数
	Uncommitted int      // Files 里有没提交改动的文件数
}

// maxWorkUntracked 是 ReadWorktreeFiles 最多列几个未跟踪的文件：忘了忽略的依赖目录能有几万个，没法审查。
const maxWorkUntracked = 2000

// ReadWorktreeFiles 列出工作树 dir（HEAD 是 head）比 base 多出来的改动（只读）：先是 BranchFiles 那些，再把有没提交改动的
// 文件整个换成 merge-base → 磁盘。一个文件只出现一次：先提交了一半、又改了没提交的，看到的是合起来的样子。
// 提交了、又在磁盘上改回原样的留着提交里的那份：合并时带过去的是提交。
func ReadWorktreeFiles(ctx context.Context, root, base, head, dir string) (w WorktreeFiles, err error) {
	mb, files, commits, err := BranchFiles(ctx, root, base, head)
	w.Files, w.Commits = files, commits
	if err != nil || mb == "" {
		return w, err
	}
	dirty, untracked, err := dirtyPaths(ctx, dir)
	if err != nil || len(dirty)+len(untracked) == 0 {
		return w, err
	}
	work := make(map[string]Change, len(dirty)+len(untracked)) // 路径 → merge-base 到磁盘的改动
	if len(dirty) > 0 {
		out, err := RunCtx(ctx, dir, "diff", "-z", "-M", "--no-ext-diff", "--no-textconv", "--raw", "--numstat", "--end-of-options", mb, "--")
		if err != nil {
			return w, err
		}
		for _, ch := range parseDiffTree(out, mb, head) {
			if dirty[ch.Path] || dirty[ch.Orig] {
				work[ch.Path] = ch
			}
		}
	}
	for _, p := range untracked {
		ch := Change{Kind: InCommit, Code: 'A', Path: p, Commit: head, Parent: mb}
		if old, ok := work[p]; ok && old.Code == 'D' { // git rm --cached 之后文件还在：对 merge-base 来说是改了
			ch.Code = 'M'
		}
		if b, err := readWorkFile(dir, p, MaxDiffBytes); err == nil {
			if ch.Binary = IsBinary(b); !ch.Binary {
				ch.Add = countLines(b)
			}
		}
		work[p] = ch
	}
	moved := map[string]bool{} // 没提交的改名：旧路径那项并进新路径里
	for _, ch := range work {
		if ch.Code == 'R' {
			moved[ch.Orig] = true
		}
	}
	all := make([]Change, 0, len(files)+len(work))
	for _, ch := range files {
		if _, ok := work[ch.Path]; !ok && !moved[ch.Path] {
			all = append(all, ch)
		}
	}
	for _, ch := range work {
		ch.Range, ch.Work = true, dir
		all = append(all, ch)
	}
	slices.SortFunc(all, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	w.Files, w.Uncommitted = all, len(work)
	return w, nil
}

// dirtyPaths 是工作树 dir 里有没提交改动的路径（改名的新旧两个都算），和未跟踪的文件（一个个列，最多 maxWorkUntracked 个；
// 套在里面的别的仓库是个目录，不算）。
func dirtyPaths(ctx context.Context, dir string) (dirty map[string]bool, untracked []string, err error) {
	out, err := RunCtx(ctx, dir, "status", "--porcelain", "-z", "-uall")
	if err != nil {
		return nil, nil, err
	}
	dirty = map[string]bool{}
	for rem := out; len(rem) > 0; {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		if len(rec) < 4 {
			continue
		}
		p := string(rec[3:])
		if rec[0] == '?' {
			if len(untracked) < maxWorkUntracked && !strings.HasSuffix(p, "/") {
				untracked = append(untracked, p)
			}
			continue
		}
		dirty[p] = true
		if (rec[0] == 'R' || rec[0] == 'C' || rec[1] == 'R' || rec[1] == 'C') && len(rem) > 0 {
			var old []byte
			old, rem, _ = nextNul(rem)
			dirty[string(old)] = true
		}
	}
	return dirty, untracked, nil
}

// countLines 是 b 有几行，最后一行没有换行也算（和 git --numstat 一样）。
func countLines(b []byte) int {
	n := bytes.Count(b, []byte{'\n'})
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}
