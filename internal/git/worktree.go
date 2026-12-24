package git

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是 git worktree 的读取：主仓库和它链接的工作树、每个有几处改动、和主仓库的 HEAD 比领先 / 落后多少。
// 都是只读的；新建、移除、清理、锁定是 app 里经 RunOp 跑的写命令。

// Worktree 是 `git worktree list --porcelain` 的一块。
type Worktree struct {
	Path        string // 绝对路径，Clean 过（git 给的原样，没解符号链接）
	Head        string // 完整哈希；bare、还没有提交的（git worktree add --orphan）为空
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

// PruneText 是可清理的原因：几乎总是目录没了，别的（记录坏了）附上 git 的原话。
func (w Worktree) PruneText() string {
	if w.PruneReason == "" || w.PruneReason == "gitdir file points to non-existent location" {
		return i18n.T("目录没了，只剩 Git 里的记录")
	}
	return i18n.Tf("Git 里的记录坏了：%s", w.PruneReason)
}

// Worktrees 列出仓库的所有工作树（主的在最前），root 可以是其中任何一个。
func Worktrees(ctx context.Context, root string) ([]Worktree, error) {
	out, err := RunCtx(ctx, root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return ParseWorktrees(out), nil
}

// ParseWorktrees 解析 `git worktree list --porcelain -z`：字段以 NUL 结尾、块之间多一个 NUL。
// 路径到字段末尾（可以有空格、换行），不认识的键不要。
func ParseWorktrees(out []byte) []Worktree {
	var wts []Worktree
	var cur *Worktree // 正在读的那一块
	for line := range strings.SplitSeq(string(out), "\x00") {
		key, val, _ := strings.Cut(line, " ")
		switch {
		case line == "":
			cur = nil
		case key == "worktree":
			wts = append(wts, Worktree{Path: filepath.Clean(val), Main: len(wts) == 0})
			cur = &wts[len(wts)-1]
		case cur == nil:
		case key == "HEAD":
			if !zeroHash(val) {
				cur.Head = val
			}
		case key == "branch":
			cur.Branch = strings.TrimPrefix(val, "refs/heads/")
		case key == "detached":
			cur.Detached = true
		case key == "bare":
			cur.Bare = true
		case key == "locked":
			cur.Locked, cur.LockReason = true, val
		case key == "prunable":
			cur.Prunable, cur.PruneReason = true, val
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

// dirtyFile 是 git status --porcelain 的一条：两位状态（"??" 是未跟踪的）、路径，改名 / 复制的还有原来的路径。
type dirtyFile struct{ code, path, orig string }

// readDirty 列出工作树 wt 里没提交的改动；args 是给 git status 的别的参数。
func readDirty(ctx context.Context, wt string, args ...string) ([]dirtyFile, error) {
	out, err := RunCtx(ctx, wt, append([]string{"status", "--porcelain", "-z"}, args...)...)
	if err != nil {
		return nil, err
	}
	var fs []dirtyFile
	for recs := splitZ(out); len(recs) > 0; {
		rec := recs[0]
		recs = recs[1:]
		if len(rec) < 4 {
			continue
		}
		f := dirtyFile{code: rec[:2], path: rec[3:]}
		if strings.ContainsAny(f.code, "RC") && len(recs) > 0 { // 下一条是原来的路径
			f.orig, recs = recs[0], recs[1:]
		}
		fs = append(fs, f)
	}
	return fs, nil
}

// WorktreeDirty 是工作树里有几处未提交的改动（未跟踪的目录算一处）。
func WorktreeDirty(ctx context.Context, wt string) (int, error) {
	fs, err := readDirty(ctx, wt)
	return len(fs), err
}

// WorktreeLoss 是移除一个工作树会丢掉的东西（只读）。
type WorktreeLoss struct {
	Dirty int       // 几处没提交的改动，未跟踪的也算（一个目录算一处）；子模块里面的不在这里
	Loose int       // HEAD 不在分支上时，几个提交别的分支、标签里都没有
	Subs  []SubLoss // 里面有东西会丢的子模块
	Force bool      // 有初始化了的子模块：干净的 git 也要 --force 才肯移除，那时它什么都不查了
	Mark  string    // 看的时候它是什么样（WorktreeMark）；没看清是空的
}

// ReadWorktreeLoss 看移除工作树 w 会丢掉什么，root 是它的仓库。先记下样子再数：中间又多出来的，和 Mark 对不上。
// 看不清有没有改动（子模块里的也是）时 err 不空、Mark 是空的，Force 照样说；数不出提交时错误在 looseErr 里。
func ReadWorktreeLoss(ctx context.Context, root string, w Worktree) (l WorktreeLoss, err, looseErr error) {
	mark, subs, force, err := markWorktree(ctx, w)
	l.Force = force
	if err == nil {
		var fs []dirtyFile
		fs, err = readDirty(ctx, w.Path, "--untracked-files=normal", "--ignore-submodules=dirty") // 用户设了 status.showUntrackedFiles=no 也要看到
		losses := make([]SubLoss, len(subs))
		if err == nil {
			err = eachSub(subs, func(i int, s *wtSub) (err error) {
				losses[i], err = s.loss(ctx)
				return err
			})
		}
		if err == nil {
			l.Dirty, l.Mark = len(fs), mark
			l.Subs = slices.DeleteFunc(losses, func(s SubLoss) bool { return !s.Any() })
		}
	}
	if w.Branch == "" {
		l.Loose, looseErr = CountLoose(ctx, root, cmp.Or(RevHash(ctx, w.Path, "HEAD"), w.Head))
	}
	return l, err, looseErr
}

// WorktreeMark 是工作树 w 现在的样子：在哪个提交上、哪些文件有改动（未跟踪的一个个列），每个子模块里也是，加上它的分支、
// 标签和贮藏。两次一样，就没有多出新的来。
func WorktreeMark(ctx context.Context, w Worktree) (string, error) {
	mark, _, _, err := markWorktree(ctx, w)
	return mark, err
}

// markWorktree 同 WorktreeMark，连看过的子模块一起返回；force 见 WorktreeLoss.Force。
func markWorktree(ctx context.Context, w Worktree) (mark string, subs []*wtSub, force bool, err error) {
	out, err := RunCtx(ctx, w.Path, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=dirty", "-z")
	if err != nil {
		return "", nil, false, err
	}
	if subs, force, err = findSubs(ctx, w.Path); err == nil {
		err = eachSub(subs, func(_ int, s *wtSub) error { return s.read(ctx) })
	}
	if err != nil {
		return "", nil, force, err
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%q", out)
	for _, s := range subs {
		fmt.Fprintf(sum, "%q %q %q %d %q", s.path, s.head, s.refs, s.stashes, s.status)
	}
	return fmt.Sprintf("%s %x", RevHash(ctx, w.Path, "HEAD"), sum.Sum(nil)), subs, force, nil
}

// AheadBehind 是 head 比 base 多几个提交（领先）、少几个（落后），在 root 里跑
// `rev-list --left-right --count base...head`。两个都是同一个对象库里的哈希（主仓库和它的工作树共用一个）。
func AheadBehind(ctx context.Context, root, base, head string) (ahead, behind int, err error) {
	if base == "" || head == "" {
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
	if !needAB || w.Main || base == "" || w.Head == "" || w.Head == base {
		dirty, err = WorktreeDirty(ctx, w.Path)
		return dirty, 0, 0, err
	}
	var wg sync.WaitGroup
	var abErr error
	wg.Go(func() { ahead, behind, abErr = AheadBehind(ctx, root, base, w.Head) })
	dirty, err = WorktreeDirty(ctx, w.Path)
	wg.Wait()
	return dirty, ahead, behind, cmp.Or(err, abErr)
}

// CommitTimes 是这些提交的提交时间（一条 `git log --no-walk`），读不出来的不在里面。
func CommitTimes(ctx context.Context, root string, hashes []string) map[string]time.Time {
	hashes = slices.DeleteFunc(slices.Clone(hashes), func(h string) bool { return h == "" })
	if len(hashes) == 0 {
		return map[string]time.Time{}
	}
	out, _ := RunCtx(ctx, root, slices.Concat([]string{"log", "-z", "--no-walk=unsorted", timeFormat, "--end-of-options"}, hashes, []string{"--"})...)
	return parseTimes(out)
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
	if base == "" || head == "" {
		return "", nil, 0, nil
	}
	out, err := RunCtx(ctx, root, "merge-base", "--end-of-options", base, head)
	if answeredNo(err) {
		err = errors.New(i18n.T("两边没有共同的祖先，没法比较"))
	}
	if err != nil {
		return "", nil, 0, err
	}
	mb = strings.TrimSpace(string(out))
	var wg sync.WaitGroup
	var errCount error
	wg.Go(func() { commits, errCount = Count(ctx, root, mb+".."+head) })
	files, err = DiffFiles(ctx, root, mb, head)
	wg.Wait()
	if err != nil {
		return mb, nil, 0, err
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
	for _, ch := range files { // 提交里改了名、没提交的又改得不像原来那个了：下面的 diff 里是删一个、加一个，两个都要
		if ch.Code == 'R' && dirty[ch.Path] {
			dirty[ch.Orig] = true
		}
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
			if ch.Binary = textenc.IsBinary(b); !ch.Binary {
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
	fs, err := readDirty(ctx, dir, "-uall")
	if err != nil {
		return nil, nil, err
	}
	dirty = map[string]bool{}
	for _, f := range fs {
		if f.code == "??" {
			if len(untracked) < maxWorkUntracked && !strings.HasSuffix(f.path, "/") {
				untracked = append(untracked, f.path)
			}
			continue
		}
		dirty[f.path] = true
		if f.orig != "" {
			dirty[f.orig] = true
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
