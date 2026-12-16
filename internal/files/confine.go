package files

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
)

// pathErr 是按当前界面语言延迟翻译的哨兵错误（避免包初始化早于 i18n.Set 导致英文界面露出中文）。
type pathErr string

func (e pathErr) Error() string { return i18n.T(string(e)) }

var (
	// ErrOutsideRoot 表示解析后的目标路径超出了仓库根目录。
	ErrOutsideRoot error = pathErr("路径超出仓库根目录")
	// ErrDotGit 表示目标路径（原始路径或解析符号链接后的路径）经过或指向 .git。
	ErrDotGit error = pathErr("不允许访问 .git 目录")
	// ErrNotRegular 表示目标不是普通文件（如 FIFO、设备节点、套接字或目录）。
	ErrNotRegular error = pathErr("不是普通文件")
	// ErrTooLarge 表示目标文件大小超过允许的上限。
	ErrTooLarge error = pathErr("文件太大")
)

// HasDotGit 是路径 rel（/ 和 \ 都当分隔符）里有没有一段是 .git（不分大小写）。
func HasDotGit(rel string) bool {
	for seg := range strings.FieldsFuncSeq(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if runtime.GOOS == "windows" {
			seg = strings.TrimRight(seg, ". ") // 那里 ".git. " 打开的也是 .git
		}
		if strings.EqualFold(seg, ".git") {
			return true
		}
	}
	return false
}

// ConfinedPath 解析 target（相对 root 的或绝对的，后面几段可以还不存在），只放行落在 root 里面、途中和终点都不碰
// .git 的。返回真实的磁盘路径 real 和它相对 root 的斜杠路径 rel（就是 root 时为空）。
func ConfinedPath(root, target string) (real, rel string, err error) {
	if root == "" || target == "" {
		return "", "", ErrOutsideRoot
	}
	if root, err = filepath.Abs(root); err != nil {
		return "", "", err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return "", "", err
	}
	if real, err = resolveNamei(root, target); err != nil {
		return "", "", err
	}
	rel, ok := relWithin(root, real)
	if !ok {
		return "", "", ErrOutsideRoot
	}
	return real, rel, nil
}

// maxSymlinkHops 是最多跟几个符号链接（链接可能绕成圈）。
const maxSymlinkHops = 40

// resolveNamei 像内核那样从左到右一段段走 target，遇到符号链接马上跟过去，返回走到的地方；走到 root 里的 .git 就是
// ErrDotGit。不能先 Clean：link/.. 是链接目标的上级，不是 link 所在的目录。
func resolveNamei(root, target string) (string, error) {
	cur, todo, err := rawSegs(target, filepath.VolumeName(target), filepath.VolumeName(root), runtime.GOOS)
	if err != nil {
		return "", err
	}
	if cur == "" {
		if HasDotGit(target) {
			return "", ErrDotGit
		}
		cur = root
	}
	hops := 0
	for len(todo) > 0 {
		seg := todo[0]
		todo = todo[1:]
		if seg == "." {
			continue
		}
		if seg == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, seg)
		if rel, ok := relWithin(root, next); ok && HasDotGit(rel) {
			return "", ErrDotGit
		}
		fi, err := os.Lstat(next)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		if hops++; hops > maxSymlinkHops {
			return "", errors.New(i18n.T("符号链接层级过多"))
		}
		link, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if link == "" {
			return "", ErrOutsideRoot
		}
		// 没写盘符的从链接所在的盘算起，不是仓库那个盘
		start, segs, err := rawSegs(link, filepath.VolumeName(link), filepath.VolumeName(cur), runtime.GOOS)
		if err != nil {
			return "", err
		}
		if start != "" {
			cur = start
		}
		todo = append(segs, todo...)
	}
	return cur, nil
}

// rawSegs 把没清理过的路径 p 切成一段段（.. 留着）；绝对路径的 start 是它的卷根，相对路径的为空。
// vol 是 p 的卷（filepath.VolumeName），Windows 上 \foo 那样没写盘符的用 curVol；C:foo（那个盘的当前目录）不收。
func rawSegs(p, vol, curVol, goos string) (start string, segs []string, err error) {
	sep := "/"
	isSep := func(r rune) bool { return r == '/' }
	if goos == "windows" {
		sep = `\`
		isSep = func(r rune) bool { return r == '/' || r == '\\' }
	}
	rest := p[len(vol):]
	segs = strings.FieldsFunc(rest, isSep)
	switch {
	case rest != "" && isSep(rune(rest[0])):
		if vol == "" {
			vol = curVol
		}
		return vol + sep, segs, nil
	case vol == "":
		return "", segs, nil
	case rest == "" && isSep(rune(vol[0])): // \\server\share
		return vol + sep, nil, nil
	}
	return "", nil, ErrOutsideRoot
}

// relWithin 是 p 在 root 里面时它相对 root 的斜杠路径（就是 root 时为空）；两个都是清理过的绝对路径。
// macOS、Windows 的文件系统多半不分大小写，root 那段大小写不一样的也算在里面。
func relWithin(root, p string) (string, bool) {
	if len(p) < len(root) {
		return "", false
	}
	head, rest := p[:len(root)], p[len(root):]
	if head != root && (runtime.GOOS != "darwin" && runtime.GOOS != "windows" || !strings.EqualFold(head, root)) {
		return "", false
	}
	if rest != "" && !os.IsPathSeparator(root[len(root)-1]) { // root 是 / 时已经带着分隔符
		if !os.IsPathSeparator(rest[0]) {
			return "", false
		}
		rest = rest[1:]
	}
	return filepath.ToSlash(rest), true
}
