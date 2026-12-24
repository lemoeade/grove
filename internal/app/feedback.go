package app

import (
	"errors"
	"strings"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 应用跟用户说话只有这个文件里的几种，按"要不要用户停下来"和"做成了没有"分：
//
//	Ask / AskDanger  做之前问一句（会改仓库、丢东西的），点了才做；红的（AskDanger）只给找不回来的
//	Say              做成了、开始了、或一句说明：窗口底下弹一句，几秒就走
//	SayNot           点了但什么都没做，也没出错：现在做不了（XxxWhy）、没有可做的、半路停下等人接手、取消了
//	SayFailed        试了没做成，但没丢东西、一句话说得清（语言服务器没给结果、图片打不开）
//	Fail             试了没做成，得停下来看：写文件、git 命令、设置没存上；原话长的在对话框里能选中拷走
//
// 后说的盖掉同一跳里先说的（SayMore 接在后面）。提示的字段不导出：说话都从这里走，界面用 TakeSaid 拿。
// 用户在设置窗口那边时在那边说（settingsWin）：提示由它拿（TakeSaidAtSettings），设置的事用 askSettings 问。

// SayingKind 是一句提示说的是哪种结果，界面照它给图标和颜色。
type SayingKind uint8

const (
	SayingDone   SayingKind = iota // Say
	SayingNot                      // SayNot
	SayingFailed                   // SayFailed
)

// Saying 是窗口底下弹的一句提示。
type Saying struct {
	Kind   SayingKind
	Text   string
	Action string // 右边按钮上的字，空是没有按钮
	Run    func() // 点了按钮做的
	// Topic 是说的哪件事（About）：同一件事的下一句就地换掉这一句，不摞在上面；空的按字认。
	Topic string
	// While 不是 nil 的是正在做的事（SayWhile）：它为真时一直留着，之后收掉——除非同一件事的下一句已经换上了。
	While func() bool
}

// Say 弹一句：做成了、开始了，或一句说明。
func (a *App) Say(text string) { a.Ws.saying = Saying{Kind: SayingDone, Text: text} }

// SayWhile 弹一句“正在…”，说的是 topic 这件事：留到 going 为假。做完了说一句同一件事的（Say、About），就地换成结果。
func (a *App) SayWhile(topic, text string, going func() bool) {
	w := a.Ws
	w.saying = Saying{Text: text, Topic: topic, While: func() bool { return a.Ws == w && going() }}
}

// About 标明刚说的那句说的是 topic 这件事：前面那句还显示着就换掉它。
func (a *App) About(topic string) { a.Ws.saying.Topic = topic }

// SayNot 弹一句：点了但什么都没做（为什么），没有出错。
func (a *App) SayNot(text string) { a.Ws.saying = Saying{Kind: SayingNot, Text: text} }

// SayFailed 弹一句：试了没做成。得停下来看的用 Fail。
func (a *App) SayFailed(text string) { a.Ws.saying = Saying{Kind: SayingFailed, Text: text} }

// SayMore 把 text 接在这一跳里刚说的那句后面（"；这次太大，不能撤销"），类型照旧；还没说过就是 Say。
func (a *App) SayMore(text string) { a.Ws.saying.Text += text }

// Offer 给刚说的那句配一个按钮（"撤销"）：点了跑 fn。提示留着的几秒里换了工作区的，点了什么都不做。
func (a *App) Offer(label string, fn func()) {
	w := a.Ws
	w.saying.Action, w.saying.Run = label, func() {
		if a.Ws == w {
			fn()
		}
	}
}

// TakeSaid 拿走等着在工作台窗口里显示的提示（界面每跳拿一次，没有时 Text 是空的）。
func (a *App) TakeSaid() Saying { return a.takeSaid(false) }

// TakeSaidAtSettings 是设置窗口拿它要显示的。
func (a *App) TakeSaidAtSettings() Saying { return a.takeSaid(true) }

func (a *App) takeSaid(settings bool) (n Saying) {
	if settings == a.W.settings.front {
		n, a.Ws.saying = a.Ws.saying, n
	}
	return n
}

// Said 是等着显示的那句，不拿走。
func (a *App) Said() Saying { return a.Ws.saying }

// Ask 让用户确认一步会改仓库或丢东西的操作；点了 button 才跑 fn。
func (a *App) Ask(title, message, button string, fn func()) {
	a.Win().ShowDialog(&ConfirmReq{Title: title, Message: message, Button: button, Fn: fn})
}

// askSettings 是 Ask 设置的事（恢复默认、导入、重置快捷键、停终端的后台进程）：从设置窗口点的画在设置窗口上，不把工作台窗口叫到前面。
// danger 是红的（AskDanger）：换回来也找不回来的才是，导入的设置里带着命令时就是（跑过的收不回来）。
func (a *App) askSettings(title, message, button string, danger bool, fn func()) {
	a.Win().ShowDialog(&ConfirmReq{Title: title, Message: message, Button: button, Fn: fn, Danger: danger, overSettings: a.W.settings.front})
}

// AskDanger 是 Ask 的危险版，给找不回来的：删分支 / 标签 / 远程、丢弃改动、重置 --hard、强制推送、移除工作树、中止变基 / 合并、丢弃贮藏这一类，
// 对话框是红的警告和红按钮；保存时盖掉磁盘上别人的改动、换编码丢掉没保存的、撤销 / 修改推送过的提交也是。做完能撤销的用 Ask。
func (a *App) AskDanger(title, message, button string, fn func()) {
	a.Win().ShowDialog(&ConfirmReq{Title: title, Message: message, Button: button, Fn: fn, Danger: true})
}

// InRepo 给说的是仓库 r 的标题（丢弃全部、强制推送、切换分支、新建标签……）前加上“仓库名：”，工作区里只有一个仓库时不加。
// 菜单栏、命令面板里的 Git 命令作用于最后碰过的仓库（GitRepo），对话框得说清是哪一个（第一原则）；名字只写在这一处，
// 说明里不再写一遍。
func (ws *Workspace) InRepo(r *Repo, title string) string {
	if r == nil || len(ws.Repos) < 2 {
		return title
	}
	return r.Name + i18n.Colon() + title
}

func (a *App) inRepo(r *Repo, title string) string { return a.Ws.InRepo(r, title) }

// Fail 在窗口里弹一个错误提示。
func (a *App) Fail(title string, err error) { a.failShow(nil, title, err, nil, nil) }

// failShow 同 Fail，是仓库 r 的事（nil 是哪个仓库都不是）；show 不是 nil 的多一个"显示输出"按钮（git 命令失败，
// ending.go），again 不是 nil 的多一个"改一改再试"（Alert.Again）。
// 新的换掉同一个仓库的旧的；别的仓库的留着，关掉一个再露下一个（WinMod.Dialogs）：几个仓库一起提交、钩子都没过，
// 只剩最后一个框的话，前面那些没提交成就没人知道了。
func (a *App) failShow(r *Repo, title string, err error, show, again func()) {
	al := &Alert{ShowOutput: show, Again: again, Err: true, Title: a.inRepo(r, title), repo: r, Msg: i18n.T(err.Error())} // 包里的固定错误（如 search.ErrEmpty）在表里
	// 认出了 git / ssh 的原话：先一句人话，原话的最后几行放下面；我们自己写的话（humanErr）不认
	var said humanErr
	switch why := git.Explain(err.Error()); {
	case errors.As(err, &said):
	case why != "" || show != nil: // 认不出的只放原话，整段在"输出"里
		al.Msg, al.Detail = why, tailLines(err.Error(), alertTail)
	}
	a.Win().dismissIf(func(d Dialog) bool { old, ok := d.(*Alert); return ok && old.repo == r })
	a.Win().ShowDialog(al)
}

// humanErr 是已经写给人看的错误（如取消后留下锁文件的那句），Fail 照原样显示、不拿 git.Explain 认。
type humanErr string

func (e humanErr) Error() string { return string(e) }

// alertTail 是出错框里 git 原话留几行。
const alertTail = 8

// tailLines 是 s 去掉空行和 git 的 hint: 行（上面那句人话说的就是它）后的最后 n 行。
func tailLines(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if l = strings.TrimRight(l, " \r"); strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "hint:") {
			keep = append(keep, l)
		}
	}
	if len(keep) > n {
		keep = keep[len(keep)-n:]
	}
	return strings.Join(keep, "\n")
}
