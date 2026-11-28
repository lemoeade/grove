package lsp

import (
	"hash/fnv"
	"path/filepath"
	"slices"
	"strings"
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
}

// 内置服务器的名字。
const (
	Gopls    = "gopls"
	TSServer = "typescript-language-server"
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

// Specs 是内置的服务器表（每次返回新的一份，可以随便改）。
//
//   - gopls：一个进程管所有仓库根。GOPROXY=off 不下载模块，GOFLAGS=-mod=readonly 不改 go.mod/go.sum，
//     GOTOOLCHAIN=local 不下载工具链。
//   - typescript-language-server：一个进程（tsserver 按每个文件最近的 tsconfig 建项目）。关掉自动下载 @types（ATA），
//     tsserver 内存上限 1536 MB、不写日志；不传 --allowLocalPluginLoads（不加载仓库里的插件）。
//
// EditCommands：gopls 的代码操作都带 edit（或 resolve 后带），白名单是空的；typescript-language-server 的重构
// （提取函数 / 常量等）是只带 command 的 "_typescript.applyRefactoring"，执行时它用 workspace/applyEdit 把编辑发回来。
// 这个命令名按 typescript-language-server 的源码写的，本机没装，没有对着真的服务器验证过。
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
