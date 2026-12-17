package docs

import (
	"os"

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
	data, _, err := files.ReadRegular(abs, outline.MaxBytes)
	if err != nil {
		return nil
	}
	dec := textenc.DecodeWith(data, "", true, false)
	if dec.Enc == textenc.Binary {
		return nil
	}
	return outline.Build(outline.Parse(rel, dec.Text))
}
