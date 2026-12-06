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
	ErrNotRegular = errors.New("not a regular file")
	// ErrTooLarge 表示目标文件大小超过允许的上限。
	ErrTooLarge = errors.New("file too large")
)

// HasDotGit 报告路径 rel（兼容 / 和 \ 分隔符）里是否有任意一段大小写不敏感地等于 ".git"。
func HasDotGit(rel string) bool {
	if rel == "" {
		return false
	}
	start := 0
	for i := 0; i <= len(rel); i++ {
		if i < len(rel) && rel[i] != '/' && rel[i] != '\\' {
			continue
		}
		seg := rel[start:i]
		if runtime.GOOS == "windows" {
			seg = strings.TrimRight(seg, ". ")
		}
		if strings.EqualFold(seg, ".git") {
			return true
		}
		start = i + 1
	}
	return false
}

// ConfinedPath 按 POSIX namei 语义从左到右逐段解析 target（不提前做词法 Clean/Join，防止 <symlink>/..
// 被词法抵消而绕过越界或 .git 检查），校验最终路径仍在 root 之内且途中与终点均不经过 .git。
// 返回解析后的真实磁盘路径 real 和相对 root 的斜杠路径 rel（等于 root 时 rel 为 ""）。
func ConfinedPath(root, target string) (real, rel string, err error) {
	if root == "" || target == "" {
		return "", "", ErrOutsideRoot
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", "", err
	}
	realRoot = filepath.Clean(realRoot)

	// 先检查未清理的原始输入是否经过 .git（拦住 .git/../foo 或 /repo/.git/../foo）
	targetVol, isAbs, segs, err := parseRawPath(target, filepath.VolumeName(realRoot))
	if err != nil {
		return "", "", err
	}
	if !isAbs {
		if HasDotGit(target) {
			return "", "", ErrDotGit
		}
	} else {
		for _, base := range []string{root, absRoot, realRoot} {
			if rawRel, ok := rawRelative(base, target); ok && HasDotGit(rawRel) {
				return "", "", ErrDotGit
			}
		}
	}

	rootVol, rootPrefix := splitCleanRoot(realRoot)
	volRoot := rootVol
	var prefix []string
	if isAbs {
		volRoot = targetVol
	} else {
		prefix = append(prefix, rootPrefix...)
	}

	finalPath, err := resolveNamei(realRoot, volRoot, prefix, segs)
	if err != nil {
		return "", "", err
	}
	finalPath = filepath.Clean(finalPath)
	rel, ok := relWithin(realRoot, finalPath)
	if !ok {
		return "", "", ErrOutsideRoot
	}
	if HasDotGit(rel) {
		return "", "", ErrDotGit
	}
	return finalPath, rel, nil
}

// maxSymlinkHops 是逐段解析时允许展开符号链接的最大跳数，防止循环链接死循环。
const maxSymlinkHops = 40

// resolveNamei 模拟 POSIX namei 从左到右逐段解析：遇到符号链接立刻 Readlink 并把目标原始段插回队头，
// 绝不提前把 <symlink>/.. 词法抵消；遇到不存在段进入尾段模式，若 .. 退回已存在前缀则重新 Lstat；
// 任意一步落入 realRoot 下且经过 .git 时立刻返回 ErrDotGit。
func resolveNamei(realRoot, volRoot string, prefix, queue []string) (string, error) {
	var tail []string
	hops := 0

	for len(queue) > 0 {
		seg := queue[0]
		queue = queue[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(tail) > 0 {
				tail = tail[:len(tail)-1]
			} else if len(prefix) > 0 {
				prefix = prefix[:len(prefix)-1]
			}
			continue
		}

		if len(tail) > 0 {
			tail = append(tail, seg)
			cand := joinSegs(volRoot, prefix, tail)
			if r, ok := relWithin(realRoot, cand); ok && HasDotGit(r) {
				return "", ErrDotGit
			}
			continue
		}

		next := joinNext(volRoot, prefix, seg)
		if r, ok := relWithin(realRoot, next); ok && HasDotGit(r) {
			return "", ErrDotGit
		}
		fi, lerr := os.Lstat(next)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				tail = append(tail, seg)
				continue
			}
			return "", lerr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return "", errors.New(i18n.T("符号链接层级过多"))
			}
			linkTo, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if linkTo == "" {
				return "", ErrOutsideRoot
			}
			// 用当前卷（volRoot）而非根卷作为驱动器相对根路径的回退卷，防跨盘符号链接切回仓库盘
			linkVol, linkAbs, linkSegs, err := parseRawPath(linkTo, filepath.VolumeName(volRoot))
			if err != nil {
				return "", err
			}
			if linkAbs {
				volRoot = linkVol
				prefix = prefix[:0]
			}
			// 符号链接目标的原始段插在剩余队列前，保持从左到右解析语义
			if len(linkSegs) > 0 {
				nextQueue := make([]string, 0, len(linkSegs)+len(queue))
				nextQueue = append(nextQueue, linkSegs...)
				nextQueue = append(nextQueue, queue...)
				queue = nextQueue
			}
			continue
		}
		prefix = append(prefix, seg)
	}
	return joinSegs(volRoot, prefix, tail), nil
}

// parseRawPath 拆分未清理的路径 p（不折叠 ..），返回卷根、是否绝对路径以及原始路径段。
func parseRawPath(p, fallbackVol string) (volRoot string, isAbs bool, segs []string, err error) {
	if runtime.GOOS == "windows" {
		return parseWinRawPath(p, fallbackVol, filepath.VolumeName(p))
	}
	if strings.HasPrefix(p, "/") {
		return "/", true, splitRawSegs(p[1:]), nil
	}
	return "", false, splitRawSegs(p), nil
}

// parseWinRawPath 按 Windows 规则拆分路径 p（vol 由调用方以 filepath.VolumeName 算出）；
// UNC 共享根（\\server\share）无剩余段时同样合法，纯盘符相对路径（C: / C:foo）仍判越界。
func parseWinRawPath(p, fallbackVol, vol string) (volRoot string, isAbs bool, segs []string, err error) {
	rest := p[len(vol):]
	if vol != "" {
		if len(rest) == 0 {
			if strings.HasPrefix(vol, `\\`) || strings.HasPrefix(vol, "//") {
				return vol + `\`, true, nil, nil
			}
			return "", false, nil, ErrOutsideRoot
		}
		if rest[0] != '/' && rest[0] != '\\' {
			return "", false, nil, ErrOutsideRoot
		}
		return vol + `\`, true, splitRawSegsFor(rest[1:], true), nil
	}
	if len(p) > 0 && (p[0] == '/' || p[0] == '\\') {
		return fallbackVol + `\`, true, splitRawSegsFor(p[1:], true), nil
	}
	return "", false, splitRawSegsFor(p, true), nil
}

// splitCleanRoot 把已清理的绝对路径拆成卷根（如 "/" 或 "C:\\"）和各级目录段。
// 仅在 Windows 上把 '\' 视作路径分隔符，Unix 上保留文件名里的反斜杠。
func splitCleanRoot(cleanAbs string) (volRoot string, segs []string) {
	vol := filepath.VolumeName(cleanAbs)
	volRoot = vol + string(filepath.Separator)
	return volRoot, splitRawSegs(cleanAbs[len(vol):])
}

// splitRawSegs 切出原始路径段（跳过空段与 "."，保留 ".."）；仅 Windows 把 '\' 当分隔符。
func splitRawSegs(s string) []string {
	return splitRawSegsFor(s, runtime.GOOS == "windows")
}

func splitRawSegsFor(s string, win bool) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '/' && (!win || s[i] != '\\') {
			continue
		}
		seg := s[start:i]
		if seg != "" && seg != "." {
			out = append(out, seg)
		}
		start = i + 1
	}
	return out
}

// joinNext 拼接 volRoot + prefix + seg（不调用 filepath.Clean/Join）。
func joinNext(volRoot string, prefix []string, seg string) string {
	var b strings.Builder
	b.WriteString(volRoot)
	for _, p := range prefix {
		b.WriteString(p)
		b.WriteByte(filepath.Separator)
	}
	b.WriteString(seg)
	return b.String()
}

// joinSegs 拼接 volRoot + prefix + tail（不调用 filepath.Clean/Join）。
func joinSegs(volRoot string, prefix, tail []string) string {
	if len(prefix) == 0 && len(tail) == 0 {
		return volRoot
	}
	var b strings.Builder
	b.WriteString(volRoot)
	first := true
	for _, s := range prefix {
		if !first {
			b.WriteByte(filepath.Separator)
		}
		b.WriteString(s)
		first = false
	}
	for _, s := range tail {
		if !first {
			b.WriteByte(filepath.Separator)
		}
		b.WriteString(s)
		first = false
	}
	return b.String()
}

// rawRelative 若 target 原样以 base 开头（后接路径分隔符或结束），返回后面的未清理段。
func rawRelative(base, target string) (string, bool) {
	return rawRelativeFor(base, target, runtime.GOOS)
}

func rawRelativeFor(base, target, goos string) (string, bool) {
	win := goos == "windows"
	trim := "/"
	if win {
		trim = `/\`
	}
	b := strings.TrimRight(base, trim)
	if len(target) < len(b) {
		return "", false
	}
	prefix := target[:len(b)]
	match := prefix == b
	if !match && (goos == "darwin" || win) {
		match = strings.EqualFold(prefix, b)
	}
	if !match {
		return "", false
	}
	rest := target[len(b):]
	if rest == "" {
		return "", true
	}
	if rest[0] == '/' || (win && rest[0] == '\\') {
		return rest[1:], true
	}
	return "", false
}

// relWithin 检查 cleanTarget 是否位于 cleanRoot 之内，返回斜杠分隔的相对路径（相等时返回 ""）。
// darwin / windows 上在精确匹配失败后按大小写不敏感比较根前缀，兼顾 APFS / NTFS。
func relWithin(cleanRoot, cleanTarget string) (string, bool) {
	if rel, err := filepath.Rel(cleanRoot, cleanTarget); err == nil {
		if rel == "." {
			return "", true
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel), true
		}
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return "", false
	}
	sep := string(filepath.Separator)
	r := strings.TrimRight(cleanRoot, sep)
	if r == "" {
		r = sep
	}
	if strings.EqualFold(cleanTarget, cleanRoot) {
		return "", true
	}
	prefix := r + sep
	if r == sep {
		prefix = sep
	}
	if len(cleanTarget) >= len(prefix) && strings.EqualFold(cleanTarget[:len(prefix)], prefix) {
		rel := filepath.ToSlash(cleanTarget[len(prefix):])
		if rel == "" || rel == "." {
			return "", true
		}
		if rel != ".." && !strings.HasPrefix(rel, "../") {
			return rel, true
		}
	}
	return "", false
}
