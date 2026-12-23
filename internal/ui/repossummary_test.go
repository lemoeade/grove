package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/uitest"
)

// 状态栏左边是所有仓库的总况：几个仓库、几个有改动 / 要推送、谁在合并，读取失败的单独红字；
// 只有一个仓库时是它自己的改动；不是 git 仓库的文件夹不算。
func TestReposSummary(t *testing.T) {
	repo := func(name string, st git.Status) *app.Repo {
		r := &app.Repo{Name: name, Loaded: true}
		uitest.SetStatus(r, st)
		return r
	}
	clean := repo("docs", git.Status{Branch: "main"})
	dirty := repo("api", git.Status{Branch: "main", Count: 2, Unstaged: 2})
	ahead := repo("web", git.Status{Branch: "main", Ahead: 1})
	merging := repo("infra", git.Status{Branch: "main", Count: 1, Conflicts: 1})
	uitest.SetExtra(merging, git.Extra{Ongoing: git.Merging})
	broken := &app.Repo{Name: "old", Err: errors.New("坏了")}
	plain := &app.Repo{Name: "notes", Plain: true}

	sum := reposSummary([]*app.Repo{clean, dirty, ahead, merging, broken, plain})
	if want := "5 个仓库 · 2 个有改动 · 1 个要推送 · infra 合并中"; sum.text != want {
		t.Errorf("总况 %q，应是 %q", sum.text, want)
	}
	if sum.bad != "1 个读取失败" {
		t.Errorf("读取失败 %q", sum.bad)
	}
	for _, s := range []string{"api  改动 2", "web  工作区干净 · ↑1", "infra  冲突 1 · 合并中", "old  读取失败"} {
		if !strings.Contains(sum.tip, s) {
			t.Errorf("提示里应有 %q：%q", s, sum.tip)
		}
	}
	if strings.Contains(sum.tip, "notes") {
		t.Error("不是 git 仓库的文件夹不该算进去")
	}

	if sum := reposSummary([]*app.Repo{clean, ahead}); sum.text != "2 个仓库 · 都干净 · 1 个要推送" {
		t.Errorf("都干净：%q", sum.text)
	}
	if sum := reposSummary([]*app.Repo{dirty, plain}); sum.text != "改动 2" {
		t.Errorf("只有一个仓库时写它自己的改动：%q", sum.text)
	}
	if sum := reposSummary([]*app.Repo{merging}); sum.text != "冲突 1" || !strings.Contains(sum.tip, "冲突 1 · 合并中") {
		t.Errorf("只有一个仓库时合并中写在标题栏上：%+v", sum)
	}
	if sum := reposSummary([]*app.Repo{broken, plain}); sum.text != "" || sum.bad != "读取失败" {
		t.Errorf("只有一个仓库、读不出来时不写数：%+v", sum)
	}
	if sum := reposSummary([]*app.Repo{plain}); sum != (reposSum{}) {
		t.Errorf("没有 git 仓库时什么都不写：%+v", sum)
	}
}
