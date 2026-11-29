// Package text 是 Grove 用的文字模型：缓冲区、位置、选择、改动、诊断、补全、分词、语言、编辑命令。
// app、ui、docs 只经过这里用这些类型，不直接 import mygo 的 ui/editor（internal/arch 数着）。
//
// 现在（决定 D1-A）它们是 mygo editor 包里数据类型的别名（alias.go 由 gen.go 生成），方法也是 mygo 的；
// 换成 Grove 自己的缓冲区时只换这个包，调用方不用再迁一遍。mygo 的编辑器控件（View、State、DiffState、Theme、
// FindBar……）不在这里，第 5b 阶段整个删掉。
package text

//go:generate go run gen.go

import "github.com/egoist/mygo/ui/editor"

// NewBuffer 建一个内容是 s 的缓冲区。
func NewBuffer(s string) *Buffer { return editor.NewBuffer(s) }

// DefaultBindings 是编辑器默认的快捷键。
func DefaultBindings() []Binding { return editor.DefaultBindings() }

// CommandNamed 按名字找编辑命令（"editor.undo" 这类）。
func CommandNamed(name string) (Command, bool) { return editor.CommandNamed(name) }

// LanguageFor 按文件名找语言，找不到是 nil。
func LanguageFor(filename string) *Language { return editor.LanguageFor(filename) }

// LanguageForText 按文件名和内容（shebang 等）找语言。
func LanguageForText(filename, s string) *Language { return editor.LanguageForText(filename, s) }

// LanguageNamed 按语言名找语言。
func LanguageNamed(name string) *Language { return editor.LanguageNamed(name) }

// Languages 是认得的所有语言。
func Languages() []*Language { return editor.Languages() }

// NewTokenHighlighter 用分词器给一份快照做高亮。
func NewTokenHighlighter(t Tokenizer, s Snapshot) Highlighter {
	return editor.NewTokenHighlighter(t, s)
}

// ParseSnippet 解析 LSP 片段语法。
func ParseSnippet(source string) (*Snippet, error) { return editor.ParseSnippet(source) }

// ParsePatch 解析统一格式的补丁。
func ParsePatch(s string) ([]FilePatch, error) { return editor.ParsePatch(s) }
