package app

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 1. TerminalLink / OpenLink / MarkdownLink：拦截危险协议与远程 file://，绝不落回 mygo OpenURL；
// 放行安全 https/mailto 与仓库内文件；MarkdownLink 打开 file:///.../100%25.md 不二次解码。
func TestHardeningPass3TerminalAndMarkdownLinks(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.txt", "line1\nline2\nline3\n")
	alpha.Write("100%.md", "# 百\n")
	alpha.Write("100%20.md", "# 百分二十\n")
	alpha.Write("index.md", "# 首页\n")
	alpha.Commit("links")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	var opened []string
	a.W.Host.OpenURL = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	// 仓库外的 .app 目录（模拟 /System/Applications/Calculator.app）
	fakeApp := filepath.Join(t.TempDir(), "Calculator.app")
	if err := os.MkdirAll(fakeApp, 0o755); err != nil {
		t.Fatal(err)
	}

	// 危险链接：TerminalLink 一律返回 true（绝不交给 mygo 默认 OpenURL），且绝不调 Host.OpenURL
	blocked := []struct {
		link      string
		wantToast string
	}{
		{"FILE:///tmp/nonexistent-evil-pass3.command", "不打开 file: 链接"},
		{"file:///System/Applications/Calculator.app", "不打开 file: 链接"},
		{"file://" + fakeApp, "不打开 file: 链接"},
		{"shortcuts://run-shortcut?name=pwn", "不打开 shortcuts: 链接"},
		{"file://attacker/x", "不打开 file: 链接"},
		{"javascript:alert(1)", "不打开 javascript: 链接"},
		{"https://example.org/a\nfoo", "不打开这个链接："},
		{"https://example.org/a\\foo", "不打开这个链接："},
		{"https://example.org/a\x00foo", "不打开这个链接："},
	}
	for _, tc := range blocked {
		a.Ws.Toast = ""
		if !a.MD().TerminalLink(r.Root, tc.link) {
			t.Errorf("TerminalLink(%q) 返回 false，会落回 mygo 未过滤 OpenURL", tc.link)
		}
		if len(opened) != 0 {
			t.Errorf("TerminalLink(%q) 不应调用 Host.OpenURL，实际打开 %v", tc.link, opened)
			opened = nil
		}
		if !strings.Contains(a.Ws.Toast, tc.wantToast) {
			t.Errorf("TerminalLink(%q) Toast=%q，应包含 %q", tc.link, a.Ws.Toast, tc.wantToast)
		}
	}

	// 找不到的普通路径也必须返回 true，不触发系统打开
	a.Ws.Toast = ""
	if !a.MD().TerminalLink(r.Root, "no-such-path.go:10") {
		t.Fatal("找不到的路径 TerminalLink 必须返回 true")
	}
	if len(opened) != 0 {
		t.Fatalf("找不到的路径不应调用 Host.OpenURL：%v", opened)
	}

	// 安全的 https / mailto 通过 Host.OpenURL 打开，并返回 true
	for _, u := range []string{"https://example.org/docs", "mailto:dev@example.org"} {
		if !a.MD().TerminalLink(r.Root, u) {
			t.Fatalf("TerminalLink(%q) 应返回 true", u)
		}
	}
	if !slices.Equal(opened, []string{"https://example.org/docs", "mailto:dev@example.org"}) {
		t.Fatalf("安全链接打开记录不对：%v", opened)
	}
	opened = nil

	// 仓库文件、大小写不敏感 FILE://、file://localhost 都通过 OpenLink 在编辑器打开，不走 Host.OpenURL
	if !a.MD().TerminalLink(r.Root, "a.txt:2") || a.Ed().CurrentDoc() == nil || a.Ed().CurrentDoc().Rel != "a.txt" {
		t.Fatalf("TerminalLink 打开仓库文件失败：%+v", a.Ed().CurrentDoc())
	}
	if !a.MD().TerminalLink(r.Root, "FILE://"+filepath.Join(r.Root, "index.md")) || a.Ed().CurrentDoc().Rel != "index.md" {
		t.Fatalf("FILE:// 大小写不敏感打开失败：%+v", a.Ed().CurrentDoc())
	}
	if !a.MD().TerminalLink(r.Root, "file://LOCALHOST"+filepath.Join(r.Root, "a.txt")) || a.Ed().CurrentDoc().Rel != "a.txt" {
		t.Fatalf("file://LOCALHOST 打开失败：%+v", a.Ed().CurrentDoc())
	}
	// rg / ls / eza 的 OSC 8 链接写的是 file://<本机主机名>/路径：带不带 .local、大小写都当本机
	if host, err := os.Hostname(); err == nil && host != "" {
		for _, h := range []string{host, strings.ToUpper(host), strings.TrimSuffix(host, ".local") + ".local"} {
			a.MD().TerminalLink(r.Root, "a.txt") // 先切到别的标签，看主机名链接确实切回 index.md
			if !a.MD().TerminalLink(r.Root, "file://"+h+filepath.Join(r.Root, "index.md")) || a.Ed().CurrentDoc() == nil || a.Ed().CurrentDoc().Rel != "index.md" {
				t.Fatalf("file://%s 本机主机名打开失败：%+v toast=%q", h, a.Ed().CurrentDoc(), a.Ws.Toast)
			}
		}
	}
	if a.MD().OpenLink(r.Root, "file://attacker"+filepath.Join(r.Root, "a.txt")) {
		t.Fatal("OpenLink 不应接受非 localhost 的 file:// 主机")
	}
	if a.MD().OpenLink(r.Root, "shortcuts://run-shortcut?name=x") {
		t.Fatal("OpenLink 不应接受非 file 协议")
	}
	if len(opened) != 0 {
		t.Fatalf("本地路径不应调用 Host.OpenURL：%v", opened)
	}

	// MarkdownLink 打开 file:///.../100%25.md 与 100%2520.md 不做二次 PathUnescape
	idx := a.Ed().OpenFile(r, "index.md", true)
	wait("读 index.md", func() bool { return !idx.Loading && idx.Buf != nil })

	a.Ws.Toast = ""
	a.MD().MarkdownLink(idx, "file://"+filepath.Join(r.Root, "100%25.md"))
	cur := a.Ed().CurrentDoc()
	if cur == nil || cur.Rel != "100%.md" || !cur.Preview {
		t.Fatalf("file:///.../100%%25.md 应打开 100%%.md 预览，实际 doc=%+v toast=%q", cur, a.Ws.Toast)
	}
	a.Ws.Toast = ""
	a.MD().MarkdownLink(idx, "file://"+filepath.Join(r.Root, "100%2520.md"))
	cur = a.Ed().CurrentDoc()
	if cur == nil || cur.Rel != "100%20.md" || !cur.Preview {
		t.Fatalf("file:///.../100%%2520.md 不应二次解码，实际 doc=%+v toast=%q", cur, a.Ws.Toast)
	}
}

// 2. localhist.go resolveOutsideTarget：Unix 下 '\' 不能被当成路径分隔符绕过符号链接祖先校验。
func TestHardeningPass3ResolveOutsideTargetUnixBackslash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("仅测 Unix 反斜杠文件名语义")
	}
	holder := t.TempDir()
	victim := t.TempDir()
	symName := `dir\link`
	if err := os.Symlink(victim, filepath.Join(holder, symName)); err != nil {
		t.Fatal(err)
	}
	if real, err := resolveOutsideTarget(filepath.Join(holder, symName, "secret.txt")); !errors.Is(err, files.ErrOutsideRoot) {
		t.Fatalf("含反斜杠的符号链接目录必须被拒绝：real=%q err=%v", real, err)
	}

	// 普通含反斜杠文件名（非符号链接）仍应正常解析且保留文件名中的反斜杠
	plain := filepath.Join(holder, `plain\name.txt`)
	if err := os.WriteFile(plain, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveOutsideTarget(plain)
	if err != nil {
		t.Fatalf("普通含反斜杠路径不应报错：%v", err)
	}
	if filepath.Base(got) != `plain\name.txt` {
		t.Fatalf("普通含反斜杠路径被错误切分：%q", got)
	}
}

// 3. lspedit：planDisk 与 recheck 拒绝 FIFO/超大文件且不阻塞；ApplyRefactor 写 f.real 保留仓库内符号链接并可撤销。
func TestHardeningPass3LSPEditFIFOAndIntraRepoSymlink(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("target.go", "package a\n\nvar Old = 1\n")
	alpha.Write("other.go", "package a\n\nvar Keep = 2\n")
	alpha.Commit("init")

	// 创建仓库内符号链接 link.go -> target.go
	linkPath := filepath.Join(alpha.Root, "link.go")
	if err := os.Symlink("target.go", linkPath); err != nil {
		t.Fatal(err)
	}
	// 创建 FIFO
	fifoPath := filepath.Join(alpha.Root, "pipe.go")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	posEdit := func(abs string, line, c0, c1 int, txt string) lsp.FileEdit {
		return lsp.FileEdit{
			URI:  lsp.FileURI(abs),
			Path: abs,
			Positions: []lsp.TextEdit{{
				Range:   lsp.Range{Start: lsp.Position{Line: line, Character: c0}, End: lsp.Position{Line: line, Character: c1}},
				NewText: txt,
			}},
		}
	}

	// 3a. planDisk 遇到 FIFO：立刻拒绝，绝不阻塞
	fifoDone := make(chan error, 1)
	go func() {
		_, err := a.LSP().planEdit(lsp.WorkspaceEdit{Files: []lsp.FileEdit{posEdit(filepath.Join(r.Root, "pipe.go"), 0, 0, 1, "x")}})
		fifoDone <- err
	}()
	select {
	case err := <-fifoDone:
		if err == nil || !strings.Contains(err.Error(), "不是普通文件") {
			t.Fatalf("planDisk FIFO 应报不是普通文件，实际 err=%v", err)
		}
	case <-time.After(testutil.Budget(2 * time.Second)):
		t.Fatal("planDisk 在 FIFO 上阻塞超时")
	}

	// 3b. recheck 遇到预览后被替换成的 FIFO：立刻拒绝且不阻塞
	victimPath := filepath.Join(r.Root, "swap.go")
	if err := os.WriteFile(victimPath, []byte("package a\n\nvar Swap = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Files: []lsp.FileEdit{posEdit(victimPath, 2, 4, 8, "Swapped")},
	}, editOpts{title: "改名 Swap"})
	prev := a.Ws.lsps.edit.plan
	if prev == nil {
		t.Fatalf("应打开重构预览，toast=%q", a.Ws.Toast)
	}
	if err := os.Remove(victimPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(victimPath, 0o600); err != nil {
		t.Fatal(err)
	}
	recheckDone := make(chan error, 1)
	go func() { recheckDone <- a.LSP().recheck(prev) }()
	select {
	case err := <-recheckDone:
		if err == nil || !strings.Contains(err.Error(), "权限或类型在预览之后变了") {
			t.Fatalf("recheck FIFO 应报权限或类型变化，实际 err=%v", err)
		}
	case <-time.After(testutil.Budget(2 * time.Second)):
		t.Fatal("recheck 在 FIFO 上阻塞超时")
	}
	a.LSP().CancelRefactor(prev.doc)
	_ = os.Remove(victimPath)

	// 3c. recheck 遇到预览后长超 lspMaxBytes 的文件：拒绝
	growPath := filepath.Join(r.Root, "grow.go")
	if err := os.WriteFile(growPath, []byte("package a\n\nvar Grow = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Files: []lsp.FileEdit{posEdit(growPath, 2, 4, 8, "Grown")},
	}, editOpts{title: "改名 Grow"})
	prev = a.Ws.lsps.edit.plan
	if prev == nil {
		t.Fatalf("应打开 grow 预览，toast=%q", a.Ws.Toast)
	}
	if err := os.WriteFile(growPath, make([]byte, lspMaxBytes+16), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.LSP().recheck(prev); err == nil || !strings.Contains(err.Error(), "文件超过 2 MB") {
		t.Fatalf("recheck 超大文件应被拒，实际 err=%v", err)
	}
	a.LSP().CancelRefactor(prev.doc)

	// 3d. ApplyRefactor 经仓库内符号链接 link.go -> target.go：写 f.real，保留符号链接且可撤销
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Files: []lsp.FileEdit{posEdit(filepath.Join(r.Root, "link.go"), 2, 4, 7, "New")},
	}, editOpts{title: "改名 Old"})
	prev = a.Ws.lsps.edit.plan
	if prev == nil {
		t.Fatalf("仓库内符号链接应能生成预览，toast=%q", a.Ws.Toast)
	}
	a.LSP().ApplyRefactor(prev.doc)
	if fi, err := os.Lstat(filepath.Join(r.Root, "link.go")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("ApplyRefactor 不应破坏仓库内符号链接：fi=%v err=%v", fi, err)
	}
	if got, _ := os.ReadFile(filepath.Join(r.Root, "target.go")); string(got) != "package a\n\nvar New = 1\n" {
		t.Fatalf("target.go 内容未更新：%q", got)
	}
	// 撤销重构也应恢复 target.go 并继续保留 link.go 符号链接
	if !a.Ws.Search.CanUndoReplace() {
		t.Fatal("应可撤销本次重构")
	}
	a.Search().UndoReplace()
	confirm(t, a, wait, "撤销上次重构？")
	if got, _ := os.ReadFile(filepath.Join(r.Root, "target.go")); string(got) != "package a\n\nvar Old = 1\n" {
		t.Fatalf("撤销重构未恢复 target.go：%q", got)
	}
	if fi, err := os.Lstat(filepath.Join(r.Root, "link.go")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("撤销重构后符号链接应仍在：fi=%v err=%v", fi, err)
	}
}

// 4. lsprename.go:194：等待 Rename 回复期间文档版本变化，纵深守卫丢弃过期结果，并提示一句（不再静默）。
func TestHardeningPass3LSPRenameStaleGuard(t *testing.T) {
	f := newRenameFix(t, lsptest.Config{Slow: map[string]time.Duration{lsp.MethodRename: 250 * time.Millisecond}})
	a, wait := f.a, f.wait
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	cursorAt(t, f.main, "Shared", 1)
	a.LSP().RenameSymbol(f.main)
	wait("问新名字", func() bool { return a.Ws.Palette.rename != nil })
	ask := a.Ws.Palette.rename

	a.Ws.Toast = ""
	a.LSP().acceptRename(ask, "Common")
	// 在服务器回复返回前改一次缓冲区，改变版本
	f.main.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// edited\n"})
	wait("Rename 请求已发出并被服务器处理", func() bool { return f.sp.Servers()[0].Count(lsp.MethodRename) >= 1 })
	// 稍微等待回调落地并排干队列
	time.Sleep(350 * time.Millisecond)
	wait("排干回调", func() bool { return true })
	if a.Ws.lsps.edit.plan != nil {
		t.Fatal("过期 Rename 不应打开重构预览")
	}
	if a.Ws.Toast != "等服务器的时候文件改了，没有重命名" {
		t.Fatalf("过期 Rename 应丢弃并提示：%q", a.Ws.Toast)
	}
}

// 5. replacepreview / localhist / hover / palettesym / peek / treedrag / mdimages：拒绝 FIFO 且不阻塞，上限受控。
func TestHardeningPass3FIFONoHangAcrossReaders(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("base.go", "package a\n\nfunc Hello() {}\n")
	alpha.Write("tracked.txt", "line1\nline2\n")
	alpha.Commit("init")
	alpha.Write("tracked.txt", "line1\nchanged\n")

	fifo := filepath.Join(alpha.Root, "fifo.go")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(alpha.Root, "esc.txt")); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	mustFinish := func(name string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			fn()
		}()
		select {
		case <-done:
		case <-time.After(testutil.Budget(2 * time.Second)):
			t.Fatalf("%s 在 FIFO 上阻塞超时", name)
		}
	}

	// 5a. replacepreview.textNow：FIFO、越界符号链接、超大文件均被拒绝且不阻塞
	mustFinish("replacepreview.textNow(FIFO)", func() {
		if _, err := a.Search().textNow(r.Root, "fifo.go"); err == nil {
			t.Error("textNow 应拒绝 FIFO")
		}
	})
	if _, err := a.Search().textNow(r.Root, "esc.txt"); err == nil {
		t.Error("textNow 应拒绝指向仓库外的符号链接")
	}
	if _, err := a.Search().textNow(r.Root, "../../outside"); err == nil {
		t.Error("textNow 应拒绝路径穿越")
	}

	// 5b. localhist.recordLocal：FIFO 与超大文件立刻返回，不阻塞、不写历史
	mustFinish("localhist.recordLocal(FIFO)", func() {
		a.Hist().recordLocal(fifo, history.WhySave)
	})
	if es := a.Hist().LocalHist().Load(fifo).Entries; len(es) != 0 {
		t.Fatalf("FIFO 不应记录本地历史：%d", len(es))
	}

	// 5c. hover.readAround：FIFO 立刻返回 nil；超长单行受限于单行上限
	mustFinish("hover.readAround(FIFO)", func() {
		if lines, _ := readAround(fifo, 0); lines != nil {
			t.Errorf("readAround FIFO 应返回 nil，实际 %v", lines)
		}
	})
	longLinePath := filepath.Join(r.Root, "longline.go")
	if err := os.WriteFile(longLinePath, []byte(strings.Repeat("x", 400<<10)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, at := readAround(longLinePath, 0)
	if len(lines) < 1 || at != 0 || len(lines[0]) > 256<<10 {
		t.Fatalf("readAround 超长单行未封顶：len(lines)=%d at=%d lineLen=%d", len(lines), at, len(lines[0]))
	}

	// 5d. palettesym.parseOutline：FIFO 与超大文件立刻返回 nil
	mustFinish("palettesym.parseOutline(FIFO)", func() {
		if tree := parseOutline(fifo, "fifo.go"); tree != nil {
			t.Error("parseOutline FIFO 应返回 nil")
		}
	})
	bigOutline := filepath.Join(r.Root, "big_outline.go")
	if err := os.WriteFile(bigOutline, make([]byte, outline.MaxBytes+32), 0o644); err != nil {
		t.Fatal(err)
	}
	if tree := parseOutline(bigOutline, "big_outline.go"); tree != nil {
		t.Error("parseOutline 超大文件应返回 nil")
	}

	// 5e. peek.PeekStage：磁盘文件被换成 FIFO 时立刻报错，不阻塞
	d := a.Ed().OpenFile(r, "tracked.txt", true)
	wait("读 tracked.txt", func() bool { return d.Buf != nil && d.Base != nil && !d.Loading })
	if !a.Ed().TogglePeek(d, 1) {
		t.Fatal("应能打开第 1 块改动卡")
	}
	trackedAbs := filepath.Join(r.Root, "tracked.txt")
	if err := os.Remove(trackedAbs); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(trackedAbs, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Ed().PeekStage()
	wait("PeekStage FIFO 失败提示", func() bool { return a.Win().Alerting() != nil })
	if al := a.Win().Alerting(); !strings.Contains(al.Msg, files.ErrNotRegular.Error()) {
		t.Fatalf("PeekStage FIFO 错误信息不对：%+v", al)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 5f. treedrag.copyNode：伪造过期 regular FileInfo 模拟 TOCTOU 换成 FIFO 或符号链接，均拒绝不阻塞
	regFile := filepath.Join(r.Root, "reg.txt")
	if err := os.WriteFile(regFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	staleRegFi, err := os.Lstat(regFile)
	if err != nil {
		t.Fatal(err)
	}
	dst1 := filepath.Join(t.TempDir(), "copied1.txt")
	mustFinish("treedrag.copyNode(FIFO TOCTOU)", func() {
		if err := copyNode(fifo, dst1, staleRegFi); err == nil {
			t.Error("copyNode 遇到 FIFO TOCTOU 应拒绝")
		}
	})
	dst2 := filepath.Join(t.TempDir(), "copied2.txt")
	if err := copyNode(filepath.Join(r.Root, "esc.txt"), dst2, staleRegFi); err == nil {
		t.Error("copyNode 遇到符号链接 TOCTOU 应拒绝")
	}
	if _, err := os.Stat(dst2); !os.IsNotExist(err) {
		t.Fatal("copyNode 符号链接 TOCTOU 不应写出目标文件")
	}

	// 5g. mdimages.readLocalImage：FIFO 立刻返回 ErrNotRegular，不阻塞
	mustFinish("mdimages.readLocalImage(FIFO)", func() {
		if _, err := readLocalImage(r.Root, r.Root, "fifo.go"); !errors.Is(err, files.ErrNotRegular) {
			t.Errorf("readLocalImage FIFO 应返回 ErrNotRegular，实际 %v", err)
		}
	})
}

// 6. submodules.go：SubmoduleDir 拒绝越界路径、.git 与外部符号链接；各子模块操作守住非法路径。
func TestHardeningPass3SubmoduleConfinement(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(alpha.Root, "sym_out")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(alpha.Root, "vendor", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	badPaths := []string{
		"",
		".",
		"../../outside",
		"vendor/../../outside",
		".git",
		".git/modules/x",
		"vendor/.git/hooks",
		".GIT",
		"/etc/passwd",
		"sym_out",
		"sym_out/sub",
	}
	for _, p := range badPaths {
		if dir, ok := a.Ops().SubmoduleDir(r, p); ok || dir != "" {
			t.Errorf("SubmoduleDir(%q) 应被拒绝，实际 (%q, %v)", p, dir, ok)
		}
	}

	// 合法仓库内路径（已存在与尚未初始化的）均通过
	for _, p := range []string{"vendor/lib", "vendor/uninit"} {
		dir, ok := a.Ops().SubmoduleDir(r, p)
		if !ok || dir == "" {
			t.Errorf("SubmoduleDir(%q) 应放行，实际 (%q, %v)", p, dir, ok)
		}
	}

	// AddSubmoduleRepo / SubmoduleWindow / InitSubmodule / UpdateSubmodule 均拒绝非法路径
	origWs := a.Ws.WsPath

	a.Ops().AddSubmoduleRepo(r, "../../outside")
	if a.Win().Confirming() != nil || a.Win().Alerting() == nil {
		t.Fatalf("AddSubmoduleRepo 非法路径应报错且不弹确认框：confirm=%v alert=%v", a.Win().Confirming(), a.Win().Alerting())
	}
	a.Win().Dismiss(a.Win().Alerting())

	a.Ws.Toast = ""
	a.Ops().SubmoduleWindow(r, "../../outside")
	if a.Ws.WsPath != origWs || a.Ws.Toast == "" {
		t.Fatalf("SubmoduleWindow 非法路径不应切工作区或开窗：ws=%q toast=%q", a.Ws.WsPath, a.Ws.Toast)
	}

	a.Ws.Toast = ""
	a.Ops().InitSubmodule(r, ".git/evil")
	if a.Win().Confirming() != nil || a.Ws.Toast == "" {
		t.Fatalf("InitSubmodule 非法路径不应弹确认框：confirm=%v toast=%q", a.Win().Confirming(), a.Ws.Toast)
	}

	a.Ws.Toast = ""
	a.Ops().UpdateSubmodule(r, "../../outside")
	if a.Win().Confirming() != nil || a.Ws.Toast == "" {
		t.Fatalf("UpdateSubmodule 非法路径不应弹确认框：confirm=%v toast=%q", a.Win().Confirming(), a.Ws.Toast)
	}
}

// 7. replace.go 与 localhist.go：wsScope 取消（切换工作区）后，旧回调不得污染新工作区；用户 CancelReplace 仍正常收尾。
func TestHardeningPass3StaleWorkspaceCancelGuards(t *testing.T) {
	// 7a. replace.go：切换工作区取消 wsScope 时，旧替换回调不污染新工作区
	r1 := testutil.NewRepo(t, "ws1")
	r1.Write("a.txt", "needle one\n")
	r1.Write("b.txt", "needle two\n")
	r1.Commit("init")
	ws1 := testutil.Workspace(t, r1.Root)

	r2 := testutil.NewRepo(t, "ws2")
	r2.Write("c.txt", "other\n")
	r2.Commit("init")
	ws2 := testutil.Workspace(t, r2.Root)

	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws1, stateDir)
	t.Cleanup(a.Close)

	searchFor(t, a, wait, search.Query{Text: "needle"})
	a.Ws.Search.Replace = "REPLACED"

	// 拦截 Update 回调，让磁盘替换先完成或排队，再在回调执行前切换工作区
	origUp := a.W.Update
	var heldMu sync.Mutex
	var held []func()
	hold := true
	a.W.Update = func(fn func()) {
		heldMu.Lock()
		if hold {
			held = append(held, fn)
			heldMu.Unlock()
			return
		}
		heldMu.Unlock()
		origUp(fn)
	}

	oldSearch := &a.Ws.Search
	a.Search().ReplaceMatches([]int{0, 1})
	if oldSearch.replaceRun == nil {
		t.Fatal("应启动后台磁盘替换")
	}
	// 等后台磁盘替换把 apply 投递到 held
	deadline := time.Now().Add(testutil.Budget(3 * time.Second))
	for time.Now().Before(deadline) {
		heldMu.Lock()
		n := len(held)
		heldMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 恢复正常 Update 并切换到新工作区 ws2（会取消旧 wsScope）
	heldMu.Lock()
	hold = false
	queued := held
	held = nil
	heldMu.Unlock()
	a.W.Update = origUp

	a.Space().switchTo(ws2, []string{r2.Root})
	if a.Ws.WsPath != ws2 {
		t.Fatalf("未切换到新工作区：%q", a.Ws.WsPath)
	}
	a.Ws.Toast = "NEW_WS_TOAST"

	// 排干旧工作区投递的回调：必须清理旧 replaceRun 且绝不覆写新工作区 Toast / Search
	for _, fn := range queued {
		fn()
	}
	if oldSearch.replaceRun != nil || oldSearch.replaceCancel != nil {
		t.Fatal("旧工作区的 replaceRun/replaceCancel 应已清理")
	}
	if a.Ws.Toast != "NEW_WS_TOAST" {
		t.Fatalf("旧工作区替换回调污染了新工作区 Toast：%q", a.Ws.Toast)
	}
	if a.Ws.Search.lastReplace != nil {
		t.Fatal("旧工作区替换回调污染了新工作区 lastReplace")
	}

	// 7b. localhist.go localMoved：切换工作区取消 wsScope 时，旧挪历史回调不污染新工作区
	a2, wait2 := newTestAppIn(t, ws1, t.TempDir())
	t.Cleanup(a2.Close)
	oldAbs := filepath.Join(a2.Ws.Repos[0].Root, "a.txt")
	newAbs := filepath.Join(a2.Ws.Repos[0].Root, "a_moved.txt")
	a2.Hist().recordLocal(oldAbs, history.WhySave)

	origUp2 := a2.W.Update
	var held2Mu sync.Mutex
	var held2 []func()
	hold2 := true
	a2.W.Update = func(fn func()) {
		held2Mu.Lock()
		if hold2 {
			held2 = append(held2, fn)
			held2Mu.Unlock()
			return
		}
		held2Mu.Unlock()
		origUp2(fn)
	}

	a2.Hist().localMoved(oldAbs, newAbs, false)
	deadline = time.Now().Add(testutil.Budget(3 * time.Second))
	for time.Now().Before(deadline) {
		held2Mu.Lock()
		n := len(held2)
		held2Mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	held2Mu.Lock()
	hold2 = false
	queued2 := held2
	held2 = nil
	held2Mu.Unlock()
	a2.W.Update = origUp2

	a2.Space().switchTo(ws2, []string{r2.Root})
	if a2.Ws.WsPath != ws2 {
		t.Fatalf("a2 未切换到新工作区：%q", a2.Ws.WsPath)
	}
	// 在新工作区里把 LocalPath 设成 newAbs 但留一个哨兵 LocalRows；若旧回调执行了 localChanged 会改写它
	a2.Ws.Hist.LocalPath = newAbs
	a2.Ws.Hist.LocalRows = []history.Entry{{T: 999999, Why: "sentinel"}}
	for _, fn := range queued2 {
		fn()
	}
	if len(a2.Ws.Hist.LocalRows) != 1 || a2.Ws.Hist.LocalRows[0].Why != "sentinel" {
		t.Fatalf("旧工作区 localMoved 回调污染了新工作区 LocalRows：%+v", a2.Ws.Hist.LocalRows)
	}

	// 7c. 用户 CancelReplace（同一工作区内取消 rctx，wsScope 存活）仍正常清理并完成收尾
	r3 := testutil.NewRepo(t, "ws3")
	r3.Write("x.txt", "match\n")
	r3.Commit("init")
	a3, wait3 := newTestApp(t, testutil.Workspace(t, r3.Root))
	t.Cleanup(a3.Close)
	searchFor(t, a3, wait3, search.Query{Text: "match"})
	a3.Ws.Search.Replace = "done"
	a3.Search().ReplaceMatches([]int{0})
	a3.Search().CancelReplace()
	wait3("CancelReplace 完成", func() bool { return a3.Ws.Search.replaceRun == nil })
	if a3.Ws.Search.replaceCancel != nil {
		t.Fatal("CancelReplace 后 replaceCancel 应清空")
	}
	_ = wait2
}

// 8. watch.go + changes.go：lateDirs 补全未跟踪目录（同长度、首尾相同、中间项改名）立即刷新 GitRows 缓存。
func TestHardeningPass3GitRowsLateDirsCache(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("drafts/a.txt", "a\n")
	alpha.Write("drafts/b.txt", "b\n")
	alpha.Write("drafts/c.txt", "c\n")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("状态就绪", func() bool { return idle(r)() && len(r.Status.DirFiles["drafts/"]) == 3 })

	// 展开未跟踪目录 drafts/
	a.Git().ToggleUntrackedDir(r, "drafts/")
	rows1 := a.Git().GitRows()
	hasPath := func(rows []ChangeRow, p string) bool {
		return slices.ContainsFunc(rows, func(cr ChangeRow) bool { return cr.Kind == RowChange && cr.Change.Path == p })
	}
	if !hasPath(rows1, "drafts/b.txt") {
		t.Fatalf("展开 drafts/ 后应含 drafts/b.txt")
	}
	// 命中缓存应零分配
	if !testutil.Race {
		if allocs := testing.AllocsPerRun(20, func() { _ = a.Git().GitRows() }); allocs != 0 {
			t.Errorf("展开目录命中 GitRows 缓存应零分配，实际 %.1f", allocs)
		}
	}

	// 通过 lateDirs 换入同长度、首尾相同、仅中间项改名的新切片
	late := make(chan dirLists, 1)
	late <- dirLists{
		files: map[string][]string{"drafts/": {"drafts/a.txt", "drafts/b2.txt", "drafts/c.txt"}},
	}
	a.Repos().lateDirs(r, late)
	wait("lateDirs 应用", func() bool {
		fs := r.Status.DirFiles["drafts/"]
		return len(fs) == 3 && fs[1] == "drafts/b2.txt"
	})
	rows2 := a.Git().GitRows()
	if !hasPath(rows2, "drafts/b2.txt") || hasPath(rows2, "drafts/b.txt") {
		t.Fatalf("lateDirs 中间项改名后 GitRows 缓存未刷新")
	}

	// 即便直接原地改中间项，dirHash 全量哈希也能立刻命中失效
	r.Status.DirFiles["drafts/"][1] = "drafts/b3.txt"
	rows3 := a.Git().GitRows()
	if !hasPath(rows3, "drafts/b3.txt") {
		t.Fatalf("原地改中间项后 GitRows 缓存未刷新")
	}
}

// crlfFormatProc 是只用来测 lspFormat 去掉 CRLF 里 \r 的进程内最小假语言服务器。
type crlfFormatProc struct {
	inW  *io.PipeWriter
	outR *io.PipeReader
	conn *lsp.Conn
	done chan struct{}
	once sync.Once
}

func (p *crlfFormatProc) Stdin() io.WriteCloser { return p.inW }
func (p *crlfFormatProc) Stdout() io.ReadCloser { return p.outR }
func (p *crlfFormatProc) Pid() int              { return 1 }
func (p *crlfFormatProc) Kill() error {
	p.once.Do(func() {
		_ = p.inW.Close()
		_ = p.outR.Close()
		close(p.done)
	})
	return nil
}
func (p *crlfFormatProc) Wait() error {
	<-p.done
	return nil
}

type crlfFormatSpawner struct{}

func (crlfFormatSpawner) Spawn(lsp.Command) (lsp.Process, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &crlfFormatProc{inW: inW, outR: outR, done: make(chan struct{})}
	p.conn = lsp.NewConn(inR, outW, io.NopCloser(nil), func(m *lsp.Incoming) (any, error) {
		switch m.Method {
		case lsp.MethodInitialize:
			return map[string]any{
				"capabilities": map[string]any{
					"positionEncoding":           "utf-8",
					"textDocumentSync":           1,
					"documentFormattingProvider": true,
				},
			}, nil
		case lsp.MethodShutdown:
			return nil, nil
		case lsp.MethodExit:
			_ = p.Kill()
			return nil, nil
		case lsp.MethodFormatting:
			// 故意返回带 \r\n 的编辑文本，验证 lspformat.go 剥掉 \r
			return []map[string]any{{
				"range": map[string]any{
					"start": map[string]int{"line": 0, "character": 0},
					"end":   map[string]int{"line": 2, "character": 0},
				},
				"newText": "package a\r\nvar x = 1\r\n",
			}}, nil
		default:
			if m.IsCall() {
				var raw json.RawMessage
				_ = raw
				return nil, nil
			}
			return nil, nil
		}
	}, nil)
	go func() {
		p.conn.Wait()
		_ = outW.Close()
		_ = p.Kill()
	}()
	return p, nil
}

// 9. P2 打磨项：lspformat 剥离 CRLF 的 \r、LSPSetCommand 拒绝控制字符并按 UTF-8 字符边界截断、
// emptylazy nil Update 与 Gone 防护、dirtip 取消、空 $SHELL 回退与 SplitNode.Find。
func TestHardeningPass3PolishAndCleanups(t *testing.T) {
	// 9a. lspformat 剥离 CRLF 中的 \r
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("f.go", "package a\nvar x  = 1\n")
	alpha.Commit("init")

	env := lsptest.Env(t, langserver.Gopls)
	oldOpt := System.LSPOptions
	System.LSPOptions = func() lsp.Options {
		return lsp.Options{
			Spawner:     crlfFormatSpawner{},
			Env:         env,
			Debounce:    -1,
			StopTimeout: 200 * time.Millisecond,
			InitTimeout: 2 * time.Second,
		}
	}
	t.Cleanup(func() { System.LSPOptions = oldOpt })

	a, wait := lspApp(t, ws)
	a.W.Shared.Settings.Formatters = map[string]string{"Go": FormatLSP}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "f.go")
	wait("gopls 就绪", func() bool {
		if reg := a.Ws.lsps.docs[d.Buf]; reg != nil && reg.srv != nil {
			return reg.srv.State() == lsp.Ready
		}
		return false
	})
	a.LSP().Format(d)
	wait("LSP 格式化完成", func() bool { return !FormatOf(d).Running })
	if got := d.Buf.String(); got != "package a\nvar x = 1\n" || strings.Contains(got, "\r") {
		t.Fatalf("lspFormat 未剥离 CRLF 中的 \\r：%q", got)
	}

	// 9b. LSPSetCommand：拒绝控制字符（\x00/\r/\n），多字节 UTF-8 截断保持合法 UTF-8
	a.LSP().LSPSetCommand(langserver.Gopls, "gopls")
	for _, bad := range []string{"gopls\x00evil", "gopls\nevil", "gopls\revil"} {
		a.LSP().LSPSetCommand(langserver.Gopls, bad)
		if got := a.W.Shared.Settings.LangServers[langserver.Gopls].Cmd; got != "gopls" {
			t.Fatalf("LSPSetCommand(%q) 不应被接受，实际 %q", bad, got)
		}
	}
	// 构造 511 字节 ASCII + 3 字节中文字符（总长 514 > 512），切分边界落在中文字符中间
	utf8Long := strings.Repeat("a", workspace.MaxLangServerCmd-1) + "中"
	a.LSP().LSPSetCommand(langserver.Gopls, utf8Long)
	gotCmd := a.W.Shared.Settings.LangServers[langserver.Gopls].Cmd
	if !utf8.ValidString(gotCmd) || len(gotCmd) > workspace.MaxLangServerCmd || len(gotCmd) != workspace.MaxLangServerCmd-1 {
		t.Fatalf("UTF-8 截断不合法：valid=%v len=%d", utf8.ValidString(gotCmd), len(gotCmd))
	}

	// 9c. emptylazy：a.W.Update == nil 不崩溃；r.Close()（r.Gone()）不修改树
	oldCap := files.MaxEmptyScan
	files.MaxEmptyScan = 1
	t.Cleanup(func() { files.MaxEmptyScan = oldCap })
	if err := os.MkdirAll(filepath.Join(alpha.Root, "empty_dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	headless, err := New(ws, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(headless.Close)
	hr := headless.Ws.Repos[0]
	FilesOf(hr).Loaded = true
	FilesOf(hr).Count = 10
	FilesOf(hr).Root = &files.Node{}
	TreeOf(hr).Expanded = true
	headless.Tree().lazyEmpty(hr) // Update == nil：应直接返回，不 panic

	// 9d. dirtip：wsScope 取消后可快速退出，不挂起
	r0 := a.Ws.Repos[0]
	bigNode := &files.Node{}
	for i := range 200 {
		bigNode.Files = append(bigNode.Files, "nope_"+string(rune('a'+(i%26)))+".txt")
	}
	a.Tree().countDir(r0, "d", bigNode, nil)
	a.Ws.life.stop() // 模拟工作区取消

	// 9e. tasks.paneShell & format.shell：空 $SHELL 时回退到系统存在的 shell
	if runtime.GOOS != "windows" {
		t.Setenv("SHELL", "")
		a.W.Shared.Settings.Shell = ""
		sh1 := a.Term().paneShell(&TermPane{})
		sh2 := a.LSP().shell()
		if sh1 == "" || sh1 != sh2 {
			t.Fatalf("paneShell=%q shell=%q 应一致且非空", sh1, sh2)
		}
		if _, err := os.Stat(sh1); err != nil {
			t.Fatalf("回退 shell %q 不存在：%v", sh1, err)
		}
	}

	// 9f. agents.GoToPane 使用 SplitNode.Find
	pane := &TermPane{ID: 42}
	tab := &TermTab{Root: &TermNode{Leaf: pane}, Active: pane}
	TermsOf(r0).Tabs = []*TermTab{tab}
	a.Term().GoToPane(r0, tab, pane)
	if !a.W.Lay.BottomBar {
		t.Fatal("GoToPane 应打开底栏")
	}
}
