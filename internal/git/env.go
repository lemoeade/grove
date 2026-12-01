package git

import (
	"os"
	"strings"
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

// environ 是起 git 用的环境：os.Environ() 去掉 localEnv（GIT_CONFIG_COUNT 带的 GIT_CONFIG_KEY_n / VALUE_n 一起去掉）。
func environ() []string { return dropLocal(os.Environ()) }

func dropLocal(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if local(k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func local(k string) bool {
	if strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
		return true
	}
	for _, l := range localEnv {
		if k == l {
			return true
		}
	}
	return false
}
