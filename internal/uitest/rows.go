package uitest

import (
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/lsp"
)

// 列表的行和门面返回的记录：Git 栏、文件树、历史、命令面板、搜索、输出栏、命令登记表、语言服务器各自的行
// 是 app 门面返回的值。测试经这里读它们的字段，app 挪字段时只改这一处。

// --- Git 栏的行（a.Git().GitRows()）---

// GitRowKind 是 Git 栏这一行的种类（分组、变更、贮藏、工作树……）。
func GitRowKind(cr app.ChangeRow) app.RowKind { return cr.Kind }

// GitRowRepo 是 Git 栏这一行所在的仓库。
func GitRowRepo(cr app.ChangeRow) *app.Repo { return cr.Repo }

// GitRowTitle 是分组行的标题。
func GitRowTitle(cr app.ChangeRow) string { return cr.Title }

// GitRowCount 是分组行的条数。
func GitRowCount(cr app.ChangeRow) int { return cr.Count }

// GitRowChange 是变更行（贮藏里的文件、工作树的文件）的那项变更。
func GitRowChange(cr app.ChangeRow) git.Change { return cr.Change }

// GitRowWt 是工作树行（和工作树下面的文件行）的那个工作树。
func GitRowWt(cr app.ChangeRow) app.Worktree { return cr.Wt }

// --- 文件树的行（a.Tree().TreeRows() / TreeRowAt / ChosenRows）---
//
// 路径（Path）、状态码（Code）这些是 files.Row 的，直接读。

// TreeRowRepo 是文件树这一行所在的仓库。
func TreeRowRepo(row app.TreeRow) *app.Repo { return row.Repo }

// TreeRowIsRepo 是这一行是仓库根。
func TreeRowIsRepo(row app.TreeRow) bool { return row.Root }

// TreeRowSeg 是这一行的最后一段目录（合并显示的空目录链有几段）。
func TreeRowSeg(row app.TreeRow) files.Row { return row.Row }

// TreeRowNote 是说明行的文字（"读取中…"之类）；普通的文件行为空。
func TreeRowNote(row app.TreeRow) string { return row.Note }

// TreeRowIsEdit 是这一行是新建 / 重命名的输入框。
func TreeRowIsEdit(row app.TreeRow) bool { return row.Edit }

// --- 命令面板的项（PaletteItems）---

// ItemText 是命令面板这一项匹配和显示的文字。
func ItemText(it app.PaletteItem) string { return it.Text }

// ItemKind 是命令面板这一项的种类（文件、命令、符号、终端……）。
func ItemKind(it app.PaletteItem) app.PaletteKind { return it.Kind }

// ItemDetail 是命令面板这一项右边的灰字。
func ItemDetail(it app.PaletteItem) string { return it.Detail }

// --- 侧栏搜索的行（SearchRows）---

// SearchRowOpen 是搜索结果里这一个文件行展开着。
func SearchRowOpen(row app.SearchRow) bool { return row.Open }

// SearchRowFile 是搜索结果这一行是文件，不是里面的一处。
func SearchRowFile(row app.SearchRow) bool { return row.File }

// SearchRowMatch 是搜索结果这一行对着的那一处（SearchResult 的下标）。
func SearchRowMatch(row app.SearchRow) int { return row.Match }

// --- 输出栏（Output）---

// EntryTitle 是输出栏一条的标题（如 "$ git push"）。
func EntryTitle(e app.LogEntry) string { return e.Title }

// EntryText 是输出栏一条的输出。
func EntryText(e app.LogEntry) string { return e.Text }

// EntryFailed 是输出栏这一条失败了。
func EntryFailed(e app.LogEntry) bool { return e.Failed }

// LastOutput 是输出栏最后一条；空的时候是零值。
func LastOutput(a *app.App) app.LogEntry {
	out := Output(a)
	if len(out) == 0 {
		return app.LogEntry{}
	}
	return out[len(out)-1]
}

// --- 命令登记表（app.Find）---

// CmdKey 是命令生效的快捷键；0 为没有。
func CmdKey(c *app.Command) wui.Key { return c.Key }

// CmdShadowed 是命令的键被哪条命令的自定义键顶掉了；没被顶掉为空。
func CmdShadowed(c *app.Command) string { return c.Shadowed }

// CmdCustom 是命令的键在 keybindings.json 里改过。
func CmdCustom(c *app.Command) bool { return c.Custom }

// CmdLocal 是命令的键由界面元素自己接（不在窗口上登记），Run 只给命令面板。
func CmdLocal(c *app.Command) bool { return c.Local }

// CmdRunnable 是命令有 Run（命令面板能跑它）。
func CmdRunnable(c *app.Command) bool { return c.Run != nil }

// RunCmd 像命令面板那样直接跑命令的 Run（不看上下文和快捷键）。
func RunCmd(a *app.App, c *app.Command) { c.Run(a) }

// CmdGated 是命令有 Enabled 前提（不是总能用）。
func CmdGated(c *app.Command) bool { return c.Enabled != nil }

// EditorCmds 是 ID 以 prefix 开头、键盘在编辑器里才管用的命令的 ID。
func EditorCmds(prefix string) []string {
	var ids []string
	for _, c := range app.Commands {
		if c.Context == app.Editor && strings.HasPrefix(c.ID, prefix) {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// CmdEnabled 是命令的 Enabled 前提现在成立；没有前提的总成立。不看上下文和 Why（那些看 a.CanRun）。
func CmdEnabled(a *app.App, c *app.Command) bool { return c.Enabled == nil || c.Enabled(a) }

// CmdChecked 是勾选项命令 id 现在勾着。
func CmdChecked(a *app.App, id string) bool { return app.Find(id).Checked(a) }

// --- 语言服务器（a.LSP().LSPServers() / LSPStatuses()）、问题、签名帮助、重构预览 ---

// ServerState 是语言服务器这一行的状态（几个进程时取最"活"的）。
func ServerState(in langclient.LSPServerInfo) lsp.State { return in.State }

// ServerProcStates 是语言服务器每个进程的状态，按仓库排。
func ServerProcStates(in langclient.LSPServerInfo) []lsp.State {
	out := make([]lsp.State, len(in.Procs))
	for i, p := range in.Procs {
		out[i] = p.State
	}
	return out
}

// ProblemSource 是这条问题是谁报的（命令的第一个词，或语言服务器的名字）。
func ProblemSource(q problems.Problem) string { return q.Source }

// SigParam 是签名帮助里正在填的参数。
func SigParam(in langclient.SignatureInfo) string { return in.Param }

// SigDoc 是签名帮助里签名的文档。
func SigDoc(in langclient.SignatureInfo) string { return in.Doc.Text }

// RefactorShown 是重构预览里现在显示的那个文件："仓库名/仓库内路径"；没有为空。
func RefactorShown(gs []langclient.RefactorGroup) string {
	for _, g := range gs {
		for _, f := range g.Files {
			if f.Sel {
				return g.Repo + "/" + f.Rel
			}
		}
	}
	return ""
}

// RefactorFolded 是重构预览里这个仓库的那组收起了。
func RefactorFolded(g langclient.RefactorGroup) bool { return g.Folded }

// RenameBox 是当前标签光标旁开着的改名框，没开是 nil。
func RenameBox(a *app.App) *langclient.RenameAsk {
	if b := a.LSP().EditBoxOf(a.Ed().CurrentDoc()); b != nil {
		return b.Rename
	}
	return nil
}

// ActionMenu 是当前标签光标旁开着的代码操作菜单，没开是 nil。
func ActionMenu(a *app.App) *langclient.ActionAsk {
	if b := a.LSP().EditBoxOf(a.Ed().CurrentDoc()); b != nil {
		return b.Actions
	}
	return nil
}

// ActionPicked 是代码操作菜单里选中的那一项写着什么，没有为空。
func ActionPicked(a *app.App) string {
	k := ActionMenu(a)
	for _, r := range k.Rows() {
		if r.Pick == k.Sel() {
			return r.Text
		}
	}
	return ""
}
