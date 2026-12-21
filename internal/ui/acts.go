package ui

import (
	"github.com/egoist/mygo/transfer"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
)

// 界面多个文件共用的小消费者接口：避免几十个视图反复声明一模一样的 1–8 方法接口。

type execActs interface {
	Exec(id string)
}

type panelSizeActs interface {
	PanelSize(p app.Panel, def float32) *float32
}

// sayActs 是在窗口底下说一句（app/feedback.go）：做成了用 Say，什么都没做用 SayNot。
type sayActs interface {
	Say(msg string)
	SayNot(msg string)
}

type failSayActs interface {
	sayActs
	Fail(title string, err error)
}

type menuActs interface {
	sayActs
	AfterFrame(fn func())
	Exec(id string)
	Fail(title string, err error)
	RevealDoc(d *docs.Doc)
	UseRepo(r *app.Repo)
}

type fileTreeActs interface {
	sayActs
	AfterFrame(fn func())
	Exec(id string)
	ListSel(l app.ListID, r *app.Repo) *int
}

type gitPanelActs interface {
	Exec(id string)
	ListSel(l app.ListID, r *app.Repo) *int
	UseRepo(r *app.Repo)
}

type histActs interface {
	sayActs
	Exec(id string)
	HistQueryInput() *string
	ListSel(l app.ListID, r *app.Repo) *int
}

type repoForActs interface {
	RepoFor(root string) *app.Repo
}

type repoForSayActs interface {
	sayActs
	RepoFor(root string) *app.Repo
}

type listSelActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
}

type areaActs interface {
	sayActs
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	UseRepo(r *app.Repo)
}

type dropTermActs interface {
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
}
