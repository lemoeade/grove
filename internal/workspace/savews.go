package workspace

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
)

// Ext 是工作区文件的扩展名。
const Ext = ".code-workspace"

// FileOf 是目录 dir 里一个工作区文件的内容，里面是 roots 这些仓库，按这个先后（"工作区另存为…"）。
// 在 dir 下面的写相对路径，整个目录挪走了还打得开；别处的写绝对路径。
//
// from 是现在这个工作区文件的内容（打开的是文件夹时为 nil），fromDir 是它在的目录：只换 folders，它的 settings、注释都照抄，
// folders 里原来就有的仓库留着名字（"name"），存在同一个目录里时那一项的原文也不动。
func FileOf(dir string, roots []string, from []byte, fromDir string) ([]byte, error) {
	start, end, items := 0, 0, []folderItem(nil)
	if from != nil {
		var err error
		if start, end, items, err = findFolders(from); err != nil {
			return nil, err
		}
	}
	var list bytes.Buffer
	list.WriteString("[")
	for i, root := range roots {
		if i > 0 {
			list.WriteByte(',')
		}
		list.WriteString("\n\t\t")
		text, err := folderText(dir, root, from, fromDir, items)
		if err != nil {
			return nil, err
		}
		list.Write(text)
	}
	list.WriteString("\n\t]")
	if from == nil {
		return []byte("{\n\t\"folders\": " + list.String() + "\n}\n"), nil
	}
	return bytes.Join([][]byte{from[:start], list.Bytes(), from[end:]}, nil), nil
}

// folderText 是 folders 里仓库 root 那一项。
func folderText(dir, root string, from []byte, fromDir string, items []folderItem) ([]byte, error) {
	f := struct {
		Name string `json:"name,omitempty"`
		Path string `json:"path"`
	}{Path: root}
	if rel, err := filepath.Rel(dir, root); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		f.Path = rel
	}
	for _, it := range items {
		if it.abs(fromDir) == root {
			if dir == fromDir {
				return from[it.from:it.to], nil
			}
			f.Name = it.name
			break
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // 路径里的 & 照写
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}
