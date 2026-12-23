package git

import (
	"cmp"
	"context"
	"os"
	"strings"
)

// Author 是在 root 里提交时 git 用的作者（配置里的 author.* 先于 user.*，后写的算；没设的是空的），只读。
// root 为空读全局的配置。
func Author(ctx context.Context, root string) (name, email string) {
	out, err := RunCtx(ctx, cmp.Or(root, os.TempDir()), "config", "-z", "--get-regexp", `^(user|author)\.(name|email)$`)
	if err != nil { // 1 是一项都没有
		return "", ""
	}
	set := map[string]string{}
	for item := range strings.SplitSeq(string(out), "\x00") {
		key, v, _ := strings.Cut(item, "\n")
		set[key] = strings.TrimSpace(v)
	}
	return cmp.Or(set["author.name"], set["user.name"]), cmp.Or(set["author.email"], set["user.email"])
}
