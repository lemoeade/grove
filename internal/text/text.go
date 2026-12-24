// Package text 是 Grove 用的文字模型：缓冲区、位置、选择、改动、诊断、补全、分词、语言、编辑命令。
// app、ui、docs 只经过这里用这些类型，不直接 import mygo 的 ui/editor（internal/arch 数着）。
//
// 缓冲区包着 mygo 的（buffer.go），值类型是自己的（types.go），整数那几种和不透明的是 mygo 的别名（alias.go，gen.go 生成）。
// 缓冲区从一版到另一版改了哪几处在 since.go，光标、诊断、折叠、排好的行都按它跟上。
package text

//go:generate go run gen.go

import "github.com/egoist/mygo/ui/editor"

// CommandNamed 按英文名找编辑命令（"toggleComment" 这类，CommandName 给的）。
func CommandNamed(name string) (Command, bool) { return editor.CommandNamed(name) }

// LanguageFor 按文件名找语言，找不到是 nil。
func LanguageFor(filename string) *Language { return editor.LanguageFor(filename) }

// LanguageNamed 按语言名找语言。
func LanguageNamed(name string) *Language { return editor.LanguageNamed(name) }

// Languages 是认得的所有语言。
func Languages() []*Language { return editor.Languages() }
