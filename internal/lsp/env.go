package lsp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 登录环境：从 Dock 启动的应用只有 launchd 给的最小 PATH，Homebrew、go install、npm -g 装的语言服务器都不在上面。
// 所以跑一次登录 shell 取它的环境（标记之后的 env -0），缓存起来；语言服务器按这份环境的 PATH 找到绝对路径后直接 exec，
// 不经过 shell（rc 往 stdout 打的字会破坏分帧，每次重启也省下 shell 的启动时间）。

// envMarker 打在 env -0 前面：rc 文件打出来的字都在它前面，只解析它后面的。
const envMarker = "\x00GROVE\x00"

// envScript 是交给登录 shell -lc 的命令；printf 的 \0 在 zsh、bash、fish 里都是 NUL。
const envScript = `printf '\0GROVE\0'; env -0`

// EnvTTL 是登录环境缓存多久。
const EnvTTL = 10 * time.Minute

// EnvTimeout 是跑一次登录 shell 最多等多久。
const EnvTimeout = 10 * time.Second

// Runner 跑 name args… 返回标准输出；测试用它代替真的登录 shell。
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// runShell 是默认的 Runner：标准输入接 /dev/null，自己一个进程组，超时或取消时连同它起的子进程一起杀掉。
func runShell(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, EnvTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	c.Stdout = &out
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	err := c.Run()
	return out.Bytes(), err
}

// LoginEnv 取并缓存登录 shell 的环境。零值可用（Shell 空是 $SHELL，再没有是 /bin/zsh）；并发安全。
// 建好以后换 shell 用 SetShell，不要直接写 Shell。
type LoginEnv struct {
	Shell string
	Run   Runner           // nil 是真的跑 shell
	TTL   time.Duration    // 0 是 EnvTTL
	Now   func() time.Time // nil 是 time.Now

	mu      sync.Mutex // 只护着下面这些，不在跑 shell 的时候拿着（Reset 在界面线程上调，不能等 shell）
	env     []string
	err     error
	at      time.Time
	ok      bool
	gen     int           // 每 Reset 一次加一：跑之前记下，跑完对不上就不缓存
	running chan struct{} // 正在跑的那次 shell，跑完关上；没在跑为 nil
	runGen  int           // 正在跑的那次是哪一代起的
}

func (e *LoginEnv) shell() string {
	if e.Shell != "" {
		return e.Shell
	}
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/zsh"
}

// Get 返回登录环境（"K=V" 列表）。缓存没过期时直接返回；过期了重新跑一次 shell（同时只跑一个，别的调用等它，
// ctx 取消了就不等）。shell 跑失败或输出里没有标记时，返回本进程的环境和那个错误（也缓存，免得每次都等一个坏掉的 rc）。
func (e *LoginEnv) Get(ctx context.Context) ([]string, error) {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	ttl := e.TTL
	if ttl <= 0 {
		ttl = EnvTTL
	}
	e.mu.Lock()
	for {
		if e.ok && now().Sub(e.at) < ttl {
			env, err := e.env, e.err
			e.mu.Unlock()
			return env, err
		}
		if e.running == nil || e.runGen != e.gen { // 没在跑，或者在跑的是 Reset 之前起的：自己跑
			break
		}
		wait := e.running
		e.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return os.Environ(), ctx.Err()
		}
		e.mu.Lock()
	}
	done, gen, sh := make(chan struct{}), e.gen, e.shell()
	e.running, e.runGen = done, gen
	e.mu.Unlock()

	env, err := e.run(ctx, sh)

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running == done {
		e.running = nil
	}
	close(done)
	if gen == e.gen && ctx.Err() == nil { // 被取消的、跑的时候 Reset 过的不缓存
		e.env, e.err, e.at, e.ok = env, err, now(), true
	}
	return env, err
}

// run 跑一次登录 shell sh 取环境；失败时是本进程的环境和错误。
func (e *LoginEnv) run(ctx context.Context, sh string) ([]string, error) {
	run := e.Run
	if run == nil {
		run = runShell
	}
	out, err := run(ctx, sh, "-lc", envScript)
	env, perr := ParseEnv(out)
	switch {
	case perr == nil:
		err = nil // 有标记、解出来了：rc 末尾报错导致的退出码不算失败
	case err == nil:
		err = perr
	default:
		err = fmt.Errorf("lsp: 登录 shell %s 失败：%w", sh, err)
	}
	if err != nil {
		env = os.Environ()
	}
	return env, err
}

// Reset 丢掉缓存，下次 Get 重新跑 shell（用户改了 Shell 设置、装了新工具后点"重启"时用）。不等正在跑的 shell：
// 它跑完的结果不进缓存，之后的 Get 另跑一次。
func (e *LoginEnv) Reset() {
	e.mu.Lock()
	e.ok = false
	e.gen++
	e.mu.Unlock()
}

// SetShell 换成用 sh 取环境（空是 $SHELL）：变了就像 Reset 一样丢掉缓存，正在跑的旧 shell 的结果不进缓存。
func (e *LoginEnv) SetShell(sh string) {
	e.mu.Lock()
	if sh != e.Shell {
		e.Shell, e.ok = sh, false
		e.gen++
	}
	e.mu.Unlock()
}

// ErrNoMarker 是登录 shell 的输出里没有标记（命令没跑到 env -0）。
var ErrNoMarker = errors.New("lsp: 登录 shell 的输出里没有环境")

// ParseEnv 解析 envScript 的输出：只看最后一个标记之后、用 NUL 分开的 "K=V"，不合格的项跳过。
func ParseEnv(out []byte) ([]string, error) {
	i := bytes.LastIndex(out, []byte(envMarker))
	if i < 0 {
		return nil, ErrNoMarker
	}
	var env []string
	for _, kv := range bytes.Split(out[i+len(envMarker):], []byte{0}) {
		k, _, ok := bytes.Cut(kv, []byte("="))
		if !ok || len(k) == 0 || bytes.ContainsAny(k, "\n\r ") {
			continue
		}
		env = append(env, string(kv))
	}
	return env, nil
}

// Getenv 是 env 里 key 的值（后出现的为准）。
func Getenv(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

// MergeEnv 是 base 加上 over 的覆盖项：over 里的键替换 base 里同名的，其余追加；顺序保持 base 的。
func MergeEnv(base, over []string) []string {
	if len(over) == 0 {
		return base
	}
	idx := map[string]int{}
	out := make([]string, 0, len(base)+len(over))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if i, ok := idx[k]; ok {
			out[i] = kv
			continue
		}
		idx[k] = len(out)
		out = append(out, kv)
	}
	for _, kv := range over {
		k, _, _ := strings.Cut(kv, "=")
		if i, ok := idx[k]; ok {
			out[i] = kv
			continue
		}
		idx[k] = len(out)
		out = append(out, kv)
	}
	return out
}

// MissingError 是按登录环境的 PATH 找不到语言服务器的可执行文件。
type MissingError struct {
	Name string // 要找的命令
}

func (e *MissingError) Error() string {
	return "lsp: 找不到 " + e.Name + "（登录 shell 的 PATH 里没有）"
}

// Is 让 errors.Is(err, exec.ErrNotFound) 成立。
func (e *MissingError) Is(target error) bool { return target == exec.ErrNotFound }

// LookPath 按 env 里的 PATH 找可执行文件 name，返回绝对路径。name 带 / 时只检查它本身（相对路径不收）。
// 找不到返回 *MissingError。
func LookPath(name string, env []string) (string, error) {
	if name == "" {
		return "", &MissingError{Name: name}
	}
	if strings.Contains(name, "/") {
		if filepath.IsAbs(name) && executable(name) {
			return name, nil
		}
		return "", &MissingError{Name: name}
	}
	for _, dir := range filepath.SplitList(Getenv(env, "PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue // 不在相对目录（包括当前目录）里找
		}
		p := filepath.Join(dir, name)
		if executable(p) {
			return p, nil
		}
	}
	return "", &MissingError{Name: name}
}

func executable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}
