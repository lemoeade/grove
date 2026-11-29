package app

import (
	"cmp"
	"context"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/text"
)

// 检查：保存时（设置“格式化”页的“保存时检查”，默认关）或手动（“检查当前文件”、编辑器右键）跑一条外部命令
// （go vet、tsc、eslint 那些），把输出里的 路径:行:列: 信息 认出来，标进编辑器（mygo 编辑器自带的诊断：波浪线、悬停、
// 滚动条上的标记）、列进底栏的“问题”页（所有仓库一起）。不是 LSP：只在保存和手动检查时跑一次，没有补全、跳转。
// 命令和格式化一样在 login shell、仓库根（仓库外的文件：文件所在的目录）跑，读磁盘上的文件（不走 stdin），LintTimeout 超时。

// DefaultLinters 是有内置默认检查命令的语言，key 是 text.Language.Name。{file} 换成文件的绝对路径、{dir} 换成文件所在的
// 目录（仓库内路径，根是 .），都 ShellQuote 过。
var DefaultLinters = map[string]string{
	"Go":         "go vet ./{dir}",
	"TypeScript": "tsc --noEmit --pretty false",
	"JavaScript": "eslint {file}",
	"Python":     "ruff check --output-format concise {file}",
	"Rust":       "cargo check --message-format short",
	"Shell":      "shellcheck -f gcc {file}",
}

// LinterLangs 是设置里检查表先列出来的语言（都有内置默认），按这个顺序；设置里加过的别的语言排在后面。
var LinterLangs = []string{"Go", "TypeScript", "JavaScript", "Python", "Rust", "Shell"}

// LinterOf 是语言 lang 现在的检查命令（设置里改过的，没改是内置默认；占位符还没换）；"" 为没有或关掉了。
func (pm ProbMod) LinterOf(lang string) string {
	cmd := strings.TrimSpace(pm.a.W.Shared.Settings.Linters[lang])
	if cmd == "" {
		cmd = DefaultLinters[lang]
	}
	if cmd == FormatOff {
		return ""
	}
	return cmd
}

// ExtraLinterLangs 是设置里另加了一行的语言（不在 LinterLangs 里），按名字排。
func (pm ProbMod) ExtraLinterLangs() []string {
	var out []string
	for l := range pm.a.W.Shared.Settings.Linters {
		if !slices.Contains(LinterLangs, l) {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// CanLint 是 d 能不能检查：读完了的磁盘文件（检查读的是磁盘上的，改了没存的也能查，查的是存过的那份）。
func CanLint(d *docs.Doc) bool {
	return d != nil && d.IsFile() && d.Buf != nil && !d.Loading && d.Abs != ""
}

// Problem 是检查命令报的一条问题。
type Problem struct {
	Root, Rel string // 仓库根和仓库内路径（/ 分隔）；仓库外的文件 Root 为空、Rel 是绝对路径
	Line, Col int    // 从 1 起；Col 为 0 是命令没给列
	// EndLine、EndCol 是范围的尾（从 1 起，列按字节，不含）：语言服务器给的；0 是没有范围（按 Col 处的标识符尾算）
	EndLine, EndCol int
	Sev             text.Severity
	Msg             string
	Source          string // 命令的第一个词（去掉目录）：go、tsc、eslint……
}

// Abs 是问题所在文件的绝对路径。
func (p Problem) Abs() string { return filepath.Join(p.Root, filepath.FromSlash(p.Rel)) }

// lintScope 是一次检查管哪些问题：跑完换掉的就是这一片里上次的。
type lintScope int

const (
	scopeRepo lintScope = iota // 命令不带 {file}、{dir}（tsc、cargo）：这个仓库这种语言的全部
	scopeDir                   // 带 {dir}（go vet）：这个目录里的（不含子目录）
	scopeFile                  // 带 {file}：这个文件的
)

// lintKey 是一次检查是谁：同一个 key 跑着时又要跑，记下来跑完再跑一次，不并发。
type lintKey struct {
	root, lang string // 仓库根（仓库外的文件为空）、语言
	scope      lintScope
	path       string // scopeFile：Rel；scopeDir：目录（仓库内路径，根是 .；仓库外的是绝对路径）
}

// lintSet 是问题按 仓库 + 语言 分的一份。
type lintSet struct{ root, lang string }

// lintJob 是一个在跑的检查。
type lintJob struct {
	src   string    // 命令的第一个词（“正在检查 go…”）
	again *lintSnap // 跑着时又存了一次：跑完照它再跑一次
}

// lintSnap 是要检查那一刻的标签：存过的文字（磁盘上的就是它），回来时按它算位置，之后的编辑由编辑模型挪。
type lintSnap struct {
	d    *docs.Doc
	buf  *text.Buffer
	text string // 改了没存时为空：磁盘上的不是这份，回来时按那时的文字算
}

func snapOf(d *docs.Doc) lintSnap {
	s := lintSnap{d: d, buf: d.Buf}
	if !d.Modified() {
		s.text = d.Buf.String()
	}
	return s
}

// lintAnchor 是交给编辑器的诊断按哪一版文字算的：编辑模型沿着之后的编辑自己挪。
type lintAnchor struct {
	rev docs.Revision
	ds  []text.Diagnostic
}

// Problems 是问题面板的全部（App.Probs）：按 仓库 + 语言 存，Ver 每变一次加一。
type Problems struct {
	Ver     int
	Sel     int // 问题列表里选中的行，-1 为无
	sets    map[lintSet][]Problem
	jobs    map[lintKey]*lintJob
	warned  map[string]bool             // 保存时检查失败提示过的语言：成功之前不再提示
	absVer  map[string]int              // 每个文件的问题最后一次变时的 Ver：编辑器只在自己那份变了时重设
	anchors map[*text.Buffer]lintAnchor // 每个开着的缓冲区交给编辑器的那份
	list    []Problem                   // 排好的（面板），listVer、listOrd 是排的时候的 Ver 和仓库顺序
	listVer int
	listOrd []string // 侧栏拖动仓库以后面板马上按新顺序排
	errs    int      // list 里的错误、警告数
	warns   int
}

func (p *Problems) init() { p.Sel = -1 }

// selRef 是问题列表选中行的绑定（ListSel）。
func (p *Problems) selRef() *int { return &p.Sel }

// anchor 记下交给编辑器的缓冲区 b 的诊断按哪一版文字算（编辑模型沿之后的编辑自己挪）。
func (p *Problems) anchor(b *text.Buffer, rev docs.Revision, ds []text.Diagnostic) {
	p.anchors[b] = lintAnchor{rev, ds}
}

// drop 拿掉来源 lang 报的问题；root 不为空时只拿这个仓库的，all 为 true 时不管 root。返回涉及的文件（绝对路径）。
func (p *Problems) drop(lang, root string, all bool) map[string]bool {
	abs := map[string]bool{}
	for s, ps := range p.sets {
		if s.lang != lang || !all && root != "" && s.root != root {
			continue
		}
		for _, q := range ps {
			abs[q.Abs()] = true
		}
		delete(p.sets, s)
	}
	return abs
}

// replaceFile 换掉 set 里文件 rel 的问题（Root、Rel 由这里填）：同一个来源（lang）所有仓库加起来最多 limit 条，
// 多的不要。返回 false 是本来就没有、也没有新的（什么都没变）。
func (p *Problems) replaceFile(set lintSet, rel string, ps []Problem, limit int) bool {
	keep := slices.DeleteFunc(slices.Clone(p.sets[set]), func(q Problem) bool { return q.Rel == rel })
	if len(keep) == len(p.sets[set]) && len(ps) == 0 {
		return false
	}
	n := 0
	for s, qs := range p.sets {
		if s.lang == set.lang && s != set {
			n += len(qs)
		}
	}
	room := max(limit-n-len(keep), 0)
	if len(ps) > room {
		ps = ps[:room]
	}
	for i := range ps {
		ps[i].Root, ps[i].Rel = set.root, rel
	}
	if p.sets == nil {
		p.sets = map[lintSet][]Problem{}
	}
	if all := append(keep, ps...); len(all) > 0 {
		p.sets[set] = all
	} else {
		delete(p.sets, set)
	}
	return true
}

// ProblemList 是所有问题，按 仓库（列表里的顺序，仓库外的最后）→ 文件 → 行 → 列 排；errs、warns 是错误、警告数。
func (pm ProbMod) ProblemList() (list []Problem, errs, warns int) {
	p := &pm.a.Ws.Probs
	same := slices.EqualFunc(p.listOrd, pm.a.Ws.Repos, func(root string, r *Repo) bool { return root == r.Root })
	if p.listVer == p.Ver && same && (p.list != nil || p.Ver == 0) {
		return p.list, p.errs, p.warns
	}
	order := map[string]int{}
	for i, r := range pm.a.Ws.Repos {
		order[r.Root] = i
	}
	rank := func(root string) int {
		if i, ok := order[root]; ok {
			return i
		}
		return len(pm.a.Ws.Repos)
	}
	list = []Problem{}
	errs, warns = 0, 0
	for _, ps := range dedupeLSP(p.sets) {
		list = append(list, ps...)
		for _, q := range ps {
			switch q.Sev {
			case text.SeverityError:
				errs++
			case text.SeverityWarning:
				warns++
			}
		}
	}
	slices.SortStableFunc(list, func(x, y Problem) int {
		return cmp.Or(cmp.Compare(rank(x.Root), rank(y.Root)), cmp.Compare(x.Root, y.Root), cmp.Compare(x.Rel, y.Rel),
			cmp.Compare(x.Line, y.Line), cmp.Compare(x.Col, y.Col), cmp.Compare(x.Msg, y.Msg),
			// 同一处两个语言服务器（ty、ruff）报了一样的：按来源排，不随 map 的遍历顺序跳
			cmp.Compare(x.Source, y.Source))
	})
	p.list, p.listVer, p.errs, p.warns = list, p.Ver, errs, warns
	p.listOrd = p.listOrd[:0]
	for _, r := range pm.a.Ws.Repos {
		p.listOrd = append(p.listOrd, r.Root)
	}
	return list, errs, warns
}

// LintRunning 是在跑的检查的命令名（去重，按名字排）：问题面板头上“正在检查 go…”。
func (pm ProbMod) LintRunning() []string {
	var out []string
	for _, j := range pm.a.Ws.Probs.jobs {
		if !slices.Contains(out, j.src) {
			out = append(out, j.src)
		}
	}
	slices.Sort(out)
	return out
}

// Linting 是 d 那个 key 的检查在跑（编辑器右键的“检查”灰着）。
func (pm ProbMod) Linting(d *docs.Doc) bool {
	if !CanLint(d) {
		return false
	}
	lang := langName(d)
	cmd := pm.LinterOf(lang)
	return cmd != "" && pm.a.Ws.Probs.jobs[lintKeyOf(d, lang, cmd)] != nil
}

// langName 是 d 的语言名（设置里的 key）；没有语言是“纯文本”。
func langName(d *docs.Doc) string {
	if n := d.Buf.LanguageName(); n != "" {
		return n
	}
	return i18n.T("纯文本")
}

// lintKeyOf 是给 d 跑 cmd（占位符还没换）的 key。
func lintKeyOf(d *docs.Doc, lang, cmd string) lintKey {
	k := lintKey{root: d.Root, lang: lang}
	switch {
	case strings.Contains(cmd, "{file}"):
		k.scope, k.path = scopeFile, d.Rel
		if d.Root == "" {
			k.path = filepath.ToSlash(d.Abs)
		}
	case strings.Contains(cmd, "{dir}") || d.Root == "": // 仓库外的文件没有“整个仓库”：按它所在的目录
		k.scope, k.path = scopeDir, path.Dir(d.Rel)
		if d.Root == "" {
			k.path = filepath.ToSlash(filepath.Dir(d.Abs))
		}
	}
	return k
}

// Lint 是“检查当前文件”（命令面板、编辑器右键、问题面板头上）：不看“保存时检查”开没开，没有命令时提示里说。
func (pm ProbMod) Lint(d *docs.Doc) { pm.lint(d, true) }

// lintSaved 是存好了 d（refreshSaved）：开着“保存时检查”、这种语言有命令就检查。
func (pm ProbMod) lintSaved(d *docs.Doc) {
	if pm.a.W.Shared.Settings.LintOnSave {
		pm.lint(d, false)
	}
}

// lint 在后台给 d 跑这种语言的检查命令；manual 是手动的（没有命令、失败都提示）。同一个 key 在跑时只记下“跑完再跑一次”。
func (pm ProbMod) lint(d *docs.Doc, manual bool) {
	if CanLint(d) {
		pm.lintFrom(snapOf(d), manual)
	}
}

// lspLints 是哪个附加的语言服务器和哪种语言的内置默认检查命令管同一件事（ruff server 和 ruff check 报的是同一批）：
// 它接上了一个文件，这个文件就不再跑那条默认命令，免得一个问题报两遍。设置里另填了检查命令的照跑。
var lspLints = map[string]string{langserver.Ruff: "Python"}

// lintByLSP 是 d 的内置默认检查交给了哪个接上的语言服务器（"" = 没有交出去，照常跑命令）：设置里填了命令的（包括关掉）、
// 服务器失败了的不算。
func (pm ProbMod) lintByLSP(d *docs.Doc, lang string) string {
	if d == nil || strings.TrimSpace(pm.a.W.Shared.Settings.Linters[lang]) != "" {
		return ""
	}
	reg := pm.a.Ws.lsps.regOf(d.Buf)
	if reg == nil || reg.path != d.Abs {
		return ""
	}
	for _, e := range reg.extras {
		if lspLints[e.spec.Name] == lang {
			if st := e.srv.State(); st != lsp.Failed && st != lsp.Missing {
				return e.spec.Name
			}
		}
	}
	return ""
}

// lspDropCoveredLint 是 d 接上了管它默认检查的服务器（lintByLSP）：丢掉这个文件之前那条默认命令报的问题（不然
// 服务器的和旧的命令行的叠在一起，而且命令不再跑，旧的永远不会更新）。
func (pm ProbMod) lspDropCoveredLint(d *docs.Doc) {
	lang := langName(d)
	if pm.lintByLSP(d, lang) == "" {
		return
	}
	src, _, _ := strings.Cut(strings.TrimSpace(DefaultLinters[lang]), " ")
	p := &pm.a.Ws.Probs
	set := lintSet{d.Root, lang}
	qs := p.sets[set]
	keep := slices.DeleteFunc(slices.Clone(qs), func(q Problem) bool { return q.Source == src && q.Abs() == d.Abs })
	if len(keep) == len(qs) {
		return
	}
	if len(keep) > 0 {
		p.sets[set] = keep
	} else {
		delete(p.sets, set)
	}
	pm.touchProblems(map[string]bool{d.Abs: true})
}

func (pm ProbMod) lintFrom(sn lintSnap, manual bool) {
	d := sn.d
	lang := langName(d)
	if name := pm.lintByLSP(d, lang); name != "" {
		if manual {
			pm.a.Ws.Toast = i18n.Tf("%s 语言服务器已经在检查这个文件（设置里另填检查命令才会再跑命令行的）", name)
		}
		return
	}
	cmd := pm.LinterOf(lang)
	if cmd == "" {
		if manual {
			if strings.TrimSpace(pm.a.W.Shared.Settings.Linters[lang]) == FormatOff {
				pm.a.Ws.Toast = i18n.Tf("%s 的检查在设置里关掉了", lang)
			} else {
				pm.a.Ws.Toast = i18n.Tf("没有 %s 的检查命令（设置里加）", lang)
			}
		}
		return
	}
	k := lintKeyOf(d, lang, cmd)
	p := &pm.a.Ws.Probs
	if j := p.jobs[k]; j != nil {
		j.again = &sn
		return
	}
	if p.jobs == nil {
		p.jobs = map[lintKey]*lintJob{}
	}
	src, _, _ := strings.Cut(strings.TrimSpace(cmd), " ")
	src = filepath.Base(src) // /usr/local/bin/eslint → eslint
	job := &lintJob{src: src}
	p.jobs[k] = job

	base, dir := d.Root, path.Dir(d.Rel)
	if base == "" {
		base, dir = filepath.Dir(d.Abs), "."
	}
	run := strings.ReplaceAll(cmd, "{file}", ShellQuote(d.Abs))
	run = strings.ReplaceAll(run, "{dir}", ShellQuote(dir))
	r := pm.a.RepoFor(d.Root)
	s := keepScope(pm.a) // 仓库外的文件：没有会取消的 ctx
	if r != nil {
		s = repoScope(pm.a, r)
	}
	shell, title, root := pm.lsp().shell(), i18n.Tf("检查 %s", d.Title)+" · $ "+run, d.Root
	timeout := pm.a.W.Proc.LintTimeout // 包级开关在主线程上读好（测试会改它，后台 goroutine 不碰）
	type lintRun struct {
		res toolRun
		ps  []Problem
	}
	core.Go(s, func(ctx context.Context) (lintRun, error) {
		res := runTool(ctx, shell, base, run, "", timeout)
		ps := ParseProblems(res.stdout+"\n"+res.stderr, base)
		ps = slices.DeleteFunc(ps, func(q Problem) bool { // 认错了的行（“zsh:1: …”这种）：文件不在就不算
			fi, err := os.Stat(q.Abs())
			return err != nil || fi.IsDir()
		})
		for i := range ps {
			ps[i].Source = src
			if root == "" { // 仓库外的：Rel 换成绝对路径
				ps[i].Root, ps[i].Rel = "", filepath.ToSlash(ps[i].Abs())
			}
		}
		return lintRun{res, ps}, nil
	}, func(lr lintRun, err error) {
		res, ps := lr.res, lr.ps
		delete(p.jobs, k)
		// err 是跑的时候仓库移除了（scope 取消）
		if err != nil || res.canceled || k.root != "" && pm.a.RepoFor(k.root) == nil { // 跑的时候仓库移出了列表、换了工作区
			return
		}
		if msg := lintFailure(res, ps, timeout); msg != "" {
			if manual || !p.warned[lang] {
				if p.warned == nil {
					p.warned = map[string]bool{}
				}
				p.warned[lang] = true
				detail := res.stderr
				if detail == "" {
					detail = strings.TrimSpace(res.stdout)
				}
				pm.a.Log(r, title, detail, true)
				pm.a.Ws.Toast = msg
			}
		} else {
			delete(p.warned, lang)
			pm.setProblems(k, ps, sn)
		}
		if j := job.again; j != nil && CanLint(j.d) {
			pm.lintFrom(*j, false)
		}
	})
}

// lintFailure 是一次检查算不算没跑成：给人看的一句；跑成了（有问题行，或退出 0）为空。退出码不是 0 但认出了问题行算跑成了。
func lintFailure(res toolRun, ps []Problem, timeout time.Duration) string {
	first := func() string {
		s := res.stderr
		if s == "" {
			s = strings.TrimSpace(res.stdout)
		}
		f, _, _ := strings.Cut(s, "\n")
		return f
	}
	switch {
	case res.canceled:
		return ""
	case res.timeout:
		return i18n.Tf("检查失败：%d 秒还没跑完", int(math.Ceil(timeout.Seconds())))
	case len(ps) > 0:
		return ""
	case res.missing != "":
		return i18n.Tf("没找到 %s：装上，或在设置里改命令", res.missing)
	case res.err != nil:
		return i18n.Tf("检查失败：%s", res.err.Error())
	case res.exit != 0:
		if f := first(); f != "" {
			return i18n.Tf("检查失败：%s", f)
		}
		return i18n.Tf("检查失败：退出码 %d", res.exit)
	}
	return ""
}

// inScope 是问题 q 在 k 管的那一片里（跑完要换掉的）。
func (k lintKey) inScope(q Problem) bool {
	switch k.scope {
	case scopeFile:
		return q.Rel == k.path
	case scopeDir:
		return path.Dir(q.Rel) == k.path
	}
	return true
}

// setProblems 用 k 这次跑出来的 ps 换掉它那一片上次的；开着的标签里的诊断回头在 SyncProblems 里重设。
// sn 是照着跑的标签那一刻的样子。
func (pm ProbMod) setProblems(k lintKey, ps []Problem, sn lintSnap) {
	p := &pm.a.Ws.Probs
	set := lintSet{k.root, k.lang}
	touched := map[string]bool{}
	var keep []Problem
	for _, q := range p.sets[set] {
		if k.inScope(q) {
			touched[q.Abs()] = true
		} else {
			keep = append(keep, q)
		}
	}
	for _, q := range ps {
		touched[q.Abs()] = true
	}
	if p.sets == nil {
		p.sets = map[lintSet][]Problem{}
	}
	if all := append(keep, ps...); len(all) > 0 {
		p.sets[set] = all
	} else {
		delete(p.sets, set)
	}
	pm.touchProblems(touched)
	// 照着跑的那个标签：按跑那一刻的文字算位置，交给编辑器从那一版挪过来（跑的时候又打了字也对得上）
	if d := sn.d; sn.text != "" && d.Buf == sn.buf && touched[d.Abs] {
		p.anchors[sn.buf] = lintAnchor{docs.StringRev(sn.text), diagnosticsIn(sn.text, pm.problemsOf(d.Abs))}
	}
}

// touchProblems 是这几个文件的问题变了：Ver 加一，它们的标签重设诊断；顺手丢掉已经没有标签的缓冲区记的那份。
func (pm ProbMod) touchProblems(abs map[string]bool) {
	p := &pm.a.Ws.Probs
	p.Ver++
	if p.absVer == nil {
		p.absVer = map[string]int{}
	}
	for f := range abs {
		p.absVer[f] = p.Ver
	}
	live := map[*text.Buffer]bool{}
	for _, d := range pm.ed().AllDocs() {
		if d.Buf != nil {
			live[d.Buf] = true
		}
	}
	for b := range p.anchors {
		if !live[b] || abs[pm.bufAbs(b)] {
			delete(p.anchors, b)
		}
	}
	if p.anchors == nil {
		p.anchors = map[*text.Buffer]lintAnchor{}
	}
}

// bufAbs 是开着缓冲区 b 的那个文件标签的路径；没有为空。
func (pm ProbMod) bufAbs(b *text.Buffer) string {
	for _, d := range pm.ed().AllDocs() {
		if d.Buf == b && d.IsFile() {
			return d.Abs
		}
	}
	return ""
}

// problemsOf 是文件 abs 的问题，按行列排。
func (pm ProbMod) problemsOf(abs string) []Problem {
	list, _, _ := pm.ProblemList()
	var out []Problem
	for _, q := range list {
		if q.Abs() == abs {
			out = append(out, q)
		}
	}
	return out
}

// ClearProblems 是问题面板头上的“清空”：所有仓库的问题都拿掉（在跑的照样跑完，回来照常列）。
func (pm ProbMod) ClearProblems() {
	p := &pm.a.Ws.Probs
	abs := map[string]bool{}
	for _, ps := range p.sets {
		for _, q := range ps {
			abs[q.Abs()] = true
		}
	}
	p.sets = nil
	pm.touchProblems(abs)
}

// OpenProblem 开到问题 q 那一行（问题面板单击：预览标签；双击、回车 pin 固定）。
func (pm ProbMod) OpenProblem(q Problem, pin bool) {
	j := docs.Jump{Line: q.Line - 1, Col: max(q.Col-1, 0)}
	if r := pm.a.RepoFor(q.Root); r != nil && q.Root != "" {
		pm.ed().OpenAt(r, q.Rel, j, pin)
		return
	}
	if d := pm.ed().OpenPath(q.Abs()); d != nil {
		pm.ed().jumpIn(d, j, false)
	}
}

// ProblemPlace 是问题在哪：“仓库 · 路径:行:列”（仓库外的是 ~/… 路径:行:列）。
func (pm ProbMod) ProblemPlace(q Problem) string {
	at := strconv.Itoa(q.Line)
	if q.Col > 0 {
		at += ":" + strconv.Itoa(q.Col)
	}
	if r := pm.a.RepoFor(q.Root); r != nil && q.Root != "" {
		return r.Name + " · " + q.Rel + ":" + at
	}
	return tildePath(q.Abs()) + ":" + at
}

// HasProblems 是有问题（“清空问题”亮着）。
func (pm ProbMod) HasProblems() bool { return len(pm.a.Ws.Probs.sets) > 0 }

// ProblemsShown 是底栏开着、在问题页（视图菜单“问题面板”的勾）。
func (pm ProbMod) ProblemsShown() bool {
	return pm.a.W.Lay.BottomBar && pm.a.W.BottomTab == BottomProblems
}

// ToggleProblems 是“问题面板”（⇧⌘M）：开在问题页就关掉底栏，不然开底栏、换到问题页。
func (pm ProbMod) ToggleProblems() {
	if pm.ProblemsShown() {
		pm.a.W.Lay.BottomBar, pm.a.Ws.BottomMax = false, false
	} else {
		pm.a.W.Lay.BottomBar, pm.a.W.BottomTab = true, BottomProblems
	}
	pm.a.MarkDirty()
}

// dropProblems 是仓库移出了列表：它的问题拿掉。
func (pm ProbMod) dropProblems(root string) {
	p := &pm.a.Ws.Probs
	abs := map[string]bool{}
	for s, ps := range p.sets {
		if s.root == root {
			for _, q := range ps {
				abs[q.Abs()] = true
			}
			delete(p.sets, s)
		}
	}
	if len(abs) > 0 {
		pm.touchProblems(abs)
	}
}

// SyncProblems 把 d 的问题交给编辑器（每帧，在编辑器画之前）：这个文件的问题变了、或换了缓冲区（开晚了、重读了）才重设。
// 有记下的那份（跑那一刻的文字、版本）就照它让编辑器沿编辑挪；缓冲区没留那段历史、或没记的，按现在的文字算。
func (pm ProbMod) SyncProblems(d *docs.Doc) {
	if !d.IsFile() || d.Buf == nil || d.Loading {
		return
	}
	p := &pm.a.Ws.Probs
	gen := p.absVer[d.Abs]
	if lintOf(d).Buf == d.Buf && lintOf(d).Ver == gen {
		return
	}
	first := lintOf(d).Buf == nil
	lintOf(d).Buf, lintOf(d).Ver = d.Buf, gen
	ps := pm.problemsOf(d.Abs)
	if first && len(ps) == 0 {
		return
	}
	cur := d.Buf.Snapshot()
	d.SetDiagnostics(cur, nil)
	if len(ps) == 0 {
		return
	}
	if an, ok := p.anchors[d.Buf]; ok {
		d.SetDiagnostics(an.rev, an.ds)
		if len(d.Diagnostics()) > 0 || len(an.ds) == 0 {
			return
		}
	}
	ds := diagnosticsIn(cur.String(), ps)
	if p.anchors == nil {
		p.anchors = map[*text.Buffer]lintAnchor{}
	}
	p.anchors[d.Buf] = lintAnchor{cur, ds}
	d.SetDiagnostics(cur, ds)
}

// diagnosticsIn 把 ps 换成文字 text 里的诊断：行列（从 1 起，列按字节）换成偏移，超出的夹到行尾；End 是从 Start 起的
// 标识符尾（字母数字下划线），至少一个字；问题带了范围（EndLine，语言服务器的）时按范围。
func diagnosticsIn(txt string, ps []Problem) []text.Diagnostic {
	starts := []int{0}
	for i := 0; i < len(txt); i++ {
		if txt[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	out := make([]text.Diagnostic, 0, len(ps))
	for _, q := range ps {
		line := min(max(q.Line, 1), len(starts)) - 1
		ls, le := starts[line], len(txt)
		if line+1 < len(starts) {
			le = starts[line+1] - 1
		}
		s := min(ls+max(q.Col-1, 0), le)
		e := s
		if q.EndLine >= q.Line && q.EndLine > 0 {
			el := min(q.EndLine, len(starts)) - 1
			ee := len(txt)
			if el+1 < len(starts) {
				ee = starts[el+1] - 1
			}
			e = min(starts[el]+max(q.EndCol-1, 0), ee)
		}
		if e <= s {
			for e < le && (txt[e] == '_' || txt[e] >= '0' && txt[e] <= '9' || txt[e]|0x20 >= 'a' && txt[e]|0x20 <= 'z' || txt[e] >= 0x80) {
				e++
			}
		}
		e = min(max(e, s+1), len(txt))
		out = append(out, text.Diagnostic{Start: s, End: e, Severity: q.Sev, Message: q.Msg, Source: q.Source})
	}
	return out
}

// 认的几种输出行（ParseProblems）。
var (
	// tsc：路径(行,列): error TS1234: 信息
	tscLine = regexp.MustCompile(`^(.+?)\((\d+),(\d+)\): *(error|warning|info|message|suggestion) +(TS\d+): *(.*)$`)
	// go vet、eslint -f unix、ruff concise、shellcheck -f gcc、cargo short、zig、luacheck：路径:行[:列]: 信息
	gccLine = regexp.MustCompile(`^([^\s(][^(]*?):(\d+)(?::(\d+))?: *(.*)$`)
	// 信息开头的级别（error[E0425]:、warning:、error TS1234: ……）
	levelWord = regexp.MustCompile(`(?i)^(error|warning|warn|note|info|hint)(?:\[([^\]]*)\]| +([A-Za-z]*\d+))?: *`)
	// eslint -f unix 行尾的 [Error/规则]
	eslintTag = regexp.MustCompile(`\s*\[(Error|Warning|Info)/([^\]]*)\]$`)
	// eslint 默认的 stylish：一行绝对路径，下面缩进的“  行:列  error  信息  规则”
	stylishLine = regexp.MustCompile(`^\s+(\d+):(\d+)\s+(error|warning)\s+(.*?)(?:\s{2,}(\S+))?$`)
)

// sevOf 是级别词对应的严重程度；没写级别算错误。
func sevOf(w string) text.Severity {
	switch strings.ToLower(w) {
	case "warning", "warn":
		return text.SeverityWarning
	case "note", "info", "message", "suggestion":
		return text.SeverityInfo
	case "hint":
		return text.SeverityHint
	}
	return text.SeverityError
}

// ParseProblems 从检查命令的输出（stdout、stderr 一起）里认出问题行：路径相对 root 或绝对，统一成 root 下的路径（/ 分隔），
// root 外的丢掉；go 的“# 包名”行跳过、行首的“vet: ”去掉。Root 填 root，Source 留给调用的填。
func ParseProblems(out, root string) []Problem {
	real, _ := filepath.EvalSymlinks(root) // 临时目录 /var → /private/var：工具报的绝对路径可能是解开的
	rel := func(p string) (string, bool) {
		if filepath.IsAbs(p) {
			for _, r := range []string{root, real} {
				if r == "" {
					continue
				}
				if q, err := filepath.Rel(r, p); err == nil && q != "." && q != ".." && !strings.HasPrefix(q, "../") {
					return filepath.ToSlash(q), true
				}
			}
			return "", false
		}
		p = filepath.Clean(p)
		if p == "." || p == ".." || strings.HasPrefix(p, "../") {
			return "", false
		}
		return filepath.ToSlash(p), true
	}
	var ps []Problem
	stylish := "" // stylish 格式里当前的文件
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "# ") {
			stylish = ""
			continue
		}
		if m := stylishLine.FindStringSubmatch(line); m != nil && stylish != "" {
			if f, ok := rel(stylish); ok {
				q := Problem{Root: root, Rel: f, Sev: sevOf(m[3]), Msg: m[4]}
				q.Line, _ = strconv.Atoi(m[1])
				q.Col, _ = strconv.Atoi(m[2])
				if m[5] != "" {
					q.Msg += " (" + m[5] + ")"
				}
				ps = append(ps, q)
			}
			continue
		}
		if filepath.IsAbs(line) && !strings.Contains(line, ":") {
			stylish = line
			continue
		}
		line = strings.TrimPrefix(line, "vet: ")
		if m := tscLine.FindStringSubmatch(line); m != nil {
			if f, ok := rel(m[1]); ok {
				q := Problem{Root: root, Rel: f, Sev: sevOf(m[4]), Msg: m[6] + " (" + m[5] + ")"}
				q.Line, _ = strconv.Atoi(m[2])
				q.Col, _ = strconv.Atoi(m[3])
				ps = append(ps, q)
			}
			continue
		}
		m := gccLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		f, ok := rel(m[1])
		if !ok {
			continue
		}
		q := Problem{Root: root, Rel: f, Sev: text.SeverityError}
		q.Line, _ = strconv.Atoi(m[2])
		q.Col, _ = strconv.Atoi(m[3])
		msg, code := m[4], ""
		if l := levelWord.FindStringSubmatch(msg); l != nil {
			q.Sev, code = sevOf(l[1]), l[2]+l[3]
			msg = msg[len(l[0]):]
		}
		if t := eslintTag.FindStringSubmatch(msg); t != nil {
			q.Sev, code = sevOf(t[1]), t[2]
			msg = msg[:len(msg)-len(t[0])]
		}
		if code != "" {
			msg += " (" + code + ")"
		}
		if q.Line < 1 {
			continue
		}
		q.Msg = strings.TrimSpace(msg)
		ps = append(ps, q)
	}
	return ps
}

// lintState 是交给 d 的编辑器的诊断是哪个缓冲区、这个文件的问题第几版（SyncProblems 对着它认要不要重设），挂在标签上。
type lintState struct {
	Buf *text.Buffer
	Ver int
}

func lintExtKey() docs.ExtKey[lintState] { return docs.ExtKey[lintState]{Name: "app.lint"} }

func lintOf(d *docs.Doc) *lintState { return docs.Ext(d, lintExtKey()) }

// ProbMod 是问题模块：检查工具和语言服务器报的问题（23 个方法，原来挂在 App 上）。零值不能用：从 App.Probs() 拿。
type ProbMod struct{ a *App }

// Probs 是问题模块：检查工具和语言服务器报的问题。
func (a *App) Probs() ProbMod { return ProbMod{a} }

// 问题模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// probEdDeps 是问题模块用的编辑器模块方法。
type probEdDeps interface {
	AllDocs() []*docs.Doc
	CurrentDoc() *docs.Doc
	OpenAt(r *Repo, rel string, j docs.Jump, pin bool) *docs.Doc
	OpenPath(abs string) *docs.Doc
	jumpIn(d *docs.Doc, j docs.Jump, same bool)
}

func (pm ProbMod) ed() probEdDeps { return pm.a.Ed() }

// probLSPDeps 是问题模块用的语言服务模块方法。
type probLSPDeps interface {
	shell() string
}

func (pm ProbMod) lsp() probLSPDeps { return pm.a.LSP() }
