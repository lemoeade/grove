// Package langserver 是语言服务器的目录：内置服务器的名字，和用户自定义服务器的规则（限制、校验、错误）。
// 只依赖标准库：workspace 存设置时按它清理、lsp 起服务器时按它建 Spec，两边不用互相依赖。
// 内置服务器怎么起（命令、设置、扩展名）在 internal/lsp 的 Specs 里；那里的测试检查名字和 Builtins 一致。
package langserver

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 内置服务器的名字。
const (
	Gopls        = "gopls"
	TSServer     = "typescript-language-server"
	Clangd       = "clangd"
	RustAnalyzer = "rust-analyzer"
	TyServer     = "ty"
	Ruff         = "ruff"
)

// Builtins 是全部内置服务器的名字，顺序和 lsp.Specs 一样。
var Builtins = []string{Gopls, TSServer, Clangd, RustAnalyzer, TyServer, Ruff}

// IsBuiltin 说明 name 是内置服务器的名字（大小写要一样）。
func IsBuiltin(name string) bool {
	for _, b := range Builtins {
		if b == name {
			return true
		}
	}
	return false
}

// ---- 自定义服务器 ----

// Custom 是用户在设置里填的一个自定义服务器（存在用户自己的 state.json 里，不从仓库读）。
type Custom struct {
	// Name 是显示的名字，也是 lsp.Spec.Name；不能和内置的重名（不分大小写）。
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

// 自定义服务器填得不对的原因（Validate 返回的 *CustomError 包着其中一个，用 errors.Is 判断）。
var (
	ErrCustomName        = errors.New("自定义服务器没有名字")
	ErrCustomNameBuiltin = errors.New("名字和内置的语言服务器重了")
	ErrCustomNameDup     = errors.New("名字和别的自定义服务器重了")
	ErrCustomNameBad     = errors.New("名字太长或带控制字符")
	ErrCustomCommand     = errors.New("没有填命令")
	ErrCustomProgram     = errors.New("程序带路径时要写绝对路径")
	ErrCustomNoExt       = errors.New("没有填扩展名")
	ErrCustomTooManyExts = errors.New("扩展名太多")
	ErrCustomExtDot      = errors.New("扩展名要以点开头")
	ErrCustomExtSep      = errors.New("扩展名里不能有路径分隔符")
	ErrCustomExtLong     = errors.New("扩展名太长")
	ErrCustomExtBad      = errors.New("扩展名只能有一个点，不能有空白或控制字符")
	ErrCustomLangID      = errors.New("languageId 只能用字母、数字和 . _ + -")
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

// Valid 是检查过的自定义服务器：名字去掉了前后空白，命令切好了，扩展名（小写）到 languageId 的表。
type Valid struct {
	Name    string
	Cmd     []string
	LangIDs map[string]string
}

// Validate 检查 c，返回整理好的样子；不对时返回第一处问题（*CustomError）。名字前后的空白、扩展名的大小写不算问题。
// 不查程序在不在（那要登录环境，起的时候按 lsp.Missing 报）。
func Validate(c Custom) (Valid, error) {
	name := strings.TrimSpace(c.Name)
	switch {
	case name == "":
		return Valid{}, customErr(ErrCustomName, "")
	case utf8.RuneCountInString(name) > MaxCustomName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return Valid{}, customErr(ErrCustomNameBad, name)
	}
	for _, b := range Builtins {
		if strings.EqualFold(b, name) {
			return Valid{}, customErr(ErrCustomNameBuiltin, name)
		}
	}
	cmd := strings.Fields(c.Command)
	if len(cmd) == 0 {
		return Valid{}, customErr(ErrCustomCommand, "")
	}
	if strings.Contains(cmd[0], "/") && !filepath.IsAbs(cmd[0]) {
		return Valid{}, customErr(ErrCustomProgram, cmd[0])
	}
	if len(c.Exts) > MaxCustomExts {
		return Valid{}, customErr(ErrCustomTooManyExts, strconv.Itoa(len(c.Exts)))
	}
	lid := strings.TrimSpace(c.LangID)
	if len(lid) > MaxCustomLangID || strings.ContainsFunc(lid, func(r rune) bool {
		return !(r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._+-", r)))
	}) {
		return Valid{}, customErr(ErrCustomLangID, lid)
	}
	ids := map[string]string{}
	for _, raw := range c.Exts {
		ext := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case ext == "":
			continue
		case strings.ContainsAny(ext, `/\`):
			return Valid{}, customErr(ErrCustomExtSep, raw)
		case ext[0] != '.':
			return Valid{}, customErr(ErrCustomExtDot, raw)
		case len(ext) > MaxCustomExt:
			return Valid{}, customErr(ErrCustomExtLong, raw)
		case len(ext) < 2 || strings.Count(ext, ".") != 1 || !utf8.ValidString(ext) ||
			strings.ContainsFunc(ext, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
			// 只看最后一个点之后（filepath.Ext），".d.ts" 这样的永远对不上
			return Valid{}, customErr(ErrCustomExtBad, raw)
		}
		id := lid
		if id == "" {
			id = ext[1:]
		}
		ids[ext] = id
	}
	if len(ids) == 0 {
		return Valid{}, customErr(ErrCustomNoExt, "")
	}
	return Valid{Name: name, Cmd: cmd, LangIDs: ids}, nil
}

// Check 是只要错误的 Validate。
func Check(c Custom) error {
	_, err := Validate(c)
	return err
}
