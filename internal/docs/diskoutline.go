package docs

import (
	"os"
	"strings"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是没开着的文件的大纲：开着的是 Doc.Outline，没开的从磁盘读。快速打开的"名字@符号"和工作区符号的索引
// 都用它，各记各的缓存（按 DiskKey）：前者要整棵树（"父 › 子"的路径），只记几个；后者记所有文件，只留名字、小字和行号。

// DiskKey 认出磁盘上一个文件的一个版本：路径、大小、修改时间（纳秒）。
type DiskKey struct {
	Abs   string
	Size  int64
	MTime int64
}

// KeyOf 是 abs 在 fi 那一刻的 DiskKey。
func KeyOf(abs string, fi os.FileInfo) DiskKey {
	return DiskKey{abs, fi.Size(), fi.ModTime().UnixNano()}
}

// StatOutline 看磁盘上的 abs：是普通文件、不超过 outline.MaxBytes 时给出它这一版的 DiskKey。
func StatOutline(abs string) (DiskKey, bool) {
	fi, err := os.Stat(abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > outline.MaxBytes {
		return DiskKey{}, false
	}
	return KeyOf(abs, fi), true
}

// ReadOutline 读盘、解码、解析 abs 的大纲（按 rel 认语言）；读不了、不是普通文件、太大、是二进制为 nil。在后台调。
func ReadOutline(abs, rel string) *outline.Tree {
	text, ok := DiskText(abs, outline.MaxBytes)
	if !ok {
		return nil
	}
	return outline.Build(outline.Parse(rel, text))
}

// DiskText 是没开着的文件 abs 打开以后缓冲区里会是的文字（自动认编码、去掉 BOM、换行都是 \n）：行号、列和编辑器里的对得上。
// 读不了、不是普通文件（命名管道不等）、超过 limit 字节、是二进制时 ok 为假。
func DiskText(abs string, limit int64) (text string, ok bool) {
	data, _, err := files.ReadRegular(abs, limit)
	if err != nil {
		return "", false
	}
	dec := textenc.DecodeWith(data, "", true, false)
	if dec.Enc == textenc.Binary {
		return "", false
	}
	return textenc.LF(strings.TrimPrefix(dec.Text, textenc.BOM)), true
}
