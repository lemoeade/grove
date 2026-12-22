package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是读历史（git log，只读）：翻页、按信息 / 作者 / 哈希 / 时间 / 路径找、文件历史。

// Commit 是历史里的一次提交。
type Commit struct {
	Hash, Short string
	Parents     []string
	Author      string
	Email       string
	Date        time.Time
	Refs        []string // 指向它的分支 / 标签，HEAD -> 的那个在最前
	Subject     string
	Body        string
	Agent       string // 正文的 Co-Authored-By: trailer 认出的编码 agent（AgentOf），不是为空

	committed time.Time // 提交者时间：git 的 --since / --until 和次序按它，变基过的比 Date（作者时间）晚
}

const LogPage = 200

// LogQuery 是读历史时的筛选。零值是 HEAD 往前的全部。
type LogQuery struct {
	All    bool   // 所有分支：本地、远程分支和标签（不含贮藏），否则只 HEAD
	Rev    string // 从这个提交往前读（工作树的 HEAD），代替 HEAD 和 All
	Search string // 提交信息或作者里有它（不分大小写、不当正则），或是某个提交哈希的开头
	Path   string // 只看动过这个文件或目录的提交（仓库内路径）
	Follow bool   // Path 是文件：跟着重命名往前找（git log --follow）

	// 历史搜索框的查询语法拆出来的别的条件，和 Search 是"且"
	Regex   bool      // Search 是正则（git log -E）：信息或作者里匹配，不再认哈希开头
	Authors []string  // 作者名或邮箱里有其中一个（不分大小写、不当正则）；有它时 Search 不再按作者找
	After   time.Time // 提交时间在这之后（含），零值不限
	Before  time.Time // 提交时间在这之前，零值不限
	Paths   []string  // 动过其中任一个文件或目录（仓库内路径）；有 Path（文件历史）时不算
	Agent   bool      // 只要正文里有 Co-Authored-By: 某个编码 agent 的（agentGrep，比 AgentOf 松）：读到的还要看 Commit.Agent
}

// Narrowed 是这次读只要一部分提交（有搜索词或别的条件），提交图没意义；Path（文件历史）另算。
func (q LogQuery) Narrowed() bool {
	return q.Search != "" || q.Agent || len(q.Authors) > 0 || !q.After.IsZero() || !q.Before.IsZero() || q.Path == "" && len(q.Paths) > 0
}

// patterns 是 git log 的 --grep / --author 按什么认：一条命令只能一种。搜索词是正则、或要认 agent 的 trailer 时是 -E，
// 这时别的字面的词先转义（lit）。
func (q LogQuery) patterns() (mode string, lit func(s string) string) {
	if q.Agent || q.Regex && q.Search != "" {
		return "-E", regexp.QuoteMeta
	}
	return "-F", func(s string) string { return s }
}

// filterArgs 是 Search 以外的条件给 git log 的参数：作者、agent（都带 patterns 和 -i）、时间。路径在 logRun 里接在 -- 后面。
func (q LogQuery) filterArgs() []string {
	var args []string
	mode, lit := q.patterns()
	for _, a := range q.Authors {
		args = append(args, "--author="+lit(a))
	}
	if q.Agent { // --all-match：和 Search 的 --grep 是"且"
		args = append(args, "--grep="+agentGrep(), "--all-match")
	}
	if len(args) > 0 {
		args = append(args, mode, "-i")
	}
	if !q.After.IsZero() {
		args = append(args, "--since=@"+strconv.FormatInt(q.After.Unix(), 10))
	}
	if !q.Before.IsZero() {
		// --until 是"不晚于"，before 要的是"早于"
		args = append(args, "--until=@"+strconv.FormatInt(q.Before.Unix()-1, 10))
	}
	return args
}

// matchLocal 是这个提交满足 q 的条件（文件历史跟着重命名时在这边筛）；正则按 Go 的语法。
func (q LogQuery) matchLocal(c Commit, re *regexp.Regexp) bool {
	if len(q.Authors) > 0 && !slices.ContainsFunc(q.Authors, func(a string) bool {
		return containsFold(c.Author, a) || containsFold(c.Email, a)
	}) {
		return false
	}
	if q.Agent && c.Agent == "" {
		return false
	}
	if !q.After.IsZero() && c.committed.Before(q.After) || !q.Before.IsZero() && !c.committed.Before(q.Before) {
		return false
	}
	switch {
	case q.Search == "":
		return true
	case re != nil:
		return re.MatchString(c.Subject) || re.MatchString(c.Body) || len(q.Authors) == 0 && (re.MatchString(c.Author) || re.MatchString(c.Email))
	case len(q.Authors) > 0:
		return containsFold(c.Subject, q.Search) || containsFold(c.Body, q.Search) || c.hasHashPrefix(q.Search)
	}
	return c.Matches(q.Search)
}

// BadDate 是 ResolveDate 认不出的日期。
var BadDate = errors.New("bad date")

// ResolveDate 把历史搜索里写的日期换成时间：yyyy-mm-dd hh:mm:ss（本地时间）自己认，别的（2 weeks ago、yesterday）
// 交给 git（rev-parse --since，只读，要在仓库里跑）。git 认不出的一律当"现在"，所以得到"现在"又不是 now / today 时算认不出。
func ResolveDate(ctx context.Context, root, s string) (time.Time, error) {
	if t, err := time.ParseInLocation(time.DateTime, s, time.Local); err == nil {
		return t, nil
	}
	before := time.Now().Unix()
	out, err := RunCtx(ctx, root, "rev-parse", "--since="+s)
	if err != nil {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(string(out)), "--max-age="), 10, 64)
	if err != nil {
		return time.Time{}, BadDate
	}
	if l := strings.ToLower(strings.TrimSpace(s)); n >= before && l != "now" && l != "today" {
		return time.Time{}, BadDate
	}
	return time.Unix(n, 0), nil
}

// logFormat 是 Log 读的字段，用 \x1f 隔开、每条以 NUL 结尾（-z）。
const logFormat = "--format=%H%x1f%h%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%ct%x1f%D%x1f%s%x1f%b"

// MaxFollowSearch 是文件历史（跟着重命名）里搜索时最多读的提交数。
const MaxFollowSearch = 5000

// RevHash 是 rev 指的提交的完整哈希（只读的 rev-parse），没有（还没有提交、分支没了）是空的。
func RevHash(ctx context.Context, root, rev string) string {
	out, err := RunCtx(ctx, root, "rev-parse", "-q", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Log 读历史，从第 skip 条起最多 n 条；仓库还没有提交时返回空。有 Search 时见 searchLog，别的条件（作者、时间、路径）
// 每一趟都带上。没有 Search 时按 --date-order：父提交一定排在它所有的子提交后面（提交图要），别的照样按提交时间。
func Log(ctx context.Context, root string, skip, n int, q LogQuery) ([]Commit, error) {
	var cs []Commit
	var err error
	switch {
	case q.Follow && q.Path != "" && q.Narrowed():
		cs, err = followLog(ctx, root, q)
	case q.Search != "":
		cs, err = searchLog(ctx, root, skip+n, q)
	case q.Follow && q.Path != "": // --follow 时 --skip 数的是走过的提交，不是动过这个文件的：会和前一页重复
		cs, err = logRun(ctx, root, q, "", append(q.filterArgs(), "--date-order", "-n", strconv.Itoa(skip+n))...)
	default:
		return logRun(ctx, root, q, "", append(q.filterArgs(), "--date-order", "--skip="+strconv.Itoa(skip), "-n", strconv.Itoa(n))...)
	}
	if err != nil || skip >= len(cs) {
		return nil, err
	}
	return cs[skip:min(len(cs), skip+n)], nil
}

// LogOrder 是一段历史里提交的先后（只有哈希），翻页用：--date-order 要走一遍整个历史才排得出来，每页都 --skip 着读的话，
// 翻了几页就走几遍（3 万个提交的仓库每页几百毫秒）。建好之后不改。
type LogOrder struct {
	skip int    // hashes 里第一个是历史的第几条
	out  []byte // git 的输出：一个个哈希，一样长，后面各带一个 NUL
	size int    // 一个哈希连 NUL 的长度
	end  bool   // 后面没有了
}

// logOrderMax 是 LogOrder 一次最多列几个：翻一百页，占 800 KB。
const logOrderMax = 100 * LogPage

// page 是从第 skip 条起最多 n 个哈希，一行一个；ok 为假是这一段没列过。
func (o *LogOrder) page(skip, n int) (hashes []byte, ok bool) {
	if o == nil || skip < o.skip {
		return nil, false
	}
	from, to := (skip-o.skip)*o.size, (skip-o.skip+n)*o.size
	if to > len(o.out) && !o.end {
		return nil, false
	}
	return bytes.ReplaceAll(o.out[min(from, len(o.out)):min(to, len(o.out))], []byte{0}, []byte{'\n'}), true
}

// LogNext 同 Log，接着往后翻时用：按 o（上一次 LogNext 交回来的，第一次是 nil）里列好的先后取这一页，没列过这一段才走一遍
// 历史，列好的交回来给下一页。按信息找的、跟着重命名筛的没有现成的先后，同 Log。
func LogNext(ctx context.Context, root string, skip, n int, q LogQuery, o *LogOrder) ([]Commit, *LogOrder, error) {
	if q.Search != "" || q.Follow && q.Path != "" && q.Narrowed() {
		cs, err := Log(ctx, root, skip, n, q)
		return cs, nil, err
	}
	hashes, ok := o.page(skip, n)
	if !ok {
		o = &LogOrder{skip: skip}
		if q.Follow { // 同 Log：不能用 --skip
			o.skip = 0
		}
		most := skip - o.skip + max(n, logOrderMax)
		var err error
		if o.out, err = logOut(ctx, root, q, "", "--format=%H", append(q.filterArgs(), "--date-order", "--skip="+strconv.Itoa(o.skip), "-n", strconv.Itoa(most))...); err != nil {
			return nil, nil, err
		}
		o.size = bytes.IndexByte(o.out, 0) + 1
		o.end = len(o.out) < most*o.size || o.size == 0
		hashes, _ = o.page(skip, n)
	}
	if len(hashes) == 0 {
		return nil, o, nil
	}
	var out bytes.Buffer
	if err := runPipe(ctx, root, hashes, &out, "log", "-z", logFormat, "--no-walk=unsorted", "--stdin"); err != nil {
		return nil, nil, err
	}
	return parseLog(out.Bytes()), o, nil
}

// followLog 是文件历史（跟着重命名）里符合 q 的提交。--follow 和 --grep / --author 一起用时，git 先按信息筛掉了改名的
// 那个提交，就跟不到改名前：读这个文件的整段历史（最多 MaxFollowSearch 条）在这边筛。
func followLog(ctx context.Context, root string, q LogQuery) ([]Commit, error) {
	var re *regexp.Regexp
	if q.Regex && q.Search != "" {
		var err error
		if re, err = regexp.Compile("(?i)" + q.Search); err != nil {
			return nil, err
		}
	}
	whole := LogQuery{Rev: q.Rev, All: q.All, Path: q.Path, Follow: true}
	cs, err := logRun(ctx, root, whole, "", "-n", strconv.Itoa(MaxFollowSearch))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(cs, func(c Commit) bool { return !q.matchLocal(c, re) }), nil
}

// searchLog 是按信息找、按作者找和哈希对得上的那个合在一起（mergeLogs），各取前 n 条（再合，分页照样对）。
// 三条 git log 一起跑：提交多的仓库里每条都要把历史走一遍。
func searchLog(ctx context.Context, root string, n int, q LogQuery) ([]Commit, error) {
	filter := q.filterArgs()
	mode, lit := q.patterns()
	pat := q.Search
	if !q.Regex {
		pat = lit(pat)
	}
	find := func(by string) ([]Commit, error) {
		return logRun(ctx, root, q, "", append([]string{"-n", strconv.Itoa(n), "-i", mode, by + pat}, filter...)...)
	}
	var byMsg, byAuthor, byHash []Commit
	var errMsg, errAuthor error
	var wg sync.WaitGroup
	wg.Go(func() { byMsg, errMsg = find("--grep=") })
	if len(q.Authors) == 0 {
		wg.Go(func() { byAuthor, errAuthor = find("--author=") })
	}
	if !q.Regex && isHashPrefix(q.Search) {
		wg.Go(func() {
			if h := RevHash(ctx, root, q.Search); h != "" {
				// --no-walk：只看这一个提交，别的条件照样筛它；读不了就当没有
				byHash, _ = logRun(ctx, root, LogQuery{Path: q.Path, Paths: q.Paths}, h, append([]string{"--no-walk"}, filter...)...)
			}
		})
	}
	wg.Wait()
	if err := cmp.Or(errMsg, errAuthor); err != nil {
		return nil, err
	}
	return mergeLogs(byMsg, byAuthor, byHash), nil
}

// mergeLogs 把几条 git log 合成一条，重复的只要一个：每次取开头里最新的那个，各条自己的次序不动。
// 不整个排：git 按提交者时间给前几条，子提交又总在父提交前面，换个次序排的话多读一页前面几条就变了，翻页时有的重复、有的漏掉。
func mergeLogs(logs ...[]Commit) []Commit {
	var all []Commit
	seen := map[string]bool{}
	for {
		next := -1
		for i, l := range logs {
			if len(l) > 0 && (next < 0 || l[0].committed.After(logs[next][0].committed)) {
				next = i
			}
		}
		if next < 0 {
			return all
		}
		c := logs[next][0]
		logs[next] = logs[next][1:]
		if !seen[c.Hash] {
			seen[c.Hash] = true
			all = append(all, c)
		}
	}
}

// Matches 是提交信息、作者名或邮箱里有 s（不分大小写），或哈希以 s 开头：和 Log 的 Search 一样。
func (c Commit) Matches(s string) bool {
	return containsFold(c.Subject, s) || containsFold(c.Body, s) || containsFold(c.Author, s) || containsFold(c.Email, s) ||
		c.hasHashPrefix(s)
}

func (c Commit) hasHashPrefix(s string) bool {
	return isHashPrefix(s) && strings.HasPrefix(c.Hash, strings.ToLower(s))
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// isHashPrefix 是 s 看着像提交哈希的开头（4 到 64 位十六进制：SHA-1 的 40 位，SHA-256 的 64 位）。
func isHashPrefix(s string) bool {
	return len(s) >= 4 && len(s) <= 64 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F')
	})
}

// logRun 跑一次 git log 并解析：从 rev 往前读，rev 空时按 q 从 HEAD 或所有分支读；extra 是别的参数。
func logRun(ctx context.Context, root string, q LogQuery, rev string, extra ...string) ([]Commit, error) {
	out, err := logOut(ctx, root, q, rev, logFormat, extra...)
	return parseLog(out), err
}

// logOut 是 logRun 跑的那条 git log 的输出（字段按 format）；仓库还没有提交时是空的。
func logOut(ctx context.Context, root string, q LogQuery, rev, format string, extra ...string) ([]byte, error) {
	out, err := RunCtx(ctx, root, logArgs(q, rev, format, extra...)...)
	if err != nil {
		for _, s := range []string{"does not have any commits", "bad revision 'HEAD'", "unknown revision"} {
			if strings.Contains(err.Error(), s) {
				return nil, nil
			}
		}
		return nil, err
	}
	return out, nil
}

func logArgs(q LogQuery, rev, format string, extra ...string) []string {
	args := append([]string{"log", "-z", format}, extra...)
	if q.Follow && q.Path != "" {
		args = append(args, "--follow")
	}
	switch {
	case rev != "":
		args = append(args, "--end-of-options", rev)
	case q.Rev != "":
		args = append(args, "--end-of-options", q.Rev)
	case q.All:
		args = append(args, "--branches", "--remotes", "--tags", "HEAD")
	default:
		args = append(args, "HEAD")
	}
	args = append(args, "--")
	if q.Path != "" { // 点的那个文件或目录，按字面找；Paths 是搜索框里写的，* 照样能用
		return append(append([]string{"--literal-pathspecs"}, args...), q.Path)
	}
	return append(args, q.Paths...)
}

// timeFormat 是 parseTimes 认的那种 git log -z：哈希和提交者时间。
const timeFormat = "--format=%H %ct"

func parseTimes(out []byte) map[string]time.Time {
	ts := map[string]time.Time{}
	for _, rec := range splitZ(out) {
		h, sec, _ := strings.Cut(strings.TrimSpace(rec), " ")
		if t := unixTime(sec); !t.IsZero() {
			ts[h] = t
		}
	}
	return ts
}

// parseLog 解析按 logFormat 输出的 git log -z。
func parseLog(out []byte) []Commit {
	cs := make([]Commit, 0, bytes.Count(out, []byte{0}))
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		f := strings.SplitN(string(rec), "\x1f", 10) // 正文是最后一个，里面可以有 \x1f
		if len(f) < 10 || f[0] == "" {
			continue
		}
		c := Commit{Hash: f[0], Short: f[1], Author: f[3], Email: f[4], Date: unixTime(f[5]), committed: unixTime(f[6]),
			Refs: parseRefNames(f[7]), Subject: f[8], Body: strings.TrimSpace(f[9])}
		if f[2] != "" {
			c.Parents = strings.Fields(f[2])
		}
		c.Agent = AgentOf(c.Body)
		cs = append(cs, c)
	}
	return cs
}

// parseRefNames 拆 %D（"HEAD -> main, tag: v1, origin/main"）：HEAD 指着的那个放最前。HEAD 本身、origin/HEAD
// （只是远程默认分支的别名，和 origin/main 重复）不要。
func parseRefNames(s string) []string {
	var refs []string
	for ref := range strings.SplitSeq(s, ", ") {
		ref = strings.TrimSpace(ref)
		if name, ok := strings.CutPrefix(ref, "HEAD -> "); ok {
			refs = slices.Insert(refs, 0, name)
		} else if ref != "" && ref != "HEAD" && !strings.HasSuffix(ref, "/HEAD") {
			refs = append(refs, ref)
		}
	}
	return refs
}

// unixTime 是 git 写的 Unix 秒数，认不出时为零值。
func unixTime(s string) time.Time {
	sec, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

// Ago 是中文的相对时间，如 "3 天前"。
func Ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return i18n.T("刚刚")
	case d < time.Hour:
		return i18n.Tn("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return i18n.Tn("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return i18n.Tn("%d 天前", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return i18n.Tn("%d 个月前", int(d.Hours()/24/30))
	default:
		return i18n.Tn("%d 年前", int(d.Hours()/24/365))
	}
}

// AgoAt 是具体的时间再加多久前："2026-12-07 14:03（3 小时前）"（本地时区）；零值为空。
func AgoAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04") + i18n.Paren(Ago(t))
}

// Short 是提交哈希的前 7 位。
func Short(hash string) string { return hash[:min(7, len(hash))] }
