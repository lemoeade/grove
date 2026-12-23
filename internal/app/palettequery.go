package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/repo"
)

// 这个文件认面板里敲进来、粘进来的是什么：中文输入法的全角前缀、编译器和 grep 的“文件:行:列: 说明”、磁盘路径；
// 还有最近打开的文件里哪些还在。

// halfPrefix 是中文输入法敲出来的开头：都当它的半角。
var halfPrefix = map[rune]string{'：': ":", '》': ">", '〉': ">", '＞': ">", '＠': "@", '＃': "#", '！': "!", '？': "?"}

// fullTail 是末尾的 :行[:列]，冒号可以是全角的。
var fullTail = regexp.MustCompile(`(?:[:\x{ff1a}]\d*)+$`)

// paletteQuery 是输入 text 照半角写的样子；输入框里的字不动。中间的只认“名字＠符号”和末尾的“：行号”：文件名里本来就能有全角的标点。
func paletteQuery(text string) string {
	if r, n := utf8.DecodeRuneInString(text); halfPrefix[r] != "" {
		text = halfPrefix[r] + text[n:]
	}
	text = strings.ReplaceAll(text, "＠", "@")
	if at := fullTail.FindStringIndex(text); at != nil {
		text = text[:at[0]] + strings.ReplaceAll(text[at[0]:], string('：'), ":")
	}
	return text
}

// query 是面板现在找的：半角写的输入。改名、代码操作时输入不分模式，照原样。
func (p *PaletteState) query() string {
	if p.Mode() != PaletteNormal {
		return p.Text
	}
	return paletteQuery(p.Text)
}

// message 是编译器、grep 的一行：文件:行[:列]: 说明。行号后面要有冒号：“notes 10:30 meeting.md”不是。
var message = regexp.MustCompile(`^((?:[A-Za-z]:)?[^:]+:\d+(?::\d+)?):\s*\D.*$`)

// dropMessage 去掉粘来的一行里“文件:行:列”后面的说明。
func dropMessage(text string) string {
	if m := message.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return text
}

// isPath 是 text 写得像磁盘路径，而不是要找的名字。
func isPath(text string) bool {
	return filepath.IsAbs(text) || strings.HasPrefix(text, "~/") || strings.HasPrefix(text, "./") || strings.HasPrefix(text, "../") ||
		strings.HasPrefix(text, "file://")
}

// pathItem 是路径 text（能带 :行[:列]）指着的文件那一行，仓库外的也行；./ 和 ../ 先从当前文件的目录、再从每个仓库的根算起。
// 没有这个文件、是目录时 ok 为假。
func (pa PaletteMod) pathItem(text string) (it PaletteItem, ok bool) {
	dirs := []string{""}
	if strings.HasPrefix(text, ".") {
		dirs = nil
		if d := pa.a.Ed().CurrentDoc(); d != nil && d.IsFile() && d.Abs != "" {
			dirs = append(dirs, filepath.Dir(d.Abs))
		}
		if r := pa.a.Ws.Current(); r != nil {
			dirs = append(dirs, r.Root)
		}
		for _, r := range pa.a.Ws.Repos {
			dirs = append(dirs, r.Root)
		}
	}
	for _, dir := range dirs {
		if it, ok = pa.a.MD().fileItem(dir, text); ok {
			return it, true
		}
	}
	return it, false
}

// plainPath 去掉没找着的路径开头的 ./、../、~/：剩下的当名字找。
func plainPath(text string) string {
	for {
		i := strings.IndexByte(text, '/')
		if i < 0 || i > 2 || strings.Trim(text[:i], ".~") != "" || i == 0 {
			return text
		}
		text = text[i+1:]
	}
}

// fileRow 是仓库 r 里的文件 rel 列成的一行。
func (pa PaletteMod) fileRow(r *Repo, rel string) PaletteItem {
	text := repo.Path(pa.a.Ws.Repos, r.Name, rel)
	return PaletteItem{Kind: ItemFile, Text: text, Name: strings.LastIndexByte(text, '/') + 1, repo: r, path: rel}
}

// RecentFile 是最近打开过、现在还在的一个文件。
type RecentFile struct {
	Repo *Repo
	Rel  string
	Abs  string
}

// RecentFiles 是最近打开过的文件，新的在前：不在这个工作区里的、已经删掉的不算。每一拍都可能问（起始页）：在文件列表里的就是在，
// 不在列表里的（Git 忽略的、刚删的）才看一眼磁盘，记到文件列表下次变。
func (pa PaletteMod) RecentFiles() (out []RecentFile) {
	p := pa.st()
	for _, abs := range pa.a.W.Shared.Recent {
		r, rel := pa.a.Ws.repoOfPath(abs)
		if r == nil {
			continue
		}
		f := FilesOf(r)
		if f.Loaded && !inFileList(f, rel) {
			was, ok := p.onDisk[abs]
			if !ok || was.version != f.Version {
				fi, err := os.Stat(abs)
				was = diskSeen{version: f.Version, ok: err == nil && !fi.IsDir()}
				if p.onDisk == nil {
					p.onDisk = map[string]diskSeen{}
				}
				p.onDisk[abs] = was
			}
			if !was.ok {
				continue
			}
		}
		out = append(out, RecentFile{r, rel, abs})
	}
	return out
}

// diskSeen 是磁盘上有没有一个文件（ok），文件树是 version 那一版时看的。
type diskSeen struct {
	version int
	ok      bool
}

// inFileList 是 rel 在不在文件列表里（files.Tree.Paths）：树里有、又不是“显示被忽略的文件”并进来的。
func inFileList(t *files.Tree, rel string) bool {
	_, ignored := t.Ignored[rel]
	return t.Has(rel) && !ignored
}

// recentItems 是最近打开过的文件，当前标签的除外。
func (pa PaletteMod) recentItems() (items []PaletteItem) {
	cur := ""
	if d := pa.a.Ed().CurrentDoc(); d != nil && d.IsFile() {
		cur = d.Abs
	}
	for _, f := range pa.RecentFiles() {
		if f.Abs != cur {
			it := pa.fileRow(f.Repo, f.Rel)
			it.Recent = len(items) == 0
			items = append(items, it)
		}
	}
	return items
}

// openOutside 打开仓库外的文件（粘来的路径）。
func (pa PaletteMod) openOutside(abs string, j docs.Jump, at bool) {
	d := pa.a.Ed().OpenPath(abs)
	if at {
		pa.a.Ed().jumpIn(d, j, false)
	}
	pa.a.Win().RequestFocus(FocusEditor)
}
