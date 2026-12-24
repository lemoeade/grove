package git

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件列出一次提交、两个提交之间、一条贮藏改了哪些文件（git diff-tree，只读）。

// CommitFiles 列出一次提交改了哪些文件（合并提交按第一个父提交比）。
func CommitFiles(ctx context.Context, root string, c Commit) ([]Change, error) {
	parent := ""
	if len(c.Parents) > 0 {
		parent = c.Parents[0]
	}
	return diffTreeFiles(ctx, root, parent, c.Hash)
}

// DiffFiles 列出提交 from → to 改了哪些文件（只读），给"比较两个提交"用：Commit 是 to、Parent 是 from，Range 为真。
func DiffFiles(ctx context.Context, root, from, to string) ([]Change, error) {
	fs, err := diffTreeFiles(ctx, root, from, to)
	for i := range fs {
		fs[i].Range = true
	}
	return fs, err
}

// StashFiles 列出一条贮藏改了哪些文件（只读）：和它的第一个父提交（贮藏时的 HEAD）比；
// 有第三个父提交（stash -u / -a 存下的未跟踪文件，是个没有父提交的提交）时，那些文件当新加的接在后面，
// Commit 是那个提交。
func StashFiles(ctx context.Context, root string, s Stash) ([]Change, error) {
	out, err := RunCtx(ctx, root, "log", "-1", "--format=%P", "--end-of-options", s.Hash, "--")
	if err != nil {
		return nil, err
	}
	ps := strings.Fields(string(out))
	if len(ps) == 0 {
		return nil, fmt.Errorf(i18n.T("%s 没有父提交"), s.Ref)
	}
	files, err := diffTreeFiles(ctx, root, ps[0], s.Hash)
	if err != nil {
		return nil, err
	}
	if len(ps) > 2 {
		untracked, err := diffTreeFiles(ctx, root, "", ps[2])
		if err != nil {
			return nil, err
		}
		files = append(files, untracked...)
	}
	return files, nil
}

// StashPeek 是一条贮藏里有什么：几个文件，和前两个的文件名（不带目录）。
type StashPeek struct {
	N     int
	Names []string
}

// PeekStashes 一条命令看完 ss 每条里有什么（只读），键是贮藏的提交；连没跟踪的文件，改名的算新名字。
func PeekStashes(ctx context.Context, root string, ss []Stash) (map[string]StashPeek, error) {
	if len(ss) == 0 {
		return nil, nil
	}
	args := []string{"log", "--no-walk=unsorted", "-m", "--first-parent", "--root", "--name-only", "-M", "-z", "--format=%x01%H", "--end-of-options"}
	of := map[string]string{} // 提交 → 是哪条贮藏的
	out := make(map[string]StashPeek, len(ss))
	for _, s := range ss {
		out[s.Hash] = StashPeek{}
		for _, h := range []string{s.Hash, s.New} {
			if h != "" {
				of[h] = s.Hash
				args = append(args, h)
			}
		}
	}
	raw, err := RunCtx(ctx, root, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	at := ""
	for _, rec := range splitZ(raw) { // "\x01提交"，有文件的接着是 "\n文件"、"文件"…
		if h, ok := strings.CutPrefix(rec, "\x01"); ok && of[h] != "" {
			at = of[h]
			continue
		}
		name := strings.TrimPrefix(rec, "\n")
		if name == "" || at == "" {
			continue
		}
		p := out[at]
		if p.N++; len(p.Names) < 2 {
			p.Names = append(p.Names, path.Base(name))
		}
		out[at] = p
	}
	return out, nil
}

// diffTreeFiles 列出 from → to 改了哪些文件（只读），from 空是和空树比（--root）；
// 一次 diff-tree -r -z -M --raw --numstat 同时拿到状态和行数，避免重命名检测 -M 跑两遍。
func diffTreeFiles(ctx context.Context, root, from, to string) ([]Change, error) {
	args := []string{"diff-tree", "-r", "-z", "-M", "--no-commit-id", "--raw", "--numstat"}
	if from == "" {
		args = append(args, "--root", "--end-of-options", to, "--")
	} else {
		args = append(args, "--end-of-options", from, to, "--")
	}
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	return parseDiffTree(out, from, to), nil
}

// linkMode 是子模块那一项的模式：树里记的是另一个仓库的一次提交。
const linkMode = "160000"

// parseDiffTree 解析 diff-tree -z --raw --numstat 的输出：先是每个文件一条状态，再是每个文件一条行数。
func parseDiffTree(out []byte, from, to string) []Change {
	recs := bytes.Split(out, []byte{0})
	next := func() (s string) {
		if len(recs) > 0 {
			s, recs = string(recs[0]), recs[1:]
		}
		return s
	}
	var files []Change
	at := map[string]int{} // 路径 → 在 files 里第几个
	for len(recs) > 0 {
		rec := next()
		if strings.HasPrefix(rec, ":") { // ":旧模式 新模式 旧对象 新对象 状态"，下一条是路径；改名 / 复制是旧、新两条
			f := strings.Fields(rec)
			if len(f) < 5 {
				continue
			}
			ch := Change{Kind: InCommit, Code: f[4][0], Path: next(), Commit: to, Parent: from}
			if ch.Code == 'R' || ch.Code == 'C' {
				ch.Orig, ch.Path = ch.Path, next()
			}
			mode := f[1]
			if ch.Code == 'D' { // 删掉的看原来是什么
				mode = f[0][1:]
			}
			if mode == linkMode {
				ch.Sub = "..."
			}
			at[ch.Path] = len(files)
			files = append(files, ch)
			continue
		}
		f := strings.SplitN(rec, "\t", 3) // "加\t删\t路径"；改名 / 复制时路径那格是空的，后面跟旧、新两条
		if len(f) < 3 {
			continue
		}
		name := f[2]
		if name == "" {
			next()
			name = next()
		}
		i, ok := at[name]
		if !ok {
			continue
		}
		if f[0] == "-" && f[1] == "-" {
			files[i].Binary = true
			continue
		}
		files[i].Add, _ = strconv.Atoi(f[0])
		files[i].Del, _ = strconv.Atoi(f[1])
	}
	return files
}
