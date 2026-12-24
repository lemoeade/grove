package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是移除工作树时子模块的那部分（只读）。工作树里初始化了的子模块有一份自己的仓库，在 .git/worktrees/<名字>/modules
// 下面（老式的就是子模块目录里的 .git），和主仓库里的那份不共用。git 见到它就不肯移除，干净的也不肯；加了 --force
// 又什么都不看，连这份仓库一起删：里面没推送的提交、贮藏就没了，在外面 git status 看不出来。所以要自己先一个个看过。

// SubLoss 是移除工作树时，一个子模块里跟着没的东西。
type SubLoss struct {
	Path    string // 在工作树里的路径；不在那里了的（deinit 了、换到了没有它的提交）是它的名字
	Dirty   int    // 几处没提交的改动，未跟踪的也算（一个目录算一处）；没初始化的，是目录里有几样东西
	Commits int    // 几个提交不在远程分支上，主仓库的那份里也没有
	Stashes int
}

// Any 是有东西会没。
func (l SubLoss) Any() bool { return l.Dirty+l.Commits+l.Stashes > 0 }

// wtSub 是工作树里的一个子模块，和看到它是什么样。
type wtSub struct {
	path string // 同 SubLoss.Path
	work string // 检出在哪个目录，没有检出是空的
	dir  string // 自己的仓库，没有初始化是空的
	twin string // 主仓库里的那份该在哪（不一定有）；老式的没有，是空的
	own  bool   // 仓库在工作树里面，跟着一起删；不是的（那里是别处仓库的一个工作树）只看改动

	stray   int    // 没有初始化，目录里却有的东西
	head    string // 还没有提交是空的
	refs    string // 一行一个 "<哈希> <全名>"
	stashes int
	status  []byte // git status，没有初始化的是目录里有的名字
}

// subFinder 找一个工作树里的子模块，嵌套的也找。
type subFinder struct {
	ctx            context.Context
	top            string // 工作树
	gitDir, common string // 它的 git 目录、公共目录
	seen           map[string]bool
	subs           []*wtSub
}

// findSubs 找工作树 wt 里的子模块。force 是里面有子模块自己的仓库：git 要 --force 才肯移除（出错时也说）。
func findSubs(ctx context.Context, wt string) (subs []*wtSub, force bool, err error) {
	gitDir, common, err := GitDirsCtx(ctx, wt)
	if err != nil {
		return nil, false, err
	}
	f := &subFinder{ctx: ctx, top: wt, gitDir: gitDir, common: common, seen: map[string]bool{}}
	_, statErr := os.Stat(filepath.Join(gitDir, "modules")) // git 只看有没有这个目录，空的也算
	err = f.in(gitDir, wt, "")
	return f.subs, statErr == nil || slices.ContainsFunc(f.subs, func(s *wtSub) bool { return s.dir != "" }), err
}

// in 找一个仓库里的：先是暂存区里登记着的，再是 modules 下面剩下的。
func (f *subFinder) in(gitDir, work, at string) error {
	if work != "" {
		links, err := gitLinks(f.ctx, work)
		if err != nil {
			return err
		}
		for _, p := range links {
			if err := f.link(filepath.Join(work, filepath.FromSlash(p)), path.Join(at, p)); err != nil {
				return err
			}
		}
	}
	return f.modules(filepath.Join(gitDir, "modules"), at)
}

// link 看暂存区里登记的一个子模块，它在 work。
func (f *subFinder) link(work, at string) error {
	switch _, err := os.Lstat(filepath.Join(work, ".git")); {
	case errors.Is(err, syscall.ENOTDIR): // 换成了一个文件，git status 会说
		return nil
	case errors.Is(err, fs.ErrNotExist):
		es, err := os.ReadDir(work)
		es = slices.DeleteFunc(es, func(e fs.DirEntry) bool { return e.Name() == ".DS_Store" })
		if len(es) == 0 {
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
			return err
		}
		s := &wtSub{path: at, stray: len(es)}
		for _, e := range es {
			s.status = append(append(s.status, e.Name()...), 0)
		}
		f.subs = append(f.subs, s)
		return nil
	case err != nil:
		return err
	}
	dir, _, ok := gitDirsOnDisk(work)
	s := &wtSub{path: at, work: work, dir: dir}
	if !ok { // 不问 git：.git 坏了时它会往上找，找到外面的仓库去
		s.dir = filepath.Join(work, ".git")
		f.subs = append(f.subs, s)
		return fmt.Errorf(i18n.T("读不了子模块 %s 的仓库"), at)
	}
	return f.add(s)
}

// modules 找目录 dir 下面还没找到的子模块仓库。名字里可以有斜杠，就有几层目录。
func (f *subFinder) modules(dir, at string) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return err
	}
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		sub, name := filepath.Join(dir, e.Name()), path.Join(at, e.Name())
		_, headErr := os.Stat(filepath.Join(sub, "HEAD"))
		_, objErr := os.Stat(filepath.Join(sub, "objects"))
		switch {
		case headErr == nil && objErr == nil:
			err = f.add(&wtSub{path: name, dir: RealPath(sub)})
		case headErr == nil || objErr == nil:
			err = fmt.Errorf(i18n.T("读不了子模块 %s 的仓库"), name)
		default:
			err = f.modules(sub, name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (f *subFinder) add(s *wtSub) error {
	if f.seen[s.dir] {
		return nil
	}
	f.seen[s.dir] = true
	if rel := Under(f.gitDir, s.dir); rel != "" {
		s.own, s.twin = true, filepath.Join(f.common, filepath.FromSlash(rel))
	} else {
		s.own = Under(f.top, s.dir) != ""
	}
	f.subs = append(f.subs, s)
	return f.in(s.dir, s.work, s.path)
}

// gitLinks 是仓库 root 的暂存区里登记的子模块（路径相对 root）。
func gitLinks(ctx context.Context, root string) ([]string, error) {
	var w linkWriter
	err := runTo(ctx, root, &w, "ls-files", "-s", "-z")
	return slices.Compact(w.links), err // 有冲突的一个路径有几条，挨着
}

// linkWriter 从 ls-files -s -z 的输出里只留下子模块：别的文件可能有几十万个，不攒着。
type linkWriter struct {
	rest  []byte // 还没收全的那一条
	links []string
}

func (w *linkWriter) Write(p []byte) (int, error) {
	n := len(p)
	for {
		rec, after, ok := bytes.Cut(p, []byte{0})
		w.rest = append(w.rest, rec...)
		if !ok {
			return n, nil
		}
		if mode, file, _ := bytes.Cut(w.rest, []byte{'\t'}); bytes.HasPrefix(mode, []byte(linkMode+" ")) {
			w.links = append(w.links, string(file))
		}
		w.rest, p = w.rest[:0], after
	}
}

func (w *linkWriter) Reset() { *w = linkWriter{} }

// bareGit 在子模块自己的仓库 dir 里跑一条只读命令。它的配置里写着工作目录在哪，那里没了的话 git 不肯跑，所以盖掉。
func bareGit(ctx context.Context, dir string, in []byte, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := runPipe(ctx, dir, in, &out, append([]string{"--git-dir=.", "--work-tree=."}, args...)...)
	return out.Bytes(), err
}

// readTips 读仓库 dir 的 HEAD（还没有提交是空的）和全部引用。
func readTips(ctx context.Context, dir string) (head, refs string, err error) {
	out, err := bareGit(ctx, dir, nil, "rev-parse", "-q", "--verify", "HEAD")
	if err != nil && !answeredNo(err) {
		return "", "", err
	}
	all, err := bareGit(ctx, dir, nil, "for-each-ref", "--format=%(objectname) %(refname)")
	return strings.TrimSpace(string(out)), string(all), err
}

const stashRef = "refs/stash"

// read 看它现在是什么样。
func (s *wtSub) read(ctx context.Context) (err error) {
	if s.work != "" {
		if s.status, err = RunCtx(ctx, s.work, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=dirty", "-z"); err != nil {
			return err
		}
	}
	if !s.own {
		return nil
	}
	if s.head, s.refs, err = readTips(ctx, s.dir); err != nil {
		return err
	}
	for _, ref := range tips(s.refs) {
		if ref.name == stashRef {
			out, err := bareGit(ctx, s.dir, nil, "rev-list", "-g", "--count", stashRef, "--")
			if err != nil {
				return err
			}
			if s.stashes, err = strconv.Atoi(strings.TrimSpace(string(out))); err != nil {
				return err
			}
			s.stashes = max(s.stashes, 1) // 没有 reflog 时也有一个
		}
	}
	return nil
}

type tip struct{ hash, name string }

func tips(refs string) (ts []tip) {
	for line := range strings.Lines(refs) {
		if hash, name, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			ts = append(ts, tip{hash, name})
		}
	}
	return ts
}

// loss 是看到的这个样子（read 过了）里会没的东西。
func (s *wtSub) loss(ctx context.Context) (l SubLoss, err error) {
	l = SubLoss{Path: s.path, Dirty: s.stray, Stashes: s.stashes}
	if s.work != "" && len(s.status) > 0 {
		fs, err := readDirty(ctx, s.work, "--untracked-files=normal", "--ignore-submodules=dirty")
		if err != nil {
			return l, err
		}
		l.Dirty = len(fs)
	}
	if s.own {
		l.Commits, err = s.commits(ctx)
	}
	return l, err
}

// commits 数只在这份仓库里的提交：从 HEAD、分支、标签走得到，从远程分支、最近一次从远程取回的、主仓库的那份走不到。
// 后两样是给浅克隆、检出着标签的：它们检出的提交多半不在哪个远程分支上，可是没有丢。
func (s *wtSub) commits(ctx context.Context) (int, error) {
	var here, kept []string
	if s.head != "" {
		here = append(here, s.head)
	}
	for _, ref := range tips(s.refs) {
		switch {
		case strings.HasPrefix(ref.name, "refs/remotes/"):
			kept = append(kept, ref.hash)
		case ref.name != stashRef:
			here = append(here, ref.hash)
		}
	}
	if len(here) == 0 {
		return 0, nil
	}
	kept = append(kept, fetched(s.dir)...)
	if s.twin != "" {
		if _, err := os.Stat(filepath.Join(s.twin, "HEAD")); err == nil {
			head, refs, err := readTips(ctx, s.twin)
			if err != nil {
				return 0, err
			}
			if head != "" {
				kept = append(kept, head)
			}
			for _, ref := range tips(refs) {
				kept = append(kept, ref.hash)
			}
		}
	}
	var in bytes.Buffer // 引用可能有几千个，从标准输入给
	for _, h := range here {
		fmt.Fprintln(&in, h)
	}
	for _, h := range kept {
		fmt.Fprintln(&in, "^"+h)
	}
	out, err := bareGit(ctx, s.dir, in.Bytes(), "rev-list", "--count", "--ignore-missing", "--stdin") // 主仓库那份里的，这里不一定有
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// fetched 是仓库 dir 最近一次从远程取回的提交（FETCH_HEAD）。从自己取的（git pull . 分支）不算。
func fetched(dir string) (hashes []string) {
	b, _ := os.ReadFile(filepath.Join(dir, "FETCH_HEAD")) // 没有就是没取过
	for line := range strings.Lines(string(b)) {
		// "<哈希>\t[not-for-merge]\tbranch 'main' of <地址>"，取的是 HEAD 时最后一段只有地址
		f := strings.SplitN(strings.TrimRight(line, "\r\n"), "\t", 3)
		if len(f) == 3 && strings.Trim(f[0], "0123456789abcdef") == "" && f[2] != "." && !strings.HasSuffix(f[2], " of .") {
			hashes = append(hashes, f[0])
		}
	}
	return hashes
}

// eachSub 对每个子模块同时做一件事，返回第一个错误。
func eachSub(subs []*wtSub, do func(i int, s *wtSub) error) error {
	errs := make([]error, len(subs))
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, s := range subs {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := do(i, s); err != nil {
				errs[i] = fmt.Errorf("%s: %w", s.path, err)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
