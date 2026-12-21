package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 常见失败认得出（用真的 git / ssh 原文），认不出的返回空。
func TestExplain(t *testing.T) {
	cases := []struct{ out, want string }{
		{"To github.com:o/r.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to 'github.com:o/r.git'", "先拉取"},
		{" ! [rejected]        main -> main (non-fast-forward)", "先拉取"},
		{" ! [rejected]        main -> main (stale info)", "先抓取"},
		{" ! [rejected]        v1 -> v1 (already exists)\nerror: failed to push some refs to 'o.git'\nhint: Updates were rejected because the tag already exists in the remote.", "同名的标签"},
		{" ! [rejected] v1         -> v1  (would clobber existing tag)", "先删掉本地那个"},
		{"remote: Invalid username or token. Password authentication is not supported for Git operations.\nfatal: Authentication failed for 'https://github.com/o/r.git/'", "访问令牌"},
		{"fatal: could not read Username for 'https://github.com': terminal prompts disabled", "访问令牌"},
		{"git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.", "SSH 密钥"},
		{"Host key verification failed.\nfatal: Could not read from remote repository.", "指纹"},
		{"remote: Repository not found.\nfatal: repository 'https://github.com/o/nope.git/' not found", "不存在"},
		{"fatal: '/tmp/x' does not appear to be a git repository\nfatal: Could not read from remote repository.", "不存在"},
		{"ssh: Could not resolve hostname githb.com: nodename nor servname provided, or not known\nfatal: Could not read from remote repository.", "连不上"},
		{"fatal: unable to access 'https://github.com/o/r.git/': Could not resolve host: github.com", "连不上"},
		{"fatal: destination path 'r' already exists and is not an empty directory.", "不是空的"},
		{"fatal: Unable to create '/x/.git/index.lock': File exists.", "锁文件"},
		{"error: Your local changes to the following files would be overwritten by merge:\n\ta.txt", "会被覆盖"},
		{"Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt", "有冲突"},
		{"fatal: not something we can merge", ""},
		{"", ""},
	}
	for _, c := range cases {
		got := Explain(c.out)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%q → %q，应含 %q", c.out, got, c.want)
		}
	}
}

// git 一个字没说就失败了，不只报"exit status 1"：钩子拦下了提交；两边没有共同的祖先，比不了。
func TestSilentFailure(t *testing.T) {
	r := testutil.NewRepo(t, "silent")
	r.Write("a.txt", "1\n")
	r.Commit("base")
	r.Write(".git/hooks/pre-commit", "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(filepath.Join(r.Root, ".git/hooks/pre-commit"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := RunOp(t.Context(), r.Root, "", "commit", "-q", "--allow-empty", "-m", "x"); err == nil || !strings.Contains(err.Error(), "钩子") {
		t.Errorf("钩子拦下的提交：%v", err)
	}
	orphan := r.Git("commit-tree", "-m", "另一头", "HEAD^{tree}")
	if _, _, _, err := BranchFiles(t.Context(), r.Root, "HEAD", orphan); err == nil || err.Error() != "两边没有共同的祖先，没法比较" {
		t.Errorf("没有共同的祖先：%v", err)
	}
}

// slowAlias 是一个 git 别名，跑 dir 里的脚本 body（sh）。
func slowAlias(t *testing.T, body string) []string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "slow.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"-c", "alias.slow=!" + script, "slow"}
}

// shortTimeout 把 opTimeout 改成 d，测试完改回来。
func shortTimeout(t *testing.T, d time.Duration) {
	old := opTimeout
	opTimeout = d
	t.Cleanup(func() { opTimeout = old })
}

// 超时钟：没有 Keep 时到点就停（返回超时的错误）；Hold 着的时候不算，Release 后重新算一整段。
// 时限是 1 s、命令跑 1.2 s：命令比时限长，所以不 Hold / 不 Touch 一定超时；Release 在 1 s 时，之后还有一整段 1 s，
// 命令只剩 0.2 s 加 git 起子进程的时间。原先是 400 ms 的时限、只留 300 ms 给起进程，整套测试并行、机器忙时不够。
func TestOpTimeoutKeep(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	limit := testutil.Budget(time.Second)
	shortTimeout(t, limit)
	ctx := context.Background()
	long := fmt.Sprintf("sleep %.1f; echo done", (limit + limit/5).Seconds())

	_, err := RunOpKeep(ctx, root, "", nil, nil, slowAlias(t, long)...)
	if err == nil || !strings.Contains(err.Error(), "没结束，已终止") {
		t.Fatalf("没 Hold：%v，应超时", err)
	}

	k := &Keep{}
	k.Hold() // 开始前就 Hold：像凭据框一开始就弹出来
	go func() {
		time.Sleep(limit)
		k.Release()
	}()
	if out, err := RunOpKeep(ctx, root, "", nil, k, slowAlias(t, long)...); err != nil || out != "done" {
		t.Fatalf("Hold 着：%q %v，应跑完", out, err)
	}

	// Touch 让它多活：每 150 ms 碰一下，比时限长的命令不会到点被停
	k2 := &Keep{}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(150 * time.Millisecond):
				k2.Touch()
			}
		}
	}()
	out, err := RunOpKeep(ctx, root, "", nil, k2, slowAlias(t, long)...)
	close(stop)
	if err != nil || out != "done" {
		t.Fatalf("Touch 着：%q %v，应跑完", out, err)
	}

	var nilKeep *Keep // 应用里没有凭据框的命令传 nil，Touch / Hold / Release 都得能调
	nilKeep.Touch()
	nilKeep.Hold()
	nilKeep.Release()
}

// RunStream：进度一段一段交出来（\r 切开），一直有进度就不超时，输出里 \r 刷新的只留最后一次；
// 一段时间没有新进度就停，返回没有进展的错误；取消返回 ErrCanceled。
func TestRunStream(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	shortTimeout(t, testutil.Budget(800*time.Millisecond)) // 原先写死 400 ms：机器忙、-race 下起进程慢一点就被当成“没有进展”
	ctx := context.Background()

	body := "echo out\nfor i in 10 20 30 40 50 60 70 80 90 100; do printf 'Receiving objects: %s%%\\r' $i >&2; sleep 0.1; done\necho 'Receiving objects: 100%, done.' >&2"
	var mu sync.Mutex
	var chunks []string
	out, err := RunStream(ctx, root, nil, nil, func(s string) {
		mu.Lock()
		chunks = append(chunks, s)
		mu.Unlock()
	}, slowAlias(t, body)...)
	if err != nil {
		t.Fatalf("有进度：%v", err)
	}
	if len(chunks) != 11 || chunks[0] != "Receiving objects: 10%" || chunks[10] != "Receiving objects: 100%, done." {
		t.Fatalf("进度段 %q", chunks)
	}
	if out != "out\nReceiving objects: 100%, done." {
		t.Fatalf("输出 %q", out)
	}

	_, err = RunStream(ctx, root, nil, nil, nil, slowAlias(t, "echo start >&2; sleep 3")...)
	if err == nil || !strings.Contains(err.Error(), "没有进展") {
		t.Fatalf("没进度：%v", err)
	}

	// 下面三步测的不是"没有进展"：时限放回平常的长度。最后一步只有 stdout 在出（不算进度），机器忙时 800 ms 里跑不完
	shortTimeout(t, time.Minute)
	cctx, cancel := context.WithCancel(ctx)
	started := make(chan struct{})
	var once sync.Once
	go func() {
		<-started
		cancel()
	}()
	_, err = RunStream(cctx, root, nil, nil, func(string) { once.Do(func() { close(started) }) }, slowAlias(t, "echo start >&2; sleep 3")...)
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("取消：%v", err)
	}

	_, err = RunStream(ctx, root, nil, nil, nil, slowAlias(t, "echo 'fatal: nope' >&2; exit 128")...)
	if err == nil || err.Error() != "fatal: nope" {
		t.Fatalf("失败：%v", err)
	}

	// stdout 最多留 maxStreamStdout 字节，多出的丢掉；命令照常跑完，stderr 的最后一行照收
	out, err = RunStream(ctx, root, nil, nil, nil, slowAlias(t, "head -c 2097152 /dev/zero | tr '\\0' x; echo done >&2")...)
	if err != nil || out != strings.Repeat("x", maxStreamStdout)+"\ndone" {
		t.Fatalf("2 MB 的 stdout：留了 %d 字节，结尾 %q，err=%v", len(out), out[max(len(out)-8, 0):], err)
	}
}

// readChunks 按 \r、\n 切，空段不要；\r 结尾的那段被下一段盖掉；只留最后 maxStreamLines 行。
func TestReadChunks(t *testing.T) {
	var got []string
	lines := readChunks(strings.NewReader("a 1%\ra 2%\ra done\nline2\n\n  \nlast"), func(s string) { got = append(got, s) })
	if want := []string{"a 1%", "a 2%", "a done", "line2", "last"}; !slices.Equal(got, want) {
		t.Errorf("段 %q，应为 %q", got, want)
	}
	if want := []string{"a done", "line2", "last"}; !slices.Equal(lines, want) {
		t.Errorf("行 %q，应为 %q", lines, want)
	}
	// ssh 的报错一行以 \r\n 结尾：是完整的一行，不给下一行盖掉（不然失败的原因就没了，Explain 也认不出）
	lines = readChunks(strings.NewReader("a 1%\ra 2%\r\nPermission denied (publickey).\r\nfatal: no\n"), func(string) {})
	if want := []string{"a 2%", "Permission denied (publickey).", "fatal: no"}; !slices.Equal(lines, want) {
		t.Errorf("\\r\\n 结尾的行 %q，应为 %q", lines, want)
	}
	var b strings.Builder
	for i := range maxStreamLines + 50 {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	lines = readChunks(strings.NewReader(b.String()), func(string) {})
	if len(lines) != maxStreamLines || lines[0] != "l50" {
		t.Errorf("留了 %d 行，第一行 %q", len(lines), lines[0])
	}
}

// readChunks 一行最长 maxStreamLine，只留最后 maxStreamLines 行，底层数组不跟着一直长。
func TestReadChunksCapped(t *testing.T) {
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
