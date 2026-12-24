package app

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/globs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是 files.exclude：三处的模式并在一起——.code-workspace 的 settings、每个仓库的 .vscode/settings.json、
// 设置"文件树"页的"隐藏的文件"——按 VS Code 的规则从仓库根算起（globs.MatchRoot：不带 **/ 的只从根起，目录合了底下整棵都藏）。
// LoadFiles 在 Files.Done 之前去掉，增量刷新加进来的也去掉，所以文件树、⌘P、全文搜索、# 都看不到；Git 栏的改动照常列。

// excludeBase 是这个窗口里每个仓库都用的模式：工作区文件的加上设置里的。
func (tr TreeMod) excludeBase() []string {
	return slices.Concat(tr.st().wsExclude, globs.Split(tr.a.W.Shared.Settings.Exclude))
}

// repoExclude 读仓库 root 的 .vscode/settings.json（读不了、写坏了当没有），并上 base，编成一组规则；
// key 是排好序、去了重的模式，比较规则变了没有。会碰磁盘，在后台调。
func repoExclude(root string, base []string) (globs.Set, string) {
	fs, _ := workspace.LoadFolderSettings(root)
	pats := slices.Concat(base, fs.Exclude)
	for i := range pats {
		pats[i] = strings.TrimSpace(pats[i])
	}
	pats = slices.DeleteFunc(pats, func(p string) bool { return p == "" })
	slices.Sort(pats)
	pats = slices.Compact(pats)
	set, _ := globs.CompileList(pats)
	return set, strings.Join(pats, "\x00")
}

// loadWsSettings 读工作区文件的 settings（打开的是文件夹、读不了的当没有）；改了返回 true。
func (tr TreeMod) loadWsSettings() bool {
	info, err := os.Stat(tr.a.Ws.WsPath)
	if tr.a.Ws.WsPath == "" || err != nil || info.IsDir() {
		changed := tr.st().wsExclude != nil
		tr.st().wsExclude, tr.st().wsMod = nil, time.Time{}
		return changed
	}
	if info.ModTime().Equal(tr.st().wsMod) {
		return false
	}
	tr.st().wsMod = info.ModTime()
	s, _ := workspace.LoadSettings(tr.a.Ws.WsPath)
	if slices.Equal(s.Exclude, tr.st().wsExclude) {
		return false
	}
	tr.st().wsExclude = s.Exclude
	return true
}

// checkWsSettings 看一眼工作区文件改了没有（它多半不在哪个仓库里，没有监听）：切回窗口、⌘R 时调，files.exclude 变了就重读文件树。
func (tr TreeMod) checkWsSettings() {
	if tr.loadWsSettings() {
		tr.reloadAllFiles()
	}
}

// reloadExclude 是设置改了：“隐藏的文件”变了的话停手 ExcludeDelay 之后重读文件树。
func (tr TreeMod) reloadExclude() {
	if tr.st().excludeOn == tr.a.W.Shared.Settings.Exclude {
		return
	}
	tr.st().excludeWait.kick(tr.a.W.Update, tr.a.W.Proc.ExcludeDelay, func() {
		if tr.st().excludeOn != tr.a.W.Shared.Settings.Exclude {
			tr.st().excludeOn = tr.a.W.Shared.Settings.Exclude
			tr.reloadAllFiles()
		}
	})
}

// reloadAllFiles 重读所有读过（或正在读）的仓库的文件列表。
func (tr TreeMod) reloadAllFiles() {
	for _, r := range tr.a.Ws.Repos {
		if FilesOf(r).Loaded || FilesOf(r).Loading {
			tr.LoadFiles(r)
		}
	}
}

// RepoTip 是文件树仓库行的悬停提示：是不是链接的工作树（行窄时标签不画），按 files.exclude 藏了几个；都没有为空。
func (tr TreeMod) RepoTip(r *Repo) string {
	var lines []string
	if r.Wt.Linked {
		lines = append(lines, LinkedTip(r))
	}
	if n := TreeOf(r).Excluded; n > 0 {
		lines = append(lines, i18n.Tn("按 files.exclude 藏了 %d 个", n))
	}
	return strings.Join(lines, "\n")
}

// LinkedTip 说链接的工作树 r 的主仓库在哪。
func LinkedTip(r *Repo) string {
	if r.Wt.MainRoot != "" {
		return i18n.Tf("主仓库 %s", files.Tilde(r.Wt.MainRoot))
	}
	return i18n.T("这是一个链接的工作树")
}

// touchesSettings 是这次增量刷新要看的地方里有 .vscode/settings.json。
func touchesSettings(h repo.FileHints) bool {
	const p = ".vscode/settings.json"
	return slices.Contains(h.Files, p) || slices.ContainsFunc(h.Dirs, func(d string) bool { return files.Under(p, d) })
}
