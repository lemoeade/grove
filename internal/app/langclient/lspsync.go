package langclient

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// lspSubscribe 第一次用时登记回调：诊断和状态变化都转回主线程，回来时认 wsScope 还活着。
func (lm Mod) lspSubscribe() {
	if lm.st().subbed {
		return
	}
	lm.st().subbed = true
	ws := lm.h.Scope()
	up := ws.Up
	lm.lsp().Subscribe(lm.st(), lsp.Sub{
		Diagnostics: func(ev lsp.Diagnostics) {
			// 换算行列、编辑器里的位置都在后台一次遍历做完（主线程上不拷缓冲区、不扫文字）
			ps, ds := problems.FromLSP(ev)
			up(func() {
				if ws.Alive() {
					lm.lspDiagnostics(ev, ps, ds)
				}
			})
		},
		Changed: func(st lsp.Status) {
			up(func() {
				if ws.Alive() {
					lm.lspChanged(st)
				}
			})
		},
		ApplyEdit: func(req *lsp.ApplyEditRequest) {
			up(func() {
				if !ws.Alive() {
					req.Reply(false, "窗口换了工作区")
					return
				}
				lm.lspApplyEdit(req)
			})
		},
	})
}

// SyncLSP 把 d 交给语言服务器（每帧，跟着 SyncProblems）：登记过、版本没变的什么都不做；语言开着、能交的第一次看见时
// Ensure + Open，改了 Change（整份文本，Manager 防抖），不该交了 Close。
func (lm Mod) SyncLSP(d *docs.Doc) {
	if d == nil || d.Buf == nil || !d.IsFile() {
		return
	}
	lm.LSPCheckSettings()
	ls := lm.st()
	reg := ls.docs[d.Buf]
	ver := d.Buf.Version()
	if reg != nil && reg.set == ls.set && reg.lang == d.Buf.Language() {
		if reg.ver == ver && reg.path == d.Abs {
			lm.lspSweep()
			return
		}
		// 打字快路径：仅版本号递增、路径/根/资格/设置都未变，原地更新版本并直接 Change，免去重新匹配和 reflect.DeepEqual
		if reg.attached() && reg.path == d.Abs && reg.root == d.Root && lspEligible(d) && (d.Root == "" || lm.h.RepoFor(d.Root) != nil) {
			reg.ver = ver
			doc := lm.lspDoc(d, reg)
			for _, s := range reg.servers() {
				s.Change(doc)
			}
			lm.lspSweep()
			return
		}
	}
	lm.lspRegister(d, reg)
	lm.lspSweep()
}

// lspRegister 是 SyncLSP 的慢路：重新判断 d 该不该交、交给哪些（主服务器加附加的），登记或发改动。
// 还是同一个 Spec、同一个路径的服务器接着用（版本变了发 Change），不要了的先 Close，新加的 Ensure + Open。
func (lm Mod) lspRegister(d *docs.Doc, reg *lspReg) {
	ver := d.Buf.Version()
	sp, ok := lm.lspSpecOf(d)
	if d.Loading { // 还在读：先不判断，读好了再来
		return
	}
	extras := lm.lspExtrasOf(d)
	n := &lspReg{path: d.Abs, root: d.Root, ver: ver, set: lm.st().set, lang: d.Buf.Language()}
	// 旧登记里还能接着用的服务器：同一个文件（路径、根没变）、Spec 还是那个
	var old []lspSide
	if reg != nil {
		if reg.srv != nil {
			old = append(old, lspSide{reg.srv, reg.spec})
		}
		old = append(old, reg.extras...)
	}
	keep := reg != nil && reg.path == d.Abs && reg.root == d.Root
	take := func(want lsp.Spec) *lsp.Server {
		for i, o := range old {
			if keep && o.srv != nil && reflect.DeepEqual(o.spec, want) {
				old[i].srv = nil
				return o.srv
			}
		}
		return nil
	}
	var fresh []*lsp.Server // 新加的：旧的都 Close 了以后再 Open
	use := func(want lsp.Spec) *lsp.Server {
		if s := take(want); s != nil {
			if reg.ver != ver {
				s.Change(lm.lspDoc(d, n))
			}
			return s
		}
		lm.lspSubscribe()
		s := lm.lsp().Ensure(lm.st(), want, d.Root)
		fresh = append(fresh, s)
		return s
	}
	if ok {
		n.srv, n.spec = use(sp), sp
	}
	for _, e := range extras {
		n.extras = append(n.extras, lspSide{use(e), e})
	}
	for _, o := range old {
		if o.srv != nil {
			o.srv.Close(d.Buf, reg.path)
		}
	}
	if lm.st().docs == nil {
		lm.st().docs = map[*text.Buffer]*lspReg{}
	}
	lm.st().docs[d.Buf] = n
	for _, s := range fresh {
		s.Open(lm.lspDoc(d, n))
	}
	if len(extras) > 0 {
		lm.h.Problems().LSPDropCoveredLint(d)
	}
}

// lspDoc 是 d 现在的样子（快照，后台 goroutine 里也能读）。
func (lm Mod) lspDoc(d *docs.Doc, reg *lspReg) lsp.Doc {
	snap := d.Buf.Snapshot()
	return lsp.Doc{Owner: lm.st(), Holder: d.Buf, Path: reg.path, Root: reg.root, Version: snap.Version(), Text: snap}
}

// lspSweep 至多一秒一次：关掉已经没有标签拿着的缓冲区的登记，并清理 ticks / outline / hovers / words.docs 的残留引用。
func (lm Mod) lspSweep() {
	ls := lm.st()
	if len(ls.docs) == 0 && len(ls.ticks) == 0 && len(ls.outline) == 0 && len(ls.hovers) == 0 &&
		len(ls.words.docs) == 0 && ls.words.offer == nil && ls.compl.buf == nil && ls.sig.buf == nil {
		return
	}
	now := time.Now()
	if now.Sub(ls.swept) < time.Second {
		return
	}
	ls.swept = now
	all := lm.h.LiveDocs() // 连 Diff 手里的：正在格式化的（lspFormat）别刚登记就关了
	live := make(map[*text.Buffer]bool, len(all))
	liveDocs := make(map[*docs.Doc]bool, len(all))
	for _, d := range all {
		liveDocs[d] = true
		if d.Buf != nil {
			live[d.Buf] = true
		}
	}
	lm.lspForget(func(d *docs.Doc) bool { return !liveDocs[d] }, func(b *text.Buffer) bool { return !live[b] })
}

// lspForget 释放关了的标签（closed）、没有标签拿着了的缓冲区（gone）的登记（服务器收到 didClose）和各种缓存。
func (lm Mod) lspForget(closed func(*docs.Doc) bool, gone func(*text.Buffer) bool) {
	ls := lm.st()
	for b, reg := range ls.docs {
		if gone(b) {
			reg.closeAll(b)
			delete(ls.docs, b)
		}
	}
	maps.DeleteFunc(ls.ticks, func(d *docs.Doc, t *lspTick) bool { return closed(d) || gone(t.buf) || d.Buf != t.buf })
	maps.DeleteFunc(ls.outline, func(b *text.Buffer, _ *lspOutline) bool { return gone(b) })
	maps.DeleteFunc(ls.words.docs, func(d *docs.Doc, _ wordList) bool { return closed(d) })
	if o := ls.words.offer; o != nil && closed(o.d) {
		ls.words.offer = nil
	}
	ls.hovers = slices.DeleteFunc(ls.hovers, func(e lspHoverHit) bool { return gone(e.key.buf) })
	maps.DeleteFunc(ls.hoverWait, func(k lspHoverKey, _ bool) bool { return gone(k.buf) })
	if ls.hoverWant.buf != nil && gone(ls.hoverWant.buf) {
		ls.hoverWant = lspHoverKey{}
	}
	if c := &ls.compl; c.d != nil && (closed(c.d) || gone(c.buf)) {
		lm.lspCancelCompl()
	}
	if s := &ls.sig; s.d != nil && (closed(s.d) || gone(s.buf)) {
		lm.lspCloseSig()
	}
}

// LSPRelease 是标签 d 关了（RemoveDoc）：释放按标签记的缓存；没有别的标签拿着它的缓冲区时，缓冲区的登记、缓存和问题锚点
// 也释放。
func (lm Mod) LSPRelease(d *docs.Doc) {
	if d == nil {
		return
	}
	last := d.Buf != nil && !slices.ContainsFunc(lm.h.AllDocs(), func(o *docs.Doc) bool { return o != d && o.Buf == d.Buf })
	lm.lspForget(func(o *docs.Doc) bool { return o == d }, func(b *text.Buffer) bool { return last && b == d.Buf })
	if last {
		lm.h.Problems().ReleaseBuf(d.Buf)
	}
}

// LSPSaved 是 d 存好了（refreshSaved）：先把没发的改动发出去，服务器要的话发 didSave。
func (lm Mod) LSPSaved(d *docs.Doc) {
	if d.Buf == nil {
		return
	}
	if reg := lm.st().docs[d.Buf]; reg != nil && reg.attached() {
		reg.ver = d.Buf.Version()
		doc := lm.lspDoc(d, reg)
		for _, s := range reg.servers() {
			s.Save(doc)
		}
	}
}

// LSPDetach 是窗口关了、换工作区（Close）：退订，关掉它登记的文档、去掉只有它要的根。
func (lm Mod) LSPDetach() {
	if lm.st().subbed || len(lm.st().docs) > 0 {
		lm.lsp().Detach(lm.st())
	}
	lm.st().docs, lm.st().subbed = nil, false
	lm.st().hovers, lm.st().hoverWait, lm.st().hoverWant = nil, nil, lspHoverKey{}
	lm.lspCancelCompl()
	lm.lspCloseSig()
	lm.LSPCancelSymbols()
	lm.st().ticks, lm.st().outline = nil, nil
	lm.st().words = wordCache{}
	lm.st().refSeq.Cancel()
	lm.cancelRefactor("窗口换了工作区")
	lm.st().edit.cmdBy = nil
	lm.st().edit.seq.Cancel()
}

// LSPDropRoot 是仓库 root 移出了列表（removeRepo）：关掉这个窗口在它下面登记的文档、去掉这个根（问题由 DropProblems 拿掉）。
func (lm Mod) LSPDropRoot(root string) {
	if !lm.st().subbed && len(lm.st().docs) == 0 {
		return
	}
	lm.lsp().DropRoot(lm.st(), root)
	for b, reg := range lm.st().docs {
		if reg.root == root {
			delete(lm.st().docs, b)
		}
	}
}

// LSPCheckSettings 看设置里的语言服务器变没变（换了表、改了空闲时长）：变了先套到 Manager 上（apply，只套一次），
// 再按新设置重新登记这个窗口的文档（lspResync）。设置改的时候要换一张新表，不要原地改（clampLangServers、LSPToggle 都是新表）。
func (lm Mod) LSPCheckSettings() {
	s := lm.h.Settings()
	p := reflect.ValueOf(s.LangServers).Pointer()
	if p == lm.st().setPtr && s.LSPIdle == lm.st().idle && lm.st().set > 0 {
		return
	}
	first := lm.st().set == 0
	lm.st().setPtr, lm.st().idle = p, s.LSPIdle
	lm.st().set++
	h := lm.lspHub()
	if !maps.EqualFunc(h.applied, s.LangServers, workspace.LangServer.Equal) || h.idle != s.LSPIdle {
		h.apply(s)
	}
	prev := lm.st().specs
	lm.st().specs = h.specs
	if !first {
		lm.lspResync(prev)
	}
}

// lspResync 按新的生效集合整理这个窗口的登记：服务器不在集合里了（关掉、去掉、改了命令或扩展名）的收到 didClose、
// 从登记里拿掉（主服务器、附加的各管各的；一个都不剩的登记整个去掉），下一帧 SyncLSP 按新集合重新判断，交给新的
// 服务器或不交；这些名字报的问题清掉。别的登记也会重新判断一次（set 加了一）：新开的服务器接手它管的已经打开的
// 文件，自定义的抢了内置的扩展名时文件换到自定义的那个，附加的跟着开、关。
func (lm Mod) lspResync(prev []lsp.Spec) {
	cur := lm.st().specs
	for b, reg := range lm.st().docs {
		had := reg.attached()
		if reg.srv != nil && !lsp.HasSpec(cur, reg.spec) {
			reg.srv.Close(b, reg.path)
			reg.srv, reg.spec = nil, lsp.Spec{}
		}
		reg.extras = slices.DeleteFunc(reg.extras, func(e lspSide) bool {
			if lsp.HasSpec(cur, e.spec) {
				return false
			}
			e.srv.Close(b, reg.path)
			return true
		})
		if had && !reg.attached() {
			delete(lm.st().docs, b)
		}
	}
	for _, sp := range prev {
		if !lsp.HasSpec(cur, sp) {
			lm.h.Problems().LSPDrop(sp.Name, "", true)
		}
	}
	lm.st().hovers = nil
}

// lspChanged 是某个服务器的状态变了（主线程）：找不到的在输出栏记一次；停了、重启、崩了、找不到的清掉它的问题。
func (lm Mod) lspChanged(st lsp.Status) {
	h := lm.lspHub()
	h.dirty = true
	if st.State != lsp.Missing && st.State != lsp.Idle {
		delete(h.missing, st.Name) // 起来了（或在起）：找到了
	}
	switch st.State {
	case lsp.Missing:
		h.missing[st.Name] = true
		if !h.noted[st.Name] {
			h.noted[st.Name] = true
			text := ""
			if st.Err != nil {
				text = lspStatusErr(st.Err)
			}
			if sp, ok := lm.h.Env().lspBuiltin(st.Name); ok && sp.Install != "" {
				text += "\n" + i18n.Tf("安装：%s", sp.Install)
			}
			text += "\n" + i18n.T("装好后在命令面板里运行“重启语言服务器”；在那之前跳到定义、悬停按名字找")
			lm.h.Log(nil, i18n.Tf("找不到语言服务器 %s", st.Name), strings.TrimSpace(text), false)
		}
		lm.h.Problems().LSPDrop(st.Name, st.Root, st.Shared)
	case lsp.Stopped, lsp.Failed, lsp.Disabled, lsp.Starting:
		// 每个根一个进程的（clangd、自定义的）：只拿这个进程那个根的。打开仓库外的文件（系统头文件）会起一个根为 ""
		// 的进程，它的状态只管仓库外的文件，不能把所有仓库的都清掉
		lm.h.Problems().LSPDrop(st.Name, st.Root, st.Shared)
	}
}

// ---- 问题 ----

// lspDiagnostics 换掉一个文件里服务器 ev.Server 报的问题（主线程）。对着的是这个窗口的缓冲区时，按服务器算的那一版
// 给这个服务器的问题记下锚点（ds 是后台算好的位置），编辑器沿之后的编辑挪过来。
func (lm Mod) lspDiagnostics(ev lsp.Diagnostics, ps []problems.Problem, ds []text.Diagnostic) {
	if ev.Path == "" {
		return
	}
	if len(ps) > 0 && !lm.LSPOn(ev.Server) {
		return // 关掉之后才到的
	}
	abs := filepath.Clean(ev.Path)
	root, rel, ok := lm.lspDiagHome(ev, abs)
	if !ok && len(ps) > 0 {
		return // 报它的根（或文件所在的仓库）已经移出列表：移除前排着的，不写回来
	}
	if !lm.h.Problems().LSPReplace(ev.Server, abs, root, rel, ps) {
		return // 本来就没有
	}
	b, _ := ev.Holder.(*text.Buffer)
	if at, ok := ev.Text.(text.Snapshot); ok && len(ds) == len(ps) && lm.st().docs[b] != nil {
		lm.h.Problems().LSPAnchor(b, ev.Server, root, rel, at, ds)
	}
}

// lspDiagHome 是 ev 里文件 abs 的问题记在哪个根名下（root 为 "" 是不在仓库里的文件，rel 那时是绝对路径）。
// 每个根一个进程的服务器按报它的那个进程的根记（ev.Root）：进程停了 lspChanged 按 Status.Root 清，根移出列表
// DropProblems 按它清，两个根套着（仓库和它里面的工作树）时也对得上；文件不在那个根下面（系统头文件、别的仓库的）
// 和共用进程的，按文件所在的仓库。ok 为 false 是这份诊断没有着落：进程的根已经不在列表里了，或者文件不在任何仓库里、
// 这个窗口也没把它当仓库外的文件登记着（仓库移除前排进主线程队列的那种）。
func (lm Mod) lspDiagHome(ev lsp.Diagnostics, abs string) (root, rel string, ok bool) {
	if !ev.Shared && ev.Root != "" {
		if lm.h.RepoFor(ev.Root) == nil {
			return "", filepath.ToSlash(abs), false
		}
		if r, err := filepath.Rel(ev.Root, abs); err == nil && r != "." && filepath.IsLocal(r) {
			return ev.Root, filepath.ToSlash(r), true
		}
	}
	if r, rr := lm.h.RepoOfPath(abs); r != nil {
		return r.Root, rr, true
	}
	if b, held := ev.Holder.(*text.Buffer); held {
		if reg := lm.st().docs[b]; reg != nil && reg.root == "" && reg.attached() {
			return "", filepath.ToSlash(abs), true
		}
	}
	for _, reg := range lm.st().docs {
		if reg.root == "" && reg.path == abs && reg.attached() {
			return "", filepath.ToSlash(abs), true
		}
	}
	return "", filepath.ToSlash(abs), false
}

// ---- 请求 ----

// lspReady 是 d 登记了、它的服务器就绪了时的登记（没登记的先登记一次）；不然 nil（走按名字找）。
func (lm Mod) lspReady(d *docs.Doc) *lspReg {
	if d == nil || d.Buf == nil {
		return nil
	}
	lm.SyncLSP(d)
	reg := lm.st().docs[d.Buf]
	if reg == nil || reg.srv == nil || reg.srv.State() != lsp.Ready {
		return nil
	}
	return reg
}

// lspTarget 是跳到定义的一处结果：Line、Col 从 0 起（列按字节）；Text 是那一行（去掉首尾空白，面板里灰着写）。
type lspTarget struct {
	abs       string
	line, col int
	text      string
}

// ask 向服务器问一次，l 里只认最后一次：又问了、工作区换了，旧的连同服务器那头一起取消，也不调 apply。timeout 是时限。
func ask[T any](lm Mod, l *core.Latest, timeout time.Duration, work func(ctx context.Context) (T, error), apply func(T, error)) {
	core.GoLatest(l, lm.h.Scope(), func(ctx context.Context) (T, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return work(ctx)
	}, apply)
}

// lspLocate 问语言服务器 d 里 off 处的定义、实现或类型定义，开过去：服务器没就绪返回 false。
// 回来时工作区、标签、内容、光标有一样变了就丢掉；出错、超时（timeout）、空的叫 none，err 是哪种错（空的为 nil）。
func (lm Mod) lspLocate(at lsp.Place, d *docs.Doc, off int, timeout time.Duration, none func(server string, err error)) bool {
	reg := lm.lspReady(d)
	if reg == nil {
		return false
	}
	doc, open := lm.lspDoc(d, reg), lm.openTexts()
	srv, asked, cur, root := reg.srv, d.Stamp(), d.Caret(), d.Root
	r := lm.h.RepoFor(root)
	ask(lm, &lm.st().defSeq, timeout, func(ctx context.Context) ([]lspTarget, error) {
		res, err := srv.Locate(ctx, at, doc, off)
		return resolveLSPLocations(srv.Name(), res.Locations, res.Encoding, open, lspMaxTargets), err
	}, func(ts []lspTarget, err error) {
		// ⌘点的时候编辑器先叫这里、输入处理完才把光标（点的那个位置）交给标签：光标到了 off 也是没移走
		moved := d.Caret() != cur && d.Caret() != off
		if !asked.Same() || moved || root != "" && lm.h.RepoFor(root) != r {
			return // 等的时候改了、换了、移走了：这次作废
		}
		if err != nil || len(ts) == 0 {
			none(srv.Name(), err)
			return
		}
		note := ""
		switch at {
		case lsp.AtImplementation:
			note = i18n.Tf("%s · %s", i18n.Tn("%d 处实现", len(ts)), srv.Name())
		case lsp.AtTypeDefinition:
			note = i18n.Tf("%s · %s", i18n.Tn("%d 处类型定义", len(ts)), srv.Name())
		}
		lm.lspJump(d, off, ts, note)
	})
	return true
}

// openTexts 是开着的文件现在的文字（按路径）：服务器给的位置对着它们算，没存的改动也算。
func (lm Mod) openTexts() map[string]lsp.Text {
	open := map[string]lsp.Text{}
	for _, od := range lm.h.AllDocs() {
		if od.IsFile() && od.Buf != nil && !od.Loading && od.Abs != "" && open[od.Abs] == nil {
			open[od.Abs] = od.Buf.Snapshot()
		}
	}
	return open
}

// resolveLSPLocations 把语言服务器 server 给的一批位置（定义、引用）读成编辑器里的行列和那一行预览（后台）：
// 开着的文件优先用 open 里的快照，没开的以普通文件安全读盘（同一个文件只读一次，超过 lspMaxBytes 不读，列按字符数近似）；
// 按（文件, 行）去重，最多 limit 处。
func resolveLSPLocations(server string, locs []lsp.Location, enc lsp.Encoding, open map[string]lsp.Text, limit int) []lspTarget {
	type locKey struct {
		abs  string
		line int
	}
	texts := map[string]lsp.Text{}
	boms := map[string]bool{} // 没开着的、开头有 BOM 的（texts 里去掉了）
	mappers := map[string]*lsp.PosMapper{}
	var out []lspTarget
	seen := map[locKey]bool{}
	for _, loc := range locs {
		abs, ok := loc.URI.Path()
		if !ok {
			continue
		}
		abs = filepath.Clean(abs)
		t, ok := texts[abs]
		if !ok {
			if ot, hasOpen := open[abs]; hasOpen {
				t = ot
			} else if b, _, err := files.ReadRegular(abs, lspMaxBytes); err == nil && utf8.Valid(b) {
				var s string
				s, boms[abs] = strings.CutPrefix(string(b), textenc.BOM)
				t = lsp.TextOf(textenc.LF(s)) // 同打开后的缓冲区
			}
			texts[abs] = t
			if t != nil {
				mappers[abs] = lsp.NewPosMapper(t, enc)
			}
		}
		tg := lspTarget{abs: abs, line: loc.Range.Start.Line, col: loc.Range.Start.Character}
		if t != nil {
			pos := loc.Range.Start
			if boms[abs] {
				pos = lsp.TrimBOM(server, pos, enc)
			}
			_, tg.line, tg.col = mappers[abs].ToOffLineCol(pos)
		}
		k := locKey{abs, tg.line}
		if seen[k] {
			continue
		}
		seen[k] = true
		if t != nil { // 这一行已经列了的不取：压成一行的文件里上万处引用，每处都拷一遍整行是处数 × 行长
			tg.text = clip(strings.TrimSpace(t.Slice(t.LineStart(tg.line), t.LineEnd(tg.line))), 160)
		}
		out = append(out, tg)
		if len(out) == limit {
			break
		}
	}
	return out
}

// lspLocationItem 把一处解析好的定义、引用或工作区符号的位置组装成命令面板项（落在仓库内写 仓库/路径:行，否则 ~/…:行）。
func (lm Mod) lspLocationItem(word string, hits []int, t lspTarget, isRef bool) Item {
	it := Item{Kind: ItemSymbol, Text: word, Hits: hits, Detail: t.text, Sym: outline.Var,
		Jump: docs.Jump{Line: t.line, Col: t.col}, Ref: isRef}
	if r, rel := lm.h.RepoOfPath(t.abs); r != nil {
		it.Repo, it.Path, it.Loc = r, rel, repo.Path(lm.h.Repos(), r.Name, rel)+":"+strconv.Itoa(t.line+1)
	} else {
		it.Abs, it.Loc = t.abs, files.Tilde(t.abs)+":"+strconv.Itoa(t.line+1)
	}
	return it
}

// lspWordHits 返回 word 每个字开头的下标，作为面板里的高亮命中位置。
func lspWordHits(word string) []int {
	hits := make([]int, 0, len(word))
	for i := range word {
		hits = append(hits, i)
	}
	return hits
}

// lspJump 跳到定义、实现、类型定义的结果（主线程）：一处直接开，几处开面板，框下面写 note。
func (lm Mod) lspJump(d *docs.Doc, off int, ts []lspTarget, note string) {
	word, _, _ := identAt(d.Buf, off)
	if len(ts) == 1 || word == "" {
		lm.lspOpenTarget(ts[0])
		return
	}
	sites := lm.definitions(word)
	hits := lspWordHits(word)
	items := make([]Item, 0, len(ts))
	for _, t := range ts {
		it := lm.lspLocationItem(word, hits, t, false)
		if i := slices.IndexFunc(sites, func(s defSite) bool { return s.abs == t.abs && s.line == t.line }); i >= 0 {
			it.Sym = sites[i].kind
			if sites[i].detail != "" {
				it.Detail = sites[i].detail
			}
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y Item) int { return cmp.Compare(lspNear(x, d), lspNear(y, d)) })
	lm.h.ShowDefs(word, d, "", items, note)
}

// lspNear 是面板里的先后：这个文件的、同一个仓库的、别的仓库的、仓库外的。
func lspNear(it Item, d *docs.Doc) int {
	switch {
	case it.Repo != nil && it.Repo.Root == d.Root && it.Path == d.Rel:
		return 0
	case it.Repo != nil && it.Repo.Root == d.Root:
		return 1
	case it.Repo != nil:
		return 2
	}
	return 3
}

// lspOpenTarget 打开一处定义：仓库里的照常开（固定标签）；仓库外的（标准库、模块缓存）硬性只读打开（新开的标签才锁，
// 本来就开着的照旧），并提示一声。
func (lm Mod) lspOpenTarget(t lspTarget) {
	j := docs.Jump{Line: t.line, Col: t.col}
	if r, rel := lm.h.RepoOfPath(t.abs); r != nil {
		lm.h.OpenAt(r, rel, j)
		return
	}
	lm.OpenLocked(t.abs, j)
}

// OpenLocked 只读打开仓库外的文件 abs 并跳到 j（跳到定义、面板里选的仓库外那一处）；经过符号链接其实在仓库里的照常打开。
func (lm Mod) OpenLocked(abs string, j docs.Jump) {
	before := lm.h.AllDocs()
	d := lm.h.OpenPath(abs)
	if d == nil {
		return
	}
	if d.Root == "" && !slices.Contains(before, d) {
		d.Locked = true
		d.SetReadOnly(true)
		lm.h.Say(i18n.Tf("%s 不在工作区的仓库里，只读打开", files.Tilde(abs)))
	}
	lm.h.JumpIn(d, j)
}

// LSPHover 是语言服务器给 d 里 off 处的悬停提示：缓存里有（同一个缓冲区同一版同一个词，服务器知道的也没变）就返回；
// 没有就发请求、返回 nil，回来时还是最后要的那个词、标签和内容都没变才在主线程上调 then（then 为 nil 只进缓存，下次悬停用）。
// 设置关了悬停、服务器没就绪、不是名字的都返回 nil、不发请求。
func (lm Mod) LSPHover(d *docs.Doc, off int, then func(*Hover)) *Hover {
	lm.st().hoverWant = lspHoverKey{}
	if lm.h.Settings().NoHoverDef || !CanGoToDefinition(d) {
		return nil
	}
	reg := lm.lspReady(d)
	if reg == nil {
		return nil
	}
	word, from, _ := identAt(d.Buf, off)
	if word == "" {
		return nil
	}
	doc := lm.lspDoc(d, reg)
	key := lspHoverKey{buf: d.Buf, ver: doc.Version, from: from, reg: reg, news: reg.srv.News()}
	lm.st().hoverWant = key
	for _, e := range lm.st().hovers {
		if e.key == key {
			return e.h
		}
	}
	if lm.st().hoverWait[key] {
		return nil
	}
	if lm.st().hoverWait == nil {
		lm.st().hoverWait = map[lspHoverKey]bool{}
	}
	lm.st().hoverWait[key] = true
	srv, ws, asked, name := reg.srv, lm.h.Scope(), d.Stamp(), reg.spec.Name
	timeout := lm.h.Env().LSPTimeout
	core.Go(ws, func(parent context.Context) (*Hover, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.Hover(ctx, doc, off)
		cancel()
		var h *Hover
		if err == nil {
			if code, doc := lspHoverText(res.Contents); code != "" || doc != "" {
				h = &Hover{Start: from, End: from + len(word), Code: code, Doc: doc, Source: name}
				if res.Start >= 0 && res.End > res.Start {
					h.Start, h.End = res.Start, res.End
				}
			}
		}
		return h, err
	}, func(h *Hover, err error) {
		if !ws.Alive() {
			return
		}
		delete(lm.st().hoverWait, key)
		if err != nil && !errors.Is(err, lsp.ErrUnsupported) {
			return // 超时、没就绪：不记，下次再问
		}
		lm.st().hovers = append(lm.st().hovers, lspHoverHit{key, h})
		if n := len(lm.st().hovers); n > lspHoverCache {
			lm.st().hovers = slices.Delete(lm.st().hovers, 0, n-lspHoverCache)
		}
		if then == nil || h == nil || lm.st().hoverWant != key || !asked.Same() {
			return
		}
		then(h)
	})
	return nil
}

// 悬停内容里要去掉的 Markdown。
var (
	mdFence  = regexp.MustCompile("(?m)^[ \t]*(```|~~~)[^\n]*\n((?s:.*?))\n?[ \t]*(```|~~~)[ \t]*$")
	mdLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdAuto   = regexp.MustCompile(`<((?:https?|file)://[^>\s]+)>`)
	mdBold   = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	mdStar   = regexp.MustCompile(`(^|[^\w*])\*([^*\s][^*\n]*)\*`)
	mdUnder  = regexp.MustCompile(`(^|[^\w])_([^_\s][^_\n]*)_($|[^\w])`)
	mdTick   = regexp.MustCompile("`([^`\n]+)`")
	mdHead   = regexp.MustCompile(`(?m)^#{1,6}[ \t]+`)
	mdRule   = regexp.MustCompile(`(?m)^[ \t]*(?:-{3,}|\*{3,}|_{3,})[ \t]*$`)
	mdEscape = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+\\-.!|<>~])")
	mdBlank  = regexp.MustCompile(`\n{3,}`)
)

// lspHoverText 把服务器的悬停内容化成提示里的两段：第一个代码块是声明（Code，等宽字），别的是说明（Doc），去掉链接、强调这些标记；
// 两段一共不超过 lspHoverMax 字节。纯文本的整段算说明。
func lspHoverText(c lsp.MarkupContent) (code, doc string) {
	v := c.Value
	if strings.Contains(v, "\r\n") {
		v = strings.ReplaceAll(v, "\r\n", "\n")
	}
	if c.Kind != "markdown" {
		return "", clip(strings.TrimSpace(v), lspHoverMax)
	}
	if strings.Contains(v, "```") || strings.Contains(v, "~~~") {
		if m := mdFence.FindStringSubmatchIndex(v); m != nil {
			code = strings.TrimRight(v[m[4]:m[5]], " \t\n")
			v = v[:m[0]] + "\n" + v[m[1]:]
		}
		if strings.Contains(v, "```") || strings.Contains(v, "~~~") {
			v = mdFence.ReplaceAllString(v, "$2") // 别的代码块：留里面的字
		}
	}
	if strings.Contains(v, "](") {
		v = mdLink.ReplaceAllString(v, "$1")
	}
	if strings.Contains(v, "://") && strings.IndexByte(v, '<') >= 0 {
		v = mdAuto.ReplaceAllString(v, "$1")
	}
	if strings.Contains(v, "**") || strings.Contains(v, "__") {
		v = mdBold.ReplaceAllString(v, "$1$2")
	}
	if strings.IndexByte(v, '*') >= 0 {
		v = mdStar.ReplaceAllString(v, "$1$2")
	}
	if strings.IndexByte(v, '_') >= 0 {
		v = mdUnder.ReplaceAllString(v, "$1$2$3")
	}
	if strings.IndexByte(v, '`') >= 0 {
		v = mdTick.ReplaceAllString(v, "$1")
	}
	if strings.IndexByte(v, '#') >= 0 {
		v = mdHead.ReplaceAllString(v, "")
	}
	if strings.Contains(v, "---") || strings.Contains(v, "***") || strings.Contains(v, "___") {
		v = mdRule.ReplaceAllString(v, "")
	}
	if strings.IndexByte(v, '\\') >= 0 {
		v = mdEscape.ReplaceAllString(v, "$1")
	}
	if strings.Contains(v, "\n\n\n") {
		v = mdBlank.ReplaceAllString(v, "\n\n")
	}
	code = clip(code, lspHoverMax)
	doc = clip(strings.TrimSpace(v), lspHoverMax-len(code))
	return code, doc
}

// clip 把 s 截到 n 字节以内（按字符边界，截了的末尾加 …）。
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= len("…") {
		return ""
	}
	s = s[:n-len("…")]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}
