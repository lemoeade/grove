package app

import (
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/tasks"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是任务：internal/tasks 从仓库根认出来的 npm scripts、make / just 目标、cargo / go 的常用命令（Repo.Tasks，读状态时后台扫）。
// 面板 "!"（⇧⌘B）列所有仓库的，回车在那个仓库里一个叫任务名的终端标签里跑；文件树里 package.json 这些的右键也能跑。

// MaxTreeTasks 是文件树右键 "运行 ▸" 里最多列几个任务。
const MaxTreeTasks = 30

// taskItems 是 "!"：所有仓库的任务（"仓库 · 命令"）模糊匹配 q，最近跑过的靠前（空查询时按跑的先后排在最前）。
func (tm TermMod) taskItems(q string) ([]PaletteItem, string) {
	hint := i18n.T("找 package.json 的 scripts、Makefile / justfile 的目标、cargo / go 的常用命令")
	hist := tm.a.W.Shared.TaskHistory
	rank := func(r *Repo, t tasks.Task) int {
		return slices.IndexFunc(hist, func(h workspace.TaskRun) bool { return h.Repo == r.Root && h.Cmd == t.Cmd })
	}
	pat := fuzzy.New(q)
	type hit struct {
		item  PaletteItem
		score int
		rank  int
	}
	var hs []hit
	total := 0
	for _, r := range tm.a.Ws.Repos {
		for _, t := range r.Tasks {
			total++
			text := r.Name + " · " + t.Cmd
			sc, hits, ok := pat.Match(text, len(r.Name)+len(" · "))
			if !ok {
				continue
			}
			k := rank(r, t)
			if k >= 0 {
				sc += recentBonus * (len(hist) - k) / len(hist)
			}
			hs = append(hs, hit{PaletteItem{Kind: ItemTask, Text: text, Name: len(r.Name) + len(" · "), Hits: hits, Detail: t.Source,
				Recent: k >= 0, repo: r, task: t}, sc, k})
		}
	}
	switch {
	case total == 0:
		return nil, i18n.T("这些仓库里没认出任务") + " · " + hint
	case len(hs) == 0:
		return nil, i18n.T("没有匹配的任务")
	}
	if pat.Empty() {
		slices.SortStableFunc(hs, func(x, y hit) int {
			switch {
			case x.rank >= 0 && y.rank >= 0:
				return x.rank - y.rank
			case x.rank >= 0:
				return -1
			case y.rank >= 0:
				return 1
			}
			return 0
		})
	} else {
		slices.SortStableFunc(hs, func(x, y hit) int { return y.score - x.score })
	}
	items := make([]PaletteItem, 0, min(len(hs), maxPaletteItems))
	for _, h := range hs[:min(len(hs), maxPaletteItems)] {
		items = append(items, h.item)
	}
	if q == "" {
		return items, hint
	}
	return items, ""
}

// paneShell 返回终端格 p 使用的 shell（先看终端配置，再看设置里的 Shell，最后退回 $SHELL 或常见系统 shell）。
func (tm TermMod) paneShell(p *TermPane) string {
	s := &tm.a.W.Shared.Settings
	if p != nil && p.Profile != "" {
		if pr := s.Profile(p.Profile); pr != nil && pr.Shell != "" {
			return pr.Shell
		}
	}
	if s.Shell != "" {
		return s.Shell
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	if runtime.GOOS == "windows" {
		if sh := os.Getenv("COMSPEC"); sh != "" {
			return sh
		}
		return "cmd.exe"
	}
	for _, sh := range []string{"/bin/zsh", "/bin/bash"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
}

// taskCommand 按目标终端的 shell 拼出任务要执行的命令行：有原始 Args 时按该 shell 重新安全引用参数，否则退回 t.Cmd。
func taskCommand(t tasks.Task, shell string) string {
	if len(t.Args) == 0 {
		return t.Cmd
	}
	var b strings.Builder
	b.WriteString(shellrun.QuoteFor(shell, t.Args[0]))
	for _, arg := range t.Args[1:] {
		b.WriteByte(' ')
		b.WriteString(shellrun.QuoteFor(shell, arg))
	}
	return b.String()
}

// RunTask 在仓库 r 里跑任务 t：有叫任务名、前台没在跑命令、shell 还在仓库根的终端标签就用它，不然在最后新开一个（名字是任务名）；
// 在仓库根跑，切到这个仓库、打开底栏、键盘给它，记进跑过的任务。shell 没启动的先启动、出了提示符再敲。
func (tm TermMod) RunTask(r *Repo, t tasks.Task) {
	if t.Cmd == "" && len(t.Args) == 0 {
		return
	}
	tm.selectIdleTerm(r, t.Name)
	tm.noteTask(r, t)
	var p *TermPane
	if tab := tm.CurTermTab(r); tab != nil {
		p = tab.Current()
	}
	tm.termInput(r, taskCommand(t, tm.paneShell(p)), true, false)
	tm.a.MarkDirty()
}

// noteTask 把跑过的任务记到最前面（去重，最多 workspace.MaxTaskHistory 条）。
func (tm TermMod) noteTask(r *Repo, t tasks.Task) {
	run := workspace.TaskRun{Repo: r.Root, Cmd: t.Cmd}
	rest := slices.DeleteFunc(slices.Clone(tm.a.W.Shared.TaskHistory), func(h workspace.TaskRun) bool { return h == run })
	tm.a.W.Shared.TaskHistory = append([]workspace.TaskRun{run}, rest[:min(len(rest), workspace.MaxTaskHistory-1)]...)
}

// TasksOf 是仓库 r 里从文件 rel（仓库内路径）认出来的任务，最多 MaxTreeTasks 个（文件树右键 "运行 ▸"）；
// 不在仓库根、不是认任务的文件为空。
func (tm TermMod) TasksOf(r *Repo, rel string) []tasks.Task {
	if r == nil || strings.Contains(rel, "/") {
		return nil
	}
	var out []tasks.Task
	for _, t := range r.Tasks {
		if t.Source == rel {
			out = append(out, t)
			if len(out) == MaxTreeTasks {
				break
			}
		}
	}
	return out
}
