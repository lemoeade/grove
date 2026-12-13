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

type useRepoActs interface {
	UseRepo(r *app.Repo)
}

type failActs interface {
	Fail(title string, err error)
}

type toastActs interface {
	ShowToast(msg string)
}

type failToastActs interface {
	Fail(title string, err error)
	ShowToast(msg string)
}

type afterToastActs interface {
	AfterFrame(fn func())
	ShowToast(msg string)
}

type treeMenuAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	ShowToast(msg string)
}

type gitRowSharedAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

type filesViewAppActs interface {
	AfterFrame(fn func())
	Exec(id string)
	Fail(title string, err error)
	ListSel(l app.ListID, r *app.Repo) *int
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
}

type gitViewAppActs interface {
	AfterFrame(fn func())
	Exec(id string)
	Fail(title string, err error)
	ListSel(l app.ListID, r *app.Repo) *int
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

type tabRevealAppActs interface {
	AfterFrame(fn func())
	RevealDoc(d *docs.Doc)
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

type editorAreaAppActs interface {
	AfterFrame(fn func())
	DropOnDoc(d *docs.Doc, drop transfer.Drop)
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
	Exec(id string)
	Fail(title string, err error)
	RevealDoc(d *docs.Doc)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

type dropTermActs interface {
	DropOnTerm(r *app.Repo, p *app.TermPane, drop transfer.Drop)
}

type commitMetaAppActs interface {
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}
