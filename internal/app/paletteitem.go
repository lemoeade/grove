package app

import (
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/tasks"
)

// 面板的一项（PaletteItem）放在拼装层：它不是命令面板模块的状态，是几个模块交给面板的列表行——命令面板自己列文件和命令，
// 语言服务列定义、引用、工作区符号、代码操作和改名，历史列删掉的文件，终端列任务。几个模块都填它的字段，
// 所以它是大家共用的词汇，和 Command 一样（见 docs/architecture/app.md 的 Modules）。

// PaletteKind 是面板里的一项是什么。
type PaletteKind int

const (
	ItemFile       PaletteKind = iota // 仓库里的文件
	ItemLine                          // 当前文件里的一行
	ItemCommand                       // 注册表里的命令
	ItemGit                           // 跑输入的这条 git 命令
	ItemGitHistory                    // 跑过的 git 命令：选它把它填回输入框
	ItemTerm                          // 把输入的这行放进当前仓库的终端（不回车）
	ItemSymbol                        // 当前文件大纲里的一个符号（@）
	ItemProfile                       // 用这个终端配置新建终端（>term ）
	ItemTask                          // 在仓库的终端里跑这个任务（!）
	ItemSnippet                       // 把这条片段插进当前标签（>snip ）
	ItemDeleted                       // 从本地历史恢复这个删掉的文件（>restore ）
	ItemRename                        // 改名模式：用输入的名字改名
	ItemCodeAction                    // 代码操作模式：执行这个代码操作
	ItemRepo                          // 切到这个仓库（和文件混着列）
	ItemSearch                        // 在搜索页里搜输入的字（什么都没找到时）
	ItemSetting                       // 打开设置窗口，停在这一项
	ItemFinder                        // 换到这种找法（"?" 里的一行）
)

// PaletteItem 是面板列表的一项。
type PaletteItem struct {
	Kind   PaletteKind
	Text   string       // 匹配和显示的文字：仓库/路径、命令名、git 命令
	Name   int          // Text 里文件名开始的字节下标（"@" 符号是名字、"!" 任务和“在终端运行”是命令、"?" 找法是找什么开始的；其他项为 0）
	Hits   []int        // 命中的字在 Text 里的字节下标
	Detail string       // 右边的灰字：命令的分组、git 命令在哪个仓库跑
	Keys   string       // 命令的快捷键
	Recent bool         // 最近跑过的任务；最近打开的文件、最近用过的命令里的第一个（说一次就够）
	Off    bool         // 现在不能用的命令
	Sym    outline.Kind // ItemSymbol 的种类（界面画小字）
	Mixed  bool         // 和文件混着列的命令（界面在前面画个图标，和文件的对齐）
	Loc    string       // "#" 工作区符号在哪：仓库/路径:行号（界面画在右边）
	Rule   bool         // 上面隔一道线：最近用过的命令后面的第一行

	Alt     string // 命令、设置另一种语言的名字：查询是在它里面找到的（Text 对不上）时写出来
	AltHits []int  // 命中的字在 Alt 里的字节下标
	Value   string // ItemSetting 现在的值；没有一个值的（一张表、几个按钮）为空

	repo    *Repo
	path    string
	cmd     *Command
	args    string    // git 命令的参数（不带 git）
	jump    docs.Jump // ItemLine、ItemSymbol，和带 :行号 的文件
	at      bool      // 有 jump
	task    tasks.Task
	snip    snippets.Snippet
	abs     string // 仓库外的文件（语言服务器给的定义在标准库、模块缓存里）：只读打开再跳到 jump
	outside string // 仓库外的文件（粘来的路径）：照平常打开，能改

	ref  bool // 查找引用的一处（不记进最近跳过的符号）
	pick int  // ItemCodeAction 在 langclient.ActionAsk 的列表里的下标

	setting SettingAt // ItemSetting 在设置窗口的哪里

	Group     int  // ItemCodeAction 的分组：0 快速修复、1 重构、2 源代码操作、3 其他（界面按它画图标）
	Preferred bool // ItemCodeAction 是服务器推荐的（界面画“推荐”）
}

// Side 是这一项能在侧边打开（AcceptPaletteSide）：仓库里的文件，和别的文件里的符号。
func (it PaletteItem) Side() bool {
	return it.repo != nil && it.abs == "" && (it.Kind == ItemFile || it.Kind == ItemSymbol)
}

// Plain 是这一项是个仓库、但只是普通文件夹（不是 Git 仓库）：图标不一样。
func (it *PaletteItem) Plain() bool { return it.Kind == ItemRepo && it.repo.Plain }

// same 报 o 是不是同一样东西（列表重算前后）：命中的字、说明这些会变的不看。
func (it *PaletteItem) same(o PaletteItem) bool {
	return it.Kind == o.Kind && it.Text == o.Text && it.Loc == o.Loc && it.repo == o.repo && it.path == o.path && it.cmd == o.cmd &&
		it.args == o.args && it.abs == o.abs && it.outside == o.outside && it.jump == o.jump && it.pick == o.pick &&
		it.setting == o.setting
}
