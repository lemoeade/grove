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
	toast string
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
func (f *fakeHost) Toast(s string)                            { f.toast = s }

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

// fish shell 下检查命令的 {file} 与 {dir} 使用 shellrun.QuoteFor 转义反斜杠和单引号，
// 且同一文件的多条问题只对磁盘做去重后的检查。
func TestLintFishQuotingAndDedupStat(t *testing.T) {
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

	// 1. 真实 /bin/sh 输出同一文件的多条问题与一条不存在的文件，核对去重 stat 后全部保留真实问题、滤掉幽灵文件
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
	if got := h.st.setCounts[lintSet{dir, "Go"}]; got > lspMaxPerSrv {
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

type plainText struct{ lsp.Text }

// TestFromLSPWithDiagsEquivalence 核对 FromLSPWithDiags 在 UTF-8/UTF-16、chunker/非 chunker、空范围、多行、越界与 nil 文本下与旧路径完全一致。
func TestFromLSPWithDiagsEquivalence(t *testing.T) {
	src := "package main\n\tvar 中文变量 = \"😀\"\n\tresult_1 := foo()\n\t// end"
	buf := text.NewBuffer(src)
	snap := buf.Snapshot()
	items := []lsp.Diagnostic{
		{Range: lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 7}}, Severity: lsp.SeverityError, Message: "  err0  "},
		{Range: lsp.Range{Start: lsp.Position{Line: 1, Character: 5}, End: lsp.Position{Line: 1, Character: 5}}, Severity: lsp.SeverityWarning, Message: "empty chinese ident"},
		{Range: lsp.Range{Start: lsp.Position{Line: 1, Character: 12}, End: lsp.Position{Line: 1, Character: 15}}, Severity: lsp.SeverityInformation, Message: "emoji range"},
		{Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 1}, End: lsp.Position{Line: 2, Character: 1}}, Severity: lsp.SeverityHint, Message: "empty ascii ident"},
		{Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 10}, End: lsp.Position{Line: 3, Character: 4}}, Severity: lsp.SeverityError, Message: "multi line"},
		{Range: lsp.Range{Start: lsp.Position{Line: -1, Character: -5}, End: lsp.Position{Line: 99, Character: 999}}, Severity: lsp.SeverityError, Message: "oob"},
		{Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 8}, End: lsp.Position{Line: 2, Character: 3}}, Severity: lsp.SeverityError, Message: "reversed"},
	}
	for _, tc := range []struct {
		name string
		txt  lsp.Text
		enc  lsp.Encoding
	}{
		{"snap-utf16", snap, lsp.UTF16},
		{"snap-utf8", snap, lsp.UTF8},
		{"plain-utf16", plainText{snap}, lsp.UTF16},
		{"plain-utf8", plainText{snap}, lsp.UTF8},
		{"nil-text", nil, lsp.UTF16},
	} {
		ev := lsp.Diagnostics{Server: "gopls", Text: tc.txt, Encoding: tc.enc, Items: items}
		ps, ds := FromLSPWithDiags(ev)
		wantPS := FromLSP(ev)
		wantDS := LSPDiagnostics(ev, wantPS)
		if len(ps) != len(wantPS) {
			t.Fatalf("%s: ps len %d != %d", tc.name, len(ps), len(wantPS))
		}
		for i := range ps {
			if ps[i] != wantPS[i] {
				t.Fatalf("%s: ps[%d] = %+v, want %+v", tc.name, i, ps[i], wantPS[i])
			}
		}
		if len(ds) != len(wantDS) {
			t.Fatalf("%s: ds len %d != %d", tc.name, len(ds), len(wantDS))
		}
		for i := range ds {
			if ds[i] != wantDS[i] {
				t.Fatalf("%s: ds[%d] = %+v, want %+v", tc.name, i, ds[i], wantDS[i])
			}
		}
	}
}

// TestSyncProblemsMultiSourceDedup 验证单文件同时存在 LSP 与检查命令诊断时，SyncProblems 只去重同一行同义问题且不触发全仓库排序。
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
