package uitest

import (
	"errors"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/graph"
	"github.com/lemoeade/grove/internal/history"
)

// --- 仓库历史（app.History，app.HistOf(r) 拿）：读到的提交、选中、展开的提交和它的文件 ---

// Commits 是历史里读到的提交，新的在前。
func Commits(h *app.History) []git.Commit { return h.Commits }

// HistLoaded 是历史读过一次了。
func HistLoaded(h *app.History) bool { return h.Loaded }

// HistLoading 是历史正在读。
func HistLoading(h *app.History) bool { return h.Loading }

// HistReady 是历史读完了、没在重读。
func HistReady(h *app.History) bool { return h.Loaded && !h.Loading }

// HistDone 是已经读到了最早的提交。
func HistDone(h *app.History) bool { return h.Done }

// HistErr 是上一次读历史的错。
func HistErr(h *app.History) error { return h.Err }

// HistPath 是文件历史在看哪个文件（"" 没在看）。
func HistPath(h *app.History) string { return h.Path }

// HistSel 是历史列表里选中的行，零值为没有。
func HistSel(h *app.History) app.HistKey { return h.Sel }

// HistRow 是一行的键拆开的几样：什么行、哪个仓库（路径模式的本地历史没有）、提交、文件。
func HistRow(k app.HistKey) (kind app.HistKind, r *app.Repo, hash, path string) {
	return k.Kind, k.Repo, k.Hash, k.Path
}

// HistSubject 是提交行 k 的标题；不是提交行、提交不在历史里了是空的。
func HistSubject(k app.HistKey) string {
	if k.Kind != app.HistCommit {
		return ""
	}
	h := app.HistOf(k.Repo)
	if i := h.IndexOf(k.Hash); i >= 0 {
		return Commits(h)[i].Subject
	}
	return ""
}

// SetHistSel 选中历史列表里的行 k（直接改状态，不走点击）。
func SetHistSel(h *app.History, k app.HistKey) { h.Sel = k }

// CommitRow 是仓库 r 的历史里第 i 个提交那一行。
func CommitRow(r *app.Repo, i int) app.HistKey {
	return app.HistKey{Kind: app.HistCommit, Repo: r, Hash: app.HistOf(r).Commits[i].Hash}
}

// Graph 是提交图的每一行（和 Commits 一一对应；筛选时为空）；GraphW 是最宽的一行用到几条泳道。
func Graph(h *app.History) []graph.Row { return h.Graph }

// GraphW 见 Graph。
func GraphW(h *app.History) int { return h.GraphW }

// CompareFrom 是"标记为比较起点"标的提交，nil 为没标。
func CompareFrom(h *app.History) *git.Commit { return h.CompareFrom }

// HistCompare 是正在比较的两个提交，nil 为没在比较。
func HistCompare(h *app.History) *app.Compare { return h.Compare }

// LocalEntries 是文件历史混排进来的本地历史，旧的在前。
func LocalEntries(h *app.History) []history.Entry { return h.Local }

// OpenCommits 是历史里展开着的提交（哈希 → true）。
func OpenCommits(h *app.History) map[string]bool { return h.Exp.Open }

// CommitFiles 是读过的提交 hash 改的文件，没读过为 nil。
func CommitFiles(h *app.History, hash string) []git.Change {
	fs, _ := h.FilesOf(hash)
	return fs
}

// CommitsRead 是有提交展开着，它们的文件都读好了。
func CommitsRead(h *app.History) bool {
	for hash := range h.Exp.Open {
		if _, ok := h.FilesOf(hash); !ok {
			return false
		}
	}
	return len(h.Exp.Open) > 0
}

// CompareLoading 是比较段还在读两个提交之间改了的文件。
func CompareLoading(h *app.History) bool { return h.Compare != nil && h.Compare.Loading }

// CompareOpen 是比较段的文件行展开着。
func CompareOpen(h *app.History) bool { return h.Compare != nil && h.Compare.Open }

// HistAtKind 是仓库 r 的历史现在看的是什么（自己的分支、别的分支、标签、工作树……）。
func HistAtKind(r *app.Repo) app.RefKind { return app.HistOf(r).At.Kind }

// HistAtPath 是仓库 r 的历史在看的那个工作树的目录；不在看工作树为空。
func HistAtPath(r *app.Repo) string { return app.HistOf(r).At.Path }

// FailHist 让历史像刚读失败那样（git 说了 msg）。
func FailHist(h *app.History, msg string) { h.Err = errors.New(msg) }
