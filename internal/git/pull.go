package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// AfterFetch 是 git fetch 跑完之后，剩下的那半条 git pull 要跑的命令；over 是它会盖掉的没跟踪的文件（见 AddOverwrites）。
// pull 是整条命令的参数（pull 加上 --ff-only、--no-rebase 或 --rebase --autostash）。分成两半是为了中间能看一眼 over：
// git pull 抓完马上就合，对方新加的文件这里有一份被忽略的（多半是 .env）就不说一声盖掉。
//
// 平常直接合并或变基到上游，不用再连一次远程。git pull 会另外照顾的情况原样交回给它（多抓一次）：还没有提交，上游在远程
// 已经删了（FETCH_HEAD 里没有要合的，直接合并到旧的远程分支会说“已经是最新的”），上游没有对应的远程分支，
// 或者设置了 pull.ff = false、pull.autostash、submodule.recurse。
func AfterFetch(ctx context.Context, root string, pull []string) (args, over []string, err error) {
	out, err := RunCtx(ctx, root, "rev-parse", "--git-path", "FETCH_HEAD", "HEAD", "@{upstream}")
	if ctx.Err() != nil {
		return nil, nil, err
	}
	ls := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil || len(ls) != 3 {
		return pull, nil, nil
	}
	file, head, up := ls[0], ls[1], ls[2]
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	heads := fetchedHeads(file)
	if len(heads) == 0 {
		return pull, nil, nil
	}
	if over, err = AddOverwrites(ctx, root, head+"..."+heads[0]); err != nil || len(over) > 0 {
		return nil, over, err
	}
	switch {
	case !slices.Equal(heads, []string{up}) || pullConfigured(ctx, root):
		return pull, nil, nil
	case slices.Contains(pull, "--rebase"):
		return []string{"rebase", "--autostash"}, nil, nil
	case slices.Contains(pull, "--ff-only"):
		return []string{"merge", "--ff-only", "@{upstream}"}, nil, nil
	}
	return []string{"merge", "@{upstream}"}, nil, nil
}

// fetchedHeads 是 FETCH_HEAD（file）里要合进当前分支的那些提交：一行一个引用，不合的标着 not-for-merge。
func fetchedHeads(file string) (heads []string) {
	b, _ := os.ReadFile(file)
	for line := range strings.Lines(string(b)) {
		if f := strings.SplitN(line, "\t", 3); len(f) == 3 && f[1] == "" {
			heads = append(heads, f[0])
		}
	}
	return heads
}

// pullConfigured 是设置了只有 git pull 认、合并和变基不认的选项。pull.ff = only 和 true 不算：拉取方式在命令行上给了。
func pullConfigured(ctx context.Context, root string) bool {
	out, _ := RunCtx(ctx, root, "config", "-z", "--get-regexp", `^(pull\.(ff|autostash)|submodule\.recurse)$`)
	return slices.ContainsFunc(splitZ(out), func(kv string) bool {
		k, v, _ := strings.Cut(kv, "\n")
		return k != "pull.ff" || v != "only" && v != "true"
	})
}
