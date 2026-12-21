package git

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 这个文件列仓库里的文件（git ls-files、check-ignore，只读）：文件树、搜索、文件监听用。

// LsFiles 列出已跟踪的和未被忽略的未跟踪文件（只读），去掉工作区里已经删掉的。
func LsFiles(ctx context.Context, root string) ([]string, error) {
	l, err := lsFiles(ctx, root, false)
	return l.Paths, err
}

// Listing 是 LsFilesModes 列的：Paths 同 LsFiles；Links 是其中索引里是符号链接的（mode 120000），
// Others 是其中未跟踪的（git 不记它们是什么，要知道是不是链接得自己看磁盘）。Nested 是未跟踪的嵌套仓库
// （ls-files 把它列成 "名字/"，不往里列；不在 Paths 里，路径后面不带 /）。
type Listing struct{ Paths, Links, Others, Nested []string }

// LsFilesModes 同 LsFiles，另外分出符号链接和未跟踪的（文件树给链接画标识用）；还是一个 ls-files 进程，
// 加了 -s：跟踪的那项前面是"mode 对象 阶段\t"，未跟踪的只有路径。
func LsFilesModes(ctx context.Context, root string) (Listing, error) { return lsFiles(ctx, root, true) }

// lsFiles 一条 ls-files 列全：-t 给每项标上种类，'?' 是未跟踪的，'R' 是工作区里已经删掉的（它在跟踪的里面也有一项），
// 'S' 是记着跳过工作区的（稀疏检出没检出来的，git 不说它在不在，见 skipped），别的是跟踪的。
// specs 是只问这几处（按字面），没有就是整个仓库。
func lsFiles(ctx context.Context, root string, modes bool, specs ...string) (Listing, error) {
	args := []string{"--literal-pathspecs", "ls-files", "-z", "--cached", "--others", "--deleted", "--exclude-standard", "-t"}
	if modes {
		args = append(args, "-s")
	}
	if len(specs) > 0 {
		args = append(append(args, "--"), specs...)
	}
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return Listing{}, err
	}
	var l Listing
	seen := make(map[string]bool, bytes.Count(out, []byte{0})) // 有冲突的文件每个版本一项
	gone := map[string]bool{}
	var skip, tracked, others []string
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		tag, path, _ := bytes.Cut(rec, []byte(" "))
		untracked, link := string(tag) == "?", false
		if modes && !untracked { // "模式 对象名 阶段\t路径"
			var meta []byte
			meta, path, _ = bytes.Cut(path, []byte("\t"))
			link = bytes.HasPrefix(meta, []byte("120000 "))
		}
		s := string(path) // 只拷路径那段：前面的模式和对象名不跟着留在内存里
		switch {
		case s == "":
			continue
		case string(tag) == "R":
			gone[s] = true
			continue
		case seen[s]:
			continue
		}
		seen[s] = true
		if string(tag) == "S" {
			skip = append(skip, s)
		}
		if d, ok := strings.CutSuffix(s, "/"); ok && untracked { // 未跟踪的嵌套仓库：不是文件，打不开
			l.Nested = append(l.Nested, d)
			continue
		}
		l.Paths = append(l.Paths, s)
		if untracked {
			others = append(others, s)
		} else {
			tracked = append(tracked, s)
		}
		switch {
		case link:
			l.Links = append(l.Links, s)
		}
	}
	if modes {
		l.Others = others
	}
	skipped(root, skip, gone)
	replaced(tracked, others, gone)
	if len(gone) > 0 {
		isGone := func(p string) bool { return gone[p] }
		l.Paths, l.Links = slices.DeleteFunc(l.Paths, isGone), slices.DeleteFunc(l.Links, isGone)
	}
	return l, nil
}

// replaced 把 tracked（跟踪的，git 按名字排好的）里原来所在的目录换成了 others 里同名的一个（文件、符号链接）的加进 gone。
// 换成指向另一个目录的链接时，那边有同名的文件 git 就不说它删了（它跟着链接看），可是它已经不在仓库里了：git status 报的是删了。
func replaced(tracked, others []string, gone map[string]bool) {
	for _, p := range others {
		i, _ := slices.BinarySearch(tracked, p+"/")
		for ; i < len(tracked) && strings.HasPrefix(tracked[i], p+"/"); i++ {
			gone[tracked[i]] = true
		}
	}
}

// skipped 把 paths（记着跳过工作区的，git 给的顺序：同一目录的挨着）里磁盘上没有的加进 gone。稀疏检出时多半整个目录都没有，
// 目录没了就不再看里面的每个文件；git update-index --skip-worktree 标的（本地改了不想提交）文件还在，照样要列。
func skipped(root string, paths []string, gone map[string]bool) {
	none := "\x00" // 上一个没有的目录，带着结尾的 /
	for _, p := range paths {
		if strings.HasPrefix(p, none) {
			gone[p] = true
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p))); err == nil {
			continue
		}
		gone[p] = true
		for i := range len(p) { // 最上面那层没有的目录
			if p[i] != '/' {
				continue
			}
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p[:i]))); err != nil {
				none = p[:i+1]
				break
			}
		}
	}
}

// Listed 是 specs（仓库内的文件或目录，按字面）里 LsFiles 会列出来的文件：跟踪的、没被忽略的未跟踪的，
// 一个进程（增量刷新文件树时问新出现的文件和目录用）。未跟踪的嵌套仓库列成 "名字/"。
func Listed(ctx context.Context, root string, specs []string) ([]string, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	l, err := lsFiles(ctx, root, false, specs...)
	if err != nil {
		return nil, err
	}
	paths := l.Paths
	for _, d := range l.Nested {
		paths = append(paths, d+"/")
	}
	slices.Sort(paths)
	return paths, nil
}

// CheckIgnore 是 paths（仓库内路径）里被 .gitignore 忽略的（它自己或上层目录被忽略都算；目录按磁盘上的认，
// build/ 那样的规则对得上），一个进程：git check-ignore --stdin -z --no-index（不看索引，子模块里的路径也不报错）。
// 一个都没被忽略时 git 退出码 1，不算出错。
func CheckIgnore(ctx context.Context, root string, paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	var out bytes.Buffer
	err := runPipe(ctx, root, strings.NewReader(strings.Join(paths, "\x00")+"\x00"), &out, "check-ignore", "--stdin", "-z", "--no-index")
	if answeredNo(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ig := map[string]bool{}
	for _, p := range splitZ(out.Bytes()) {
		ig[p] = true
	}
	return ig, nil
}

// LsIgnored 是被 .gitignore 忽略的未跟踪文件（只读的 ls-files --others --ignored --exclude-standard --directory）：
// 整个被忽略的目录只列它自己，名字后面带 /（node_modules/ 不往里列）。最多 MaxIgnored 项。
func LsIgnored(ctx context.Context, root string) ([]string, error) {
	paths, _, err := listZ(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	return slices.Clone(paths[:min(len(paths), MaxIgnored)]), err
}

// MaxIgnored 是 LsIgnored 最多列的项数（一个个列出来的被忽略文件太多时，再多的不显示）。
const MaxIgnored = 50000

// LsFilesIgnored 是被 .gitignore 忽略的未跟踪文件，一个个文件列出来（只读的 ls-files --others --ignored --exclude-standard，
// 不带 --directory：node_modules/ 也往里列；嵌套的仓库 git 只列 "名字/"，去掉）。搜索的"也搜被忽略的文件"用，
// 最多 MaxIgnoredFiles 个，truncated 为真时后面的没列。
func LsFilesIgnored(ctx context.Context, root string) (paths []string, truncated bool, err error) {
	paths, over, err := listZ(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, false, err
	}
	paths = slices.DeleteFunc(paths, func(p string) bool { return strings.HasSuffix(p, "/") })
	if len(paths) > MaxIgnoredFiles {
		return slices.Clone(paths[:MaxIgnoredFiles]), true, nil // 不留着整个大数组
	}
	return paths, over, nil
}

// MaxIgnoredFiles 是 LsFilesIgnored 最多列的文件数（几个 node_modules 加起来能有几十万个文件）。
const MaxIgnoredFiles = 200000

// IgnoredCtx 是 root 下被 git 忽略的目录（相对 root、斜杠分隔、不带结尾的 /），只列最上面那层（只读），最多 MaxIgnored 个。
func IgnoredCtx(ctx context.Context, root string) (map[string]bool, error) {
	paths, err := LsIgnored(ctx, root)
	if err != nil {
		return nil, err
	}
	dirs := map[string]bool{}
	for _, p := range paths {
		if d, ok := strings.CutSuffix(p, "/"); ok && d != "" {
			dirs[d] = true
		}
	}
	return dirs, nil
}
