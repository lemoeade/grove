package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/testutil"
)

// git 目录里的记号文件 → 进行到一半的操作；变基优先（变基停在冲突上时也可能有 CHERRY_PICK_HEAD 之类）。
// git am 和 git rebase --apply 都用 rebase-apply 目录，靠里面的文件分：git am 不算变基。
func TestReadOngoing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		marks []string
		want  Ongoing
	}{
		{nil, NoOp},
		{[]string{"MERGE_HEAD"}, Merging},
		{[]string{"rebase-merge/"}, Rebasing},
		{[]string{"rebase-apply/"}, Rebasing},
		{[]string{"rebase-apply/", "rebase-apply/rebasing"}, Rebasing},
		{[]string{"rebase-apply/", "rebase-apply/applying"}, NoOp},
		{[]string{"rebase-merge/", "CHERRY_PICK_HEAD"}, Rebasing},
		{[]string{"CHERRY_PICK_HEAD"}, CherryPicking},
		{[]string{"REVERT_HEAD"}, Reverting},
	} {
		dir := t.TempDir()
		for _, m := range c.marks {
			p := filepath.Join(dir, m)
			var err error
			if m[len(m)-1] == '/' {
				err = os.Mkdir(p, 0o755)
			} else {
				err = os.WriteFile(p, []byte("x\n"), 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := ReadOngoing(dir); got != c.want {
			t.Errorf("%v: %v，应为 %v", c.marks, got, c.want)
		}
		if c.want != NoOp && (c.want.AbortLabel() == "" || len(c.want.AbortArgs()) != 2 || c.want.AbortArgs()[1] != "--abort") {
			t.Errorf("%v: 中止 %q %v", c.want, c.want.AbortLabel(), c.want.AbortArgs())
		}
	}
}

// 停在第几个、一共几个只数提交，停在的那行是什么：exec、break 不算一步；没做成又排回去的那行两边都有，只算一次。
func TestTodoProgress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, done, todo string
		at, total        int
		last             string
	}{
		{"刚开始", "", "pick a\npick b\n", 0, 2, ""},
		{"停在第一个", "pick a\n", "pick b\n\n# 说明\n", 1, 2, "pick"},
		{"缩写", "p a\ne b\n", "x true\nf c\n", 2, 3, "edit"},
		{"改信息的 exec 不算", "pick a\nexec git commit --amend\n", "pick b\nexec git commit --amend\n", 1, 2, "exec"},
		{"排回去的只算一次", "pick a\npick b\n", "pick b\npick c\n", 2, 3, "pick"},
		{"连着两个 break", "pick a\nbreak\n", "break\npick b\n", 1, 2, "break"},
		{"丢掉的也算一步", "drop a\npick b\n", "", 2, 2, "pick"},
	} {
		if at, total, last := todoProgress(c.done, c.todo); at != c.at || total != c.total || last != c.last {
			t.Errorf("%s：%d / %d %q，应为 %d / %d %q", c.name, at, total, last, c.at, c.total, c.last)
		}
	}
}

// 真的变基停在各种地方：第几步按提交数，没有冲突的停说得出停在哪种行上；edit 的那个提交自己有冲突时是冲突，不是停下来改。
func TestRebaseStops(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, todo      string // %a %b %c 是三个提交，a 和 c 改的是同一行
		at, total, left int    // left 是停下时有几个文件有冲突
		stop            string
	}{
		{"edit", "edit %a\npick %b\npick %c\n", 1, 3, 0, "edit"},
		{"break", "pick %a\nbreak\npick %b\npick %c\n", 1, 3, 0, "break"},
		{"没成功的 exec", "pick %a\npick %b\nexec false\npick %c\n", 2, 3, 0, "exec"},
		{"冲突", "pick %b\npick %c\npick %a\n", 2, 3, 1, ""},
		{"edit 的提交有冲突", "pick %b\nedit %c\npick %a\n", 2, 3, 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := testutil.NewRepo(t, "stops")
			r.Write("f.txt", "1\n")
			r.Commit("base")
			r.Write("f.txt", "2\n")
			r.Commit("a")
			r.Write("g.txt", "g\n")
			r.Commit("b")
			r.Write("f.txt", "3\n")
			r.Commit("c")
			todo := filepath.Join(t.TempDir(), "todo")
			text := strings.NewReplacer("%a", r.Git("rev-parse", "HEAD~2"), "%b", r.Git("rev-parse", "HEAD~1"), "%c", r.Git("rev-parse", "HEAD")).Replace(c.todo)
			if err := os.WriteFile(todo, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			_, _ = RunOpKeep(context.Background(), r.Root, "", []string{"GIT_SEQUENCE_EDITOR=cp " + shellrun.Quote(todo)}, nil, "rebase", "-i", "HEAD~3")
			dir := filepath.Join(r.Root, ".git")
			if op := ReadOngoing(dir); op != Rebasing {
				t.Fatalf("没停在变基里：%v", op)
			}
			p := ReadProgress(context.Background(), r.Root, dir, Rebasing)
			if p.Step != c.at || p.Total != c.total || p.Stop != c.stop {
				t.Errorf("停在 %d / %d %q，应为 %d / %d %q", p.Step, p.Total, p.Stop, c.at, c.total, c.stop)
			}
			un, err := Unmerged(context.Background(), r.Root)
			if err != nil || len(un) != c.left {
				t.Errorf("%d 个文件有冲突（%v），应为 %d", len(un), err, c.left)
			}
		})
	}
}
