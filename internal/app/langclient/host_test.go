package langclient

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// fakeHost 是没有窗口的 Host：仓库就是磁盘上的目录，标签是一张表，要界面做的（提示、面板）只记下来。
// 只看这个包自己的测试用它；要整个 App 的（面板、编辑器、存盘、撤销）在 internal/app。
type fakeHost struct {
	t     testing.TB
	st    State
	set   workspace.Settings
	env   Env
	repos []*repo.Repo
	trees map[*repo.Repo]*files.Tree
	tabs  []*docs.Doc
	cur   *docs.Doc
	q     testutil.Queue
	scope core.Scope
	stop  context.CancelFunc
	probs problems.State
	said  string
	offer string // 提示上的按钮
	click func()
	clip  string // 复制了什么
	state string // 状态目录，空为不保存
}

// newHost 建一个窗口，roots 是它的仓库（名字是目录名），磁盘上有的马上读好文件列表（之后变了调 load 重读）。
// 不起语言服务器：要的测试换掉 env.LSPOptions。
func newHost(t testing.TB, roots ...string) (*fakeHost, Mod) {
	h := &fakeHost{t: t, env: NewEnv(), trees: map[*repo.Repo]*files.Tree{}, q: testutil.NewQueue()}
	h.env.LSPOptions = func() lsp.Options {
		return lsp.Options{Debounce: -1, Env: func(context.Context) ([]string, error) { return []string{"PATH=/nonexistent"}, nil }}
	}
	var ctx context.Context
	ctx, h.stop = context.WithCancel(context.Background())
	h.scope = core.Scope{Ctx: ctx, Up: h.q.Post}
	for _, root := range roots {
		r := repo.New(root)
		h.repos = append(h.repos, r)
		h.trees[r] = &files.Tree{}
		if _, err := os.Stat(root); err == nil {
			h.load(r)
		}
	}
	lm := New(h)
	t.Cleanup(func() {
		lm.LSPDetach()
		h.stop()
		if h.st.own != nil {
			h.st.own.StopAll(time.Second)
		}
	})
	return h, lm
}

// wait 跑着回到主线程的回调，等 cond 成立。
func (h *fakeHost) wait(what string, cond func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		if h.q.Drain(); cond() {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("等不到：%s", what)
		}
	}
}

// load 读 r 的文件列表（.git 以外的都算，按路径排）。
func (h *fakeHost) load(r *repo.Repo) {
	var paths []string
	err := filepath.WalkDir(r.Root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.Name() == ".git" && e.IsDir() {
			return fs.SkipDir
		}
		if !e.IsDir() {
			rel, _ := filepath.Rel(r.Root, p)
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.setPaths(r, paths)
}

// setPaths 把 r 的文件列表换成 paths。
func (h *fakeHost) setPaths(r *repo.Repo, paths []string) {
	t := h.trees[r]
	t.Paths, t.Count, t.Loaded = paths, len(paths), true
}

// open 打开 r 里的 rel，光标在开头。
func (h *fakeHost) open(r *repo.Repo, rel string) *docs.Doc {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Root, filepath.FromSlash(rel)))
	if err != nil {
		h.t.Fatal(err)
	}
	return h.add(r, rel, string(b))
}

// add 开一个内容是 src 的标签（不看磁盘）。
func (h *fakeHost) add(r *repo.Repo, rel, src string) *docs.Doc {
	d := docs.NewFile(r.Root, rel)
	d.Enc, d.Buf = textenc.UTF8, text.NewBuffer(src)
	d.Buf.SetLanguage(text.LanguageFor(d.Name()))
	h.tabs, h.cur = append(h.tabs, d), d
	return d
}

func (h *fakeHost) LSPState() *State    { return &h.st }
func (h *fakeHost) Scope() core.Scope   { return h.scope }
func (h *fakeHost) Repos() []*repo.Repo { return h.repos }
func (h *fakeHost) RepoFor(root string) *repo.Repo {
	for _, r := range h.repos {
		if r.Root == root {
			return r
		}
	}
	return nil
}
func (h *fakeHost) RepoOfPath(abs string) (*repo.Repo, string) {
	for _, r := range h.repos {
		if rel, ok := strings.CutPrefix(abs, r.Root+string(filepath.Separator)); ok {
			return r, filepath.ToSlash(rel)
		}
	}
	return nil, ""
}
func (h *fakeHost) Files(r *repo.Repo) *files.Tree { return h.trees[r] }
func (h *fakeHost) EnsureFiles(*repo.Repo)         {} // newHost 读好了

func (h *fakeHost) Settings() *workspace.Settings { return &h.set }
func (h *fakeHost) SettingsChanged()              {}
func (h *fakeHost) StateDir() string              { return h.state }
func (h *fakeHost) Env() *Env                     { return &h.env }
func (h *fakeHost) Hub() *Hub                     { return nil }

func (h *fakeHost) Say(s string)                         { h.said = s }
func (h *fakeHost) SayNot(s string)                      { h.said = s }
func (h *fakeHost) SayFailed(s string)                   { h.said = s }
func (h *fakeHost) SayMore(s string)                     { h.said += s }
func (h *fakeHost) Offer(label string, fn func())        { h.offer, h.click = label, fn }
func (h *fakeHost) Copy(s string)                        { h.clip = s }
func (h *fakeHost) Log(*repo.Repo, string, string, bool) {}
func (h *fakeHost) ShowOutput()                          {}
func (h *fakeHost) ShowPath(string) error                { return nil }
func (h *fakeHost) AllDocs() []*docs.Doc                 { return h.tabs }
func (h *fakeHost) LiveDocs() []*docs.Doc                { return h.tabs }
func (h *fakeHost) DocsOn(string) []*docs.Doc            { return nil }
func (h *fakeHost) Unsaved(string) bool                  { return false }
func (h *fakeHost) CurrentDoc() *docs.Doc                { return h.cur }
func (h *fakeHost) Live(d *docs.Doc) bool                { return slices.Contains(h.tabs, d) }
func (h *fakeHost) HasTab(d *docs.Doc) bool              { return slices.Contains(h.tabs, d) }
func (h *fakeHost) IndentOf(*docs.Doc) (int, bool)       { return 4, true }
func (h *fakeHost) OpenAt(*repo.Repo, string, docs.Jump) {}
func (h *fakeHost) OpenPath(string) *docs.Doc            { return nil }
func (h *fakeHost) JumpIn(*docs.Doc, docs.Jump)          {}
func (h *fakeHost) ShowTab(d *docs.Doc) *docs.Doc        { h.tabs = append(h.tabs, d); return d }
func (h *fakeHost) RemoveDoc(d *docs.Doc) {
	h.tabs = slices.DeleteFunc(h.tabs, func(o *docs.Doc) bool { return o == d })
}
func (h *fakeHost) WriteDoc(*docs.Doc, bool) error             { return nil }
func (h *fakeHost) ConfirmWrite(_ *docs.Doc, write func())     { write() }
func (h *fakeHost) Recorded(_, _ string, w func() error) error { return w() }
func (h *fakeHost) Refactored(string, []Refactored) error      { return nil }

func (h *fakeHost) ShowDefs(string, *docs.Doc, string, []Item, string) {}
func (h *fakeHost) AskRename(*RenameAsk, string, string)               {}
func (h *fakeHost) AskAction(*ActionAsk, string)                       {}
func (h *fakeHost) AskingAction(*ActionAsk) bool                       { return false }
func (h *fakeHost) ActionBusy(*ActionAsk, int, string)                 {}
func (h *fakeHost) ClosePalette()                                      {}
func (h *fakeHost) SymbolsChanged()                                    {}

func (h *fakeHost) FindingPlaces(*PlacesAsk)                    {}
func (h *fakeHost) ShowPlaces(*PlacesAsk, []search.Match, bool) {}
func (h *fakeHost) FindByName(*PlacesAsk)                       {}
func (h *fakeHost) PlacesStale(*PlacesAsk, string)              {}
func (h *fakeHost) MarkDecls(*PlacesAsk, []PlaceLine)           {}

func (h *fakeHost) Problems() Problems     { return h.problems() }
func (h *fakeHost) problems() problems.Mod { return problems.New(probHost{h}) }

// probHost 让真的问题模块用 fakeHost：服务器报的问题存进去、清掉，和窗口里一样。
type probHost struct{ *fakeHost }

func (h probHost) ProblemState() *problems.State                        { return &h.probs }
func (h probHost) OpenAt(*repo.Repo, string, docs.Jump, bool) *docs.Doc { return nil }
func (h probHost) JumpIn(*docs.Doc, docs.Jump, bool)                    {}
func (h probHost) LiveExtras(d *docs.Doc) []string                      { return New(h.fakeHost).LiveExtras(d) }
func (h probHost) Shell() string                                        { return "/bin/sh" }
func (h probHost) ProblemsShown() bool                                  { return false }
func (h probHost) ShowProblems(bool)                                    {}
func (h probHost) Scope(*repo.Repo) core.Scope                          { return h.scope }
func (h probHost) LintTimeout() time.Duration                           { return time.Second }

// labels 是补全列表里每项的字。
func labels(items []text.Completion) []string {
	out := make([]string, len(items))
	for i, c := range items {
		out[i] = c.Label
	}
	return out
}

// symLocs 是列表里每项的 "名字 在哪"。
func symLocs(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Text+" "+it.Loc)
	}
	return out
}
