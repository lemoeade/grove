package app

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
)

// TerminalLink 处理终端里 ⌘点击 的链接（terminal.Options.OpenLink，在主线程上调）：
// 先按本地路径 / file:// 在编辑器或文件树里打开（OpenLink）；再放行安全的 http / https / mailto 交给系统打开；
// 其它协议（如 file:、shortcuts: 等）或含危险字符的链接拦下并提示，始终返回 true，绝不落回终端默认未过滤的 OpenURL。
func (md MDMod) TerminalLink(dir, link string) bool {
	if md.OpenLink(dir, link) {
		return true
	}
	switch scheme := linkScheme(link); {
	case scheme == "http" || scheme == "https" || scheme == "mailto":
		if !ui.SafeToOpen(link) {
			md.a.SayNot(i18n.Tf("不打开这个链接：%s", link))
			return true
		}
		if err := md.a.W.Host.OpenURL(link); err != nil {
			md.a.Fail(i18n.T("打开链接失败"), err)
		}
	case scheme != "":
		md.a.SayNot(i18n.Tf("不打开 %s: 链接", scheme))
	}
	return true
}

// OpenLink 按本地路径打开 link（MarkdownLink、TerminalLink 共用，在主线程上调），dir 是相对基准目录：
// 文件路径（绝对、~/、相对 dir；本机 file:// 网址也算）在编辑器里固定打开，带 :行[:列] 就跳到那里，焦点给编辑器；
// 仓库里的目录在文件树里显示。非本机 file://、其它协议网址和找不到的路径返回 false。
func (md MDMod) OpenLink(dir, link string) bool {
	t, ok := md.linkTarget(dir, link)
	if ok {
		md.openTarget(t)
	}
	return ok
}

// linkTarget 是一条本地链接指着的文件或目录：在仓库里的是 repo 和仓库里的路径 rel，path 是磁盘路径；at 是带着 :行[:列]（jump）。
type linkTarget struct {
	repo *Repo
	rel  string
	path string
	dir  bool
	jump docs.Jump
	at   bool
}

// linkTarget 认出 link 指着的文件，要 stat（见 OpenLink）；不是本地路径、找不到、仓库外的目录 ok 为 false。
func (md MDMod) linkTarget(dir, link string) (t linkTarget, ok bool) {
	if strings.HasPrefix(strings.ToLower(link), "file://") {
		u, err := url.Parse(link)
		if err != nil || u.Path == "" || !localFileHost(u.Host) {
			return t, false
		}
		link = u.Path
	} else if linkScheme(link) != "" || strings.Contains(link, "://") {
		return t, false
	}
	p, j, at := splitLine(link)
	if p = untilde(p); p == "~" || strings.HasPrefix(p, "~/") {
		return t, false // 取不到家目录
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	p = filepath.Clean(p)
	fi, err := os.Stat(p)
	if err != nil {
		return t, false
	}
	r, rel := md.linkRepo(p)
	return linkTarget{repo: r, rel: rel, path: p, dir: fi.IsDir(), jump: j, at: at}, r != nil || !fi.IsDir()
}

// fileItem 是 link 指着的文件（linkTarget）在命令面板里的一行；没有这个文件、是目录时 ok 为假。
func (md MDMod) fileItem(dir, link string) (it PaletteItem, ok bool) {
	t, ok := md.linkTarget(dir, link)
	if !ok || t.dir {
		return it, false
	}
	if t.repo != nil {
		it = md.a.Palette().fileRow(t.repo, t.rel)
	} else {
		text := files.Tilde(t.path)
		it = PaletteItem{Kind: ItemFile, Text: text, Name: strings.LastIndexAny(text, "/\\") + 1, outside: t.path}
	}
	it.jump, it.at = t.jump, t.at
	return it, true
}

// openTarget 打开 t：目录在文件树里显示，文件在编辑器里。
func (md MDMod) openTarget(t linkTarget) {
	switch {
	case t.dir:
		md.a.Tree().Reveal(t.repo, t.rel)
		return
	case t.repo != nil && t.at:
		md.a.Ed().OpenAt(t.repo, t.rel, t.jump, true)
	case t.repo != nil:
		md.a.Ed().OpenFile(t.repo, t.rel, true)
	default:
		d := md.a.Ed().OpenPath(t.path)
		if t.at {
			md.a.Ed().jumpIn(d, t.jump, false)
		}
	}
	md.a.Win().RequestFocus(FocusEditor)
}

// is 是 t 就是文件标签 d 的文件（没带 :行）。
func (t linkTarget) is(d *docs.Doc) bool {
	switch {
	case t.dir || t.at || d == nil || !d.IsFile():
		return false
	case t.repo != nil:
		return d.Root == t.repo.Root && d.Rel == t.rel
	}
	return d.Abs == t.path
}

// localFileHost 是 file:// 网址的主机指的是不是本机：空的、localhost，或本机的主机名（rg / ls / eza 的 OSC 8 链接写的
// file://<主机名>/路径；带不带 .local、大小写都算）。别的主机是远程文件，不在本机打开。
func localFileHost(host string) bool {
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		return false
	}
	trim := func(h string) string {
		return strings.TrimSuffix(strings.ToLower(strings.TrimSuffix(h, ".")), ".local")
	}
	return trim(host) == trim(name)
}

// linkRepo 是磁盘路径 p 落在哪个仓库、仓库里的路径（仓库根自己是 ""；照文件树里的写法，见 relOnDisk）；仓库套着仓库时是
// 最里层的（同 repoOfPath：不然同一个文件会开成两个标签）。shell 报的目录可能是解开符号链接的（/var → /private/var），
// 不分大小写的卷上仓库的路径也可能换了大小写写，对不上时两边都换成真正的写法（files.RealPath）再比一次。
func (md MDMod) linkRepo(p string) (*Repo, string) {
	find := func(p string, rootOf func(r *Repo) string) (best *Repo, bestRel string) {
		deepest := -1
		for _, r := range md.a.Ws.Repos {
			root := rootOf(r)
			if rel, err := filepath.Rel(root, p); err == nil && !isUp(rel) && len(root) > deepest {
				best, bestRel, deepest = r, filepath.ToSlash(rel), len(root)
			}
		}
		if best == nil || bestRel == "." {
			return best, ""
		}
		return best, relOnDisk(best, bestRel)
	}
	if r, rel := find(p, func(r *Repo) string { return r.Root }); r != nil {
		return r, rel
	}
	real := files.RealPath(p)
	if real == "" {
		return nil, ""
	}
	return find(real, func(r *Repo) string { return files.RealPath(r.Root) }) // 解不开的是空的：和绝对路径比不出相对路径，跳过
}

// relOnDisk 是 r 里的 rel 在文件树、标签、git 里的写法：大小写照磁盘上的（files.OnDisk）；磁盘上拆开写的 é（e + U+0301）
// git 在 macOS 上报成合起来的（core.precomposeunicode），树里没有拆开的那个就也合起来。
func relOnDisk(r *Repo, rel string) string {
	rel = files.OnDisk(r.Root, rel)
	if r.Plain || FilesOf(r).Has(rel) {
		return rel
	}
	return files.GitName(rel)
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

// CodeLinkVer 是预览 d 认过的行内代码的版本号（gmd.Options.CodeLinkVer）：换了文件、源码变了、后台又看好几条，号就变；
// 没变时视图不把每个行内代码重问一遍。
func (md MDMod) CodeLinkVer(d *docs.Doc) uint64 {
	var checks int
	var changed time.Time
	if st := docs.ExtIf(d, codeLinkExtKey()); st != nil {
		checks, changed = st.checks, st.changed
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%q %q %q %d %d", d.Root, d.Abs, d.Rel, checks, changed.UnixNano())
	return h.Sum64()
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
		now := time.Now()
		if now.UnixNano() <= st.changed.UnixNano() {
			now = time.Unix(0, st.changed.UnixNano()+1)
		}
		st.changed = now
	}
}

// put 记下 code 的结果，新的一代记满一半时换下旧的那代。
func (st *codeLinkState) put(code string, l codeLink) {
	if _, ok := st.cur[code]; !ok && len(st.cur) >= mdCodeLinkMax/2 {
		st.old, st.cur = st.cur, map[string]codeLink{}
	}
	st.cur[strings.Clone(code)] = l // code 是源码的一截：不抄一份，每条都留着一整篇当时的源码
}

// checkCodeLinks 在后台看等着的那一批，回主线程记下（期间又等着的再起一批）。
func (md MDMod) checkCodeLinks(st *codeLinkState) {
	want, dirs, at := st.want, st.dirs, time.Now()
	if at.Before(st.changed) || at.UnixNano() < st.changed.UnixNano() {
		at = st.changed
	}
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
