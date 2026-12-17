package app

import (
	"github.com/lemoeade/grove/internal/i18n"
)

// reportRefactor 说一次重构改了哪些文件 done（提示、每个仓库一条输出栏记录）：写了盘的记进"撤销上次重构"、刷新它的仓库；
// 有没写成的弹错误并返回它。
func reportRefactor(a *App, title string, done []refactored) error {
	var logs fileLogs
	var undo []undoFile
	open, skipped := 0, 0
	const maxShow = 10 // 没轮到的最多列几个
	for _, f := range done {
		switch {
		case f.skipped:
			if skipped++; skipped <= maxShow {
				logs.skip(f.repo, f.rel, i18n.T("没应用"))
			}
		case f.err != nil:
			logs.fail(f.repo, f.rel, f.err)
		case f.disk == nil:
			open++
			logs.add(f.repo, i18n.Tn("%s：改了 %d 处（编辑器里，没保存）", f.rel, f.n))
		default:
			w := f.disk
			undo = append(undo, undoFile{root: f.repo.Root, rel: w.rel, before: w.before, afterSum: w.sum, mode: w.mode})
			logs.add(f.repo, i18n.Tn("%s：改了 %d 处，写了盘", f.rel, f.n)).n++
		}
	}
	if n := skipped - maxShow; n > 0 {
		logs.fails = append(logs.fails, i18n.Tf("…还有 %d 个", n))
	}
	for _, l := range logs.repos {
		if l.n > 0 {
			a.Repos().RefreshRepo(l.repo, WhyFileOp)
		}
		a.Log(l.repo, title, l.text(), l.failed)
	}
	toast := i18n.Tn("%s：改了 %d 个文件", title, open+len(undo))
	if open > 0 {
		toast += i18n.Tn("；开着的 %d 个没保存，在编辑器里 ⌘Z 撤销", open)
	}
	switch {
	case len(undo) == 0:
	case a.Search().noteRefactor(undo, open):
		toast += i18n.T("；这次太大（原文件合计超过 20 MB），写了盘的不能撤销")
	default:
		toast += i18n.T("；写了盘的可以“撤销上次替换或重构”")
	}
	a.Ws.Toast = toast
	err := logs.err()
	if err != nil {
		a.Fail(i18n.T("重构没写完"), err)
	}
	return err
}
