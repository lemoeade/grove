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
}

// 内置服务器的名字。
const (
	Gopls         = "gopls"
	TSServer      = "typescript-language-server"
	Clangd        = "clangd"
	RustAnalyzer  = "rust-analyzer"
	PyrightServer = "pyright"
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
//     tsserver 内存上限 1536 MB、不写日志；不传 --allowLocalPluginLoads（不加载仓库里的插件）。
//   - clangd（C、C++、Objective-C）：每个根一个进程（见 clangdSpec）。
//   - rust-analyzer：一个进程管所有根（见 rustAnalyzerSpec）。
//   - pyright：一个进程管所有根（见 pyrightSpec）。
//
// EditCommands：gopls 的代码操作都带 edit（或 resolve 后带），白名单是空的；typescript-language-server 的重构
// （提取函数 / 常量等）是只带 command 的 "_typescript.applyRefactoring"，执行时它用 workspace/applyEdit 把编辑发回来。
// 这个命令名按 typescript-language-server 的源码写的，本机没装，没有对着真的服务器验证过。
// clangd、rust-analyzer、pyright 见各自的说明。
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
			Install:      "npm install -g typescript-language-server typescript",
			EditCommands: []string{"_typescript.applyRefactoring"},
		},
		clangdSpec(),
		rustAnalyzerSpec(),
		pyrightSpec(),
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

// rustAnalyzerSettings 是 rust-analyzer 的设置（键名按 2025 年的手册）：不跑 build.rs、不展开过程宏（两者都会编译、
// 执行仓库里的代码），保存时不跑 cargo check；cargo metadata 加 --locked（Cargo.lock 缺了或要改时报错而不是改写它）。
func rustAnalyzerSettings() map[string]any {
	return map[string]any{
		"cargo": map[string]any{
			"buildScripts":      map[string]any{"enable": false},
			"metadataExtraArgs": []string{"--locked"},
			"extraEnv":          map[string]any{"CARGO_NET_OFFLINE": "true"},
		},
		"procMacro":    map[string]any{"enable": false},
		"checkOnSave":  false,
		"cachePriming": map[string]any{"enable": false},
	}
}

// rustAnalyzerSpec 是 rust-analyzer（没有对着真的服务器验证过：本机的 rust-analyzer 是 rustup 的代理，没装组件）。
//
//   - 一个进程管所有根（rust-analyzer 支持多个 workspace folder 和 didChangeWorkspaceFolders）。
//   - CARGO_NET_OFFLINE=true：cargo 不联网；RUSTUP_AUTO_INSTALL=0：仓库里的 rust-toolchain.toml 指了没装的工具链时
//     rustup 不去下载（rustup 1.28.1 起认这个变量）。
//   - 设置见 rustAnalyzerSettings；initializationOptions 和 workspace/configuration 都给同一份。
//   - EditCommands 为空：它的代码操作都带 edit（或 resolve 后带）；命令（运行、调试、跳到某处）不改文件。
func rustAnalyzerSpec() Spec {
	return Spec{
		Name:        RustAnalyzer,
		Langs:       []string{"Rust"},
		Cmd:         []string{"rust-analyzer"},
		LangIDs:     map[string]string{".rs": "rust"},
		Folders:     true,
		Env:         []string{"CARGO_NET_OFFLINE=true", "RUSTUP_AUTO_INSTALL=0"},
		InitOptions: rustAnalyzerSettings(),
		Settings:    map[string]any{"rust-analyzer": rustAnalyzerSettings()},
		Install:     "rustup component add rust-analyzer",
	}
}

// pyrightSpec 是 pyright（没有对着真的服务器验证过：本机没装）。一个进程管所有根；只给打开的文件报诊断
// （diagnosticMode=openFilesOnly，不扫整个仓库）。pyright 自带 typeshed，不下载类型桩；它会跑 PATH 上的 python
// 问 sys.path（不执行仓库里的代码）。EditCommands 为空（整理 import 的命令没有验证过会不会走 applyEdit）。
func pyrightSpec() Spec {
	return Spec{
		Name:    PyrightServer,
		Langs:   []string{"Python"},
		Cmd:     []string{"pyright-langserver", "--stdio"},
		LangIDs: map[string]string{".py": "python", ".pyi": "python", ".pyw": "python"},
		Folders: true,
		Settings: map[string]any{"python": map[string]any{"analysis": map[string]any{
			"diagnosticMode": "openFilesOnly", "autoSearchPaths": true,
		}}},
		Install: "npm install -g pyright",
	}
}

// SpecFor 是服务语言 lang 的内置 Spec。
func SpecFor(lang string) (Spec, bool) {
	for _, s := range Specs() {
		if slices.Contains(s.Langs, lang) {
			return s, true
		}
	}
	return Spec{}, false
}

// SpecForPath 是管文件 path（按扩展名）的内置 Spec。
func SpecForPath(path string) (Spec, bool) {
	for _, s := range Specs() {
		if s.Handles(path) {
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

// Resolve 是 specs 里管文件 path 的那个：自定义的优先（几个都管时取名字最小的），然后是内置的（按 specs 里的顺序）。
// specs 是 app 现在认的集合（开着的内置服务器，命令换成用户填的，加上自定义的；见 Manager.SetSpecs）。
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
		if !s.Custom && s.Handles(path) {
			return s, true
		}
	}
	return Spec{}, false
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
