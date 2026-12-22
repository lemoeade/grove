package problems

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

type fakeHost struct {
	repo  *repo.Repo
	shell string
	set   workspace.Settings
	st    State
	logs  []string
	said  string
	uiCh  chan func()
}

func (f *fakeHost) Settings() *workspace.Settings { return &f.set }
func (f *fakeHost) ProblemState() *State          { return &f.st }
func (f *fakeHost) Repos() []*repo.Repo           { return []*repo.Repo{f.repo} }
func (f *fakeHost) RepoFor(root string) *repo.Repo {
	if f.repo != nil && f.repo.Root == root {
		return f.repo
	}
	return nil
}
func (f *fakeHost) AllDocs() []*docs.Doc                                 { return nil }
func (f *fakeHost) CurrentDoc() *docs.Doc                                { return nil }
func (f *fakeHost) OpenAt(*repo.Repo, string, docs.Jump, bool) *docs.Doc { return nil }
func (f *fakeHost) OpenPath(string) *docs.Doc                            { return nil }
func (f *fakeHost) JumpIn(*docs.Doc, docs.Jump, bool)                    {}
func (f *fakeHost) ProblemsShown() bool                                  { return false }
func (f *fakeHost) ShowProblems(bool)                                    {}
func (f *fakeHost) Scope(*repo.Repo) core.Scope {
	return core.Scope{Ctx: context.Background(), Up: func(fn func()) { f.uiCh <- fn }}
}
func (f *fakeHost) Shell() string                             { return f.shell }
func (f *fakeHost) LintTimeout() time.Duration                { return 5 * time.Second }
func (f *fakeHost) LiveExtras(*docs.Doc) []string             { return nil }
func (f *fakeHost) Log(_ *repo.Repo, title, _ string, _ bool) { f.logs = append(f.logs, title) }
func (f *fakeHost) Say(s string)                              { f.said = s }
func (f *fakeHost) SayNot(s string)                           { f.said = s }
func (f *fakeHost) SayFailed(s string)                        { f.said = s }

func drainUntil(t *testing.T, ch chan func(), cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case fn := <-ch:
			fn()
		case <-deadline:
			t.Fatal("等待 lint 完成超时")
		}
	}
}

// fish shell 下检查命令的 {file} 与 {dir} 按 fish 的规则转义反斜杠和单引号；不存在的文件的行不算。
func TestLintFishQuotingAndGhostFiles(t *testing.T) {
	dir := t.TempDir()
	rel := `sub\'dir/a.txt`
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := docs.NewFile(dir, rel)
	d.Buf = text.NewBuffer("hello\nworld\n")

	// 1. 真实 /bin/sh 输出同一文件的多条问题和一条不存在的文件：真的都留着，不存在的滤掉
	r := &repo.Repo{Root: dir}
	h2 := &fakeHost{
		repo:  r,
		shell: "/bin/sh",
		uiCh:  make(chan func(), 16),
		set: workspace.Settings{
			Linters: map[string]string{
				"纯文本": `for i in 1 2 3 4 5; do printf '%s:1:1: error: msg %d\n' {file} "$i"; done; printf 'nonexistent.txt:1:1: error: ghost\n'; exit 1`,
			},
		},
	}
	h2.st.Init()
	m2 := New(h2)
	m2.Lint(d)
	drainUntil(t, h2.uiCh, func() bool { return len(m2.LintRunning()) == 0 })
	list, errs, _ := m2.ProblemList()
	if len(list) != 5 || errs != 5 {
		t.Fatalf("应保留 5 条真实文件问题、过滤掉不存在的文件：len=%d errs=%d %+v", len(list), errs, list)
	}

	// 2. fish shell 路径调用 shellrun.QuoteFor，对 \ 和 ' 做 fish 风格转义（记录在日志 title 里）
	h := &fakeHost{
		repo:  r,
		shell: "/opt/homebrew/bin/fish",
		uiCh:  make(chan func(), 16),
		set: workspace.Settings{
			Linters: map[string]string{
				"纯文本": "no-such-linter-xyz {file} {dir}",
			},
		},
	}
	h.st.Init()
	m := New(h)
	m.Lint(d)
	drainUntil(t, h.uiCh, func() bool { return len(m.LintRunning()) == 0 })
	if len(h.logs) == 0 || !strings.Contains(h.logs[0], `\\\'`) {
		t.Fatalf("fish shell 未对路径做 fish 转义：%v", h.logs)
	}
}

// diagnosticsAt 在列号为 math.MaxInt / math.MinInt 时不得整数溢出或 panic；
// setProblems 对外部检查命令按 lspMaxPerSrv 封顶；ClearProblems / DropProblems 清理 absVer；ReleaseBuf 释放锚点。
func TestDiagnosticsAtOverflowCapAndReleaseBuf(t *testing.T) {
	txt := lsp.TextOf("first line\nsecond line\nthird\n")
	ps := []Problem{
		{Line: 2, Col: math.MaxInt, EndLine: 2, EndCol: math.MaxInt, Sev: text.SeverityError, Msg: "overflow"},
		{Line: 2, Col: math.MinInt, EndLine: 3, EndCol: math.MinInt, Sev: text.SeverityWarning, Msg: "underflow"},
	}
	ds := diagnosticsAt(txt, ps)
	if len(ds) != 2 {
		t.Fatalf("诊断数量 = %d，要 2", len(ds))
	}
	for i, d := range ds {
		if d.Start < 0 || d.End < d.Start || d.End > txt.Len() {
			t.Fatalf("第 %d 条诊断范围越界：%+v (len=%d)", i, d, txt.Len())
		}
	}
	// 第 1 条应夹在第二行行尾附近而不是负偏移
	if ds[0].Start != txt.LineEnd(1) {
		t.Fatalf("math.MaxInt 列未夹到行尾：got %d want %d", ds[0].Start, txt.LineEnd(1))
	}

	// setProblems 封顶 lspMaxPerSrv + ReleaseBuf + ClearProblems / DropProblems 清理 absVer
	dir := t.TempDir()
	r := &repo.Repo{Root: dir}
	h := &fakeHost{repo: r, uiCh: make(chan func(), 4)}
	h.st.Init()
	m := New(h)

	d := docs.NewFile(dir, "a.go")
	d.Buf = text.NewBuffer("package a\n")

	// 分多批写入超过 lspMaxPerSrv 条文件级问题，最终每组总数不得超过 lspMaxPerSrv
	for batch := range 4 {
		rel := fmt.Sprintf("f%d.go", batch)
		batchPs := make([]Problem, 3500)
		for i := range batchPs {
			batchPs[i] = Problem{Root: dir, Rel: rel, Line: i + 1, Col: 1, Sev: text.SeverityError, Msg: "e"}
		}
		k := lintKey{root: dir, lang: "Go", scope: scopeFile, path: rel}
		m.setProblems(k, batchPs, lintSnap{d: d, buf: d.Buf})
	}
	if got := h.st.counts[lintSet{dir, "Go"}]; got > lspMaxPerSrv {
		t.Fatalf("setProblems 未封顶：got %d > %d", got, lspMaxPerSrv)
	}
	if len(h.st.absVer) == 0 {
		t.Fatal("预期 absVer 非空")
	}

	// SyncProblems 建立锚点，ReleaseBuf 立即删除
	m.SetLint(dir, "Go", []Problem{{Root: dir, Rel: "a.go", Line: 1, Col: 1, Sev: text.SeverityError, Msg: "err"}})
	m.SyncProblems(d)
	if _, ok := h.st.anchors[d.Buf]; !ok {
		t.Fatal("SyncProblems 后应记下锚点")
	}
	m.ReleaseBuf(d.Buf)
	if _, ok := h.st.anchors[d.Buf]; ok {
		t.Fatal("ReleaseBuf 后锚点未删除")
	}

	// DropProblems 清理该仓库的 absVer
	m.DropProblems(dir)
	for f := range h.st.absVer {
		if strings.HasPrefix(f, filepath.Clean(dir)+string(filepath.Separator)) {
			t.Fatalf("DropProblems 未清理 absVer：%s", f)
		}
	}

	// ClearProblems 清理全部 absVer 和 anchors，且已打开的标签下次 SyncProblems 会清掉旧诊断
	m.SetLint(dir, "Go", []Problem{{Root: dir, Rel: "a.go", Line: 1, Col: 1, Sev: text.SeverityError, Msg: "err"}})
	m.SyncProblems(d)
	m.ClearProblems()
	if len(h.st.absVer) != 0 || len(h.st.anchors) != 0 {
		t.Fatalf("ClearProblems 未清空 absVer(%d) / anchors(%d)", len(h.st.absVer), len(h.st.anchors))
	}
	m.SyncProblems(d)
	if _, ok := h.st.anchors[d.Buf]; ok {
		t.Fatal("清空后 SyncProblems 不应留锚点")
	}
}

// FromLSP 的行列、范围和位置：UTF-16、UTF-8 的列、空范围按标识符尾、跨行、越界、倒着的范围，没有文本时按字符数近似。
func TestFromLSP(t *testing.T) {
	txt := text.NewBuffer("package main\n\tvar 中文变量 = \"😀\"\n\tresult_1 := foo()\n\t// end").Snapshot()
	rng := func(l1, c1, l2, c2 int) lsp.Range {
		return lsp.Range{Start: lsp.Position{Line: l1, Character: c1}, End: lsp.Position{Line: l2, Character: c2}}
	}
	type want struct {
		line, col, endLine, endCol int
		text                       string // 画线的那一段
	}
	for _, tc := range []struct {
		name string
		enc  lsp.Encoding
		rng  lsp.Range
		want want
	}{
		{"一段", lsp.UTF16, rng(0, 0, 0, 7), want{1, 1, 1, 8, "package"}},
		{"空范围按标识符尾", lsp.UTF16, rng(1, 5, 1, 5), want{2, 6, 0, 0, "中文变量"}},
		{"空范围按标识符尾（UTF-8）", lsp.UTF8, rng(2, 1, 2, 1), want{3, 2, 0, 0, "result_1"}},
		{"代理对算两个", lsp.UTF16, rng(1, 12, 1, 16), want{2, 21, 2, 27, "\"😀\""}},
		{"UTF-8 按字节", lsp.UTF8, rng(1, 20, 1, 26), want{2, 21, 2, 27, "\"😀\""}},
		{"跨行", lsp.UTF16, rng(2, 13, 3, 3), want{3, 14, 4, 4, "foo()\n\t//"}},
		{"越界夹到头尾", lsp.UTF16, rng(-1, -5, 99, 999), want{1, 1, 4, 8, txt.Slice(0, txt.Len())}},
		{"倒着的当空范围", lsp.UTF16, rng(2, 13, 2, 3), want{3, 14, 0, 0, "foo"}},
	} {
		ps, ds := FromLSP(lsp.Diagnostics{Server: "gopls", Text: txt, Encoding: tc.enc,
			Items: []lsp.Diagnostic{{Range: tc.rng, Severity: lsp.SeverityWarning, Message: "  m  "}}})
		if len(ps) != 1 || len(ds) != 1 {
			t.Fatalf("%s: %d 条问题、%d 个位置", tc.name, len(ps), len(ds))
		}
		w := Problem{Line: tc.want.line, Col: tc.want.col, EndLine: tc.want.endLine, EndCol: tc.want.endCol,
			Sev: text.SeverityWarning, Msg: "m", Source: "gopls"}
		if ps[0] != w {
			t.Errorf("%s: 问题 = %+v，要 %+v", tc.name, ps[0], w)
		}
		if got := txt.Slice(ds[0].Start, ds[0].End); got != tc.want.text || ds[0].Message != "m" || ds[0].Source != "gopls" || ds[0].Severity != text.SeverityWarning {
			t.Errorf("%s: 位置 = %+v（%q），要 %q", tc.name, ds[0], got, tc.want.text)
		}
	}

	ps, ds := FromLSP(lsp.Diagnostics{Server: "gopls", Items: []lsp.Diagnostic{{Range: rng(4, 2, 4, 6), Message: "m"}}})
	if w := (Problem{Line: 5, Col: 3, EndLine: 5, EndCol: 7, Sev: text.SeverityError, Msg: "m", Source: "gopls"}); len(ps) != 1 || ps[0] != w || ds != nil {
		t.Errorf("没有文本: %+v、%v，要 %+v、没有位置", ps, ds, w)
	}
}

// 一个文件里语言服务器和检查命令都报了的同一句只画一遍；检查命令的没了以后只剩语言服务器的。
func TestSyncProblemsMultiSourceDedup(t *testing.T) {
	dir := t.TempDir()
	r := &repo.Repo{Root: dir}
	h := &fakeHost{repo: r, uiCh: make(chan func(), 4)}
	h.st.Init()
	m := New(h)

	d := docs.NewFile(dir, "a.go")
	d.Buf = text.NewBuffer("package main\nfunc main() { x := 1 }\n")
	m.LSPReplace("gopls", d.Abs, dir, "a.go", []Problem{
		{Line: 2, Col: 15, EndLine: 2, EndCol: 16, Sev: text.SeverityError, Msg: "x declared and not used", Source: "gopls"},
	})
	m.SetLint(dir, "Go", []Problem{
		{Root: dir, Rel: "a.go", Line: 2, Col: 15, Sev: text.SeverityError, Msg: "vet: x declared and not used", Source: "go"},
		{Root: dir, Rel: "a.go", Line: 1, Col: 1, Sev: text.SeverityWarning, Msg: "unique linter warning", Source: "go"},
	})
	m.SyncProblems(d)
	got := d.Diagnostics()
	if len(got) != 2 {
		t.Fatalf("去重后应剩 2 条诊断，实际 %d：%+v", len(got), got)
	}
	// 清掉检查命令回到单来源，编辑器诊断应更新为 1 条
	m.SetLint(dir, "Go", nil)
	m.SyncProblems(d)
	got = d.Diagnostics()
	if len(got) != 1 || got[0].Source != "gopls" {
		t.Fatalf("单来源后应剩 1 条 gopls 诊断，实际 %+v", got)
	}
}

// 仓库套着仓库：移出外面那个，里面那个报的同一个文件的问题还在，外面报的不再画；再移出里面那个就都没了。
func TestDropProblemsNestedRepo(t *testing.T) {
	outer := t.TempDir()
	inner := filepath.Join(outer, "in")
	h := &fakeHost{repo: &repo.Repo{Root: outer}, uiCh: make(chan func(), 4)}
	h.st.Init()
	m := New(h)
	d := docs.NewFile(inner, "a.go")
	d.Buf = text.NewBuffer("package main\n")
	m.LSPReplace("outer", d.Abs, outer, "in/a.go", []Problem{{Line: 1, Col: 1, Msg: "from outer", Source: "outer"}})
	m.LSPReplace("inner", d.Abs, inner, "a.go", []Problem{{Line: 1, Col: 1, Msg: "from inner", Source: "inner"}})
	shown := func() string {
		m.SyncProblems(d)
		var out []string
		for _, g := range d.Diagnostics() {
			out = append(out, g.Message)
		}
		return strings.Join(out, ", ")
	}
	if got := shown(); got != "from inner, from outer" {
		t.Fatalf("开始: %q", got)
	}
	m.DropProblems(outer)
	if got := shown(); got != "from inner" {
		t.Fatalf("移出外面的仓库以后: %q", got)
	}
	m.DropProblems(inner)
	if got := shown(); got != "" {
		t.Fatalf("移出里面的仓库以后: %q", got)
	}
}
