package lsp_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

// 第 3 期：改名、代码操作、格式化、执行命令和 applyEdit 的闸门（对着假服务器）。

// applyEdits 把排好序的字节偏移改动用到 text 上（测试里验证编辑对不对；包本身从不应用编辑）。
func applyEdits(text string, es []lsp.Edit) string {
	for i := len(es) - 1; i >= 0; i-- {
		text = text[:es[i].Start] + es[i].NewText + text[es[i].End:]
	}
	return text
}

// edits 记下 Sub.ApplyEdit 收到的请求。
type edits struct {
	mu   sync.Mutex
	reqs []*lsp.ApplyEditRequest
	ch   chan *lsp.ApplyEditRequest
}

func newEdits() *edits { return &edits{ch: make(chan *lsp.ApplyEditRequest, 8)} }

func (r *edits) sub() lsp.Sub {
	return lsp.Sub{ApplyEdit: func(req *lsp.ApplyEditRequest) {
		r.mu.Lock()
		r.reqs = append(r.reqs, req)
		r.mu.Unlock()
		r.ch <- req
	}}
}

func (r *edits) n() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

func (r *edits) next(t *testing.T) *lsp.ApplyEditRequest {
	t.Helper()
	select {
	case req := <-r.ch:
		return req
	case <-time.After(testutil.Budget(3 * time.Second)):
		t.Fatal("等不到 Sub.ApplyEdit")
		return nil
	}
}

// reply 解假服务器记下的 applyEdit 回复。
func reply(t *testing.T, raw json.RawMessage) lsp.ApplyWorkspaceEditResult {
	t.Helper()
	var r lsp.ApplyWorkspaceEditResult
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("回复 %s：%v", raw, err)
	}
	return r
}

func action(t *testing.T, as lsp.CodeActions, title string) lsp.CodeAction {
	t.Helper()
	for _, a := range as.Actions {
		if a.Title == title {
			return a
		}
	}
	t.Fatalf("没有代码操作 %q：%+v", title, as.Actions)
	return lsp.CodeAction{}
}

func TestFeaturesEdit(t *testing.T) {
	_, s, _, _ := ready(t, lsptest.Config{})
	f := s.Features()
	if !f.Rename || !f.PrepareRename || !f.CodeActions || !f.CodeActionResolve || !f.Formatting ||
		!slices.Equal(f.Commands, []string{lsptest.CmdApplyEdit, lsptest.CmdRun}) {
		t.Fatalf("%+v", f)
	}
	_, s, _, _ = ready(t, lsptest.Config{Without: []string{"renameProvider.prepareProvider", "codeActionProvider.resolveProvider",
		"documentFormattingProvider", "executeCommandProvider"}})
	f = s.Features()
	if !f.Rename || f.PrepareRename || !f.CodeActions || f.CodeActionResolve || f.Formatting || f.Commands != nil {
		t.Fatalf("%+v", f)
	}
}

func TestPrepareRenameShapes(t *testing.T) {
	text := "// 中文😀\nfunc Foo() {}\n"
	off := strings.Index(text, "Foo") + 1
	a, z := strings.Index(text, "Foo"), strings.Index(text, "Foo")+3
	for shape, want := range map[string]lsp.PrepareRename{
		"":            {OK: true, Start: a, End: z, Placeholder: "Foo"},
		"placeholder": {OK: true, Start: a, End: z, Placeholder: "new_Foo"},
		"default":     {OK: true, Default: true, Start: a, End: z, Placeholder: "Foo"},
		"null":        {},
	} {
		_, s, _, r1 := ready(t, lsptest.Config{PrepareShape: shape})
		d := doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, text)
		s.Open(d)
		got, err := s.PrepareRename(bg, d, off)
		want.Holder, want.Version = "b", 1
		if err != nil || got != want {
			t.Errorf("%q：%+v %v，要 %+v", shape, got, err, want)
		}
	}
	// 不支持 prepareRename / rename
	_, s, f, r1 := ready(t, lsptest.Config{Without: []string{"renameProvider.prepareProvider"}})
	d := doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, text)
	s.Open(d)
	if _, err := s.PrepareRename(bg, d, off); !errors.Is(err, lsp.ErrUnsupported) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.Rename(bg, d, off, "Bar"); err != nil {
		t.Fatalf("有 rename 没 prepareRename 时 Rename 照样能用：%v", err)
	}
	if f.Count(lsp.MethodPrepareRename) != 0 {
		t.Fatal("不支持还发了 prepareRename")
	}
	_, s, _, r1 = ready(t, lsptest.Config{Without: []string{"renameProvider"}})
	d = doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, text)
	s.Open(d)
	if _, err := s.Rename(bg, d, off, "Bar"); !errors.Is(err, lsp.ErrUnsupported) {
		t.Fatalf("err %v", err)
	}
}

// renameSetup 在三个仓库根里各放一个用到 Foo 的文件：r1/a.go（窗口 w 打开）、r2/b.go（窗口 w2 打开）、
// r3/c.go（只 Index，服务器自己知道、客户端没打开）。
func renameSetup(t *testing.T, cfg lsptest.Config) (s *lsp.Server, f *lsptest.Server, da, db lsp.Doc, pathC, textC string) {
	t.Helper()
	e := setup(t, cfg)
	r1, r2, r3 := roots(t)
	s = e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.m.Ensure("w2", lsptest.Spec(fakeName, true), r2)
	e.m.Ensure("w", lsptest.Spec(fakeName, true), r3)
	e.state(s, lsp.Ready)
	f = e.nth(1)
	da = doc("w", "ba", filepath.Join(r1, "a.go"), r1, 5, "// 中文😀 Foo\nfunc Foo() { Foo() }\n")
	db = doc("w2", "bb", filepath.Join(r2, "b.go"), r2, 9, "package b\n\nvar x = Foo // FooBar 不算\n")
	pathC, textC = filepath.Join(r3, "c.go"), "// 😀😀\r\nvar y = Foo\r\n"
	s.Open(da)
	s.Open(db)
	f.Index(lsp.FileURI(pathC), textC)
	return
}

func TestRenameMultiRoot(t *testing.T) {
	for _, shape := range []string{"", "changes", "unversioned", "annotated", "resource"} {
		t.Run("shape="+shape, func(t *testing.T) {
			s, f, da, db, pathC, textC := renameSetup(t, lsptest.Config{RenameShape: shape})
			off := strings.LastIndex(da.Text.Slice(0, da.Text.Len()), "Foo")
			we, err := s.Rename(bg, da, off, "Bar")
			if err != nil {
				t.Fatal(err)
			}
			if we.Server != fakeName || we.Encoding != lsp.UTF16 || len(we.Files) != 3 {
				t.Fatalf("%+v", we)
			}
			if !slices.IsSortedFunc(we.Files, func(a, b lsp.FileEdit) int { return strings.Compare(a.Path, b.Path) }) {
				t.Fatal("没按路径排序")
			}
			byPath := map[string]lsp.FileEdit{}
			for _, fe := range we.Files {
				byPath[fe.Path] = fe
			}
			for _, d := range []lsp.Doc{da, db} {
				fe := byPath[d.Path]
				if !fe.Open || fe.Holder != d.Holder || fe.Version != d.Version || fe.Positions != nil {
					t.Fatalf("%s：%+v", d.Path, fe)
				}
				// 带版本的形状：版本是发给服务器的线上版本
				if versioned := shape == "" || shape == "annotated" || shape == "resource"; fe.HasVersion != versioned {
					t.Fatalf("%s：HasVersion %v", d.Path, fe.HasVersion)
				}
				if !slices.IsSortedFunc(fe.Edits, func(a, b lsp.Edit) int { return a.Start - b.Start }) {
					t.Fatal("改动没排序")
				}
			}
			src := da.Text.Slice(0, da.Text.Len())
			if got := applyEdits(src, byPath[da.Path].Edits); got != "// 中文😀 Bar\nfunc Bar() { Bar() }\n" {
				t.Fatalf("a.go：%q", got)
			}
			srcB := db.Text.Slice(0, db.Text.Len())
			if got := applyEdits(srcB, byPath[db.Path].Edits); got != "package b\n\nvar x = Bar // FooBar 不算\n" {
				t.Fatalf("b.go：%q", got)
			}
			// 没打开的文件：行列加编码，用 ResolveEdits 对着磁盘内容（这里带 CRLF）换算
			fc := byPath[pathC]
			if fc.Open || fc.Edits != nil || len(fc.Positions) != 1 || fc.HasVersion {
				t.Fatalf("c.go：%+v", fc)
			}
			es, err := lsp.ResolveEdits(textC, fc.Positions, we.Encoding)
			if err != nil {
				t.Fatal(err)
			}
			if got := applyEdits(textC, es); got != "// 😀😀\r\nvar y = Bar\r\n" {
				t.Fatalf("c.go：%q", got)
			}
			if shape == "resource" {
				if len(we.ResourceOps) != 1 || !strings.HasPrefix(we.ResourceOps[0], "rename ") {
					t.Fatalf("%v", we.ResourceOps)
				}
			} else if len(we.ResourceOps) != 0 {
				t.Fatalf("%v", we.ResourceOps)
			}
			// 什么都没改：服务器手里的还是原文
			if txt, _, _ := f.Text(lsp.FileURI(da.Path)); txt != src {
				t.Fatalf("服务器的文本变了：%q", txt)
			}
		})
	}
	t.Run("null", func(t *testing.T) {
		s, _, da, _, _, _ := renameSetup(t, lsptest.Config{RenameShape: "null"})
		we, err := s.Rename(bg, da, 20, "Bar")
		if err != nil || !we.Empty() {
			t.Fatalf("%+v %v", we, err)
		}
	})
}

func TestRenameAgainstRequestVersion(t *testing.T) {
	// 不带版本：编辑对着发请求时的那份文本，之后改了也一样
	s, f, da, _, _, _ := renameSetup(t, lsptest.Config{RenameShape: "changes"})
	f.SetSlow(lsp.MethodRename, 150*time.Millisecond)
	type res struct {
		we  lsp.WorkspaceEdit
		err error
	}
	ch := make(chan res, 1)
	go func() {
		we, err := s.Rename(bg, da, strings.Index(da.Text.Slice(0, da.Text.Len()), "Foo"), "Bar")
		ch <- res{we, err}
	}()
	waitFor(t, "rename 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodRename)) == 1 })
	s.Change(doc("w", "ba", da.Path, da.Root, 6, "// changed\n"))
	r := <-ch
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, fe := range r.we.Files {
		if fe.Path == da.Path && (fe.Version != 5 || fe.Text.Slice(0, fe.Text.Len()) != da.Text.Slice(0, da.Text.Len())) {
			t.Fatalf("%+v", fe)
		}
	}

	// 带版本，但那个版本已经被挤出去了（之后又改了 4 次以上）：ErrEditVersion
	s, f, da, _, _, _ = renameSetup(t, lsptest.Config{})
	f.SetSlow(lsp.MethodRename, 150*time.Millisecond)
	go func() {
		we, err := s.Rename(bg, da, strings.Index(da.Text.Slice(0, da.Text.Len()), "Foo"), "Bar")
		ch <- res{we, err}
	}()
	waitFor(t, "rename 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodRename)) == 1 })
	for v := uint64(6); v < 12; v++ {
		s.Change(doc("w", "ba", da.Path, da.Root, v, "// Foo v"+string(rune('0'+v-6))+"\n"))
	}
	if r := <-ch; !errors.Is(r.err, lsp.ErrEditVersion) {
		t.Fatalf("%+v", r)
	}
}

func TestRenameCancelAndRestart(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	d := doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, "func Foo() {}\n")
	if _, err := s.Rename(bg, d, 6, "Bar"); !errors.Is(err, lsp.ErrNotOpen) {
		t.Fatalf("没登记：%v", err)
	}
	s.Open(d)
	f.SetSlow(lsp.MethodRename, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(bg, 30*time.Millisecond)
	defer cancel()
	if _, err := s.Rename(ctx, d, 6, "Bar"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	waitFor(t, "$/cancelRequest", 2*time.Second, func() bool { return len(f.Cancelled()) == 1 })

	// 回复到之前进程换了：ErrNotReady
	f.SetSlow(lsp.MethodRename, 200*time.Millisecond)
	errc := make(chan error, 1)
	go func() { _, err := s.Rename(bg, d, 6, "Bar"); errc <- err }()
	waitFor(t, "rename 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodRename)) == 2 })
	e.m.Restart(fakeName)
	if err := <-errc; err == nil {
		t.Fatal("进程换了还给了编辑")
	}
	e.nth(2)
	e.state(s, lsp.Ready)
}

func TestCodeActionsEndToEnd(t *testing.T) {
	var r rec
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	e.m.Subscribe("w", r.sub())
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	text := "package p\n// 中文 BAD here\nvar word = 1\n"
	p := filepath.Join(r1, "a.go")
	d := doc("w", "b", p, r1, 1, text)
	s.Open(d)
	waitFor(t, "诊断", 2*time.Second, func() bool { ds, ok := r.lastDiag(lsp.FileURI(p)); return ok && len(ds.Items) == 1 })
	bad := strings.Index(text, "BAD")

	as, err := s.CodeActions(bg, d, bad, bad+1, lsp.CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if as.Holder != "b" || as.Version != 1 {
		t.Fatalf("%+v", as)
	}
	fix := action(t, as, lsptest.TitleFixBad)
	if fix.Kind != lsp.KindQuickFix || !fix.Preferred || !fix.HasEdit || fix.EditErr != nil || fix.NeedsResolve || len(fix.Edit.Files) != 1 {
		t.Fatalf("%+v", fix)
	}
	if got := applyEdits(text, fix.Edit.Files[0].Edits); got != strings.Replace(text, "BAD", "GOOD", 1) {
		t.Fatalf("%q", got)
	}
	dis := action(t, as, lsptest.TitleDisabled)
	if dis.Disabled != lsptest.DisabledReason || dis.NeedsResolve {
		t.Fatalf("%+v", dis)
	}
	run := action(t, as, lsptest.TitleRunTool)
	if !run.IsCommand || run.Command != lsptest.CmdRun || run.Allowed || run.HasEdit || run.NeedsResolve {
		t.Fatalf("%+v", run)
	}
	// context：和范围相交的诊断原样发回去，手动触发
	ctxs := f.CodeActionContexts()
	var c struct {
		Diagnostics []map[string]any `json:"diagnostics"`
		Only        []string         `json:"only"`
		TriggerKind int              `json:"triggerKind"`
	}
	json.Unmarshal(ctxs[0], &c)
	if len(c.Diagnostics) != 1 || c.Diagnostics[0]["code"] != "BAD1" || c.Diagnostics[0]["source"] != "fake" || c.TriggerKind != 1 || c.Only != nil {
		t.Fatalf("%s", ctxs[0])
	}

	// 范围在词上、只要重构、自动触发：不相交的诊断不发
	w := strings.Index(text, "word")
	as, err = s.CodeActions(bg, d, w+2, w, lsp.CodeActionOptions{Only: []string{lsp.KindRefactor}, Automatic: true})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, a := range as.Actions {
		titles = append(titles, a.Title)
	}
	if want := []string{lsptest.TitleUpper, lsptest.TitleInline, lsptest.TitleExtract, lsptest.TitleDisabled}; !slices.Equal(titles, want) {
		t.Fatalf("%v", titles)
	}
	json.Unmarshal(f.CodeActionContexts()[1], &c)
	if len(c.Diagnostics) != 0 || c.TriggerKind != 2 || !slices.Equal(c.Only, []string{lsp.KindRefactor}) {
		t.Fatalf("%s", f.CodeActionContexts()[1])
	}
	up := action(t, as, lsptest.TitleUpper)
	if !up.HasEdit || up.EditErr != nil || up.Edit.Files[0].HasVersion || !up.Edit.Files[0].Open {
		t.Fatalf("%+v", up)
	}
	if got := applyEdits(text, up.Edit.Files[0].Edits); got != strings.Replace(text, "word", "WORD", 1) {
		t.Fatalf("%q", got)
	}
	inl := action(t, as, lsptest.TitleInline)
	if inl.HasEdit || !inl.NeedsResolve || inl.Command != "" {
		t.Fatalf("%+v", inl)
	}
	ext := action(t, as, lsptest.TitleExtract)
	if ext.HasEdit || ext.NeedsResolve || ext.Command != lsptest.CmdApplyEdit || !ext.Allowed || ext.IsCommand {
		t.Fatalf("%+v", ext)
	}

	// resolve 补上编辑
	res, err := s.ResolveCodeAction(bg, inl)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasEdit || res.NeedsResolve || res.EditErr != nil || res.Title != lsptest.TitleInline {
		t.Fatalf("%+v", res)
	}
	if got := applyEdits(text, res.Edit.Files[0].Edits); got != strings.Replace(text, "word", "word_inlined", 1) {
		t.Fatalf("%q", got)
	}
	// 光秃秃的命令不能 resolve
	if _, err := s.ResolveCodeAction(bg, run); !errors.Is(err, lsp.ErrNotReady) {
		t.Fatalf("err %v", err)
	}
	// resolve 时 ctx 已经取消：不发
	ctx, cancel := context.WithCancel(bg)
	cancel()
	n := len(f.RequestIDs(lsp.MethodCodeActionResolve))
	if _, err := s.ResolveCodeAction(ctx, inl); !errors.Is(err, context.Canceled) || len(f.RequestIDs(lsp.MethodCodeActionResolve)) != n {
		t.Fatalf("err %v", err)
	}

	// 换了进程：旧的代码操作不能 resolve、不能执行
	e.m.Restart(fakeName)
	e.nth(2)
	e.state(s, lsp.Ready)
	if _, err := s.ResolveCodeAction(bg, inl); !errors.Is(err, lsp.ErrNotReady) {
		t.Fatalf("err %v", err)
	}
	if err := s.ExecuteCommand(bg, ext); !errors.Is(err, lsp.ErrNotReady) {
		t.Fatalf("err %v", err)
	}
	if len(e.nth(2).Executed()) != 0 || len(f.Executed()) != 0 {
		t.Fatal("旧进程的命令发出去了")
	}
}

func TestCodeActionRawDiagnostics(t *testing.T) {
	e, s, f, r1 := ready(t, lsptest.Config{})
	var r rec
	e.m.Subscribe("w", r.sub())
	p := filepath.Join(r1, "a.go")
	uri := lsp.FileURI(p)
	text := "package p\nvar a, b = 1, 2\n"
	d := doc("w", "b", p, r1, 1, text)
	s.Open(d)
	waitFor(t, "didOpen", 2*time.Second, func() bool { _, _, ok := f.Text(uri); return ok })
	_, wire, _ := f.Text(uri)
	raw1 := json.RawMessage(`{"range":{"start":{"line":1,"character":4},"end":{"line":1,"character":5}},"severity":2,"code":7,"source":"vet","message":"a","data":{"fix":"x","n":[1,2]},"relatedInformation":[{"location":{"uri":"` + string(uri) + `","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}}},"message":"here"}],"codeDescription":{"href":"https://example.com"}}`)
	raw2 := json.RawMessage(`{"range":{"start":{"line":1,"character":7},"end":{"line":1,"character":8}},"message":"b","data":42}`)
	f.PublishRaw(uri, &wire, []json.RawMessage{raw1, raw2})
	waitFor(t, "诊断", 2*time.Second, func() bool { ds, ok := r.lastDiag(uri); return ok && len(ds.Items) == 2 })
	// 光标在 a 上：只发第一条，字段原样
	if _, err := s.CodeActions(bg, d, 14, 14, lsp.CodeActionOptions{}); err != nil {
		t.Fatal(err)
	}
	var c struct {
		Diagnostics []json.RawMessage `json:"diagnostics"`
	}
	json.Unmarshal(f.CodeActionContexts()[0], &c)
	if len(c.Diagnostics) != 1 || !jsonEqual(t, c.Diagnostics[0], raw1) {
		t.Fatalf("%s", f.CodeActionContexts()[0])
	}
	// 范围盖住两条：都发
	s.CodeActions(bg, d, 10, len(text), lsp.CodeActionOptions{})
	json.Unmarshal(f.CodeActionContexts()[1], &c)
	if len(c.Diagnostics) != 2 || !jsonEqual(t, c.Diagnostics[1], raw2) {
		t.Fatalf("%s", f.CodeActionContexts()[1])
	}
	// 服务器清掉诊断之后就不发了；进程换了也是
	f.PublishRaw(uri, &wire, nil)
	waitFor(t, "清掉", 2*time.Second, func() bool { ds, _ := r.lastDiag(uri); return len(ds.Items) == 0 })
	s.CodeActions(bg, d, 10, len(text), lsp.CodeActionOptions{})
	json.Unmarshal(f.CodeActionContexts()[2], &c)
	if len(c.Diagnostics) != 0 {
		t.Fatalf("%s", f.CodeActionContexts()[2])
	}
}

func jsonEqual(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}

func TestCodeActionsUnsupported(t *testing.T) {
	_, s, f, r1 := ready(t, lsptest.Config{Without: []string{"codeActionProvider", "documentFormattingProvider"}})
	d := doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, "var word\n")
	s.Open(d)
	if _, err := s.CodeActions(bg, d, 0, 1, lsp.CodeActionOptions{}); !errors.Is(err, lsp.ErrUnsupported) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.Formatting(bg, d, lsp.FormatOptions{}); !errors.Is(err, lsp.ErrUnsupported) {
		t.Fatalf("err %v", err)
	}
	// 有代码操作、没 resolve：不标 NeedsResolve，resolve 是 ErrUnsupported
	_, s, f, r1 = ready(t, lsptest.Config{Without: []string{"codeActionProvider.resolveProvider"}})
	d = doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, "var word\n")
	s.Open(d)
	as, err := s.CodeActions(bg, d, 5, 5, lsp.CodeActionOptions{Only: []string{lsp.KindRefactorInline}})
	if err != nil {
		t.Fatal(err)
	}
	inl := action(t, as, lsptest.TitleInline)
	if inl.NeedsResolve {
		t.Fatalf("%+v", inl)
	}
	if _, err := s.ResolveCodeAction(bg, inl); !errors.Is(err, lsp.ErrUnsupported) || f.Count(lsp.MethodCodeActionResolve) != 0 {
		t.Fatalf("err %v", err)
	}
}

func TestFormattingEndToEnd(t *testing.T) {
	_, s, f, r1 := ready(t, lsptest.Config{})
	text := "a  \n中文😀\t\nc"
	d := doc("w", "b", filepath.Join(r1, "a.go"), r1, 3, text)
	s.Open(d)
	fm, err := s.Formatting(bg, d, lsp.FormatOptions{TabSize: 8, InsertSpaces: false, TrimTrailingWhitespace: true, InsertFinalNewline: true})
	if err != nil {
		t.Fatal(err)
	}
	if fm.Holder != "b" || fm.Version != 3 || !slices.IsSortedFunc(fm.Edits, func(a, b lsp.Edit) int { return a.Start - b.Start }) {
		t.Fatalf("%+v", fm)
	}
	if got := applyEdits(text, fm.Edits); got != "a\n中文😀\nc\n" {
		t.Fatalf("%q", got)
	}
	var o map[string]any
	json.Unmarshal(f.FormatOptions()[0], &o)
	if o["tabSize"] != 8.0 || o["insertSpaces"] != false || o["trimTrailingWhitespace"] != true || o["insertFinalNewline"] != true {
		t.Fatalf("%s", f.FormatOptions()[0])
	}
	if _, ok := o["trimFinalNewlines"]; ok {
		t.Fatalf("没要的选项不该发：%s", f.FormatOptions()[0])
	}
	// 已经干净：没有改动
	clean := doc("w", "b", d.Path, r1, 4, "a\nb\n")
	if fm, err := s.Formatting(bg, clean, lsp.FormatOptions{TabSize: 4, InsertSpaces: true}); err != nil || len(fm.Edits) != 0 || fm.Version != 4 {
		t.Fatalf("%+v %v", fm, err)
	}
	// 取消
	f.SetSlow(lsp.MethodFormatting, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(bg, 30*time.Millisecond)
	defer cancel()
	if _, err := s.Formatting(ctx, clean, lsp.FormatOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	waitFor(t, "$/cancelRequest", 2*time.Second, func() bool { return len(f.Cancelled()) == 1 })
}

// gate 准备一个就绪的服务器、窗口 w 登记了 ApplyEdit 回调、打开着一个文件，拿到 Extract（白名单里的命令）
// 和 Run tool（不在白名单里）两个代码操作。
func gate(t *testing.T, cfg lsptest.Config, opts ...opt) (e *env, s *lsp.Server, f *lsptest.Server, rec *edits, d lsp.Doc, ext, run lsp.CodeAction) {
	t.Helper()
	e, s, f, r1 := ready(t, cfg, opts...)
	rec = newEdits()
	e.m.Subscribe("w", rec.sub())
	d = doc("w", "b", filepath.Join(r1, "a.go"), r1, 1, "package p\nvar word = 1\n")
	s.Open(d)
	as, err := s.CodeActions(bg, d, 16, 16, lsp.CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return e, s, f, rec, d, action(t, as, lsptest.TitleExtract), action(t, as, lsptest.TitleRunTool)
}

// TestSpreadCommand：假服务器的 SpreadCommand 让 CmdApplyEdit 改所有知道的文本（app 测多个文件的 applyEdit 走预览用）。
func TestSpreadCommand(t *testing.T) {
	_, s, f, rec, d, ext, _ := gate(t, lsptest.Config{SpreadCommand: true})
	other := filepath.Join(filepath.Dir(d.Path), "b.go")
	f.Index(lsp.FileURI(other), "package p\r\nvar _ = word + word\r\n")
	errc := make(chan error, 1)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	req := rec.next(t)
	if len(req.Edit.Files) != 2 {
		t.Fatalf("%+v", req.Edit.Files)
	}
	var open, disk *lsp.FileEdit
	for i := range req.Edit.Files {
		if fe := &req.Edit.Files[i]; fe.Open {
			open = fe
		} else {
			disk = fe
		}
	}
	if open == nil || disk == nil || open.Holder != "b" || len(open.Edits) != 1 || disk.Path != other || len(disk.Positions) != 2 {
		t.Fatalf("open %+v disk %+v", open, disk)
	}
	es, err := lsp.ResolveEdits("package p\r\nvar _ = word + word\r\n", disk.Positions, req.Edit.Encoding)
	if err != nil {
		t.Fatal(err)
	}
	if got := applyEdits("package p\r\nvar _ = word + word\r\n", es); got != "package p\r\nvar _ = WORD + WORD\r\n" {
		t.Fatalf("%q", got)
	}
	req.Reply(true, "")
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func TestApplyEditGate(t *testing.T) {
	e, s, f, rec, d, ext, run := gate(t, lsptest.Config{})
	uri := lsp.FileURI(d.Path)
	anyEdit := map[string]any{"changes": map[string]any{string(uri): []any{}}}

	// 没有令牌：拒绝，不交给 app
	res, err := f.ApplyEdit("unsolicited", anyEdit, time.Second)
	if err != nil || res.Applied || res.FailureReason == "" || rec.n() != 0 {
		t.Fatalf("%+v %v", res, err)
	}

	// 不在白名单里的命令：什么都不发
	if err := s.ExecuteCommand(bg, run); !errors.Is(err, lsp.ErrCommandNotAllowed) {
		t.Fatalf("err %v", err)
	}
	if err := s.ExecuteCommand(bg, lsp.CodeAction{Title: "x"}); err == nil {
		t.Fatal("没有命令的代码操作执行成功了")
	}
	if f.Count(lsp.MethodExecuteCommand) != 0 {
		t.Fatalf("发了 executeCommand：%v", f.Executed())
	}

	// 白名单里的命令：令牌内的 applyEdit 交给 app，app 预览后（异步）同意
	errc := make(chan error, 1)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	req := rec.next(t)
	if req.Server != fakeName || req.Command != lsptest.CmdApplyEdit || req.Title != lsptest.TitleExtract || req.Label != "fake extract" ||
		len(req.Edit.Files) != 1 || !req.Edit.Files[0].Open || req.Edit.Files[0].Holder != "b" || req.Edit.Files[0].Version != 1 {
		t.Fatalf("%+v", req)
	}
	if got := applyEdits("package p\nvar word = 1\n", req.Edit.Files[0].Edits); got != "package p\nvar WORD = 1\n" {
		t.Fatalf("%q", got)
	}
	// 还在预览时服务器再发一个：令牌是一次性的，拒绝
	if res, err := f.ApplyEdit("second", anyEdit, time.Second); err != nil || res.Applied {
		t.Fatalf("%+v %v", res, err)
	}
	select {
	case err := <-errc:
		t.Fatalf("app 还没回复 ExecuteCommand 就返回了：%v", err)
	case <-time.After(20 * time.Millisecond):
	}
	req.Reply(true, "")
	req.Reply(false, "第二次不算")
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	reps := f.ApplyReplies()
	if r := reply(t, reps[len(reps)-1]); !r.Applied {
		t.Fatalf("%s", reps)
	}
	if rec.n() != 1 {
		t.Fatalf("交给 app %d 次", rec.n())
	}
	// 用过了：之后的又拒绝
	if res, _ := f.ApplyEdit("after", anyEdit, time.Second); res.Applied || rec.n() != 1 {
		t.Fatalf("%+v", res)
	}

	// app 不同意：服务器收到 applied=false 和原因
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	rec.next(t).Reply(false, "")
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	reps = f.ApplyReplies()
	if r := reply(t, reps[len(reps)-1]); r.Applied || r.FailureReason == "" {
		t.Fatalf("%s", reps[len(reps)-1])
	}
	if got := f.Executed(); !slices.Equal(got, []string{lsptest.CmdApplyEdit, lsptest.CmdApplyEdit}) {
		t.Fatalf("执行过的命令 %v", got)
	}

	// 窗口没登记回调：拒绝
	e.m.Subscribe("w", lsp.Sub{})
	if err := s.ExecuteCommand(bg, ext); err != nil {
		t.Fatal(err)
	}
	reps = f.ApplyReplies()
	if r := reply(t, reps[len(reps)-1]); r.Applied || r.FailureReason == "" {
		t.Fatalf("%s", reps[len(reps)-1])
	}
}

func TestApplyEditTokenExpires(t *testing.T) {
	clock := lsptest.NewClock()
	_, s, f, rec, _, ext, _ := gate(t, lsptest.Config{}, withClock(clock))
	// 服务器过了 10 秒才发 applyEdit：令牌过期，拒绝
	f.SetSlow(lsp.MethodExecuteCommand, 150*time.Millisecond)
	errc := make(chan error, 1)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	waitFor(t, "executeCommand 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodExecuteCommand)) == 1 })
	clock.Advance(lsp.EditTokenTTL)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	reps := f.ApplyReplies()
	if len(reps) != 1 || reply(t, reps[0]).Applied || rec.n() != 0 {
		t.Fatalf("%s，交给 app %d 次", reps, rec.n())
	}

	// 交给了 app 但一直不回：ApplyEditTimeout 后回 applied=false
	f.SetSlow(lsp.MethodExecuteCommand, 0)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	req := rec.next(t)
	clock.Advance(lsp.ApplyEditTimeout)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	reps = f.ApplyReplies()
	if r := reply(t, reps[len(reps)-1]); r.Applied || r.FailureReason == "" {
		t.Fatalf("%s", reps[len(reps)-1])
	}
	req.Reply(true, "") // 超时之后再回什么都不做
	if clock.Pending() != 0 {
		// 只剩空闲关闭之类的定时器时也没关系；这里没有文档关闭，不该有别的
		t.Logf("还有 %d 个定时器", clock.Pending())
	}
}

func TestApplyEditTokenCancelled(t *testing.T) {
	_, s, f, rec, _, ext, _ := gate(t, lsptest.Config{})
	// ExecuteCommand 被取消：令牌一起作废，之后到的 applyEdit 拒绝
	f.SetSlow(lsp.MethodExecuteCommand, 200*time.Millisecond)
	ctx, cancel := context.WithTimeout(bg, 30*time.Millisecond)
	defer cancel()
	if err := s.ExecuteCommand(ctx, ext); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	waitFor(t, "applyEdit 的回复", 3*time.Second, func() bool { return len(f.ApplyReplies()) == 1 })
	if r := reply(t, f.ApplyReplies()[0]); r.Applied || rec.n() != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestApplyEditTokenBoundToProcess(t *testing.T) {
	e, s, f, rec, d, ext, _ := gate(t, lsptest.Config{})
	// 令牌开着时进程换了：旧进程的回复等不到，新进程主动发的 applyEdit 拒绝
	f.SetSlow(lsp.MethodExecuteCommand, 300*time.Millisecond)
	errc := make(chan error, 1)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	waitFor(t, "executeCommand 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodExecuteCommand)) == 1 })
	e.m.Restart(fakeName)
	if err := <-errc; err == nil {
		t.Fatal("进程换了 ExecuteCommand 还成功了")
	}
	f2 := e.nth(2)
	e.state(s, lsp.Ready)
	res, err := f2.ApplyEdit("new process", map[string]any{"changes": map[string]any{string(lsp.FileURI(d.Path)): []any{}}}, time.Second)
	if err != nil || res.Applied || rec.n() != 0 {
		t.Fatalf("%+v %v，交给 app %d 次", res, err, rec.n())
	}
	// 新进程的代码操作照常能用
	as, err := s.CodeActions(bg, d, 16, 16, lsp.CodeActionOptions{Only: []string{lsp.KindRefactorExtract}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { errc <- s.ExecuteCommand(bg, action(t, as, lsptest.TitleExtract)) }()
	rec.next(t).Reply(true, "")
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func TestExecuteCommandUnsupported(t *testing.T) {
	_, s, f, _, _, ext, _ := gate(t, lsptest.Config{Without: []string{"executeCommandProvider"}})
	if err := s.ExecuteCommand(bg, ext); !errors.Is(err, lsp.ErrUnsupported) || f.Count(lsp.MethodExecuteCommand) != 0 {
		t.Fatalf("err %v", err)
	}
}

func TestApplyEditMalformed(t *testing.T) {
	_, s, f, rec, _, ext, _ := gate(t, lsptest.Config{})
	// 令牌内但编辑不合法（非 file URI）：拒绝，令牌也用掉了
	f.SetSlow(lsp.MethodExecuteCommand, 100*time.Millisecond)
	errc := make(chan error, 1)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	waitFor(t, "executeCommand 发出", 2*time.Second, func() bool { return len(f.RequestIDs(lsp.MethodExecuteCommand)) == 1 })
	res, err := f.ApplyEdit("bad", map[string]any{"changes": map[string]any{"untitled:x": []any{}}}, time.Second)
	if err != nil || res.Applied || !strings.Contains(res.FailureReason, "file://") {
		t.Fatalf("%+v %v", res, err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	reps := f.ApplyReplies()
	if r := reply(t, reps[len(reps)-1]); r.Applied || rec.n() != 0 {
		t.Fatalf("令牌用过了还交给 app：%s", reps)
	}
}

// TestApplyEditPlainUsesRequestWire：命令发出去之后用户又改了文本（didChange 也发了），服务器才发来不带版本的
// applyEdit：它是按发命令时的文本算的，要按那时的快照解析（版本 1），app 看缓冲区已经是版本 2 就会拒绝；
// 不能按现在的文本解析，那样版本对得上、偏移却是错的。
func TestApplyEditPlainUsesRequestWire(t *testing.T) {
	g := make(chan struct{})
	_, s, _, rec, d, ext, _ := gate(t, lsptest.Config{PlainCommandEdit: true, CommandGate: g})
	errc := make(chan error, 1)
	go func() { errc <- s.ExecuteCommand(bg, ext) }()
	<-g // 服务器按版本 1 的文本算好了编辑
	// 测试里不防抖：didChange 立刻排进连接（服务器这会儿在等 g，要发完 applyEdit 才读到）
	s.Change(doc("w", "b", d.Path, d.Root, 2, "// typed\npackage p\nvar word = 1\n"))
	g <- struct{}{}
	req := rec.next(t)
	if len(req.Edit.Files) != 1 {
		t.Fatalf("%+v", req.Edit.Files)
	}
	fe := req.Edit.Files[0]
	if fe.Version != 1 || fe.Text.Slice(0, fe.Text.Len()) != "package p\nvar word = 1\n" {
		t.Fatalf("按发 applyEdit 时的文本解析了：版本 %d，%q", fe.Version, fe.Text.Slice(0, fe.Text.Len()))
	}
	if got := applyEdits("package p\nvar word = 1\n", fe.Edits); got != "package p\nvar WORD = 1\n" {
		t.Fatalf("%q", got)
	}
	req.Reply(false, "")
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

// TestExecuteCommandFromTwoWindows：两个窗口并发向共享服务器执行命令时，令牌队列互不覆盖，
// 各自收到属于自己文件的 workspace/applyEdit；未触发 applyEdit 的命令结束后令牌及时清理。
func TestExecuteCommandFromTwoWindows(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, r2, _ := roots(t)
	spec := lsptest.Spec(fakeName, true)
	spec.EditCommands = []string{lsptest.CmdApplyEdit, lsptest.CmdRun}
	s := e.m.Ensure("w1", spec, r1)
	_ = e.m.Ensure("w2", spec, r2)

	rec1 := newEdits()
	rec2 := newEdits()
	e.m.Subscribe("w1", rec1.sub())
	e.m.Subscribe("w2", rec2.sub())

	d1 := doc("w1", "b1", filepath.Join(r1, "a.go"), r1, 1, "package p\nvar alpha = 1\n")
	d2 := doc("w2", "b2", filepath.Join(r2, "b.go"), r2, 1, "package p\nvar beta = 2\n")
	s.Open(d1)
	s.Open(d2)
	e.state(s, lsp.Ready)
	f := e.nth(1)

	as1, err := s.CodeActions(context.Background(), d1, 16, 16, lsp.CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	as2, err := s.CodeActions(context.Background(), d2, 16, 16, lsp.CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	act1 := action(t, as1, lsptest.TitleExtract)
	act2 := action(t, as2, lsptest.TitleExtract)
	run1 := action(t, as1, lsptest.TitleRunTool)

	// 略微放慢 executeCommand，确保两个窗口的令牌在第一个 applyEdit 到达前同时存在于队列中
	f.SetSlow(lsp.MethodExecuteCommand, 80*time.Millisecond)
	err1 := make(chan error, 1)
	err2 := make(chan error, 1)
	go func() { err1 <- s.ExecuteCommand(context.Background(), act1) }()
	go func() { err2 <- s.ExecuteCommand(context.Background(), act2) }()

	got1, got2 := 0, 0
	for range 2 {
		select {
		case req := <-rec1.ch:
			got1++
			if len(req.Edit.Files) != 1 || req.Edit.Files[0].Path != d1.Path {
				t.Fatalf("w1 收到错误文件的编辑：%+v", req.Edit.Files)
			}
			req.Reply(true, "")
		case req := <-rec2.ch:
			got2++
			if len(req.Edit.Files) != 1 || req.Edit.Files[0].Path != d2.Path {
				t.Fatalf("w2 收到错误文件的编辑：%+v", req.Edit.Files)
			}
			req.Reply(true, "")
		case <-time.After(5 * time.Second):
			t.Fatalf("等待并发 applyEdit 超时：got1=%d got2=%d", got1, got2)
		}
	}
	if got1 != 1 || got2 != 1 {
		t.Fatalf("got1=%d got2=%d，要各 1 次", got1, got2)
	}
	if err := <-err1; err != nil {
		t.Fatalf("w1 ExecuteCommand: %v", err)
	}
	if err := <-err2; err != nil {
		t.Fatalf("w2 ExecuteCommand: %v", err)
	}

	// 不发 applyEdit 的命令执行完后，其令牌经派发屏障清理，随后的主动 applyEdit 必须被拒绝
	f.SetSlow(lsp.MethodExecuteCommand, 0)
	if err := s.ExecuteCommand(context.Background(), run1); err != nil {
		t.Fatalf("run1 ExecuteCommand: %v", err)
	}
	// 等派发屏障执行后，服务器主动发 applyEdit 应被拒绝
	waitFor(t, "未使用令牌已清理", 2*time.Second, func() bool {
		res, err := f.ApplyEdit("after-run", map[string]any{"changes": map[string]any{string(lsp.FileURI(d1.Path)): []any{}}}, time.Second)
		return err == nil && !res.Applied
	})
}
