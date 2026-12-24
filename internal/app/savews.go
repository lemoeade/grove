package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// savedWs 是"工作区另存为…"写好的：path 是哪个文件，空是取消了；same 是存回了开着的这个工作区文件。
type savedWs struct {
	path string
	same bool
}

// errWsExists 是补上扩展名以后那个名字已经有文件了：系统的面板只替用户打的那个名字问过要不要换掉。
type errWsExists struct{ path string }

func (e errWsExists) Error() string { return e.path }

// SaveWsAs 是"工作区另存为…"：把列表里现在的仓库、按现在的先后，存成一个 .code-workspace（写什么见 workspace.FileOf）。
// 存完不换工作区，提示上有"打开"；存回开着的这个文件时，加进来的、移除了的从此就写在文件里。
func (sp SpaceMod) SaveWsAs() {
	from, folder := sp.a.Ws.WsPath, sp.a.Ws.IsFolder()
	var roots []string
	for _, r := range sp.a.Ws.Repos {
		roots = append(roots, r.Root)
	}
	if from == "" || len(roots) == 0 {
		return
	}
	dir := filepath.Dir(from)
	itself := func(root string) bool { return root == from || sameFile(root, from) } // git 报的根解开了符号链接
	if folder && !slices.ContainsFunc(roots, itself) {                               // 打开的就是仓库自己时放在它旁边，不放进仓库里
		dir = from
	}
	save := sp.a.W.Host.SaveDialog
	opts := mygo.SaveDialogOptions{Parent: sp.a.W.Win, Title: i18n.T("工作区另存为"), DefaultPath: filepath.Join(dir, wsName(from)+workspace.Ext),
		ButtonLabel: i18n.T("保存"), Message: i18n.T("把列表里的仓库和它们的顺序存成一个 .code-workspace"),
		Filters: []mygo.FileFilter{{Name: i18n.T("VS Code 工作区"), Extensions: []string{strings.TrimPrefix(workspace.Ext, ".")}}}, CreateDirectories: true}
	// 不挂工作区：选好了就写，这时换了工作区也一样
	core.Go(keepScope(sp.a), func(context.Context) (savedWs, error) {
		path, err := save(opts)
		if err != nil || path == "" {
			return savedWs{}, err
		}
		if filepath.Ext(path) != workspace.Ext {
			path += workspace.Ext
			if _, err := os.Lstat(path); err == nil {
				return savedWs{}, errWsExists{path}
			}
		}
		if folder {
			return savedWs{path: path}, writeWsFile(path, roots, "")
		}
		same := path == from || sameFile(path, from)
		return savedWs{path: path, same: same}, writeWsFile(path, roots, from)
	}, func(s savedWs, err error) {
		var exists errWsExists
		switch {
		case errors.As(err, &exists):
			sp.a.SayNot(i18n.Tf("%s 已经有了，没有存。换个名字再试", files.Tilde(exists.path)))
		case err != nil:
			sp.a.Fail(i18n.T("写工作区文件失败"), err)
		case s.path == "": // 取消了
		case s.same && sp.a.Ws.WsPath == from:
			sp.adopt(roots)
			sp.a.Say(i18n.Tf("已存成工作区文件 %s", files.Tilde(s.path)))
		default:
			sp.a.Say(i18n.Tf("已存成工作区文件 %s", files.Tilde(s.path)))
			sp.a.Offer(i18n.T("打开"), func() { sp.OpenWorkspace(s.path) })
		}
	})
}

// sameFile 是 a、b 是不是磁盘上的同一个文件；有一个不在就不是。
func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// writeWsFile 把 roots 写成工作区文件 path；from 是照着抄别的内容的那个工作区文件（空、已经不在磁盘上了：只写 folders）。
func writeWsFile(path string, roots []string, from string) error {
	var old []byte
	if from != "" {
		data, err := os.ReadFile(from)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		old = data
	}
	data, err := workspace.FileOf(filepath.Dir(path), roots, old, filepath.Dir(from))
	if err != nil {
		return err
	}
	return files.WriteAtomic(path, data, 0o644)
}

// adopt 是工作区文件里现在写的就是 roots 了：列表里后来加的、移除了的都不用另外记。
func (sp SpaceMod) adopt(roots []string) {
	sp.a.Ws.WsRoots, sp.a.Ws.Added, sp.a.Ws.Hidden = roots, nil, nil
	sp.a.MarkDirty()
}
