package app

import (
	"time"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件在拼装层：问题模块是子包 internal/app/problems（不认识 App），probHost 把它要的（problems.Host）
// 接到这个窗口的编辑器、语言服务、工作区和布局上。

// Probs 是问题模块：检查工具和语言服务器报的问题。
func (a *App) Probs() problems.Mod { return problems.New(probHost{a}) }

// probHost 是问题模块看见的 App（problems.Host）。每次现取 a.Ws：换了工作区就是新的那份。
type probHost struct{ a *App }

func (h probHost) AllDocs() []*docs.Doc  { return h.a.Ed().AllDocs() }
func (h probHost) CurrentDoc() *docs.Doc { return h.a.Ed().CurrentDoc() }
func (h probHost) OpenAt(r *Repo, rel string, j docs.Jump, pin bool) *docs.Doc {
	return h.a.Ed().OpenAt(r, rel, j, pin)
}
func (h probHost) OpenPath(abs string) *docs.Doc                { return h.a.Ed().OpenPath(abs) }
func (h probHost) JumpIn(d *docs.Doc, j docs.Jump, same bool)   { h.a.Ed().jumpIn(d, j, same) }
func (h probHost) LiveExtras(d *docs.Doc) []string              { return h.a.LSP().LiveExtras(d) }
func (h probHost) Shell() string                                { return h.a.LSP().Shell() }
func (h probHost) ProblemState() *problems.State                { return &h.a.Ws.Probs }
func (h probHost) Repos() []*Repo                               { return h.a.Ws.Repos }
func (h probHost) RepoFor(root string) *Repo                    { return h.a.RepoFor(root) }
func (h probHost) Settings() *workspace.Settings                { return &h.a.W.Shared.Settings }
func (h probHost) Say(msg string)                               { h.a.Say(msg) }
func (h probHost) SayNot(msg string)                            { h.a.SayNot(msg) }
func (h probHost) SayFailed(msg string)                         { h.a.SayFailed(msg) }
func (h probHost) LintTimeout() time.Duration                   { return h.a.W.Proc.LintTimeout }
func (h probHost) Log(r *Repo, title, text string, failed bool) { h.a.Log(r, title, text, failed) }

// Scope 是跑检查命令的后台作用域：仓库里的文件挂在仓库上（移除就取消），仓库外的（r 为 nil）挂在工作区上：
// 换了工作区就取消，结果不会写进新工作区的问题列表。
func (h probHost) Scope(r *Repo) core.Scope {
	if r == nil {
		return wsScope(h.a)
	}
	return repoScope(h.a, r)
}

// ProblemsShown 是底栏开着、在问题页。
func (h probHost) ProblemsShown() bool {
	return h.a.W.Lay.BottomBar && h.a.W.BottomTab == BottomProblems
}

// ShowProblems 开底栏、换到问题页；false 为关掉底栏（连同最大化）。
func (h probHost) ShowProblems(on bool) {
	if on {
		h.a.W.Lay.BottomBar, h.a.W.BottomTab = true, BottomProblems
	} else {
		h.a.W.Lay.BottomBar, h.a.Ws.BottomMax = false, false
	}
	h.a.MarkDirty()
}
