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
	"time"
)

// 登录环境：从 Dock 启动的应用只有 launchd 给的最小 PATH，Homebrew、go install、npm -g 装的语言服务器都不在上面。
// 所以跑一次登录 shell 取它的环境（标记之后的 env -0），缓存起来；语言服务器按这份环境的 PATH 找到绝对路径后直接 exec，
// 不经过 shell（rc 往 stdout 打的字会破坏分帧，每次重启也省下 shell 的启动时间）。

// envMarker / envEndMarker 夹在 env -0 前后：rc 文件打出来的字都在 envMarker 前面，
// EXIT trap 打出来的字都在 envEndMarker 后面，只解析中间这段。
const (
	envMarker    = "\x00GROVE\x00"
	envEndMarker = "\x00ENDGROVE\x00"
)

// envScript 是交给登录 shell -lc 的命令；printf 的 \0 在 zsh、bash、fish 里都是 NUL。
const envScript = `printf '\0GROVE\0'; env -0; printf '\0ENDGROVE\0'`

// maxEnvBytes 是登录 shell 标准输出的上限，防止异常 rc 无限刷屏撑爆内存。
const maxEnvBytes = 1 << 20

// EnvTTL 是登录环境成功时的缓存时长。
const EnvTTL = 10 * time.Minute

// EnvErrorTTL 是登录 shell 临时失败（如超时）后的短退避缓存时长，避免把偶发超时负缓存 10 分钟。
const EnvErrorTTL = 15 * time.Second

// EnvTimeout 是跑一次登录 shell 最多等多久。
const EnvTimeout = 10 * time.Second

// Runner 跑 name args… 返回标准输出；测试用它代替真的登录 shell。
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// cappedBuffer 最多保留 max 字节，超出后静默丢弃（不返回写错，避免给子进程触发 SIGPIPE）。
type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if rem := c.max - c.buf.Len(); rem > 0 {
		c.buf.Write(p[:min(len(p), rem)])
	}
	return len(p), nil
}

// runShell 是默认的 Runner：标准输入接 /dev/null，独立会话（Setsid，无控制终端防 SIGTTIN 挂起），超时或取消时连同子进程组一起杀掉。
func runShell(ctx context.Context, name string, args ...string) ([]byte, error) {
	innerCtx, cancel := context.WithTimeout(ctx, EnvTimeout)
	defer cancel()
	c := exec.CommandContext(innerCtx, name, args...)
	out := &cappedBuffer{max: maxEnvBytes}
	c.Stdout = out
	setEnvProcAttr(c)
	c.WaitDelay = time.Second
	err := c.Run()
	if err != nil && innerCtx.Err() != nil {
		err = innerCtx.Err()
	}
	return out.buf.Bytes(), err
}

// LoginEnv 取并缓存登录 shell 的环境。零值可用（Shell 空是 $SHELL，再没有依次回退 zsh / bash / sh）；并发安全。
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
	for _, sh := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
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
		if e.ok {
			cacheTTL := ttl
			if e.err != nil {
				// 失败结果（尤其超时）只做短退避缓存，不负缓存整个 EnvTTL（10 分钟）
				cacheTTL = min(ttl, EnvErrorTTL)
			}
			if now().Sub(e.at) < cacheTTL {
				env, err := e.env, e.err
				e.mu.Unlock()
				return env, err
			}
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

// validEnvKey 检查环境变量名是否合法：非空，且不含空白（含 \t）和控制字符。
func validEnvKey(k []byte) bool {
	if len(k) == 0 {
		return false
	}
	for _, b := range k {
		if b <= 0x20 || b == 0x7f {
			return false
		}
	}
	return true
}

// ParseEnv 解析 envScript 的输出：只看最后一个起始标记到结束标记（若有）之间、用 NUL 分开的 "K=V"，不合格的项跳过。
func ParseEnv(out []byte) ([]string, error) {
	i := bytes.LastIndex(out, []byte(envMarker))
	if i < 0 {
		return nil, ErrNoMarker
	}
	rest := out[i+len(envMarker):]
	if j := bytes.Index(rest, []byte(envEndMarker)); j >= 0 {
		rest = rest[:j]
	}
	var env []string
	for _, kv := range bytes.Split(rest, []byte{0}) {
		k, _, ok := bytes.Cut(kv, []byte("="))
		if !ok || !validEnvKey(k) {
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
