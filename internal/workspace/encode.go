package workspace

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"
)

// encode.go 用零反射手写 JSON 编码器序列化 state.json，输出与 json.MarshalIndent(st, "", "  ") + "\n" 逐字节一致。

const (
	encHex    = "0123456789abcdef"
	encSpaces = "                                                                "
)

// htmlSafeASCII 标出 ASCII 中无需转义即可直接写入 JSON 字符串的字节（与 Go 标准库 encoding/json 的 htmlSafeSet 一致）。
var htmlSafeASCII = func() [utf8.RuneSelf]bool {
	var t [utf8.RuneSelf]bool
	for c := 0x20; c < utf8.RuneSelf; c++ {
		t[c] = true
	}
	t['"'] = false
	t['\\'] = false
	t['<'] = false
	t['>'] = false
	t['&'] = false
	return t
}()

type stateEnc struct {
	buf   []byte
	keys  []string
	depth int
	err   error
}

// encodeState 把 st 编码为 2 空格缩进、末尾带换行的 JSON，与 json.MarshalIndent(st, "", "  ")+"\n" 逐字节一致。
func encodeState(st State) ([]byte, error) {
	est := 512 + (len(st.Added)+len(st.Hidden)+len(st.Windows))*48
	if st.Shared != nil {
		sh := st.Shared
		est += 1024 + (len(sh.RecentWs)+len(sh.Recent))*48 + len(sh.CommitMsgs)*64 +
			len(sh.SearchHistory)*128 + len(sh.TaskHistory)*80 +
			len(sh.Settings.TermProfiles)*160 + len(sh.Settings.WebHosts)*64 +
			(len(sh.Settings.Formatters)+len(sh.Settings.Linters)+len(sh.Settings.LangServers))*80
	}
	for _, s := range st.Sessions {
		if s == nil {
			est += 32
			continue
		}
		est += 1024 + len(s.Tabs)*320 + (len(s.Open)+len(s.WtOpen)+len(s.Added)+len(s.Hidden))*48 +
			len(s.Dirs)*128 + len(s.Git)*64 + len(s.Groups)*96 + len(s.Terms)*640
	}
	var keyStack [32]string
	e := stateEnc{
		buf:  make([]byte, 0, est),
		keys: keyStack[:0],
	}
	e.writeState(&st)
	if e.err != nil {
		return nil, e.err
	}
	e.buf = append(e.buf, '\n')
	return e.buf, nil
}

func (e *stateEnc) setErr(err error) {
	if e.err == nil {
		e.err = err
	}
}

func (e *stateEnc) indent(depth int) {
	e.buf = append(e.buf, '\n')
	n := depth * 2
	for n > 0 {
		k := min(n, len(encSpaces))
		e.buf = append(e.buf, encSpaces[:k]...)
		n -= k
	}
}

func (e *stateEnc) beginObj() bool {
	e.buf = append(e.buf, '{')
	e.depth++
	return true
}

func (e *stateEnc) endObj(first bool) {
	e.depth--
	if !first {
		e.indent(e.depth)
	}
	e.buf = append(e.buf, '}')
}

func (e *stateEnc) key(first *bool, k string) {
	if *first {
		*first = false
	} else {
		e.buf = append(e.buf, ',')
	}
	e.indent(e.depth)
	e.buf = append(e.buf, '"')
	e.buf = append(e.buf, k...)
	e.buf = append(e.buf, '"', ':', ' ')
}

func (e *stateEnc) dynKey(first *bool, k string) {
	if *first {
		*first = false
	} else {
		e.buf = append(e.buf, ',')
	}
	e.indent(e.depth)
	e.writeString(k)
	e.buf = append(e.buf, ':', ' ')
}

func (e *stateEnc) writeString(s string) {
	e.buf = appendJSONString(e.buf, s)
}

func (e *stateEnc) writeBool(v bool) {
	if v {
		e.buf = append(e.buf, "true"...)
	} else {
		e.buf = append(e.buf, "false"...)
	}
}

func (e *stateEnc) writeInt(v int) {
	e.buf = strconv.AppendInt(e.buf, int64(v), 10)
}

func (e *stateEnc) writeFloat32(v float32) {
	f := float64(v)
	if badFloat(f) {
		e.setErr(fmt.Errorf("json: unsupported value: %s", strconv.FormatFloat(f, 'g', -1, 32)))
		return
	}
	abs := math.Abs(f)
	fmtCh := byte('f')
	if abs != 0 && (float32(abs) < 1e-6 || float32(abs) >= 1e21) {
		fmtCh = 'e'
	}
	e.buf = strconv.AppendFloat(e.buf, f, fmtCh, -1, 32)
	if fmtCh == 'e' {
		n := len(e.buf)
		if n >= 4 && e.buf[n-4] == 'e' && e.buf[n-3] == '-' && e.buf[n-2] == '0' {
			e.buf[n-2] = e.buf[n-1]
			e.buf = e.buf[:n-1]
		}
	}
}

// appendJSONString 按 Go 标准库 encoding/json（escapeHTML=true）的规则把 s 编码为带引号的 JSON 字符串。
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if htmlSafeASCII[b] {
				i++
				continue
			}
			dst = append(dst, s[start:i]...)
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', encHex[b>>4], encHex[b&0xF])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			dst = append(dst, s[start:i]...)
			dst = append(dst, "\ufffd"...)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			dst = append(dst, s[start:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', encHex[c&0xF])
			i += size
			start = i
			continue
		}
		i += size
	}
	dst = append(dst, s[start:]...)
	dst = append(dst, '"')
	return dst
}

func (e *stateEnc) fieldStr(first *bool, k, v string) {
	e.key(first, k)
	e.writeString(v)
}

func (e *stateEnc) fieldStrOmit(first *bool, k, v string) {
	if v == "" {
		return
	}
	e.key(first, k)
	e.writeString(v)
}

func (e *stateEnc) fieldBool(first *bool, k string, v bool) {
	e.key(first, k)
	e.writeBool(v)
}

func (e *stateEnc) fieldBoolOmit(first *bool, k string, v bool) {
	if !v {
		return
	}
	e.key(first, k)
	e.writeBool(true)
}

func (e *stateEnc) fieldInt(first *bool, k string, v int) {
	e.key(first, k)
	e.writeInt(v)
}

func (e *stateEnc) fieldIntOmit(first *bool, k string, v int) {
	if v == 0 {
		return
	}
	e.key(first, k)
	e.writeInt(v)
}

func (e *stateEnc) fieldFloat32Omit(first *bool, k string, v float32) {
	if badFloat(float64(v)) {
		e.writeFloat32(v)
		return
	}
	if v == 0 {
		return
	}
	e.key(first, k)
	e.writeFloat32(v)
}

func (e *stateEnc) writeStringSlice(ss []string) {
	if ss == nil {
		e.buf = append(e.buf, "null"...)
		return
	}
	if len(ss) == 0 {
		e.buf = append(e.buf, "[]"...)
		return
	}
	e.buf = append(e.buf, '[')
	e.depth++
	for i, s := range ss {
		if i > 0 {
			e.buf = append(e.buf, ',')
		}
		e.indent(e.depth)
		e.writeString(s)
	}
	e.depth--
	e.indent(e.depth)
	e.buf = append(e.buf, ']')
}

func (e *stateEnc) fieldStringSliceOmit(first *bool, k string, ss []string) {
	if len(ss) == 0 {
		return
	}
	e.key(first, k)
	e.writeStringSlice(ss)
}

func (e *stateEnc) writeIntSlice(ns []int) {
	if ns == nil {
		e.buf = append(e.buf, "null"...)
		return
	}
	if len(ns) == 0 {
		e.buf = append(e.buf, "[]"...)
		return
	}
	e.buf = append(e.buf, '[')
	e.depth++
	for i, n := range ns {
		if i > 0 {
			e.buf = append(e.buf, ',')
		}
		e.indent(e.depth)
		e.writeInt(n)
	}
	e.depth--
	e.indent(e.depth)
	e.buf = append(e.buf, ']')
}

func (e *stateEnc) fieldStringMapOmit(first *bool, k string, m map[string]string) {
	if len(m) == 0 {
		return
	}
	e.key(first, k)
	mf := e.beginObj()
	if len(m) == 1 {
		for mk, mv := range m {
			e.dynKey(&mf, mk)
			e.writeString(mv)
		}
	} else {
		base := len(e.keys)
		for mk := range m {
			e.keys = append(e.keys, mk)
		}
		end := len(e.keys)
		slices.Sort(e.keys[base:end])
		for i := base; i < end; i++ {
			mk := e.keys[i]
			e.dynKey(&mf, mk)
			e.writeString(m[mk])
		}
		e.keys = e.keys[:base]
	}
	e.endObj(mf)
}

func (e *stateEnc) fieldStringSliceMapOmit(first *bool, k string, m map[string][]string) {
	if len(m) == 0 {
		return
	}
	e.key(first, k)
	mf := e.beginObj()
	if len(m) == 1 {
		for mk, mv := range m {
			e.dynKey(&mf, mk)
			e.writeStringSlice(mv)
		}
	} else {
		base := len(e.keys)
		for mk := range m {
			e.keys = append(e.keys, mk)
		}
		end := len(e.keys)
		slices.Sort(e.keys[base:end])
		for i := base; i < end; i++ {
			mk := e.keys[i]
			e.dynKey(&mf, mk)
			e.writeStringSlice(m[mk])
		}
		e.keys = e.keys[:base]
	}
	e.endObj(mf)
}

func (e *stateEnc) writeState(st *State) {
	first := e.beginObj()
	e.fieldInt(&first, "version", st.Version)
	if st.Shared != nil {
		e.writeSharedFields(&first, st.Shared)
	}
	e.fieldStringSliceOmit(&first, "added", st.Added)
	e.fieldStringSliceOmit(&first, "hidden", st.Hidden)
	e.writePanelsFields(&first, &st.Panels)
	if len(st.Sessions) > 0 {
		e.key(&first, "sessions")
		mf := e.beginObj()
		if len(st.Sessions) == 1 {
			for k, v := range st.Sessions {
				e.dynKey(&mf, k)
				if v == nil {
					e.buf = append(e.buf, "null"...)
				} else {
					e.writeSession(v)
				}
			}
		} else {
			base := len(e.keys)
			for k := range st.Sessions {
				e.keys = append(e.keys, k)
			}
			end := len(e.keys)
			slices.Sort(e.keys[base:end])
			for i := base; i < end; i++ {
				k := e.keys[i]
				e.dynKey(&mf, k)
				if v := st.Sessions[k]; v == nil {
					e.buf = append(e.buf, "null"...)
				} else {
					e.writeSession(v)
				}
			}
			e.keys = e.keys[:base]
		}
		e.endObj(mf)
	}
	e.fieldStringSliceOmit(&first, "windows", st.Windows)
	e.endObj(first)
}

func (e *stateEnc) writeSharedFields(first *bool, sh *Shared) {
	e.fieldStrOmit(first, "appVersion", sh.AppVersion)
	e.fieldStringSliceOmit(first, "recentWs", sh.RecentWs)
	e.fieldStringSliceOmit(first, "recent", sh.Recent)
	e.fieldStringSliceOmit(first, "commitMsgs", sh.CommitMsgs)
	if len(sh.SearchHistory) > 0 {
		e.key(first, "searchHistory")
		e.buf = append(e.buf, '[')
		e.depth++
		for i := range sh.SearchHistory {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.indent(e.depth)
			e.writeSearchEntry(&sh.SearchHistory[i])
		}
		e.depth--
		e.indent(e.depth)
		e.buf = append(e.buf, ']')
	}
	if len(sh.TaskHistory) > 0 {
		e.key(first, "taskHistory")
		e.buf = append(e.buf, '[')
		e.depth++
		for i := range sh.TaskHistory {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.indent(e.depth)
			e.writeTaskRun(&sh.TaskHistory[i])
		}
		e.depth--
		e.indent(e.depth)
		e.buf = append(e.buf, ']')
	}
	e.fieldStrOmit(first, "cloneDir", sh.CloneDir)
	e.key(first, "settings")
	e.writeSettings(&sh.Settings)
}

func (e *stateEnc) writePanelsFields(first *bool, p *Panels) {
	e.fieldBool(first, "sidebar", p.Sidebar)
	e.fieldBool(first, "rightBar", p.RightBar)
	e.fieldBool(first, "bottomBar", p.BottomBar)
	e.fieldStrOmit(first, "sidebarMode", p.SidebarMode)
	e.fieldFloat32Omit(first, "sidebarW", p.SidebarW)
	e.fieldFloat32Omit(first, "rightW", p.RightW)
	e.fieldFloat32Omit(first, "bottomH", p.BottomH)
	e.fieldFloat32Omit(first, "termW", p.TermW)
	e.fieldBoolOmit(first, "unified", p.Unified)
	e.fieldBoolOmit(first, "fullDiff", p.FullDiff)
	e.fieldBoolOmit(first, "diffTrim", p.DiffTrim)
	e.fieldBoolOmit(first, "histAll", p.HistAll)
	e.fieldBoolOmit(first, "histBranches", p.HistBranches)
	e.fieldBoolOmit(first, "histNoGraph", p.HistNoGraph)
	e.fieldBoolOmit(first, "openEditorsFolded", p.OpenEditorsFolded)
}

func (e *stateEnc) writePanels(p *Panels) {
	first := e.beginObj()
	e.writePanelsFields(&first, p)
	e.endObj(first)
}

func (e *stateEnc) writeSettings(s *Settings) {
	first := e.beginObj()
	e.fieldStrOmit(&first, "theme", s.Theme)
	e.fieldStrOmit(&first, "look", s.Look)
	e.fieldStrOmit(&first, "backdrop", s.Backdrop)
	e.fieldStrOmit(&first, "material", s.Material)
	e.fieldStrOmit(&first, "accent", s.Accent)
	e.fieldBoolOmit(&first, "solidSelection", s.SolidSelection)
	e.fieldIntOmit(&first, "zoom", s.Zoom)
	e.fieldIntOmit(&first, "frostOpacity", s.Frost)
	e.fieldBoolOmit(&first, "noDiagrams", s.NoDiagrams)
	e.fieldBoolOmit(&first, "noRemoteImages", s.NoRemoteImages)
	e.fieldBoolOmit(&first, "noPreviewScrollSync", s.NoPreviewSync)
	e.fieldBoolOmit(&first, "noEditorScrollSync", s.NoEditorSync)

	e.fieldStrOmit(&first, "editorFont", s.EditorFont)
	e.fieldFloat32Omit(&first, "editorSize", s.EditorSize)
	e.fieldStrOmit(&first, "indent", s.Indent)
	e.fieldStrOmit(&first, "wrap", s.Wrap)
	e.fieldStrOmit(&first, "whitespace", s.Whitespace)
	e.fieldStrOmit(&first, "autoSave", s.AutoSave)
	e.fieldBoolOmit(&first, "trimTrailing", s.TrimTrailing)
	e.fieldBoolOmit(&first, "finalNewline", s.FinalNewline)
	e.fieldBoolOmit(&first, "noStickyScroll", s.NoStickyScroll)
	e.fieldBoolOmit(&first, "noWordComplete", s.NoWordComplete)
	e.fieldBoolOmit(&first, "noHoverDefinition", s.NoHoverDef)
	e.fieldBoolOmit(&first, "showIgnored", s.ShowIgnored)
	e.fieldBoolOmit(&first, "noLocalHistory", s.NoLocalHistory)
	e.fieldIntOmit(&first, "historyDays", s.HistoryDays)

	e.fieldBoolOmit(&first, "treeNoFollow", s.TreeNoFollow)
	e.fieldBoolOmit(&first, "treeNoCompact", s.TreeNoCompact)
	e.fieldBoolOmit(&first, "treeNoGuides", s.TreeNoGuides)
	e.fieldBoolOmit(&first, "treeNoStatusColors", s.TreeNoStatusColors)
	e.fieldBoolOmit(&first, "treeIconsPlain", s.TreeIconsPlain)
	e.fieldStrOmit(&first, "exclude", s.Exclude)
	e.fieldBoolOmit(&first, "showOpenEditors", s.ShowOpenEditors)

	e.fieldStrOmit(&first, "shell", s.Shell)
	e.fieldStrOmit(&first, "termFont", s.TermFont)
	e.fieldFloat32Omit(&first, "termSize", s.TermSize)
	e.fieldStrOmit(&first, "termTheme", s.TermTheme)
	e.fieldIntOmit(&first, "scrollback", s.Scrollback)
	e.fieldBoolOmit(&first, "termBlink", s.TermBlink)
	e.fieldStrOmit(&first, "termDock", s.TermDock)
	e.fieldBoolOmit(&first, "termDaemon", s.TermDaemon)
	e.fieldBoolOmit(&first, "termOptionAsAlt", s.TermOptionAsAlt)
	e.fieldBoolOmit(&first, "termCopyOnSelect", s.TermCopyOnSelect)
	if len(s.TermProfiles) > 0 {
		e.key(&first, "termProfiles")
		e.buf = append(e.buf, '[')
		e.depth++
		for i := range s.TermProfiles {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.indent(e.depth)
			e.writeTermProfile(&s.TermProfiles[i])
		}
		e.depth--
		e.indent(e.depth)
		e.buf = append(e.buf, ']')
	}
	e.fieldStrOmit(&first, "agentNames", s.AgentNames)
	e.fieldBoolOmit(&first, "noAgentNotify", s.NoAgentNotify)

	e.fieldStrOmit(&first, "pullMode", s.PullMode)
	e.fieldBoolOmit(&first, "autoPush", s.AutoPush)
	e.fieldBoolOmit(&first, "showWorktrees", s.ShowWorktrees)
	e.fieldBoolOmit(&first, "showStashes", s.ShowStashes)
	e.fieldStrOmit(&first, "authorName", s.AuthorName)
	e.fieldStrOmit(&first, "authorEmail", s.AuthorEmail)
	e.fieldBoolOmit(&first, "noInlineBlame", s.NoInlineBlame)
	e.fieldBoolOmit(&first, "noBlameStatus", s.NoBlameStatus)
	if len(s.WebHosts) > 0 {
		e.key(&first, "webHosts")
		e.buf = append(e.buf, '[')
		e.depth++
		for i := range s.WebHosts {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.indent(e.depth)
			e.writeWebHost(&s.WebHosts[i])
		}
		e.depth--
		e.indent(e.depth)
		e.buf = append(e.buf, ']')
	}

	e.fieldBoolOmit(&first, "formatOnSave", s.FormatOnSave)
	e.fieldStringMapOmit(&first, "formatters", s.Formatters)
	e.fieldBoolOmit(&first, "lintOnSave", s.LintOnSave)
	e.fieldStringMapOmit(&first, "linters", s.Linters)

	if len(s.LangServers) > 0 {
		e.key(&first, "languageServers")
		mf := e.beginObj()
		if len(s.LangServers) == 1 {
			for k, v := range s.LangServers {
				e.dynKey(&mf, k)
				e.writeLangServer(&v)
			}
		} else {
			base := len(e.keys)
			for k := range s.LangServers {
				e.keys = append(e.keys, k)
			}
			end := len(e.keys)
			slices.Sort(e.keys[base:end])
			for i := base; i < end; i++ {
				k := e.keys[i]
				v := s.LangServers[k]
				e.dynKey(&mf, k)
				e.writeLangServer(&v)
			}
			e.keys = e.keys[:base]
		}
		e.endObj(mf)
	}
	e.fieldIntOmit(&first, "languageServerIdleMinutes", s.LSPIdle)
	e.fieldStrOmit(&first, "lang", s.Lang)
	e.endObj(first)
}

func (e *stateEnc) writeLangServer(v *LangServer) {
	first := e.beginObj()
	e.fieldBoolOmit(&first, "on", v.On)
	e.fieldStrOmit(&first, "command", v.Cmd)
	e.fieldStringSliceOmit(&first, "extensions", v.Exts)
	e.fieldStrOmit(&first, "languageId", v.LangID)
	e.endObj(first)
}

func (e *stateEnc) writeWebHost(v *WebHost) {
	first := e.beginObj()
	e.fieldStr(&first, "host", v.Host)
	e.fieldStr(&first, "kind", v.Kind)
	e.endObj(first)
}

func (e *stateEnc) writeTermProfile(v *TermProfile) {
	first := e.beginObj()
	e.fieldStr(&first, "name", v.Name)
	e.fieldStr(&first, "shell", v.Shell)
	e.fieldStringSliceOmit(&first, "args", v.Args)
	e.fieldStringSliceOmit(&first, "env", v.Env)
	e.endObj(first)
}

func (e *stateEnc) writeTaskRun(v *TaskRun) {
	first := e.beginObj()
	e.fieldStr(&first, "repo", v.Repo)
	e.fieldStr(&first, "cmd", v.Cmd)
	e.endObj(first)
}

func (e *stateEnc) writeSearchEntry(v *SearchEntry) {
	first := e.beginObj()
	e.fieldStr(&first, "text", v.Text)
	e.fieldBoolOmit(&first, "case", v.Case)
	e.fieldBoolOmit(&first, "word", v.Word)
	e.fieldBoolOmit(&first, "regexp", v.Regexp)
	e.fieldStrOmit(&first, "include", v.Include)
	e.fieldStrOmit(&first, "exclude", v.Exclude)
	e.fieldBoolOmit(&first, "ignored", v.Ignored)
	e.fieldBoolOmit(&first, "big", v.Big)
	e.endObj(first)
}

func (e *stateEnc) writeSession(s *Session) {
	first := e.beginObj()
	e.fieldStringSliceOmit(&first, "added", s.Added)
	e.fieldStringSliceOmit(&first, "hidden", s.Hidden)
	if len(s.Tabs) > 0 {
		e.key(&first, "tabs")
		e.buf = append(e.buf, '[')
		e.depth++
		for i := range s.Tabs {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.indent(e.depth)
			e.writeTab(&s.Tabs[i])
		}
		e.depth--
		e.indent(e.depth)
		e.buf = append(e.buf, ']')
	}
	e.fieldInt(&first, "active", s.Active)
	e.fieldStrOmit(&first, "repo", s.Repo)
	e.fieldStringSliceOmit(&first, "open", s.Open)
	e.fieldStringSliceMapOmit(&first, "dirs", s.Dirs)
	e.fieldStringMapOmit(&first, "git", s.Git)
	e.fieldStringSliceMapOmit(&first, "groups", s.Groups)
	if len(s.Terms) > 0 {
		e.key(&first, "terms")
		mf := e.beginObj()
		if len(s.Terms) == 1 {
			for k, v := range s.Terms {
				e.dynKey(&mf, k)
				if v == nil {
					e.buf = append(e.buf, "null"...)
				} else {
					e.writeTerms(v)
				}
			}
		} else {
			base := len(e.keys)
			for k := range s.Terms {
				e.keys = append(e.keys, k)
			}
			end := len(e.keys)
			slices.Sort(e.keys[base:end])
			for i := base; i < end; i++ {
				k := e.keys[i]
				e.dynKey(&mf, k)
				if v := s.Terms[k]; v == nil {
					e.buf = append(e.buf, "null"...)
				} else {
					e.writeTerms(v)
				}
			}
			e.keys = e.keys[:base]
		}
		e.endObj(mf)
	}
	e.fieldStringSliceOmit(&first, "wtOpen", s.WtOpen)
	if s.Layout != nil {
		e.key(&first, "layout")
		e.writeLayout(s.Layout)
	}
	if s.Panels != nil {
		e.key(&first, "panels")
		e.writePanels(s.Panels)
	}
	e.endObj(first)
}

func (e *stateEnc) writeTab(t *Tab) {
	first := e.beginObj()
	e.fieldStr(&first, "path", t.Path)
	e.fieldStrOmit(&first, "kind", t.Kind)
	e.fieldStrOmit(&first, "repo", t.Repo)
	if t.Change != nil {
		e.key(&first, "change")
		e.writeTabChange(t.Change)
	}
	e.fieldBoolOmit(&first, "pinned", t.Pinned)
	e.fieldBoolOmit(&first, "preview", t.Preview)
	e.fieldIntOmit(&first, "line", t.Line)
	e.fieldIntOmit(&first, "col", t.Col)
	e.fieldIntOmit(&first, "top", t.Top)
	e.fieldStrOmit(&first, "enc", t.Enc)
	e.fieldStrOmit(&first, "lang", t.Lang)
	e.fieldStrOmit(&first, "indent", t.Indent)
	e.fieldIntOmit(&first, "termNum", t.TermNum)
	e.fieldBoolOmit(&first, "hex", t.Hex)
	e.fieldIntOmit(&first, "copy", t.Copy)
	e.endObj(first)
}

func (e *stateEnc) writeTabChange(c *TabChange) {
	first := e.beginObj()
	e.fieldStr(&first, "kind", c.Kind)
	e.fieldStr(&first, "path", c.Path)
	e.fieldStrOmit(&first, "orig", c.Orig)
	e.fieldStrOmit(&first, "code", c.Code)
	e.fieldStrOmit(&first, "sub", c.Sub)
	e.fieldStrOmit(&first, "commit", c.Commit)
	e.fieldStrOmit(&first, "parent", c.Parent)
	e.fieldBoolOmit(&first, "range", c.Range)
	e.endObj(first)
}

func (e *stateEnc) writeLayout(l *Layout) {
	first := e.beginObj()
	if len(l.Tabs) > 0 {
		e.key(&first, "tabs")
		e.writeIntSlice(l.Tabs)
	}
	e.fieldIntOmit(&first, "sel", l.Sel)
	e.fieldBoolOmit(&first, "focus", l.Focus)
	e.fieldBoolOmit(&first, "row", l.Row)
	e.fieldFloat32Omit(&first, "ratio", l.Ratio)
	if l.A != nil {
		e.key(&first, "a")
		e.writeLayout(l.A)
	}
	if l.B != nil {
		e.key(&first, "b")
		e.writeLayout(l.B)
	}
	e.endObj(first)
}

func (e *stateEnc) writeTerms(ts *Terms) {
	first := e.beginObj()
	e.key(&first, "tabs")
	if ts.Tabs == nil {
		e.buf = append(e.buf, "null"...)
	} else if len(ts.Tabs) == 0 {
		e.buf = append(e.buf, "[]"...)
	} else {
		e.buf = append(e.buf, '[')
		e.depth++
		for i := range ts.Tabs {
			if i > 0 {
				e.buf = append(e.buf, ',')
			}
			e.indent(e.depth)
			e.writeTermTab(&ts.Tabs[i])
		}
		e.depth--
		e.indent(e.depth)
		e.buf = append(e.buf, ']')
	}
	e.fieldIntOmit(&first, "active", ts.Active)
	e.endObj(first)
}

func (e *stateEnc) writeTermTab(t *TermTab) {
	first := e.beginObj()
	e.fieldStrOmit(&first, "name", t.Name)
	e.fieldStrOmit(&first, "dir", t.Dir)
	e.fieldStringSliceOmit(&first, "sids", t.Sids)
	if t.Split != nil {
		e.key(&first, "split")
		e.writeTermSplit(t.Split)
	}
	e.fieldBoolOmit(&first, "inEditor", t.InEditor)
	e.fieldIntOmit(&first, "num", t.Num)
	e.endObj(first)
}

func (e *stateEnc) writeTermSplit(s *TermSplit) {
	first := e.beginObj()
	e.fieldBoolOmit(&first, "row", s.Row)
	e.fieldFloat32Omit(&first, "ratio", s.Ratio)
	if s.A != nil {
		e.key(&first, "a")
		e.writeTermSplit(s.A)
	}
	if s.B != nil {
		e.key(&first, "b")
		e.writeTermSplit(s.B)
	}
	e.fieldStrOmit(&first, "dir", s.Dir)
	e.fieldStrOmit(&first, "sid", s.Sid)
	e.fieldStrOmit(&first, "hist", s.Hist)
	e.fieldStrOmit(&first, "profile", s.Profile)
	e.endObj(first)
}
