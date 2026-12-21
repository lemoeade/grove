package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 命令跑完怎么说只有 report 一份：取消、停在半路、失败、做成了各走各的渠道，都记进输出栏；End 说了不一样的按它说的。
func TestEndOp(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	boom := errors.New("fatal: boom")
	end := func(e Ending) func(string, error) Ending { return func(string, error) Ending { return e } }
	const kept = "Applying autostash resulted in conflicts.\n"
	next := 0
	for _, c := range []struct {
		name string
		op   Op
		res  opResult

		kind   SayingKind
		say    string // 弹的一句，空是没有
		alert  string // 出错框的标题，空是没有
		output bool   // 框上有"显示输出"
		log    string // 输出栏里的正文
		failed bool   // 记成失败的
		then   bool   // 做成了，接着的 Then 跑了
	}{
		{name: "做成了", res: opResult{out: "ok\n"}, say: "推送完成", log: "ok", then: true},
		{name: "做成了，有自己的说法", op: Op{End: end(Ending{Done: "推上去了", Log: "两行"})}, res: opResult{out: "x"}, say: "推上去了", log: "两行", then: true},
		{name: "失败", res: opResult{out: "error: x\nfatal: boom", err: boom}, alert: "推送失败", output: true, log: "error: x\nfatal: boom", failed: true},
		{name: "没跑起来", res: opResult{err: boom}, alert: "推送失败", log: "fatal: boom", failed: true},
		{name: "失败，换了说法", op: Op{End: end(Ending{Err: errors.New("用跳过")})}, res: opResult{err: boom}, alert: "推送失败", log: "用跳过", failed: true},
		{name: "取消", res: opResult{out: "一半", err: git.ErrCanceled}, kind: SayingNot, say: "已取消：推送", log: "一半\n已取消：推送", failed: true},
		{name: "取消，留下了锁文件", res: opResult{err: git.ErrCanceled, locks: []string{"index.lock"}}, alert: "取消后留下了锁文件",
			log: "已取消：推送\n" + locksText([]string{"index.lock"}), failed: true},
		{name: "还排着就移出去了", res: opResult{err: git.ErrCanceled, removed: true}, kind: SayingNot, say: "已移出队列：推送", log: "已移出队列：推送"},
		{name: "停在半路", op: Op{End: end(Ending{Stopped: "停在冲突上"})}, res: opResult{out: "CONFLICT (content)", err: boom}, kind: SayingNot, say: "停在冲突上", log: "CONFLICT (content)"},
		{name: "取消时停在半路", op: Op{End: end(Ending{Stopped: "停在冲突上"})}, res: opResult{err: git.ErrCanceled}, kind: SayingNot, say: "停在冲突上", log: "已取消：推送", failed: true},
		{name: "只记不说", op: Op{End: end(Ending{Quiet: true})}, res: opResult{err: boom}, log: "fatal: boom", failed: true},
		{name: "只记不说，锁文件照说", op: Op{End: end(Ending{Quiet: true})}, res: opResult{err: git.ErrCanceled, locks: []string{"index.lock"}}, alert: "取消后留下了锁文件",
			log: "已取消：推送\n" + locksText([]string{"index.lock"}), failed: true},
		{name: "自动贮藏放回时有冲突", res: opResult{out: kept}, say: "推送完成", alert: "推送完成，没提交的改动放回时有冲突", log: strings.TrimSpace(kept), then: true},
		{name: "用户敲的，做成了", op: Op{End: end(Ending{Output: true})}, res: opResult{out: "ok"}, log: "ok", then: true},
		{name: "用户敲的，失败", op: Op{End: end(Ending{Output: true})}, res: opResult{err: boom}, kind: SayingFailed, say: "推送失败，输出在底栏", log: "fatal: boom", failed: true},
	} {
		a.Ws.saying, a.W.Output, a.W.Lay.BottomBar, a.W.BottomTab = Saying{}, nil, false, BottomTerminal
		for al := a.Win().Alerting(); al != nil; al = a.Win().Alerting() {
			a.Win().Dismiss(al)
		}
		o, then := c.op, false
		o.Label, o.Cmd, o.Then = "推送", "$ git push", func(string) { then = true }
		if o.End != nil {
			o.End = func(out string, err error) Ending { e := c.op.End(out, err); e.Next = func() { next++ }; return e }
			next--
		}
		a.Ops().endOp(r, &o, c.res)
		for _, s := range []*string{&c.say, &c.alert} { // 工作区里有三个仓库：每句前面写着是哪个
			if *s != "" {
				*s = "alpha：" + *s
			}
		}
		if got := a.Said(); got.Text != c.say || got.Kind != c.kind {
			t.Errorf("%s：弹了 %d %q，要 %d %q", c.name, got.Kind, got.Text, c.kind, c.say)
		}
		title, show := "", false
		if al := a.Win().Alerting(); al != nil {
			title, show = al.Title, al.ShowOutput != nil
		}
		if title != c.alert || show != c.output {
			t.Errorf("%s：出错框 %q（显示输出 %v），要 %q（%v）", c.name, title, show, c.alert, c.output)
		}
		if len(a.W.Output) != 1 || a.W.Output[0].Text != c.log || a.W.Output[0].Failed != c.failed || a.W.Output[0].Title != "$ git push" {
			t.Errorf("%s：输出栏 %+v", c.name, a.W.Output)
		}
		if then != c.then {
			t.Errorf("%s：Then 跑了 %v", c.name, then)
		}
		if open := a.W.Lay.BottomBar && a.W.BottomTab == BottomOutput; open != strings.HasPrefix(c.name, "用户敲的") {
			t.Errorf("%s：翻到输出栏 %v", c.name, open)
		}
		if next != 0 {
			t.Errorf("%s：Next 没跑正好一次", c.name)
		}
	}
}

// 提示的按钮只管说它时的那个工作区；话被后面的盖掉，按钮也跟着没有。
func TestSaying(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	ran := 0
	a.Say("已丢弃")
	a.SayMore("，可以撤销")
	a.Offer("撤销", func() { ran++ })
	s := a.TakeSaid()
	if s.Text != "已丢弃，可以撤销" || s.Kind != SayingDone || s.Action != "撤销" || a.Said().Text != "" {
		t.Fatalf("拿到 %+v，剩下 %+v", s, a.Said())
	}
	s.Run()
	old := a.Ws
	a.Ws = &Workspace{}
	s.Run()
	a.Ws = old
	if ran != 1 {
		t.Fatalf("按钮跑了 %d 次，换了工作区的不该跑", ran)
	}
	a.Say("一")
	a.Offer("撤销", func() {})
	a.SayFailed("二")
	if s := a.TakeSaid(); s.Kind != SayingFailed || s.Text != "二" || s.Action != "" || s.Run != nil {
		t.Fatalf("盖掉以后 %+v", s)
	}
}
