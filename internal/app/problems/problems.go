package problems

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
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
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/text"
)

// 检查：保存时（设置“格式化”页的“保存时检查”，默认关）或手动（“检查当前文件”、编辑器右键）跑一条外部命令
// （go vet、tsc、eslint 那些），把输出里的 路径:行:列: 信息 认出来，标进编辑器（mygo 编辑器自带的诊断：波浪线、悬停、
// 滚动条上的标记）、列进底栏的“问题”页（所有仓库一起）。不是 LSP：只在保存和手动检查时跑一次，没有补全、跳转。
// 命令和格式化一样在 login shell、仓库根（仓库外的文件：文件所在的目录）跑，读磁盘上的文件（不走 stdin），LintTimeout 超时。

// DefaultLinters 是有内置默认检查命令的语言，key 是 text.Language.Name。{file} 换成文件的绝对路径、{dir} 换成文件所在的
// 目录（仓库内路径，根是 .），都 shellrun.Quote 过。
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
func (m Mod) LinterOf(lang string) string {
	cmd := strings.TrimSpace(m.h.Settings().Linters[lang])
	if cmd == "" {
		cmd = DefaultLinters[lang]
	}
	if cmd == shellrun.Off {
		return ""
	}
	return cmd
}

// ExtraLinterLangs 是设置里另加了一行的语言（不在 LinterLangs 里），按名字排。
func (m Mod) ExtraLinterLangs() []string {
	var out []string
	for l := range m.h.Settings().Linters {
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

// lintAnchor 是一个来源（lintSet.lang：一种检查命令、一个语言服务器）在一个文件里的问题按哪一版文字算的：ds[i] 是 ps[i]
// 在 rev 里的位置，交给编辑器时沿之后的编辑挪过来。每个来源各记各的：一个来源换了问题，别的来源的不能按它那一版重新解释
// （检查命令的行号按语言服务器的文字算就错位了）。ps 和现在存的不一样了就不算数（按现在的文字重算）。
type lintAnchor struct {
	rev docs.Revision
	ps  []Problem
	ds  []text.Diagnostic
}

// State 是问题面板的全部（挂在工作区上：Workspace.Probs）：按 仓库 + 语言 存，Ver 每变一次加一。
type State struct {
	Ver     int
	Sel     int // 问题列表里选中的行，-1 为无
	sets    map[lintSet][]Problem
	jobs    map[lintKey]*lintJob
	warned  map[string]bool                        // 保存时检查失败提示过的语言：成功之前不再提示
	absVer  map[string]int                         // 每个文件的问题（或锚点）最后一次变时的 absGen：编辑器只在自己那份变了时重设
	absGen  int                                    // absVer 的计数：Ver 只管列表，问题没变、只换了锚点时它不加
	anchors map[*text.Buffer]map[string]lintAnchor // 每个开着的缓冲区、每个来源交给编辑器的那份
	list    []Problem                              // 排好的（面板），listVer、listOrd 是排的时候的 Ver 和仓库顺序
	listVer int
	listOrd []string // 侧栏拖动仓库以后面板马上按新顺序排
	errs    int      // list 里的错误、警告数
	warns   int
}

// Init 是新工作区的问题面板：没有选中的行。
func (p *State) Init() { p.Sel = -1 }

// SelRef 是问题列表选中行的绑定（ListSel）。
func (p *State) SelRef() *int { return &p.Sel }

// anchor 记下缓冲区 b 里来源 lang 的问题按哪一版文字算（编辑模型沿之后的编辑自己挪）。
func (p *State) anchor(b *text.Buffer, lang string, an lintAnchor) {
	if p.anchors == nil {
		p.anchors = map[*text.Buffer]map[string]lintAnchor{}
	}
	if p.anchors[b] == nil {
		p.anchors[b] = map[string]lintAnchor{}
	}
	p.anchors[b][lang] = an
}

// fileProblems 是文件 abs 的问题，按来源（lintSet.lang）分，各自按存的顺序（没去重）。
func (p *State) fileProblems(abs string) map[string][]Problem {
	out := map[string][]Problem{}
	for s, ps := range p.sets {
		if s.root != "" && !strings.HasPrefix(abs, s.root) {
			continue
		}
		for _, q := range ps {
			if q.Abs() == abs {
				out[s.lang] = append(out[s.lang], q)
			}
		}
	}
	return out
}

// drop 拿掉来源 lang 报的问题：all 为 true 时全部，否则只拿仓库 root 的（"" 是不在仓库里的文件）。返回涉及的文件（绝对路径）。
func (p *State) drop(lang, root string, all bool) map[string]bool {
	abs := map[string]bool{}
	for s, ps := range p.sets {
		if s.lang != lang || !all && s.root != root {
			continue
		}
		for _, q := range ps {
			abs[q.Abs()] = true
		}
		delete(p.sets, s)
	}
	return abs
}

// replaceFile 换掉 set 里文件 rel 的问题（Root、Rel 由这里填）：同一个来源（lang）所有仓库加起来最多 limit 条。
// 到了上限，刚报的这个文件优先：按 仓库、文件 倒着整个拿掉同一来源别的文件的问题腾地方（每次腾的都是同一批，
// 不会因为谁先报而换来换去），这个文件自己一个就超过 limit 时才截它。changed 为 false 是本来就没有、也没有新的
// （什么都没变）；evicted 是被腾掉的文件（绝对路径）。
func (p *State) replaceFile(set lintSet, rel string, ps []Problem, limit int) (changed bool, evicted map[string]bool) {
	keep := slices.DeleteFunc(slices.Clone(p.sets[set]), func(q Problem) bool { return q.Rel == rel })
	if len(keep) == len(p.sets[set]) && len(ps) == 0 {
		return false, nil
	}
	if p.sets == nil {
		p.sets = map[lintSet][]Problem{}
	}
	if len(keep) > 0 {
		p.sets[set] = keep
	} else {
		delete(p.sets, set)
	}
	ps = ps[:min(len(ps), limit)]
	type file struct {
		set lintSet
		rel string
	}
	count := map[file]int{}
	n := 0
	for s, qs := range p.sets {
		if s.lang != set.lang {
			continue
		}
		n += len(qs)
		for _, q := range qs {
			count[file{s, q.Rel}]++
		}
	}
	if over := n + len(ps) - limit; over > 0 {
		others := slices.SortedFunc(maps.Keys(count), func(x, y file) int {
			return cmp.Or(cmp.Compare(y.set.root, x.set.root), cmp.Compare(y.rel, x.rel))
		})
		gone := map[lintSet]map[string]bool{}
		evicted = map[string]bool{}
		for _, f := range others {
			if over <= 0 {
				break
			}
			if gone[f.set] == nil {
				gone[f.set] = map[string]bool{}
			}
			gone[f.set][f.rel] = true
			evicted[Problem{Root: f.set.root, Rel: f.rel}.Abs()] = true
			over -= count[f]
		}
		for s, rels := range gone {
			if qs := slices.DeleteFunc(p.sets[s], func(q Problem) bool { return rels[q.Rel] }); len(qs) > 0 {
				p.sets[s] = qs
			} else {
				delete(p.sets, s)
			}
		}
	}
	for i := range ps {
		ps[i].Root, ps[i].Rel = set.root, rel
	}
	if all := append(p.sets[set], ps...); len(all) > 0 {
		p.sets[set] = all
	}
	return true, evicted
}

// sameFile 是 set 里文件 rel 存着的问题和刚报的 ps（截到 limit 条）一条不差：服务器每次改动后照样重报一遍时多半是这样。
func (p *State) sameFile(set lintSet, rel string, ps []Problem, limit int) bool {
	ps = ps[:min(len(ps), limit)]
	if len(ps) == 0 {
		return false
	}
	i := 0
	for _, q := range p.sets[set] {
		if q.Rel != rel {
			continue
		}
		if i == len(ps) {
			return false
		}
		w := ps[i]
		w.Root, w.Rel = set.root, rel
		if q != w {
			return false
		}
		i++
	}
	return i == len(ps)
}

// touchFile 让开着文件 abs 的编辑器下一帧重设它的诊断（SyncProblems），不动面板的列表。
func (p *State) touchFile(abs string) {
	p.absGen++
	if p.absVer == nil {
		p.absVer = map[string]int{}
	}
	p.absVer[abs] = p.absGen
}

// ProblemList 是所有问题，按 仓库（列表里的顺序，仓库外的最后）→ 文件 → 行 → 列 排；errs、warns 是错误、警告数。
func (m Mod) ProblemList() (list []Problem, errs, warns int) {
	p := m.h.ProblemState()
	same := slices.EqualFunc(p.listOrd, m.h.Repos(), func(root string, r *repo.Repo) bool { return root == r.Root })
	if p.listVer == p.Ver && same && (p.list != nil || p.Ver == 0) {
		return p.list, p.errs, p.warns
	}
	order := map[string]int{}
	for i, r := range m.h.Repos() {
		order[r.Root] = i
	}
	rank := func(root string) int {
		if i, ok := order[root]; ok {
			return i
		}
		return len(m.h.Repos())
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
	for _, r := range m.h.Repos() {
		p.listOrd = append(p.listOrd, r.Root)
	}
	return list, errs, warns
}

// LintRunning 是在跑的检查的命令名（去重，按名字排）：问题面板头上“正在检查 go…”。
func (m Mod) LintRunning() []string {
	var out []string
	for _, j := range m.h.ProblemState().jobs {
		if !slices.Contains(out, j.src) {
			out = append(out, j.src)
		}
	}
	slices.Sort(out)
	return out
}

// Linting 是 d 那个 key 的检查在跑（编辑器右键的“检查”灰着）。
func (m Mod) Linting(d *docs.Doc) bool {
	if !CanLint(d) {
		return false
	}
	lang := LangName(d)
	cmd := m.LinterOf(lang)
	return cmd != "" && m.h.ProblemState().jobs[lintKeyOf(d, lang, cmd)] != nil
}

// LangName 是 d 的语言名（设置里的 key）；没有语言是“纯文本”。
func LangName(d *docs.Doc) string {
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
func (m Mod) Lint(d *docs.Doc) { m.lint(d, true) }

// LintSaved 是存好了 d（refreshSaved）：开着“保存时检查”、这种语言有命令就检查。
func (m Mod) LintSaved(d *docs.Doc) {
	if m.h.Settings().LintOnSave {
		m.lint(d, false)
	}
}

// lint 在后台给 d 跑这种语言的检查命令；manual 是手动的（没有命令、失败都提示）。同一个 key 在跑时只记下“跑完再跑一次”。
func (m Mod) lint(d *docs.Doc, manual bool) {
	if CanLint(d) {
		m.lintFrom(snapOf(d), manual)
	}
}

// lspLints 是哪个附加的语言服务器和哪种语言的内置默认检查命令管同一件事（ruff server 和 ruff check 报的是同一批）：
// 它接上了一个文件，这个文件就不再跑那条默认命令，免得一个问题报两遍。设置里另填了检查命令的照跑。
var lspLints = map[string]string{langserver.Ruff: "Python"}

// LintByLSP 是 d 的内置默认检查交给了哪个接上的语言服务器（"" = 没有交出去，照常跑命令）：设置里填了命令的（包括关掉）、
// 服务器失败了的不算。
func (m Mod) LintByLSP(d *docs.Doc, lang string) string {
	if d == nil || strings.TrimSpace(m.h.Settings().Linters[lang]) != "" {
		return ""
	}
	for _, name := range m.h.LiveExtras(d) {
		if lspLints[name] == lang {
			return name
		}
	}
	return ""
}

// LSPDropCoveredLint 是 d 接上了管它默认检查的服务器（LintByLSP）：丢掉这个文件之前那条默认命令报的问题（不然
// 服务器的和旧的命令行的叠在一起，而且命令不再跑，旧的永远不会更新）。
func (m Mod) LSPDropCoveredLint(d *docs.Doc) {
	lang := LangName(d)
	if m.LintByLSP(d, lang) == "" {
		return
	}
	src, _, _ := strings.Cut(strings.TrimSpace(DefaultLinters[lang]), " ")
	p := m.h.ProblemState()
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
	m.touchProblems(map[string]bool{d.Abs: true})
}

func (m Mod) lintFrom(sn lintSnap, manual bool) {
	d := sn.d
	lang := LangName(d)
	if name := m.LintByLSP(d, lang); name != "" {
		if manual {
			m.h.Toast(i18n.Tf("%s 语言服务器已经在检查这个文件（设置里另填检查命令才会再跑命令行的）", name))
		}
		return
	}
	cmd := m.LinterOf(lang)
	if cmd == "" {
		if manual {
			if strings.TrimSpace(m.h.Settings().Linters[lang]) == shellrun.Off {
				m.h.Toast(i18n.Tf("%s 的检查在设置里关掉了", lang))
			} else {
				m.h.Toast(i18n.Tf("没有 %s 的检查命令（设置里加）", lang))
			}
		}
		return
	}
	k := lintKeyOf(d, lang, cmd)
	p := m.h.ProblemState()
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
	run := strings.ReplaceAll(cmd, "{file}", shellrun.Quote(d.Abs))
	run = strings.ReplaceAll(run, "{dir}", shellrun.Quote(dir))
	r := m.h.RepoFor(d.Root)
	s := m.h.Scope(r) // 仓库外的文件（r 为 nil）：挂在工作区上，换工作区就取消
	shell, title, root := m.h.Shell(), i18n.Tf("检查 %s", d.Title)+" · $ "+run, d.Root
	timeout := m.h.LintTimeout() // 在主线程上读好（测试会改它，后台 goroutine 不碰）
	type lintRun struct {
		res shellrun.Result
		ps  []Problem
	}
	core.Go(s, func(ctx context.Context) (lintRun, error) {
		res := shellrun.Run(ctx, shell, base, run, "", timeout, MaxLintOutput)
		ps := ParseProblems(res.Stdout, base) // 两边分开认，不再拼成一份大字符串
		ps = append(ps, ParseProblems(res.Stderr, base)...)
		ps = ps[:min(len(ps), MaxLintProblems)]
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
		// err 是跑的时候仓库移除了、换了工作区（scope 取消）；问题表换了也不写（是跑之前那个工作区的）
		if err != nil || res.Canceled || m.h.ProblemState() != p || k.root != "" && m.h.RepoFor(k.root) == nil {
			return
		}
		if msg := lintFailure(res, ps, timeout); msg != "" {
			if manual || !p.warned[lang] {
				if p.warned == nil {
					p.warned = map[string]bool{}
				}
				p.warned[lang] = true
				detail := res.Stderr
				if detail == "" {
					detail = strings.TrimSpace(res.Stdout)
				}
				m.h.Log(r, title, detail, true)
				m.h.Toast(msg)
			}
		} else {
			delete(p.warned, lang)
			m.setProblems(k, ps, sn)
		}
		if j := job.again; j != nil && CanLint(j.d) {
			m.lintFrom(*j, false)
		}
	})
}

// MaxLintOutput 是一次检查最多留的 stdout 字节数（多出的丢掉，只认前面的问题行）；
// MaxLintProblems 是一次检查最多留的问题数。大仓库的 tsc / cargo 一次吐出几十万行也不全驻留在内存里。
const (
	MaxLintOutput   = 8 << 20
	MaxLintProblems = 5000
)

// lintFailure 是一次检查算不算没跑成：给人看的一句；跑成了（有问题行，或退出 0）为空。退出码不是 0 但认出了问题行算跑成了。
func lintFailure(res shellrun.Result, ps []Problem, timeout time.Duration) string {
	first := func() string {
		s := res.Stderr
		if s == "" {
			s = strings.TrimSpace(res.Stdout)
		}
		f, _, _ := strings.Cut(s, "\n")
		return f
	}
	switch {
	case res.Canceled:
		return ""
	case res.Timeout:
		return i18n.Tf("检查失败：%d 秒还没跑完", int(math.Ceil(timeout.Seconds())))
	case len(ps) > 0:
		return ""
	case res.Missing != "":
		return i18n.Tf("没找到 %s：装上，或在设置里改命令", res.Missing)
	case res.Err != nil:
		return i18n.Tf("检查失败：%s", res.Err.Error())
	case res.Exit != 0:
		if f := first(); f != "" {
			return i18n.Tf("检查失败：%s", f)
		}
		return i18n.Tf("检查失败：退出码 %d", res.Exit)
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
func (m Mod) setProblems(k lintKey, ps []Problem, sn lintSnap) {
	p := m.h.ProblemState()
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
	m.touchProblems(touched)
	// 照着跑的那个标签：这次的问题按跑那一刻的文字算位置，交给编辑器从那一版挪过来（跑的时候又打了字也对得上）；
	// 别的来源（语言服务器）的不动
	if d := sn.d; sn.text != "" && d.Buf == sn.buf && touched[d.Abs] {
		qs := p.fileProblems(d.Abs)[set.lang]
		p.anchor(sn.buf, set.lang, lintAnchor{docs.StringRev(sn.text), qs, diagnosticsIn(sn.text, qs)})
	}
}

// touchProblems 是这几个文件的问题变了：Ver 加一，它们的标签重设诊断；顺手丢掉已经没有标签的缓冲区记的那份
// （还开着的记的锚点留着：哪个来源的问题变了，SyncProblems 比对 ps 就知道）。
func (m Mod) touchProblems(abs map[string]bool) {
	p := m.h.ProblemState()
	p.Ver++
	for f := range abs {
		p.touchFile(f)
	}
	live := map[*text.Buffer]bool{}
	for _, d := range m.h.AllDocs() {
		if d.Buf != nil {
			live[d.Buf] = true
		}
	}
	for b := range p.anchors {
		if !live[b] {
			delete(p.anchors, b)
		}
	}
}

// problemsOf 是文件 abs 的问题，按行列排。
func (m Mod) problemsOf(abs string) []Problem {
	list, _, _ := m.ProblemList()
	var out []Problem
	for _, q := range list {
		if q.Abs() == abs {
			out = append(out, q)
		}
	}
	return out
}

// ClearProblems 是问题面板头上的“清空”：所有仓库的问题都拿掉（在跑的照样跑完，回来照常列）。
func (m Mod) ClearProblems() {
	p := m.h.ProblemState()
	abs := map[string]bool{}
	for _, ps := range p.sets {
		for _, q := range ps {
			abs[q.Abs()] = true
		}
	}
	p.sets = nil
	m.touchProblems(abs)
}

// OpenProblem 开到问题 q 那一行（问题面板单击：预览标签；双击、回车 pin 固定）。
func (m Mod) OpenProblem(q Problem, pin bool) {
	j := docs.Jump{Line: q.Line - 1, Col: max(q.Col-1, 0)}
	if r := m.h.RepoFor(q.Root); r != nil && q.Root != "" {
		m.h.OpenAt(r, q.Rel, j, pin)
		return
	}
	if d := m.h.OpenPath(q.Abs()); d != nil {
		m.h.JumpIn(d, j, false)
	}
}

// ProblemPlace 是问题在哪：“仓库 · 路径:行:列”（仓库外的是 ~/… 路径:行:列）。
func (m Mod) ProblemPlace(q Problem) string {
	at := strconv.Itoa(q.Line)
	if q.Col > 0 {
		at += ":" + strconv.Itoa(q.Col)
	}
	if r := m.h.RepoFor(q.Root); r != nil && q.Root != "" {
		return r.Name + " · " + q.Rel + ":" + at
	}
	return files.Tilde(q.Abs()) + ":" + at
}

// HasProblems 是有问题（“清空问题”亮着）。
func (m Mod) HasProblems() bool { return len(m.h.ProblemState().sets) > 0 }

// ProblemsShown 是底栏开着、在问题页（视图菜单“问题面板”的勾）。
func (m Mod) ProblemsShown() bool { return m.h.ProblemsShown() }

// ToggleProblems 是“问题面板”（⇧⌘M）：开在问题页就关掉底栏，不然开底栏、换到问题页。
func (m Mod) ToggleProblems() { m.h.ShowProblems(!m.h.ProblemsShown()) }

// DropProblems 是仓库移出了列表：它的问题拿掉。
func (m Mod) DropProblems(root string) {
	p := m.h.ProblemState()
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
		m.touchProblems(abs)
	}
}

// FilesChanged 是监听报仓库 r 里 dirs 下面（仓库内路径；full 是整个仓库）的文件变了：检查命令报过问题、文件已经不在了的
// （删了、改了名、切分支没了）那些行拿掉。文件级的检查（eslint {file}）不会再跑那个文件，不拿就一直留在面板里。
// 在后台 stat，回主线程拿；语言服务器报的不管（文件没了服务器自己发空诊断）。
func (m Mod) FilesChanged(r *repo.Repo, dirs []string, full bool) {
	p := m.h.ProblemState()
	rels := map[string]bool{}
	for s, ps := range p.sets {
		if s.root != r.Root || strings.HasPrefix(s.lang, "lsp:") {
			continue
		}
		for _, q := range ps {
			if !rels[q.Rel] && (full || slices.ContainsFunc(dirs, func(d string) bool { return files.Under(q.Rel, d) })) {
				rels[q.Rel] = true
			}
		}
	}
	if len(rels) == 0 {
		return
	}
	root := r.Root
	core.Go(m.h.Scope(r), func(context.Context) (map[string]bool, error) {
		gone := map[string]bool{}
		for rel := range rels {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
				gone[rel] = true
			}
		}
		return gone, nil
	}, func(gone map[string]bool, err error) {
		if err != nil || len(gone) == 0 || m.h.ProblemState() != p {
			return
		}
		abs := map[string]bool{}
		for s, ps := range p.sets {
			if s.root != root || strings.HasPrefix(s.lang, "lsp:") {
				continue
			}
			keep := slices.DeleteFunc(slices.Clone(ps), func(q Problem) bool { return gone[q.Rel] })
			if len(keep) == len(ps) {
				continue
			}
			for _, q := range ps {
				if gone[q.Rel] {
					abs[q.Abs()] = true
				}
			}
			if len(keep) > 0 {
				p.sets[s] = keep
			} else {
				delete(p.sets, s)
			}
		}
		if len(abs) > 0 {
			m.touchProblems(abs)
		}
	})
}

// SyncProblems 把 d 的问题交给编辑器（每帧，在编辑器画之前）：这个文件的问题变了、或换了缓冲区（开晚了、重读了）才重设。
// 有记下的那份（跑那一刻的文字、版本）就照它让编辑器沿编辑挪；缓冲区没留那段历史、或没记的，按现在的文字算。
func (m Mod) SyncProblems(d *docs.Doc) {
	if !d.IsFile() || d.Buf == nil || d.Loading {
		return
	}
	p := m.h.ProblemState()
	gen := p.absVer[d.Abs]
	if lintOf(d).Buf == d.Buf && lintOf(d).Ver == gen {
		return
	}
	first := lintOf(d).Buf == nil
	lintOf(d).Buf, lintOf(d).Ver = d.Buf, gen
	ps := m.problemsOf(d.Abs)
	if first && len(ps) == 0 {
		return
	}
	cur := d.Buf.Snapshot()
	d.SetDiagnostics(cur, nil)
	if len(ps) == 0 {
		delete(p.anchors, d.Buf)
		return
	}
	// 去重后还在的（检查命令报的、语言服务器也报了的那条不画两遍）
	shown := make(map[Problem]int, len(ps))
	for _, q := range ps {
		shown[q]++
	}
	pick := func(an lintAnchor) []text.Diagnostic {
		var out []text.Diagnostic
		for i, q := range an.ps {
			if shown[q] > 0 && i < len(an.ds) {
				shown[q]--
				out = append(out, an.ds[i])
			}
		}
		return out
	}
	old := p.anchors[d.Buf]
	ans := map[string]lintAnchor{}
	var ds []text.Diagnostic
	for lang, qs := range p.fileProblems(d.Abs) {
		var moved []text.Diagnostic
		an, ok := old[lang]
		if ok = ok && slices.Equal(an.ps, qs); ok {
			// 记下的那一版挪过来；挪丢了（缓冲区不是那段历史）按现在的文字重算
			saved := maps.Clone(shown)
			sub := pick(an)
			if moved = docs.MoveDiagnostics(d.Buf, an.rev, sub); len(moved) == 0 && len(sub) > 0 {
				ok, shown = false, saved
			}
		}
		if !ok {
			an = lintAnchor{cur, qs, diagnosticsAt(cur, qs)}
			moved = pick(an)
		}
		ans[lang] = an
		ds = append(ds, moved...)
	}
	slices.SortStableFunc(ds, func(x, y text.Diagnostic) int {
		return cmp.Or(cmp.Compare(x.Start, y.Start), cmp.Compare(x.End, y.End), cmp.Compare(x.Source, y.Source), cmp.Compare(x.Message, y.Message))
	})
	if p.anchors == nil {
		p.anchors = map[*text.Buffer]map[string]lintAnchor{}
	}
	p.anchors[d.Buf] = ans
	d.SetDiagnostics(cur, ds)
}

// diagnosticsIn 把 ps 换成文字 text 里的诊断：行列（从 1 起，列按字节）换成偏移，超出的夹到行尾；End 是从 Start 起的
// 标识符尾（字母数字下划线），至少一个字；问题带了范围（EndLine，语言服务器的）时按范围。
func diagnosticsIn(txt string, ps []Problem) []text.Diagnostic {
	return diagnosticsAt(lsp.TextOf(txt), ps)
}

// diagnosticsAt 同 diagnosticsIn，文字是 t（缓冲区的快照直接用，不用先拷成字符串）。
func diagnosticsAt(t lsp.Text, ps []Problem) []text.Diagnostic {
	n, lines := t.Len(), t.LineCount()
	out := make([]text.Diagnostic, 0, len(ps))
	for _, q := range ps {
		line := min(max(q.Line, 1), lines) - 1
		ls, le := t.LineStart(line), t.LineEnd(line)
		s := min(ls+max(q.Col-1, 0), le)
		e := s
		if q.EndLine >= q.Line && q.EndLine > 0 {
			el := min(q.EndLine, lines) - 1
			e = min(t.LineStart(el)+max(q.EndCol-1, 0), t.LineEnd(el))
		}
		if e <= s {
			tail := t.Slice(s, le)
			k := 0
			for k < len(tail) && (tail[k] == '_' || tail[k] >= '0' && tail[k] <= '9' || tail[k]|0x20 >= 'a' && tail[k]|0x20 <= 'z' || tail[k] >= 0x80) {
				k++
			}
			e = s + k
		}
		e = min(max(e, s+1), n)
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
