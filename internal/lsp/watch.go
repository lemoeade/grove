package lsp

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 文件监视：服务器用 client/registerCapability（method 是 workspace/didChangeWatchedFiles）告诉要看哪些文件，
// 本端记下每次注册的 glob；app 的文件监视看到变化时调 FilesChanged，只把匹配的路径发给服务器。
// 没注册过的服务器什么都不发（gopls 自己不看磁盘，靠这个知道新文件；tsserver 也注册）。

// FileChangeType 是文件变化的种类（协议里的 FileChangeType）。
type FileChangeType int

const (
	FileCreated FileChangeType = 1
	FileChanged FileChangeType = 2
	FileDeleted FileChangeType = 3
)

// FileChange 是 app 看到的一处文件变化。
type FileChange struct {
	Path string // 绝对路径
	Type FileChangeType
}

// FileEvent 是 workspace/didChangeWatchedFiles 里的一项。
type FileEvent struct {
	URI  DocumentURI    `json:"uri"`
	Type FileChangeType `json:"type"`
}

// DidChangeWatchedFilesParams 是 workspace/didChangeWatchedFiles 的参数。
type DidChangeWatchedFilesParams struct {
	Changes []FileEvent `json:"changes"`
}

// MaxWatchedChanges 是一次 FilesChanged 最多发多少项；匹配的比这多（切分支、git checkout 一大片）时改成
// ReloadRoot（让服务器整个重读这个根），不发清单。
const MaxWatchedChanges = 5000

// watcher 是注册里的一个 glob。
type watcher struct {
	pattern   string         // 原样（Status 里数个数、日志用）
	base      string         // RelativePattern 的基准目录（绝对路径）；字符串 glob 时为 ""
	baseSlash string         // 预计算好的 base（/ 分隔且以 / 结尾）；base 为空时为 ""
	re        *regexp.Regexp // 编译好的 glob
	kind      int            // 1 建、2 改、4 删的位组合
}

// matchesPrepared 用预先转成 / 分隔的路径和相对 root 路径匹配，避免在变更×glob 内层循环重复做路径转换与字符串拼接。
func (w watcher) matchesPrepared(pathSlash, relRoot string, hasRelRoot bool, t FileChangeType) bool {
	if w.kind&(1<<(t-1)) == 0 {
		return false
	}
	if w.baseSlash != "" {
		if !strings.HasPrefix(pathSlash, w.baseSlash) {
			return false
		}
		return w.re.MatchString(pathSlash[len(w.baseSlash):])
	}
	if w.re.MatchString(pathSlash) {
		return true
	}
	return hasRelRoot && w.re.MatchString(relRoot)
}

// matches 说明 path（绝对路径）的 t 变化该不该发给服务器；root 是这次变化所在的根，字符串 glob 也按相对它的路径试。
func (w watcher) matches(path, root string, t FileChangeType) bool {
	if w.kind&(1<<(t-1)) == 0 {
		return false
	}
	pathSlash := filepath.ToSlash(path)
	var relRoot string
	hasRelRoot := false
	if w.baseSlash == "" && root != "" {
		relRoot, hasRelRoot = relTo(pathSlash, filepath.ToSlash(root))
	}
	return w.matchesPrepared(pathSlash, relRoot, hasRelRoot, t)
}

// relTo 是 path 相对 base 的路径（用 /）；不在 base 里时 ok 为 false。
func relTo(path, base string) (string, bool) {
	base = strings.TrimSuffix(base, "/")
	if !strings.HasPrefix(path, base+"/") {
		return "", false
	}
	return path[len(base)+1:], true
}

// watchedFilesOptions 是 didChangeWatchedFiles 的 registerOptions。
type watchedFilesOptions struct {
	Watchers []struct {
		GlobPattern json.RawMessage `json:"globPattern"`
		Kind        *int            `json:"kind"`
	} `json:"watchers"`
}

// parseWatchers 解一次注册的 registerOptions；解不开的 glob 跳过（记日志由调用方做）。
func parseWatchers(opts json.RawMessage) (out []watcher, bad []string) {
	if isNull(opts) {
		return nil, nil
	}
	var o watchedFilesOptions
	if json.Unmarshal(opts, &o) != nil {
		return nil, []string{string(opts)}
	}
	for _, w := range o.Watchers {
		kind := 7
		if w.Kind != nil {
			kind = *w.Kind
		}
		var pat, base string
		var str string
		if json.Unmarshal(w.GlobPattern, &str) == nil {
			pat = str
		} else {
			// RelativePattern：baseUri 是 URI，或者 WorkspaceFolder {uri, name}
			var rp struct {
				BaseURI json.RawMessage `json:"baseUri"`
				Pattern string          `json:"pattern"`
			}
			if json.Unmarshal(w.GlobPattern, &rp) != nil {
				bad = append(bad, string(w.GlobPattern))
				continue
			}
			var u string
			if json.Unmarshal(rp.BaseURI, &u) != nil {
				var wf WorkspaceFolder
				json.Unmarshal(rp.BaseURI, &wf)
				u = string(wf.URI)
			}
			p, ok := DocumentURI(u).Path()
			if !ok {
				bad = append(bad, string(w.GlobPattern))
				continue
			}
			pat, base = rp.Pattern, p
		}
		re, err := Glob(pat)
		if err != nil {
			bad = append(bad, pat)
			continue
		}
		var baseSlash string
		if base != "" {
			baseSlash = strings.TrimSuffix(filepath.ToSlash(base), "/") + "/"
		}
		out = append(out, watcher{pattern: pat, base: base, baseSlash: baseSlash, re: re, kind: kind})
	}
	return out, bad
}

// Glob 把 LSP 的 glob 编译成正则（整串匹配，路径分隔符是 /）：* 是一段里的任意字符，? 是一段里的一个字符，
// ** 是任意多段（包括零段），{a,b} 是二选一（可以嵌套），[abc] / [a-z] / [!a] 是字符类。
func Glob(pat string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString(`^`)
	depth := 0
	for i := 0; i < len(pat); i++ {
		c := pat[i]
		switch {
		case c == '*' && i+1 < len(pat) && pat[i+1] == '*':
			// ** 后面跟 / 时可以是零段：**/x 匹配 x 和 a/b/x
			atSeg := i == 0 || pat[i-1] == '/' || pat[i-1] == '{' || pat[i-1] == ','
			i++
			for i+1 < len(pat) && pat[i+1] == '*' {
				i++
			}
			if atSeg && i+1 < len(pat) && pat[i+1] == '/' {
				b.WriteString(`(?:.*/)?`)
				i++
			} else {
				b.WriteString(`.*`)
			}
		case c == '*':
			b.WriteString(`[^/]*`)
		case c == '?':
			b.WriteString(`[^/]`)
		case c == '{':
			depth++
			b.WriteString(`(?:`)
		case c == '}' && depth > 0:
			depth--
			b.WriteString(`)`)
		case c == ',' && depth > 0:
			b.WriteString(`|`)
		case c == '[':
			j := i + 1
			if j < len(pat) && (pat[j] == '!' || pat[j] == '^') {
				j++
			}
			if j < len(pat) && pat[j] == ']' {
				j++
			}
			for j < len(pat) && pat[j] != ']' {
				j++
			}
			if j >= len(pat) {
				b.WriteString(`\[`) // 没有配对的 ]：当普通字符
				continue
			}
			body := pat[i+1 : j]
			neg := strings.HasPrefix(body, "!") || strings.HasPrefix(body, "^")
			if neg {
				body = body[1:]
			}
			b.WriteString(`[`)
			if neg {
				b.WriteString(`^/`)
			}
			for _, r := range body {
				if r == '\\' || r == '[' || r == ']' || r == '^' {
					b.WriteByte('\\')
				}
				b.WriteRune(r)
			}
			b.WriteString(`]`)
			i = j
		case c == '\\' && i+1 < len(pat):
			i++
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
		default:
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
		}
	}
	for ; depth > 0; depth-- {
		b.WriteString(`)`)
	}
	b.WriteString(`$`)
	return regexp.Compile(b.String())
}

// onRegister 记下 didChangeWatchedFiles 的注册；别的 method 只记 id。
func (s *Server) onRegister(ss *session, p RegistrationParams) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range p.Registrations {
		ss.regs[r.ID] = r.Method
		if r.Method != MethodDidChangeWatchedFiles {
			continue
		}
		ws, bad := parseWatchers(r.RegisterOptions)
		for _, g := range bad {
			s.logf("看不懂的文件监视 glob：%s", g)
		}
		ss.watchers[r.ID] = ws
	}
}

// UnregistrationParams 是 client/unregisterCapability 的参数（协议里的字段名就拼错成 unregisterations）。
type UnregistrationParams struct {
	Unregisterations []struct {
		ID     string `json:"id"`
		Method string `json:"method"`
	} `json:"unregisterations"`
}

func (s *Server) onUnregister(ss *session, p UnregistrationParams) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range p.Unregisterations {
		delete(ss.regs, u.ID)
		delete(ss.watchers, u.ID)
	}
}

func watchingLocked(ss *session) int {
	n := 0
	for _, ws := range ss.watchers {
		n += len(ws)
	}
	return n
}

// FilesChanged 把 root（一个仓库根）下的文件变化里服务器注册过要看的，用 workspace/didChangeWatchedFiles 发给它。
// 服务器没就绪、没注册过、root 不是它的 folder 时什么都不发；不在 root 下的路径跳过。匹配的超过
// MaxWatchedChanges 时改成 ReloadRoot(root)。返回发了几项、是否改成了重载。不阻塞（匹配在调用方 goroutine 上做，
// 不占锁），任何 goroutine 都能调。
func (s *Server) FilesChanged(root string, changes []FileChange) (sent int, reloaded bool) {
	if root == "" || len(changes) == 0 {
		return 0, false
	}
	s.mu.Lock()
	ss := s.sess
	if ss == nil || !ss.ready || len(ss.watchers) == 0 || !slices.Contains(ss.folders, root) {
		s.mu.Unlock()
		return 0, false
	}
	var ws []watcher
	for _, list := range ss.watchers {
		ws = append(ws, list...)
	}
	s.mu.Unlock()

	rootSlash := strings.TrimSuffix(filepath.ToSlash(root), "/") + "/"
	var evs []FileEvent
	for _, c := range changes {
		if c.Type < FileCreated || c.Type > FileDeleted || !within(c.Path, root) {
			continue
		}
		pathSlash := filepath.ToSlash(c.Path)
		relRoot, hasRelRoot := "", false
		if strings.HasPrefix(pathSlash, rootSlash) {
			relRoot, hasRelRoot = pathSlash[len(rootSlash):], true
		}
		for _, w := range ws {
			if w.matchesPrepared(pathSlash, relRoot, hasRelRoot, c.Type) {
				evs = append(evs, FileEvent{URI: FileURI(c.Path), Type: c.Type})
				break
			}
		}
		if len(evs) > MaxWatchedChanges {
			s.ReloadRoot(root)
			return 0, true
		}
	}
	if len(evs) == 0 {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess != ss {
		return 0, false
	}
	ss.conn.Notify(MethodDidChangeWatchedFiles, DidChangeWatchedFilesParams{Changes: evs})
	return len(evs), false
}

// ReloadRoot 让服务器整个重读 root（切分支、文件监视溢出时）：支持 didChangeWorkspaceFolders 的共用服务器
// 发一次去掉、一次加上；否则重启进程。服务器没在跑、root 不是它的 folder 时什么都不做。不阻塞。
func (s *Server) ReloadRoot(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.sess
	if ss == nil || !ss.ready || root == "" || !slices.Contains(ss.folders, root) {
		return
	}
	if s.spec.Folders && ss.caps.FolderChanges {
		wf := workspaceFolders([]string{root})
		ss.conn.Notify(MethodDidChangeFolders, DidChangeWorkspaceFoldersParams{Event: WorkspaceFoldersChangeEvent{Added: []WorkspaceFolder{}, Removed: wf}})
		ss.conn.Notify(MethodDidChangeFolders, DidChangeWorkspaceFoldersParams{Event: WorkspaceFoldersChangeEvent{Added: wf, Removed: []WorkspaceFolder{}}})
		s.logf("重新载入 %s", root)
		return
	}
	s.logf("重新载入 %s：重启", root)
	s.restartSessionLocked()
}

// FilesChanged 把 root 下的文件变化转给所有以 root 为 folder 的服务器（见 Server.FilesChanged）。
func (m *Manager) FilesChanged(root string, changes []FileChange) {
	for _, s := range m.list() {
		s.FilesChanged(root, changes)
	}
}

// ReloadRoot 让所有以 root 为 folder 的服务器重读它（见 Server.ReloadRoot）。
func (m *Manager) ReloadRoot(root string) {
	for _, s := range m.list() {
		s.ReloadRoot(root)
	}
}
