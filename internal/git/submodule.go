package git

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是子模块（只读）：.gitmodules 里登记了哪些、父仓库记的是哪次提交、初始化了没有。子模块是另一个仓库，
// 文件树里不展开，要看里面的就把它添加为工作区里的仓库（照"所有仓库同时可见"）。

// MaxSubmodules 是最多列几个子模块。
const MaxSubmodules = 200

// Submodule 是 .gitmodules 里登记的一个子模块。
type Submodule struct {
	Path, Name, URL string
	Head            string // 父仓库索引里记的那次提交
	// State 是 git submodule status 的第一位：' ' 正常、'-' 未初始化、'+' 检出的不是记的那次、'U' 有冲突；'?' 是读不出来。
	State    byte
	Describe string // 记的那次提交的 git describe（括号里那段），可能为空
}

// Inited 是初始化过（检出了）。
func (s Submodule) Inited() bool { return s.State != '-' }

// StateText 是 State 的说法。
func (s Submodule) StateText() string {
	switch s.State {
	case '-':
		return i18n.T("未初始化")
	case '+':
		return i18n.T("检出的不是记录的")
	case 'U':
		return i18n.T("冲突")
	case '?':
		return i18n.T("读不出来")
	}
	return i18n.T("正常")
}

// ReadSubmodules 读仓库的子模块：没有 .gitmodules 时为 nil（不跑命令）。路径和地址来自
// `git config -f .gitmodules`，记的提交和状态来自 `git submodule status --cached`（两条只读命令并发执行）。最多 MaxSubmodules 个。
// 状态读不出来时列表照样返回：git 说到一半的填上，没说到的看目录在不在（初始化过的记成 '?'），错误一起返回。
func ReadSubmodules(ctx context.Context, root string) ([]Submodule, error) {
	if _, err := os.Stat(filepath.Join(root, ".gitmodules")); err != nil {
		return nil, nil
	}
	var status []byte
	var statusErr error
	var wg sync.WaitGroup
	wg.Go(func() { status, statusErr = RunCtx(ctx, root, "submodule", "status", "--cached") })
	conf, err := RunCtx(ctx, root, "config", "-f", ".gitmodules", "-z", "--get-regexp", `^submodule\..*\.(path|url)$`)
	wg.Wait()
	if err != nil {
		if answeredNo(err) { // 一项都没有
			return nil, nil
		}
		return nil, err
	}
	subs := parseGitmodules(conf)
	if len(subs) == 0 {
		return nil, nil
	}
	applySubmoduleStatus(subs, status)
	if statusErr != nil {
		for i, s := range subs {
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(s.Path), ".git")); err == nil && s.Head == "" {
				subs[i].State = '?'
			}
		}
	}
	return subs, statusErr
}

// parseGitmodules 拆 `git config -z --get-regexp` 列的 submodule.<名字>.path / .url（键和值之间是换行）。
// 没写 path 的、path 指到仓库外面或 .git 里的不要。
func parseGitmodules(out []byte) []Submodule {
	var subs []Submodule
	at := map[string]int{} // 名字 → 在 subs 里第几个
	for _, rec := range splitZ(out) {
		key, val, _ := strings.Cut(rec, "\n")
		key = strings.TrimPrefix(key, "submodule.")
		dot := strings.LastIndexByte(key, '.') // 名字里可以有点
		if dot < 0 {
			continue
		}
		name := key[:dot]
		i, ok := at[name]
		if !ok {
			if len(subs) == MaxSubmodules {
				continue
			}
			i = len(subs)
			at[name] = i
			subs = append(subs, Submodule{Name: name, State: '-'})
		}
		if key[dot+1:] == "path" {
			subs[i].Path = strings.TrimRight(val, "/")
		} else {
			subs[i].URL = val
		}
	}
	return slices.DeleteFunc(subs, func(s Submodule) bool { return !validSubmodulePath(s.Path) })
}

// applySubmoduleStatus 把 `git submodule status --cached` 的结果填进 subs。一行是 "<状态><哈希> <路径>[ (<describe>)]"，
// 路径里可以有空格，也可以以括号结尾：先当整段都是路径。
func applySubmoduleStatus(subs []Submodule, out []byte) {
	find := func(path string) int {
		path = strings.TrimRight(path, "/")
		return slices.IndexFunc(subs, func(s Submodule) bool { return s.Path == path })
	}
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		hash, path, ok := strings.Cut(line[1:], " ")
		if !ok {
			continue
		}
		desc := ""
		i := find(path)
		if j := strings.LastIndex(path, " ("); i < 0 && j >= 0 && strings.HasSuffix(path, ")") {
			i, desc = find(path[:j]), path[j+2:len(path)-1]
		}
		if i >= 0 {
			subs[i].State, subs[i].Head, subs[i].Describe = line[0], hash, desc
		}
	}
}

// validSubmodulePath 校验 .gitmodules 里的子模块路径：必须是仓库内的安全相对路径，
// 拒绝空串、"."、绝对路径、".." 穿越、反斜杠、控制/NUL 字符及经过 .git 的段。
func validSubmodulePath(p string) bool {
	if p == "" || p == "." || p[0] == '/' || p[0] == '\\' || filepath.IsAbs(p) {
		return false
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return false
	}
	for i := 0; i < len(p); i++ {
		if c := p[i]; c < 0x20 || c == 0x7f || c == '\\' {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		if strings.EqualFold(seg, ".git") || strings.EqualFold(strings.TrimRight(seg, ". "), ".git") {
			return false
		}
	}
	return true
}

// SubText 是 git status 里子模块那三位（Change.Sub）的说法：提交变了 / 里面有改动 / 有未跟踪的。
func SubText(sub string) string {
	var parts []string
	if strings.Contains(sub, "C") {
		parts = append(parts, i18n.T("检出的提交变了"))
	}
	if strings.Contains(sub, "M") {
		parts = append(parts, i18n.T("里面有没提交的改动"))
	}
	if strings.Contains(sub, "U") {
		parts = append(parts, i18n.T("里面有未跟踪的文件"))
	}
	return i18n.List(parts)
}

// SubWord 是子模块那一项改了什么，一个词（行里的小标签）：换了提交，或者只是里面有改动。加进来的、删掉的看行末的字母，
// 有冲突的有自己的说法，都是空的。
func (c Change) SubWord() string {
	switch {
	case c.Sub == "" || c.Kind == Conflict || c.Code == 'A' || c.Code == 'D':
		return ""
	case c.SubMoved():
		return i18n.T("换了提交")
	}
	return i18n.T("里面有改动")
}

// SubMoved 是子模块换了提交：已暂存的、提交里的只可能是这个；没暂存的看检出的是不是父仓库记的那次。
func (c Change) SubMoved() bool {
	return c.Sub != "" && (c.Kind == Staged || c.Kind == InCommit || strings.Contains(c.Sub, "C"))
}

// subDiffNote 是子模块那一项的 Diff 标签里显示的话：git diff 对子模块只有两个提交（"Subproject commit"），
// 写成"子模块 lib：abc1234 → def5678"，里面有改动的也说一声。ok 为 false 时 ch 不是子模块。
func subDiffNote(ctx context.Context, root string, ch Change) (note string, ok bool) {
	rev := func(spec string) string {
		out, err := RunCtx(ctx, root, "rev-parse", "-q", "--verify", "--end-of-options", spec)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	isLink := func(commit string) bool { // 子模块记的提交不在父仓库里，cat-file 看不了，看树里的模式
		out, err := RunCtx(ctx, root, "ls-tree", "-z", "--end-of-options", commit, "--", ch.Path)
		return err == nil && bytes.HasPrefix(out, []byte(linkMode+" "))
	}
	var from, to string
	old := cmp.Or(ch.Orig, ch.Path) // 改名的（git mv）：旧的一边在原来的路径上
	switch ch.Kind {
	case Staged:
		if ch.Sub == "" {
			return "", false
		}
		from, to = rev("HEAD:"+old), rev(indexSpec(ch.Path))
	case Unstaged:
		if ch.Sub == "" {
			return "", false
		}
		from = rev(indexSpec(ch.Path))
		subDir := filepath.Join(root, filepath.FromSlash(ch.Path))
		// 先确认子模块目录下有 .git（已初始化），避免未初始化的空目录往上读到父仓库的 HEAD
		if _, err := os.Stat(filepath.Join(subDir, ".git")); err == nil {
			if out, err := RunCtx(ctx, subDir, "rev-parse", "-q", "--verify", "HEAD"); err == nil {
				to = strings.TrimSpace(string(out))
			}
		}
	case InCommit:
		in := ch.Commit
		if ch.Code == 'D' {
			in = ch.Parent
		}
		if in == "" || !isLink(in) {
			return "", false
		}
		if ch.Parent != "" && ch.Code != 'A' {
			from = rev(ch.Parent + ":" + old)
		}
		if ch.Code != 'D' {
			to = rev(ch.Commit + ":" + ch.Path)
		}
	default:
		return "", false
	}
	short := func(h string) string {
		if h == "" {
			return i18n.T("（没有）")
		}
		return Short(h)
	}
	note = i18n.Tf("子模块 %s：%s → %s", ch.Path, short(from), short(to))
	if from == to && from != "" {
		note = i18n.Tf("子模块 %s：%s", ch.Path, short(from))
	}
	if s := SubText(strings.ReplaceAll(ch.Sub, "C", "")); s != "" && ch.Kind == Unstaged { // 里面的改动只在工作区那边
		note += i18n.Paren(s)
	}
	return note, true
}
