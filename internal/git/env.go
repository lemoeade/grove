package git

import (
	"os"
	"slices"
	"strings"
	"sync"
)

// localEnv 是 git rev-parse --local-env-vars 列的环境变量：它们指定 git 操作哪个仓库（GIT_DIR、GIT_WORK_TREE、
// GIT_INDEX_FILE…），cmd.Dir 管不住。Grove 从 git hook 里、或从设了它们的终端里起来（测试也是）时照样继承，
// 每个仓库的命令就都落到了同一个仓库上；起 git 时都去掉。
var localEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_OBJECT_DIRECTORY", "GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_GRAFT_FILE",
	"GIT_INDEX_FILE", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE", "GIT_PREFIX", "GIT_SHALLOW_FILE",
	"GIT_COMMON_DIR",
}

// localEnvSet 是 localEnv 的集合，查一个键是 O(1)。
var localEnvSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(localEnv))
	for _, k := range localEnv {
		m[k] = struct{}{}
	}
	return m
}()

var (
	envMu     sync.Mutex
	envRaw    []string
	envCached []string
)

// environ 是起 git 用的基础环境：os.Environ() 去掉 localEnv（GIT_CONFIG_COUNT 带的 GIT_CONFIG_KEY_n / VALUE_n 一起去掉）。
// 按原始 os.Environ() 缓存过滤结果（环境未变时复用，测试里 t.Setenv 改动后会立即失效），返回切片已 Clip，append 不会写脏缓存。
func environ() []string {
	raw := os.Environ()
	envMu.Lock()
	defer envMu.Unlock()
	if envCached != nil && slices.Equal(raw, envRaw) {
		return envCached
	}
	envRaw = raw
	envCached = slices.Clip(dropLocal(raw))
	return envCached
}

func dropLocal(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_") {
			k, _, _ := strings.Cut(kv, "=")
			if local(k) {
				continue
			}
		}
		out = append(out, kv)
	}
	return out
}

func local(k string) bool {
	if !strings.HasPrefix(k, "GIT_") {
		return false
	}
	if strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
		return true
	}
	_, ok := localEnvSet[k]
	return ok
}

// HasDashPrefix 是参数以 '-' 开头（传给 git 位置参数时可能被当成选项）。
func HasDashPrefix(s string) bool { return strings.HasPrefix(s, "-") }

// SafeArg 是非空、不以 '-' 开头、不含 NUL 字节的 git 参数。
func SafeArg(s string) bool { return s != "" && !HasDashPrefix(s) && strings.IndexByte(s, 0) < 0 }
