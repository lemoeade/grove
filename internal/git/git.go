// Package git 包一层 git 命令行：只读的 status / diff / log / branches / blob（Run），
// 和会改仓库的写操作（RunOp：非交互、有超时、能取消）。写操作只在临时仓库上测。
package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
)

// 超过这个大小的文件不加载 diff，避免原型里一次性读入大文件。
const MaxDiffBytes = 2 << 20

// Kind 是变更列表的分组。
type Kind int

const (
	Staged    Kind = iota // 索引相对 HEAD 的改动
	Unstaged              // 工作区相对索引的改动
	Untracked             // 未跟踪
	InCommit              // 历史里某次提交改的文件
	Conflict              // 合并 / 变基 / 拣选冲突、还没解决的文件
)

func (k Kind) String() string {
	switch k {
	case Staged:
		return i18n.T("已暂存")
	case Unstaged:
		return i18n.T("未暂存")
	case InCommit:
		return i18n.T("提交")
	case Conflict:
		return i18n.T("冲突")
	default:
		return i18n.T("未跟踪")
	}
}

// Change 是变更列表里的一项。同一个文件既有暂存又有未暂存改动时出现两次。
type Change struct {
	Kind           Kind
	Path           string // 相对仓库根；重命名时是新路径
	Orig           string // 重命名/复制时的原路径
	Sub            string // 子模块：git status 里那三位（C 检出的提交变了、M 里面有改动、U 有未跟踪的，没有的是 .）；不是子模块为空
	Commit, Parent string // InCommit：哪次提交、和哪个父提交比（根提交为空）
	// Add / Del 是加了、删了几行（diff-tree --numstat，只有 InCommit 有）；Binary 是二进制，没有行数。
	Add, Del int
	Code     byte // M A D R C T U ?（冲突的都是 U）
	Dir      bool // 整个未跟踪的目录：git status 不带 -uall 时折叠成一项（Path 带尾斜杠，如 "harness/"），里面的文件见 Status.DirFiles
	Range    bool // InCommit：Parent 不是 Commit 的父提交，是"比较两个提交"的起点（DiffFiles）
	Binary   bool
	// Work 不空时（InCommit、Range）新的一边不是 Commit 里的那份，是这个工作树目录里磁盘上的文件：
	// 审查工作树时有没提交改动的文件（ReadWorktreeFiles）。
	Work string
}

// Status 是一个仓库的 git status。
type Status struct {
	Branch        string
	HeadOID       string // # branch.oid 的原始值（完整哈希或 "(initial)"）
	Ahead, Behind int
	HasAB         bool // 是否读到 # branch.ab（有上游跟踪分支时为真）
	// Count 与 `git status --porcelain` 的行数一致：每个路径记一次，
	// 不管它同时有暂存和未暂存改动。
	Count                                  int
	Conflicts, Staged, Unstaged, Untracked int
	Changes                                []Change // 先冲突，再已暂存、未暂存，最后未跟踪
	// DirFiles 是每个未跟踪目录（Dir 的那项，键是它的 Path）里没被忽略的文件：相对仓库根、排好序，最多 MaxDirList 个，
	// 超了的目录 DirMore 记一下。是读完状态后另外列的（ListUntrackedDirs），没列到的目录没有键。
	DirFiles map[string][]string
	DirMore  map[string]bool

	// byPath 在 parseStatus 里按 Path 建好下标索引（同路径兼有已暂存与未暂存时优先未暂存），只读，按值拷贝安全共用。
	byPath map[string]int
	hasDir bool // parseStatus 期间记录是否存在未跟踪目录（Change.Dir），使 HasDirs 为 O(1)
}

// Run 在仓库里跑一条只读的 git 命令。
// GIT_OPTIONAL_LOCKS=0 让 git status 不去刷新磁盘上的索引（不写 index.lock）。
func Run(root string, args ...string) ([]byte, error) {
	return RunCtx(context.Background(), root, args...)
}

// RunCtx 同 Run，ctx 取消时杀掉 git（切工作区、关窗口时没读完的状态、diff、历史）。
func RunCtx(ctx context.Context, root string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := runTo(ctx, root, &out, args...)
	return out.Bytes(), err
}

// runTo 跑 git，标准输出写进 w；出错时错误是 git 的 stderr（ctx 取消时是 ErrCanceled）。
func runTo(ctx context.Context, root string, w io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = w
	// 杀掉之后最多再等 WaitDelay 收尾：git 起的子进程（hook、fsmonitor、ssh）还拿着输出管道时不陪它一直等
	shellrun.SetProcGroup(cmd, 0)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ErrCanceled
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// maxLsBytes 是 ls-files / blame 等只读命令在内存里最多缓冲多少字节，防极端大仓库撑爆内存。
const maxLsBytes = 32 << 20

// capBuffer 收 git 的输出，超过 max 字节就不再收：Write 报错（可选触发 cancel 立即停掉 git），
// git 随后在写满的管道上退出。buf 不嵌入：嵌入的 bytes.Buffer 带 ReadFrom，io.Copy 会绕过这里的 Write。
type capBuffer struct {
	buf    bytes.Buffer
	max    int
	over   bool
	cancel context.CancelFunc
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.over = true
		if b.cancel != nil {
			b.cancel()
		}
		return 0, errTooLarge
	}
	return b.buf.Write(p)
}

// readBlob 读 spec（"rev:path"、":path"、":2:path"）这个 blob，最多 limit 字节；更大就停下返回 errTooLarge，
// 不先把几百 MB 的 blob 整个读进内存再嫌它大。默认走常驻 cat-file --batch 进程池。
func readBlob(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	return readBlobBatch(ctx, root, spec, limit)
}

// readBlobOneShot 用单次 `git cat-file blob` 读 spec（用于含控制字符或回退路径）。
func readBlobOneShot(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	if limit <= 0 {
		out, err := RunCtx(ctx, root, "cat-file", "--end-of-options", "blob", spec)
		if err != nil {
			return nil, err
		}
		return out, nil
	}
	subctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &capBuffer{max: limit, cancel: cancel}
	err := runTo(subctx, root, b, "cat-file", "--end-of-options", "blob", spec)
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	if b.over {
		return nil, errTooLarge
	}
	if err != nil {
		return nil, err
	}
	return b.buf.Bytes(), nil
}

// ReadStatus 解析 `git status --porcelain=v2 --branch -z`。
// 不加 -uall：未跟踪目录折叠成一项，和 `git status --porcelain` 的计数一致。
func ReadStatus(ctx context.Context, root string) (Status, error) {
	out, err := RunCtx(ctx, root, "status", "--porcelain=v2", "--branch", "-z")
	if err != nil {
		return Status{}, err
	}
	return parseStatus(out), nil
}

// maxScopedStatusPaths 是增量 ReadStatusPaths 允许携带的最大路径数；超过则直接回退全量 ReadStatus。
const maxScopedStatusPaths = 8

// ReadStatusPaths 在工作区局部变更（保存、局部文件监听）时按给定路径跑限定范围的 `git status`，
// 再把结果拼接回上一次状态 prev；凡遇到不满足前提、头部元数据变化、冲突、重命名或未跟踪目录折叠歧义，
// 一律无缝回退到全量 ReadStatus，保证输出与全量读逐字段等价。
func ReadStatusPaths(ctx context.Context, root string, prev Status, paths []string) (Status, error) {
	if prev.Branch == "" || prev.Conflicts != 0 || prev.hasRenames() {
		return ReadStatus(ctx, root)
	}
	cleanPaths, ok := cleanStatusPaths(paths)
	if !ok || pathsInNestedRepo(root, cleanPaths) {
		return ReadStatus(ctx, root)
	}
	// 若已有折叠的未跟踪目录且任一路径落在其中，局部 status 会展开子文件而与全量折叠结果不一致，直接回退全量。
	if prev.HasDirs() {
		for _, ch := range prev.Changes {
			if !ch.Dir {
				continue
			}
			dir := strings.TrimSuffix(ch.Path, "/")
			for _, p := range cleanPaths {
				if pathUnder(p, dir) {
					return ReadStatus(ctx, root)
				}
			}
		}
	}

	args := make([]string, 0, 6+len(cleanPaths))
	args = append(args, "--literal-pathspecs", "status", "--porcelain=v2", "--branch", "-z", "--")
	args = append(args, cleanPaths...)
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return Status{}, err
	}
	scoped := parseStatus(out)

	if scoped.HeadOID != prev.HeadOID || scoped.Branch != prev.Branch ||
		scoped.HasAB != prev.HasAB || scoped.Ahead != prev.Ahead || scoped.Behind != prev.Behind ||
		scoped.Conflicts > 0 || scoped.hasRenames() {
		return ReadStatus(ctx, root)
	}
	// 子目录内新增的未跟踪文件/目录在全量读下可能折叠到上层未跟踪目录，局部读无法得知父目录是否含已跟踪文件，回退全量。
	if scoped.Untracked > 0 {
		for _, ch := range scoped.Changes {
			if ch.Kind != Untracked {
				continue
			}
			if ch.Dir {
				if strings.Contains(strings.TrimSuffix(ch.Path, "/"), "/") {
					return ReadStatus(ctx, root)
				}
				continue
			}
			if strings.Contains(ch.Path, "/") {
				prevCh, exists := prev.ChangeAt(ch.Path)
				if !exists || prevCh.Kind != Untracked || prevCh.Dir {
					return ReadStatus(ctx, root)
				}
			}
		}
	}
	// 若局部结果在含未跟踪项的仓库里对子目录文件做了暂存增删，可能改变该目录的折叠形态，回退全量。
	if scoped.Staged > 0 && prev.Untracked > 0 {
		for _, ch := range scoped.Changes {
			if ch.Kind == Staged && (ch.Code == 'A' || ch.Code == 'D') && strings.Contains(ch.Path, "/") {
				return ReadStatus(ctx, root)
			}
		}
	}

	merged := Status{
		Branch:  scoped.Branch,
		HeadOID: scoped.HeadOID,
		Ahead:   scoped.Ahead,
		Behind:  scoped.Behind,
		HasAB:   scoped.HasAB,
	}
	merged.Changes = make([]Change, 0, len(prev.Changes)+len(scoped.Changes))
	for _, ch := range prev.Changes {
		if !statusPathCovered(ch.Path, cleanPaths) {
			merged.Changes = append(merged.Changes, ch)
		}
	}
	merged.Changes = append(merged.Changes, scoped.Changes...)
	finishStatus(&merged)
	return merged, nil
}

// pathsInNestedRepo 是有路径落在子模块（.gitmodules 里记的 path，含 deinit 了的）或别的嵌套仓库（带 .git 的目录）
// 本身或里面：限定到子模块里面的 pathspec 匹配不到 gitlink 那一项，局部 status 看不到子模块变脏 / 变干净，只能全量读。
func pathsInNestedRepo(root string, paths []string) bool {
	var mods []string
	modsRead := false
	for _, p := range paths {
		for end := 0; end < len(p); {
			next := strings.IndexByte(p[end+1:], '/')
			if next < 0 {
				end = len(p)
			} else {
				end += 1 + next
			}
			dir := p[:end]
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir), ".git")); err == nil {
				return true
			}
			if !modsRead {
				mods, modsRead = submodulePaths(root), true
			}
			if slices.Contains(mods, dir) {
				return true
			}
		}
	}
	return false
}

// submodulePaths 读根目录 .gitmodules 里各子模块的 path（只认 "path = x" 行，读不了为 nil）。
func submodulePaths(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, ".gitmodules"))
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) == "path" {
			if v = strings.Trim(strings.TrimSpace(v), `"`); v != "" {
				out = append(out, strings.TrimSuffix(v, "/"))
			}
		}
	}
	return out
}

func (s Status) hasRenames() bool {
	for _, ch := range s.Changes {
		if ch.Orig != "" || ch.Code == 'R' || ch.Code == 'C' {
			return true
		}
	}
	return false
}

// cleanStatusPaths 校验并去重增量 status 的路径列表：必须是 1..maxScopedStatusPaths 个干净的仓库内斜杠相对路径，
// 拒绝空串、'-' 开头、绝对路径、'.'/'..'、反斜杠、控制字符、'.git' 段及影响忽略/属性/子模块的元文件。
func cleanStatusPaths(paths []string) ([]string, bool) {
	if len(paths) == 0 || len(paths) > maxScopedStatusPaths {
		return nil, false
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !validScopedStatusPath(p) {
			return nil, false
		}
		covered := false
		for _, existing := range out {
			if pathUnder(p, existing) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		dst := out[:0]
		for _, existing := range out {
			if !pathUnder(existing, p) {
				dst = append(dst, existing)
			}
		}
		out = append(dst, p)
	}
	if len(out) == 0 || len(out) > maxScopedStatusPaths {
		return nil, false
	}
	return out, true
}

func validScopedStatusPath(p string) bool {
	if p == "" || p[0] == '-' || p[0] == '/' || p[0] == '\\' || filepath.IsAbs(p) {
		return false
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return false
	}
	for i := 0; i < len(p); i++ {
		if c := p[i]; c == 0 || c == '\r' || c == '\n' || c == '\\' {
			return false
		}
	}
	var lastSeg string
	rem := p
	for {
		seg, rest, has := strings.Cut(rem, "/")
		if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return false
		}
		lastSeg = seg
		if !has {
			break
		}
		rem = rest
	}
	switch lastSeg {
	case ".gitignore", ".gitmodules", ".gitattributes":
		return false
	}
	return true
}

// pathUnder 是仓库内斜杠路径 p 为 dir 本身或在它下面（同 files.Under，避免引入 internal/files 循环依赖）。
func pathUnder(p, dir string) bool {
	return p == dir || len(p) > len(dir) && p[len(dir)] == '/' && strings.HasPrefix(p, dir)
}

func statusPathCovered(chPath string, cleanPaths []string) bool {
	trimmed := strings.TrimSuffix(chPath, "/")
	for _, p := range cleanPaths {
		if pathUnder(trimmed, p) {
			return true
		}
	}
	return false
}

// statusKindOrder 是 Status.Changes 里的分组先后（与 parseStatus 一致：冲突、已暂存、未暂存、未跟踪）。
func statusKindOrder(k Kind) int {
	switch k {
	case Conflict:
		return 0
	case Staged:
		return 1
	case Unstaged:
		return 2
	default:
		return 3
	}
}

// finishStatus 按 parseStatus 一致的分组与路径序整理 Changes，并重算计数、hasDir 与 byPath 索引。
func finishStatus(st *Status) {
	st.Count, st.Conflicts, st.Staged, st.Unstaged, st.Untracked = 0, 0, 0, 0, 0
	st.hasDir = false
	st.byPath = nil
	if len(st.Changes) == 0 {
		st.Changes = nil
		return
	}
	slices.SortFunc(st.Changes, func(a, b Change) int {
		if c := cmp.Compare(statusKindOrder(a.Kind), statusKindOrder(b.Kind)); c != 0 {
			return c
		}
		return cmp.Compare(a.Path, b.Path)
	})
	byPath := make(map[string]int, len(st.Changes))
	for i := range st.Changes {
		ch := &st.Changes[i]
		switch ch.Kind {
		case Conflict:
			st.Conflicts++
		case Staged:
			st.Staged++
		case Unstaged:
			st.Unstaged++
		default:
			st.Untracked++
			if ch.Dir {
				st.hasDir = true
			}
		}
		if ch.Kind == Unstaged {
			byPath[ch.Path] = i
		} else if _, exists := byPath[ch.Path]; !exists {
			byPath[ch.Path] = i
		}
	}
	st.Count = len(byPath)
	st.byPath = byPath
}

var (
	prefixBranchOID  = []byte("# branch.oid ")
	prefixBranchHead = []byte("# branch.head ")
	prefixBranchAB   = []byte("# branch.ab ")
	subConsts        = [8]string{"...", "..U", ".M.", ".MU", "C..", "C.U", "CM.", "CMU"}
)

// parseStatus 解析 `git status --porcelain=v2 --branch -z` 的原始字节输出。
// 两趟零 bytes.Split 流式扫描：第一趟只数各分组条数并解析头部，随后一次性按准确大小分配 st.Changes，
// 第二趟直接写入各自区间（消除 4 个临时切片的反复扩容与二次合并拷贝），且只把路径字节转成 string。
func parseStatus(out []byte) Status {
	var st Status
	var nConflict, nStaged, nUnstaged, nUntracked int

	// 第一趟：解析 # 头部并统计四组精确条数（零分配）
	rem := out
	for len(rem) > 0 {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		if len(rec) < 2 || rec[1] != ' ' {
			continue
		}
		switch rec[0] {
		case '#':
			switch {
			case bytes.HasPrefix(rec, prefixBranchOID):
				st.HeadOID = string(rec[len(prefixBranchOID):])
			case bytes.HasPrefix(rec, prefixBranchHead):
				st.Branch = string(rec[len(prefixBranchHead):])
			case bytes.HasPrefix(rec, prefixBranchAB):
				if ahead, behind, ok := parseABBytes(rec[len(prefixBranchAB):]); ok {
					st.Ahead, st.Behind, st.HasAB = ahead, behind, true
				}
			}
		case '?':
			st.Count++
			nUntracked++
		case '1':
			if len(rec) <= 4 {
				continue
			}
			st.Count++
			if rec[2] != '.' {
				nStaged++
			}
			if rec[3] != '.' {
				nUnstaged++
			}
		case '2':
			if len(rec) <= 4 {
				continue
			}
			st.Count++
			if len(rem) > 0 {
				_, rem, _ = nextNul(rem) // 跳过原路径记录
			}
			if rec[2] != '.' {
				nStaged++
			}
			if rec[3] != '.' {
				nUnstaged++
			}
		case 'u':
			st.Count++
			nConflict++
		}
	}
	if st.Branch == "" || st.Branch == "(detached)" {
		if st.HeadOID != "" && st.HeadOID != "(initial)" {
			st.Branch = "(detached " + Short(st.HeadOID) + ")"
		}
	}
	st.Conflicts, st.Staged, st.Unstaged, st.Untracked = nConflict, nStaged, nUnstaged, nUntracked
	total := nConflict + nStaged + nUnstaged + nUntracked
	if total == 0 {
		return st
	}

	// 一次性按准确总长度分配 st.Changes，第二趟直接写入各分组区间，路径写入 4 KB 字符串块减少小对象分配
	changes := make([]Change, total)
	var strs strArena
	iConflict := 0
	iStaged := nConflict
	iUnstaged := nConflict + nStaged
	iUntracked := nConflict + nStaged + nUnstaged

	rem = out
	for len(rem) > 0 {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		if len(rec) < 2 || rec[1] != ' ' {
			continue
		}
		switch rec[0] {
		case '?':
			pb := rec[2:]
			dir := len(pb) > 0 && pb[len(pb)-1] == '/'
			if dir {
				st.hasDir = true
			}
			changes[iUntracked] = Change{Kind: Untracked, Path: strs.copy(pb), Code: '?', Dir: dir}
			iUntracked++
		case '1':
			if len(rec) <= 4 {
				continue
			}
			x, y := rec[2], rec[3]
			if x == '.' && y == '.' {
				continue
			}
			pathB, sub := parseStatusSubAndPath(rec, 8)
			path := strs.copy(pathB)
			if x != '.' {
				changes[iStaged] = Change{Kind: Staged, Path: path, Code: x, Sub: sub}
				iStaged++
			}
			if y != '.' {
				changes[iUnstaged] = Change{Kind: Unstaged, Path: path, Code: y, Sub: sub}
				iUnstaged++
			}
		case '2':
			if len(rec) <= 4 {
				continue
			}
			x, y := rec[2], rec[3]
			var origBytes []byte
			if len(rem) > 0 {
				origBytes, rem, _ = nextNul(rem)
			}
			if x == '.' && y == '.' {
				continue
			}
			pathB, sub := parseStatusSubAndPath(rec, 9)
			path := strs.copy(pathB)
			var orig string
			if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
				orig = strs.copy(origBytes)
			}
			if x != '.' {
				xOrig := ""
				if x == 'R' || x == 'C' {
					xOrig = orig
				}
				changes[iStaged] = Change{Kind: Staged, Path: path, Orig: xOrig, Code: x, Sub: sub}
				iStaged++
			}
			if y != '.' {
				// 只有工作区这一侧是重命名/复制（如 .R）时 Orig 才属于未暂存项；2 RM / 2 RD 时旧路径只属于已暂存项
				yOrig := ""
				if y == 'R' || y == 'C' {
					yOrig = orig
				}
				changes[iUnstaged] = Change{Kind: Unstaged, Path: path, Orig: yOrig, Code: y, Sub: sub}
				iUnstaged++
			}
		case 'u':
			pathB, sub := parseStatusSubAndPath(rec, 10)
			changes[iConflict] = Change{Kind: Conflict, Path: strs.copy(pathB), Code: 'U', Sub: sub}
			iConflict++
		}
	}
	st.Changes = changes

	byPath := make(map[string]int, min(st.Count, total))
	for i := range changes {
		ch := &changes[i]
		if ch.Kind == Unstaged {
			byPath[ch.Path] = i
		} else if _, exists := byPath[ch.Path]; !exists {
			byPath[ch.Path] = i
		}
	}
	st.byPath = byPath
	return st
}

// parseStatusSubAndPath 单趟扫出 porcelain v2 记录的子模块状态（第 2 个字段）与第 pathField 个字段的路径字节。
func parseStatusSubAndPath(rec []byte, pathField int) (path []byte, sub string) {
	// 标准 porcelain v2 格式："<type> <XY> <sub:4B> ..."，第 2 个字段固定在 [5:9]
	if len(rec) >= 10 && rec[4] == ' ' && rec[9] == ' ' {
		if rec[5] == 'S' {
			sub = parseSubTag(rec[5:9])
		}
		return nthFieldBytes(rec[10:], pathField-3), sub
	}
	return nthFieldBytes(rec, pathField), subFieldBytes(rec)
}

// parseABBytes 零分配解析 porcelain v2 的 "+<ahead> -<behind>"。
func parseABBytes(b []byte) (ahead, behind int, ok bool) {
	aBytes, bBytes, found := cutByte(b, ' ')
	if !found || len(aBytes) < 2 || aBytes[0] != '+' || len(bBytes) < 2 || bBytes[0] != '-' {
		return 0, 0, false
	}
	a, ok1 := parseIntBytes(aBytes[1:])
	bh, ok2 := parseIntBytes(bBytes[1:])
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return a, bh, true
}

// ChangeAt 按仓库内路径查一条变更（O(1)）：同路径兼有已暂存与未暂存时优先未暂存；
// 测试里手造的 Status（byPath 为 nil）退回线性扫描。
func (s *Status) ChangeAt(rel string) (ch Change, ok bool) {
	if s == nil {
		return Change{}, false
	}
	if s.byPath != nil {
		i, exists := s.byPath[rel]
		if !exists || i < 0 || i >= len(s.Changes) || s.Changes[i].Path != rel {
			return Change{}, false
		}
		return s.Changes[i], true
	}
	for _, c := range s.Changes {
		if c.Path == rel && (!ok || c.Kind == Unstaged) {
			ch, ok = c, true
		}
	}
	return ch, ok
}

// MaxDirList 是一个未跟踪目录最多列几个文件（Status.DirFiles），多了只留前这么多、DirMore 记一下。是变量好让测试压小。
var MaxDirList = 2000

// HasDirs 是状态里有整个未跟踪的目录（Change.Dir）：parseStatus 产出的状态为 O(1)，手造的 Status 退回扫描。
func (st Status) HasDirs() bool {
	if st.hasDir {
		return true
	}
	if st.byPath != nil || len(st.Changes) == 0 {
		return false
	}
	return slices.ContainsFunc(st.Changes, func(ch Change) bool { return ch.Dir })
}

// ListUntrackedDirs 列出 st 里每个未跟踪目录里没被忽略的文件（Status.DirFiles / DirMore 的内容）：一个只读的
// git ls-files --others --exclude-standard -z，目录都作为路径给它（按字面，不当通配）。列过的目录都有键，没有文件是空的。
// 嵌套的仓库 git 只列成 "名字/"，照样算一项；目录自己就是嵌套的仓库时它是空的。
func ListUntrackedDirs(ctx context.Context, root string, st Status) (files map[string][]string, more map[string]bool, err error) {
	var dirs []string
	for _, ch := range st.Changes {
		if ch.Dir {
			dirs = append(dirs, ch.Path)
		}
	}
	if len(dirs) == 0 {
		return nil, nil, nil
	}
	subctx, cancel := context.WithCancel(ctx)
	defer cancel()
	buf := &capBuffer{max: maxLsBytes, cancel: cancel}
	err = runTo(subctx, root, buf, append([]string{"--literal-pathspecs", "ls-files", "--others", "--exclude-standard", "-z", "--"}, dirs...)...)
	if ctx.Err() != nil {
		return nil, nil, ErrCanceled
	}
	if err != nil && !buf.over {
		return nil, nil, err
	}
	out := buf.buf.Bytes()
	if buf.over {
		// 截断时只保留最后一个 NUL 之前的完整记录
		if idx := bytes.LastIndexByte(out, 0); idx >= 0 {
			out = out[:idx]
		} else {
			out = nil
		}
	}
	slices.Sort(dirs)
	dirLists := make([][]string, len(dirs))
	for i := range dirs {
		dirLists[i] = []string{}
	}
	if buf.over {
		more = make(map[string]bool, len(dirs))
		for _, d := range dirs {
			more[d] = true
		}
	}
	lastIdx := -1
	rem := out
	for len(rem) > 0 {
		var b []byte
		b, rem, _ = nextNul(rem)
		if len(b) == 0 {
			continue
		}
		// 缓存上一次命中的目录：ls-files 按路径排序输出，同一目录内的文件连续命中 O(1)
		if lastIdx >= 0 {
			d := dirs[lastIdx]
			if len(b) > len(d) && string(b[:len(d)]) == d {
				dirLists[lastIdx] = append(dirLists[lastIdx], string(b))
				continue
			}
		}
		p := string(b)
		// 状态里的未跟踪目录互不包含，按字节序在 p 前面最近的那个就是它所在的目录
		i, self := slices.BinarySearch(dirs, p)
		if self || i == 0 || !strings.HasPrefix(p, dirs[i-1]) {
			continue
		}
		lastIdx = i - 1
		dirLists[lastIdx] = append(dirLists[lastIdx], p)
	}
	files = make(map[string][]string, len(dirs))
	for i, d := range dirs {
		fs := dirLists[i]
		slices.Sort(fs)
		if len(fs) > MaxDirList {
			fs = slices.Clone(fs[:MaxDirList]) // 不留着整个大数组
			if more == nil {
				more = map[string]bool{}
			}
			more[d] = true
		}
		files[d] = fs
	}
	return files, more, nil
}

// subField 是 porcelain v2 记录第 3 个字段里子模块的那三位（"S" 开头时，见 Change.Sub），不是子模块为空。
func subField(rec string) string { return subFieldBytes([]byte(rec)) }

// subFieldBytes 在原始字节记录上零分配提取子模块状态三位（8 种标准状态复用常量串）。
func subFieldBytes(rec []byte) string {
	f, _, _ := cutByte(nthFieldBytes(rec, 2), ' ')
	if len(f) != 4 || f[0] != 'S' {
		return ""
	}
	return parseSubTag(f)
}

func parseSubTag(f []byte) string {
	var idx int
	switch f[1] {
	case 'C':
		idx |= 4
	case '.':
	default:
		return string(f[1:])
	}
	switch f[2] {
	case 'M':
		idx |= 2
	case '.':
	default:
		return string(f[1:])
	}
	switch f[3] {
	case 'U':
		idx |= 1
	case '.':
	default:
		return string(f[1:])
	}
	return subConsts[idx]
}

// nthFieldBytes 返回字节记录里第 n 个空格之后的全部内容（n 从 0 数），路径里可以有空格。
func nthFieldBytes(rec []byte, n int) []byte {
	for i := 0; i < n; i++ {
		j := bytes.IndexByte(rec, ' ')
		if j < 0 {
			return nil
		}
		rec = rec[j+1:]
	}
	return rec
}

// DiffContent 是一项变更的两侧内容。
type DiffContent struct {
	Old, New         []byte
	OldName, NewName string
	Binary, TooLarge bool
	Note             string // 不能显示 diff 时的说明
	Submodule        bool   // 这一项是子模块（Note 写着两个提交）
}

var errTooLarge = errors.New("too large")

// errNotRegular：工作区里这一项不是普通文件也不是符号链接（FIFO、设备、目录），不读（读 FIFO 会一直卡着）。
var errNotRegular = errors.New("not a regular file")

// LoadDiffContent 读取变更的两侧：
// 已暂存比较 HEAD 与索引，未暂存比较索引与工作区，未跟踪整个文件算新增，
// 冲突比较 HEAD 与工作区（索引里有多个版本；Code 'S' 比较两边：:2 我们的与 :3 他们的），历史里的文件比较父提交与该提交。
func LoadDiffContent(ctx context.Context, root string, ch Change) (DiffContent, error) {
	return LoadDiffContentMax(ctx, root, ch, MaxDiffBytes)
}

// LoadDiffContentMax 和 LoadDiffContent 一样，但每边最多 limit 字节（图片 diff 放宽到 8 MB）。
func LoadDiffContentMax(ctx context.Context, root string, ch Change, limit int) (DiffContent, error) {
	d := DiffContent{OldName: ch.Path, NewName: ch.Path}
	if ch.Orig != "" {
		d.OldName = ch.Orig
	}
	var err error
	if ch.Sub != "" {
		d.Note, d.Submodule = subDiffNote(ctx, root, ch)
		return d, nil
	}
	sub := func(err error) (DiffContent, error) { // 提交里的子模块：记的提交不在这个仓库里，cat-file 读不了
		if errors.Is(err, errTooLarge) {
			d.TooLarge = true
			return d, nil
		}
		if note, ok := subDiffNote(ctx, root, ch); ok {
			return DiffContent{OldName: d.OldName, NewName: d.NewName, Note: note, Submodule: true}, nil
		}
		return d, err
	}
	switch ch.Kind {
	case InCommit:
		if ch.Code != 'A' && ch.Parent != "" {
			if d.Old, err = readBlob(ctx, root, ch.Parent+":"+d.OldName, limit); err != nil {
				return sub(err)
			}
		}
		if ch.Work != "" {
			d.New, err = readWorkFile(ch.Work, ch.Path, limit)
			switch {
			case errors.Is(err, os.ErrNotExist): // 列出来之后又删了（或者本来就是删掉的）
				err = nil
			case errors.Is(err, errNotRegular):
				if note, ok := subDiffNote(ctx, root, ch); ok {
					d.Note, d.Submodule = note, true
					return d, nil
				}
			}
			break
		}
		if ch.Code != 'D' {
			if d.New, err = readBlob(ctx, root, ch.Commit+":"+ch.Path, limit); err != nil {
				return sub(err)
			}
		}
	case Untracked:
		d.New, err = readWorkFile(root, ch.Path, limit)
	case Staged:
		if ch.Code != 'A' {
			if d.Old, err = readBlob(ctx, root, "HEAD:"+d.OldName, limit); err != nil {
				break
			}
		}
		if ch.Code != 'D' {
			d.New, err = readBlob(ctx, root, ":"+ch.Path, limit)
		}
	case Conflict:
		if ch.Code == 'S' {
			err = loadStages(ctx, root, ch.Path, limit, &d)
			break
		}
		if d.Old, err = readBlob(ctx, root, "HEAD:"+ch.Path, limit); errors.Is(err, errTooLarge) {
			break
		}
		// HEAD 读不到（两边都新加的文件 HEAD 里没有）就当空的
		d.New, err = readWorkFile(root, ch.Path, limit)
		if errors.Is(err, os.ErrNotExist) { // 一边删了、一边改了，用户选了删
			err = nil
		}
	case Unstaged:
		// 没暂存的改名（git mv 之后 add -N 新名字）：暂存区里旧内容记在旧路径上，新路径那项是 add -N 的空占位
		if d.Old, err = readBlob(ctx, root, ":"+d.OldName, limit); err != nil {
			break
		}
		if ch.Code != 'D' {
			d.New, err = readWorkFile(root, ch.Path, limit)
		}
	}
	switch {
	case errors.Is(err, errTooLarge):
		d.TooLarge = true
		return d, nil
	case errors.Is(err, errNotRegular):
		if fi, statErr := os.Lstat(filepath.Join(root, ch.Path)); statErr == nil && fi.IsDir() {
			d.Note = i18n.T("这是一个未跟踪目录，git status 把它折叠成一项（展开需要 -uall）")
		} else {
			d.Note = i18n.T("工作区里这一项不是普通文件（FIFO、设备之类），不读它的内容")
		}
		return d, nil
	case err != nil:
		return d, err
	}
	if len(d.Old) > limit || len(d.New) > limit {
		d.TooLarge = true
		return d, nil
	}
	d.Binary = IsBinary(d.Old) || IsBinary(d.New)
	return d, nil
}

// loadStages 读冲突文件索引里的两边：:2 是我们的（HEAD 那边），:3 是他们的。一边没有（那边删了、或只有一边加了）
// 就留空，Note 说明——界面显示这句话，不显示一边空的 diff。
func loadStages(ctx context.Context, root, rel string, limit int, d *DiffContent) error {
	out, err := RunCtx(ctx, root, "ls-files", "-z", "-u", "--", rel)
	if err != nil {
		return err
	}
	var has [4]bool
	for _, rec := range strings.Split(string(out), "\x00") {
		// <mode> <hash> <stage>\t<path>
		if meta, _, ok := strings.Cut(rec, "\t"); ok {
			if f := strings.Fields(meta); len(f) == 3 && len(f[2]) == 1 && f[2][0] >= '1' && f[2][0] <= '3' {
				has[f[2][0]-'0'] = true
			}
		}
	}
	if has[2] {
		if d.Old, err = readBlob(ctx, root, ":2:"+rel, limit); err != nil {
			return err
		}
	}
	if has[3] {
		if d.New, err = readBlob(ctx, root, ":3:"+rel, limit); err != nil {
			return err
		}
	}
	switch {
	case has[2] && !has[3]:
		d.Note = i18n.T("他们那边删了这个文件")
	case !has[2] && has[3]:
		d.Note = i18n.T("我们这边没有这个文件")
	case !has[2] && !has[3]:
		d.Note = i18n.T("索引里已经没有这个文件的冲突了")
	}
	return nil
}

func readWorkFile(root, rel string, limit int) ([]byte, error) {
	p := filepath.Join(root, rel)
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		// git 记的是链接本身（120000）：内容是它指向哪里，不是指向的那个文件
		t, err := os.Readlink(p)
		return []byte(t), err
	case !fi.Mode().IsRegular():
		return nil, errNotRegular
	case fi.Size() > int64(limit):
		return nil, errTooLarge
	}
	// 看过是普通文件，打开前也可能被换成 FIFO / 链接：不跟链接、不阻塞地开，开了再看一次；读也最多读 limit+1
	f, err := openNoFollow(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err == nil && len(b) > limit {
		return nil, errTooLarge
	}
	return b, err
}

func IsBinary(b []byte) bool {
	if len(b) > 8000 {
		b = b[:8000]
	}
	return bytes.IndexByte(b, 0) >= 0
}
