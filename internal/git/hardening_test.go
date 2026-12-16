package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 验证 --end-of-options 与 '-' 参数防护：恶意引用名（--all、--contents=…、--exec=… 等）绝不被 git 当成选项执行。
func TestOptionInjectionRejected(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "inject")
	r.Write("a.txt", "line1\nline2\n")
	r.Commit("first")
	r.Write("a.txt", "line1\nline2\nline3\n")
	r.Commit("second")

	if !HasDashPrefix("--all") || HasDashPrefix("main") {
		t.Error("HasDashPrefix 判断错")
	}
	if !SafeArg("main") || SafeArg("") || SafeArg("-x") || SafeArg("a\x00b") {
		t.Error("SafeArg 判断错")
	}
	if h := RevHash(ctx, r.Root, "--all"); h != "" {
		t.Errorf("RevHash(--all) = %q，应为空", h)
	}
	if _, err := ReadBlame(ctx, r.Root, "--contents=/etc/passwd", "a.txt"); err == nil {
		t.Error("ReadBlame 接受了 --contents= 选项注入")
	}
	if _, err := Count(ctx, r.Root, "--all"); err == nil {
		t.Error("Count(--all) 应失败")
	}
	if _, err := Count(ctx, r.Root, "--all", "--not", "HEAD"); err == nil {
		t.Error("Count(--all, --not, HEAD) 应失败")
	}
	if _, _, err := RangeCount(ctx, r.Root, "--all"); err == nil {
		t.Error("RangeCount(--all) 应失败")
	}
	if _, _, err := AheadBehind(ctx, r.Root, "--all", "HEAD"); err == nil {
		t.Error("AheadBehind(--all) 应失败")
	}
	if _, _, _, err := BranchFiles(ctx, r.Root, "--all", "HEAD"); err == nil {
		t.Error("BranchFiles(--all) 应失败")
	}
	if ts := CommitTimes(ctx, r.Root, []string{"--all"}); len(ts) != 0 {
		t.Errorf("CommitTimes(--all) = %v，应为空", ts)
	}
	if b := Blob(r.Root, "--help", "a.txt"); b != nil {
		t.Errorf("Blob(--help) = %q，应为 nil", b)
	}
	if _, err := readBlob(ctx, r.Root, "--help", 4096); err == nil {
		t.Error("readBlob(--help) 应失败")
	}
	if _, err := DiffFiles(ctx, r.Root, "--stat", "HEAD"); err == nil {
		t.Error("DiffFiles(--stat) 应失败")
	}
	if cs, err := Log(ctx, r.Root, 0, 10, LogQuery{Rev: "--all"}); err == nil && len(cs) > 0 {
		t.Errorf("Log(Rev=--all) 返回了 %d 条，不应按选项展开", len(cs))
	}
	if got := refName(ctx, r.Root, "--all"); got != Short("--all") {
		t.Errorf("refName(--all) = %q，应退回短串", got)
	}
}

// 验证 ReadStatus：分离 HEAD 直接取 # branch.oid；2 RM / 2 RD 不把旧路径错挂到未暂存项上；冲突记录解析子模块字段。
func TestReadStatusFixes(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "stfix")
	r.Write("old.txt", "1\n2\n3\n4\n5\n6\n7\n8\n")
	r.Commit("init")
	head := r.Git("rev-parse", "HEAD")

	// 分离 HEAD 直接从 # branch.oid 解析
	r.Git("checkout", "-q", "--detach", head)
	st, err := ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if want := "(detached " + Short(head) + ")"; st.Branch != want {
		t.Errorf("分离 HEAD：%q，应为 %q", st.Branch, want)
	}

	// 2 RM：先暂存重命名，再在工作区修改新文件 —— 未暂存项的 Orig 必须为空，LoadDiffContent 才能读 :new.txt
	r.Git("mv", "old.txt", "new.txt")
	r.Write("new.txt", "1\n2\n3\n4\n5\n6\n7\n改了\n")
	st, err = ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	var stagedCh, unstagedCh *Change
	for i := range st.Changes {
		switch st.Changes[i].Kind {
		case Staged:
			stagedCh = &st.Changes[i]
		case Unstaged:
			unstagedCh = &st.Changes[i]
		}
	}
	if stagedCh == nil || stagedCh.Code != 'R' || stagedCh.Path != "new.txt" || stagedCh.Orig != "old.txt" {
		t.Fatalf("2 RM 已暂存项不对：%+v", stagedCh)
	}
	if unstagedCh == nil || unstagedCh.Code != 'M' || unstagedCh.Path != "new.txt" || unstagedCh.Orig != "" {
		t.Fatalf("2 RM 未暂存项不应带 Orig：%+v", unstagedCh)
	}
	dc, err := LoadDiffContent(ctx, r.Root, *unstagedCh)
	if err != nil {
		t.Fatalf("2 RM 未暂存 LoadDiffContent 失败：%v", err)
	}
	if string(dc.Old) != "1\n2\n3\n4\n5\n6\n7\n8\n" || string(dc.New) != "1\n2\n3\n4\n5\n6\n7\n改了\n" {
		t.Errorf("2 RM 未暂存内容不对：%q → %q", dc.Old, dc.New)
	}

	// 2 RD：暂存重命名后在工作区删掉新文件
	if err := os.Remove(filepath.Join(r.Root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	st, err = ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	unstagedCh = nil
	for i := range st.Changes {
		if st.Changes[i].Kind == Unstaged {
			unstagedCh = &st.Changes[i]
		}
	}
	if unstagedCh == nil || unstagedCh.Code != 'D' || unstagedCh.Orig != "" {
		t.Fatalf("2 RD 未暂存项不对：%+v", unstagedCh)
	}
	if dc, err := LoadDiffContent(ctx, r.Root, *unstagedCh); err != nil || string(dc.Old) != "1\n2\n3\n4\n5\n6\n7\n8\n" || len(dc.New) != 0 {
		t.Errorf("2 RD 未暂存 diff：%+v %v", dc, err)
	}

	// u 冲突记录解析 Sub 字段
	raw := []byte("# branch.oid 0123456789abcdef0123456789abcdef01234567\x00# branch.head (detached)\x00" +
		"u UU SC.. 160000 160000 160000 160000 aaa bbb ccc vendor/sub\x00")
	parsed := parseStatus(raw)
	if parsed.Branch != "(detached 0123456)" || len(parsed.Changes) != 1 || parsed.Changes[0].Kind != Conflict ||
		parsed.Changes[0].Path != "vendor/sub" || parsed.Changes[0].Sub != "C.." {
		t.Errorf("u 冲突子模块解析不对：%+v", parsed)
	}
}

// 验证 Branches 和 ReadTags 在分支与标签同名时不会因 %(refname:short) 歧义带上 heads/ 或 tags/，且工作树路径含换行也不拆坏。
func TestBranchesTagsFullRef(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "ambig")
	r.Write("a.txt", "a\n")
	r.Commit("init")
	r.Git("branch", "v1")
	r.Git("tag", "v1")

	wt := filepath.Join(t.TempDir(), "wt\nnewline")
	r.Git("worktree", "add", "-q", "-b", "nl-branch", wt)

	bs, err := Branches(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Branch{}
	for _, b := range bs {
		byName[b.Name] = b
	}
	if _, ok := byName["v1"]; !ok {
		t.Errorf("同名标签下分支 v1 名字不对：%+v", bs)
	}
	if b, ok := byName["nl-branch"]; !ok || !SamePath(b.Worktree, wt) {
		t.Errorf("含换行工作树路径解析不对：%+v（要 %q）", b, wt)
	}

	ts, err := ReadTags(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 || ts[0].Name != "v1" {
		t.Errorf("同名分支下标签名不对：%+v", ts)
	}
}

// 验证 worktree 边界修复：ZeroHash 保护、未暂存重命名计数、macOS 大小写不敏感 Under。
func TestWorktreeFixes(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "wtfix")
	r.Write("old.txt", "1\n2\n3\n4\n5\n6\n7\n8\n")
	r.Commit("init")
	head := r.Git("rev-parse", "HEAD")

	// ZeroHash 不再让整批 CommitTimes 失败，AheadBehind / BranchFiles 安全返回零值
	times := CommitTimes(ctx, r.Root, []string{head, ZeroHash})
	if len(times) != 1 || times[head].IsZero() {
		t.Errorf("CommitTimes 应过滤 ZeroHash 并保留有效提交：%v", times)
	}
	if a, b, err := AheadBehind(ctx, r.Root, head, ZeroHash); err != nil || a != 0 || b != 0 {
		t.Errorf("AheadBehind(ZeroHash) = %d %d %v", a, b, err)
	}
	if mb, fs, n, err := BranchFiles(ctx, r.Root, head, ZeroHash); err != nil || mb != "" || len(fs) != 0 || n != 0 {
		t.Errorf("BranchFiles(ZeroHash) = %q %v %d %v", mb, fs, n, err)
	}

	// WorktreeDirty：未暂存的重命名（mv + add -N）只算 1 条
	if err := os.Rename(filepath.Join(r.Root, "old.txt"), filepath.Join(r.Root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	r.Git("add", "-N", "new.txt")
	n, err := WorktreeDirty(ctx, r.Root)
	if err != nil || n != 1 {
		t.Errorf("未暂存重命名 WorktreeDirty = %d (%v)，应为 1", n, err)
	}

	// macOS 大小写不敏感 Under（不存在路径，filepath.Rel 返回 ../... 且 err == nil）
	if runtime.GOOS == "darwin" {
		base := RealPath(t.TempDir())
		upper := filepath.Join(base, "MyRepo")
		lowerChild := filepath.Join(base, "myrepo", "SubDir", "WorkTree")
		if got := Under(upper, lowerChild); got != "SubDir/WorkTree" {
			t.Errorf("Under 大小写回退 = %q，应保留原始大小写 SubDir/WorkTree", got)
		}
	}
}

// 验证子模块修复：未初始化子模块不往上读父仓库 HEAD；.gitmodules 路径尾斜杠被裁剪。
func TestSubmoduleUninitializedAndTrailingSlash(t *testing.T) {
	ctx := context.Background()
	m, lib := testutil.SubmoduleRepo(t, "main")
	libHead := lib.Git("rev-parse", "HEAD")
	parentHead := m.Git("rev-parse", "HEAD")

	// vendor/lib 2 是未初始化的空目录：Unstaged subDiffNote 不该把父仓库 HEAD 当成子模块检出的提交
	note, ok := subDiffNote(ctx, m.Root, Change{Kind: Unstaged, Path: "vendor/lib 2", Code: 'M', Sub: "C.."})
	if !ok {
		t.Fatal("未初始化子模块 subDiffNote 返回 false")
	}
	if strings.Contains(note, Short(parentHead)) && Short(parentHead) != Short(libHead) {
		t.Errorf("未初始化子模块误读了父仓库 HEAD：%q", note)
	}
	if !strings.Contains(note, "（没有）") {
		t.Errorf("未初始化子模块右侧应为（没有）：%q", note)
	}

	// .gitmodules 里 path 带尾斜杠时，ReadSubmodules 仍会规范成不带尾斜杠的路径，且 applySubmoduleStatus 能匹配上
	gmPath := filepath.Join(m.Root, ".gitmodules")
	raw, err := os.ReadFile(gmPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(raw), "path = vendor/lib\n", "path = vendor/lib/\n", 1)
	if err := os.WriteFile(gmPath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	subs, _ := ReadSubmodules(ctx, m.Root)
	if len(subs) != 2 || subs[0].Path != "vendor/lib" {
		t.Errorf("尾斜杠 .gitmodules 路径未规范：%+v", subs)
	}
	applySubmoduleStatus(subs, []byte(" "+libHead+" vendor/lib/ (v1.0)\n-"+libHead+" vendor/lib 2/\n"))
	if subs[0].State != ' ' || subs[0].Head != libHead || subs[0].Describe != "v1.0" || subs[1].Head != libHead {
		t.Errorf("applySubmoduleStatus 尾斜杠匹配不对：%+v", subs)
	}
}

// 验证 ReadOngoing 不把 git am 误判为 Rebasing；ReadExtra 并发读取并直接从 Remotes 推导 Web；logRun 保留正文里的 \x1f。
func TestStateAndLogFixes(t *testing.T) {
	ctx := context.Background()

	// git am: rebase-apply/applying 存在时不算 Rebasing
	amDir := t.TempDir()
	os.MkdirAll(filepath.Join(amDir, "rebase-apply"), 0o755)
	os.WriteFile(filepath.Join(amDir, "rebase-apply", "applying"), nil, 0o644)
	if got := ReadOngoing(amDir); got != NoOp {
		t.Errorf("git am 误判为 %v，应为 NoOp", got)
	}
	// git rebase --apply: rebase-apply/rebasing 存在时仍是 Rebasing
	rbDir := t.TempDir()
	os.MkdirAll(filepath.Join(rbDir, "rebase-apply"), 0o755)
	os.WriteFile(filepath.Join(rbDir, "rebase-apply", "rebasing"), nil, 0o644)
	if got := ReadOngoing(rbDir); got != Rebasing {
		t.Errorf("rebase --apply 判为 %v，应为 Rebasing", got)
	}

	// ReadExtra 并发读取 + 从 Remotes 推导 Web + 提交正文含 \x1f 不截断
	r := testutil.NewRepo(t, "extra")
	r.Write("a.txt", "a\n")
	r.Git("add", "a.txt")
	body := "第一段\x1f第二段"
	r.Git("commit", "-q", "-m", "标题\n\n"+body)
	r.Git("remote", "add", "origin", "https://github.com/octo/demo.git")

	x, err := ReadExtra(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if x.Head == "" || !x.HeadRoot || len(x.Remotes) != 1 || x.Web.Kind != WebGitHub || x.Web.Base != "https://github.com/octo/demo" {
		t.Errorf("ReadExtra 不对：%+v", x)
	}

	cs, err := Log(ctx, r.Root, 0, 5, LogQuery{})
	if err != nil || len(cs) != 1 || cs[0].Body != body {
		t.Errorf("含 \\x1f 正文被截断：%q (err=%v)", cs, err)
	}

	// ReadWebCtx 取消后返回空
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if w := ReadWebCtx(cctx, r.Root); w.OK() {
		t.Errorf("已取消 ctx 下 ReadWebCtx 不应成功：%+v", w)
	}
}

// 验证 ParseWeb 边界：含 :// 但非法 URL 不跌落 scp、空主机、多 @、scp ?/# 与空白、IPv6 [::1]:8443。
func TestParseWebEdgeCases(t *testing.T) {
	for _, tc := range []struct {
		remote string
		kind   WebKind
		host   string
		base   string
	}{
		{"https://bad host/o/r.git", "", "", ""},
		{"https://[::1/o/r.git", "", "", ""},
		{"git@:o/r.git", "", "", ""},
		{"@:o/r.git", "", "", ""},
		{"user@org@github.com:o/r.git", WebGitHub, "github.com", "https://github.com/o/r"},
		{"git@github.com:o/r.git?tab=readme#top", WebGitHub, "github.com", "https://github.com/o/r"},
		{"  git@github.com:o/r.git  ", WebGitHub, "github.com", "https://github.com/o/r"},
		{"https://[::1]:8443/o/r.git", WebGeneric, "[::1]:8443", "https://[::1]:8443/o/r"},
		{"ssh://git@[::1]:2222/o/r.git", WebGeneric, "[::1]", "https://[::1]/o/r"},
		{"https://gitlab.internal:8443/g/p.git", WebGitLab, "gitlab.internal:8443", "https://gitlab.internal:8443/g/p"},
	} {
		w := ParseWeb(tc.remote)
		if w.Kind != tc.kind || w.Host != tc.host || w.Base != tc.base {
			t.Errorf("ParseWeb(%q) = %+v，应为 kind=%q host=%q base=%q", tc.remote, w, tc.kind, tc.host, tc.base)
		}
	}
}

// 验证 LinesPatch 在 CRLF 文件上保留 \r\n，且含 " b/" 或尾随空格的路径安全加引号并能被 git apply 打上。
func TestLinesPatchCRLFAndSpecialPath(t *testing.T) {
	for _, tc := range []struct {
		name, path, old string
		edits           []LineEdit
		want            string
	}{
		{"CRLF 末尾无换行后追加", "w.txt", "a\r\nb", []LineEdit{{Start: 2, End: 2, With: []string{"c"}}}, "a\r\nb\r\nc"},
		{"CRLF 替换行无换行补 CRLF", "w.txt", "a\r\nb\r\nc\r\n", []LineEdit{{Start: 1, End: 2, With: []string{"B"}}}, "a\r\nB\r\nc\r\n"},
		{"路径含空格 b/", "foo b/bar.txt", "a\nb\n", []LineEdit{{Start: 1, End: 2, With: []string{"B\n"}}}, "a\nB\n"},
		{"路径含尾随空格", "trail ", "a\nb\n", []LineEdit{{Start: 1, End: 2, With: []string{"B\n"}}}, "a\nB\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := testutil.NewRepo(t, "crlf")
			r.Write(tc.path, tc.old)
			r.Commit("init")
			patch := LinesPatch(tc.path, Lines([]byte(tc.old)), tc.edits)
			if patch == "" {
				t.Fatal("生成了空补丁")
			}
			if out, err := RunRWInput(r.Root, patch, "apply", "--cached", "-"); err != nil {
				t.Fatalf("git apply 失败：%v\n%s\n补丁:\n%s", err, out, patch)
			}
			if got := string(Blob(r.Root, "", tc.path)); got != tc.want {
				t.Errorf("结果 %q，应为 %q", got, tc.want)
			}
		})
	}
	if p := patchName("a/", "foo b/bar.txt"); p != `"a/foo b/bar.txt"` {
		t.Errorf("含 ' b/' 应加引号：%s", p)
	}
	if p := patchName("a/", "trail "); p != `"a/trail "` {
		t.Errorf("尾随空格应加引号：%s", p)
	}
}

// 验证 readChunks 对单行长度封顶，且多行滚动不泄漏底层数组。
func TestReadChunksCappedAndNoLeak(t *testing.T) {
	huge := strings.Repeat("x", maxStreamLine*2) + "\nend\n"
	var chunks []string
	lines := readChunks(strings.NewReader(huge), func(s string) { chunks = append(chunks, s) })
	if len(lines) != 2 || len(lines[0]) != maxStreamLine || lines[1] != "end" {
		t.Fatalf("单行未封顶：len=%d first=%d last=%q", len(lines), len(lines[0]), lines[len(lines)-1])
	}
	var b strings.Builder
	for i := range maxStreamLines * 5 {
		b.WriteString(strings.Repeat("a", 8))
		b.WriteByte(byte('0' + i%10))
		b.WriteByte('\n')
	}
	lines = readChunks(strings.NewReader(b.String()), func(string) {})
	if len(lines) != maxStreamLines || cap(lines) > maxStreamLines*2 {
		t.Errorf("滚动后 len=%d cap=%d，底层数组不应无限膨胀", len(lines), cap(lines))
	}
}

// 验证 environ 缓存：未改环境时复用切片且 append 不污染缓存；t.Setenv 改动后立即生效。
func TestEnvironCacheInvalidatesOnSetenv(t *testing.T) {
	e1 := environ()
	e2 := environ()
	if !slices.Equal(e1, e2) {
		t.Fatal("连续两次 environ 不一致")
	}
	_ = append(e1, "EXTRA_SHOULD_NOT_LEAK=1")
	if slices.Contains(environ(), "EXTRA_SHOULD_NOT_LEAK=1") {
		t.Fatal("append 污染了 environ 缓存")
	}
	t.Setenv("GROVE_ENV_CACHE_TEST", "yes")
	if !slices.Contains(environ(), "GROVE_ENV_CACHE_TEST=yes") {
		t.Fatal("t.Setenv 后 environ 缓存未更新")
	}
	// 验证 IgnoredCtx 在已取消 ctx 下迅速返回 ErrCanceled
	r := testutil.NewRepo(t, "ignctx")
	r.Write("a.txt", "a\n")
	r.Commit("init")
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := IgnoredCtx(cctx, r.Root); err == nil {
		t.Error("已取消 ctx 下 IgnoredCtx 应返回错误")
	}
	// CheckIgnore 带非 ASCII 路径照常识别（-c core.quotePath=false）
	r.Write(".gitignore", "中文.log\n")
	r.Write("中文.log", "x\n")
	ig, err := CheckIgnore(context.Background(), r.Root, []string{"中文.log", "a.txt"})
	if err != nil || !ig["中文.log"] || ig["a.txt"] {
		t.Errorf("CheckIgnore 中文路径：%v %v", ig, err)
	}
	// 确认 ReadExtra 并发调用无数据竞争
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ReadExtra(context.Background(), r.Root)
	}()
	_, _ = ReadExtra(context.Background(), r.Root)
	select {
	case <-done:
	case <-time.After(testutil.Budget(5 * time.Second)):
		t.Fatal("ReadExtra 超时")
	}
}

// 验证 Status.ChangeAt：O(1) 路径索引、同路径兼有已暂存与未暂存时优先未暂存、按值拷贝共用索引、手造 Status 退回线性扫描。
func TestStatusChangeAt(t *testing.T) {
	ctx := context.Background()
	r := testutil.NewRepo(t, "changeat")
	r.Write("both.txt", "v1\n")
	r.Write("staged.txt", "v1\n")
	r.Commit("init")

	// both.txt 既有已暂存又有未暂存改动；staged.txt 只有已暂存；new.txt 未跟踪
	r.Write("both.txt", "v2\n")
	r.Write("staged.txt", "v2\n")
	r.Git("add", "both.txt", "staged.txt")
	r.Write("both.txt", "v3\n")
	r.Write("new.txt", "hello\n")

	st, err := ReadStatus(ctx, r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if st.byPath == nil {
		t.Fatal("ReadStatus 应填充 byPath 索引")
	}
	// 按值拷贝后照常 O(1) 查询
	cp := st
	if ch, ok := cp.ChangeAt("both.txt"); !ok || ch.Kind != Unstaged || ch.Path != "both.txt" {
		t.Errorf("both.txt 应优先返回未暂存：%+v ok=%v", ch, ok)
	}
	if ch, ok := cp.ChangeAt("staged.txt"); !ok || ch.Kind != Staged {
		t.Errorf("staged.txt：%+v ok=%v", ch, ok)
	}
	if ch, ok := cp.ChangeAt("new.txt"); !ok || ch.Kind != Untracked {
		t.Errorf("new.txt：%+v ok=%v", ch, ok)
	}
	if _, ok := cp.ChangeAt("missing.txt"); ok {
		t.Error("不存在的路径不应命中")
	}

	// 手造 Status（byPath == nil）退回线性扫描，保持相同优先级语义
	manual := Status{Changes: []Change{
		{Kind: Staged, Path: "a.go", Code: 'M'},
		{Kind: Unstaged, Path: "a.go", Code: 'M'},
		{Kind: Untracked, Path: "b.go", Code: '?'},
	}}
	if ch, ok := manual.ChangeAt("a.go"); !ok || ch.Kind != Unstaged {
		t.Errorf("手造 Status 查 a.go：%+v ok=%v", ch, ok)
	}
	if ch, ok := manual.ChangeAt("b.go"); !ok || ch.Kind != Untracked {
		t.Errorf("手造 Status 查 b.go：%+v ok=%v", ch, ok)
	}
	var nilStatus *Status
	if _, ok := nilStatus.ChangeAt("a.go"); ok {
		t.Error("nil Status 不应命中")
	}
}

// 验证 ReadSubmodules 过滤 .gitmodules 里的危险路径（越界 ..、绝对路径、反斜杠、.git 段、控制字符等），仅保留合法子模块。
func TestReadSubmodulesRejectsUnsafePaths(t *testing.T) {
	for _, tc := range []struct {
		p    string
		want bool
	}{
		{"vendor/lib", true},
		{"vendor/lib 2", true},
		{"vendor/.github/tools", true},
		{"vendor/foo.git", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../outside", false},
		{"vendor/../outside", false},
		{"vendor/./lib", false},
		{"vendor//lib", false},
		{"/etc/passwd", false},
		{`\outside`, false},
		{`vendor\lib`, false},
		{"C:/outside", false},
		{".git", false},
		{".GIT/hooks", false},
		{"vendor/.git/sub", false},
		{"vendor/.git.", false},
		{"vendor/a\x00b", false},
		{"vendor/a\nb", false},
		{"vendor/a\x7fb", false},
	} {
		if got := validSubmodulePath(tc.p); got != tc.want {
			t.Errorf("validSubmodulePath(%q) = %v，要 %v", tc.p, got, tc.want)
		}
	}

	ctx := context.Background()
	r := testutil.NewRepo(t, "subsec")
	r.Write("README.md", "hi\n")
	r.Write(".gitmodules", strings.Join([]string{
		`[submodule "escape1"]`,
		`	path = ../outside`,
		`	url = https://example.com/e1.git`,
		`[submodule "escape2"]`,
		`	path = vendor/../outside`,
		`	url = https://example.com/e2.git`,
		`[submodule "abs"]`,
		`	path = /tmp/evil`,
		`	url = https://example.com/abs.git`,
		`[submodule "bs"]`,
		`	path = vendor\\evil`,
		`	url = https://example.com/bs.git`,
		`[submodule "dotgit"]`,
		`	path = .git/hooks`,
		`	url = https://example.com/dg.git`,
		`[submodule "dotgit2"]`,
		`	path = sub/.GIT/x`,
		`	url = https://example.com/dg2.git`,
		`[submodule "dot"]`,
		`	path = .`,
		`	url = https://example.com/dot.git`,
		`[submodule "ctrl"]`,
		"	path = vendor/bad\tname",
		`	url = https://example.com/ctrl.git`,
		`[submodule "safe"]`,
		`	path = vendor/safe`,
		`	url = https://example.com/safe.git`,
		"",
	}, "\n"))
	r.Commit("init")

	subs, _ := ReadSubmodules(ctx, r.Root)
	if len(subs) != 1 || subs[0].Path != "vendor/safe" {
		t.Fatalf("ReadSubmodules 未拦住危险路径：%+v", subs)
	}
}
