package app

import (
	"cmp"
	"errors"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 一条 git 写命令跑完怎么说，只有这一份（report）：记进输出栏，再弹一句或出错框。命令和别的不一样的地方（停在冲突上不算失败、
// 汇总里一起说、git 不肯时接着问要不要强制）由它的 Op.End 看过输出后用 Ending 说清，不自己记、自己弹。

// opResult 是一条命令跑完的样子。
type opResult struct {
	out     string
	err     error    // 取消了是 git.ErrCanceled
	locks   []string // 取消后仓库里留下的锁文件
	removed bool     // 还排着就移出队列了，没跑过（err 是 git.ErrCanceled）
}

// canceled 是用户取消了，不是命令自己失败。
func (res opResult) canceled() bool { return errors.Is(res.err, git.ErrCanceled) }

// stop 是取消了的说法："已取消：推送"，还没轮到就移出去的是"已移出队列：推送"。
func (res opResult) stop(label string) string {
	if res.removed {
		return i18n.Tf("已移出队列：%s", label)
	}
	return i18n.Tf("已取消：%s", label)
}

// endOf 问 o 这次算什么；没有 End 的是零值，按默认的说。
func endOf(o *Op, res opResult) Ending {
	if o.End == nil {
		return Ending{}
	}
	return o.End(res.out, res.err)
}

// report 记一条命令的结果并说出来：先进输出栏（仓库已经不在工作区里了的到此为止），再按结果弹。
//
//	取消了       提示"已取消：X"；留下了锁文件的是出错框，得用户自己去删
//	停在了半路   提示 e.Stopped（带 e.Action 按钮），不算失败（取消时停在半路的也是：横幅还在，得接着处理）
//	失败         出错框"X失败"，能翻到输出栏
//	做成了       提示 e.Done 或"X完成"（带 e.Action 按钮）；自动贮藏的改动放回时有冲突的再弹一框
//
// 工作区里有几个仓库时每句前面都写上仓库名（inRepo）：命令跑完时人可能已经在看别的仓库了。r 是 nil 的是没有仓库的命令（克隆）。
func (om OpsMod) report(r *Repo, label, cmd string, res opResult, e Ending) {
	err := res.err
	if err != nil {
		err = cmp.Or(e.Err, err)
	}
	stopped := e.Stopped != ""
	switch {
	case res.canceled():
		om.a.Log(r, cmd, canceledText(res, label), !res.removed)
	case stopped:
		om.a.Log(r, cmd, logText(res.out, nil), false)
	default:
		text := logText(res.out, err)
		if err == nil {
			text = cmp.Or(e.Log, text)
		}
		om.a.Log(r, cmd, text, err != nil)
	}
	if r != nil && r.Gone() { // 切了工作区或关了窗口
		return
	}
	if e.Output {
		om.a.Win().ShowOutput()
	}
	if len(res.locks) > 0 {
		om.a.failShow(r, i18n.T("取消后留下了锁文件"), humanErr(locksText(res.locks)), nil)
	}
	switch {
	case e.Quiet:
		return
	case stopped:
		om.a.SayNot(om.a.inRepo(r, e.Stopped))
		om.offer(r, e)
	case res.canceled():
		if len(res.locks) == 0 {
			om.a.SayNot(om.a.inRepo(r, res.stop(label)))
		}
	case err != nil && e.Output:
		om.a.SayFailed(om.a.inRepo(r, i18n.Tf("%s失败，输出在底栏", i18n.Gap(label))))
	case err != nil:
		var show func()
		if strings.TrimSpace(res.out) != "" { // 框里只放得下最后几行，命令是哪条也在那里
			show = om.a.Win().ShowOutput
		}
		om.a.failShow(r, i18n.Tf("%s失败", i18n.Gap(label)), err, show)
	case !e.Output:
		om.a.Say(om.a.inRepo(r, cmp.Or(e.Done, i18n.Tf("%s完成", i18n.Gap(label)))))
		om.offer(r, e)
	}
	if err == nil && autostashKept(res.out) {
		om.a.failShow(r, i18n.Tf("%s完成，没提交的改动放回时有冲突", i18n.Gap(label)),
			humanErr(i18n.T("同一处两边都改了，文件里留着冲突标记，在 Git 栏里解决。改动原样的一份还在贮藏里（autostash），解决完可以删掉它。")), nil)
	}
}

// offer 给刚说的那句配上 e 的按钮；点的时候仓库已经不在了就什么都不做。
func (om OpsMod) offer(r *Repo, e Ending) {
	if e.Action != "" {
		om.a.Offer(e.Action, func() {
			if r == nil || !r.Gone() {
				e.Do()
			}
		})
	}
}

// endOp 收完一条命令：问它算什么、说出来、做成了的接着做 Then，最后是 Next。
func (om OpsMod) endOp(r *Repo, o *Op, res opResult) {
	e := endOf(o, res)
	om.report(r, o.Label, o.Cmd, res, e)
	if res.err == nil && e.Stopped == "" && o.Then != nil && !r.Gone() {
		o.Then(res.out)
	}
	if e.Next != nil {
		e.Next()
	}
}

// dropOps 是关仓库时还排着的命令：都算取消了，各自收自己的（批量的接着排下一个仓库），不说也不记。
func dropOps(queued []*Op) {
	for _, o := range queued {
		if e := endOf(o, opResult{err: git.ErrCanceled, removed: true}); e.Next != nil {
			e.Next()
		}
	}
}

// autostashKept 是 out 里 git 说 --autostash 贮藏的改动放回时有冲突、留在贮藏里了。命令本身成功了（退出码是 0），
// 不看输出就当一切都好，编辑着的文件里却多了冲突标记。git 2.55 换了说法，两种都认（macOS 自带的还是旧的，Homebrew 的是新的）。
func autostashKept(out string) bool {
	return strings.Contains(out, "Applying autostash resulted in conflicts") ||
		strings.Contains(out, "Your local changes are stashed, however applying them")
}

// logText 是输出栏里一条命令的正文：输出，出错时（输出里没有的话）再加上错误。
func logText(out string, err error) string {
	out = strings.TrimRight(out, "\n")
	if err != nil && !strings.Contains(out, err.Error()) {
		if out != "" {
			out += "\n"
		}
		out += err.Error()
	}
	return out
}

// canceledText 是取消了的命令在输出栏里的正文：命令已经输出的、"已取消：…"、留下的锁文件。
func canceledText(res opResult, label string) string {
	text := strings.TrimRight(res.out, "\n")
	if text != "" {
		text += "\n"
	}
	text += res.stop(label)
	if len(res.locks) > 0 {
		text += "\n" + locksText(res.locks)
	}
	return text
}

// locksText 是取消后留下锁文件的提醒。
func locksText(locks []string) string {
	return i18n.Tf("仓库里有锁文件：%s。如果确定没有别的 git 在跑，手动删掉它再继续；Grove 不会替你删。",
		i18n.List(locks))
}
