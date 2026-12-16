package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// bigGo 是至少 n 字节、像 Go 代码的文字。
func bigGo(n int) string {
	var b strings.Builder
	b.WriteString("package big\n\n")
	for b.Len() < n {
		b.WriteString("// 一行注释，凑够大小\nfunc f() int { return 1 }\n")
	}
	return b.String()
}

// 仓库里 9 MB 的文件：只读打开、Big，没有 HEAD 基准，不能 blame、不能保存；仓库状态重读后（syncFile）也不读 HEAD 版本。
func TestOpenBigFile(t *testing.T) {
	r := testutil.NewRepo(t, "big")
	text := bigGo(docs.MaxEditBytes + 1<<20)
	r.Write("big.go", text)
	r.Commit("大文件")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))
	d := a.Ed().OpenFile(repo, "big.go", true)
	wait("读大文件", func() bool { return !d.Loading })
	if d.Info != "" || !d.Big || !d.ReadOnly() || d.Base != nil || d.DiffBase() != nil || d.Buf.Len() != len(text) {
		t.Fatalf("大文件：info=%q big=%v readOnly=%v base=%v", d.Info, d.Big, d.ReadOnly(), d.Base != nil)
	}
	if a.Hist().CanBlame(d) || d.Editable() {
		t.Error("大文件不该能 blame、保存")
	}
	// HEAD 变了（再提交一次别的改动），syncFile 也不给大文件读 HEAD 版本
	r.Write("other.txt", "x\n")
	r.Commit("别的")
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库重读", idle(repo))
	time.Sleep(100 * time.Millisecond)
	wait("syncFile 回来", func() bool { return true })
	if d.Base != nil || d.BaseSum.OK || d.Loading {
		t.Error("大文件不该有 HEAD 基准")
	}
}

// 一直在变的大文件：两次重读之间至少隔 bigReloadGap，期间的变化合并成到点的一次，读的是最新的。
func TestBigReloadThrottle(t *testing.T) {
	keep := System.BigReloadGap
	System.BigReloadGap = 600 * time.Millisecond
	t.Cleanup(func() { System.BigReloadGap = keep })
	r := testutil.NewRepo(t, "big")
	text := bigGo(docs.MaxEditBytes + 1<<20)
	r.Write("big.log", text)
	r.Commit("日志")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	// 间隔从上次开始读算起，-race 满载时光读完 9 MB 就能超过它（那样马上重读才对）。所以“刚读过”由测试来定：
	// 后台的结果回到主线程、处理它之前先跑 onMain，在那一刻才把 ReloadAt 定成现在，读盘、排队多慢都不影响
	post, onMain := a.W.Update, func() {}
	a.W.Update = func(fn func()) { post(func() { onMain(); fn() }) }
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))
	d := a.Ed().OpenFile(repo, "big.log", true)
	wait("读大文件", func() bool { return !d.Loading && d.Buf != nil })
	gen := d.Gen.Count()

	abs := filepath.Join(r.Root, "big.log")
	appendLine := func(s string) {
		f, err := os.OpenFile(abs, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	// 只取末尾那一段：wait 每 5 ms 问一次，每次都把 9 MB 拷成字符串的话，满载时光这个就要好几秒
	ends := func(tail string) bool {
		n := d.Buf.Len()
		return n >= len(tail) && d.Buf.Slice(n-len(tail), n) == tail
	}
	// 等到 reloadBig 决定了：排上一次，或者马上重读
	decided := func() bool { return d.ReloadQueued || !d.Gen.Is(gen) }
	onMain = func() {
		if !decided() {
			d.ReloadAt = time.Now()
		}
	}
	appendLine("第一次追加\n")
	a.Ed().syncDocs(repo, true)
	wait("排上到点的重读", decided)
	if !d.Gen.Is(gen) {
		t.Fatal("刚读过的大文件不该马上重读")
	}
	onMain = func() {}
	start := d.ReloadAt
	// 到点的回调也要等 wait 才跑：这里再慢，第二次追加也赶在重读之前
	appendLine("第二次追加\n")
	a.Ed().syncDocs(repo, true)
	// 重读时缓冲区还在，Loading 不置上：等内容换上
	wait("重读", func() bool { return ends("第二次追加\n") })
	// 隔了多久看两次开始读的时候，不算读花的时间
	if gap := d.ReloadAt.Sub(start); !d.Gen.Is(gen+1) || gap < a.W.Proc.BigReloadGap || d.ReloadQueued {
		t.Errorf("应只重读一次、隔够 %v：gen %d → %d，隔了 %v", a.W.Proc.BigReloadGap, gen, d.Gen.Count(), gap)
	}
	if !ends("第一次追加\n第二次追加\n") {
		t.Error("到点的重读应读最新的")
	}
	// 隔够了再变：马上重读
	time.Sleep(a.W.Proc.BigReloadGap)
	appendLine("第三次追加\n")
	gen = d.Gen.Count()
	a.Ed().syncDocs(repo, true)
	wait("马上重读", decided)
	if d.ReloadQueued || !d.Gen.Is(gen+1) {
		t.Error("隔够了应马上重读")
	}
	wait("读完", func() bool { return ends("第三次追加\n") })
}

// HEAD 变了、文件没变（syncFile 后台比摘要）：超过 2 MB 的不建对比基准，只换摘要、还是 NoBase；2 MB 以内的照旧换上新的基准。
func TestNoBaseSync(t *testing.T) {
	r := testutil.NewRepo(t, "nobase")
	big, small := bigGo(docs.MaxDiffBaseBytes+1<<10), "package small\n"
	r.Write("big.go", big)
	r.Write("small.go", small)
	r.Commit("两个")
	r.Write("big.go", big+"// 工作区\n")
	r.Write("small.go", small+"// 工作区\n")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))
	b := a.Ed().OpenFile(repo, "big.go", true)
	s := a.Ed().OpenFile(repo, "small.go", true)
	wait("读好", func() bool {
		return !b.Loading && !s.Loading && !b.BasePending && !s.BasePending && b.Buf != nil && s.Buf != nil
	})
	if !b.NoBase || b.DiffBase() != nil || s.NoBase || s.DiffBase() == nil {
		t.Fatalf("打开：big noBase=%v，small noBase=%v", b.NoBase, s.NoBase)
	}
	// 只改 HEAD：hash-object + update-index，工作区的文件不动
	commitBlob := func(name, content string) {
		p := filepath.Join(t.TempDir(), "blob")
		os.WriteFile(p, []byte(content), 0o644)
		sha := strings.TrimSpace(r.Git("hash-object", "-w", p))
		r.Git("update-index", "--cacheinfo", "100644,"+sha+","+name)
	}
	commitBlob("big.go", big+"// HEAD\n")
	commitBlob("small.go", small+"// HEAD\n")
	r.Git("commit", "-q", "-m", "只改 HEAD")
	bsum, ssum := b.BaseSum, s.BaseSum
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库重读", idle(repo))
	wait("摘要换了", func() bool { return b.BaseSum != bsum && s.BaseSum != ssum })
	if b.Base != nil || !b.NoBase || b.BaseSum != docs.SumOf([]byte(big+"// HEAD\n")) {
		t.Errorf("超过 2 MB：base=%v noBase=%v", b.Base != nil, b.NoBase)
	}
	if s.Base == nil || s.Base.String() != small+"// HEAD\n" || s.NoBase {
		t.Error("2 MB 以内应换上新的 HEAD 版本")
	}
}

// TestBigReloadQueuedOnce：已经排了一次到点的重读，机器慢到再变时已过了间隔，也不再马上读一次（以前读两回，
// TestBigReloadThrottle 在 -race 满载时偶尔 gen 多跳一次）。
func TestBigReloadQueuedOnce(t *testing.T) {
	keep := System.BigReloadGap
	System.BigReloadGap = 600 * time.Millisecond
	t.Cleanup(func() { System.BigReloadGap = keep })
	r := testutil.NewRepo(t, "bigq")
	r.Write("big.log", bigGo(docs.MaxEditBytes+1<<20))
	r.Commit("日志")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	repo := a.Ws.Repos[0]
	a.Repos().RefreshRepo(repo, WhyManual)
	wait("仓库读完", idle(repo))
	d := a.Ed().OpenFile(repo, "big.log", true)
	wait("读大文件", func() bool { return !d.Loading && d.Buf != nil })
	gen := d.Gen.Count()

	d.ReloadQueued = true                   // 排着一次（到点的回调会把它清掉）
	d.ReloadAt = time.Now().Add(-time.Hour) // 而且早过了间隔
	a.Ed().reloadBig(d)
	if !d.Gen.Is(gen) {
		t.Fatal("排着一次时不该再马上重读")
	}
}
