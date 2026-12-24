package app

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是子模块：文件树里是一行（不展开），双击把它添加为工作区里的仓库（照"所有仓库同时可见"，不在树里另开一棵），
// 没初始化的双击问要不要初始化。初始化 / 更新都是用户点了以后才跑，先问（要联网的说一声）。

// subStates 是文件树要的子模块路径 → 状态（files.Tree.SetSubs），没有子模块为 nil。
func subStates(subs []git.Submodule) map[string]byte {
	if len(subs) == 0 {
		return nil
	}
	m := make(map[string]byte, len(subs))
	for _, s := range subs {
		m[s.Path] = s.State
	}
	return m
}

// subDir 校验并返回子模块 p 在仓库 r 内的规范磁盘目录路径；路径为空、绝对路径、等于仓库根、经过 .git 或越界时返回 "", false。
func subDir(r *Repo, p string) (string, bool) {
	if r == nil || r.Root == "" || p == "" {
		return "", false
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") || files.HasDotGit(p) {
		return "", false
	}
	real, rel, err := files.ConfinedPath(r.Root, filepath.FromSlash(p))
	if err != nil || rel == "" {
		return "", false
	}
	return real, true
}

// SubmoduleDir 校验并返回子模块 p 在仓库 r 内的规范磁盘目录路径（供界面等调用方使用，避免直接 filepath.Join）。
func (om OpsMod) SubmoduleDir(r *Repo, p string) (string, bool) { return subDir(r, p) }

// SubmoduleRepo 是工作区里就是子模块 p 的那个仓库（已经添加过了），没有为 nil。菜单、提示里写"跳到仓库"还是"添加为仓库"看它。
func (om OpsMod) SubmoduleRepo(r *Repo, p string) *Repo {
	if i := slices.IndexFunc(om.a.Ws.Repos, func(x *Repo) bool { return x.IsSubmodule(r, p) }); i >= 0 {
		return om.a.Ws.Repos[i]
	}
	return nil
}

// OpenSubmodule 是文件树里子模块那一行的双击 / 回车：初始化了的添加为仓库，没初始化的问要不要初始化并更新。
func (om OpsMod) OpenSubmodule(r *Repo, p string) {
	if s, ok := r.Submodule(p); ok && !s.Inited() {
		om.InitSubmodule(r, p)
		return
	}
	om.AddSubmoduleRepo(r, p)
}

// AddSubmoduleRepo 把子模块添加为工作区里的仓库，跳过去；已经在列表里的直接跳。和打开工作树一样不问：只改应用自己的仓库列表，
// 不要了从工作区移除就行。
func (om OpsMod) AddSubmoduleRepo(r *Repo, p string) {
	dir, ok := om.subReady(r, p)
	if !ok {
		return
	}
	// 加进来的仓库根是 git rev-parse 解开了符号链接的（/var → /private/var），按同一个目录比
	if i := slices.IndexFunc(om.a.Ws.Repos, func(x *Repo) bool { return git.SamePath(x.Root, dir) }); i >= 0 {
		om.a.JumpRepo(i)
		return
	}
	om.a.Repos().AddRepoDirs([]string{dir}, func(errs []string) {
		if len(errs) > 0 {
			om.a.Fail(i18n.T("添加子模块失败"), errors.New(errs[0]))
			return
		}
		if om.a.Ws.Current() != nil {
			om.a.JumpRepo(om.a.Ws.Selected)
		}
	})
}

// SubmoduleWindow 在新窗口里打开子模块（目录当工作区）。
func (om OpsMod) SubmoduleWindow(r *Repo, p string) {
	if dir, ok := om.subReady(r, p); ok {
		om.a.Space().openNewWindow(dir)
	}
}

// subReady 是能打开的子模块 p 的目录；目录跑到仓库外面、还没初始化时说一句，ok 为 false。
func (om OpsMod) subReady(r *Repo, p string) (dir string, ok bool) {
	if dir, ok = subDir(r, p); !ok {
		om.a.SayNot(files.ErrOutsideRoot.Error())
		return "", false
	}
	if s, known := r.Submodule(p); known && !s.Inited() {
		om.a.SayNot(i18n.Tf("子模块 %s 还没初始化", p))
		return "", false
	}
	return dir, true
}

// InitSubmodule 初始化并更新一个子模块（git submodule update --init -- p）：从它的地址克隆，检出父仓库记录的那次提交。先问。
func (om OpsMod) InitSubmodule(r *Repo, p string) {
	if _, ok := subDir(r, p); !ok {
		om.a.SayNot(files.ErrOutsideRoot.Error())
		return
	}
	om.a.Ask(om.a.inRepo(r, i18n.Tf("初始化并更新子模块 %s？", p)),
		i18n.T("会从 .gitmodules 里的地址克隆它（要联网，可能要一会儿），然后检出父仓库记录的那次提交。"), i18n.T("初始化并更新"), func() {
			om.RunOp(r, i18n.Tf("初始化子模块 %s", p), onPaths([]string{p}, "submodule", "update", "--init")...)
		})
}

// UpdateSubmodule 把初始化过的子模块检出到父仓库记录的提交（git submodule update -- p）。先问。
func (om OpsMod) UpdateSubmodule(r *Repo, p string) {
	if _, ok := subDir(r, p); !ok {
		om.a.SayNot(files.ErrOutsideRoot.Error())
		return
	}
	s, _ := r.Submodule(p)
	om.a.Ask(om.a.inRepo(r, i18n.Tf("把子模块 %s 更新到父仓库记录的提交？", p)),
		i18n.Tf("会在子模块里检出 %s。里面没提交的改动不会丢（挡着检出时 git 会停下），但子模块的 HEAD 会变成分离的。", git.Short(s.Head)),
		i18n.T("更新"), func() {
			om.RunOp(r, i18n.Tf("更新子模块 %s", p), onPaths([]string{p}, "submodule", "update")...)
		})
}

// InitAllSubmodules 初始化并更新全部子模块，子模块里的子模块也是（git submodule update --init --recursive）。先问。
func (om OpsMod) InitAllSubmodules(r *Repo) {
	if len(r.Extra.Subs) == 0 {
		om.a.SayNot(i18n.T("没有子模块"))
		return
	}
	om.a.Ask(om.a.inRepo(r, i18n.T("初始化并更新全部子模块？")),
		i18n.T("没初始化的会从各自的地址克隆（要联网，可能要一会儿）；全都检出父仓库记录的提交，HEAD 变成分离的，子模块里的子模块也一样。"),
		i18n.T("全部初始化并更新"), func() {
			om.RunOp(r, i18n.T("初始化并更新全部子模块"), "submodule", "update", "--init", "--recursive")
		})
}
