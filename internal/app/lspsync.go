package app

import (
	"cmp"
	"context"
	"errors"
	"io"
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
	"github.com/lemoeade/grove/internal/text"
)

// lspSubscribe 第一次用时登记回调：诊断和状态变化都转回主线程，回来时认 wsScope 还活着。
func (lm LSPMod) lspSubscribe() {
	if lm.a.Ws.lsps.subbed {
		return
	}
	lm.a.Ws.lsps.subbed = true
	up, ws := lm.a.W.Update, wsScope(lm.a)
	lm.lsp().Subscribe(lm.a, lsp.Sub{
		Diagnostics: func(ev lsp.Diagnostics) {
			// 换算行列、编辑器里的位置都在后台一次遍历做完（主线程上不拷缓冲区、不扫文字）
			ps, ds := problems.FromLSPWithDiags(ev)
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
func (lm LSPMod) SyncLSP(d *docs.Doc) {
	if d == nil || d.Buf == nil || !d.IsFile() {
		return
	}
	lm.lspCheckSettings()
	ls := &lm.a.Ws.lsps
	reg := ls.docs[d.Buf]
	ver := d.Buf.Version()
	if reg != nil && reg.set == ls.set && reg.lang == d.Buf.Language() {
		if reg.ver == ver && (!reg.attached() || reg.path == d.Abs) {
			lm.lspSweep()
			return
		}
		// 打字快路径：仅版本号递增、路径/根/资格/设置都未变，原地更新版本并直接 Change，免去重新匹配和 reflect.DeepEqual
		if reg.attached() && reg.path == d.Abs && reg.root == d.Root && lspEligible(d) && (d.Root == "" || lm.a.RepoFor(d.Root) != nil) {
			reg.ver = ver
			doc := lm.lspDoc(d, reg)
			if reg.srv != nil {
				reg.srv.Change(doc)
			}
			for _, e := range reg.extras {
				e.srv.Change(doc)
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
func (lm LSPMod) lspRegister(d *docs.Doc, reg *lspReg) {
	ver := d.Buf.Version()
	sp, ok := lm.lspSpecOf(d)
	if d.Loading { // 还在读：先不判断，读好了再来
		return
	}
	extras := lm.lspExtrasOf(d)
	n := &lspReg{path: d.Abs, root: d.Root, ver: ver, set: lm.a.Ws.lsps.set, lang: d.Buf.Language()}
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
		s := lm.lsp().Ensure(lm.a, want, d.Root)
		fresh = append(fresh, s)
		return s
	}
	if ok {
		n.srv, n.name, n.cmd, n.spec = use(sp), sp.Name, strings.Join(sp.Cmd, " "), sp
	}
	for _, e := range extras {
		n.extras = append(n.extras, lspSide{use(e), e})
	}
	for _, o := range old {
		if o.srv != nil {
			o.srv.Close(d.Buf, reg.path)
		}
	}
	if lm.a.Ws.lsps.docs == nil {
		lm.a.Ws.lsps.docs = map[*text.Buffer]*lspReg{}
	}
	lm.a.Ws.lsps.docs[d.Buf] = n
	for _, s := range fresh {
		s.Open(lm.lspDoc(d, n))
	}
	if len(extras) > 0 {
		lm.probs().LSPDropCoveredLint(d)
	}
}

// lspDoc 是 d 现在的样子（快照，后台 goroutine 里也能读）。
func (lm LSPMod) lspDoc(d *docs.Doc, reg *lspReg) lsp.Doc {
	snap := d.Buf.Snapshot()
	return lsp.Doc{Owner: lm.a, Holder: d.Buf, Path: reg.path, Root: reg.root, Version: snap.Version(), Text: snap}
}

// lspSweep 至多一秒一次：关掉已经没有标签拿着的缓冲区的登记，并清理 ticks / outline / hovers / words.docs 的残留引用。
func (lm LSPMod) lspSweep() {
	ls := &lm.a.Ws.lsps
	if len(ls.docs) == 0 && len(ls.ticks) == 0 && len(ls.outline) == 0 && len(ls.hovers) == 0 &&
		len(ls.words.docs) == 0 && ls.words.offer == nil && ls.compl.buf == nil && ls.sig.buf == nil {
		return
	}
	now := time.Now()
	if now.Sub(ls.swept) < time.Second {
		return
	}
	ls.swept = now
	all := lm.edTabs().AllDocs()
	live := make(map[*text.Buffer]bool, len(all))
	liveDocs := make(map[*docs.Doc]bool, len(all))
	for _, d := range all {
		liveDocs[d] = true
		if d.Buf != nil {
			live[d.Buf] = true
		}
	}
	for b, reg := range ls.docs {
		if !live[b] {
			reg.closeAll(b)
			delete(ls.docs, b)
		}
	}
	if len(ls.hovers) > 0 {
		ls.hovers = slices.DeleteFunc(ls.hovers, func(e lspHoverHit) bool { return !live[e.key.buf] })
	}
	for k := range ls.hoverWait {
		if !live[k.buf] {
			delete(ls.hoverWait, k)
		}
	}
	if ls.hoverWant.buf != nil && !live[ls.hoverWant.buf] {
		ls.hoverWant = lspHoverKey{}
	}
	for d := range ls.words.docs {
		if !liveDocs[d] {
			delete(ls.words.docs, d)
		}
	}
	if o := ls.words.offer; o != nil && !liveDocs[o.d] {
		ls.words.offer = nil
	}
	lm.lspSweepTicks(live)
}

// lspRelease 是标签 d 关了（RemoveDoc）：释放按标签记的缓存（ticks / words.docs / words.offer / compl / sig），
// 没有别的标签拿着它的缓冲区时也释放缓冲区的登记、大纲、悬停、补全、签名帮助与问题锚点（服务器收到 didClose）。
func (lm LSPMod) lspRelease(d *docs.Doc) {
	if d == nil {
		return
	}
	ls := &lm.a.Ws.lsps
	delete(ls.ticks, d)
	delete(ls.words.docs, d)
	if ls.words.offer != nil && ls.words.offer.d == d {
		ls.words.offer = nil
	}
	if ls.compl.d == d {
		lm.lspCancelCompl()
	}
	if ls.sig.d == d {
		lm.lspCloseSig()
	}
	b := d.Buf
	if b == nil {
		return
	}
	for _, o := range lm.edTabs().AllDocs() {
		if o != d && o.Buf == b {
			return
		}
	}
	if reg := ls.docs[b]; reg != nil {
		reg.closeAll(b)
		delete(ls.docs, b)
	}
	delete(ls.outline, b)
	if len(ls.hovers) > 0 {
		ls.hovers = slices.DeleteFunc(ls.hovers, func(e lspHoverHit) bool { return e.key.buf == b })
	}
	for k := range ls.hoverWait {
		if k.buf == b {
			delete(ls.hoverWait, k)
		}
	}
	if ls.hoverWant.buf == b {
		ls.hoverWant = lspHoverKey{}
	}
	if ls.compl.buf == b {
		lm.lspCancelCompl()
	}
	if ls.sig.buf == b {
		lm.lspCloseSig()
	}
	lm.probs().ReleaseBuf(b)
}

// lspSaved 是 d 存好了（refreshSaved）：先把没发的改动发出去，服务器要的话发 didSave。
func (lm LSPMod) lspSaved(d *docs.Doc) {
	if d.Buf == nil {
		return
	}
	if reg := lm.a.Ws.lsps.docs[d.Buf]; reg != nil && reg.attached() {
		reg.ver = d.Buf.Version()
		doc := lm.lspDoc(d, reg)
		if reg.srv != nil {
			reg.srv.Save(doc)
		}
		for _, e := range reg.extras {
			e.srv.Save(doc)
		}
	}
}

// lspDetach 是窗口关了、换工作区（Close）：退订，关掉它登记的文档、去掉只有它要的根。
func (lm LSPMod) lspDetach() {
	if lm.a.Ws.lsps.subbed || len(lm.a.Ws.lsps.docs) > 0 {
		lm.lsp().Detach(lm.a)
	}
	lm.a.Ws.lsps.docs, lm.a.Ws.lsps.subbed = nil, false
	lm.a.Ws.lsps.hovers, lm.a.Ws.lsps.hoverWait, lm.a.Ws.lsps.hoverWant = nil, nil, lspHoverKey{}
	lm.lspCancelCompl()
	lm.lspCloseSig()
	lm.lspCancelWsym()
	lm.a.Ws.lsps.ticks, lm.a.Ws.lsps.outline = nil, nil
	lm.a.Ws.lsps.words = wordCache{}
	lm.a.Ws.lsps.refSeq.Cancel()
	lm.cancelRefactor("窗口换了工作区")
	lm.a.Ws.lsps.edit.cmdWait, lm.a.Ws.lsps.edit.cmdBy = 0, nil
	lm.a.Ws.lsps.edit.seq.Cancel()
}

// lspDropRoot 是仓库 root 移出了列表（removeRepo）：关掉这个窗口在它下面登记的文档、去掉这个根（问题由 DropProblems 拿掉）。
func (lm LSPMod) lspDropRoot(root string) {
	if !lm.a.Ws.lsps.subbed && len(lm.a.Ws.lsps.docs) == 0 {
		return
	}
	lm.lsp().DropRoot(lm.a, root)
	for b, reg := range lm.a.Ws.lsps.docs {
		if reg.root == root {
			delete(lm.a.Ws.lsps.docs, b)
		}
	}
}

// lspCheckSettings 看设置里的语言服务器变没变（换了表、改了空闲时长）：变了先套到 Manager 上（apply，只套一次），
// 再按新设置重新登记这个窗口的文档（lspResync）。设置改的时候要换一张新表，不要原地改（clampLangServers、LSPToggle 都是新表）。
func (lm LSPMod) lspCheckSettings() {
	s := &lm.a.W.Shared.Settings
	p := reflect.ValueOf(s.LangServers).Pointer()
	if p == lm.a.Ws.lsps.setPtr && s.LSPIdle == lm.a.Ws.lsps.idle && lm.a.Ws.lsps.set > 0 {
		return
	}
	first := lm.a.Ws.lsps.set == 0
	lm.a.Ws.lsps.setPtr, lm.a.Ws.lsps.idle = p, s.LSPIdle
	lm.a.Ws.lsps.set++
	h := lm.lspHub()
	if !lspSettingsEqual(h.applied, s.LangServers) || h.idle != s.LSPIdle {
		h.apply(s)
	}
	prev := lm.a.Ws.lsps.specs
	lm.a.Ws.lsps.specs = h.specs
	if !first {
		lm.lspResync(prev)
	}
}

// lspResync 按新的生效集合整理这个窗口的登记：服务器不在集合里了（关掉、去掉、改了命令或扩展名）的收到 didClose、
// 从登记里拿掉（主服务器、附加的各管各的；一个都不剩的登记整个去掉），下一帧 SyncLSP 按新集合重新判断，交给新的
// 服务器或不交；这些名字报的问题清掉。别的登记也会重新判断一次（set 加了一）：新开的服务器接手它管的已经打开的
// 文件，自定义的抢了内置的扩展名时文件换到自定义的那个，附加的跟着开、关。
func (lm LSPMod) lspResync(prev []lsp.Spec) {
	cur := lm.a.Ws.lsps.specs
	for b, reg := range lm.a.Ws.lsps.docs {
		had := reg.attached()
		if reg.srv != nil && !lspHasSpec(cur, reg.spec) {
			reg.srv.Close(b, reg.path)
			reg.srv, reg.name, reg.cmd, reg.spec = nil, "", "", lsp.Spec{}
		}
		reg.extras = slices.DeleteFunc(reg.extras, func(e lspSide) bool {
			if lspHasSpec(cur, e.spec) {
				return false
			}
			e.srv.Close(b, reg.path)
			return true
		})
		if had && !reg.attached() {
			delete(lm.a.Ws.lsps.docs, b)
		}
	}
	for _, sp := range prev {
		if !lspHasSpec(cur, sp) {
			lm.lspClear(sp.Name, "", true)
		}
	}
	lm.a.Ws.lsps.hovers = nil
}

// lspChanged 是某个服务器的状态变了（主线程）：找不到的在输出栏记一次；停了、重启、崩了、找不到的清掉它的问题。
func (lm LSPMod) lspChanged(st lsp.Status) {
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
			if sp, ok := lm.a.W.Proc.lspBuiltin(st.Name); ok && sp.Install != "" {
				text += "\n" + i18n.Tf("安装：%s", sp.Install)
			}
			text += "\n" + i18n.T("装好后在命令面板里运行“重启语言服务器”；在那之前跳到定义、悬停按名字找")
			lm.a.Log(nil, i18n.Tf("找不到语言服务器 %s", st.Name), strings.TrimSpace(text), false)
		}
		lm.lspClear(st.Name, st.Root, st.Shared)
	case lsp.Stopped, lsp.Failed, lsp.Disabled, lsp.Starting:
		// 每个根一个进程的（clangd、自定义的）：只拿这个进程那个根的。打开仓库外的文件（系统头文件）会起一个根为 ""
		// 的进程，它的状态只管仓库外的文件，不能把所有仓库的都清掉
		lm.lspClear(st.Name, st.Root, st.Shared)
	}
}

// lspClear 拿掉服务器 name 报的问题：all 为 true 时全部，否则只拿仓库 root 的（"" 是不在仓库里的文件）。
func (lm LSPMod) lspClear(name, root string, all bool) {
	lm.probs().LSPDrop(name, root, all)
}

// ---- 问题 ----

// lspDiagnostics 换掉一个文件里服务器 ev.Server 报的问题（主线程）。对着的是这个窗口的缓冲区时，按服务器算的那一版
// 给这个服务器的问题记下锚点（ds 是后台算好的位置），编辑器沿之后的编辑挪过来。
func (lm LSPMod) lspDiagnostics(ev lsp.Diagnostics, ps []problems.Problem, ds []text.Diagnostic) {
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
	if !lm.probs().LSPReplace(ev.Server, abs, root, rel, ps) {
		return // 本来就没有
	}
	if b, ok := ev.Holder.(*text.Buffer); ok && ev.Text != nil && len(ds) == len(ps) && lm.a.Ws.lsps.docs[b] != nil {
		lm.probs().LSPAnchor(b, ev.Server, root, rel, ev.Text, ds)
	}
}

// lspDiagHome 是 ev 里文件 abs 的问题记在哪个根名下（root 为 "" 是不在仓库里的文件，rel 那时是绝对路径）。
// 每个根一个进程的服务器按报它的那个进程的根记（ev.Root）：进程停了 lspChanged 按 Status.Root 清，根移出列表
// DropProblems 按它清，两个根套着（仓库和它里面的工作树）时也对得上；文件不在那个根下面（系统头文件、别的仓库的）
// 和共用进程的，按文件所在的仓库。ok 为 false 是这份诊断没有着落：进程的根已经不在列表里了，或者文件不在任何仓库里、
// 这个窗口也没把它当仓库外的文件登记着（仓库移除前排进主线程队列的那种）。
func (lm LSPMod) lspDiagHome(ev lsp.Diagnostics, abs string) (root, rel string, ok bool) {
	if !ev.Shared && ev.Root != "" {
		if lm.a.RepoFor(ev.Root) == nil {
			return "", filepath.ToSlash(abs), false
		}
		if r, err := filepath.Rel(ev.Root, abs); err == nil && r != "." && !isUp(r) {
			return ev.Root, filepath.ToSlash(r), true
		}
	}
	if r, rr := lm.a.Ws.repoOfPath(abs); r != nil {
		return r.Root, rr, true
	}
	if b, held := ev.Holder.(*text.Buffer); held {
		if reg := lm.a.Ws.lsps.docs[b]; reg != nil && reg.root == "" && reg.attached() {
			return "", filepath.ToSlash(abs), true
		}
	}
	for _, reg := range lm.a.Ws.lsps.docs {
		if reg.root == "" && reg.path == abs && reg.attached() {
			return "", filepath.ToSlash(abs), true
		}
	}
	return "", filepath.ToSlash(abs), false
}

// ---- 请求 ----

// lspReady 是 d 登记了、它的服务器就绪了时的登记（没登记的先登记一次）；不然 nil（走按名字找）。
func (lm LSPMod) lspReady(d *docs.Doc) *lspReg {
	if d == nil || d.Buf == nil {
		return nil
	}
	lm.SyncLSP(d)
	reg := lm.a.Ws.lsps.docs[d.Buf]
	if reg == nil || reg.srv == nil || reg.srv.State() != lsp.Ready {
		return nil
	}
	return reg
}

// lspTarget 是跳到定义的一处结果：Line、Col 从 0 起（列按字节）；Text 是那一行（去掉首尾空白，面板里灰着写）。
type lspTarget struct {
	abs       string
	pos       lsp.Position
	line, col int
	text      string
}

// lspDefinition 问语言服务器 d 里 off 处的定义（GoToDefinition）：服务器没就绪返回 false（调用的走按名字找）。
// 回来时工作区、标签、内容、光标有一样变了就丢掉；出错、空、超时走按名字找。
func (lm LSPMod) lspDefinition(d *docs.Doc, off int) bool {
	reg := lm.lspReady(d)
	if reg == nil {
		return false
	}
	doc := lm.lspDoc(d, reg)
	srv, ws := reg.srv, wsScope(lm.a)
	buf, dgen, cur, root := d.Buf, d.Gen.Count(), d.Caret(), d.Root
	r := lm.a.RepoFor(root)
	seq := lm.a.Ws.lsps.defSeq.Next()
	timeout := lm.a.W.Proc.LSPTimeout
	core.Go(ws, func(parent context.Context) (lspDef, error) {
		ctx, cancel := context.WithTimeout(parent, timeout)
		res, err := srv.Definition(ctx, doc, off)
		cancel()
		var ts []lspTarget
		if err == nil {
			ts = lspTargets(res)
		}
		return lspDef{res, ts}, err
	}, func(got lspDef, err error) {
		res, ts := got.res, got.ts
		if !ws.Alive() || !lm.a.Ws.lsps.defSeq.Is(seq) {
			return
		}
		// ⌘点的时候编辑器先叫这里、输入处理完才把光标（点的那个位置）交给标签：光标到了 off 也是没移走
		moved := d.Caret() != cur && d.Caret() != off
		if !d.Gen.Is(dgen) || d.Buf != buf || buf.Version() != doc.Version || moved || root != "" && lm.a.RepoFor(root) != r {
			return // 等的时候改了、换了、移走了：这次作废
		}
		if err != nil || len(ts) == 0 {
			lm.goToDefinitionByName(d, off)
			return
		}
		lm.lspJump(d, off, ts, res.Encoding)
	})
	return true
}

// lspDef 是后台问到的定义和读成行列的位置。
type lspDef struct {
	res lsp.Definition
	ts  []lspTarget
}

// resolveLSPLocations 把语言服务器给的一批位置（定义、引用）读成行列和那一行预览（后台）：
// 开着的文件优先用 open 里的快照，没开的以普通文件安全读盘（同一个文件只读一次，超过 lspMaxBytes 不读）；
// 按（文件, 行）去重，最多 limit 处。
func resolveLSPLocations(locs []lsp.Location, enc lsp.Encoding, open map[string]lsp.Text, limit int) []lspTarget {
	type locKey struct {
		abs  string
		line int
	}
	texts := map[string]lsp.Text{}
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
			} else if f, fi, err := files.OpenRegular(abs); err == nil {
				if fi.Size() <= lspMaxBytes {
					if b, rerr := io.ReadAll(io.LimitReader(f, lspMaxBytes+1)); rerr == nil && len(b) <= lspMaxBytes && utf8.Valid(b) {
						t = lsp.TextOf(strings.ReplaceAll(string(b), "\r\n", "\n"))
					}
				}
				_ = f.Close()
			}
			texts[abs] = t
			if t != nil {
				mappers[abs] = lsp.NewPosMapper(t, enc)
			}
		}
		tg := lspTarget{abs: abs, pos: loc.Range.Start, line: loc.Range.Start.Line, col: loc.Range.Start.Character}
		if t != nil {
			_, tg.line, tg.col = mappers[abs].ToOffLineCol(loc.Range.Start)
			tg.text = clip(strings.TrimSpace(t.Slice(t.LineStart(tg.line), t.LineEnd(tg.line))), 160)
		}
		k := locKey{abs, tg.line}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, tg)
		if len(out) == limit {
			break
		}
	}
	return out
}

// lspTargets 把定义的位置读成行列（后台）：同一个文件只读一次，超过 lspMaxBytes 的不读（列按字符数近似）；去重，最多 lspMaxTargets 处。
func lspTargets(res lsp.Definition) []lspTarget {
	return resolveLSPLocations(res.Locations, res.Encoding, nil, lspMaxTargets)
}

// lspLocationItem 把一处解析好的定义或引用位置组装成命令面板项（落在仓库内写 仓库/路径:行，否则 ~/…:行）。
func (lm LSPMod) lspLocationItem(word string, hits []int, t lspTarget, isRef bool) PaletteItem {
	it := PaletteItem{Kind: ItemSymbol, Text: word, Hits: hits, Detail: t.text, Sym: outline.Var,
		jump: docs.Jump{Line: t.line, Col: t.col}, at: true, ref: isRef}
	if r, rel := lm.a.Ws.repoOfPath(t.abs); r != nil {
		it.repo, it.path, it.Loc = r, rel, r.Name+"/"+rel+":"+strconv.Itoa(t.line+1)
	} else {
		it.abs, it.Loc = t.abs, files.Tilde(t.abs)+":"+strconv.Itoa(t.line+1)
	}
	return it
}

// lspWordHits 返回 word 每个字节的下标，作为面板里的高亮命中位置。
func lspWordHits(word string) []int {
	hits := make([]int, len(word))
	for i := range word {
		hits[i] = i
	}
	return hits
}

// lspJump 跳到定义的结果（主线程）：开着的文件按缓冲区重新换算列（没存的改动也算）；一处直接开，几处开面板。
func (lm LSPMod) lspJump(d *docs.Doc, off int, ts []lspTarget, enc lsp.Encoding) {
	allDocs := lm.edTabs().AllDocs()
	for i, t := range ts {
		for _, od := range allDocs {
			if od.IsFile() && od.Abs == t.abs && od.Buf != nil && !od.Loading {
				snap := od.Buf.Snapshot()
				o := lsp.ToOff(snap, t.pos, enc)
				ts[i].line = snap.LineOf(o)
				ts[i].col = o - snap.LineStart(ts[i].line)
				break
			}
		}
	}
	word, _, _ := identAt(d.Buf, off)
	if len(ts) == 1 || word == "" {
		lm.lspOpenTarget(ts[0])
		return
	}
	sites := lm.definitions(word)
	hits := lspWordHits(word)
	items := make([]PaletteItem, 0, len(ts))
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
	slices.SortStableFunc(items, func(x, y PaletteItem) int { return cmp.Compare(lspNear(x, d), lspNear(y, d)) })
	lm.palette().OpenPalette("#" + word)
	lm.palette().showDefs(word, d, "", items, "")
}

// lspNear 是面板里的先后：这个文件的、同一个仓库的、别的仓库的、仓库外的。
func lspNear(it PaletteItem, d *docs.Doc) int {
	switch {
	case it.repo != nil && it.repo.Root == d.Root && it.path == d.Rel:
		return 0
	case it.repo != nil && it.repo.Root == d.Root:
		return 1
	case it.repo != nil:
		return 2
	}
	return 3
}

// lspOpenTarget 打开一处定义：仓库里的照常开（固定标签）；仓库外的（标准库、模块缓存）硬性只读打开（新开的标签才锁，
// 本来就开着的照旧），并提示一声。
func (lm LSPMod) lspOpenTarget(t lspTarget) {
	j := docs.Jump{Line: t.line, Col: t.col}
	if r, rel := lm.a.Ws.repoOfPath(t.abs); r != nil {
		lm.edOpen().OpenAt(r, rel, j, true)
		lm.win().RequestFocus(FocusEditor)
		return
	}
	lm.openLocked(t.abs, j)
}

// openLocked 只读打开仓库外的文件 abs 并跳到 j（跳到定义、面板里选的仓库外那一处）。
func (lm LSPMod) openLocked(abs string, j docs.Jump) {
	before := lm.edTabs().AllDocs()
	d := lm.edOpen().OpenPath(abs)
	if d == nil {
		return
	}
	if !slices.Contains(before, d) {
		d.Locked = true
		d.SetReadOnly(true)
		lm.a.Ws.Toast = i18n.Tf("%s 不在工作区的仓库里，只读打开", files.Tilde(abs))
	}
	lm.edOpen().jumpIn(d, j, false)
	lm.win().RequestFocus(FocusEditor)
}

// LSPHover 是语言服务器给 d 里 off 处的悬停提示：缓存里有（同一个缓冲区同一版同一个词）就返回；没有就发请求、返回 nil，
// 回来时还是最后要的那个词、标签和内容都没变才在主线程上调 then（then 为 nil 只进缓存，下次悬停用）。
// 设置关了悬停、服务器没就绪、不是名字的都返回 nil、不发请求。
func (lm LSPMod) LSPHover(d *docs.Doc, off int, then func(*Hover)) *Hover {
	lm.a.Ws.lsps.hoverWant = lspHoverKey{}
	if lm.a.W.Shared.Settings.NoHoverDef || !CanGoToDefinition(d) {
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
	key := lspHoverKey{buf: d.Buf, ver: doc.Version, from: from, reg: reg}
	lm.a.Ws.lsps.hoverWant = key
	for _, e := range lm.a.Ws.lsps.hovers {
		if e.key == key {
			return e.h
		}
	}
	if lm.a.Ws.lsps.hoverWait[key] {
		return nil
	}
	if lm.a.Ws.lsps.hoverWait == nil {
		lm.a.Ws.lsps.hoverWait = map[lspHoverKey]bool{}
	}
	lm.a.Ws.lsps.hoverWait[key] = true
	srv, ws, dgen, name := reg.srv, wsScope(lm.a), d.Gen.Count(), reg.name
	timeout := lm.a.W.Proc.LSPTimeout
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
		delete(lm.a.Ws.lsps.hoverWait, key)
		if err != nil && !errors.Is(err, lsp.ErrUnsupported) {
			return // 超时、没就绪：不记，下次再问
		}
		lm.a.Ws.lsps.hovers = append(lm.a.Ws.lsps.hovers, lspHoverHit{key, h})
		if n := len(lm.a.Ws.lsps.hovers); n > lspHoverCache {
			lm.a.Ws.lsps.hovers = slices.Delete(lm.a.Ws.lsps.hovers, 0, n-lspHoverCache)
		}
		if then == nil || h == nil || lm.a.Ws.lsps.hoverWant != key || !d.Gen.Is(dgen) || d.Buf != key.buf || d.Buf.Version() != key.ver {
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
