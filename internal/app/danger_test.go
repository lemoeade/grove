package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 红的确认框（AskDanger）只给找不回来的：丢数据、改远程、改历史的那几样：
// 删分支 / 删远程 / 删远程分支 / 丢弃改动 / 重置 --hard / 强制推送 / 移除工作树 / 中止变基·合并·拣选 / 删除贮藏；
// 解决冲突时删掉一边改过的文件（DropFile）、把手工改过的冲突文件整个换成一边的（TakeSide）；
// 还有：保存时覆盖别人在磁盘上的改动（askOverwrite：⌘S、⌥⌘S、全部保存、关标签时的保存）、换编码重新打开丢掉没保存的、撤销 / 修改 / 变基改写推送过的提交（StartRebase、RebaseOnto
// 有推送过的才红）、跳过停住的提交（它的改动不进结果）；
// 设置文档改过了还要换回现在的设置（写了一半的 JSON 没了；恢复默认设置、导入设置、重置全部快捷键做完能撤销，不红，
// 导入的设置里带着要执行的命令时才红）；
// 本地历史恢复时文件有没保存的改动（和换编码重新打开一样丢掉没保存的）。
// 清除一个文件的 / 全部的本地历史、恢复删掉的文件时那个位置又有了文件（覆盖）。
// 其余的确认都是普通的 Ask。
// 按源码数：哪个函数里调了 AskDanger（重置是 ask = a.AskDanger 那一下），多了少了都报。
func TestConfirmDanger(t *testing.T) {
	want := []string{
		"AbortOngoing", "ApplyStashFiles", "ClearAllLocalHistory", "ClearLocal", "DeleteBranch", "DeleteRemote", "DeleteRemoteBranch",
		"DiscardAll", "DiscardChanges", "DiscardHunk", "DiscardLines", "DoRemoveWorktree", "DropFile",
		"PushForce", "RebaseOnto", "RegenSettingsDoc", "ReopenWithEncoding", "ResetTo",
		"RestoreDeleted", "RestoreLocal", "askDrop", "askOverwrite",
		"SkipOngoing", "StartRebase", "TakeSide", "UndoCommit",
		"commit", "deleteBranch", "discard", "removeWorktree",
	}
	got, asks := funcsUsing(t, ".", "AskDanger", "Ask")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("调 AskDanger 的函数\n  有 %v\n  该 %v", got, want)
	}
	if asks < 30 {
		t.Errorf("普通的 Ask 只数到 %d 处，源码读错了？", asks)
	}
}

// 改一个仓库的确认（菜单栏、命令面板里的 Git 命令作用于最后碰过的仓库）标题前要有仓库名：名单按源码数，
// 新加这类确认时用 a.inRepo 包标题并补进来。只动一个文件的（丢弃这个文件、丢弃这一块……）写着路径，不用。
func TestConfirmInRepo(t *testing.T) {
	want := []string{
		"AbortOngoing", "ApplyStashFiles", "Checkout", "DeleteBranch", "DeleteRemote", "DeleteRemoteBranch", "DiscardAll", "DoRemoveWorktree",
		"InitAllSubmodules", "InitSubmodule", "MergeWorktree", "Optimize", "PruneWorktrees", "PushForce", "RebaseOnto", "ResetTo", "Revert",
		"SkipOngoing", "StageAll", "StartRebase", "SwitchBranch", "UndoCommit", "UpdateSubmodule", "askDiverged", "askDrop", "commit", "deleteBranch", "removeWorktree",
	}
	got, _ := funcsUsing(t, ".", "inRepo", "")
	// 说结果的（report、failShow、popHash）也写仓库名，不是确认
	got = slices.DeleteFunc(got, func(s string) bool {
		return s == "inRepo" || s == "report" || s == "failShow" || s == "followPutBack" || s == "popHash"
	})
	if !slices.Equal(got, want) {
		t.Errorf("用 inRepo 的函数\n  有 %v\n  该 %v", got, want)
	}
}

// 界面层自己画的红框（dlgDanger）：不经 AskDanger、带表单或说明的那几个对话框也要在名单里。
// 删标签（refDialog，没有输入框时）、移除工作树的第一问（removeWorktreeDlg）；
// confirmDialog 是 AskDanger 本身的画法、dlgIcon 只按种类挑图标，不算。
func TestConfirmDangerUI(t *testing.T) {
	want := []string{"refDialog", "removeWorktreeDlg"}
	got, _ := funcsUsing(t, "../ui", "dlgDanger", "")
	got = slices.DeleteFunc(got, func(s string) bool { return s == "confirmDialog" || s == "dlgIcon" })
	if !slices.Equal(got, want) {
		t.Errorf("界面里用 dlgDanger 的函数\n  有 %v\n  该 %v", got, want)
	}
}

// funcsUsing 扫 dir 里的非测试源码：哪些函数体里出现了名字 name（a.AskDanger 的 AskDanger、dlgDanger 都算），排好序；
// 另数 also 出现了几处（also 为空不数）。
func funcsUsing(t *testing.T, dir, name, also string) (got []string, n int) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	if len(files) == 0 {
		t.Fatalf("%s 下没有源码", dir)
	}
	fs := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fs, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || fd.Name.Name == name {
				continue
			}
			ast.Inspect(fd.Body, func(x ast.Node) bool {
				if id, ok := x.(*ast.Ident); ok {
					switch {
					case id.Name == name:
						if !slices.Contains(got, fd.Name.Name) {
							got = append(got, fd.Name.Name)
						}
					case also != "" && id.Name == also:
						n++
					}
				}
				return true
			})
		}
	}
	slices.Sort(got)
	return got, n
}
