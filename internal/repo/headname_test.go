package repo

import (
	"testing"

	"github.com/lemoeade/grove/internal/git"
)

// HeadName 是界面上写的"现在在哪"：分支；变基中是正在变基的那个分支；别的分离 HEAD 写短哈希。
func TestHeadName(t *testing.T) {
	oid := "8122999aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	detached := "(detached " + git.Short(oid) + ")"
	for _, c := range []struct {
		name, branch string
		op           git.Ongoing
		rebased      string
		want         string
	}{
		{"分支", "main", git.NoOp, "", "main"},
		{"合并中", "main", git.Merging, "", "main"},
		{"变基中", detached, git.Rebasing, "feature/x", "feature/x"},
		{"变基一个提交", detached, git.Rebasing, "", git.DetachedName(oid)},
		{"检出提交", detached, git.NoOp, "", git.DetachedName(oid)},
		{"检出提交后摘取", detached, git.CherryPicking, "", git.DetachedName(oid)},
	} {
		r := &Repo{}
		r.Status.Branch, r.Status.HeadOID = c.branch, oid
		r.Extra.Ongoing, r.Extra.Progress.Branch = c.op, c.rebased
		if got := r.HeadName(); got != c.want {
			t.Errorf("%s：%q，要 %q", c.name, got, c.want)
		}
	}
}
