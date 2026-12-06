// Package search 是跨仓库全文搜索：候选来自 git ls-files（已跟踪的加上没被忽略的未跟踪文件；不是 Git 仓库的
// 普通文件夹直接列目录），
// 每个 CPU 一个 worker，字面 / 整词 / 正则、区分大小写，包含 / 排除的 glob，可取消，
// 结果默认最多 MaxMatches 处（Query.Limit 往上加）。不是 UTF-8 的文件按编辑器认的编码解成文字再搜，位置都是解码后文字里的。不碰界面，可以在后台 goroutine 里调用；只读文件，不写任何东西。
// 正则是 Go 的 RE2；RE2 编不了、又用到反向引用 / 环视的，换 regexp2 的回溯引擎（advanced.go）。
package search

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/dlclark/regexp2/v2"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/globs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/textenc"
)

var (
	nlBytes   = []byte{'\n'}
	crlfBytes = []byte{'\r', '\n'}
	bomBytes  = []byte{0xef, 0xbb, 0xbf}
)

const (
	// MaxMatches 是一次搜索默认最多收的结果；"再读 5000"一次加这么多（Query.Limit），最多 MaxLimit。
	MaxMatches = 5000
	// MaxLimit 是 Query.Limit 最大能到多少处。
	MaxLimit = 50000
	// MaxFileSize 以上的文件不搜（Query.Big 时放到 MaxBigFileSize）。
	MaxFileSize = 2 << 20
	// MaxBigFileSize 是开着"也搜 2 MB 以上的大文件"时的上限，再大的照旧跳过。
	MaxBigFileSize = 32 << 20
	// previewBefore / previewAfter 是结果预览里匹配前后最多留的字节（压缩过的 JS 一行能有几百 KB）。
	previewBefore = 60
	previewAfter  = 200
)

// Root 是要搜的一个仓库。Files 是它的文件列表（仓库内路径，斜杠分隔）；nil 就现跑一次 git ls-files，
// Plain（不是 Git 仓库的普通文件夹）就现列一次目录（files.Walk）。Sub 不空时只搜这个目录（仓库内路径）下面的。
type Root struct {
	Name  string
	Dir   string
	Files []string
	Plain bool
	Sub   string
	// Exclude 是文件树的 files.exclude：自己列的文件和被忽略的去掉合的（Files 是文件树给的就已经去掉了）
	Exclude globs.Set
}

// Query 是一次搜索的条件。Include / Exclude 是逗号分隔的 glob：不带 / 的比文件名和每一级目录名
// （`*.go`、`node_modules`），带 / 的比仓库内路径（也可以带仓库名开头），`**` 跨目录。
// Ignored 时连被 .gitignore 忽略的文件一起搜（Git 仓库才有），Big 时 2 MB 以上、MaxBigFileSize 以下的也搜。
type Query struct {
	Text          string
	CaseSensitive bool
	WholeWord     bool
	Regexp        bool
	Include       string
	Exclude       string
	Ignored       bool
	Big           bool
	// Limit 是最多收几处，0 是 MaxMatches（"再读 5000"往上加，最多 MaxLimit）。不算进最近搜索。
	Limit int
}

// MatchCap 是按 q 最多收几处。
func (q Query) MatchCap() int {
	if q.Limit > 0 {
		return min(q.Limit, MaxLimit)
	}
	return MaxMatches
}

// MaxSize 是按 q 搜的文件最大多少字节，再大的跳过（替换时也按它）。
func (q Query) MaxSize() int64 {
	if q.Big {
		return MaxBigFileSize
	}
	return MaxFileSize
}

// Match 是一处匹配。Line、Col 从 0 起，Col 和 Span 是解码后文字里的 UTF-8 字节（= 编辑器缓冲区里的位置，
// 开头的 BOM 不算）；Span 是整个匹配（替换用它），跨行时里面的 \r\n 有 CR 个（编辑器缓冲区里没有 \r：
// 选中、在缓冲区里核对按 BufLen）。Len 是 Preview 里从 PreviewCol 起标出来的长度：一行内的匹配就是它的字节数，
// 跨行的（多行搜索、正则）预览里换行画成 ⏎。
type Match struct {
	Repo       string // 仓库名
	Root       string // 仓库根
	Path       string // 仓库内路径
	Line       int
	Col        int
	Len        int
	Span       int
	CR         int
	Preview    string
	PreviewCol int
	Enc        textenc.Encoding
}

// BufLen 是这一处在编辑器缓冲区里的长度（\r\n 只算 \n）：打开时选中它。
func (m Match) BufLen() int { return m.Span - m.CR }

// Result 是一次搜索的结果，按仓库、路径、行排好。
type Result struct {
	Matches   []Match
	Files     int  // 有匹配的文件数
	Searched  int  // 搜过的文件数
	Skipped   int  // 太大、二进制、读不了而跳过的
	Truncated bool // 到了 Query.MatchCap()，后面的没搜
	// IgnoredCut 是被忽略的文件太多（一个仓库超过 git.MaxIgnoredFiles 个），后面的没列、没搜
	IgnoredCut bool
	// TimedOut 是高级正则跑超时、当跳过的文件数（也算在 Skipped 里）
	TimedOut int
	// Advanced 是这次的正则走的 regexp2（摘要行末尾"· 高级正则"）
	Advanced bool
	Elapsed  time.Duration
	Err      error // 正则写错、ls-files 失败、被取消
}

// ErrEmpty 是没有要搜的文字。
var ErrEmpty = errors.New("没有要搜的文字")

// Search 在 roots 里搜 q。ctx 取消时尽快返回，Err 为 ctx.Err()。
func Search(ctx context.Context, roots []Root, q Query) Result {
	start := time.Now()
	res := run(ctx, roots, q)
	res.Elapsed = time.Since(start)
	return res
}

type job struct {
	root    *Root
	rootIdx int32
	path    string
}

func run(ctx context.Context, roots []Root, q Query) Result {
	var res Result
	m, err := Compile(q)
	if err != nil {
		res.Err = err
		return res
	}
	res.Advanced = m.Advanced()
	inc, err := globs.Compile(q.Include)
	if err != nil {
		res.Err = err
		return res
	}
	exc, err := globs.Compile(q.Exclude)
	if err != nil {
		res.Err = err
		return res
	}
	prefixes := make([]string, len(roots))
	if filepath.Separator == '/' {
		for i := range roots {
			dir := filepath.Clean(roots[i].Dir)
			if strings.HasSuffix(dir, "/") {
				prefixes[i] = dir
			} else {
				prefixes[i] = dir + "/"
			}
		}
	}
	var jobs []job
	for i := range roots {
		r := &roots[i]
		fail := func(err error) Result {
			res.Err = errors.New(r.Name + i18n.Colon() + err.Error())
			if ctx.Err() != nil {
				res.Err = ctx.Err()
			}
			return res
		}
		if r.Files == nil {
			if r.Plain {
				r.Files, _, _, _, err = files.Walk(ctx, r.Dir) // node_modules、点开头的目录不进
			} else {
				r.Files, err = git.LsFiles(ctx, r.Dir)
			}
			if err != nil {
				return fail(err)
			}
			r.Files, _ = r.Exclude.Matcher().Filter(r.Files)
		}
		list := r.Files
		if q.Ignored && !r.Plain {
			// 文件树的列表里没有被忽略的：另列一遍接在后面（不改 r.Files，那可能是文件树的），下面排序后去重
			ign, cut, err := git.LsFilesIgnored(ctx, r.Dir)
			if err != nil {
				return fail(err)
			}
			res.IgnoredCut = res.IgnoredCut || cut
			ign, _ = r.Exclude.Matcher().Filter(ign)
			list = append(slices.Clip(list), ign...)
		}
		first := len(jobs)
		if len(inc) == 0 && len(exc) == 0 && r.Sub == "" {
			jobs = slices.Grow(jobs, len(list))
		}
		subPrefix := ""
		if r.Sub != "" {
			subPrefix = r.Sub + "/"
		}
		ri := int32(i)
		for _, p := range list {
			if subPrefix != "" && !strings.HasPrefix(p, subPrefix) {
				continue
			}
			if (len(inc) == 0 || inc.Match(r.Name, p)) && !exc.Match(r.Name, p) {
				jobs = append(jobs, job{root: r, rootIdx: ri, path: p})
			}
		}
		// ls-files 先列未跟踪的再列已跟踪的；按路径排，结果才是按路径的顺序
		slices.SortFunc(jobs[first:], func(x, y job) int { return strings.Compare(x.path, y.path) })
		if q.Ignored {
			jobs = append(jobs[:first], slices.CompactFunc(jobs[first:], func(x, y job) bool { return x.path == y.path })...)
		}
	}

	// worker 按顺序领文件，结果放进各自的格子，最后按顺序拼起来：领出去的文件总是前面连续的一段，
	// 所以截到 want 处时留下的就是"按顺序的前 want 处"，和 worker 的快慢无关。
	found := make([][]Match, len(jobs))
	limit, want := q.MaxSize(), q.MatchCap()
	var next, total, searched, skipped, timedOut atomic.Int64
	var full atomic.Bool
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), max(1, len(jobs))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var buf []byte
			var pathBuf []byte
			var slab []Match
			for ctx.Err() == nil && !full.Load() {
				i := int(next.Add(1)) - 1
				if i >= len(jobs) {
					return
				}
				j := jobs[i]
				var abs string
				if filepath.Separator == '/' {
					pref := prefixes[j.rootIdx]
					pathBuf = append(pathBuf[:0], pref...)
					pathBuf = append(pathBuf, j.path...)
					abs = bytesString(pathBuf)
				} else {
					abs = filepath.Join(j.root.Dir, filepath.FromSlash(j.path))
				}
				data, enc, ok, skipMiss := readFileFor(abs, &buf, limit, m)
				if !ok {
					skipped.Add(1)
					continue
				}
				if skipMiss {
					searched.Add(1)
					continue
				}
				ms, err := m.fileInto(data, want+1, slab[:0], true)
				if err != nil { // 高级正则超时：当跳过
					skipped.Add(1)
					timedOut.Add(1)
					continue
				}
				searched.Add(1)
				if len(ms) == 0 {
					continue
				}
				// 切下当前文件的片段并封顶容量，剩余尾部留给下一文件继续复用，不拷贝已存进 found 的旧匹配
				slab = ms[len(ms):cap(ms)]
				ms = ms[:len(ms):len(ms)]
				for k := range ms {
					ms[k].Repo, ms[k].Root, ms[k].Path, ms[k].Enc = j.root.Name, j.root.Dir, j.path, enc
					if enc != "" {
						ms[k].Preview, ms[k].PreviewCol, ms[k].Len = validMatchPreview(ms[k].Preview, ms[k].PreviewCol, ms[k].Len)
					}
				}
				found[i] = ms
				if total.Add(int64(len(ms))) > int64(want) {
					full.Store(true)
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		res.Err = err
		return res
	}
	res.Searched, res.Skipped, res.TimedOut = int(searched.Load()), int(skipped.Load()), int(timedOut.Load())
	res.Matches = make([]Match, 0, min(int(total.Load()), want))
	for _, ms := range found {
		if len(ms) == 0 {
			continue
		}
		if room := want - len(res.Matches); len(ms) > room {
			ms = ms[:room]
			res.Truncated = true
		}
		res.Matches = append(res.Matches, ms...)
		res.Files++
		if len(res.Matches) == want {
			break
		}
	}
	if total.Load() > int64(want) {
		res.Truncated = true
	}
	return res
}

// readRaw 读入候选文件的原始字节；比 limit 大、不是普通文件、读不了时返回 false。
func readRaw(name string, buf *[]byte, limit int64) ([]byte, bool) {
	b, _, _, err := files.ReadRegularInto(name, buf, limit)
	if err != nil {
		return nil, false
	}
	return b, true
}

// sniffRaw 对非合法 UTF-8 或含 NUL 的原始字节走 textenc.Sniff。
func sniffRaw(b []byte) ([]byte, textenc.Encoding, bool) {
	// UTF-16 有 NUL，要在 IsBinary 之前认（Sniff 里先看 BOM 和奇偶位的 NUL）
	text, enc := textenc.Sniff(b)
	switch enc {
	case textenc.Binary:
		return nil, enc, false
	case textenc.Unknown:
		return b, enc, true
	}
	// 只读地借用解出来的字符串，搜完就丢
	return unsafe.Slice(unsafe.StringData(text), len(text)), enc, true
}

// decodeRaw 按 readFile 的规矩判断编码并解码：合法 UTF-8 原样返回，否则走 textenc.Sniff。
func decodeRaw(b []byte) ([]byte, textenc.Encoding, bool) {
	if !git.IsBinary(b) && utf8.Valid(b) {
		return b, "", true
	}
	return sniffRaw(b)
}

// readFile 读一个候选文件，返回要搜的文字和编码：比 limit 大、二进制、读不了（删了、是目录）的返回 false。
// 合法的 UTF-8（带不带 BOM）、前 8000 字节没有 NUL 的原样给（enc 为空，不多拷）；别的照编辑器的规矩认编码（textenc.Sniff）：
// 解成 UTF-8 的文字，认不出的（Unknown）给原来的字节（ASCII 还搜得到），二进制的跳过。
// buf 在同一个 worker 里重复用，返回的切片下次调用前有效。
func readFile(name string, buf *[]byte, limit int64) ([]byte, textenc.Encoding, bool) {
	b, ok := readRaw(name, buf, limit)
	if !ok {
		return nil, "", false
	}
	return decodeRaw(b)
}

// hasUTF16BOM 是字节以 UTF-16 LE / BE BOM 开头。
func hasUTF16BOM(b []byte) bool {
	return len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF)
}

// readFileFor 在存在纯 ASCII 预筛字面且非二进制/非 UTF-16 时，先零分配检查原始字节里是否可能命中：
// 命不中就跳过整文件 utf8.Valid、编码嗅探与正则引擎（UTF-8 / GB18030 / Big5 / Shift-JIS / EUC-KR 里 ASCII 都一一对应原字节）。
func readFileFor(name string, buf *[]byte, limit int64, m *Matcher) (data []byte, enc textenc.Encoding, ok, miss bool) {
	b, ok := readRaw(name, buf, limit)
	if !ok {
		return nil, "", false, false
	}
	if m != nil && m.hasFilePre() && !hasUTF16BOM(b) && !git.IsBinary(b) {
		if !m.hasPre(b) {
			return nil, "", true, true
		}
		if utf8.Valid(b) {
			return b, "", true, false
		}
		data, enc, ok = sniffRaw(b)
		return data, enc, ok, false
	}
	data, enc, ok = decodeRaw(b)
	return data, enc, ok, false
}

// ReadText 照搜索读文件的规矩读 name（同 readFile，自己的缓冲区）：搜索编辑器取上下文行用，行和列跟搜出来的对得上。
func ReadText(name string, limit int64) ([]byte, bool) {
	var buf []byte
	data, _, ok := readFile(name, &buf, limit)
	return data, ok
}

// FindFile 重读一个文件（name 是绝对路径）再搜一遍：搜索结果跟着磁盘变的时候用。和 Search 读文件的规矩一样
// （超过 limit 字节、二进制、读不了、高级正则超时的当没有结果），一个文件最多 MaxMatches 处；Repo、Root、Path 由调用的人填。
// buf 在一个 goroutine 里读几个文件时重复用（同 readFile）。
func (m *Matcher) FindFile(name string, limit int64, buf *[]byte) []Match {
	data, enc, ok, miss := readFileFor(name, buf, limit, m)
	if !ok || miss {
		return nil
	}
	ms, err := m.file(data, MaxMatches)
	if err != nil {
		return nil
	}
	for k := range ms {
		ms[k].Enc = enc
		if enc != "" {
			ms[k].Preview, ms[k].PreviewCol, ms[k].Len = validMatchPreview(ms[k].Preview, ms[k].PreviewCol, ms[k].Len)
		}
	}
	return ms
}

// validPreview 把预览洗成合法的 UTF-8（认不出编码的文件原样搜，坏字节换成 U+FFFD），PreviewCol 跟着挪。
func validPreview(p string, pc int) (string, int) {
	if utf8.ValidString(p) {
		return p, pc
	}
	cut := min(max(pc, 0), len(p))
	pre := strings.ToValidUTF8(p[:cut], "\uFFFD")
	return pre + strings.ToValidUTF8(p[cut:], "\uFFFD"), pc + len(pre) - cut
}

// validMatchPreview 和 validPreview 一样，同时把命中段内的非法 UTF-8 也洗干净并更新 Match.Len，
// 防止高亮切片落到 U+FFFD 多字节中间。
func validMatchPreview(p string, pc, n int) (string, int, int) {
	if utf8.ValidString(p) {
		return p, pc, n
	}
	cut0 := min(max(pc, 0), len(p))
	cut1 := min(max(cut0+n, cut0), len(p))
	pre := strings.ToValidUTF8(p[:cut0], "\uFFFD")
	mid := strings.ToValidUTF8(p[cut0:cut1], "\uFFFD")
	suf := strings.ToValidUTF8(p[cut1:], "\uFFFD")
	return pre + mid + suf, pc + len(pre) - cut0, len(mid)
}

// Matcher 是编译好的搜索条件。
type Matcher struct {
	lit          []byte         // 字面搜索：要找的字节（不区分大小写时已转成 ASCII 小写）
	fold         bool           // 字面搜索不区分大小写：零拷贝按 ASCII 折叠直接扫 data
	asciiLit     bool           // 字面搜索且 lit 全是 ASCII：无命中文件可跳过 utf8.Valid
	anchor       int            // fold 时用于 SIMD 跳扫的锚点字节下标
	anchorFold   bool           // lit[anchor] 是否为 ASCII 字母（需同时查大小写）
	re           *regexp.Regexp // 正则，或带非 ASCII 字母的不区分大小写的字面搜索
	reNeedsLeft  bool           // RE2 含 ^ / \A / \b / \B：切子串时要保留左侧 1 个字符的上下文
	reSingleLine bool           // RE2 不可能匹配 \n 且无 \A / \z 整文锚点：可按行预筛切片运行
	pre1, pre2   preLit         // 正则 / 跨行字面的必含纯 ASCII 预筛字面（至多 2 个）
	expand       bool           // 真的是正则：替换的文字按 $1 展开（re 是转义过的字面时不展开）
	whole        bool
	// adv 是 RE2 编不了的正则（反向引用、环视）：regexp2 的回溯引擎，一次匹配最多跑 advTimeout；
	// quick 是同一个表达式、超时很短，每帧给结果预览展开替换的文字，回溯爆炸的表达式卡不住界面。
	adv, quick *regexp2.Regexp
}

// Compile 检查并编译 q：空的、正则写错的报错。
func Compile(q Query) (*Matcher, error) {
	if q.Text == "" {
		return nil, ErrEmpty
	}
	m := &Matcher{whole: q.WholeWord}
	switch {
	case !q.Regexp && strings.Contains(q.Text, "\n"):
		// 多行的字面：走正则，换行配 \n 和 \r\n
		expr := strings.ReplaceAll(regexp.QuoteMeta(strings.ReplaceAll(q.Text, "\r", "")), "\n", `\r?\n`)
		if !q.CaseSensitive {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			// 非法 UTF-8 字面不能交给 regexp.Compile：退回原始字节字面匹配，避免 panic
			m.lit = []byte(q.Text)
		} else {
			m.re = re
			_, _, m.pre1, m.pre2 = analyzeRegex(expr)
		}
	case q.Regexp:
		expr := q.Text
		if !q.CaseSensitive {
			expr = "(?i)" + expr
		}
		full := "(?m)" + expr
		re, err := regexp.Compile(full)
		if err != nil && advancedSyntax(q.Text) {
			return m, m.compileAdvanced(q)
		}
		if err != nil {
			return nil, errors.New(i18n.Tf("正则写错了：%s", strings.TrimPrefix(err.Error(), "error parsing regexp: ")))
		}
		m.re, m.expand = re, true
		m.reNeedsLeft, m.reSingleLine, m.pre1, m.pre2 = analyzeRegex(full)
	case q.CaseSensitive || !hasCase(q.Text):
		m.lit = []byte(q.Text)
		m.asciiLit = isASCII(q.Text)
	case isASCII(q.Text):
		m.lit, m.fold, m.asciiLit = []byte(strings.ToLower(q.Text)), true, true
		m.anchor, m.anchorFold = pickFoldAnchor(m.lit)
	default:
		expr := "(?i)" + regexp.QuoteMeta(q.Text)
		re, err := regexp.Compile(expr)
		if err != nil {
			// 非法 UTF-8 字面查询不能交给 regexp.Compile：退回按原始字节字面匹配，避免 panic
			m.lit = []byte(q.Text)
		} else {
			m.re = re
			m.reNeedsLeft, m.reSingleLine, m.pre1, m.pre2 = analyzeRegex(expr)
		}
	}
	return m, nil
}

// letterRank 是英文字母在代码里的粗略常见度（越小越罕见，优先当跳扫锚点）。
var letterRank = [26]uint8{
	22, 9, 14, 15, 25, 11, 10, 17, 20, 3, 5, 16, 13,
	19, 21, 9, 1, 18, 19, 24, 12, 6, 11, 2, 8, 0,
}

// pickFoldAnchor 从已小写的 ASCII 字面里选最适合 bytes.IndexByte 跳扫的锚点字节：
// 优先非空格的无大小写字符（数字、标点），其次最罕见的字母。
func pickFoldAnchor(lit []byte) (idx int, fold bool) {
	bestIdx := 0
	bestScore := 255
	bestFold := true
	for i, c := range lit {
		if c < 'a' || c > 'z' {
			// 无大小写字节只需扫一次 bytes.IndexByte；空格常见，优先级略低于其它标点/数字
			sc := 0
			if c == ' ' || c == '\t' {
				sc = 1
			}
			if sc < bestScore {
				bestIdx, bestScore, bestFold = i, sc, false
				if sc == 0 {
					return bestIdx, bestFold
				}
			}
			continue
		}
		sc := 2 + int(letterRank[c-'a'])
		if sc < bestScore {
			bestIdx, bestScore, bestFold = i, sc, true
		}
	}
	return bestIdx, bestFold
}

// foldScanner 零分配地在 data 上顺序查找大小写不敏感的 ASCII 字面，记住下一次大小写锚点位置避免重复扫到文件尾。
type foldScanner struct {
	data         []byte
	lit          []byte
	anchor       int
	anchorFold   bool
	cLo, cHi     byte
	maxStart     int
	nextLo, next int // nextLo/nextHi（复用字段名 next 存大写位置）
}

func newFoldScanner(data, lit []byte, anchor int, anchorFold bool) foldScanner {
	cLo := lit[anchor]
	cHi := cLo
	if anchorFold {
		cHi = cLo - ('a' - 'A')
	}
	return foldScanner{
		data:       data,
		lit:        lit,
		anchor:     anchor,
		anchorFold: anchorFold,
		cLo:        cLo,
		cHi:        cHi,
		maxStart:   len(data) - len(lit),
		nextLo:     -1,
		next:       -1,
	}
}

// findFrom 从 off 起找下一处匹配，返回起点下标，找不到返回 -1。
func (fs *foldScanner) findFrom(off int) int {
	if off > fs.maxStart {
		return -1
	}
	a := fs.anchor
	n := len(fs.lit)
	if !fs.anchorFold {
		for off <= fs.maxStart {
			j := bytes.IndexByte(fs.data[off+a:fs.maxStart+a+1], fs.cLo)
			if j < 0 {
				return -1
			}
			pos := off + j
			if equalLit(fs.data[pos:pos+n], fs.lit, true) {
				return pos
			}
			off = pos + 1
		}
		return -1
	}
	for off <= fs.maxStart {
		if fs.nextLo < off {
			if j := bytes.IndexByte(fs.data[off+a:fs.maxStart+a+1], fs.cLo); j >= 0 {
				fs.nextLo = off + j
			} else {
				fs.nextLo = fs.maxStart + 1
			}
		}
		if fs.next < off {
			if j := bytes.IndexByte(fs.data[off+a:fs.maxStart+a+1], fs.cHi); j >= 0 {
				fs.next = off + j
			} else {
				fs.next = fs.maxStart + 1
			}
		}
		pos := min(fs.nextLo, fs.next)
		if pos > fs.maxStart {
			return -1
		}
		if equalLit(fs.data[pos:pos+n], fs.lit, true) {
			return pos
		}
		off = pos + 1
	}
	return -1
}

// hasFilePre 报告当前匹配器是否具备可直接在原始字节上预筛的纯 ASCII 字面。
func (m *Matcher) hasFilePre() bool { return m.asciiLit || !m.pre1.empty() }

// hasPre 判断原始字节 b 里是否同时出现全部预筛字面，命不中即可跳过解码和正则执行。
func (m *Matcher) hasPre(b []byte) bool {
	if bom := bomLen(b); bom > 0 {
		b = b[bom:]
	}
	if m.asciiLit {
		if !m.fold {
			return bytes.Contains(b, m.lit)
		}
		fs := newFoldScanner(b, m.lit, m.anchor, m.anchorFold)
		return fs.findFrom(0) >= 0
	}
	if !m.pre1.contains(b) {
		return false
	}
	return m.pre2.empty() || m.pre2.contains(b)
}

// file 找 data 里最多 limit 处匹配，填好行、列、预览（仓库和路径由调用方填）。只有高级正则超时会报错（errTimeout 一类）。
func (m *Matcher) file(data []byte, limit int) ([]Match, error) {
	return m.fileInto(data, limit, nil, false)
}

// fileInto 把 data 里最多 limit 处匹配追加到 dst 后面并返回更新后的切片；
// slabMode 为真时在容量不足时按 128 块申请新切片，供 worker 跨文件切段复用。
func (m *Matcher) fileInto(data []byte, limit int, dst []Match, slabMode bool) ([]Match, error) {
	// 开头的 UTF-8 BOM 不算进第一行的列，也不该干扰第 0 行的 ^、.* 等正则：先切掉再匹配。
	if bom := bomLen(data); bom > 0 {
		data = data[bom:]
	}
	out := dst
	baseLen := len(dst)
	// 当前扫到的行和它的起点；匹配按位置递增，往前数换行就行。
	line, lineStart, seen := 0, 0, 0 // lineStart 到 seen 之间没有换行：数换行从这里接着数
	var eol lineEnds
	emit := func(s, e int) bool {
		if e <= s || s < lineStart || m.whole && !wordBounded(data, s, e) {
			return true
		}
		if from := max(lineStart, min(seen, s)); from < s {
			seg := data[from:s]
			if n := bytes.Count(seg, nlBytes); n > 0 {
				line += n
				lineStart = from + bytes.LastIndexByte(seg, '\n') + 1
			}
			seen = s
		}
		lineEnd := eol.at(data, s)
		var p string
		var pc, n, cr int
		if e <= lineEnd {
			p, pc = preview(data[lineStart:lineEnd], s-lineStart, e-lineStart)
			n = e - s
		} else {
			p, pc, n = matchPreviewMulti(data, lineStart, lineEnd, s, e, &eol)
			cr = bytes.Count(data[s:e], crlfBytes)
		}
		if slabMode && len(out) == cap(out) {
			nextCap := max(len(out)*2, min(limit, 128))
			next := make([]Match, len(out), nextCap)
			copy(next, out)
			out = next
		}
		out = append(out, Match{Line: line, Col: s - lineStart, Len: n, Span: e - s, CR: cr, Preview: p, PreviewCol: pc})
		return len(out)-baseLen < limit
	}
	// emitAll 交出 locs 里的每一处，够数了返回 false
	emitAll := func(locs [][]int) bool {
		for _, loc := range locs {
			if !emit(loc[0], loc[1]) {
				return false
			}
		}
		return true
	}
	switch {
	case m.adv != nil:
		if !m.pre1.empty() && !m.hasPre(data) {
			break
		}
		src := bytesString(data)
		// regexp2 的 FindAllStringIndex 会按上限 n 立刻预分配切片，封顶在 128 避免小文件按 2*limit（10002）分配 400 KB
		firstCap := min(2*limit, 128)
		locs, err := m.adv.FindAllStringIndex(src, firstCap) // 位置是字节的
		if err != nil {
			return nil, err
		}
		if !emitAll(locs) || len(locs) < firstCap {
			break
		}
		// 前 firstCap 处不够数或被 emit 拒掉太多（全词、空匹配）：从头一处一处往后找，跳过交过的那些，够数就停（M51）
		hit, err := m.adv.FindStringMatch(src)
		for n := 0; hit != nil && err == nil; n++ {
			if n >= len(locs) {
				at, l := hit.ByteRange()
				if !emit(at, at+l) {
					break
				}
			}
			hit, err = m.adv.FindNextMatch(hit)
		}
		if err != nil {
			return nil, err
		}
	case m.re != nil && m.reSingleLine && len(m.pre1.lit) >= 2:
		// 单行 RE2 且有长度 >= 2 的必含 ASCII 预筛字面：SIMD 跳扫直接落到候选行，只在候选行上跑正则。
		var fs foldScanner
		if m.pre1.fold {
			fs = newFoldScanner(data, m.pre1.lit, m.pre1.anchor, m.pre1.anchorFold)
		}
		for off := 0; off < len(data); {
			var hit int
			if !m.pre1.fold {
				j := bytes.Index(data[off:], m.pre1.lit)
				if j < 0 {
					break
				}
				hit = off + j
			} else {
				hit = fs.findFrom(off)
				if hit < 0 {
					break
				}
			}
			ls := off
			if i := bytes.LastIndexByte(data[off:hit], '\n'); i >= 0 {
				ls = off + i + 1
			}
			le := len(data)
			if j := bytes.IndexByte(data[hit+len(m.pre1.lit):], '\n'); j >= 0 {
				le = hit + len(m.pre1.lit) + j
			}
			lineBytes := data[ls:le]
			if m.pre2.empty() || m.pre2.contains(lineBytes) {
				rem := limit - (len(out) - baseLen)
				if !m.matchLine(lineBytes, ls, rem, emit) {
					break
				}
			}
			off = le + 1
		}
	case m.re != nil:
		if !m.pre1.empty() && !m.hasPre(data) {
			break
		}
		// 先最多取 2 倍：`.` 这样的正则在 2 MB 的文件里有两百万处，全取出来光位置就上百 MB
		locs := m.re.FindAllIndex(data, 2*limit)
		if !emitAll(locs) || len(locs) < 2*limit {
			break
		}
		// 被 emit 拒掉的太多（全词模式下在标识符中间的、匹配空串的）还不够数：
		// 不用 ReplaceAllFunc（会整文件拷贝且不能提前停），按位置接着往后找并够数即停（M51）。
		last := locs[len(locs)-1]
		prevEnd := last[1]
		pos := last[1]
		if last[0] == last[1] {
			if pos >= len(data) {
				break
			}
			_, w := utf8.DecodeRune(data[pos:])
			pos += w
		}
		if !m.reNeedsLeft {
			for pos <= len(data) {
				loc := m.re.FindIndex(data[pos:])
				if loc == nil {
					break
				}
				s, e := pos+loc[0], pos+loc[1]
				if s == e && s == prevEnd {
					if pos >= len(data) {
						break
					}
					_, w := utf8.DecodeRune(data[pos:])
					pos += w
					continue
				}
				if !emit(s, e) {
					break
				}
				prevEnd = e
				if e > s {
					pos = e
				} else {
					if pos >= len(data) {
						break
					}
					_, w := utf8.DecodeRune(data[pos:])
					pos += w
				}
			}
			break
		}
		// 含 ^ / \A / \b / \B：保留 pos 左侧 1 个字符作上下文，只接收起点 >= pos 的匹配，不拷贝整文件。
		emittedCount := len(locs)
		for pos <= len(data) {
			_, prevW := utf8.DecodeLastRune(data[:pos])
			base := pos - prevW
			sub := data[base:]
			loc := m.re.FindIndex(sub)
			if loc == nil {
				break
			}
			if loc[0] < prevW {
				if loc[1] <= prevW {
					pair := m.re.FindAllIndex(sub, 2)
					if len(pair) < 2 {
						break
					}
					loc = pair[1]
				} else {
					// 极少见：回退 1 个字符后从 base 处就跨过了 pos，退回按倍增上限全量取并跳过已交的匹配。
					for capN := max(4*limit, 2*emittedCount); ; capN *= 2 {
						all := m.re.FindAllIndex(data, capN)
						if !emitAll(all[emittedCount:]) || len(all) < capN {
							break
						}
						emittedCount = len(all)
					}
					break
				}
			}
			s, e := base+loc[0], base+loc[1]
			if s == e && s == prevEnd {
				if pos >= len(data) {
					break
				}
				_, w := utf8.DecodeRune(data[pos:])
				pos += w
				continue
			}
			emittedCount++
			if !emit(s, e) {
				break
			}
			prevEnd = e
			if e > s {
				pos = e
			} else {
				if pos >= len(data) {
					break
				}
				_, w := utf8.DecodeRune(data[pos:])
				pos += w
			}
		}
	case m.fold:
		fs := newFoldScanner(data, m.lit, m.anchor, m.anchorFold)
		for off := 0; ; {
			s := fs.findFrom(off)
			if s < 0 {
				break
			}
			if !emit(s, s+len(m.lit)) {
				break
			}
			off = s + max(1, len(m.lit))
		}
	default:
		for off := 0; off <= len(data)-len(m.lit); {
			i := bytes.Index(data[off:], m.lit)
			if i < 0 {
				break
			}
			s := off + i
			if !emit(s, s+len(m.lit)) {
				break
			}
			off = s + max(1, len(m.lit))
		}
	}
	return out, nil
}

// matchLine 在已通过预筛的单行 lineBytes（在 data 中起点为 ls）上匹配 m.re 并逐处交给 emit；达到上限返回 false。
func (m *Matcher) matchLine(lineBytes []byte, ls, rem int, emit func(s, e int) bool) bool {
	loc := m.re.FindIndex(lineBytes)
	if loc == nil {
		return true
	}
	if !emit(ls+loc[0], ls+loc[1]) {
		return false
	}
	pos := loc[1]
	if pos >= len(lineBytes) || !m.pre1.contains(lineBytes[pos:]) {
		return true
	}
	if !m.reNeedsLeft {
		for pos < len(lineBytes) {
			if !m.pre1.contains(lineBytes[pos:]) {
				return true
			}
			loc = m.re.FindIndex(lineBytes[pos:])
			if loc == nil {
				return true
			}
			s, e := pos+loc[0], pos+loc[1]
			if !emit(ls+s, ls+e) {
				return false
			}
			if e <= pos {
				pos++
			} else {
				pos = e
			}
		}
		return true
	}
	// 含 ^ / \b / \B 且同一行后面还有第二个 pre1 候选：在整行上按倍增上限取，保留完整左上下文且不撑爆超长单行。
	seen := 1
	for capN := max(16, 2*rem); ; capN *= 2 {
		locs := m.re.FindAllIndex(lineBytes, capN)
		for _, l := range locs[min(seen, len(locs)):] {
			if !emit(ls+l[0], ls+l[1]) {
				return false
			}
		}
		if len(locs) < capN {
			return true
		}
		seen = len(locs)
	}
}

// lineEnds 记着上一次找的行尾：from 到 end 之间没有换行，所以这中间任何位置往后的第一个换行（没有时是 len(data)）都是 end。
// 一行很长、上面有很多处匹配时，每处找行尾不用都从匹配扫到行尾（那样是平方的）。
type lineEnds struct{ from, end int }

// at 是 data 里 i 往后第一个 \n 的位置，没有时是 len(data)。
func (c *lineEnds) at(data []byte, i int) int {
	if c.end > 0 && i >= c.from && i <= c.end {
		return c.end
	}
	end := len(data)
	if j := bytes.IndexByte(data[i:], '\n'); j >= 0 {
		end = i + j
	}
	c.from, c.end = i, end
	return end
}

// matchPreview 是 data 里 s 到 e 那一处（lineStart 是它那一行的起点）的预览、匹配在预览里的起点和标出来的长度。
// 一行内的照 preview；跨行的是第一行匹配前的那段、匹配本身（换行画成 ⏎，太长截到 previewAfter）、最后一行匹配后的那段。
func matchPreview(data []byte, lineStart, s, e int, eol *lineEnds) (p string, pc, n int) {
	lineEnd := eol.at(data, s)
	if e <= lineEnd {
		p, pc = preview(data[lineStart:lineEnd], s-lineStart, e-lineStart)
		return p, pc, e - s
	}
	return matchPreviewMulti(data, lineStart, lineEnd, s, e, eol)
}

// matchPreviewMulti 生成跨行匹配的预览。
func matchPreviewMulti(data []byte, lineStart, lineEnd, s, e int, eol *lineEnds) (p string, pc, n int) {
	head, pc := preview(data[lineStart:lineEnd], s-lineStart, lineEnd-lineStart)
	head = head[:min(pc, len(head))] // 第一行匹配后面的都是匹配
	hit := strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\t", " ").Replace(string(data[s:e]))
	if len(hit) > previewAfter {
		cut := RuneFloor(hit, previewAfter)
		return head + hit[:cut] + "…", pc, cut
	}
	lastEnd := eol.at(data, e)
	after := data[e:lastEnd]
	cut := len(after) > previewAfter
	if cut {
		after = after[:RuneFloor(after, previewAfter)]
	}
	tail := strings.TrimRight(strings.ReplaceAll(string(after), "\t", " "), " \r")
	if cut {
		tail += "…"
	}
	return head + hit + tail, pc, len(hit)
}

// preview 把一行截成预览：匹配前最多 previewBefore 字节、后面最多 previewAfter 字节（在字符边界上），
// 制表符换成空格，去掉开头的空白；返回预览和匹配在预览里的起点（单次分配）。
func preview(line []byte, s, e int) (string, int) {
	if n := len(line); n > 0 && line[n-1] == '\r' && e < n {
		line = line[:n-1] // \r\n 换行的 \r：编辑器里没有它，预览不该因为它多个"…"
	}
	from, to := RuneFloor(line, max(0, s-previewBefore)), RuneCeil(line, min(len(line), e+previewAfter))
	cutLeft := from > 0
	cutRight := to < len(line)
	for from < s && (line[from] == ' ' || line[from] == '\t') {
		from++
	}
	// 只去匹配后面的空白：匹配本身在行尾空白里（跨行正则从行尾空格起）时，去了它 pre 就越过文字末尾
	keepEnd := max(from, min(e, to))
	for to > keepEnd && (line[to-1] == ' ' || line[to-1] == '\t' || line[to-1] == '\r') {
		to--
	}
	seg := line[from:to]
	pre := s - from
	if cutLeft {
		pre += len("…")
	}
	tabIdx := bytes.IndexByte(seg, '\t')
	if !cutLeft && !cutRight && tabIdx < 0 {
		return string(seg), pre
	}
	need := len(seg)
	if cutLeft {
		need += len("…")
	}
	if cutRight {
		need += len("…")
	}
	var b strings.Builder
	b.Grow(need)
	if cutLeft {
		b.WriteString("…")
	}
	if tabIdx < 0 {
		b.Write(seg)
	} else {
		for {
			b.Write(seg[:tabIdx])
			b.WriteByte(' ')
			seg = seg[tabIdx+1:]
			tabIdx = bytes.IndexByte(seg, '\t')
			if tabIdx < 0 {
				b.Write(seg)
				break
			}
		}
	}
	if cutRight {
		b.WriteString("…")
	}
	return b.String(), pre
}

func wordBounded(data []byte, s, e int) bool {
	if s > 0 {
		r, _ := utf8.DecodeLastRune(data[:s])
		if isWord(r) {
			return false
		}
	}
	if e < len(data) {
		r, _ := utf8.DecodeRune(data[e:])
		if isWord(r) {
			return false
		}
	}
	return true
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// hasCase 是文字里有分大小写的字母（中文没有，这时区不区分大小写都一样，走最快的字面搜索）。
func hasCase(s string) bool {
	for _, r := range s {
		if unicode.ToLower(r) != unicode.ToUpper(r) {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
