package app

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
)

// OpenLink 处理终端里 ⌘点击 的 link（terminal.Options.OpenLink，在主线程上调），dir 是终端现在的目录：
// 文件路径（绝对、~/、相对 dir；file:// 网址也算）在编辑器里固定打开，带 :行[:列] 就跳到那里，焦点给编辑器；
// 仓库里的目录在文件树里显示。返回 false 的交给终端：别的网址用系统浏览器开，找不到的路径什么都不做。
func (md MDMod) OpenLink(dir, link string) bool {
	if strings.HasPrefix(link, "file://") {
		u, err := url.Parse(link)
		if err != nil || u.Path == "" {
			return false
		}
		link = u.Path
	} else if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") {
		return false
	}
	p, j, at := splitLine(link)
	if p = untilde(p); p == "~" || strings.HasPrefix(p, "~/") {
		return false // 取不到家目录
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	p = filepath.Clean(p)
	fi, err := os.Stat(p)
	if err != nil {
		return false
	}
	r, rel := md.linkRepo(p)
	if fi.IsDir() {
		if r == nil {
			return false
		}
		md.tree().Reveal(r, rel)
		return true
	}
	switch {
	case r != nil && at:
		md.ed().OpenAt(r, rel, j, true)
	case r != nil:
		md.ed().OpenFile(r, rel, true)
	default:
		d := md.ed().OpenPath(p)
		if at {
			md.ed().jumpIn(d, j, false)
		}
	}
	md.win().RequestFocus(FocusEditor)
	return true
}

// linkRepo 是磁盘路径 p 落在哪个仓库、仓库里的路径（仓库根自己是 ""）。shell 报的目录可能是解开符号链接的
// （/var → /private/var），对不上时两边都解开再比一次。
func (md MDMod) linkRepo(p string) (*Repo, string) {
	in := func(root, p string) (string, bool) {
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", false
		}
		if rel == "." {
			return "", true
		}
		return filepath.ToSlash(rel), true
	}
	for _, r := range md.a.Ws.Repos {
		if rel, ok := in(r.Root, p); ok {
			return r, rel
		}
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, ""
	}
	for _, r := range md.a.Ws.Repos {
		if root, err := filepath.EvalSymlinks(r.Root); err == nil {
			if rel, ok := in(root, real); ok {
				return r, rel
			}
		}
	}
	return nil, ""
}

// Markdown 预览里行内代码当路径认（`src/app.go`、`docs/guide.md:12`，ui 的 mdEnv.codeLink）：认不认得看文件在不在，
// 要 stat，不在主线程上做——gmd 每帧对画到的每段里的每个都问一遍，慢的卷上一次 stat 就是几毫秒。认过的记在预览的标签上；
// 没认过的这一帧先当不是链接，后台看好了界面重画。源码变了（RecheckCodeLinks）认过的照旧给，再问到时后台再看一遍（新建的文件也认得出）。

// mdCodeLinkMax 是一个预览最多记多少条：分两代，新的一代记满一半换下旧的那代，旧的里问到的挪回新的，画着的总在。
const mdCodeLinkMax = 4096

// codeLinkState 是一个预览认过的行内代码（挂在预览的标签上）。
type codeLinkState struct {
	dirs     [2]string // 相对哪两个目录找（预览的文件所在的目录、仓库根）：换了（并排预览跟到别的文件）从头来
	changed  time.Time // 源码上次变的时候：比这早看的，再问时后台再看
	cur, old map[string]codeLink
	want     map[string]string // 等着后台看的：行内代码 → 它的路径部分
	running  bool              // 后台在看一批
	checks   int               // 后台一共看了几条（测试看画着的认过以后每帧不再看）
}

type codeLink struct {
	dest string    // 认出的文件（绝对路径，带 :行）；不是为 ""
	at   time.Time // 什么时候开始看的（零是还没看过）
	busy bool      // 后台在看
}

func codeLinkExtKey() docs.ExtKey[codeLinkState] {
	return docs.ExtKey[codeLinkState]{Name: "app.codeLinks", Path: true}
}

// CodeLinkChecks 是预览 d 到现在为止在后台看过几条行内代码的路径（只给测试用）。
func (md MDMod) CodeLinkChecks(d *docs.Doc) int {
	if st := docs.ExtIf(d, codeLinkExtKey()); st != nil {
		return st.checks
	}
	return 0
}

// CodeLink 是预览 d 里行内代码 code 认出的文件：p 是它的路径部分（去掉 :行），相对 d 的目录、再相对仓库根找。
// 看过的给看的结果（ok 为真才是链接）；没看过的、源码变了以后还没再看的交给后台，这期间给上次的（没有就当不是链接）。主线程上调。
func (md MDMod) CodeLink(d *docs.Doc, code, p string) (dest string, ok bool) {
	st := docs.Ext(d, codeLinkExtKey())
	if dirs := [2]string{d.Dir(), d.Root}; st.cur == nil || st.dirs != dirs {
		*st = codeLinkState{dirs: dirs, changed: st.changed, checks: st.checks, cur: map[string]codeLink{}, want: map[string]string{}}
	}
	l, seen := st.cur[code]
	if !seen {
		if l, seen = st.old[code]; seen {
			st.put(code, l)
		}
	}
	if !seen || l.at.Before(st.changed) && !l.busy {
		l.busy = true
		st.put(code, l)
		st.want[code] = p
		if !st.running {
			md.checkCodeLinks(st)
		}
	}
	return l.dest, l.dest != ""
}

// RecheckCodeLinks 是预览 d 的源码变了：认过的照旧给，再问到时后台重新看。
func (md MDMod) RecheckCodeLinks(d *docs.Doc) {
	if st := docs.ExtIf(d, codeLinkExtKey()); st != nil {
		st.changed = time.Now()
	}
}

// put 记下 code 的结果，新的一代记满一半时换下旧的那代。
func (st *codeLinkState) put(code string, l codeLink) {
	if _, ok := st.cur[code]; !ok && len(st.cur) >= mdCodeLinkMax/2 {
		st.old, st.cur = st.cur, map[string]codeLink{}
	}
	st.cur[code] = l
}

// checkCodeLinks 在后台看等着的那一批，回主线程记下（期间又等着的再起一批）。
func (md MDMod) checkCodeLinks(st *codeLinkState) {
	want, dirs, at := st.want, st.dirs, time.Now()
	st.want, st.running = map[string]string{}, true
	core.Go(wsScope(md.a), func(context.Context) (map[string]string, error) {
		found := make(map[string]string, len(want))
		for code, p := range want {
			found[code] = findCodeLink(dirs, code, p)
		}
		return found, nil
	}, func(found map[string]string, err error) {
		st.running = false
		if err != nil || st.dirs != dirs {
			return
		}
		st.checks += len(found)
		for code, dest := range found {
			st.put(code, codeLink{dest: dest, at: at})
		}
		if len(st.want) > 0 {
			md.checkCodeLinks(st)
		}
	})
}

// findCodeLink 是 p 相对 dirs 里哪个目录在（先文件所在的目录，再仓库根），在的给 code（带 :行）的绝对路径；都不在为 ""。在后台调。
func findCodeLink(dirs [2]string, code, p string) string {
	for _, dir := range dirs {
		if dir == "" || filepath.IsAbs(p) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			return filepath.Join(dir, filepath.FromSlash(code))
		}
	}
	return ""
}
