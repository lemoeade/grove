package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/i18n"
)

// agent 等你时的系统通知：一格开始等你（TermMod.wait，和标签上的圆点是同一个判断）而它的窗口不在最前面时发一条，
// 点了回到那一格；切进那一格、它关了、shell 退了就收回。一段等待只发一条，又干了一阵活再停下来才再发（同一格的换掉前一条）。
// 正文是程序自己说的（OSC 9 / 777 的文字），没有就用终端的标题（claude 会把在做的事写在标题里）。

// agentWorked 是用户没在看之后，agent 至少又输出了这么久再停下来才算"停下等你"：刚起来画一屏、失去焦点时重画一下都是
// 一瞬间的事，不算。短到切走几秒后就停在要不要批准上的也认得出来。
const agentWorked = 3 * time.Second

// Notice 是一条系统通知。
type Notice struct {
	ID                    string // 同一个 ID 的后一条换掉前一条
	Title, Subtitle, Body string
	Click                 func() // 点了通知（主线程）
}

// showNotice 发一条系统通知，系统收下了才返回。macOS 上第一条会先问用户让不让发，等到回答为止，所以只在后台调。
func showNotice(n Notice) error {
	m := mygo.NewNotification(mygo.NotificationOptions{ID: n.ID, Title: n.Title, Subtitle: n.Subtitle, Body: n.Body})
	if n.Click != nil {
		m.OnClick(n.Click)
	}
	return m.Show()
}

// dropNotice 收回 ID 为 id 的通知（通知中心里的也拿掉）。
func dropNotice(id string) { mygo.NewNotification(mygo.NotificationOptions{ID: id}).Close() }

// inFront 是这个窗口在最前面（键盘归它）：切到别的应用、别的 Grove 窗口时为假。
func (tm TermMod) inFront() bool {
	if f := tm.a.W.Host.front; f != nil {
		return f()
	}
	w := tm.a.W.Win
	return w == nil || w.IsFocused()
}

// workedSince 是前台的 agent 从 from 起又输出了至少 agentWorked。
func (p *TermPane) workedSince(from time.Time) bool {
	if p.runAt.IsZero() {
		return false
	}
	if from.Before(p.runAt) {
		from = p.runAt
	}
	return p.lastOutput().Sub(from) >= agentWorked
}

// wait 记下这一格从 at 起在等你：stopped 是 agent 停下来了，不然是响铃 / 要通知，said 是它要通知的文字。
// 已经在等、之后又没干过活的不重记（停下来之后过一会儿才响的铃）。
func (tm TermMod) wait(p *TermPane, at time.Time, stopped bool, said string) {
	if !p.waitAt.IsZero() && !p.workedSince(p.waitAt) {
		return
	}
	p.waitAt, p.waitStop = at, stopped
	tm.notify(p, said)
}

// notify 给在等你的这一格发系统通知；窗口在最前面（标签上的圆点看得见）、设置里关了时不发。
func (tm TermMod) notify(p *TermPane, said string) {
	if tm.a.W.Shared.Settings.NoAgentNotify || tm.inFront() {
		return
	}
	var r *Repo
	tm.eachPane(func(pr *Repo, o *TermPane) {
		if o == p {
			r = pr
		}
	})
	if r == nil {
		return
	}
	title := i18n.T("终端在等你")
	if tm.isAgent(p.job) {
		title = i18n.Tf("%s 在等你", p.job)
	}
	body := noticeText(said)
	if body == "" {
		body = noticeText(trimMark(p.Title))
	}
	if body == "" {
		body = TermLabel(r, tm.tabOfPane(p))
	}
	// 进程号加窗口加格：几个窗口、几次启动的不会撞上
	p.notice = fmt.Sprintf("agent-%d-%d-%d", os.Getpid(), tm.a.W.Slot, p.ID)
	n := Notice{ID: p.notice, Title: title, Subtitle: tm.paneWhere(r, p), Body: body}
	n.Click = func() { tm.a.W.Update(func() { tm.openWaiting(p) }) }
	show := tm.a.W.Proc.Notify
	core.Go(keepScope(tm.a), func(context.Context) (struct{}, error) { return struct{}{}, show(n) }, func(_ struct{}, err error) {
		if err == nil && p.notice != n.ID { // 还没发出去用户就回来看过了
			tm.a.W.Proc.Unnotify(n.ID)
		}
		tm.noticeSent(err)
	})
}

// noticeSent 是通知发出去了或没发成：用户没让 Grove 发通知的说一次在哪里打开，没有通知可用的（go run 起的）不说。
func (tm TermMod) noticeSent(err error) {
	once := &tm.a.W.Proc.shared.noticeDenied
	switch {
	case err == nil, errors.Is(err, errors.ErrUnsupported):
	case errors.Is(err, mygo.ErrNotificationsDenied):
		if !*once {
			*once = true
			tm.a.Ws.Toast = i18n.T("macOS 没让 Grove 发通知：agent 等你时只有标签上的圆点。要通知的话在系统设置 → 通知 → Grove 里打开")
		}
	default:
		log.Printf("系统通知没发出去：%v", err)
	}
}

// openWaiting 是点了通知：窗口叫到前面，切到那一格（关掉了的只叫窗口）。
func (tm TermMod) openWaiting(p *TermPane) {
	tm.space().raise()
	var r *Repo
	tm.eachPane(func(pr *Repo, o *TermPane) {
		if o == p {
			r = pr
		}
	})
	tm.GoToPane(r, tm.tabOfPane(p), p)
}

// unnotify 收回这一格的系统通知（切进去了、关了、shell 退了）；没发过什么都不做。
func (p *TermPane) unnotify(proc *Process) {
	if p.notice != "" {
		proc.Unnotify(p.notice)
		p.notice = ""
	}
}

// paneWhere 是这一格在哪：仓库名，在链接工作树里的后面跟着它的目录名。
func (tm TermMod) paneWhere(r *Repo, p *TermPane) string {
	dir := p.workDir(false)
	if dir == "" {
		return r.Name
	}
	for _, w := range r.Wt.List {
		path := w.Path
		if w.Real != "" {
			path = w.Real
		}
		if !w.Main && tm.inWorktree(r, path, tm.realPath(path), dir) {
			return r.Name + " · " + filepath.Base(w.Path)
		}
	}
	return r.Name
}

// trimMark 去掉标题开头那个状态符号（claude 的 "✳ "、转圈的 "⠐ "）。
func trimMark(s string) string {
	mark, rest, ok := strings.Cut(strings.TrimSpace(s), " ")
	if r := []rune(mark); ok && len(r) == 1 && unicode.Is(unicode.So, r[0]) {
		return rest
	}
	return s
}

// noticeText 把程序给的文字收成通知里的一行：控制字符、连着的空白合成一个空格，太长的截断。
func noticeText(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return s
}
