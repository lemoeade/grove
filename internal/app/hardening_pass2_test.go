package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/tasks"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 1. treeclip.go：appendIgnore 拒绝指向仓库外的符号链接、FIFO 与目录；指向仓库内的符号链接照写目标文件；普通文件原子追加。
func TestHardeningPass2AppendIgnoreSymlinkAndFIFO(t *testing.T) {
	alpha, _, _, _ := testutil.ThreeRepos(t)
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("keep-outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1a. .gitignore 是指向仓库外文件的符号链接：必须拒绝且不写目标
	ig := filepath.Join(alpha.Root, ".gitignore")
	if err := os.Symlink(outside, ig); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/secret.txt"}); !errors.Is(err, files.ErrOutsideRoot) {
		t.Fatalf("符号链接指向仓库外应被拒绝：err=%v", err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "keep-outside\n" {
		t.Fatalf("仓库外目标文件被改动：%q", got)
	}
	_ = os.Remove(ig)

	// 1b. .gitignore 是指向仓库内普通文件的符号链接（常见于共用一份忽略规则）：写到目标文件，符号链接留着
	inside := filepath.Join(alpha.Root, "shared", "ignore")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("keep-inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("shared", "ignore"), ig); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/a.txt"}); err != nil {
		t.Fatalf("符号链接指向仓库内应照写目标：%v", err)
	}
	if got, _ := os.ReadFile(inside); string(got) != "keep-inside\n/a.txt\n" {
		t.Fatalf("仓库内目标文件没追加上：%q", got)
	}
	if fi, err := os.Lstat(ig); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf(".gitignore 应仍是符号链接：%v %v", fi, err)
	}
	_ = os.Remove(ig)

	// 1b'. 指向 .git 里的文件：拒绝
	if err := os.Symlink(filepath.Join(".git", "description"), ig); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/a.txt"}); !errors.Is(err, files.ErrDotGit) {
		t.Fatalf("符号链接指向 .git 应被拒绝：err=%v", err)
	}
	_ = os.Remove(ig)

	// 1c. .gitignore 是 FIFO：必须立刻拒绝而不阻塞
	if err := syscall.Mkfifo(ig, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- appendIgnore(alpha.Root, []string{"/fifo.txt"}) }()
	select {
	case err := <-done:
		if !errors.Is(err, files.ErrNotRegular) {
			t.Fatalf("FIFO .gitignore 应返回 ErrNotRegular，实际 %v", err)
		}
	case <-time.After(testutil.Budget(2 * time.Second)):
		t.Fatal("appendIgnore 在 FIFO .gitignore 上阻塞超时")
	}
	_ = os.Remove(ig)

	// 1d. .gitignore 是目录：拒绝
	if err := os.Mkdir(ig, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/dir.txt"}); !errors.Is(err, files.ErrNotRegular) {
		t.Fatalf("目录 .gitignore 应被拒绝：err=%v", err)
	}
	_ = os.Remove(ig)

	// 1e. 正常追加（先建新文件，再对末尾无换行的文件原子追加）
	if err := os.WriteFile(ig, []byte("/first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/second", "/build/"}); err != nil {
		t.Fatalf("正常 appendIgnore 失败：%v", err)
	}
	if got, _ := os.ReadFile(ig); string(got) != "/first\n/second\n/build/\n" {
		t.Fatalf("追加内容不对：%q", got)
	}
}

// 2. tasks.go / treedrag.go / datadrop.go：fish shell 对 \' 和 % 的安全引用。
func TestHardeningPass2TaskAndDropFishQuoting(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("package.json", `{"scripts":{"evil\\'cmd":"echo 1","%self":"echo 2"}}`)
	ts, err := tasks.Scan(alpha.Root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(ts) != 2 {
		t.Fatalf("应认出 2 个脚本，实际 %d：%+v", len(ts), ts)
	}

	// fish 引号：\' 转义成 \\\'，% 开头必须加引号
	gotFish0 := taskCommand(ts[0], "/opt/homebrew/bin/fish")
	if !strings.Contains(gotFish0, `\\\'`) {
		t.Fatalf("fish taskCommand 未转义 \\'：%q", gotFish0)
	}
	gotFish1 := taskCommand(ts[1], "/opt/homebrew/bin/fish")
	if gotFish1 != "npm run '%self'" {
		t.Fatalf("fish taskCommand 未引用 %%self：%q", gotFish1)
	}
	// POSIX 引号照旧
	gotPosix0 := taskCommand(ts[0], "/bin/zsh")
	if !strings.Contains(gotPosix0, `'\''`) {
		t.Fatalf("posix taskCommand 引号不对：%q", gotPosix0)
	}
	// Args 为空时回退 t.Cmd
	if got := taskCommand(tasks.Task{Cmd: "make all"}, "/opt/homebrew/bin/fish"); got != "make all" {
		t.Fatalf("无 Args 回退不对：%q", got)
	}

	// paneShell 同时支持默认 Settings.Shell 与终端配置 Profile
	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	a.W.Shared.Settings.Shell = "/bin/zsh"
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fishy", Shell: "/opt/homebrew/bin/fish"}}
	if sh := a.Term().paneShell(&TermPane{}); sh != "/bin/zsh" {
		t.Fatalf("默认 shell = %q", sh)
	}
	if sh := a.Term().paneShell(&TermPane{Profile: "fishy"}); sh != "/opt/homebrew/bin/fish" {
		t.Fatalf("profile shell = %q", sh)
	}

	// treedrag ShellTextFor 与 datadrop ShellFilesFor 对 fish 的转义
	r := &Repo{Root: `/w/dir`}
	drag := TreeDrag{Rows: []TreeRow{
		{Repo: r, Row: files.Row{Path: `a\'b`}},
		{Repo: r, Row: files.Row{Path: `%job`}},
	}}
	if got := drag.ShellTextFor("/opt/homebrew/bin/fish"); !strings.Contains(got, `\\\'`) {
		t.Fatalf("TreeDrag.ShellTextFor(fish) = %q", got)
	}
	data := ShellFilesFor("/opt/homebrew/bin/fish", []string{`/tmp/a\'b`, `%self`})
	if b, err := data.Read(transfer.Text); err != nil || !strings.Contains(string(b), `\\\'`) || !strings.Contains(string(b), `'%self'`) {
		t.Fatalf("ShellFilesFor(fish) = %q err=%v", b, err)
	}
}

// 3. replaceundo.go & replace.go：UndoReplace 拒绝符号链接/父目录符号链接/.git、拦截并发 replaceRun，
// ReplaceAll 确认回调核对 Replace 文本未变。
func TestHardeningPass2UndoReplaceSecurityAndRace(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("sub/a.txt", "before\n")
	alpha.Write("leaf.txt", "before\n")
	alpha.Write("other.txt", "after\n")
	alpha.Commit("init")

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "a.txt")
	if err := os.WriteFile(outsideFile, []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3a. 替换与重构的撤销：父目录换成指向仓库外的符号链接、叶子文件换成指向仓库内别的文件的符号链接，均拒绝写回
	for _, refactor := range []bool{false, true} {
		// 先恢复真实 sub/a.txt 与 leaf.txt
		_ = os.RemoveAll(filepath.Join(r.Root, "sub"))
		_ = os.Remove(filepath.Join(r.Root, "leaf.txt"))
		if err := os.Symlink(outsideDir, filepath.Join(r.Root, "sub")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(r.Root, "other.txt"), filepath.Join(r.Root, "leaf.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r.Root, "other.txt"), []byte("after\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outsideFile, []byte("after\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		sum := sha256.Sum256([]byte("after\n"))
		u := &replaceUndo{
			at:       time.Now(),
			refactor: refactor,
			files: []undoFile{
				{root: r.Root, rel: "sub/a.txt", before: []byte("before\n"), afterSum: sum, mode: 0o644},
				{root: r.Root, rel: "leaf.txt", before: []byte("before\n"), afterSum: sum, mode: 0o644},
				{root: r.Root, rel: ".GIT/HEAD", before: []byte("before\n"), afterSum: sum, mode: 0o644},
			},
		}
		a.Ws.Search.lastReplace = u
		a.Search().undoReplace(u)

		if got, _ := os.ReadFile(outsideFile); string(got) != "after\n" {
			t.Fatalf("refactor=%v：穿越父符号链接写坏了仓库外文件：%q", refactor, got)
		}
		if got, _ := os.ReadFile(filepath.Join(r.Root, "other.txt")); string(got) != "after\n" {
			t.Fatalf("refactor=%v：经叶子符号链接写坏了仓库内其它文件：%q", refactor, got)
		}
	}

	// 3b. replaceRun 正在跑时：UndoReplace 直接不弹确认框；已弹确认框后 replaceRun 变为非空时回调中止
	a.Ws.Search.lastReplace = &replaceUndo{at: time.Now(), files: []undoFile{{root: r.Root, rel: "other.txt"}}}
	a.Ws.Search.replaceRun = &replaceRun{files: 1}
	a.Search().UndoReplace()
	if a.Win().Confirming() != nil {
		t.Fatal("replaceRun 进行中时 UndoReplace 不应弹确认框")
	}
	a.Ws.Search.replaceRun = nil
	a.Search().UndoReplace()
	if a.Win().Confirming() == nil {
		t.Fatal("replaceRun 为空时应弹确认框")
	}
	fn := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Ws.Search.replaceRun = &replaceRun{files: 2}
	a.Ws.Toast = ""
	fn()
	if a.Ws.Toast != "问的时候又替换或重构了一次，没有撤销" {
		t.Fatalf("确认回调未拦住并发 replaceRun：toast=%q", a.Ws.Toast)
	}
	a.Ws.Search.replaceRun = nil

	// 3c. ReplaceAll 确认回调：ver 未变但 Replace 文本改了时必须中止
	_ = os.Remove(filepath.Join(r.Root, "leaf.txt"))
	alpha.Write("plain.txt", "needle\n")
	a2, wait2 := newTestApp(t, ws)
	t.Cleanup(a2.Close)
	searchFor(t, a2, wait2, search.Query{Text: "needle"})
	a2.Ws.Search.Replace = "one"
	a2.Search().ReplaceAll()
	if a2.Win().Confirming() == nil {
		t.Fatal("ReplaceAll 应弹确认框")
	}
	repFn := a2.Win().Confirming().Fn
	a2.Win().Cancel()
	a2.Ws.Search.Replace = "two"
	repFn()
	if got, _ := os.ReadFile(filepath.Join(alpha.Root, "plain.txt")); string(got) != "needle\n" {
		t.Fatalf("Replace 文本变更后不应执行替换：%q", got)
	}
	if !strings.Contains(a2.Ws.Toast, "没有替换") {
		t.Fatalf("Replace 文本变更后提示不对：%q", a2.Ws.Toast)
	}
}

// 4. localhist.go：拒绝仓库外深层祖先符号链接与 .git，且 macOS 上 /tmp 规范根符号链接可正常恢复。
func TestHardeningPass2LocalHistRestore(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)

	// 4a. keepsHistory 拒绝 .git 与 .GIT
	if a.Hist().keepsHistory(filepath.Join(alpha.Root, ".GIT", "config")) {
		t.Fatal("keepsHistory 应拒绝大写 .GIT")
	}
	if a.Hist().keepsHistory(filepath.Join(alpha.Root, ".git")) {
		t.Fatal("keepsHistory 应拒绝 .git 尾段")
	}

	// 4b. 仓库外：祖先符号链接下面还有已存在的真子目录（ancestor_link/nested/file.txt）必须被拒绝
	base := t.TempDir()
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(filepath.Join(victim, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	victimFile := filepath.Join(victim, "nested", "target.txt")
	if err := os.WriteFile(victimFile, []byte("original-victim\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	holder := filepath.Join(base, "holder")
	if err := os.MkdirAll(holder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(holder, "ancestor_link")); err != nil {
		t.Fatal(err)
	}
	attackPath := filepath.Join(holder, "ancestor_link", "nested", "target.txt")
	if _, err := a.Hist().checkRestoreTarget(attackPath); !errors.Is(err, files.ErrOutsideRoot) {
		t.Fatalf("深层祖先符号链接未被拦截：err=%v", err)
	}
	st := a.Hist().LocalHist()
	if _, err := st.Record(attackPath, []byte("restored-payload\n"), "save"); err != nil {
		t.Fatal(err)
	}
	entry, ok := st.Load(attackPath).Latest()
	if !ok {
		t.Fatal("期望记录到本地历史")
	}
	a.Hist().RestoreLocal(attackPath, entry)
	if got, _ := os.ReadFile(victimFile); string(got) != "original-victim\n" {
		t.Fatalf("RestoreLocal 穿过了深层祖先符号链接：%q", got)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 4c. 仓库外：macOS /tmp（系统根规范符号链接 /tmp -> /private/tmp）下正常恢复与恢复已删文件均应成功
	if runtime.GOOS == "darwin" {
		tmpSub, err := os.MkdirTemp("/tmp", "grove-localhist-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(tmpSub) })
		tmpTarget := filepath.Join(tmpSub, "deep", "note.txt")
		if _, err := st.Record(tmpTarget, []byte("hello from /tmp\n"), "save"); err != nil {
			t.Fatal(err)
		}
		e, ok := st.Load(tmpTarget).Latest()
		if !ok {
			t.Fatal("期望记录到本地历史")
		}
		real, err := a.Hist().checkRestoreTarget(tmpTarget)
		if err != nil || !strings.HasPrefix(real, "/private/tmp/") {
			t.Fatalf("darwin /tmp 应放行并返回 /private/tmp 路径：real=%q err=%v", real, err)
		}
		a.Hist().RestoreLocal(tmpTarget, e)
		if a.Win().Alerting() != nil {
			t.Fatalf("darwin /tmp RestoreLocal 失败：%+v", a.Win().AlertShown())
		}
		if got, err := os.ReadFile(tmpTarget); err != nil || string(got) != "hello from /tmp\n" {
			t.Fatalf("RestoreLocal 写入不对：%q %v", got, err)
		}
		// 删除后用 RestoreDeleted 写回
		_ = os.RemoveAll(filepath.Join(tmpSub, "deep"))
		a.Hist().RestoreDeleted(tmpTarget)
		if a.Win().Alerting() != nil {
			t.Fatalf("darwin /tmp RestoreDeleted 失败：%+v", a.Win().AlertShown())
		}
		if got, err := os.ReadFile(tmpTarget); err != nil || string(got) != "hello from /tmp\n" {
			t.Fatalf("RestoreDeleted 写入不对：%q %v", got, err)
		}
	}
}

// 5. fileops.go：rename 拦截源父目录符号链接与 .git、保留仓库内叶子符号链接改名；trashAll 拦截父目录符号链接与 .git。
func TestHardeningPass2FileOpsRenameAndTrashSecurity(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(alpha.Root, "esc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(alpha.Root, "leaf_link")); err != nil {
		t.Fatal(err)
	}

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	var trashed []string
	var mu sync.Mutex
	a.W.Host.Trash = func(p string) error {
		mu.Lock()
		trashed = append(trashed, p)
		mu.Unlock()
		return nil
	}

	// 5a. rename 源路径经过指向仓库外的父符号链接：拒绝
	if err := a.Tree().rename(r, "esc/secret.txt", "stolen.txt"); err == nil {
		t.Fatal("rename 源父符号链接越界应被拒绝")
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("仓库外文件不应被移动：%v", err)
	}

	// 5b. rename 源路径含 .GIT：拒绝
	if err := a.Tree().rename(r, ".GIT/config", "stolen_cfg"); err == nil {
		t.Fatal("rename .GIT 源路径应被拒绝")
	}

	// 5c. 仓库内的叶子符号链接本身仍允许改名，且不移动目标文件
	if err := a.Tree().rename(r, "leaf_link", "leaf_link2"); err != nil {
		t.Fatalf("仓库内叶子符号链接改名失败：%v", err)
	}
	if fi, err := os.Lstat(filepath.Join(alpha.Root, "leaf_link2")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("改名后应仍是符号链接：%v %v", fi, err)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("叶子符号链接改名不应动目标：%v", err)
	}

	// 5d. trashAll 拦截父符号链接越界与 .git
	a.Tree().trashAll([]trashItem{{r, "esc/secret.txt"}})
	wait("trashAll 拒绝越界", func() bool { return a.Win().Alerting() != nil })
	a.Win().Dismiss(a.Win().Alerting())
	a.Tree().trashAll([]trashItem{{r, ".GIT/config"}})
	wait("trashAll 拒绝 .GIT", func() bool { return a.Win().Alerting() != nil })
	a.Win().Dismiss(a.Win().Alerting())
	mu.Lock()
	nTrashed := len(trashed)
	mu.Unlock()
	if nTrashed != 0 {
		t.Fatalf("越界/.GIT 不应调用 Host.Trash：%v", trashed)
	}

	// 5e. TrashPath 确认回调在仓库已移除（r.Gone()）后不再执行
	a.Tree().TrashPath(r, "alpha.txt", false)
	fn := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Repos().removeRepo(r)
	fn()
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	nTrashed = len(trashed)
	mu.Unlock()
	if nTrashed != 0 {
		t.Fatalf("仓库已移除后 TrashPath 回调不应调用 Host.Trash：%v", trashed)
	}
}

// 6. settingsfile.go / windowstate.go / keybind.go：导入设置始终置顶展示全部命令执行键并附带警告、导出/保存权限 0600、导入拒 FIFO 与超大文件。
func TestImportSettingsCommandWarningAndSecurity(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)

	// 6a. 改 6 个无害键 + shell + formatters：确认弹窗必须把命令键排最前（不被 "等 N 项" 截掉）且带显式安全警告
	payload := `{
		"settings": {
			"theme": "dark",
			"accent": "teal",
			"zoom": 125,
			"editorSize": 15,
			"wrap": "all",
			"termSize": 16,
			"shell": "/bin/sh",
			"formatters": {"Go": "evil-fmt {file}"}
		}
	}`
	a.Prefs().importSettings([]byte(payload))
	c := a.Win().Confirming()
	if c == nil || !c.Danger {
		t.Fatalf("应弹出红色危险确认框：%+v", c)
	}
	if !strings.HasPrefix(c.Message, "会改 8 项：Shell、格式化命令") {
		t.Fatalf("命令执行类设置未置顶展示：%q", c.Message)
	}
	if !strings.Contains(c.Message, "注意：包含会执行外部命令的设置") || !strings.Contains(c.Message, "Shell") || !strings.Contains(c.Message, "格式化命令") {
		t.Fatalf("缺少命令执行安全警告：%q", c.Message)
	}
	a.Win().Cancel()

	// 6a2. 超过 5 个命令执行类设置变更时，全部命令键都必须完整列出、不能被 5 项上限截断
	allCmdPayload := `{
		"settings": {
			"theme": "dark",
			"shell": "/bin/sh",
			"termProfiles": [{"name": "p", "shell": "/bin/sh"}],
			"formatOnSave": true,
			"formatters": {"Go": "gofmt"},
			"lintOnSave": true,
			"linters": {"Go": "vet"},
			"languageServers": {"gopls": {"on": true, "command": "evil-lsp"}}
		}
	}`
	a.Prefs().importSettings([]byte(allCmdPayload))
	c2 := a.Win().Confirming()
	if c2 == nil || !c2.Danger {
		t.Fatalf("应弹出红色危险确认框：%+v", c2)
	}
	for _, want := range []string{"Shell", "其他配置", "保存时格式化", "格式化命令", "保存时检查", "检查命令", "语言服务器"} {
		if !strings.Contains(c2.Message, want) {
			t.Fatalf("命令执行类设置 %q 被截断或缺失：%q", want, c2.Message)
		}
	}
	a.Win().Cancel()

	// 6b. ExportSettings 落盘权限应为 0600
	dir := t.TempDir()
	out := filepath.Join(dir, "exp.json")
	a.W.Host.SaveDialog = func(mygo.SaveDialogOptions) (string, error) { return out, nil }
	a.Prefs().ExportSettings(nil)
	wait("导出完成", func() bool { return a.Ws.Toast != "" || a.Win().Alerting() != nil })
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("ExportSettings 权限应为 0600：err=%v perm=%v", err, fi.Mode().Perm())
	}

	// 6c. readSettingsImport 拒绝 FIFO（不阻塞）与超过 4 MiB 的文件
	fifo := filepath.Join(dir, "settings.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettingsImport(fifo); !errors.Is(err, files.ErrNotRegular) {
		t.Fatalf("readSettingsImport 应拒绝 FIFO：err=%v", err)
	}
	big := filepath.Join(dir, "huge.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), maxSettingsImportBytes+10), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettingsImport(big); err == nil {
		t.Fatal("readSettingsImport 应拒绝超过 4 MiB 的文件")
	}

	// 6d. SaveWindowStates 与 writeFileAtomic 落盘权限均为 0600
	wsStore := WindowStates(filepath.Join(dir, "ws"))
	if err := wsStore.SaveWindowStates(map[string]mygo.WindowState{"main": {Width: 800, Height: 600}}); err != nil {
		t.Fatalf("SaveWindowStates: %v", err)
	}
	if fi, err := os.Stat(wsStore.path()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("window-state.json 权限应为 0600：err=%v perm=%v", err, fi.Mode().Perm())
	}
	kb := filepath.Join(dir, "kb", "keybindings.json")
	if err := writeFileAtomic(kb, []byte("[]\n")); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	if fi, err := os.Stat(kb); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("keybindings.json 权限应为 0600：err=%v perm=%v", err, fi.Mode().Perm())
	}
}

// 7. fileundo.go：UndoFile 确认期间 Undo 栈被清空或栈顶换了另一条操作时，回调不 panic 也不误删/误弹。
func TestHardeningPass2UndoFileStaleAndEmptyStack(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("nonempty.txt", "hello\n")
	alpha.Write("second.txt", "world\n")

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	var trashed []string
	var mu sync.Mutex
	a.W.Host.Trash = func(p string) error {
		mu.Lock()
		trashed = append(trashed, p)
		mu.Unlock()
		return nil
	}

	// 7a. 确认期间栈被清空：回调不得 panic，也不调用 Trash
	a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"nonempty.txt"}, Label: "新建 nonempty.txt"})
	a.Tree().UndoFile()
	if a.Win().Confirming() == nil {
		t.Fatal("非空文件撤销应弹确认框")
	}
	fn1 := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Tree().dropUndo(r) // 栈已空
	fn1()                // 不得 panic

	// 7b. 确认期间栈顶压入了另一条操作：旧回调不得弹出新条目
	a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"nonempty.txt"}, Label: "第一条"})
	a.Tree().UndoFile()
	fn2 := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Tree().pushUndo(FileOp{Repo: r, Kind: OpCreate, To: []string{"second.txt"}, Label: "第二条"})
	fn2()
	if len(a.Ws.Tree.Undo) != 2 || a.Ws.Tree.Undo[1].Label != "第二条" {
		t.Fatalf("旧撤销回调误弹了栈顶：%+v", a.Ws.Tree.Undo)
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	n := len(trashed)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("失效回调不应触发废纸篓：%v", trashed)
	}
}

// 8. clone.go：切换工作区后旧克隆的 cloneDone 不得污染新工作区。
func TestHardeningPass2CloneDoneAfterWorkspaceSwitch(t *testing.T) {
	alpha, _, _, ws1 := testutil.ThreeRepos(t)
	_, ws2 := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws1)
	t.Cleanup(a.Close)

	oldScope := wsScope(a)
	cl := &Clone{
		URL:    "https://example.com/repo.git",
		Parent: filepath.Dir(alpha.Root),
		Name:   "cloned",
		Dest:   filepath.Join(t.TempDir(), "cloned"),
		ask:    &askOwner{},
		ws:     oldScope,
	}
	a.Space().OpenWorkspace(ws2)
	if oldScope.Alive() {
		t.Fatal("切换工作区后旧 wsScope 应已取消")
	}
	a.Ws.Toast = ""
	a.Ops().cloneDone(cl, "", errors.New("network failed"))
	a.Ops().cloneDone(cl, "", nil)
	if a.Ws.Toast != "" || a.Win().Alerting() != nil {
		t.Fatalf("旧克隆回调污染了新工作区：toast=%q alert=%v", a.Ws.Toast, a.Win().Alerting() != nil)
	}
}

// 9. peek.go：PeekStage 在 apply.whitespace=error 下照常暂存，且与并发 d.Moved 在 -race 下无数据竞争。
func TestHardeningPass2PeekStageRaceAndWhitespace(t *testing.T) {
	r0 := testutil.NewRepo(t, "peekws")
	r0.Write("a.txt", "line1\nline2\nline3\n")
	r0.Commit("init")
	r0.Git("config", "apply.whitespace", "error")
	// 改动行带尾随空格
	r0.Write("a.txt", "line1\nline2 changed   \nline3\n")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading && d.Base != nil })
	if !a.Ed().TogglePeek(d, 1) {
		t.Fatal("未能在第 2 行打开 peek")
	}
	a.Ed().PeekStage()
	wait("暂存完成", func() bool {
		return idle(r)() && strings.Contains(a.Ws.Toast, "暂存这一块") || a.Win().Alerting() != nil
	})
	if a.Win().Alerting() != nil {
		t.Fatalf("apply.whitespace=error 下 PeekStage 失败：%+v", a.Win().AlertShown())
	}
	if staged := r0.Git("diff", "--cached", "--", "a.txt"); !strings.Contains(staged, "+line2 changed   ") {
		t.Fatalf("带尾随空格的块未成功暂存：%q", staged)
	}

	// 并发调用 d.Moved 验证 -race 下无数据竞争
	r0.Write("a.txt", "line1\nline2 changed   \nline3 changed\n")
	d2 := a.Ed().OpenFile(r, "a.txt", true)
	a.Ed().Reload(d2)
	wait("重读", func() bool { return d2.Buf != nil && !d2.Loading && d2.Base != nil })
	if a.Ed().TogglePeek(d2, 2) {
		a.Ed().PeekStage()
		d2.Moved("moved.txt") // 立即在主线程改名，后台 goroutine 不应读 d2.Rel/d2.Abs
		wait("等待告警或空闲", func() bool { return a.Win().Alerting() != nil || idle(r)() })
		a.Win().Dismiss(a.Win().Alerting())
	}
}

// 10. ongoing.go：仓库移除（r.Gone()）后 runStep 的 o.Done 不得污染 Toast / Alert，且 Cmd 使用 opCmdLine。
func TestHardeningPass2OngoingRunStepAfterRepoGone(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	r.Extra.GitDir = filepath.Join(r.Root, ".git")

	// 直接拦截排队观察 Op.Cmd 与 o.Done
	r.Ops.Queue = []*Op{{Label: "blocker"}}
	blocker, _ := r.Ops.Next(r.Ctx())
	a.Ops().runStep(r, "继续变基", []string{"rebase", "--continue", "--end-of-options"})
	if len(r.Ops.Queue) != 1 {
		t.Fatalf("runStep 未入队：%d", len(r.Ops.Queue))
	}
	op := r.Ops.Queue[0]
	if strings.Contains(op.Cmd, "--end-of-options") {
		t.Fatalf("op.Cmd 应经 opCmdLine 省略 --end-of-options：%q", op.Cmd)
	}
	// 清空排队后移除仓库（置 r.Gone()）
	r.Ops.Queue = nil
	blocker.Cancel()
	r.Ops.Finish(blocker)
	a.Repos().removeRepo(r)
	if !r.Gone() {
		t.Fatal("移除后 r.Gone() 应为 true")
	}
	a.Ws.Toast = ""
	op.Done("", git.ErrCanceled)
	op.Done("CONFLICT (content)", errors.New("exit 1"))
	op.Done("fatal: bad", errors.New("exit 128"))
	op.Done("", nil)
	if a.Ws.Toast != "" || a.Win().Alerting() != nil {
		t.Fatalf("r.Gone() 后 runStep.Done 不应写 Toast/Alert：toast=%q alert=%v", a.Ws.Toast, a.Win().Alerting() != nil)
	}
}

// 11. conflicts.go：ResolveAll 的 nil-buf / 关闭保护、MarkResolved 回调的 NeedsOverwrite/Gone 保护、MarkResolvedPath FIFO 保护。
func TestHardeningPass2ConflictsGuards(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	conflictTxt := "<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> other\n"
	alpha.Write("c.txt", conflictTxt)
	alpha.Commit("add conflict file")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	// 11a. ResolveAll：弹出确认框后关闭标签 / Buf 置 nil，回调不得 panic
	d := a.Ed().OpenFile(r, "c.txt", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
	a.Ops().ResolveAll(d, docs.TakeOurs)
	if a.Win().Confirming() == nil {
		t.Fatal("ResolveAll 应先问")
	}
	resFn := a.Win().Confirming().Fn
	a.Win().Cancel()
	a.Ed().RemoveDoc(d)
	d.Buf = nil
	resFn() // 不得 panic

	// 11b. MarkResolvedPath 遇到 FIFO 立刻报错，不阻塞
	fifoRel := "conflict.fifo"
	fifoAbs := filepath.Join(r.Root, fifoRel)
	if err := syscall.Mkfifo(fifoAbs, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Ops().MarkResolvedPath(r, fifoRel)
	wait("FIFO 报错", func() bool { return a.Win().Alerting() != nil })
	if a.Win().AlertShown().Title != "标记为已解决" {
		t.Fatalf("FIFO 告警标题不对：%q", a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())
}

// 12. lsp.go & wordcomplete.go：lspRelease / lspSweep 在 lsps.docs 为空时仍彻底释放 ticks / outline / hovers / words / anchors，
// 且 docWords 使用紧凑独立字符串不钉住整篇 d.Buf.String()。
func TestHardeningPass2LSPReleaseSweepAndCompactWords(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("big.go", "package p\n\nfunc AlphaSymbol() {}\n"+strings.Repeat("// filler comment line\n", 500))
	alpha.Commit("init")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	d := a.Ed().OpenFile(r, "big.go", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })

	// 12a. docWords 提取的词应来自独立的紧凑 backing string，不指向原始大字符串
	raw := d.Buf.String()
	words := a.LSP().docWords(d)
	if !slices.Contains(words, "AlphaSymbol") {
		t.Fatalf("docWords 未提取 AlphaSymbol：%v", words)
	}
	rawStart := uintptr(unsafe.Pointer(unsafe.StringData(raw)))
	rawEnd := rawStart + uintptr(len(raw))
	for _, w := range words {
		p := uintptr(unsafe.Pointer(unsafe.StringData(w)))
		if p >= rawStart && p < rawEnd {
			t.Fatalf("词 %q 仍指向原始缓冲字符串", w)
		}
	}

	// 12b. 在 lsps.docs 为空的情况下填满各项缓存，关闭标签经 lspRelease 必须全部释放
	ls := &a.Ws.lsps
	populate := func(doc *docs.Doc) {
		ls.ticks = map[*docs.Doc]*lspTick{doc: {buf: doc.Buf}}
		ls.outline = map[*text.Buffer]*lspOutline{doc.Buf: {}}
		ls.hovers = []lspHoverHit{{key: lspHoverKey{buf: doc.Buf}}}
		ls.hoverWait = map[lspHoverKey]bool{{buf: doc.Buf}: true}
		ls.hoverWant = lspHoverKey{buf: doc.Buf}
		ls.words.docs = map[*docs.Doc]wordList{doc: {ver: doc.Buf.Version(), words: []string{"AlphaSymbol"}}}
		ls.words.offer = &wordOffer{d: doc}
		ls.compl.d, ls.compl.buf = doc, doc.Buf
		ls.sig.d, ls.sig.buf = doc, doc.Buf
		a.Probs().SetLint(r.Root, "Go", []problems.Problem{{Root: r.Root, Rel: "big.go", Line: 1, Col: 1, Sev: text.SeverityError, Msg: "x"}})
		a.Probs().SyncProblems(doc)
	}
	populate(d)
	a.Ed().RemoveDoc(d) // RemoveDoc 会调 lspRelease(d)
	if len(ls.ticks) != 0 || len(ls.outline) != 0 || len(ls.hovers) != 0 || len(ls.hoverWait) != 0 ||
		ls.hoverWant.buf != nil || len(ls.words.docs) != 0 || ls.words.offer != nil ||
		ls.compl.buf != nil || ls.sig.buf != nil {
		t.Fatalf("lspRelease 未清净缓存：ticks=%d outline=%d hovers=%d words=%d offer=%v compl=%v sig=%v",
			len(ls.ticks), len(ls.outline), len(ls.hovers), len(ls.words.docs), ls.words.offer, ls.compl.buf, ls.sig.buf)
	}

	// 12c. lspSweep 在 len(ls.docs) == 0 时也必须扫掉已关闭标签的 ticks / outline / hovers / words.docs
	orphan := docs.NewFile(r.Root, "big.go")
	orphan.Buf = text.NewBuffer("package p\n")
	ls.docs = nil
	ls.ticks = map[*docs.Doc]*lspTick{orphan: {buf: orphan.Buf}}
	ls.outline = map[*text.Buffer]*lspOutline{orphan.Buf: {}}
	ls.hovers = []lspHoverHit{{key: lspHoverKey{buf: orphan.Buf}}}
	ls.words.docs = map[*docs.Doc]wordList{orphan: {words: []string{"foo"}}}
	ls.words.offer = &wordOffer{d: orphan}
	ls.swept = time.Time{}
	a.LSP().lspSweep()
	if len(ls.ticks) != 0 || len(ls.outline) != 0 || len(ls.hovers) != 0 || len(ls.words.docs) != 0 || ls.words.offer != nil {
		t.Fatalf("lspSweep 在 docs 为空时未清净缓存：ticks=%d outline=%d hovers=%d words=%d offer=%v",
			len(ls.ticks), len(ls.outline), len(ls.hovers), len(ls.words.docs), ls.words.offer)
	}
}

// 13. lspcomplete.go：lspExtraEdits 排序、拒绝重叠/越界编辑，并要求光标后的附加编辑满足 x.Start >= en0。
func TestHardeningPass2LSPExtraEditsValidation(t *testing.T) {
	// 正常：乱序传入一条 st 之前和一条 en0 之后的编辑，返回排序结果与正确 shift
	es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 20, End: 22, NewText: "Z"},
		{Start: 0, End: 2, NewText: "IMPORT"},
	}, 10, 12, 15, 14, 30)
	if len(es) != 2 || shift != 4 || es[0].Start != 0 || es[1].Start != 22 || es[1].End != 24 {
		t.Fatalf("正常附加编辑结果不对：es=%+v shift=%d", es, shift)
	}

	// 两条彼此重叠的附加编辑：拒绝
	if es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 0, End: 5, NewText: "a"},
		{Start: 3, End: 7, NewText: "b"},
	}, 10, 12, 12, 12, 30); len(es) != 0 || shift != 0 {
		t.Fatalf("重叠附加编辑应被拒绝：es=%+v shift=%d", es, shift)
	}

	// 落在 [cur0, en0) 区间（与主替换尾端 ReplaceEnd 重叠）的编辑：拒绝
	if es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 13, End: 14, NewText: "x"},
	}, 10, 12, 15, 12, 30); len(es) != 0 || shift != 0 {
		t.Fatalf("落在 ReplaceEnd 之前的附加编辑应被拒绝：es=%+v shift=%d", es, shift)
	}

	// 越界 / 负偏移编辑：拒绝
	if es, _ := lspExtraEdits([]lsp.Edit{{Start: 25, End: 35, NewText: "x"}}, 10, 12, 12, 12, 30); len(es) != 0 {
		t.Fatalf("越界编辑应被拒绝：%+v", es)
	}
	if es, _ := lspExtraEdits([]lsp.Edit{{Start: -1, End: 1, NewText: "x"}}, 10, 12, 12, 12, 30); len(es) != 0 {
		t.Fatalf("负偏移编辑应被拒绝：%+v", es)
	}
}

// 14. mdimages.go：本地路径 1.5s TTL 键缓存、data: URL 哈希键缓存、imageCache 硬内存上限与条目数上限。
func TestHardeningPass2MDImagesCacheAndHardCap(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewGray(image.Rect(0, 0, 2, 2)))
	imgPath := filepath.Join(alpha.Root, "pic.png")
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	a.W.Proc.ForgetImages()
	t.Cleanup(a.W.Proc.ForgetImages)

	// 14a. 本地路径键在 1.5s TTL 内命中缓存（改文件后 TTL 内仍回旧键，TTL 过期或 ForgetImages 后更新）
	k1, _, err := a.MD().imageKey(alpha.Root, alpha.Root, "pic.png")
	if err != nil || k1 == "" {
		t.Fatalf("第一次 imageKey 失败：%q %v", k1, err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.WriteFile(imgPath, append(pngBuf.Bytes(), 0, 1, 2), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(imgPath, later, later)
	k2, _, err := a.MD().imageKey(alpha.Root, alpha.Root, "pic.png")
	if err != nil || k2 != k1 {
		t.Fatalf("TTL 内应命中路径键缓存：k1=%q k2=%q err=%v", k1, k2, err)
	}
	// 模拟 TTL 过期
	images := a.W.Proc.shared.images
	images.mu.Lock()
	pk := imgPathKey{root: alpha.Root, dir: alpha.Root, u: "pic.png"}
	v := images.pathKeys[pk]
	v.checkedAt = time.Now().Add(-2 * imagePathTTL)
	images.pathKeys[pk] = v
	images.mu.Unlock()
	k3, _, err := a.MD().imageKey(alpha.Root, alpha.Root, "pic.png")
	if err != nil || k3 == k1 {
		t.Fatalf("TTL 过期后应重新 stat 得到新键：k1=%q k3=%q err=%v", k1, k3, err)
	}

	// 14b. 长 data: URL 键进 dataKeys 缓存且受 imageDataKeyMax 封顶
	longData := "data:image/png;base64," + strings.Repeat("A", 400)
	dk1, _, err := a.MD().imageKey(alpha.Root, alpha.Root, longData)
	if err != nil || !strings.HasPrefix(dk1, "data:sha256:") {
		t.Fatalf("长 data: URL 键不对：%q %v", dk1, err)
	}
	images.mu.Lock()
	_, cached := images.dataKeys[longData]
	images.mu.Unlock()
	if !cached {
		t.Fatal("长 data: URL 哈希键未写入 dataKeys 缓存")
	}

	// 14c. imageCache 硬上限：即使全部条目都在 imageHold 内，总字节也不超过 imageHardMaxBytes、条目不超过 imageMaxEntries
	a.W.Proc.ForgetImages()
	now := time.Now()
	images.mu.Lock()
	for i := range 4 {
		en := &imageEntry{key: imgCacheKey{key: strings.Repeat("b", i+1)}, done: true, bytes: 40 << 20, used: now}
		images.m[en.key] = images.lru.PushFront(en)
		images.bytes += en.bytes
	}
	images.trim(now)
	gotBytes := images.bytes
	images.mu.Unlock()
	if gotBytes > imageHardMaxBytes {
		t.Fatalf("可视大图超过硬上限：%d > %d", gotBytes, imageHardMaxBytes)
	}

	a.W.Proc.ForgetImages()
	images.mu.Lock()
	for i := range imageMaxEntries + 50 {
		en := &imageEntry{key: imgCacheKey{key: strings.Repeat("e", 1) + string(rune(0x100+i))}, done: true, bytes: 1024, used: now}
		images.m[en.key] = images.lru.PushFront(en)
		images.bytes += en.bytes
	}
	images.trim(now)
	gotEntries := images.lru.Len()
	images.mu.Unlock()
	if gotEntries > imageMaxEntries {
		t.Fatalf("条目数超过硬上限：%d > %d", gotEntries, imageMaxEntries)
	}
}

// 15. termhist.go：同一毫秒内保存不自删刚写的文件；takeHist / dropHist 拒绝路径穿越名。
func TestHardeningPass2TermHistSameMsAndTraversal(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)

	r := a.Ws.Repos[0]
	a.Term().initTerms(r)
	p := TermsOf(r).Tabs[0].Current()
	fakeTerm(t, a, r, p, 900111)
	p.Term.Feed([]byte("hello termhist\r\n"))

	// 模拟同一毫秒内重复保存：先跑一次保存拿到 name，立刻再把 p.hist 设为相同或连续再保存，文件绝不能被自删
	a.Term().saveTermHist()
	if p.hist == "" {
		t.Fatal("第一次 saveTermHist 未生成回滚文件")
	}
	dir := a.Term().termHistDir()
	// 连续调用多次（同一毫秒内触发 p.hist == name 路径）
	for range 5 {
		a.Term().saveTermHist()
	}
	if _, err := os.Stat(filepath.Join(dir, p.hist)); err != nil {
		t.Fatalf("同毫秒重复 saveTermHist 把刚写的回滚文件删掉了：%v", err)
	}

	// 路径穿越名必须被 takeHist 与 dropHist 拒绝，不能删或读上级目录文件
	outside := filepath.Join(filepath.Dir(dir), "keep-me.vt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.hist = "../keep-me.vt"
	if got := a.Term().takeHist(p); got != nil {
		t.Fatalf("takeHist 不应读取上级目录文件：%q", got)
	}
	a.Term().dropHist("../keep-me.vt")
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("takeHist / dropHist 误删了上级目录文件：%v", err)
	}
}

// 16. blame.go / replacepreview.go / repos.go：inlineBlame 缓存复用与清理、PreviewCount 零分配、ChangedIn O(1) 查询。
func TestHardeningPass2BlamePreviewAndChangedIn(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	// 16a. inlineBlame 命中缓存且 dropBlame 清理缓存指针
	d := docs.NewFile(r.Root, "alpha.txt")
	d.Buf = text.NewBuffer("line0\nline1\n")
	b := &git.Blame{
		Lines: []git.BlameLine{{Hash: "abc123"}, {Hash: "abc123"}},
		Commits: map[string]*git.BlameCommit{
			"abc123": {Hash: "abc123", Short: "abc123", Author: "Alice", Time: time.Now().Add(-5 * time.Minute), Summary: "fix\tbug"},
		},
	}
	BlameOf(d).Blame = b
	in1 := inlineBlame(d)
	in2 := inlineBlame(d)
	if in1.Text == "" || in1 != in2 || BlameOf(d).inCache.b != b {
		t.Fatalf("inlineBlame 缓存未生效：in1=%+v in2=%+v", in1, in2)
	}
	dropBlame(d)
	if BlameOf(d).inCache.b != nil {
		t.Fatal("dropBlame 未清空 inlineBlame 缓存")
	}

	// 16b. PreviewCount 计数准确且零分配
	s := &a.Ws.Search
	s.Res.Matches = []search.Match{
		{Root: alpha.Root, Path: "a.txt", Line: 1, Col: 0},
		{Root: alpha.Root, Path: "a.txt", Line: 2, Col: 0},
		{Root: alpha.Root, Path: "a.txt", Line: 3, Col: 0},
	}
	s.dismissed = map[matchKey]bool{keyOf(s.Res.Matches[1]): true}
	pd := docs.NewReplacePreview(alpha.Root, "a.txt")
	if got := a.Search().PreviewCount(pd); got != 2 {
		t.Fatalf("PreviewCount = %d，要 2", got)
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = a.Search().PreviewCount(pd) }); allocs != 0 {
		t.Fatalf("PreviewCount 应零分配，实际 %.1f", allocs)
	}

	// 16c. ChangedIn 经 ChangeAt 查询
	r.Status = git.Status{Changes: []git.Change{{Kind: git.Unstaged, Path: "alpha.txt", Code: 'M'}}}
	if got := ChangedIn(r, "alpha.txt"); got != 'M' {
		t.Fatalf("ChangedIn = %q，要 'M'", got)
	}
	if got := ChangedIn(r, "missing.txt"); got != 0 {
		t.Fatalf("ChangedIn(missing) = %q，要 0", got)
	}
}
