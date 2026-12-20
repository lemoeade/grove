// Package search 是跨仓库全文搜索：候选来自 git ls-files（已跟踪的加上没被忽略的未跟踪文件；不是 Git 仓库的
// 普通文件夹直接列目录），
// 每个 CPU 一个 worker，字面 / 整词 / 正则、区分大小写，包含 / 排除的 glob，可取消，
// 结果默认最多 MaxMatches 处（Query.Limit 往上加）。不是 UTF-8 的文件按编辑器认的编码解成文字再搜，位置都是解码后文字里的。不碰界面，可以在后台 goroutine 里调用；只读文件，不写任何东西。
// 正则是 Go 的 RE2；RE2 编不了、又用到反向引用 / 环视的，换 regexp2 的回溯引擎（advanced.go）。
package search

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/globs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/textenc"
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

// Filter 编译 q 的包含 / 排除，返回的函数是按它们搜不搜仓库 repo 里的 path。
func (q Query) Filter() (func(repo, path string) bool, error) {
	inc, err := globs.Compile(q.Include)
	if err != nil {
		return nil, err
	}
	exc, err := globs.Compile(q.Exclude)
	if err != nil {
		return nil, err
	}
	in, out := inc.Finder(), exc.Finder() // 记着每个目录合不合：整份文件列表都要过一遍
	return func(repo, path string) bool {
		return (len(inc) == 0 || in.Match(repo, path)) && !out.Match(repo, path)
	}, nil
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

// job 是一个要搜的文件：root 仓库里的 path。
type job struct {
	root *Root
	path string
}

func run(ctx context.Context, roots []Root, q Query) Result {
	m, err := Compile(q)
	if err != nil {
		return Result{Err: err}
	}
	res := Result{Advanced: m.Advanced()}
	jobs, cut, err := candidates(ctx, roots, q)
	res.IgnoredCut = cut
	if err == nil {
		m.scan(ctx, jobs, q, &res)
		err = ctx.Err()
	}
	if err != nil {
		res.Matches, res.Err = nil, err
	}
	return res
}

// candidates 是按 q 要搜的文件，按仓库、路径排好；cut 是被忽略的文件太多、没列全。
func candidates(ctx context.Context, roots []Root, q Query) (jobs []job, cut bool, err error) {
	wants, err := q.Filter()
	if err != nil {
		return nil, false, err
	}
	for i := range roots {
		r := &roots[i]
		list, c, err := r.list(ctx, q.Ignored)
		if err != nil {
			if ctx.Err() != nil {
				return nil, cut, ctx.Err()
			}
			return nil, cut, errors.New(r.Name + i18n.Colon() + err.Error())
		}
		cut = cut || c
		first := len(jobs)
		for _, p := range list {
			if r.Sub != "" && !strings.HasPrefix(p, r.Sub+"/") {
				continue
			}
			if wants(r.Name, p) {
				jobs = append(jobs, job{r, p})
			}
		}
		// ls-files 先列未跟踪的再列已跟踪的；按路径排，结果才是按路径的顺序
		slices.SortFunc(jobs[first:], func(x, y job) int { return strings.Compare(x.path, y.path) })
		if q.Ignored { // 被忽略的另列了一遍，可能重复
			jobs = append(jobs[:first], slices.CompactFunc(jobs[first:], func(x, y job) bool { return x.path == y.path })...)
		}
	}
	return jobs, cut, nil
}

// list 是仓库里的文件：r.Files，没有就现列；ignored 时连被忽略的一起（接在后面，可能重复），太多没列全时 cut 为真。
func (r *Root) list(ctx context.Context, ignored bool) (list []string, cut bool, err error) {
	list = r.Files
	if list == nil {
		if r.Plain {
			list, _, _, _, err = files.Walk(ctx, r.Dir) // node_modules、点开头的目录不进
		} else {
			list, err = git.LsFiles(ctx, r.Dir)
		}
		if err != nil {
			return nil, false, err
		}
		list, _ = r.Exclude.Matcher().Filter(list)
	}
	if !ignored || r.Plain {
		return list, false, nil
	}
	ign, cut, err := git.LsFilesIgnored(ctx, r.Dir)
	if err != nil {
		return nil, false, err
	}
	ign, _ = r.Exclude.Matcher().Filter(ign)
	return append(slices.Clip(list), ign...), cut, nil // Clip：r.Files 可能是文件树的，不能接在它后面改
}

// scan 每个 CPU 一个 worker 搜 jobs，结果放进 res。worker 按顺序领文件，结果放进各自的格子，最后按顺序拼起来：
// 领出去的文件总是前面连续的一段，所以截到 want 处时留下的就是"按顺序的前 want 处"，和 worker 的快慢无关。
func (m *Matcher) scan(ctx context.Context, jobs []job, q Query, res *Result) {
	found := make([][]Match, len(jobs))
	want := q.MatchCap()
	var next, total, searched, skipped, timedOut atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(jobs)) {
		wg.Go(func() {
			var buf []byte
			for ctx.Err() == nil && total.Load() <= int64(want) { // 多收一处才知道后面还有没有
				i := int(next.Add(1)) - 1
				if i >= len(jobs) {
					return
				}
				j := jobs[i]
				ms, err := m.searchFile(filepath.Join(j.root.Dir, filepath.FromSlash(j.path)), q.MaxSize(), want+1, &buf)
				if err != nil {
					skipped.Add(1)
					if err != errSkipped {
						timedOut.Add(1)
					}
					continue
				}
				searched.Add(1)
				for k := range ms {
					ms[k].Repo, ms[k].Root, ms[k].Path = j.root.Name, j.root.Dir, j.path
				}
				found[i] = ms
				total.Add(int64(len(ms)))
			}
		})
	}
	wg.Wait()
	res.Searched, res.Skipped, res.TimedOut = int(searched.Load()), int(skipped.Load()), int(timedOut.Load())
	res.Truncated = total.Load() > int64(want)
	res.Matches = make([]Match, 0, min(int(total.Load()), want))
	for _, ms := range found {
		if len(ms) == 0 {
			continue
		}
		res.Files++
		res.Matches = append(res.Matches, ms[:min(len(ms), want-len(res.Matches))]...)
		if len(res.Matches) == want {
			break
		}
	}
}

// errSkipped 是文件太大、二进制、读不了，没有搜。
var errSkipped = errors.New("skipped")

// searchFile 读文件 name（绝对路径，最大 size 字节）搜一遍，最多 limit 处，Repo、Root、Path 由调用的人填。
// 没搜的报 errSkipped，高级正则超时的报 regexp2 的错。buf 在同一个 goroutine 里重复用。
func (m *Matcher) searchFile(name string, size int64, limit int, buf *[]byte) ([]Match, error) {
	data, enc, ok := readText(name, buf, size)
	if !ok {
		return nil, errSkipped
	}
	ms, err := m.file(data, limit)
	if enc != "" {
		for k := range ms {
			ms[k].Enc = enc
			ms[k].toValidUTF8()
		}
	}
	return ms, err
}

// FindFile 重读一个文件再搜一遍（同 searchFile，一个文件最多 MaxMatches 处）：搜索结果跟着磁盘变的时候用。
// 没搜的、超时的当没有结果。
func (m *Matcher) FindFile(name string, size int64, buf *[]byte) []Match {
	ms, _ := m.searchFile(name, size, MaxMatches, buf)
	return ms
}

// readText 读一个候选文件，返回要搜的文字和编码：比 limit 大、二进制、读不了（删了、是目录、管道）的返回 false。
// 合法的 UTF-8（带不带 BOM）、前 8000 字节没有 NUL 的原样给（enc 为空，不多拷）；别的照编辑器的规矩认编码（textenc.Sniff）：
// 解成 UTF-8 的文字，认不出的（Unknown）给原来的字节（ASCII 还搜得到），二进制的跳过。
// buf 在同一个 worker 里重复用，返回的切片下次调用前有效。
func readText(name string, buf *[]byte, limit int64) ([]byte, textenc.Encoding, bool) {
	b, _, err := files.ReadRegularInto(name, buf, limit)
	if err != nil {
		return nil, "", false
	}
	if !textenc.IsBinary(b) && utf8.Valid(b) {
		return b, "", true
	}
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

// toValidUTF8 把预览洗成合法的 UTF-8（认不出编码的文件原样搜，坏字节换成 U+FFFD），PreviewCol、Len 跟着挪：
// 匹配里面也可能有坏字节。
func (m *Match) toValidUTF8() {
	p := m.Preview
	if utf8.ValidString(p) {
		return
	}
	s := min(max(m.PreviewCol, 0), len(p))
	e := min(s+m.Len, len(p))
	valid := func(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }
	pre, hit := valid(p[:s]), valid(p[s:e])
	m.Preview, m.PreviewCol, m.Len = pre+hit+valid(p[e:]), len(pre), len(hit)
}
