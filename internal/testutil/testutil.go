// Package testutil 是测试共用的辅助：临时仓库构造器、后台回调队列、推帧等待。
//
// 会改仓库的操作只在这里建的临时仓库上测：用户的 5 个仓库从头到尾只读。
package testutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

// DefaultWorkspace 是真实工作区（环境变量 WORKBENCH_TEST_WS）：只读测试（status / diff / log、截图）用它，没设就跳过。
var DefaultWorkspace = os.Getenv("WORKBENCH_TEST_WS")

// Author 是临时仓库的作者名；README 截图换成英文名，别的测试照旧断言"测试"。
var Author = "测试"

// gitEnv 让临时仓库里的 git 不读本机配置，作者固定。
func gitEnv() []string {
	return append(cleanEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME="+Author, "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME="+Author, "GIT_COMMITTER_EMAIL=t@example.com")
}

// localEnv 是 git rev-parse --local-env-vars 列的、指定 git 操作哪个仓库的环境变量（同 internal/git 的那份，
// testutil 不能 import git：git 的测试要 import testutil）。从 git hook 里跑测试时 GIT_DIR、GIT_INDEX_FILE 是设着的，
// cmd.Dir 管不住，不去掉的话临时仓库上的 add / commit 会写到真仓库里。
var localEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_OBJECT_DIRECTORY", "GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_GRAFT_FILE",
	"GIT_INDEX_FILE", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE", "GIT_PREFIX", "GIT_SHALLOW_FILE",
	"GIT_COMMON_DIR",
}

// cleanEnv 是 os.Environ() 去掉 localEnv（连同 GIT_CONFIG_KEY_n / VALUE_n）。
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(localEnv, k) || strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Run 跑 m 的测试（TestMain 用），里面起的 zsh 读一份空的配置，不读开发机上的 ~/.zshrc：那里常有补全、版本管理器和插件，
// 每个终端多花半秒，机器忙时 15 秒都等不到提示符，还会往主目录里写补全的缓存。外面给了 ZDOTDIR 就用外面的（截图要自己的提示符）。
// 关掉历史文件是因为 zsh 退出时才写它，赶上目录在删就留下半个目录。
func Run(m *testing.M) int {
	if os.Getenv("ZDOTDIR") != "" {
		return m.Run()
	}
	dir, err := os.MkdirTemp("", "zdotdir")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte("unset HISTFILE\n"), 0o644); err != nil {
		panic(err)
	}
	os.Setenv("ZDOTDIR", dir)
	return m.Run()
}

// Budget 是验收里的时长预算：-race 下整条链路慢一两倍，预算放宽到 3 倍；平常就是 d。
func Budget(d time.Duration) time.Duration {
	if Race {
		return 3 * d
	}
	return d
}

// Repo 是测试里的一个临时仓库。
type Repo struct {
	t    testing.TB
	Root string
}

// NewRepo 在临时目录下建一个空仓库 name（main 分支，作者信息写进仓库自己的配置，
// 因为应用里的 commit 用的是这台机器的环境）。
func NewRepo(t testing.TB, name string) *Repo {
	t.Helper()
	return templated(t, "new", name, (*Repo).init)
}

func (r *Repo) init() {
	r.t.Helper()
	r.Git("init", "-q", "-b", "main")
	r.Git("config", "user.name", Author)
	r.Git("config", "user.email", "t@example.com")
	r.Git("config", "commit.gpgsign", "false")
	// commit、merge、fetch 这些完了会起一个脱离出去的 git maintenance，命令返回了它还在仓库里（拿着、随后删掉
	// .git/objects/maintenance.lock）。测试接着读仓库目录，列到这个文件再去读时它已经没了。写在仓库配置里：
	// 测试自己跑的 git 和被测的应用跑的 git 都不起它
	r.Git("config", "maintenance.auto", "false")
}

// Git 在仓库里跑 git，失败就 Fatal，返回去掉首尾空白的输出。
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	return r.gitWith(nil, args...)
}

// gitWith 同 Git，多加几个环境变量。
func (r *Repo) gitWith(env []string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Root
	cmd.Env = append(gitEnv(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// In 是同一个测试里的另一个目录（如 git worktree add 出来的工作树），Git / Write / Commit 在那里跑。
func (r *Repo) In(dir string) *Repo { return &Repo{t: r.t, Root: dir} }

// Write 写仓库里的文件（需要时建目录）。
func (r *Repo) Write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.Root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// Commit 暂存全部并提交。
func (r *Repo) Commit(msg string) {
	r.t.Helper()
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", msg)
}

// ManyCommits 在当前分支上一下接 n 个空提交（"m1" … "mn"，从 2026-09 起一秒一个，读好几页历史的测试用）。不动工作区。
func (r *Repo) ManyCommits(n int) {
	r.t.Helper()
	r.fastImport(n, func(i int) (string, time.Time) {
		return fmt.Sprintf("m%d", i+1), time.Unix(1790000001+int64(i), 0).UTC()
	}, "")
}

// CommitsAt 在当前分支上一下接 n 个提交，第 i 个（从 0 起）的信息和时间是 at(i)，把 file 写成信息加换行。
// 完了工作区是最后一个提交的样子（没提交的改动没了）。
func (r *Repo) CommitsAt(file string, n int, at func(i int) (msg string, when time.Time)) {
	r.t.Helper()
	r.fastImport(n, at, file)
	r.Git("reset", "-q", "--hard")
}

// fastImport 用 git fast-import 接 n 个提交，file 不为空就每个都写它：一条条 git commit 一个要起两个 git，
// 几十个提交就是一两秒，这样一共起一个。
func (r *Repo) fastImport(n int, at func(i int) (string, time.Time), file string) {
	r.t.Helper()
	ref := r.Git("symbolic-ref", "HEAD")
	head := r.Git("for-each-ref", "--format=%(objectname)", ref) // 一个提交都没有的仓库是空的
	var b strings.Builder
	for i := range n {
		msg, when := at(i)
		fmt.Fprintf(&b, "commit %s\ncommitter %s <t@example.com> %d %s\ndata %d\n%s\n", ref, Author, when.Unix(), when.Format("-0700"), len(msg), msg)
		if i == 0 && head != "" {
			fmt.Fprintf(&b, "from %s\n", head)
		}
		if file != "" {
			fmt.Fprintf(&b, "M 100644 inline %s\ndata %d\n%s\n\n", file, len(msg)+1, msg)
		}
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir, cmd.Env, cmd.Stdin = r.Root, gitEnv(), strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git fast-import: %v\n%s", err, out)
	}
}

// SubmoduleRepo 建一个有两个子模块的临时仓库 name：lib 是另一个临时仓库（两次提交，a.txt、b.txt），
// vendor/lib 初始化了、检出着记录的那次，"vendor/lib 2"（路径里有空格）登记了但 deinit 了（没初始化，留着空目录）。
// 子模块从本机路径克隆，要 -c protocol.file.allow=always（git 2.38 起默认不让）。
func SubmoduleRepo(t testing.TB, name string) (main, lib *Repo) {
	t.Helper()
	lib = NewRepo(t, "lib")
	lib.Write("a.txt", "a\n")
	lib.Commit("a")
	lib.Write("b.txt", "b\n")
	lib.Commit("b")
	main = NewRepo(t, name)
	main.Write("README.md", "main\n")
	main.Commit("初始")
	main.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", lib.Root, "vendor/lib")
	main.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", lib.Root, "vendor/lib 2")
	main.Commit("加子模块")
	main.Git("submodule", "deinit", "-q", "--", "vendor/lib 2")
	return main, lib
}

// ConflictRepo 建一个合并到一半、file 有冲突的临时仓库 name：提交 base，feature 分支改成 theirs、main 改成 ours，
// 再在 main 上 git merge feature（应该失败）。theirs / ours 为空串是 feature / main 上删掉这个文件。git 不读本机配置，
// 冲突标记是默认的样子（<<<<<<< HEAD … >>>>>>> feature，没有 diff3 那段）。
func ConflictRepo(t testing.TB, name, file, base, ours, theirs string) *Repo {
	t.Helper()
	r := NewRepo(t, name)
	r.Write(file, base)
	r.Commit("初始提交")
	r.Git("switch", "-q", "-c", "feature")
	if theirs == "" {
		r.Git("rm", "-q", file)
	} else {
		r.Write(file, theirs)
	}
	r.Commit("分支上改")
	r.Git("switch", "-q", "main")
	if ours == "" {
		r.Git("rm", "-q", file)
	} else {
		r.Write(file, ours)
	}
	r.Commit("主线上改")
	cmd := exec.Command("git", "merge", "feature")
	cmd.Dir = r.Root
	cmd.Env = gitEnv()
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("git merge feature 应有冲突: %s", out)
	}
	return r
}

// ConflictsRepo 建一个停在合并（把 feature 合进 main）里的仓库，files 每个都有一处冲突（“我的”“他们的”）。
func ConflictsRepo(t testing.TB, name string, files ...string) *Repo {
	t.Helper()
	r := NewRepo(t, name)
	all := func(line, msg string) {
		for _, f := range files {
			r.Write(f, "1\n"+line+"\n3\n")
		}
		r.Commit(msg)
	}
	all("2", "初始提交")
	r.Git("switch", "-q", "-c", "feature")
	all("他们的", "分支上改")
	r.Git("switch", "-q", "main")
	all("我的", "主线上改")
	r.GitFails("merge", "feature")
	return r
}

// GitFails 同 Git，但这条命令应该失败（停在冲突上的 merge / rebase / cherry-pick）：成功了就 Fatal。
// 带 GIT_EDITOR=true，不会等编辑器。返回输出。
func (r *Repo) GitFails(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Root
	cmd.Env = append(gitEnv(), "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true")
	out, err := cmd.CombinedOutput()
	if err == nil {
		r.t.Fatalf("git %s 应该失败: %s", strings.Join(args, " "), out)
	}
	return string(out)
}

// RebaseRepo 建一个变基停在第 1 / 2 步冲突上的临时仓库 name：提交 base（f.txt = "1\n2\n3\n"），
// topic 分支上 "topic one"（第 2 行改成 T）、"topic two"（加 g.txt），main 上 "main change"（第 2 行改成 M），
// 再在 topic 上 git rebase main（第一个提交冲突）。
func RebaseRepo(t testing.TB, name string) *Repo {
	t.Helper()
	r := NewRepo(t, name)
	r.Write("f.txt", "1\n2\n3\n")
	r.Commit("base")
	r.Git("switch", "-q", "-c", "topic")
	r.Write("f.txt", "1\nT\n3\n")
	r.Commit("topic one")
	r.Write("g.txt", "g\n")
	r.Commit("topic two")
	r.Git("switch", "-q", "main")
	r.Write("f.txt", "1\nM\n3\n")
	r.Commit("main change")
	r.Git("switch", "-q", "topic")
	r.GitFails("rebase", "main")
	return r
}

// CommitAt 同 Commit，作者和提交时间是 when（"所有仓库"的历史按时间合并，测试要定好先后）。
func (r *Repo) CommitAt(msg string, when time.Time) {
	r.t.Helper()
	d := when.Format(time.RFC3339)
	r.Git("add", "-A")
	r.gitWith([]string{"GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + d}, "commit", "-q", "-m", msg)
}

// CommitAs 同 CommitAt，作者是 author（"名字 <邮箱>"；提交者照旧）：历史按作者搜的测试要两个人。
func (r *Repo) CommitAs(msg, author string, when time.Time) {
	r.t.Helper()
	d := when.Format(time.RFC3339)
	r.Git("add", "-A")
	r.gitWith([]string{"GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + d}, "commit", "-q", "-m", msg, "--author", author)
}

// DemoLines 是 TempRepo 里 a.txt 提交时的 40 行。
func DemoLines() []string {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("第 %d 行", i+1)
	}
	return lines
}

// TempRepo 建现有界面测试用的小仓库：main 上两个提交，feature 分支上再一个，
// 工作区里 a.txt 改了第 20 行、u.txt 未跟踪。返回仓库根和指向它的 .code-workspace。
func TempRepo(t testing.TB) (root, ws string) {
	t.Helper()
	r := templated(t, "demo", "demo", func(r *Repo) {
		r.init()
		r.Write("README.md", "# demo\n\n第一行\n")
		r.Commit("初始提交")
		lines := DemoLines()
		r.Write("a.txt", strings.Join(lines, "\n")+"\n")
		r.Commit("加 a.txt")
		r.Git("switch", "-q", "-c", "feature")
		r.Write("feat.txt", "feature\n")
		r.Commit("feature 提交")
		r.Git("switch", "-q", "main")
		lines[19] = "第 20 行（改过）"
		r.Write("a.txt", strings.Join(lines, "\n")+"\n")
		r.Write("u.txt", "未跟踪\n")
	})
	return r.Root, Workspace(t, r.Root)
}

// ThreeRepos 建多仓库测试用的工作区：alpha、beta、gamma 三个仓库，提交按时间交错
// （从新到旧：gamma 1、alpha 3、beta 2、alpha 2、beta 1、alpha 1，相隔一小时）。
// alpha 改了 alpha.txt、notes.md 未跟踪；beta 改了 beta.go；gamma 是干净的。
func ThreeRepos(t testing.TB) (alpha, beta, gamma *Repo, ws string) {
	t.Helper()
	base := time.Date(2026, 10, 1, 9, 0, 0, 0, time.Local)
	at := func(h int) time.Time { return base.Add(time.Duration(h) * time.Hour) }
	alpha = templated(t, "alpha", "alpha", func(r *Repo) {
		r.init()
		r.Write("alpha.txt", "一\n")
		r.CommitAt("alpha 1", at(0))
		r.Write("alpha.txt", "一\n二\n")
		r.CommitAt("alpha 2", at(2))
		r.Write("alpha.txt", "一\n二\n三\n")
		r.CommitAt("alpha 3", at(4))
		r.Write("alpha.txt", "一\n二\n三（改过）\n")
		r.Write("notes.md", "草稿\n")
	})
	beta = templated(t, "beta", "beta", func(r *Repo) {
		r.init()
		r.Write("beta.go", "package beta\n")
		r.CommitAt("beta 1", at(1))
		r.Write("beta.go", "package beta\n\nconst N = 1\n")
		r.CommitAt("beta 2", at(3))
		r.Write("beta.go", "package beta\n\nconst N = 2\n")
	})
	gamma = templated(t, "gamma", "gamma", func(r *Repo) {
		r.init()
		r.Write("gamma.md", "# gamma\n")
		r.CommitAt("gamma 1", at(5))
	})
	return alpha, beta, gamma, Workspace(t, alpha.Root, beta.Root, gamma.Root)
}

// Workspace 在临时目录写一个列出 roots 的 .code-workspace，返回它的路径。
func Workspace(t testing.TB, roots ...string) string {
	t.Helper()
	return NamedWorkspace(t, "demo", roots...)
}

// NamedWorkspace 同 Workspace，文件叫 name.code-workspace，每次都在新的临时目录里。
func NamedWorkspace(t testing.TB, name string, roots ...string) string {
	t.Helper()
	folders := make([]map[string]string, len(roots))
	for i, r := range roots {
		folders[i] = map[string]string{"path": r}
	}
	ws := filepath.Join(t.TempDir(), name+".code-workspace")
	data, _ := json.Marshal(map[string]any{"folders": folders})
	if err := os.WriteFile(ws, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

// GitOut 在仓库里跑一条只读 git 命令（用本机环境），返回去掉首尾空白的输出。
func GitOut(t testing.TB, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = cleanEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Queue 收下后台 goroutine 交回主线程的回调（应用里是 app 的 update），测试按帧跑掉。
type Queue chan func()

// NewQueue 建一个回调队列。
func NewQueue() Queue { return make(Queue, 256) }

// Post 排一个回调，可以从任何 goroutine 调。
func (q Queue) Post(fn func()) { q <- fn }

// Drain 在当前（测试主）goroutine 上跑掉排着的回调。
func (q Queue) Drain() {
	for {
		select {
		case fn := <-q:
			fn()
		default:
			return
		}
	}
}

// Pause 歇到下一个回调进来（跑掉它），最多歇 d：等后台的循环用它，交回来了就接着看，不用睡满。
func (q Queue) Pause(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case fn := <-q:
		fn()
	case <-t.C:
	}
}

// Wait 跑回调直到 cond 成立，过了 timeout 就 Fatal。
func (q Queue) Wait(t testing.TB, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		q.Drain()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等 %s 超时", what)
		}
		q.Pause(5 * time.Millisecond)
	}
}

// Tester 是推帧、看界面上有什么字：*ui.Tester，或者 uitest 包过的那个。
type Tester interface {
	Frame()
	Texts() []string
}

// Waiter 返回一个等待函数：推帧、跑回调，直到 cond 成立；超时就 Fatal 并打出界面上的文字。
func Waiter(t testing.TB, tt Tester, q Queue, timeout time.Duration) func(what string, cond func() bool) {
	return func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for {
			q.Drain()
			tt.Frame()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("等 %s 超时；texts=%q", what, tt.Texts())
			}
			q.Pause(15 * time.Millisecond)
		}
	}
}

// WaitTerm 推帧直到终端屏幕上出现 want。
func WaitTerm(t testing.TB, tt Tester, term *terminal.Terminal, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !strings.Contains(term.Text(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("等 %q 超时，屏幕是:\n%s", want, term.Text())
		}
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
	}
}

// WaitTermReady 推帧直到 shell 画出了提示符：屏幕上有字，且 settle 内没再变。在这之前敲的字
// 会被终端先回显一遍、提示符出来后再画一遍（截图里多出一行）。
func WaitTermReady(t testing.TB, tt Tester, term *terminal.Terminal, settle, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last, since := "", time.Now()
	for {
		s := strings.TrimSpace(term.Text())
		if s != last {
			last, since = s, time.Now()
		} else if s != "" && time.Since(since) >= settle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等提示符超时，屏幕是:\n%s", term.Text())
		}
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
	}
}

// WaitTermGone 推帧直到终端屏幕上不再有 s。
func WaitTermGone(t testing.TB, tt Tester, term *terminal.Terminal, s string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for strings.Contains(term.Text(), s) {
		if time.Now().After(deadline) {
			t.Fatalf("等 %q 消失超时，屏幕是:\n%s", s, term.Text())
		}
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
	}
}

// HoldGit 让带着参数 arg 的 git 命令（如 "blob"）都停住，到调用返回的函数（或测试结束）才接着跑：假装读得慢。
// 靠 PATH 里放一个同名的脚本。
func HoldGit(t testing.TB, arg string) (release func()) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("没有 git")
	}
	bin := t.TempDir()
	hold := filepath.Join(bin, "hold")
	script := fmt.Sprintf(`#!/bin/sh
for a; do
	if [ "$a" = '%s' ]; then
		while [ -e '%s' ]; do sleep 0.02; done
	fi
done
exec '%s' "$@"
`, arg, hold, real)
	if err := errors.Join(os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755), os.WriteFile(hold, nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	release = func() { os.Remove(hold) }
	t.Cleanup(release)
	return release
}

// BreakTexts 是比对换行规则（textenc.LF、LineEnding 和各处特化的写法、编辑器的缓冲区）用的一批文字：a、\r、\n
// 拼成的长度不超过 6 的全部 1093 个（空行、开头就换行、没有最后的换行、\r\r\n 都在里面），再加 n 个随机拼的
// （字、中文、Tab、\n、\r\n、单独的 \r 混着，最多 23 段）。同一个 n 每次一样。
func BreakTexts(n int) []string {
	var out []string
	var walk func(s string)
	walk = func(s string) {
		out = append(out, s)
		if len(s) < 6 {
			for _, c := range []string{"a", "\r", "\n"} {
				walk(s + c)
			}
		}
	}
	walk("")
	pieces := []string{"a", "xy", "中文", " ", "\t", "\n", "\r\n", "\r", "\n\n", "\r\r", "\r\n\r\n", "\n\r"}
	r := rand.New(rand.NewPCG(1, uint64(n)))
	for range n {
		var b strings.Builder
		for range r.IntN(24) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		out = append(out, b.String())
	}
	return out
}

// Settle 等 fn 返回：测试收尾时等后台还在写临时目录的活儿做完，不然 t.TempDir 删到一半又多出文件来。10 秒还没等到就报错，不一直挂着。
func Settle(t testing.TB, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Errorf("等 %s 超时", what)
	}
}
