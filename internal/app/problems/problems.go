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

// State 是问题面板的全部（挂在工作区上：Workspace.Probs）：按 (仓库, 语言) → 文件 分桶存，Ver 每变一次加一。
type State struct {
	Ver       int
	Sel       int                              // 问题列表里选中的行，-1 为无
	byFile    map[lintSet]map[string][]Problem // (root, lang) → rel → 该文件的问题（每个切片不可变）
	setCounts map[lintSet]int                  // 每个 lintSet 的问题总数，O(1) 维护
	byAbs     map[string]map[lintSet]string    // 文件绝对路径 → {set → rel}，O(#sources) 查单文件
	jobs      map[lintKey]*lintJob
	warned    map[string]bool                        // 保存时检查失败提示过的语言：成功之前不再提示
	absVer    map[string]int                         // 每个文件的问题（或锚点）最后一次变时的 absGen：编辑器只在自己那份变了时重设
	absGen    int                                    // absVer 的计数：Ver 只管列表，问题没变、只换了锚点时它不加
	anchors   map[*text.Buffer]map[string]lintAnchor // 每个开着的缓冲区、每个来源交给编辑器的那份
	list      []Problem                              // 排好的（面板），listVer、listOrd 是排的时候的 Ver 和仓库顺序
	listVer   int
	listOrd   []string // 侧栏拖动仓库以后面板马上按新顺序排
	errs      int      // list 里的错误、警告数
	warns     int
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

// putFile 写入 (set, rel) 的问题列表（ps 为空时删除），同步维护 setCounts 和 byAbs。
func (p *State) putFile(set lintSet, rel string, ps []Problem) {
	if len(ps) == 0 {
		p.delFile(set, rel)
		return
	}
	if p.byFile == nil {
		p.byFile = map[lintSet]map[string][]Problem{}
		p.setCounts = map[lintSet]int{}
		p.byAbs = map[string]map[lintSet]string{}
	}
	files := p.byFile[set]
	if files == nil {
		files = map[string][]Problem{}
		p.byFile[set] = files
	}
	old := files[rel]
	files[rel] = ps
	p.setCounts[set] += len(ps) - len(old)
	if len(old) == 0 {
		abs := ps[0].Abs()
		by := p.byAbs[abs]
		if by == nil {
			by = map[lintSet]string{}
			p.byAbs[abs] = by
		}
		by[set] = rel
	}
}

// delFile 删除 (set, rel) 的问题，返回该文件的绝对路径（原本不存在时为空）。
func (p *State) delFile(set lintSet, rel string) string {
	files := p.byFile[set]
	old := files[rel]
	if len(old) == 0 {
		return ""
	}
	abs := old[0].Abs()
	delete(files, rel)
	if len(files) == 0 {
		delete(p.byFile, set)
		delete(p.setCounts, set)
	} else {
		p.setCounts[set] -= len(old)
	}
	if by := p.byAbs[abs]; by != nil {
		delete(by, set)
		if len(by) == 0 {
			delete(p.byAbs, abs)
		}
	}
	return abs
}

// delSet 删除整个 set，把涉及的文件绝对路径记入 touched（可为 nil）。
func (p *State) delSet(set lintSet, touched map[string]bool) {
	files := p.byFile[set]
	if len(files) == 0 {
		return
	}
	for _, qs := range files {
		if len(qs) == 0 {
			continue
		}
		abs := qs[0].Abs()
		if touched != nil {
			touched[abs] = true
		}
		if by := p.byAbs[abs]; by != nil {
			delete(by, set)
			if len(by) == 0 {
				delete(p.byAbs, abs)
			}
		}
	}
	delete(p.byFile, set)
	delete(p.setCounts, set)
}

// fileProblems 是文件 abs 的问题，按来源（lintSet.lang）分，各自按存的顺序（没去重）。
func (p *State) fileProblems(abs string) map[string][]Problem {
	by := p.byAbs[abs]
	if len(by) == 0 {
		return nil
	}
	out := make(map[string][]Problem, len(by))
	for s, rel := range by {
		if qs := p.byFile[s][rel]; len(qs) > 0 {
			if prev := out[s.lang]; len(prev) == 0 {
				out[s.lang] = qs
			} else {
				out[s.lang] = append(slices.Clone(prev), qs...)
			}
		}
	}
	return out
}

// drop 拿掉来源 lang 报的问题：all 为 true 时全部，否则只拿仓库 root 的（"" 是不在仓库里的文件）。返回涉及的文件（绝对路径）。
func (p *State) drop(lang, root string, all bool) map[string]bool {
	abs := map[string]bool{}
	if !all {
		p.delSet(lintSet{root, lang}, abs)
		return abs
	}
	for s := range p.byFile {
		if s.lang == lang {
			p.delSet(s, abs)
		}
	}
	return abs
}

// replaceFile 换掉 set 里文件 rel 的问题（Root、Rel 由这里填）：同一个来源（lang）所有仓库加起来最多 limit 条。
// 到了上限，刚报的这个文件优先：按 仓库、文件 倒着整个拿掉同一来源别的文件的问题腾地方（每次腾的都是同一批，
// 不会因为谁先报而换来换去），这个文件自己一个就超过 limit 时才截它。changed 为 false 是本来就没有、也没有新的
// （什么都没变）；evicted 是被腾掉的文件（绝对路径）。
func (p *State) replaceFile(set lintSet, rel string, ps []Problem, limit int) (changed bool, evicted map[string]bool) {
	old := p.byFile[set][rel]
	if len(old) == 0 && len(ps) == 0 {
		return false, nil
	}
	if len(ps) == 0 {
		p.delFile(set, rel)
		return true, nil
	}
	ps = ps[:min(len(ps), limit)]
	// 常规快路径：仅汇总同来源的计数（通常 1~3 个仓库），未超上限时不扫描也不拷贝其它文件
	otherTotal := 0
	for s, cnt := range p.setCounts {
		if s.lang == set.lang {
			otherTotal += cnt
		}
	}
	otherTotal -= len(old)
	if over := otherTotal + len(ps) - limit; over > 0 {
		type file struct {
			set lintSet
			rel string
			n   int
		}
		var others []file
		for s, files := range p.byFile {
			if s.lang != set.lang {
				continue
			}
			for frel, qs := range files {
				if s == set && frel == rel {
					continue
				}
				others = append(others, file{s, frel, len(qs)})
			}
		}
		slices.SortFunc(others, func(x, y file) int {
			return cmp.Or(cmp.Compare(y.set.root, x.set.root), cmp.Compare(y.rel, x.rel))
		})
		evicted = map[string]bool{}
		for _, f := range others {
			if over <= 0 {
				break
			}
			if abs := p.delFile(f.set, f.rel); abs != "" {
				evicted[abs] = true
			}
			over -= f.n
		}
	}
	for i := range ps {
		ps[i].Root, ps[i].Rel = set.root, rel
	}
	p.putFile(set, rel, ps)
	return true, evicted
}

// sameFile 是 set 里文件 rel 存着的问题和刚报的 ps（截到 limit 条）一条不差：服务器每次改动后照样重报一遍时多半是这样。
func (p *State) sameFile(set lintSet, rel string, ps []Problem, limit int) bool {
	ps = ps[:min(len(ps), limit)]
	if len(ps) == 0 {
		return false
	}
	cur := p.byFile[set][rel]
	if len(cur) != len(ps) {
		return false
	}
	for i, q := range cur {
		w := ps[i]
		w.Root, w.Rel = set.root, rel
		if q != w {
			return false
		}
	}
	return true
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
	total := 0
	for _, cnt := range p.setCounts {
		total += cnt
	}
	list = make([]Problem, 0, total)
	errs, warns = 0, 0
	for _, files := range dedupeLSP(p.byFile) {
		for _, ps := range files {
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
	rel, ok := p.byAbs[d.Abs][set]
	if !ok {
		return
	}
	qs := p.byFile[set][rel]
	keep := slices.DeleteFunc(slices.Clone(qs), func(q Problem) bool { return q.Source == src && q.Abs() == d.Abs })
	if len(keep) == len(qs) {
		return
	}
	p.putFile(set, rel, keep)
	m.touchOne(d.Abs)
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
	shell := m.h.Shell()
	run := strings.ReplaceAll(cmd, "{file}", shellrun.QuoteFor(shell, d.Abs))
	run = strings.ReplaceAll(run, "{dir}", shellrun.QuoteFor(shell, dir))
	r := m.h.RepoFor(d.Root)
	s := m.h.Scope(r) // 仓库外的文件（r 为 nil）：挂在工作区上，换工作区就取消
	title, root := i18n.Tf("检查 %s", d.Title)+" · $ "+run, d.Root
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
		seen := make(map[string]bool)
		ps = slices.DeleteFunc(ps, func(q Problem) bool { // 认错了的行（“zsh:1: …”这种）：文件不在就不算；按路径去重 stat
			abs := q.Abs()
			keep, ok := seen[abs]
			if !ok {
				fi, err := os.Stat(abs)
				keep = err == nil && !fi.IsDir()
				seen[abs] = keep
			}
			return !keep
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
	switch k.scope {
	case scopeRepo:
		p.delSet(set, touched)
	case scopeFile:
		if abs := p.delFile(set, k.path); abs != "" {
			touched[abs] = true
		}
	case scopeDir:
		for rel := range p.byFile[set] {
			if path.Dir(rel) == k.path {
				if abs := p.delFile(set, rel); abs != "" {
					touched[abs] = true
				}
			}
		}
	}
	if over := len(ps) - lspMaxPerSrv; over > 0 {
		for _, q := range ps[:over] {
			touched[q.Abs()] = true
		}
		ps = ps[over:]
	}
	if over := p.setCounts[set] + len(ps) - lspMaxPerSrv; over > 0 {
		for _, rel := range slices.Sorted(maps.Keys(p.byFile[set])) {
			if over <= 0 {
				break
			}
			qs := p.byFile[set][rel]
			if len(qs) <= over {
				if abs := p.delFile(set, rel); abs != "" {
					touched[abs] = true
				}
				over -= len(qs)
			} else {
				touched[qs[0].Abs()] = true
				p.putFile(set, rel, slices.Clone(qs[over:]))
				over = 0
			}
		}
	}
	if len(ps) > 0 {
		byRel := map[string][]Problem{}
		for _, q := range ps {
			touched[q.Abs()] = true
			byRel[q.Rel] = append(byRel[q.Rel], q)
		}
		for rel, qs := range byRel {
			if prev := p.byFile[set][rel]; len(prev) > 0 {
				qs = append(slices.Clone(prev), qs...)
			}
			p.putFile(set, rel, qs)
		}
	}
	m.touchProblems(touched)
	// 照着跑的那个标签：这次的问题按跑那一刻的文字算位置，交给编辑器从那一版挪过来（跑的时候又打了字也对得上）；
	// 别的来源（语言服务器）的不动
	if d := sn.d; sn.text != "" && d.Buf == sn.buf && touched[d.Abs] {
		qs := p.fileProblems(d.Abs)[set.lang]
		p.anchor(sn.buf, set.lang, lintAnchor{docs.StringRev(sn.text), qs, diagnosticsIn(sn.text, qs)})
	}
}

// pruneAnchors 清理已无打开标签持有的缓冲区锚点。
func (m Mod) pruneAnchors(p *State) {
	if len(p.anchors) == 0 {
		return
	}
	all := m.h.AllDocs()
	if len(all) <= 8 {
		for b := range p.anchors {
			if !slices.ContainsFunc(all, func(d *docs.Doc) bool { return d.Buf == b }) {
				delete(p.anchors, b)
			}
		}
		return
	}
	live := make(map[*text.Buffer]bool, len(all))
	for _, d := range all {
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

// touchOne 是单个文件的问题变了（LSPReplace 常规快路径，免建 map）。
func (m Mod) touchOne(abs string) {
	p := m.h.ProblemState()
	p.Ver++
	p.touchFile(abs)
	m.pruneAnchors(p)
}

// touchProblems 是这几个文件的问题变了：Ver 加一，它们的标签重设诊断；顺手丢掉已经没有标签的缓冲区记的那份
// （还开着的记的锚点留着：哪个来源的问题变了，SyncProblems 比对 ps 就知道）。
func (m Mod) touchProblems(abs map[string]bool) {
	p := m.h.ProblemState()
	p.Ver++
	for f := range abs {
		p.touchFile(f)
	}
	m.pruneAnchors(p)
}

// ClearProblems 是问题面板头上的“清空”：所有仓库的问题都拿掉（在跑的照样跑完，回来照常列）。
func (m Mod) ClearProblems() {
	p := m.h.ProblemState()
	p.byFile = nil
	p.setCounts = nil
	p.byAbs = nil
	clear(p.absVer)
	clear(p.anchors)
	m.touchProblems(nil)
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
func (m Mod) HasProblems() bool { return len(m.h.ProblemState().byFile) > 0 }

// ProblemsShown 是底栏开着、在问题页（视图菜单“问题面板”的勾）。
func (m Mod) ProblemsShown() bool { return m.h.ProblemsShown() }

// ToggleProblems 是“问题面板”（⇧⌘M）：开在问题页就关掉底栏，不然开底栏、换到问题页。
func (m Mod) ToggleProblems() { m.h.ShowProblems(!m.h.ProblemsShown()) }

// DropProblems 是仓库移出了列表：它的问题拿掉，并清理该仓库下已无残留问题的 absVer 记录。
func (m Mod) DropProblems(root string) {
	p := m.h.ProblemState()
	had := false
	for s := range p.byFile {
		if s.root == root {
			p.delSet(s, nil)
			had = true
		}
	}
	prefix := ""
	if root != "" {
		prefix = filepath.Clean(root) + string(filepath.Separator)
	}
	for f := range p.absVer {
		if root != "" && (f == root || strings.HasPrefix(f, prefix)) && len(p.byAbs[f]) == 0 {
			delete(p.absVer, f)
			had = true
		}
	}
	if had {
		m.touchProblems(nil)
	}
}

// FilesChanged 是监听报仓库 r 里 dirs 下面（仓库内路径；full 是整个仓库）的文件变了：检查命令报过问题、文件已经不在了的
// （删了、改了名、切分支没了）那些行拿掉。文件级的检查（eslint {file}）不会再跑那个文件，不拿就一直留在面板里。
// 在后台 stat，回主线程拿；语言服务器报的不管（文件没了服务器自己发空诊断）。
func (m Mod) FilesChanged(r *repo.Repo, dirs []string, full bool) {
	p := m.h.ProblemState()
	rels := map[string]bool{}
	for s, filesMap := range p.byFile {
		if s.root != r.Root || strings.HasPrefix(s.lang, "lsp:") {
			continue
		}
		for rel := range filesMap {
			if !rels[rel] && (full || slices.ContainsFunc(dirs, func(d string) bool { return files.Under(rel, d) })) {
				rels[rel] = true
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
		for s := range p.byFile {
			if s.root != root || strings.HasPrefix(s.lang, "lsp:") {
				continue
			}
			for rel := range gone {
				if a := p.delFile(s, rel); a != "" {
					abs[a] = true
				}
			}
		}
		if len(abs) > 0 {
			m.touchProblems(abs)
		}
	})
}

// sameProblemSlice 快速判断两个不可变 Problem 切片内容一致（同底层数组且同长时 O(1)）。
func sameProblemSlice(a, b []Problem) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || &a[0] == &b[0] {
		return true
	}
	return slices.Equal(a, b)
}

func cmpDiag(x, y text.Diagnostic) int {
	return cmp.Or(cmp.Compare(x.Start, y.Start), cmp.Compare(x.End, y.End), cmp.Compare(x.Source, y.Source), cmp.Compare(x.Message, y.Message))
}

// SyncProblems 把 d 的问题交给编辑器（每帧，在编辑器画之前）：这个文件的问题变了、或换了缓冲区（开晚了、重读了）才重设。
// 有记下的那份（跑那一刻的文字、版本）就照它让编辑器沿编辑挪；缓冲区没留那段历史、或没记的，按现在的文字算。
// 只读单文件索引 p.byAbs[d.Abs]，不触发全仓库 ProblemList 重建与排序。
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
	by := p.byAbs[d.Abs]
	if len(by) == 0 {
		if first {
			return
		}
		d.SetDiagnostics(d.Buf.Snapshot(), nil)
		delete(p.anchors, d.Buf)
		return
	}
	cur := d.Buf.Snapshot()
	old := p.anchors[d.Buf]

	// 单来源快路径（绝大多数文件只有单个 LSP 或单个检查命令）：无需去重 map，复用已有 anchor map
	if len(by) == 1 {
		var s lintSet
		var rel string
		for k, v := range by {
			s, rel = k, v
		}
		qs := p.byFile[s][rel]
		if len(qs) == 0 {
			if !first {
				d.SetDiagnostics(cur, nil)
				delete(p.anchors, d.Buf)
			}
			return
		}
		lang := s.lang
		var ds []text.Diagnostic
		an, ok := old[lang]
		if ok = ok && sameProblemSlice(an.ps, qs); ok {
			if moved := docs.MoveDiagnostics(d.Buf, an.rev, an.ds); len(moved) > 0 || len(an.ds) == 0 {
				ds = moved
			} else {
				ok = false
			}
		}
		if !ok {
			an = lintAnchor{cur, qs, diagnosticsAt(cur, qs)}
			ds = an.ds
		}
		// 交给编辑器的那份归文档（缓冲区变了它原地挪到新版），an.ds 得留着对着 an.rev：共用底层数组就复制一份
		// （排序也不能原地打乱 an.ds，它与 an.ps 一一对应）
		if len(ds) > 0 && len(an.ds) > 0 && &ds[0] == &an.ds[0] {
			ds = slices.Clone(ds)
		}
		if !slices.IsSortedFunc(ds, cmpDiag) {
			slices.SortStableFunc(ds, cmpDiag)
		}
		if old != nil {
			if len(old) > 1 {
				clear(old)
			}
			old[lang] = an
		} else {
			if p.anchors == nil {
				p.anchors = map[*text.Buffer]map[string]lintAnchor{}
			}
			p.anchors[d.Buf] = map[string]lintAnchor{lang: an}
		}
		d.SetDiagnostics(cur, ds)
		return
	}

	// 多来源路径：只在同时存在 lsp: 与非 lsp: 检查命令时做文件内去重
	fp := p.fileProblems(d.Abs)
	hasLSP, hasLint := false, false
	total := 0
	for lang, qs := range fp {
		total += len(qs)
		if strings.HasPrefix(lang, "lsp:") {
			hasLSP = true
		} else {
			hasLint = true
		}
	}
	if total == 0 {
		if !first {
			d.SetDiagnostics(cur, nil)
			delete(p.anchors, d.Buf)
		}
		return
	}
	var shown map[Problem]int
	if hasLSP && hasLint {
		shown = dedupeFileLSP(fp)
	}
	pick := func(an lintAnchor) []text.Diagnostic {
		if shown == nil {
			return an.ds
		}
		out := make([]text.Diagnostic, 0, len(an.ps))
		for i, q := range an.ps {
			if shown[q] > 0 && i < len(an.ds) {
				shown[q]--
				out = append(out, an.ds[i])
			}
		}
		return out
	}
	ans := make(map[string]lintAnchor, len(fp))
	ds := make([]text.Diagnostic, 0, total)
	for lang, qs := range fp {
		var moved []text.Diagnostic
		an, ok := old[lang]
		if ok = ok && sameProblemSlice(an.ps, qs); ok {
			// 记下的那一版挪过来；挪丢了（缓冲区不是那段历史）按现在的文字重算
			var saved map[Problem]int
			if shown != nil {
				saved = maps.Clone(shown)
			}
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
	slices.SortStableFunc(ds, cmpDiag)
	if p.anchors == nil {
		p.anchors = map[*text.Buffer]map[string]lintAnchor{}
	}
	p.anchors[d.Buf] = ans
	d.SetDiagnostics(cur, ds)
}

// textChunker 与 lsp 内部 chunker 一致，供零分配扫描标识符尾。
type textChunker interface {
	Chunks(start, end int, fn func(string) bool)
}

// identTailBytes 统计 s 开头连续标识符字节数（字母数字下划线或非 ASCII 字节，遇到 \n 等非标识符字节即停）。
func identTailBytes(s string) int {
	k := 0
	for k < len(s) && (s[k] == '_' || s[k] >= '0' && s[k] <= '9' || s[k]|0x20 >= 'a' && s[k]|0x20 <= 'z' || s[k] >= 0x80) {
		k++
	}
	return k
}

// identScanner 复用 Chunks 回调，避免每次空范围诊断都分配闭包。
type identScanner struct {
	k  int
	fn func(string) bool
}

func newIdentScanner() *identScanner {
	sc := &identScanner{}
	sc.fn = sc.step
	return sc
}

func (sc *identScanner) step(s string) bool {
	n := identTailBytes(s)
	sc.k += n
	return n == len(s)
}

func (sc *identScanner) scan(ch textChunker, start, end int) int {
	if start >= end {
		return 0
	}
	sc.k = 0
	ch.Chunks(start, end, sc.fn)
	return sc.k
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
	ch, _ := t.(textChunker)
	var sc *identScanner
	for _, q := range ps {
		line := min(max(q.Line, 1), lines) - 1
		ls, le := t.LineStart(line), t.LineEnd(line)
		col := 0
		if q.Col > 1 {
			col = q.Col - 1
		}
		s := ls + min(col, le-ls)
		e := s
		if q.EndLine >= q.Line && q.EndLine > 0 {
			el := min(q.EndLine, lines) - 1
			els, ele := t.LineStart(el), t.LineEnd(el)
			endCol := 0
			if q.EndCol > 1 {
				endCol = q.EndCol - 1
			}
			e = els + min(endCol, ele-els)
		}
		if e <= s {
			if ch != nil {
				if sc == nil {
					sc = newIdentScanner()
				}
				e = s + sc.scan(ch, s, le)
			} else {
				e = s + identTailBytes(t.Slice(s, le))
			}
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
