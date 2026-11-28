package lsp

import (
	"errors"
	"hash/fnv"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Spec 说明一种语言服务器怎么起、管哪些文件。内置的见 Specs；app 侧可以复制一份改 Cmd（用户在设置里填的命令）。
type Spec struct {
	// Name 是服务器名（"gopls"），也是 Status、诊断来源里显示的名字；同名的 Spec 是同一种服务器。
	Name string
	// Langs 是它服务的语言（editor.Language.Name，和设置里 Formatters 的键是同一套）。
	Langs []string
	// Cmd 是程序加参数；程序按登录环境的 PATH 找（见 LookPath），不经过 shell。
	Cmd []string
	// LangIDs 是扩展名（带点、小写）到 LSP languageId 的表，也决定它管哪些文件。
	LangIDs map[string]string
	// Folders 为 true 时所有仓库根共用一个进程（workspace folder 的并集）；false 时每个根一个进程。
	Folders bool
	// Env 是在登录环境上覆盖的 "K=V"（防联网、防写仓库）。
	Env []string
	// InitOptions 是 initialize 的 initializationOptions。
	InitOptions any
	// Settings 是 workspace/configuration 按节（section）回的设置，也在 initialized 之后用 didChangeConfiguration 发一次。
	Settings map[string]any
	// Install 是找不到时给用户看的安装命令（Grove 自己不装）。
	Install string
	// EditCommands 是“只产生编辑”的服务器命令白名单（第 3 期）：只有这些命令会用 workspace/executeCommand 发出去
	// （见 Server.ExecuteCommand），服务器在那之后 10 秒内发来的一次 workspace/applyEdit 才交给 app。
	// 别的命令（可能联网、跑工具、改 go.mod）一律不执行。
	EditCommands []string
	// Custom 是用户在设置里加的服务器（见 CustomSpec）：没有 Langs，按扩展名认文件，排在内置的前面（见 Resolve）。
	Custom bool
	// Extra 是“附加的”服务器（只有内置的有，比如 ruff）：它从不“管”文件，不参与挑主服务器（Resolve、SpecFor、
	// SpecForPath 都跳过它）；开着时和主服务器（有没有都行，自定义的也行）一起拿到它的语言、扩展名的文件：
	// 文档同步、诊断、代码操作、格式化（主服务器不会时）。跳到定义、悬停、补全这些只问主服务器。
	Extra bool
}

// 内置服务器的名字。
const (
	Gopls        = "gopls"
	TSServer     = "typescript-language-server"
	Clangd       = "clangd"
	RustAnalyzer = "rust-analyzer"
	TyServer     = "ty"
	Ruff         = "ruff"
)

// goplsSettings 关掉会联网或往外指的功能：悬停里不放 pkg.go.dev 链接、不跑 vulncheck、不显示 code lens
// （它们的命令会跑 go mod tidy / go get / 测试），不看 node_modules。
func goplsSettings() map[string]any {
	return map[string]any{
		"linksInHover": false,
		"vulncheck":    "Off",
		"codelenses": map[string]any{
			"generate": false, "regenerate_cgo": false, "run_govulncheck": false, "vulncheck": false,
			"test": false, "tidy": false, "upgrade_dependency": false, "vendor": false, "gc_details": false,
		},
		"directoryFilters": []string{"-**/node_modules"},
	}
}

// Specs 是内置的服务器表（每次返回新的一份，可以随便改）。gopls 总在第一个。
//
//   - gopls：一个进程管所有仓库根。GOPROXY=off 不下载模块，GOFLAGS=-mod=readonly 不改 go.mod/go.sum，
//     GOTOOLCHAIN=local 不下载工具链。
//   - typescript-language-server：一个进程（tsserver 按每个文件最近的 tsconfig 建项目）。关掉自动下载 @types（ATA），
//     tsserver 内存上限 1536 MB、不写日志；不传 --allowLocalPluginLoads。注意它用第一个根的
//     node_modules/typescript/lib/tsserver.js（有的话），也就是用 node 跑仓库里的这个文件（见 real_ts_test.go）。
//     它不声明支持 workspace folder（6.1.0），加根时不重启（见 syncFoldersLocked）。安装命令装 typescript@6：
//     TypeScript 7 是原生的，没有 lib/tsserver.js，typescript-language-server 6.1.0 找不到能用的 TypeScript。
//   - clangd（C、C++、Objective-C）：每个根一个进程（见 clangdSpec）。
//   - rust-analyzer：一个进程管所有根（见 rustAnalyzerSpec）。
//   - ty（Python）：一个进程管所有根（见 tySpec）。
//   - ruff（Python）：附加的服务器（Extra），和 ty 一起拿到 Python 文件，一个进程管所有根（见 ruffSpec）。
//
// EditCommands：gopls 的代码操作都带 edit（或 resolve 后带），白名单是空的；typescript-language-server 的重构
// （提取函数 / 常量、移到新文件等）是只带 command 的 "_typescript.applyRefactoring"，执行时它用 workspace/applyEdit
// 把编辑发回来（对着 typescript-language-server 6.1.0 + TypeScript 6.0.3 验证过，见 TestRealTSServer）。
// clangd、rust-analyzer、ty 见各自的说明。
func Specs() []Spec {
	gs := goplsSettings()
	return []Spec{
		{
			Name:        Gopls,
			Langs:       []string{"Go"},
			Cmd:         []string{"gopls"},
			LangIDs:     map[string]string{".go": "go"},
			Folders:     true,
			Env:         []string{"GOPROXY=off", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=local"},
			InitOptions: gs,
			Settings:    map[string]any{"gopls": goplsSettings()},
			Install:     "go install golang.org/x/tools/gopls@latest",
		},
		{
			Name:  TSServer,
			Langs: []string{"TypeScript", "JavaScript"},
			Cmd:   []string{"typescript-language-server", "--stdio"},
			LangIDs: map[string]string{
				".ts": "typescript", ".mts": "typescript", ".cts": "typescript", ".tsx": "typescriptreact",
				".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "javascriptreact",
			},
			Folders: true,
			InitOptions: map[string]any{
				"disableAutomaticTypingAcquisition": true,
				"maxTsServerMemory":                 1536,
				"tsserver":                          map[string]any{"logVerbosity": "off"},
			},
			Install:      "npm install -g typescript-language-server typescript@6",
			EditCommands: []string{"_typescript.applyRefactoring"},
		},
		clangdSpec(),
		rustAnalyzerSpec(),
		tySpec(),
		ruffSpec(),
	}
}

// clangdSpec 是 clangd（对着本机 Apple clangd 21 验证过，见 real_clangd_test.go 的 TestRealClangd）。
//
//   - --background-index=false：不在后台给整个项目建索引，也就不往仓库里写 .cache/clangd；跳到定义、引用只看打开的
//     文件和它们 include 的头文件。不传 --query-driver：compile_commands.json 里写的编译器（可能是仓库里的程序）
//     一个都不执行。--log=error：stderr 只记错误。
//   - Folders=false，每个根一个进程：clangd 不声明 workspace folder（加根只能重启进程），而且它本来就按每个文件
//     往上找 compile_commands.json / compile_flags.txt，各根之间没什么可共享的；只有真打开了 C 系文件的根才起进程。
//   - 编码：clangd 支持 positionEncoding 协商，选 utf-8。
//   - EditCommands 只有 "clangd.applyTweak"：clangd 的修复（fix-it）在代码操作里直接带 edit（不用 clangd.applyFix，
//     那是给不支持 CodeAction 字面量的客户端的）；重构（tweak，提取变量、交换操作数、展开宏……）只带这个命令，
//     执行时 clangd 用 workspace/applyEdit 把编辑发回来，自己不写盘、不跑别的程序。只回一段文字的 tweak
//     （Show AST 之类）是隐藏功能，没有 --hidden-features 不出现；就算出现也只是没有 applyEdit。
//   - 没有后台索引时改名只改打开的文件（和它们里的引用）：头文件没打开，里面的声明不在编辑里。
//
// mygo 没有 Objective-C 语言：.m、.mm 归在 "C++" 里，languageId 仍按扩展名给。
func clangdSpec() Spec {
	return Spec{
		Name:  Clangd,
		Langs: []string{"C", "C++"},
		Cmd:   []string{"clangd", "--background-index=false", "--log=error"},
		LangIDs: map[string]string{
			".c": "c", ".h": "c",
			".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".c++": "cpp", ".hh": "cpp", ".hpp": "cpp", ".hxx": "cpp", ".h++": "cpp",
			".m": "objective-c", ".mm": "objective-cpp",
		},
		Folders:      false,
		Install:      "xcode-select --install",
		EditCommands: []string{"clangd.applyTweak"},
	}
}

// rustAnalyzerSettings 是 rust-analyzer 的设置：不跑 build.rs、不展开过程宏（两者都会编译、执行仓库里的代码），
// 保存时不跑 cargo check，不预先给依赖建索引。这几个键 rust-analyzer 1.90.0 都认（以前写的 cargo.metadataExtraArgs
// 它根本没有，--locked 从来没传出去过；它自己把 Cargo.lock 复制到临时目录，用 cargo metadata --lockfile-path
// 跑，仓库里的 Cargo.lock 缺了、旧了都不改，见 TestRealRustAnalyzer）。
func rustAnalyzerSettings() map[string]any {
	return map[string]any{
		"cargo": map[string]any{
			"buildScripts": map[string]any{"enable": false},
			"extraEnv":     map[string]any{"CARGO_NET_OFFLINE": "true"},
		},
		"procMacro":    map[string]any{"enable": false},
		"checkOnSave":  false,
		"cachePriming": map[string]any{"enable": false},
	}
}

// rustAnalyzerSpec 是 rust-analyzer（对着 rustup 装的 rust-analyzer 1.90.0 验证过，见 real_ra_test.go）。
//
//   - 一个进程管所有根（rust-analyzer 支持多个 workspace folder 和 didChangeWorkspaceFolders）。编码协商成 utf-8。
//   - CARGO_NET_OFFLINE=true：cargo 不联网；RUSTUP_AUTO_INSTALL=0：仓库里的 rust-toolchain.toml 指了没装的工具链时
//     rustup 报错而不是去下载（rustup 1.28.2 上验证过）。
//   - RUSTC_WRAPPER=、RUSTC_WORKSPACE_WRAPPER=、RUSTC=rustc：环境变量比 .cargo/config.toml 优先。rust-analyzer 一打开
//     项目就跑 cargo metadata 和 cargo rustc --print cfg，cargo 会执行仓库 .cargo/config.toml 里 build.rustc-wrapper
//     和 build.rustc 指的程序（实测两个都执行了）；空的 wrapper 是不用 wrapper，RUSTC=rustc 是 PATH 上的 rustc。
//     仓库能让 cargo / rustup 跑程序的别的路子（比如 rust-toolchain.toml 用绝对路径指一个“工具链”，rustup 的代理
//     就直接执行那里面的 rust-analyzer）挡不住，所以设置页仍然说只对信得过的仓库打开。
//   - 设置见 rustAnalyzerSettings；initializationOptions 和 workspace/configuration 都给同一份。
//   - EditCommands 为空：它的代码操作都带 edit（或 resolve 后带）；命令（运行、调试、跳到某处）不改文件。
func rustAnalyzerSpec() Spec {
	return Spec{
		Name:        RustAnalyzer,
		Langs:       []string{"Rust"},
		Cmd:         []string{"rust-analyzer"},
		LangIDs:     map[string]string{".rs": "rust"},
		Folders:     true,
		Env:         []string{"CARGO_NET_OFFLINE=true", "RUSTUP_AUTO_INSTALL=0", "RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER=", "RUSTC=rustc"},
		InitOptions: rustAnalyzerSettings(),
		Settings:    map[string]any{"rust-analyzer": rustAnalyzerSettings()},
		Install:     "rustup component add rust-analyzer",
	}
}

// tySpec 是 Astral 的 ty（Python 类型检查器的语言服务器，对着 ty 0.0.112 验证过，见 real_ty_test.go）。
//
//   - 一个进程管所有根（它按每个 workspace folder 用 scopeUri 问 "ty" 节的设置）。编码协商成 utf-8。
//   - 全局选项只从 initializationOptions 读，而且是平铺的：untrustedWorkspace=true（不信任仓库：不跑 uv 之类的
//     工具），diagnosticMode=openFilesOnly（只给打开的文件报诊断）。不认的键只记一条警告；但有一个值解不开（比如
//     experimental.useUv 给了 true，它要 "off" / "scripts" / "on"），ty 就把整个对象丢掉、回到默认的信任仓库
//     （stderr 里记 "Failed to deserialize initialization options"），所以这里只放验证过的键和值。
//   - Settings 为空：workspace/configuration 回 null（用默认值），ty 也不处理 didChangeConfiguration。
//   - 实测（untrustedWorkspace 开、关都一样）：仓库里的 .venv/bin/python、pyproject.toml 的
//     [tool.ty.environment] python 指的程序、PATH 上的 python 都没执行，ty 只读 pyvenv.cfg 和 site-packages 目录。
//     信任仓库、又把 experimental.useUv 设成 "on" 时它跑 PATH 上的 uv（uv workspace metadata）；不信任时不跑。
//   - 没有格式化（documentFormattingProvider）：Python 的格式化默认是命令行的 ruff（见设置里的格式化），设成 "lsp"
//     时问开着的 ruff server（附加的服务器，见 ruffSpec）。
//   - EditCommands 为空：ty 只声明 ty.printDebugInformation 一个命令；代码操作（quickfix）都直接带 edit。
func tySpec() Spec {
	return Spec{
		Name:        TyServer,
		Langs:       []string{"Python"},
		Cmd:         []string{"ty", "server"},
		LangIDs:     map[string]string{".py": "python", ".pyi": "python", ".pyw": "python"},
		Folders:     true,
		InitOptions: map[string]any{"untrustedWorkspace": true, "diagnosticMode": "openFilesOnly"},
		Install:     "uv tool install ty@latest",
	}
}

// ruffSpec 是 Astral 的 ruff server（Python 的检查和格式化；对着 ruff 0.17.6 验证过，见 real_ruff_test.go）。
// 它是附加的服务器（Extra）：和 ty（或管 .py 的自定义服务器，或谁都没有）一起拿到 Python 文件。
//
//   - 一个进程管所有根（声明了 workspace folder 和 didChangeWorkspaceFolders，按每个根读它的 pyproject.toml /
//     ruff.toml）。编码协商成 utf-8，增量同步，不要 didSave。诊断是推的（Grove 不声明拉取），来源 "Ruff"。
//   - --untrusted-workspace：不信任仓库，不用 “uv 格式化后端”。这个后端只能由客户端设置 format.backend="uv" 打开
//     （仓库的 pyproject.toml / ruff.toml 里写 backend 是解析错误，那个根的配置整个不用），Grove 不发这个设置；
//     实测信任 + backend=uv 时它跑 PATH 上的 uv，带着这个参数时改用内置的格式化器。仓库里的 uv、.venv 里的
//     程序、PATH 上的 python 都没执行过。
//   - InitOptions 为空（用默认值）：设置在 initializationOptions.settings 下（RuffNoSyntaxErrors）；它不问
//     workspace/configuration。
//   - EditCommands 为空：快速修复（含 “Disable for this line” 加 noqa）直接带 edit，source.fixAll.ruff、
//     source.organizeImports.ruff 要 resolve，resolve 后带 edit；声明的命令（ruff.applyAutofix 等）不执行。
//   - 有语法错误的文件格式化回空（不报错，stderr 里记一条 WARN）。
//   - 它也有悬停（noqa 后面的规则号）：Grove 只问主服务器的悬停，没接。
func ruffSpec() Spec {
	return Spec{
		Name:    Ruff,
		Langs:   []string{"Python"},
		Cmd:     []string{"ruff", "server", "--untrusted-workspace"},
		LangIDs: map[string]string{".py": "python", ".pyi": "python", ".pyw": "python"},
		Folders: true,
		Install: "uv tool install ruff@latest",
		Extra:   true,
	}
}

// RuffNoSyntaxErrors 是 ruff 的 sp 改成不报语法错误（initializationOptions.settings.showSyntaxErrors=false）：
// ty 也开着时用（ty 报一样的语法错误，见 app 的 lspSpecSet）。
func RuffNoSyntaxErrors(sp Spec) Spec {
	sp.InitOptions = map[string]any{"settings": map[string]any{"showSyntaxErrors": false}}
	return sp
}

// SpecFor 是服务语言 lang 的内置 Spec（主服务器，不算附加的）。
func SpecFor(lang string) (Spec, bool) {
	for _, s := range Specs() {
		if !s.Extra && slices.Contains(s.Langs, lang) {
			return s, true
		}
	}
	return Spec{}, false
}

// SpecForPath 是管文件 path（按扩展名）的内置 Spec（主服务器，不算附加的）。
func SpecForPath(path string) (Spec, bool) {
	for _, s := range Specs() {
		if !s.Extra && s.Handles(path) {
			return s, true
		}
	}
	return Spec{}, false
}

// LanguageID 是 path 的 languageId；不归它管时为 ""。
func (s Spec) LanguageID(path string) string {
	return s.LangIDs[strings.ToLower(filepath.Ext(path))]
}

// Handles 说明 path 归不归它管。
func (s Spec) Handles(path string) bool { return s.LanguageID(path) != "" }

// key 是共享进程用的键：名字、命令、覆盖的环境都一样的才共用。
func (s Spec) key() string {
	h := fnv.New64a()
	for _, kv := range s.Env {
		h.Write([]byte(kv))
		h.Write([]byte{0})
	}
	return s.Name + "\x00" + strings.Join(s.Cmd, "\x01") + "\x00" + string(h.Sum(nil))
}

// Resolve 是 specs 里管文件 path 的那个（主服务器）：自定义的优先（几个都管时取名字最小的），然后是内置的（按 specs
// 里的顺序）；附加的（Extra）不算。specs 是 app 现在认的集合（开着的内置服务器，命令换成用户填的，加上自定义的；
// 见 Manager.SetSpecs）。附加的服务器见 Extras。
func Resolve(specs []Spec, path string) (Spec, bool) {
	best := -1
	for i, s := range specs {
		if s.Custom && s.Handles(path) && (best < 0 || s.Name < specs[best].Name) {
			best = i
		}
	}
	if best >= 0 {
		return specs[best], true
	}
	for _, s := range specs {
		if !s.Custom && !s.Extra && s.Handles(path) {
			return s, true
		}
	}
	return Spec{}, false
}

// Extras 是 specs 里会跟着主服务器一起拿到文件 path 的附加服务器（Extra）：编辑器语言 lang 在它的 Langs 里、又管这个
// 扩展名的，按 specs 里的顺序。主服务器是谁（内置的、自定义的、没有）都不影响。
func Extras(specs []Spec, path, lang string) []Spec {
	var out []Spec
	for _, s := range specs {
		if s.Extra && slices.Contains(s.Langs, lang) && s.Handles(path) {
			out = append(out, s)
		}
	}
	return out
}

// ---- 自定义服务器 ----

// Custom 是用户在设置里填的一个自定义服务器（存在用户自己的 state.json 里，不从仓库读）。
type Custom struct {
	// Name 是显示的名字，也是 Spec.Name；不能和内置的重名（不分大小写）。
	Name string
	// Command 是程序加参数，按空白切开（strings.Fields），不经过 shell：不展开 ~、$VAR、引号、通配符。
	// 程序带 "/" 时要是绝对路径，否则按登录环境的 PATH 找。
	Command string
	// Exts 是它管的扩展名，带点（".zig"）；大小写不论，存成小写。
	Exts []string
	// LangID 是发给服务器的 languageId；空时每个扩展名用自己去掉点的样子（".zig" → "zig"）。
	LangID string
}

// 自定义服务器的限制。
const (
	MaxCustomName   = 64 // 名字最多几个字符
	MaxCustomExt    = 16 // 一个扩展名（连点）最多几个字节
	MaxCustomExts   = 32 // 最多几个扩展名
	MaxCustomLangID = 64 // languageId 最多几个字节
)

// 自定义服务器填得不对的原因（ValidateCustom 返回的 *CustomError 包着其中一个，用 errors.Is 判断）。
var (
	ErrCustomName        = errors.New("lsp: 自定义服务器没有名字")
	ErrCustomNameBuiltin = errors.New("lsp: 名字和内置的语言服务器重了")
	ErrCustomNameDup     = errors.New("lsp: 名字和别的自定义服务器重了")
	ErrCustomNameBad     = errors.New("lsp: 名字太长或带控制字符")
	ErrCustomCommand     = errors.New("lsp: 没有填命令")
	ErrCustomProgram     = errors.New("lsp: 程序带路径时要写绝对路径")
	ErrCustomNoExt       = errors.New("lsp: 没有填扩展名")
	ErrCustomTooManyExts = errors.New("lsp: 扩展名太多")
	ErrCustomExtDot      = errors.New("lsp: 扩展名要以点开头")
	ErrCustomExtSep      = errors.New("lsp: 扩展名里不能有路径分隔符")
	ErrCustomExtLong     = errors.New("lsp: 扩展名太长")
	ErrCustomExtBad      = errors.New("lsp: 扩展名只能有一个点，不能有空白或控制字符")
	ErrCustomLangID      = errors.New("lsp: languageId 只能用字母、数字和 . _ + -")
)

// CustomError 是自定义服务器的一处问题：Err 是上面的哪一种，Value 是出问题的那个值（名字、程序、扩展名……）。
type CustomError struct {
	Err   error
	Value string
}

func (e *CustomError) Error() string {
	if e.Value == "" {
		return e.Err.Error()
	}
	return e.Err.Error() + "：" + strconv.Quote(e.Value)
}

func (e *CustomError) Unwrap() error { return e.Err }

func customErr(err error, v string) error { return &CustomError{Err: err, Value: v} }

// ValidateCustom 检查 c，返回第一处问题（*CustomError），没问题时为 nil。名字前后的空白、扩展名的大小写不算问题。
// 不查程序在不在（那要登录环境，起的时候按 Missing 报）。
func ValidateCustom(c Custom) error {
	_, err := CustomSpec(c)
	return err
}

// CustomSpec 把 c 变成 Spec：Folders=false（每个根一个进程，不假设它支持多个 workspace folder）、没有 Env、
// InitOptions、Settings、Install，EditCommands 为空（命令一个都不执行），Custom=true。c 不对时返回 ValidateCustom 的错误。
func CustomSpec(c Custom) (Spec, error) {
	name := strings.TrimSpace(c.Name)
	switch {
	case name == "":
		return Spec{}, customErr(ErrCustomName, "")
	case utf8.RuneCountInString(name) > MaxCustomName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return Spec{}, customErr(ErrCustomNameBad, name)
	}
	for _, b := range Specs() {
		if strings.EqualFold(b.Name, name) {
			return Spec{}, customErr(ErrCustomNameBuiltin, name)
		}
	}
	cmd := strings.Fields(c.Command)
	if len(cmd) == 0 {
		return Spec{}, customErr(ErrCustomCommand, "")
	}
	if strings.Contains(cmd[0], "/") && !filepath.IsAbs(cmd[0]) {
		return Spec{}, customErr(ErrCustomProgram, cmd[0])
	}
	if len(c.Exts) > MaxCustomExts {
		return Spec{}, customErr(ErrCustomTooManyExts, strconv.Itoa(len(c.Exts)))
	}
	lid := strings.TrimSpace(c.LangID)
	if len(lid) > MaxCustomLangID || strings.ContainsFunc(lid, func(r rune) bool {
		return !(r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._+-", r)))
	}) {
		return Spec{}, customErr(ErrCustomLangID, lid)
	}
	ids := map[string]string{}
	for _, raw := range c.Exts {
		ext := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case ext == "":
			continue
		case strings.ContainsAny(ext, `/\`):
			return Spec{}, customErr(ErrCustomExtSep, raw)
		case ext[0] != '.':
			return Spec{}, customErr(ErrCustomExtDot, raw)
		case len(ext) > MaxCustomExt:
			return Spec{}, customErr(ErrCustomExtLong, raw)
		case len(ext) < 2 || strings.Count(ext, ".") != 1 || !utf8.ValidString(ext) ||
			strings.ContainsFunc(ext, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
			// 只看最后一个点之后（filepath.Ext），".d.ts" 这样的永远对不上
			return Spec{}, customErr(ErrCustomExtBad, raw)
		}
		id := lid
		if id == "" {
			id = ext[1:]
		}
		ids[ext] = id
	}
	if len(ids) == 0 {
		return Spec{}, customErr(ErrCustomNoExt, "")
	}
	return Spec{Name: name, Cmd: cmd, LangIDs: ids, Custom: true}, nil
}

// CustomSpecs 把用户的自定义服务器都变成 Spec，按名字排序（Resolve 里同一个扩展名名字小的优先）。errs 和 cs 一一对应：
// 不对的那项（含和前面的重名，不分大小写）是它的错误、不进 specs，对的是 nil。
func CustomSpecs(cs []Custom) (specs []Spec, errs []error) {
	errs = make([]error, len(cs))
	seen := map[string]bool{}
	for i, c := range cs {
		sp, err := CustomSpec(c)
		if err == nil && seen[strings.ToLower(sp.Name)] {
			err = customErr(ErrCustomNameDup, sp.Name)
		}
		if err != nil {
			errs[i] = err
			continue
		}
		seen[strings.ToLower(sp.Name)] = true
		specs = append(specs, sp)
	}
	slices.SortFunc(specs, func(a, b Spec) int { return strings.Compare(a.Name, b.Name) })
	return specs, errs
}
