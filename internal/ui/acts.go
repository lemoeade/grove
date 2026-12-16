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

type failToastActs interface {
	Fail(title string, err error)
	ShowToast(msg string)
}

type menuActs interface {
	AfterFrame(fn func())
	Exec(id string)
	Fail(title string, err error)
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

type fileTreeActs interface {
	AfterFrame(fn func())
	Exec(id string)
	ListSel(l app.ListID, r *app.Repo) *int
	ShowToast(msg string)
}

type gitPanelActs interface {
	Exec(id string)
	ListSel(l app.ListID, r *app.Repo) *int
	UseRepo(r *app.Repo)
}

type histActs interface {
	Exec(id string)
	HistQueryInput() *string
	ListSel(l app.ListID, r *app.Repo) *int
	ShowToast(msg string)
}

type repoForActs interface {
	RepoFor(root string) *app.Repo
}

type repoForToastActs interface {
	RepoFor(root string) *app.Repo
	ShowToast(msg string)
}

type listSelActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
}

type areaActs interface {
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

type dropTermActs interface {
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
}
