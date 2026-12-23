package git

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
)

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
}

// ChangeAt 按仓库内路径查一条变更：同路径兼有已暂存与未暂存时优先未暂存。
func (st Status) ChangeAt(rel string) (ch Change, ok bool) {
	for i := range st.Changes {
		if c := &st.Changes[i]; c.Path == rel && (!ok || c.Kind == Unstaged) {
			ch, ok = *c, true
		}
	}
	return ch, ok
}

// ByPath 是按路径查变更的表，查到的和 ChangeAt 的一样（同路径兼有已暂存与未暂存时是未暂存的）。要查很多条路径时先建它：
// 一条条 ChangeAt 是变更数的平方，两万个单独列着的未跟踪文件时就是两秒。
func (st Status) ByPath() map[string]Change {
	m := make(map[string]Change, len(st.Changes))
	for _, c := range st.Changes {
		if _, ok := m[c.Path]; !ok || c.Kind == Unstaged {
			m[c.Path] = c
		}
	}
	return m
}

// HasDirs 是状态里有整个未跟踪的目录（Change.Dir）。
func (st Status) HasDirs() bool {
	return slices.ContainsFunc(st.Changes, func(ch Change) bool { return ch.Dir })
}

func (st Status) hasRenames() bool {
	return slices.ContainsFunc(st.Changes, func(ch Change) bool { return ch.Orig != "" })
}

// statusGroups 是分好组的改动，组的先后和 Status.Changes 一样。
type statusGroups struct{ conflicts, staged, unstaged, untracked []Change }

func (g *statusGroups) add(ch Change) {
	switch ch.Kind {
	case Conflict:
		g.conflicts = append(g.conflicts, ch)
	case Staged:
		g.staged = append(g.staged, ch)
	case Unstaged:
		g.unstaged = append(g.unstaged, ch)
	case Untracked:
		g.untracked = append(g.untracked, ch)
	}
}

// fill 把各组接起来放进 st，数好每组几个。
func (g *statusGroups) fill(st *Status) {
	st.Conflicts, st.Staged, st.Unstaged, st.Untracked = len(g.conflicts), len(g.staged), len(g.unstaged), len(g.untracked)
	st.Changes = slices.Concat(g.conflicts, g.staged, g.unstaged, g.untracked)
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

func parseStatus(out []byte) Status {
	var st Status
	var g statusGroups
	recs := bytes.Split(out, []byte{0})
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) < 2 || rec[1] != ' ' {
			continue
		}
		switch rec[0] {
		case '#':
			st.parseHeader(string(rec[2:]))
		case '?':
			st.Count++
			g.add(Change{Kind: Untracked, Path: string(rec[2:]), Code: '?', Dir: bytes.HasSuffix(rec, []byte("/"))})
		case '1':
			if f, ok := statusFields(rec, 9); ok {
				st.Count++
				g.addTracked(f, "")
			}
		case '2':
			orig := ""
			if i+1 < len(recs) { // 原路径是单独的一条
				i++
				orig = string(recs[i])
			}
			if f, ok := statusFields(rec, 10); ok {
				st.Count++
				g.addTracked(f, orig)
			}
		case 'u':
			if f, ok := statusFields(rec, unmergedFields); ok {
				st.Count++
				g.add(Change{Kind: Conflict, Path: f.path, Code: 'U', Sub: f.sub, Gone: string(f.mode) == "000000",
					OneSide: f.x != f.y || f.x == 'D'}) // 两边都有的只有 UU、AA
			}
		}
	}
	if (st.Branch == "" || st.Branch == "(detached)") && st.HeadOID != "" && st.HeadOID != "(initial)" {
		st.Branch = "(detached " + Short(st.HeadOID) + ")"
	}
	g.fill(&st)
	return st
}

// Detached 是 HEAD 没在分支上（Branch 是 "(detached 短哈希)"，分支名里不会有空格）。显示用 DetachedName。
func (st Status) Detached() bool { return strings.HasPrefix(st.Branch, "(detached ") }

// DetachedName 是没在分支上时显示的名字："分离 HEAD · 短哈希"。
func DetachedName(oid string) string { return i18n.Tf("分离 HEAD · %s", Short(oid)) }

// parseHeader 认一条 # 开头的（去掉了 "# "）。
func (st *Status) parseHeader(s string) {
	key, v, _ := strings.Cut(s, " ")
	switch key {
	case "branch.oid":
		st.HeadOID = v
	case "branch.head":
		st.Branch = v
	case "branch.ab":
		_, err := fmt.Sscanf(v, "+%d -%d", &st.Ahead, &st.Behind)
		st.HasAB = err == nil
	}
}

// trackedFields 是 1 / 2 / u 记录里要用的几样：索引、工作区两侧的状态字母，子模块那三位（见 Change.Sub），路径，
// 工作区里的文件模式（只有 u 记录的用得上，没有这个文件是 000000）。
type trackedFields struct {
	x, y      byte
	sub, path string
	mode      []byte
}

// unmergedFields 是 u 记录的字段数：u <XY> <sub> <m1> <m2> <m3> <mW> <h1> <h2> <h3> <路径>。
const unmergedFields = 11

// statusFields 拆一条 "<类型> <XY> <sub> … <路径>"，一共 n 个字段，最后的路径里可以有空格。
func statusFields(rec []byte, n int) (f trackedFields, ok bool) {
	fs := bytes.SplitN(rec, []byte(" "), n)
	if len(fs) < n || len(fs[1]) != 2 {
		return f, false
	}
	f = trackedFields{x: fs[1][0], y: fs[1][1], path: string(fs[n-1])}
	if n == unmergedFields {
		f.mode = fs[6]
	}
	if sub := fs[2]; len(sub) == 4 && sub[0] == 'S' {
		f.sub = string(sub[1:])
	}
	return f, true
}

// addTracked 放进一条 1 / 2 记录：索引、工作区哪一侧有改动就各算一项。orig 是改名 / 复制的原路径，只归改名的那一侧：
// 2 RM、2 RD 时未暂存的那项比的是索引里的新路径。
func (g *statusGroups) addTracked(f trackedFields, orig string) {
	side := func(k Kind, code byte) {
		if code == '.' {
			return
		}
		ch := Change{Kind: k, Path: f.path, Code: code, Sub: f.sub}
		if code == 'R' || code == 'C' {
			ch.Orig = orig
		}
		g.add(ch)
	}
	side(Staged, f.x)
	side(Unstaged, f.y)
}

// maxScopedPaths 是 ReadStatusPaths 最多限定几个路径，再多就整个读。
const maxScopedPaths = 8

// ReadStatusPaths 在只有 paths 这几个文件变了时（保存、文件监听）只问 git 它们的状态，拼回上一次的 prev，结果和
// ReadStatus 的一样：十万个文件的仓库里整个读一次要半秒以上，限定几个路径几十毫秒。拼出来可能不一样的情形
// （HEAD 或上游动了、有冲突或改名、未跟踪目录的折叠可能变、路径在子模块里）都整个重读。
func ReadStatusPaths(ctx context.Context, root string, prev Status, paths []string) (Status, error) {
	if !canScope(root, prev, paths) {
		return ReadStatus(ctx, root)
	}
	out, err := RunCtx(ctx, root, append([]string{"--literal-pathspecs", "status", "--porcelain=v2", "--branch", "-z", "--"}, paths...)...)
	if err != nil {
		return Status{}, err
	}
	scoped := parseStatus(out)
	if !canMerge(prev, scoped) {
		return ReadStatus(ctx, root)
	}
	return mergeStatus(prev, scoped, paths), nil
}

// canScope 是 ReadStatusPaths 能不能只问 paths。
func canScope(root string, prev Status, paths []string) bool {
	if prev.Branch == "" || prev.Conflicts != 0 || prev.hasRenames() || len(paths) == 0 || len(paths) > maxScopedPaths {
		return false
	}
	for _, p := range paths {
		if !scopablePath(p) {
			return false
		}
		// 在折叠着的未跟踪目录里：限定了路径 git 会展开它，和整个读的对不上
		for _, ch := range prev.Changes {
			if ch.Dir && pathUnder(p, strings.TrimSuffix(ch.Path, "/")) {
				return false
			}
		}
	}
	return !pathsInNestedRepo(root, paths)
}

// scopablePath 是 p 能拿来限定 git status：仓库里干净的相对路径，不在 .git 里，也不是改了会影响别的文件的
// .gitignore 那几种。
func scopablePath(p string) bool {
	if !fs.ValidPath(p) || p == "." || p[0] == '-' || strings.ContainsAny(p, "\\\r\n\x00") || filepath.VolumeName(p) != "" {
		return false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if strings.EqualFold(seg, ".git") {
			return false
		}
	}
	switch path.Base(p) {
	case ".gitignore", ".gitmodules", ".gitattributes":
		return false
	}
	return true
}

// pathsInNestedRepo 是有路径落在子模块（.gitmodules 里记的 path，含 deinit 了的）或别的嵌套仓库（带 .git 的目录）
// 本身或里面：限定到子模块里面的 pathspec 匹配不到 gitlink 那一项，局部 status 看不到子模块变脏 / 变干净，只能全量读。
func pathsInNestedRepo(root string, paths []string) bool {
	mods := submodulePaths(root)
	for _, p := range paths {
		for dir := p; dir != "."; dir = path.Dir(dir) {
			if slices.Contains(mods, dir) {
				return true
			}
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir), ".git")); err == nil {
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

// canMerge 是限定路径读出来的 scoped 能不能拼回 prev。
func canMerge(prev, scoped Status) bool {
	if scoped.HeadOID != prev.HeadOID || scoped.Branch != prev.Branch || scoped.HasAB != prev.HasAB ||
		scoped.Ahead != prev.Ahead || scoped.Behind != prev.Behind || scoped.Conflicts > 0 || scoped.hasRenames() {
		return false
	}
	// 子目录里的：整个读时可能折叠到上层的未跟踪目录，限定了路径看不出来
	var was map[string]Change // prev 按路径查的表，用到才建（一次限定路径的读可能带回上万个未跟踪文件）
	for _, ch := range scoped.Changes {
		if !strings.Contains(strings.TrimSuffix(ch.Path, "/"), "/") {
			continue
		}
		switch {
		case ch.Kind == Untracked: // 上次就单独列着的才不会折叠
			if ch.Dir {
				return false
			}
			if was == nil {
				was = prev.ByPath()
			}
			if w, ok := was[ch.Path]; !ok || w.Kind != Untracked {
				return false
			}
		case ch.Kind == Staged && (ch.Code == 'A' || ch.Code == 'D') && prev.Untracked > 0: // 目录里有没有跟踪的文件可能变了
			return false
		}
	}
	return true
}

// mergeStatus 把 prev 里 paths 底下的换成 scoped 里的。
func mergeStatus(prev, scoped Status, paths []string) Status {
	var g statusGroups
	for _, ch := range prev.Changes {
		if !slices.ContainsFunc(paths, func(p string) bool { return pathUnder(strings.TrimSuffix(ch.Path, "/"), p) }) {
			g.add(ch)
		}
	}
	for _, ch := range scoped.Changes {
		g.add(ch)
	}
	for _, cs := range [][]Change{g.staged, g.unstaged, g.untracked} {
		slices.SortFunc(cs, func(a, b Change) int { return cmp.Compare(a.Path, b.Path) })
	}
	st := Status{Branch: scoped.Branch, HeadOID: scoped.HeadOID, Ahead: scoped.Ahead, Behind: scoped.Behind, HasAB: scoped.HasAB}
	g.fill(&st)
	tracked := map[string]bool{}
	for _, ch := range slices.Concat(g.staged, g.unstaged) {
		tracked[ch.Path] = true
	}
	st.Count = len(tracked) + len(g.untracked) // git rm --cached 之后文件还在：同一个路径 git 列两行
	return st
}

// pathUnder 是仓库内斜杠路径 p 为 dir 本身或在它下面（同 files.Under，避免引入 internal/files 循环依赖）。
func pathUnder(p, dir string) bool {
	return p == dir || len(p) > len(dir) && p[len(dir)] == '/' && strings.HasPrefix(p, dir)
}

// MaxDirList 是一个未跟踪目录最多列几个文件（Status.DirFiles），多了只留前这么多、DirMore 记一下。是变量好让测试压小。
var MaxDirList = 2000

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
	recs, over, err := listZ(ctx, root, append([]string{"--literal-pathspecs", "ls-files", "--others", "--exclude-standard", "-z", "--"}, dirs...)...)
	if err != nil {
		return nil, nil, err
	}
	slices.Sort(dirs)
	files = make(map[string][]string, len(dirs))
	more = map[string]bool{}
	for _, d := range dirs {
		files[d] = []string{}
		if over { // 没列完：哪个目录少了不知道，都算还有
			more[d] = true
		}
	}
	for _, p := range recs {
		// 状态里的未跟踪目录互不包含，按字节序在 p 前面最近的那个就是它所在的目录
		i, self := slices.BinarySearch(dirs, p)
		if self || i == 0 || !strings.HasPrefix(p, dirs[i-1]) {
			continue
		}
		files[dirs[i-1]] = append(files[dirs[i-1]], p)
	}
	for d, fs := range files {
		slices.Sort(fs)
		if len(fs) > MaxDirList {
			files[d], more[d] = slices.Clone(fs[:MaxDirList]), true // 不留着整个大数组
		}
	}
	return files, more, nil
}
