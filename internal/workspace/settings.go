package workspace

import (
	"cmp"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/shellrun"
)

// Settings 是设置窗口（⌘,）里的那些，随 state.json 存在 "settings" 下。零值就是默认，
// 所以旧的 state.json 读进来什么都不用迁移；读不懂的值在 Clamp 里换回默认。
type Settings struct {
	// 外观
	Theme          string `json:"theme,omitempty"`          // "" 跟随系统、"light"、"dark"
	Look           string `json:"look,omitempty"`           // 风格："" VS Code（不透明的平面：侧栏、标题栏 #F8F8F8，编辑器白底，VS Code 的代码配色）、"grove" Grove（柔和底上的圆角卡片）
	Backdrop       string `json:"backdrop,omitempty"`       // 窗口底："" 柔和（纯色底上几团淡淡的颜色）、"flat" 纯色、"vibrancy" 通透（透出桌面的系统材质）
	Material       string `json:"material,omitempty"`       // 通透时用的系统材质："" 侧栏，或 Materials 里别的（mygo.Vibrancy 的值）
	Accent         string `json:"accent,omitempty"`         // 强调色："" 是默认的那个（DefaultAccent），或 Accents 里别的
	SolidSelection bool   `json:"solidSelection,omitempty"` // 列表的选中行用强调色的实心块；默认（关着）是淡底：强调色淡淡的一层、左边一道竖条
	Zoom           int    `json:"zoom,omitempty"`           // 界面缩放，百分数（⌘= / ⌘- / ⌘0，所有窗口一起）；0 为 100
	Frost          int    `json:"frostOpacity,omitempty"`   // 浮层（菜单、命令面板、对话框、悬停提示）磨砂时底色盖多少，百分数 50–100（100 不透）；0 为 DefaultFrost
	// 默认开，存反面
	NoDiagrams     bool `json:"noDiagrams,omitempty"`          // Markdown 预览里不渲染 Mermaid 图和公式（默认渲染：看不见的 WebView 画成位图，internal/render）
	NoRemoteImages bool `json:"noRemoteImages,omitempty"`      // Markdown 预览里不读网上的图片（https 的徽章、截图；默认读）
	NoPreviewSync  bool `json:"noPreviewScrollSync,omitempty"` // 并排的 Markdown 预览不跟着编辑器滚（默认跟：VS Code 的 markdown.preview.scrollPreviewWithEditor）
	NoEditorSync   bool `json:"noEditorScrollSync,omitempty"`  // 滚并排的 Markdown 预览时编辑器不跟着滚（默认跟：scrollEditorWithPreview）

	// 编辑器
	EditorFont   string  `json:"editorFont,omitempty"`   // "" 为内置的等宽字体
	EditorSize   float32 `json:"editorSize,omitempty"`   // 0 为 12.5
	Indent       string  `json:"indent,omitempty"`       // "" 跟文件里用的、"tab"、"2"、"4"、"8"（空格）
	Wrap         string  `json:"wrap,omitempty"`         // 软换行："" 只给 Markdown 和纯文本（docs.IsProse）、"all" 所有文件、"off" 都不；⌥Z 只换当前标签（Doc.Wrap）
	Whitespace   string  `json:"whitespace,omitempty"`   // 显示空白字符："" 只在选中的文字里、"all"、"trailing"、"none"
	AutoSave     string  `json:"autoSave,omitempty"`     // "" 不自动保存、"blur"（窗口切走时）、"delay"（停手 1 秒后）
	TrimTrailing bool    `json:"trimTrailing,omitempty"` // 保存时去掉行尾空白（光标所在的行、Markdown 的两空格硬换行不动）
	FinalNewline bool    `json:"finalNewline,omitempty"` // 保存时补上末尾换行
	// 默认开，存反面
	NoStickyScroll bool `json:"noStickyScroll,omitempty"`    // 不粘性滚动（默认开：滚动时把当前函数 / 类 / 标题吸在编辑器顶上，ui/gedfile.go 的 stickyOn）
	NoWordComplete bool `json:"noWordComplete,omitempty"`    // 敲字时不提示词补全（默认开：代码文件里敲字就列这个文件、开着的文件和符号索引里的词，app/wordcomplete.go；⌃Space 照样给）
	NoHoverDef     bool `json:"noHoverDefinition,omitempty"` // 悬停时不显示定义（默认开：指针停在名字上给声明、注释和位置，app/hover.go）
	ShowIgnored    bool `json:"showIgnored,omitempty"`       // 文件树里灰显被 .gitignore 忽略的文件和目录（放在设置的"文件树"页）
	// 本地历史（默认开，存反面；app/localhist.go）
	NoLocalHistory bool `json:"noLocalHistory,omitempty"` // 不记本地历史（默认每次保存在状态目录的 history 里留一份）
	HistoryDays    int  `json:"historyDays,omitempty"`    // 本地历史留几天：0 为 30，或 HistoryDayOpts 里别的

	// 文件树（三项默认开着，存的是反面，零值 = 默认）
	TreeNoFollow  bool `json:"treeNoFollow,omitempty"`  // 不跟随当前文件（默认跟随：切到一个文件，文件树展开到它、选中、滚到）
	TreeNoCompact bool `json:"treeNoCompact,omitempty"` // 不合并只有一个子目录的目录（默认合并成 "internal / ui" 一行）
	TreeNoGuides  bool `json:"treeNoGuides,omitempty"`  // 不画缩进参考线
	// 默认开，存反面（老版本存的是正面的 treeStatusColors、默认关，LoadState 认）
	TreeNoStatusColors bool `json:"treeNoStatusColors,omitempty"` // 不按 git 状态给文件名着色（默认改了黄、新的绿、删了灰加删除线、冲突红，有改动的目录名也黄）
	// 默认彩色底块，存反面
	TreeIconsPlain bool   `json:"treeIconsPlain,omitempty"` // 图标风格"线形"：单色图标、线框的目录（默认是彩色底块、按名字着色的实心目录）
	Exclude        string `json:"exclude,omitempty"`        // 隐藏的文件（glob，逗号分开）：和工作区文件、仓库 .vscode/settings.json 的 files.exclude 并在一起（app/exclude.go）
	// 默认关，存正面
	ShowOpenEditors bool `json:"showOpenEditors,omitempty"` // 侧栏文件模式上面一段“打开的编辑器”：所有组的标签各一行（app/openeditors.go）

	// 终端（改了之后新开的终端生效，已经开着的按"重新启动终端"）
	Shell            string        `json:"shell,omitempty"`            // "" 为 $SHELL
	TermFont         string        `json:"termFont,omitempty"`         // "" 跟编辑器一样
	TermSize         float32       `json:"termSize,omitempty"`         // 0 为 12.5
	TermTheme        string        `json:"termTheme,omitempty"`        // "" 跟着外观、"light"、"dark"，或 Ghostty 的主题名（"Dracula"…）
	Scrollback       int           `json:"scrollback,omitempty"`       // 回滚保留的输出，MB；0 为 10
	TermBlink        bool          `json:"termBlink,omitempty"`        // 光标闪烁，默认不闪（闪的光标让窗口一直在画，多占内存）
	TermDock         string        `json:"termDock,omitempty"`         // 终端放在哪："" 底栏、"right" 右栏
	TermDaemon       bool          `json:"termDaemon,omitempty"`       // 关掉窗口后终端继续在后台运行（shell 跑在 termd 里），默认关
	TermOptionAsAlt  bool          `json:"termOptionAsAlt,omitempty"`  // ⌥ 作为 Meta 键（新开的终端生效）
	TermCopyOnSelect bool          `json:"termCopyOnSelect,omitempty"` // 终端里选中即复制到剪贴板（开着的终端马上生效）
	TermProfiles     []TermProfile `json:"termProfiles,omitempty"`     // "其他配置"表：底栏「+」右键、"用配置新建终端…"里挑（上面的 Shell 是默认）
	AgentNames       string        `json:"agentNames,omitempty"`       // 另外认作 agent 的前台命令，逗号分开（默认的 claude、codex… 不用写）
	// 默认开，存反面
	NoAgentNotify bool `json:"noAgentNotify,omitempty"` // agent 等你而窗口不在最前面时不发系统通知（默认发，app/agentnotify.go）

	// Git
	PullMode string `json:"pullMode,omitempty"` // 拉取方式："" 只快进（--ff-only）、"rebase"、"merge"
	AutoPush bool   `json:"autoPush,omitempty"` // 提交后自动推送，默认关
	// Git 栏里显示工作树 / 贮藏，默认都关（app 里 GitMod.WtShown、wtTracked、appendStashes 读它们）
	ShowWorktrees bool      `json:"showWorktrees,omitempty"` // 工作树组、"需要你"条、段头的工作树数；关着时也不算各工作树的状态、不盯它们的目录
	ShowStashes   bool      `json:"showStashes,omitempty"`   // 贮藏组和段头的贮藏数；关着时贮藏、弹出贮藏照常能用
	AuthorName    string    `json:"authorName,omitempty"`    // 提交时改用的作者，空为用 git 自己的配置（默认）
	AuthorEmail   string    `json:"authorEmail,omitempty"`   //
	NoInlineBlame bool      `json:"noInlineBlame,omitempty"` // 不显示行内 blame（默认显示，存反面：光标所在行的行尾写作者、时间和提交摘要；老版本存正面的 inlineBlame、默认关，LoadState 认）
	NoBlameStatus bool      `json:"noBlameStatus,omitempty"` // 状态栏不写光标所在行的作者和时间（默认写，存反面：VS Code 的 git.blame.statusBarItem.enabled）
	WebHosts      []WebHost `json:"webHosts,omitempty"`      // "在网页打开"按哪种风格拼地址：主机名不带关键字的自建 GitLab / Gitea 在这里指

	// 格式化（app/format.go）
	FormatOnSave bool              `json:"formatOnSave,omitempty"` // 保存时先跑外部格式化命令，默认关
	Formatters   map[string]string `json:"formatters,omitempty"`   // 每种语言（editor.Language.Name）的格式化命令：没有或 "" 是内置默认，"-" 是不格式化

	// 检查（app/problems）
	LintOnSave bool              `json:"lintOnSave,omitempty"` // 保存后跑外部检查命令，问题标进编辑器、列进问题面板，默认关
	Linters    map[string]string `json:"linters,omitempty"`    // 每种语言的检查命令：没有或 "" 是内置默认，"-" 是不检查

	// 语言服务器（app/lsp.go、internal/lsp）：默认都关，开了的语言跳转定义、悬停、问题先问语言服务器
	LangServers map[string]LangServer `json:"languageServers,omitempty"`           // 键是语言服务器的名字（lsp.Spec.Name："gopls"、"typescript-language-server"；自定义的是用户起的名字）
	LSPIdle     int                   `json:"languageServerIdleMinutes,omitempty"` // 没有打开的文件多少分钟后停掉语言服务器：0 为默认（lsp 包的 DefaultIdle），最多 MaxLSPIdle

	// 语言
	Lang string `json:"lang,omitempty"` // "en" 英文、"zh" 中文；"" 是没选过，按应用的默认（英文，i18n.Default）
}

// LangServer 是一个语言服务器的设置：On 开着才会启动；Cmd 非空时代替内置的命令（按空白分开，第一个是可执行文件）。
// 名字不是内置的、有 Cmd 又有 Exts 的是自定义服务器（langserver.Custom）：它管 Exts 这些扩展名，LangID 是发给它的 languageId
// （空时每个扩展名用自己去掉点的样子）。内置的那几个 Exts、LangID 没有用（Clamp 清掉）。
//
// 自定义服务器和命令只从用户自己的设置来（state.json、设置窗口、导入设置 JSON），.code-workspace 和仓库里的
// 任何文件都定义不了（WsSettings 里没有这一项）：不然打开一个仓库就能让 Grove 跑一条命令。
type LangServer struct {
	On     bool     `json:"on,omitempty"`
	Cmd    string   `json:"command,omitempty"`
	Exts   []string `json:"extensions,omitempty"` // 自定义服务器管的扩展名，带点、小写（".zig"）
	LangID string   `json:"languageId,omitempty"` // 自定义服务器的 languageId
}

// IsZero 说明什么都没设（就是默认）。
func (v LangServer) IsZero() bool { return !v.On && v.Cmd == "" && len(v.Exts) == 0 && v.LangID == "" }

// Equal 说明 v 和 w 一样（Exts 按顺序比；nil 和空的算一样）。
func (v LangServer) Equal(w LangServer) bool {
	return v.On == w.On && v.Cmd == w.Cmd && v.LangID == w.LangID && slices.Equal(v.Exts, w.Exts)
}

// Custom 是名为 name 的这一项当作自定义服务器时的样子（交给 langserver.Check 检查）。
func (v LangServer) Custom(name string) langserver.Custom {
	return langserver.Custom{Name: name, Command: v.Cmd, Exts: slices.Clone(v.Exts), LangID: v.LangID}
}

// IsBuiltinServer 说明 name 是内置语言服务器的名字（大小写要一样）。
func IsBuiltinServer(name string) bool { return langserver.IsBuiltin(name) }

// IsCustomServer 说明名为 name 的 v 是自定义服务器（名字不是内置的、填了扩展名）；Clamp 过的设置里这样的项都是对的。
func IsCustomServer(name string, v LangServer) bool { return len(v.Exts) > 0 && !IsBuiltinServer(name) }

// NormExts 把扩展名整理成存的样子：去掉前后空白、小写、去掉空的和重的，保持原来的顺序。
func NormExts(exts []string) []string {
	var out []string
	for _, e := range exts {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// 语言服务器设置的上限（Clamp）。
const (
	MaxLangServers   = 32  // 最多几个语言服务器的设置
	MaxLangServerCmd = 512 // 命令最长几字节
	MaxLSPIdle       = 240 // 空闲停掉的分钟数最多多少

	maxLangServerKey = 4 * langserver.MaxCustomName // 名字最长几字节（自定义的名字最多 MaxCustomName 个字符）
)

// WebHost 是设置里"网页风格"表的一行：这台主机（远程地址里的主机名，https 的带端口）的网页按 Kind 拼。
type WebHost struct {
	Host string `json:"host"`
	Kind string `json:"kind"` // WebKinds 之一
}

// TermProfile 是终端的一种配置（设置 → 终端 → 其他配置）：用别的 shell、带参数、加环境变量开终端。
type TermProfile struct {
	Name  string   `json:"name"`
	Shell string   `json:"shell"`
	Args  []string `json:"args,omitempty"` // 空为 -l（和默认的一样当登录 shell）
	Env   []string `json:"env,omitempty"`  // "K=V"，盖过应用自己的环境
}

// MaxTermProfiles 是最多几个终端配置。
const MaxTermProfiles = 10

// maxProfileArg 是终端配置的一个参数最多几个字节（sh -c 跟一段脚本也放得下）。
const maxProfileArg = 4096

// DefaultShellCommand 把 shell 路径整理成启动命令：Windows 上 cmd / PowerShell / wsl 不附带 "-l"（shellrun.NoLoginFlag），空值在 Windows 上优先回退到 pwsh/powershell/COMSPEC/cmd。
func DefaultShellCommand(shell string) []string {
	if shell != "" {
		if runtime.GOOS == "windows" && shellrun.NoLoginFlag(shell) {
			return []string{shell}
		}
		return []string{shell, "-l"}
	}
	if runtime.GOOS != "windows" {
		return nil
	}
	for _, name := range []string{"pwsh.exe", "powershell.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			return []string{p}
		}
	}
	if comspec := os.Getenv("COMSPEC"); comspec != "" {
		return []string{comspec}
	}
	return []string{"cmd.exe"}
}

// Command 是这个配置开终端跑的命令：Shell 加参数，没有参数时按 DefaultShellCommand 补齐默认参数。
func (p *TermProfile) Command() []string {
	if len(p.Args) == 0 {
		return DefaultShellCommand(p.Shell)
	}
	return append([]string{p.Shell}, p.Args...)
}

// validProfile 检查 p 去空白后的名字、shell 及参数是否合法（与 Profiles 一致），零分配。
func validProfile(p *TermProfile) (name, shell string, ok bool) {
	name, shell = strings.TrimSpace(p.Name), strings.TrimSpace(p.Shell)
	if name == "" || len(name) > 100 || shell == "" || len(shell) > 1024 ||
		strings.ContainsAny(name, "\x00\n") || strings.ContainsAny(shell, "\x00\n") {
		return "", "", false
	}
	for _, a := range p.Args {
		if len(a) > maxProfileArg || strings.Contains(a, "\x00") {
			return "", "", false
		}
	}
	return name, shell, true
}

// Profiles 是能用的终端配置：名字非空、不和前面的重、Shell 非空、每个参数不超过 maxProfileArg 字节，最多 MaxTermProfiles 个；
// 环境里不是 K=V 的行不算。设置窗口里正在填的（名字、命令还空着）不在里面。只是挑，不改 TermProfiles：
// 用不了的行还在表里，设置里看得到、能改（Clamp 也不拿它重写表）。
func (s *Settings) Profiles() []TermProfile {
	var out []TermProfile
	seen := map[string]bool{}
	for i := range s.TermProfiles {
		p := s.TermProfiles[i]
		name, shell, ok := validProfile(&p)
		if !ok || seen[name] {
			continue
		}
		p.Name, p.Shell = name, shell
		p.Args = slices.Clone(p.Args)
		p.Env = slices.DeleteFunc(slices.Clone(p.Env), func(kv string) bool {
			k, _, ok := strings.Cut(kv, "=")
			return !ok || k == "" || strings.ContainsAny(k, " \t") || strings.ContainsAny(kv, "\x00\n")
		})
		seen[name] = true
		out = append(out, p)
		if len(out) == MaxTermProfiles {
			break
		}
	}
	return out
}

// ProfileSig 把所有可用终端配置的名字按顺序写入 w（每项后跟 ';'），与遍历 Profiles() 写名字一致，且零堆分配。
func (s *Settings) ProfileSig(w *strings.Builder) {
	if len(s.TermProfiles) == 0 {
		return
	}
	var seen [MaxTermProfiles]string
	n := 0
	for i := range s.TermProfiles {
		name, _, ok := validProfile(&s.TermProfiles[i])
		if !ok {
			continue
		}
		dup := false
		for j := range n {
			if seen[j] == name {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		seen[n] = name
		n++
		w.WriteString(name)
		w.WriteByte(';')
		if n == MaxTermProfiles {
			break
		}
	}
}

// clampProfiles 是读 state.json、导入时终端配置表的整理：只去掉整行空着的（加了没填）和多出 MaxTermProfiles 的；
// 重名的、命令空着的、参数太长的、环境变量写错的行原样留着（Profiles 用的时候跳过），不然下次启动就永久丢了。
func clampProfiles(ps []TermProfile) []TermProfile {
	ps = slices.DeleteFunc(ps, func(p TermProfile) bool {
		return strings.TrimSpace(p.Name) == "" && strings.TrimSpace(p.Shell) == "" && len(p.Args) == 0 && len(p.Env) == 0
	})
	if len(ps) > MaxTermProfiles {
		ps = ps[:MaxTermProfiles]
	}
	return ps
}

// Profile 是名字叫 name 的终端配置（能用的里找）；"" 或没有为 nil。
func (s *Settings) Profile(name string) *TermProfile {
	if name == "" {
		return nil
	}
	for _, p := range s.Profiles() {
		if p.Name == name {
			return &p
		}
	}
	return nil
}

// WebKinds 是"网页风格"可选的值，和 git.WebKinds 一一对应（这个包不引 git）。
var WebKinds = []string{"github", "gitlab", "bitbucket", "gitea", "generic"}

// WebKindFor 是设置里给 host 指定的风格，没指定为空。主机名不分大小写。
func (s *Settings) WebKindFor(host string) string {
	for _, h := range s.WebHosts {
		if strings.EqualFold(h.Host, host) {
			return h.Kind
		}
	}
	return ""
}

// 设置里各项可选的值（第一个是默认，存成 ""）。
var (
	Themes      = []string{"", "light", "dark"}
	Looks       = []string{"", "grove"}
	Backdrops   = []string{"", "flat", "vibrancy"}                         // 以前的 "opaque" 键不认了（读进来忽略），开没开通透的都成柔和
	Materials   = []string{"", "under-window", "popover", "menu", "glass"} // "" 是 sidebar；hud、glass-clear 去掉了（HUD 把侧栏的字洗淡），存过的读回来是空
	Accents     = accents()
	Indents     = []string{"", "tab", "2", "4", "8"}
	Wraps       = []string{"", "all", "off"}
	Whitespaces = []string{"", "all", "trailing", "none"}
	AutoSaves   = []string{"", "blur", "delay"}
	TermThemes  = []string{"", "light", "dark"} // 后面还可以是 Ghostty 的主题名，Clamp 不查
	TermDocks   = []string{"", "right"}
	PullModes   = []string{"", "rebase", "merge"}
	Langs       = []string{"", "en", "zh"}
)

// DefaultAccent 是 Accent 存成 "" 时的强调色："black" 中性的黑（主按钮、焦点框、选中都不带颜色；之前是 "blue" VS Code 蓝，
// 再之前是 "forest" 森绿、"steel" 钢蓝、"system" 跟随系统，
// mygo 跟着系统设置里的强调色）。
// 换默认只改这一行：Accents 里它存成 ""，存过的这个值读回来也成 ""；别的（包括跟随系统）存实名，换默认时不跟着变。
// 以前选“跟随系统”存的也是 ""，和没选过分不开，所以那些都成了默认色。
const DefaultAccent = "black"

// AccentKeys 是所有的强调色，设置下拉里就是这个顺序。
var AccentKeys = []string{"system", "black", "blue", "forest", "steel", "ink", "graphite", "teal", "indigo"}

// accents 是设置里强调色可选的值：AccentKeys 的顺序，默认的那个存成 ""。
func accents() []string {
	out := make([]string, len(AccentKeys))
	for i, k := range AccentKeys {
		if k != DefaultAccent {
			out[i] = k
		}
	}
	return out
}

// AccentOf 是设置的值 v 实际是哪个强调色（"" 换成 DefaultAccent）。
func AccentOf(v string) string { return cmp.Or(v, DefaultAccent) }

// ZoomSteps 是 ⌘= / ⌘- 一步一步走的界面缩放（百分数），状态栏缩放菜单里也是这几档。
var ZoomSteps = []int{50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300}

// DefaultHistoryDays 是本地历史默认留的天数（HistoryDays 为 0）；HistoryDayOpts 是设置里能选的。
const DefaultHistoryDays = 30

var HistoryDayOpts = []int{7, 30, 90, 365}

// LocalHistoryDays 是本地历史留几天。
func (s Settings) LocalHistoryDays() int { return cmp.Or(s.HistoryDays, DefaultHistoryDays) }

// DefaultFrost 是浮层磨砂时底色默认盖的百分数（Frost 为 0），照 VS Code 的 modernUIFrostedGlassOpacity 默认 80。
// 以前取 65（看得出透），但底下的代码糊开后一团团带颜色（绿的注释、小地图的灰）透上来，命令面板显得脏。
const DefaultFrost = 80

// FrostPercent 是浮层底色盖的百分数（存的 0 是 DefaultFrost）。
func (s Settings) FrostPercent() int { return cmp.Or(s.Frost, DefaultFrost) }

// ZoomPercent 是界面缩放的百分数（存的 0 是 100）。
func (s *Settings) ZoomPercent() int { return cmp.Or(s.Zoom, 100) }

// Clamp 把读不懂的值换回默认（读 state.json、设置文档保存、导入时）。
func (s *Settings) Clamp() {
	s.zeroDefaults()
	for _, f := range []struct {
		v  *string
		ok []string
	}{
		{&s.Theme, Themes}, {&s.Look, Looks}, {&s.Backdrop, Backdrops}, {&s.Material, Materials}, {&s.Accent, Accents}, {&s.Indent, Indents}, {&s.Wrap, Wraps}, {&s.Whitespace, Whitespaces}, {&s.AutoSave, AutoSaves},
		{&s.TermDock, TermDocks}, {&s.PullMode, PullModes}, {&s.Lang, Langs},
	} {
		if !slices.Contains(f.ok, *f.v) {
			*f.v = ""
		}
	}
	if len(s.TermTheme) > 200 || strings.ContainsAny(s.TermTheme, "\x00\n") {
		s.TermTheme = ""
	}
	if badFloat(float64(s.EditorSize)) || (s.EditorSize != 0 && (s.EditorSize < 9 || s.EditorSize > 32)) {
		s.EditorSize = 0
	}
	if badFloat(float64(s.TermSize)) || (s.TermSize != 0 && (s.TermSize < 9 || s.TermSize > 32)) {
		s.TermSize = 0
	}
	if s.Scrollback < 0 || s.Scrollback > 1000 {
		s.Scrollback = 0
	}
	if s.Zoom < 50 || s.Zoom > 300 || s.Zoom == 100 {
		s.Zoom = 0
	}
	if s.Frost < 50 || s.Frost > 100 || s.Frost == DefaultFrost {
		s.Frost = 0
	}
	if s.HistoryDays == DefaultHistoryDays || !slices.Contains(HistoryDayOpts, s.HistoryDays) {
		s.HistoryDays = 0
	}
	s.TermProfiles = clampProfiles(s.TermProfiles)
	if s.LSPIdle < 0 || s.LSPIdle > MaxLSPIdle {
		s.LSPIdle = 0
	}
	s.LangServers = clampLangServers(s.LangServers)
	s.WebHosts = slices.DeleteFunc(s.WebHosts, func(h WebHost) bool { return !slices.Contains(WebKinds, h.Kind) || len(h.Host) > 255 })
}

// zeroDefaults 把写明的默认值记成零值（存的 0 / "" 就是默认）：意思没变。
func (s *Settings) zeroDefaults() {
	if s.Accent == DefaultAccent {
		s.Accent = ""
	}
	if s.Zoom == 100 {
		s.Zoom = 0
	}
	if s.Frost == DefaultFrost {
		s.Frost = 0
	}
	if s.HistoryDays == DefaultHistoryDays {
		s.HistoryDays = 0
	}
}

// ClampedKeys 是 raw（还没 Clamp 的）里值读不懂、Clamp 会换回默认的键（json 名）：设置文档保存时告诉用户哪些手写的值没用上。
// 只看字符串、数字这些单个的值；终端配置、语言服务器、网页风格这几张表 Clamp 是整理里面的项，不算。
// 写明的默认值（accent、zoom 100……）Clamp 记成零值，意思没变，也不算。不改 raw。
func ClampedKeys(raw Settings) []string {
	raw.TermProfiles, raw.LangServers, raw.WebHosts = nil, nil, nil // 拷贝和 raw 共用这几张表：Clamp 会就地改（WebHosts）
	c := raw
	c.Clamp()
	raw.zeroDefaults()
	return ChangedKeys(raw, c)
}

// ClampLangServers 是 Clamp 对语言服务器设置做的那一步（app 改设置时先过一遍，和存盘、读回来的一样）。
func ClampLangServers(m map[string]LangServer) map[string]LangServer { return clampLangServers(m) }

// clampLangServers 丢掉名字空的、太长的项和什么都没设的项（零值就是默认），命令太长或带 NUL / 换行的换回内置的；
// 内置服务器的 Exts、LangID 清掉；填了扩展名或 languageId 的别的名字是自定义服务器：扩展名整理过（NormExts）后
// 交给 langserver.Check 检查，不对的（没命令、扩展名不对、名字前后有空白、和内置的或前面的自定义的重名——不分大小写）整项丢掉。
// 最多留 MaxLangServers 个（按名字排的前几个）。返回新的表，不改 m（设置的表在几个窗口之间是共用的）。
func clampLangServers(m map[string]LangServer) map[string]LangServer {
	names := make([]string, 0, len(m))
	for k := range m {
		if k != "" && len(k) <= maxLangServerKey && !strings.ContainsAny(k, "\x00\n") {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	var out map[string]LangServer
	customs := map[string]bool{} // 已经留下的自定义服务器（名字小写）
	for _, k := range names {
		v := m[k]
		v.Cmd = strings.TrimSpace(v.Cmd)
		if len(v.Cmd) > MaxLangServerCmd || strings.ContainsAny(v.Cmd, "\x00\n\r") {
			v.Cmd = ""
		}
		v.Exts, v.LangID = NormExts(v.Exts), strings.TrimSpace(v.LangID)
		if IsBuiltinServer(k) {
			v.Exts, v.LangID = nil, ""
		} else if len(v.Exts) > 0 || v.LangID != "" {
			if k != strings.TrimSpace(k) || customs[strings.ToLower(k)] {
				continue
			}
			if err := langserver.Check(v.Custom(k)); err != nil {
				continue
			}
			customs[strings.ToLower(k)] = true
		}
		if v.IsZero() {
			continue
		}
		if out == nil {
			out = map[string]LangServer{}
		}
		if out[k] = v; len(out) == MaxLangServers {
			break
		}
	}
	return out
}
