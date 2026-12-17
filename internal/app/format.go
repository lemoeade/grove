package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
)

// 外部格式化：格式化文档（⇧⌥F、编辑器右键、命令面板）和保存时格式化（设置"格式化"页）都是把缓冲区的
// UTF-8 文字喂给一条命令（stdin → stdout），输出和原文按行比，只把改了的地方一步套上（docs.LineEdits，收窄到不同的那几个字，一步撤销），
// 光标、折叠、滚动留着。命令在 login shell 里跑（Shell 设置或 $SHELL，-lc），Homebrew 那些装的工具就在 PATH 上；
// 工作目录是仓库根（仓库外的文件：文件所在的目录），FormatTimeout 超时。跑的时候文字又改了就不套。
// 不自带格式化器：命令都是外部的，没装就提示装上或在设置里改。设置里某种语言填 "lsp"（FormatLSP）时改问语言服务器
// （lspFormat）：服务器没开、没就绪、不支持、超时都不格式化、说原因，不悄悄退回外部命令。

// DefaultFormatters 是有内置默认命令的语言，key 是 editor.Language.Name；{file} 换成文件的绝对路径（shellrun.Quote 过）。
var DefaultFormatters = map[string]string{
	"Go":         "gofmt",
	"Rust":       "rustfmt --edition 2021",
	"Python":     "ruff format - || black -q -",
	"JavaScript": prettier,
	"TypeScript": prettier,
	"JSON":       prettier,
	"CSS":        prettier,
	"HTML":       prettier,
	"Vue":        prettier,
	"YAML":       prettier,
	"Markdown":   prettier,
	"C":          clangFormat,
	"C++":        clangFormat,
	"Shell":      "shfmt",
	"Swift":      "swift-format",
	"Zig":        "zig fmt --stdin",
	"Lua":        "stylua -",
}

const (
	prettier    = "prettier --stdin-filepath {file}"
	clangFormat = "clang-format --assume-filename={file}"
)

// FormatterLangs 是设置里格式化表先列出来的语言（都有内置默认），按这个顺序；设置里加过的别的语言排在后面。
var FormatterLangs = []string{"Go", "Rust", "Python", "JavaScript", "TypeScript", "JSON", "CSS", "HTML", "Vue", "YAML", "Markdown",
	"C", "C++", "Shell", "Swift", "Zig", "Lua"}

// FormatOff 是设置里"这种语言不格式化"的写法（检查命令也用它关掉）。
const FormatOff = shellrun.Off

// FormatLSP 是设置里"这种语言让语言服务器格式化"的写法（textDocument/formatting，不跑命令）。
const FormatLSP = "lsp"

// FormatterOf 是语言 lang 现在的格式化命令（设置里改过的，没改是内置默认；{file} 还没换）；"" 为没有或关掉了。
func (lm LSPMod) FormatterOf(lang string) string {
	cmd := strings.TrimSpace(lm.a.W.Shared.Settings.Formatters[lang])
	if cmd == "" {
		cmd = DefaultFormatters[lang]
	}
	if cmd == FormatOff {
		return ""
	}
	return cmd
}

// ExtraFormatterLangs 是设置里另加了一行的语言（不在 FormatterLangs 里），按名字排。
func (lm LSPMod) ExtraFormatterLangs() []string {
	var out []string
	for l := range lm.a.W.Shared.Settings.Formatters {
		if !slices.Contains(FormatterLangs, l) {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// CanFormat 是 d 能不能格式化：读完了的可编辑文件，不是大文件。有没有命令另说（formatCommand）。
func CanFormat(d *docs.Doc) bool {
	return d != nil && d.IsFile() && d.Buf != nil && !d.Loading && d.Editable() && !d.Big
}

// formatCommand 是给 d 跑的命令（{file} 已换好）；没有时 cmd 为空、why 是为什么。
func (lm LSPMod) formatCommand(d *docs.Doc) (cmd, why string) {
	name := formatLang(d)
	switch strings.TrimSpace(lm.a.W.Shared.Settings.Formatters[name]) {
	case FormatLSP: // 不当命令跑（formatDoc 先分走了，这里兜底）
		return "", i18n.Tf("%s 设成了用语言服务器格式化", name)
	case FormatOff:
		return "", i18n.Tf("%s 的格式化在设置里关掉了", name)
	}
	if cmd = lm.FormatterOf(name); cmd == "" {
		return "", i18n.Tf("没有 %s 的格式化命令（设置里加）", name)
	}
	return strings.ReplaceAll(cmd, "{file}", shellrun.QuoteFor(lm.shell(), d.Abs)), ""
}

// formatLang 是 d 的语言在格式化设置里的名字（没有语言的是“纯文本”）。
func formatLang(d *docs.Doc) string {
	if n := d.Buf.LanguageName(); n != "" {
		return n
	}
	return i18n.T("纯文本")
}

// formatOutcome 是一次格式化的结果。
type formatOutcome int

const (
	formatNone    formatOutcome = iota // 没有命令，没跑
	formatGone                         // 跑完时标签已经关了：什么都不做
	formatFailed                       // 命令失败、超时、没找到
	formatStale                        // 跑的时候文字又改了，没套
	formatSame                         // 已经是格式好的
	formatApplied                      // 套上了
)

// formatDoc 在后台格式化 d，回到主线程时文字没再改就套上，然后 then(结果, 给人看的话)（主线程上调）。
func (lm LSPMod) formatDoc(d *docs.Doc, then func(res formatOutcome, msg string)) {
	if name := formatLang(d); strings.TrimSpace(lm.a.W.Shared.Settings.Formatters[name]) == FormatLSP {
		lm.lspFormat(d, name, then)
		return
	}
	cmd, why := lm.formatCommand(d)
	if cmd == "" {
		then(formatNone, why)
		return
	}
	FormatOf(d).Running = true
	buf, ver, text := d.Buf, d.Buf.Version(), d.Buf.String()
	dir := d.Root
	if dir == "" {
		dir = filepath.Dir(d.Abs)
	}
	r := lm.a.RepoFor(d.Root)
	ctx := context.Background()
	if r != nil {
		ctx = r.Ctx()
	}
	shell, title := lm.shell(), i18n.Tf("格式化 %s", d.Title)
	timeout := lm.a.W.Proc.FormatTimeout // 包级开关在主线程上读好（测试会改它，后台 goroutine 不碰）
	// 不挂仓库的 scope：apply 总要跑（清 Formatting、调 then），仓库移除了 runFormatter 自己按 ctx 停下报出来，和原来一样
	core.Go(keepScope(lm.a), func(context.Context) (formatRun, error) {
		out, msg, detail := runFormatter(ctx, shell, dir, cmd, text, timeout)
		return formatRun{out, msg, detail}, nil
	}, func(res formatRun, _ error) {
		out, msg, detail := res.out, res.msg, res.detail
		FormatOf(d).Running = false
		switch {
		case !lm.edFiles().live(d):
			then(formatGone, "")
		case msg != "":
			lm.a.Log(r, title+" · $ "+cmd, detail, true)
			then(formatFailed, msg)
		case d.Buf != buf || buf.Version() != ver:
			then(formatStale, i18n.T("文件改了，没套用格式化"))
		case out == text:
			then(formatSame, i18n.T("已经是格式好的"))
		default:
			buf.Edit(docs.LineEdits(text, out)...)
			then(formatApplied, "")
		}
	})
}

// formatRun 是后台跑完格式化命令的结果（runFormatter 的三个返回值）。
type formatRun struct{ out, msg, detail string }

// shell 是跑格式化命令的 shell：设置里的 Shell，没设是 $SHELL，再退回常见系统 shell。
func (lm LSPMod) shell() string {
	if s := lm.a.W.Shared.Settings.Shell; s != "" {
		return s
	}
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	if runtime.GOOS == "windows" {
		if s := os.Getenv("COMSPEC"); s != "" {
			return s
		}
		return "cmd.exe"
	}
	for _, s := range []string{"/bin/zsh", "/bin/bash"} {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	return "/bin/sh"
}

// runFormatter 跑 cmd：text 进 stdin，stdout 是格式化好的文字（\r\n 换成 \n）。失败时 msg 是给人看的一句、
// detail 是 stderr 全文（记进输出栏）。timeout 是调用方在主线程上读好的 FormatTimeout。
func runFormatter(ctx context.Context, shell, dir, cmd, text string, timeout time.Duration) (out, msg, detail string) {
	res := shellrun.Run(ctx, shell, dir, cmd, text, timeout, 2*len(text)+1<<20) // 格式化的结果不该比原文大出一倍多
	detail = res.Stderr
	first, _, _ := strings.Cut(detail, "\n")
	switch {
	case res.Timeout:
		return "", i18n.Tf("格式化失败：%d 秒还没跑完", int(timeout/time.Second)), detail
	case res.Canceled:
		return "", i18n.T("格式化失败：取消了"), detail
	case res.Missing != "":
		return "", i18n.Tf("没找到 %s：装上，或在设置里改命令", res.Missing), detail
	case res.Err != nil:
		return "", i18n.Tf("格式化失败：%s", res.Err.Error()), res.Err.Error()
	case res.Exit != 0:
		if first == "" {
			first = i18n.Tf("退出码 %d", res.Exit)
		}
		return "", i18n.Tf("格式化失败：%s", first), detail
	case res.Truncated: // 只留了开头：套上去会截掉文件后半
		return "", i18n.T("格式化失败：命令的输出太大"), detail
	case res.Stdout == "" && text != "": // 什么都没输出就当没跑成：不能把整个文件清空
		return "", i18n.T("格式化失败：命令什么都没输出"), detail
	}
	return strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "", ""
}

// Format 是"格式化文档"（⇧⌥F、编辑器右键、命令面板）：结果在提示里说，套上了不另说。跑着的时候按了保存的，跑完接着存。
func (lm LSPMod) Format(d *docs.Doc) {
	if !CanFormat(d) || FormatOf(d).Running {
		return
	}
	st := FormatOf(d)
	st.saveNext = false
	lm.formatDoc(d, func(res formatOutcome, msg string) {
		if msg != "" {
			lm.a.Ws.Toast = msg
		}
		if res == formatSame || res == formatApplied {
			st.Warned, msg = false, ""
		}
		if st.saveNext && res != formatGone && d.Modified() {
			lm.writeFormatted(d, msg, nil)
		}
	})
}

// writeFormatted 是格式化完了（或不用格式化）写盘：note 是格式化没成的那句，接在"已保存"后面。done 见 saveFormatted。
func (lm LSPMod) writeFormatted(d *docs.Doc, note string, done func(error)) {
	lm.edTabs().confirmWrite(d, func() {
		err := lm.edTabs().WriteDoc(d, true)
		if err == nil && note != "" {
			lm.a.Ws.Toast = i18n.Tf("已保存 %s · %s", d.Title, note)
		}
		if done != nil {
			done(err)
		}
	})
}

// saveFormatted 保存 d：开着"保存时格式化"、这种语言有命令时先在后台格式化，回来套上（文字没再改的话）再整理、写；
// 格式化失败照样存，提示一次（这个标签格式化成功之前不再提示）。done（可以为 nil）在写完或没写成之后调，带着 WriteDoc 的错误；
// 跑完时标签已经关了就不写，done(nil)。格式化着的时候磁盘上被别的程序改了就再问要不要覆盖，不覆盖不写、也不调 done。
func (lm LSPMod) saveFormatted(d *docs.Doc, done func(error)) {
	if !lm.a.W.Shared.Settings.FormatOnSave || !CanFormat(d) {
		lm.writeFormatted(d, "", done)
		return
	}
	lm.formatDoc(d, func(res formatOutcome, msg string) {
		st := FormatOf(d)
		switch res {
		case formatGone:
			if done != nil {
				done(nil)
			}
			return
		case formatFailed:
			if st.Warned {
				msg = ""
			}
			st.Warned = true
		case formatSame, formatApplied:
			st.Warned, msg = false, ""
		case formatNone:
			msg = ""
		}
		lm.writeFormatted(d, msg, done)
	})
}

// SaveEach 是 ⌥⌘S：所有组里改过的标签一个一个存，开着保存时格式化的一个一个格式化（前一个写完才跑下一个）；
// 有一个没存上就停；磁盘上被别处改过的先问要不要覆盖，不覆盖也停。退出确认里的"全部保存"用 SaveAll，不等格式化。
func (lm LSPMod) SaveEach() {
	todo := slices.Clone(lm.edFiles().LiveDocs())
	var next func(error)
	next = func(err error) {
		if err != nil {
			return
		}
		for len(todo) > 0 {
			d := todo[0]
			todo = todo[1:]
			if d.Editable() && !lm.saveLater(d) && d.Modified() {
				lm.edTabs().confirmWrite(d, func() { lm.saveFormatted(d, next) }) // 不覆盖就停在这里
				return
			}
		}
	}
	next(nil)
}

// FormatState 是一个标签的外部格式化状态，挂在标签上（docs.Ext）。
type FormatState struct {
	Running bool // 正在后台跑：状态栏"正在格式化…"，再按一次不另起
	Warned  bool // 保存时格式化失败已经提示过了：这个标签格式化成功之前不再提示

	saveNext bool // "格式化文档"跑着的时候按了保存：跑完接着存（saveLater）
}

func formatExtKey() docs.ExtKey[FormatState] { return docs.ExtKey[FormatState]{Name: "app.format"} }

// FormatOf 是 d 的格式化状态，没有就建一个。
func FormatOf(d *docs.Doc) *FormatState { return docs.Ext(d, formatExtKey()) }

// saveLater 是 d 正在格式化时按了保存：不另起，记下跑完接着存（保存时格式化的那次本来就要存）；没在格式化返回 false。
func (lm LSPMod) saveLater(d *docs.Doc) bool {
	st := FormatOf(d)
	st.saveNext = st.Running
	return st.Running
}
