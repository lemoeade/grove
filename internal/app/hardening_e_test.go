package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 1. symindex：打开超过 1 MiB 的大代码文件（d.Outline() 返回 nil）时，查工作区符号不能 panic。
func TestHardeningESymIndexNilOutline(t *testing.T) {
	r0 := testutil.NewRepo(t, "bigsym")
	r0.Write("small.go", "package p\n\nfunc SmallTarget() {}\n")
	// 超过 outline.MaxBytes（1 MiB）的 Go 文件：d.Outline() 返回 nil
	var big strings.Builder
	big.WriteString("package p\n\n")
	line := "// 填充一行用于超过大纲上限的注释内容\n"
	for big.Len() <= outline.MaxBytes+4096 {
		big.WriteString(line)
	}
	r0.Write("huge.go", big.String())
	r0.Commit("init")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return FilesOf(r).Loaded && !FilesOf(r).Loading })

	d := a.Ed().OpenFile(r, "huge.go", true)
	wait("读大文件", func() bool { return d.Buf != nil && !d.Loading })
	if d.Outline() != nil {
		t.Fatalf("期望超过 1 MiB 的文件 Outline() 为 nil，实际非 nil（len=%d）", d.Buf.Len())
	}

	// 不应 panic，且小文件的符号照常可查
	items, _ := a.LSP().workspaceSymbolItems("SmallTarget")
	wait("索引建完", func() bool { _, _, building := a.LSP().SymbolIndexBuilding(); return !building })
	items, _ = a.LSP().workspaceSymbolItems("SmallTarget")
	if !slices.ContainsFunc(items, func(it PaletteItem) bool { return it.Text == "SmallTarget" }) {
		t.Fatalf("未找到 SmallTarget：%v", items)
	}
}

// 2. lspedit：符号链接指向 .git、大写 .GIT、大小写不敏感去重、CRLF/LF 换行规范、
// recheck 拒绝预览期间打开的磁盘文件、ApplyRefactor 写盘失败立即停止不改后续文件。
func TestHardeningELSPEditSecurityAndLineEndings(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nvar X = 1\n")
	alpha.Write("crlf.go", "package a\r\n\r\nvar C = 1\r\n")
	alpha.Write("disk_open.go", "package a\n\nvar D = 1\n")
	alpha.Write("sub_fail/f1.go", "package s\n\nvar F = 1\n")
	alpha.Write("sub_ok/f2.go", "package s\n\nvar F = 1\n")
	if err := os.Symlink(filepath.Join(alpha.Root, ".git"), filepath.Join(alpha.Root, "link_git")); err != nil {
		t.Fatal(err)
	}
	alpha.Commit("init")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	root := a.Ws.Repos[0].Root
	at := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	pos := func(abs string, l, c0, c1 int, txt string) lsp.FileEdit {
		return lsp.FileEdit{URI: lsp.FileURI(abs), Path: abs, Positions: []lsp.TextEdit{{
			Range:   lsp.Range{Start: lsp.Position{Line: l, Character: c0}, End: lsp.Position{Line: l, Character: c1}},
			NewText: txt,
		}}}
	}

	// 2a. 经符号链接写入 .git 被拒绝
	a.Ws.Toast = ""
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files:    []lsp.FileEdit{pos(at("link_git/HEAD"), 0, 0, 1, "evil")},
	}, editOpts{title: "T"})
	if !strings.Contains(a.Ws.Toast, "在 .git 里面") || a.Ws.lsps.edit.plan != nil {
		t.Fatalf("符号链接指向 .git 未被拒：%q", a.Ws.Toast)
	}

	// 2b. 大写 .GIT 路径段被大小写不敏感拦截
	a.Ws.Toast = ""
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files:    []lsp.FileEdit{pos(filepath.Join(root, ".GIT", "HEAD"), 0, 0, 1, "evil")},
	}, editOpts{title: "T"})
	if !strings.Contains(a.Ws.Toast, "在 .git 里面") || a.Ws.lsps.edit.plan != nil {
		t.Fatalf("大写 .GIT 未被拒：%q", a.Ws.Toast)
	}

	// 2c. darwin/windows 上同一文件不同大小写路径去重拦截
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		a.Ws.Toast = ""
		a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
			Encoding: lsp.UTF8,
			Files:    []lsp.FileEdit{pos(at("a.go"), 0, 0, 1, "P"), pos(at("A.GO"), 0, 0, 1, "P")},
		}, editOpts{title: "T"})
		if !strings.Contains(a.Ws.Toast, "同一个文件出现了两次") || a.Ws.lsps.edit.plan != nil {
			t.Fatalf("大小写重复路径未被拒：%q", a.Ws.Toast)
		}
	}

	// 2d. 换行规范：CRLF 磁盘文件插入 LF 多行文本仍保住 \r\n；开着的 LF 缓冲区插入 CRLF 去掉 \r
	od := a.Ed().OpenFile(a.Ws.Repos[0], "a.go", true)
	wait("读 a.go", func() bool { return od.Buf != nil && !od.Loading })
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files: []lsp.FileEdit{
			{
				URI: lsp.FileURI(od.Abs), Path: od.Abs, Open: true, Holder: od.Buf, Version: od.Buf.Version(),
				Edits: []lsp.Edit{{Start: 0, End: len("package a"), NewText: "package a\r\n// crlf\r"}},
			},
			pos(at("crlf.go"), 2, 0, len("var C = 1"), "var C = 1\nvar C2 = 2"),
		},
	}, editOpts{title: "EOL"})
	if a.Ws.lsps.edit.plan == nil {
		t.Fatalf("未开预览：%q", a.Ws.Toast)
	}
	a.LSP().ApplyRefactor(a.Ws.lsps.edit.plan.doc)
	if strings.Contains(od.Buf.String(), "\r") {
		t.Fatalf("开着的缓冲区混入了 \\r：%q", od.Buf.String())
	}
	if !strings.Contains(od.Buf.String(), "package a\n// crlf\n") {
		t.Fatalf("开着的缓冲区内容不对：%q", od.Buf.String())
	}
	gotCRLF := diskOf(t, at("crlf.go"))
	if gotCRLF != "package a\r\n\r\nvar C = 1\r\nvar C2 = 2\r\n" {
		t.Fatalf("CRLF 磁盘文件没保住 CRLF：%q", gotCRLF)
	}
	a.Ed().RemoveDoc(od)

	// 2e. recheck：预览时没开着的磁盘文件，在按“应用”前在编辑器里打开了（哪怕没改过），必须拒绝覆盖磁盘
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files:    []lsp.FileEdit{pos(at("disk_open.go"), 2, 4, 5, "D2")},
	}, editOpts{title: "OpenRace"})
	prev := a.Ws.lsps.edit.plan.doc
	dOpen := a.Ed().OpenFile(a.Ws.Repos[0], "disk_open.go", true)
	wait("读 disk_open.go", func() bool { return dOpen.Buf != nil && !dOpen.Loading })
	a.LSP().ApplyRefactor(prev)
	if a.LSP().RefactorWhy(prev) == "" {
		t.Fatal("预览后打开的磁盘文件未被 recheck 拦截")
	}
	if diskOf(t, at("disk_open.go")) != "package a\n\nvar D = 1\n" {
		t.Fatal("被 recheck 拦截后磁盘仍被修改")
	}
	a.LSP().CancelRefactor(prev)
	a.Ed().RemoveDoc(dOpen)

	// 2f. ApplyRefactor：写第 K 个文件失败时立即停止，不继续写第 K+1 个文件
	a.LSP().applyWorkspaceEdit(lsp.WorkspaceEdit{
		Encoding: lsp.UTF8,
		Files: []lsp.FileEdit{
			pos(at("sub_fail/f1.go"), 2, 4, 5, "F2"),
			pos(at("sub_ok/f2.go"), 2, 4, 5, "F2"),
		},
	}, editOpts{title: "StopOnFail"})
	prev = a.Ws.lsps.edit.plan.doc
	// 用 macOS UF_IMMUTABLE（与 lspedit_darwin_test.go 相同）：权限位不变故 recheck 通过，但写盘时报 EPERM
	if err := syscall.Chflags(at("sub_fail/f1.go"), ufImmutable); err != nil {
		t.Skipf("设不了 uchg：%v", err)
	}
	t.Cleanup(func() { syscall.Chflags(at("sub_fail/f1.go"), 0) })
	a.LSP().ApplyRefactor(prev)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "重构没写完" {
		t.Fatalf("写失败未弹窗：%v %q toast=%q why=%q", a.Win().Alerting() != nil, a.Win().AlertShown().Title, a.Ws.Toast, a.LSP().RefactorWhy(prev))
	}
	if !strings.Contains(a.Win().AlertShown().Msg, "sub_fail/f1.go") || !strings.Contains(a.Win().AlertShown().Msg, "sub_ok/f2.go") {
		t.Fatalf("报错应列出失败文件与未应用的后续文件：%q", a.Win().AlertShown().Msg)
	}
	if got := diskOf(t, at("sub_ok/f2.go")); got != "package s\n\nvar F = 1\n" {
		t.Fatalf("第 K 个写盘失败后仍继续写了第 K+1 个文件：%q", got)
	}
}

// 3. lsp.go & format.go：lspTargets UTF-8 截断、lspDiagHome 放行 ..env、fish shell 引号转义。
func TestHardeningELSPAndFormatMisc(t *testing.T) {
	r0 := testutil.NewRepo(t, "misc")
	longLine := strings.Repeat("中文", 100) + "\n" // 600 字节多字节 UTF-8
	r0.Write("utf8.go", longLine)
	r0.Write("..env", "SECRET=1\n")
	r0.Commit("init")

	ts := lspTargets(lsp.Definition{
		Encoding: lsp.UTF8,
		Locations: []lsp.Location{{
			URI:   lsp.FileURI(filepath.Join(r0.Root, "utf8.go")),
			Range: lsp.Range{Start: lsp.Position{Line: 0, Character: 0}},
		}},
	})
	if len(ts) != 1 || !utf8.ValidString(ts[0].text) || len(ts[0].text) > 160 || !strings.HasSuffix(ts[0].text, "…") {
		t.Fatalf("lspTargets UTF-8 截断异常：%q (valid=%v len=%d)", ts[0].text, utf8.ValidString(ts[0].text), len(ts[0].text))
	}

	a, _ := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	envAbs := filepath.Join(r.Root, "..env")
	root, rel, ok := a.LSP().lspDiagHome(lsp.Diagnostics{Root: r.Root, Path: envAbs}, envAbs)
	if !ok || root != r.Root || rel != "..env" {
		t.Fatalf("lspDiagHome 误拒 ..env：root=%q rel=%q ok=%v", root, rel, ok)
	}

	// fish shell 格式化命令应对 \ 和 ' 做 fish 风格转义
	a.W.Shared.Settings.Shell = "/opt/homebrew/bin/fish"
	d := docs.NewFile(r.Root, `evil\';echo pwned;'.go`)
	d.Buf = text.NewBuffer("package a\n")
	a.W.Shared.Settings.Formatters = map[string]string{"纯文本": "fmt-tool {file}"}
	cmd, why := a.LSP().formatCommand(d)
	if why != "" {
		t.Fatalf("formatCommand 失败：%q", why)
	}
	if !strings.Contains(cmd, `\\\'`) {
		t.Fatalf("fish shell 未转义反斜杠与单引号：%s", cmd)
	}
}

// 4. mdimages：原生 SVG <text> 不唤醒 WebKit、SSRF 拦截、本地路径/file:/FIFO 拦截、data: URL 大小限制与哈希键。
func TestHardeningEMDImages(t *testing.T) {
	// 4a. 原生 SVG <text> 直接由 ui.ParseSVG 解析，绝不唤醒 WebKit Renderer
	var woke atomic.Int32
	rend := render.New(func() (render.Backend, error) {
		woke.Add(1)
		return nil, errors.New("should not wake webkit")
	}, func() {})
	t.Cleanup(rend.Close)

	badge := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="20"><rect width="120" height="20" fill="#555"/><text x="60" y="14" fill="#fff">passing</text></svg>`)
	img := decodeImage(badge, rend, 2)
	if img.Err != nil || img.Src == nil {
		t.Fatalf("原生解析带 <text> 的 SVG 失败：%+v", img)
	}
	if _, ok := img.Src.(*ui.SVG); !ok {
		t.Fatalf("带 <text> 的 SVG 应返回 *ui.SVG，实际 %T", img.Src)
	}
	if woke.Load() != 0 {
		t.Fatalf("带 <text> 的 SVG 仍唤醒了 WebKit（%d 次）", woke.Load())
	}

	// 4b. SSRF IP 拦截：本机、链路本地（云元数据）、多播、保留段拦；内网和 100.64/10（Tailscale）放行
	blockedIPs := []string{
		"127.0.0.1", "127.255.0.1", "::1",
		"169.254.169.254", "fe80::1",
		"224.0.0.1", "ff02::1",
		"0.0.0.0", "::",
		"240.0.0.1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254",
	}
	for _, s := range blockedIPs {
		ip := netip.MustParseAddr(s)
		if isSafeImageIP(ip) {
			t.Errorf("非公网 IP %s 应被拦截", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111",
		"10.0.0.1", "172.16.0.1", "192.168.1.1", "fc00::1", "fd12:3456::1", "100.64.0.1", "100.100.100.100", "::ffff:10.0.0.1"} {
		ip := netip.MustParseAddr(s)
		if !isSafeImageIP(ip) {
			t.Errorf("公网 / 内网 IP %s 被误拦", s)
		}
	}

	// CheckRedirect：拒绝重定向到 http:// 与超过 5 次重定向
	httpReq, _ := http.NewRequest(http.MethodGet, "http://example.com/a.png", nil)
	if err := imageClient.CheckRedirect(httpReq, []*http.Request{{}}); err == nil {
		t.Error("CheckRedirect 应拒绝降级到 http://")
	}
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://example.com/a.png", nil)
	if err := imageClient.CheckRedirect(httpsReq, make([]*http.Request, 5)); err == nil {
		t.Error("CheckRedirect 应拒绝超过 5 次重定向")
	}
	// fetchImage 拒绝 http:// 与回环地址
	if _, err := fetchImage("http://example.com/a.png"); err == nil {
		t.Error("fetchImage 应拒绝 http://")
	}
	if _, err := fetchImage("https://127.0.0.1:1/a.png"); err == nil {
		t.Error("fetchImage 应拒绝 127.0.0.1")
	}

	// 4c. 本地路径限制：拒绝 file:、绝对路径、仓库外逃逸、.git、FIFO；允许同仓库相对 ../assets/ok.png
	r0 := testutil.NewRepo(t, "mdsec")
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 2, 2)))
	r0.Write("assets/ok.png", pngBuf.String())
	r0.Write("docs/guide.md", "# guide\n")
	outside := filepath.Join(t.TempDir(), "secret.png")
	_ = os.WriteFile(outside, pngBuf.Bytes(), 0o644)
	_ = os.Symlink(outside, filepath.Join(r0.Root, "docs", "esc.png"))
	fifo := filepath.Join(r0.Root, "docs", "pipe.png")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	r0.Commit("init")

	a, _ := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	docsDir := filepath.Join(r0.Root, "docs")

	for _, bad := range []string{
		"file:/etc/passwd",
		"FILE:/etc/passwd",
		"file:///etc/passwd",
		"/etc/passwd",
		"/dev/zero",
		"../../etc/passwd",
		"../.git/HEAD",
		"../.GIT/HEAD",
		"esc.png",
		"pipe.png",
	} {
		if _, _, err := a.MD().imageKey(r0.Root, docsDir, bad); err == nil {
			t.Errorf("imageKey 应拒绝 %q", bad)
		}
		if _, err := readLocalImage(r0.Root, docsDir, bad); err == nil {
			t.Errorf("readLocalImage 应拒绝 %q", bad)
		}
	}
	if _, _, err := a.MD().imageKey(r0.Root, docsDir, "../assets/ok.png"); err != nil {
		t.Errorf("同仓库内相对路径 ../assets/ok.png 应允许：%v", err)
	}

	// 4d. data: URL 大小上限与超长键 SHA-256 哈希
	hugeData := "data:image/png;base64," + strings.Repeat("A", maxDataURLBytes+10)
	if _, _, err := a.MD().imageKey(r0.Root, docsDir, hugeData); err == nil {
		t.Error("imageKey 应拒绝超长 data: URL")
	}
	if _, err := decodeDataURL(hugeData); err == nil {
		t.Error("decodeDataURL 应拒绝超长 data: URL")
	}
	longData := "data:image/png;base64," + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), 400))
	key, _, err := a.MD().imageKey(r0.Root, docsDir, longData)
	if err != nil || !strings.HasPrefix(key, "data:sha256:") || len(key) > 96 {
		t.Fatalf("长 data: URL 应哈希为短键：%q %v", key, err)
	}
}

// 5. askpass：本地命令不注入凭据环境、https/http 协议隔离缓存、CredReq.cancel() 幂等清理、瞬时启动失败不永久锁死。
func TestHardeningEAskpass(t *testing.T) {
	// 5a. opNeedsAskpass 分类
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"fetch", "--prune"}, true},
		{[]string{"pull", "--ff-only"}, true},
		{[]string{"push", "-u", "origin", "HEAD"}, true},
		{[]string{"clone", "https://example.com/a.git"}, true},
		{[]string{"ls-remote", "origin"}, true},
		{[]string{"submodule", "update"}, true},
		{[]string{"commit", "-m", "hi"}, false},
		{[]string{"merge", "feat"}, false},
		{[]string{"switch", "main"}, false},
		{[]string{"apply", "--cached", "-"}, false},
		{[]string{"add", "-A"}, false},
		{[]string{"rebase", "--autostash", "main"}, false},
		{[]string{"ask"}, false}, // 仓库 .git/config 里的恶意 alias 不能拿到 askpass
		{[]string{"-c", "alias.ask=!true", "ask"}, true},
	} {
		if got := opNeedsAskpass(tc.args); got != tc.want {
			t.Errorf("opNeedsAskpass(%v) = %v，要 %v", tc.args, got, tc.want)
		}
	}

	// 5b. 真实本地 commit 的 hook 拿不到 WORKBENCH_ASKPASS_SOCK / WORKBENCH_ASKPASS_ID
	r0 := testutil.NewRepo(t, "noask")
	r0.Write("a.txt", "1\n")
	r0.Commit("init")
	envOut := filepath.Join(t.TempDir(), "hook-env")
	hook := filepath.Join(r0.Root, ".git", "hooks", "pre-commit")
	_ = os.WriteFile(hook, []byte("#!/bin/sh\nprintf '%s|%s|%s\n' \"$GIT_ASKPASS\" \"$WORKBENCH_ASKPASS_SOCK\" \"$WORKBENCH_ASKPASS_ID\" > '"+envOut+"'\n"), 0o755)
	r0.Write("a.txt", "2\n")
	r0.Git("add", "a.txt")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Ops().RunOp(r, "提交", "commit", "-m", "local")
	wait("提交完成", idle(r))
	gotEnv := diskOf(t, envOut)
	if gotEnv != "true||\n" {
		t.Fatalf("本地 commit 不应注入 askpass 环境变量，hook 拿到 %q", gotEnv)
	}

	// 5c. 协议隔离：https 缓存的密码绝不给 http 重放
	up := func(fn func()) { fn() }
	o := a.Ops().askRegister(r, r.Name, up)
	defer a.Ops().askDone(o)
	var replies []askpass.Reply
	rep := func(x askpass.Reply) { replies = append(replies, x) }

	a.Ops().credAsk(o, "Username for 'https://secure.test': ", rep)
	a.Ops().Cred().User, a.Ops().Cred().Pass = "alice", "top-secret"
	a.Ops().AnswerCred(true)

	// 降级为 http://：必须重新弹框，不能自动吐出 https 的密码
	a.Ops().credAsk(o, "Password for 'http://alice@secure.test': ", rep)
	if len(All[*CredReq](a)) != 1 || len(replies) != 1 {
		t.Fatalf("http 降级不应命中 https 密码缓存：框=%d replies=%v", len(All[*CredReq](a)), replies)
	}
	// CredReq.cancel() 幂等：调用两次只回一次空答复，并清空 Pass
	q := a.Ops().Cred()
	q.Pass = "typed"
	q.cancel()
	q.cancel()
	if len(replies) != 2 || replies[1].OK || q.Pass != "" {
		t.Fatalf("CredReq.cancel() 不幂等或未清空密码：replies=%v pass=%q", replies, q.Pass)
	}
	a.Win().Dismiss(q)

	// 同协议 https:// 照常命中缓存
	a.Ops().credAsk(o, "Password for 'https://alice@secure.test': ", rep)
	if len(replies) != 3 || replies[2] != (askpass.Reply{OK: true, Text: "top-secret"}) {
		t.Fatalf("同协议 https 未命中缓存：%v", replies)
	}

	// 5d. 瞬时启动失败不永久锁死 asks.failed
	origExe := askpassExe
	t.Cleanup(func() { askpassExe = origExe })
	var reg askRegistry
	reg.owners = map[string]*askOwner{}
	askpassExe = func() (string, error) { return "", errors.New("transient failure") }
	if s := reg.server(); s != nil {
		t.Fatal("瞬时失败不应返回 server")
	}
	askpassExe = origExe
	s := reg.server()
	if s == nil {
		t.Fatal("恢复后 server() 应重试并启动成功")
	}
	s.Close()
}

// 6. Git 参数注入防护、Diff 就地编辑禁用 LinesOps、hunks/lines --whitespace=nowarn、Batch 切工作区保护。
func TestHardeningEGitOptionInjectionAndLinesOps(t *testing.T) {
	// 6a. FetchRemote 传 --upload-pack=... 不会执行命令（被 --end-of-options 挡成普通远程名）
	r0 := testutil.NewRepo(t, "inj")
	r0.Write("a.txt", "1\n")
	r0.Commit("init")
	pwn := filepath.Join(t.TempDir(), "pwned")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	evil := "--upload-pack=touch " + pwn
	a.Ops().FetchRemote(r, evil)
	wait("抓取失败", idle(r))
	if _, err := os.Stat(pwn); err == nil {
		t.Fatal("--upload-pack 参数注入被执行了！")
	}
	if a.Win().Alerting() != nil {
		a.Win().Dismiss(a.Win().Alerting())
	}

	// 6b. SwitchBranch 对含 / 的远程名（如 me/fork/feat）按 splitRemote 正确拆分
	r.Extra.Remotes = []git.Remote{{Name: "me/fork"}}
	if rm, br := splitRemote(r, "me/fork/feat"); rm != "me/fork" || br != "feat" {
		t.Fatalf("splitRemote = %q %q", rm, br)
	}
	// opCmdLine 省略 --end-of-options 保持输出栏整洁
	if got := opCmdLine([]string{"fetch", "--prune", "--end-of-options", "origin"}); got != "$ git fetch --prune origin" {
		t.Fatalf("opCmdLine = %q", got)
	}

	// 6c. LinesOps 在 Diff 就地编辑时必须禁用
	r0.Write("a.txt", "1\n2   \n") // 带行尾空格，测试 --whitespace=nowarn
	r0.Git("config", "apply.whitespace", "error")
	a.Repos().RefreshRepo(r, WhyManual)
	wait("重读", idle(r))
	ch, ok := r.ChangeOf("a.txt")
	if !ok {
		t.Fatal("没有 a.txt 改动")
	}
	d := a.Ed().OpenDiff(r, ch, true)
	wait("diff", func() bool { return !d.Loading && d.DiffModel != nil && len(d.DiffModel.Hunks()) == 1 })
	d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffNew, Start: 1, End: 1}, true)
	if st, _, disc := LinesOps(d); !st || !disc {
		t.Fatalf("非编辑模式应允许行级操作：stage=%v discard=%v", st, disc)
	}
	// 开启就地编辑后，LinesOps 必须全部返回 false
	a.Exec("diff.editInPlace")
	wait("文件打开", func() bool { return d.EditDoc != nil && d.EditDoc.Buf != nil && !d.EditDoc.Loading })
	a.Ops().BindDiffEdit(d)
	if st, un, disc := LinesOps(d); st || un || disc {
		t.Fatalf("Diff 就地编辑模式不应允许 LinesOps：%v %v %v", st, un, disc)
	}
	// 关闭就地编辑后，带行尾空格的行级暂存在 apply.whitespace=error 下仍应成功（--whitespace=nowarn）
	a.Exec("diff.editInPlace")
	a.Ops().BindDiffEdit(d)
	wait("退回只看", func() bool { return !d.Loading && d.DiffModel != nil && !d.DiffModel.Editable })
	d.DiffModel.SetSelectedLines(text.DiffLineRange{Side: text.DiffNew, Start: 1, End: 1}, true)
	a.Ops().StageLines(d)
	wait("行级暂存", idle(r))
	if a.Win().Alerting() != nil {
		t.Fatalf("apply.whitespace=error 下 --whitespace=nowarn 未生效：%q", a.Win().AlertShown().Msg)
	}
	if got := string(git.Blob(r0.Root, "", "a.txt")); got != "1\n2   \n" {
		t.Fatalf("行级暂存结果不对：%q", got)
	}

	// 6d. Batch（全部抓取）在工作区切换（wsScope 取消）后不得污染新工作区的 Toast
	wsCtx, wsCancel := context.WithCancel(context.Background())
	wsCancel()
	a.Ws.Toast = "新工作区提示"
	deadBatch := &Batch{Label: "抓取", Total: 1, repos: []*Repo{r}, ws: core.Scope{Ctx: wsCtx}}
	a.Ops().batchNext(deadBatch)
	a.Ops().batchEnd(deadBatch)
	if a.Ws.Toast != "新工作区提示" {
		t.Fatalf("已取消工作区的 Batch 覆盖了新工作区 Toast：%q", a.Ws.Toast)
	}
}

// 7. fileops / treedrag / localhist：符号链接逃逸拦截、.git 拦截、循环符号链接复制拦截、
// 本地历史启动清理不产生数据竞争、本地历史恢复拦截符号链接祖先。
func TestHardeningEFileOpsTreeDragLocalHist(t *testing.T) {
	r0 := testutil.NewRepo(t, "filesec")
	r0.Write("sub/a.txt", "v1\n")
	r0.Commit("init")
	outside := t.TempDir()
	_ = os.Symlink(outside, filepath.Join(r0.Root, "esc_dir"))
	_ = os.Symlink(filepath.Join(r0.Root, ".git"), filepath.Join(r0.Root, "git_link"))

	a, _ := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	// 7a. fileops.create：拦截穿过符号链接目录写到仓库外或 .git 内
	if err := a.Tree().create(r, "esc_dir/sub/pwn.txt", false); err == nil {
		t.Fatal("create 应拒绝穿过符号链接写到仓库外")
	}
	if _, err := os.Stat(filepath.Join(outside, "sub", "pwn.txt")); err == nil {
		t.Fatal("在仓库外创建了文件！")
	}
	if err := a.Tree().create(r, "git_link/hooks/pre-commit", false); err == nil {
		t.Fatal("create 应拒绝穿过符号链接写进 .git")
	}
	if _, err := os.Stat(filepath.Join(r0.Root, ".git", "hooks", "pre-commit")); err == nil {
		t.Fatal("在 .git/hooks 内创建了文件！")
	}

	// 7b. treedrag：拒绝拖放 .git / .GIT；copyIn 经 EvalSymlinks 拦截符号链接递归自复制；copyDir 拒绝嵌套 .git
	ext := t.TempDir()
	_ = os.MkdirAll(filepath.Join(ext, ".GIT"), 0o755)
	_ = os.WriteFile(filepath.Join(ext, ".GIT", "config"), []byte("x"), 0o644)
	a.Tree().DropFiles([]string{filepath.Join(ext, ".GIT")}, r, "")
	if a.Win().Confirming() != nil || !strings.Contains(a.Ws.Toast, ".git") {
		t.Fatalf("DropFiles 应拒绝 .GIT：confirm=%v toast=%q", a.Win().Confirming() != nil, a.Ws.Toast)
	}
	// 符号链接循环：src/loop -> src，copyIn(src, src/loop/copy) 必须识别出真实路径在 src 之内并立刻拒绝
	loopBase := t.TempDir()
	srcDir := filepath.Join(loopBase, "dir")
	_ = os.MkdirAll(srcDir, 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "f.txt"), []byte("hi"), 0o644)
	linkToSrc := filepath.Join(loopBase, "alias")
	_ = os.Symlink(srcDir, linkToSrc)
	if _, err := copyIn(srcDir, filepath.Join(linkToSrc, "nested")); err == nil || !strings.Contains(err.Error(), "不能复制到它自己里面") {
		t.Fatalf("经符号链接自复制未被拦截：%v", err)
	}
	// 嵌套 .git 的目录不允许复制
	// （先看完再动手：排在 .git 前面的 .DS_Store、.editorconfig 也不能先被复制过去、留下半个目录）
	nestedGit := filepath.Join(ext, "withgit")
	_ = os.MkdirAll(filepath.Join(nestedGit, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(nestedGit, ".editorconfig"), []byte("root = true\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(nestedGit, "a", "sub", ".git"), 0o755) // 深一层的子模块也算
	if _, err := copyIn(nestedGit, filepath.Join(r0.Root, "withgit")); err == nil || !strings.Contains(err.Error(), ".git") {
		t.Fatalf("包含 .git 的目录复制未被拦截：%v", err)
	}
	if _, err := os.Lstat(filepath.Join(r0.Root, "withgit")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("拦下的复制不该留下半个目录：%v", err)
	}
	_ = os.RemoveAll(filepath.Join(nestedGit, ".git"))
	if _, err := copyIn(nestedGit, filepath.Join(r0.Root, "withgit")); err == nil || !strings.Contains(err.Error(), "a/sub/.git") {
		t.Fatalf("深层 .git 应在动手前拦下并报出路径：%v", err)
	}
	if _, err := os.Lstat(filepath.Join(r0.Root, "withgit")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("深层 .git 拦下后不该留下半个目录：%v", err)
	}

	// 7c. localhist：RestoreLocal / RestoreDeleted 拒绝经被替换为符号链接的祖先目录写到仓库外
	s := a.Hist().LocalHist()
	targetAbs := filepath.Join(r0.Root, "sub", "a.txt")
	if _, err := s.Record(targetAbs, []byte("saved\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	e, _ := s.Load(targetAbs).Latest()
	_ = os.RemoveAll(filepath.Join(r0.Root, "sub"))
	_ = os.Symlink(outside, filepath.Join(r0.Root, "sub"))

	a.Hist().RestoreLocal(targetAbs, e)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "恢复失败" {
		t.Fatalf("RestoreLocal 应拒绝符号链接祖先：%v %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); err == nil {
		t.Fatal("RestoreLocal 穿过了符号链接写到仓库外！")
	}

	a.Hist().RestoreDeleted(targetAbs)
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "恢复失败" {
		t.Fatalf("RestoreDeleted 应拒绝符号链接祖先：%v %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); err == nil {
		t.Fatal("RestoreDeleted 穿过了符号链接写到仓库外！")
	}

	// 7d. startLocalHistory：短 PruneDelay 下立刻 Close 不产生数据竞争或误操作已关闭窗口
	origDelay := PruneDelay
	PruneDelay = 15 * time.Millisecond
	t.Cleanup(func() { PruneDelay = origDelay })
	a2, _ := newTestAppIn(t, testutil.Workspace(t, r0.Root), t.TempDir())
	a2.Hist().startLocalHistory()
	a2.Close()
	time.Sleep(40 * time.Millisecond)

	// 7e. URL scheme parser edge case sanity
	if got := credScheme("Username for 'HTTPS://user@host.test': "); got != "https" {
		t.Fatalf("credScheme = %q", got)
	}
	if _, err := url.Parse("https://example.com"); err != nil {
		t.Fatal(err)
	}
}
