//go:build !windows

package files

import (
	"bytes"
	"context"
	"os/exec"
	"slices"
	"strings"
)

// MaxEmptySkip 是 FindEmptySkip 最多不进的目录数：每个是 find 的一个 -path，太多了每一项都比一遍反而慢；
// 浅的先算，多出来的照样进去找（调用方本来就再去掉被忽略的）。
const MaxEmptySkip = 500

// findEmpty 跑 find：in（空是整棵）下的空目录，不进 .git 和 skip 里的。
func findEmpty(ctx context.Context, root string, in, skip []string) []string {
	args := []string{"."}
	if len(in) > 0 {
		args = make([]string, len(in))
		for i, d := range in {
			args[i] = "./" + d // 不让 - 开头的名字被当成 find 的选项
		}
	}
	if len(skip) > MaxEmptySkip {
		skip = slices.Clone(skip)
		slices.SortStableFunc(skip, func(a, b string) int {
			return strings.Count(strings.TrimSuffix(a, "/"), "/") - strings.Count(strings.TrimSuffix(b, "/"), "/")
		})
		skip = skip[:MaxEmptySkip]
	}
	args = append(args, "(", "-name", ".git")
	for _, d := range skip {
		if d = strings.TrimSuffix(d, "/"); d != "" {
			args = append(args, "-o", "-path", "./"+globEscape.Replace(d))
		}
	}
	cmd := exec.CommandContext(ctx, "find", append(args, ")", "-prune", "-o", "-type", "d", "-empty", "-print0")...)
	cmd.Dir = root
	out, _ := cmd.Output()
	if ctx.Err() != nil {
		return nil
	}
	var dirs []string
	for _, p := range bytes.Split(out, []byte{0}) {
		if d, ok := strings.CutPrefix(string(p), "./"); ok && d != "" {
			dirs = append(dirs, d)
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// globEscape 让 find -path 按字面比：目录名里的 [ * ? \ 不当通配符（[id] 那样的目录）。
var globEscape = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)
