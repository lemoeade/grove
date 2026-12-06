// Package problems 是问题模块：检查命令（go vet、tsc、eslint……，problems.go）和语言服务器（lsp.go）报的问题，
// 按 仓库 + 语言 存在工作区上（State），列进底栏的“问题”页、交给编辑器画波浪线。
//
// 它原来是 internal/app 的一个模块，现在是 app 下面的包：不认识 App、Window、Workspace，也不认识 ui，要的东西
// 都经过 Host（internal/app 的 probHost 实现：编辑器、语言服务、工作区、窗口布局）。internal/app 从 App.Probs()
// 拿 Mod，ui 照旧调它的方法。
package problems

import (
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// Host 是问题模块从 internal/app 要的全部，按用途分成四组。
type Host interface {
	Editors
	Servers
	Space
	Runner
}

// Editors 是编辑器那边：开着的标签、开到某一行。
type Editors interface {
	AllDocs() []*docs.Doc
	OpenAt(r *repo.Repo, rel string, j docs.Jump, pin bool) *docs.Doc
	OpenPath(abs string) *docs.Doc
	JumpIn(d *docs.Doc, j docs.Jump, same bool)
}

// Servers 是语言服务那边：d 接上了哪些附加的语言服务器（LintByLSP），以及跑检查命令用的 login shell。
type Servers interface {
	LiveExtras(d *docs.Doc) []string
	Shell() string
}

// Space 是工作区和窗口：问题存在哪、仓库列表、设置、提示，以及底栏是不是开在问题页。
type Space interface {
	ProblemState() *State // 现在这个工作区的（换了工作区就是新的那份）
	Repos() []*repo.Repo
	RepoFor(root string) *repo.Repo
	Settings() *workspace.Settings
	Toast(msg string)
	ProblemsShown() bool
	ShowProblems(on bool) // 开底栏、换到问题页；false 为关掉底栏（连同最大化）
}

// Runner 是跑检查命令要的：后台作用域（r 为 nil 是仓库外的文件：换工作区取消）、超时和记进输出栏。
type Runner interface {
	Scope(r *repo.Repo) core.Scope
	LintTimeout() time.Duration
	Log(r *repo.Repo, title, text string, failed bool)
}

// Mod 是问题模块的门面：从 App.Probs() 拿（零值不能用）。
type Mod struct{ h Host }

// New 是用 h 的问题模块。
func New(h Host) Mod { return Mod{h} }

// SetLint 换掉仓库 root（仓库外的为空）语言 lang 这一份检查命令报的问题，像那条命令刚跑完；ps 的 Root、Rel 由调用方填。
// internal/app 的测试用它摆场景（检查命令和语言服务器报重了、接上服务器后旧的丢掉）。
func (m Mod) SetLint(root, lang string, ps []Problem) {
	p := m.h.ProblemState()
	set := lintSet{root, lang}
	abs := map[string]bool{}
	p.delSet(set, abs)
	if len(ps) > 0 {
		byRel := map[string][]Problem{}
		for _, q := range ps {
			abs[q.Abs()] = true
			byRel[q.Rel] = append(byRel[q.Rel], q)
		}
		for rel, qs := range byRel {
			p.putFile(set, rel, qs)
		}
	}
	m.touchProblems(abs)
}

// LintSet 是仓库 root 语言 lang 这一份检查命令报的问题（没去重、没排）。
func (m Mod) LintSet(root, lang string) []Problem {
	p := m.h.ProblemState()
	set := lintSet{root, lang}
	n := p.setCounts[set]
	if n == 0 {
		return nil
	}
	out := make([]Problem, 0, n)
	for _, qs := range p.byFile[set] {
		out = append(out, qs...)
	}
	return out
}

// ReleaseBuf 丢掉缓冲区 buf 记着的问题锚点（标签关闭时由 lspRelease 调用，避免悬挂引用缓冲区的历史快照）。
func (m Mod) ReleaseBuf(buf *text.Buffer) {
	if buf == nil {
		return
	}
	delete(m.h.ProblemState().anchors, buf)
}
