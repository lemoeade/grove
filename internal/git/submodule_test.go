package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 读子模块：没有 .gitmodules 是 nil；一个初始化了（检出着记的那次）、一个 deinit 了（路径里有空格）；
// 子模块里检出了别的提交以后状态是 '+'，记的还是原来那次。
func TestReadSubmodules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	plain := testutil.NewRepo(t, "plain")
	plain.Write("a.txt", "a\n")
	plain.Commit("a")
	if subs, err := ReadSubmodules(ctx, plain.Root); subs != nil || err != nil {
		t.Fatalf("没有 .gitmodules 应是 nil：%+v %v", subs, err)
	}

	m, lib := testutil.SubmoduleRepo(t, "main")
	head := lib.Git("rev-parse", "HEAD")
	subs, err := ReadSubmodules(ctx, m.Root)
	if err != nil || len(subs) != 2 {
		t.Fatalf("读到 %+v %v", subs, err)
	}
	for i, want := range []Submodule{
		{Path: "vendor/lib", Name: "vendor/lib", URL: lib.Root, Head: head, State: ' '},
		{Path: "vendor/lib 2", Name: "vendor/lib 2", URL: lib.Root, Head: head, State: '-'},
	} {
		got := subs[i]
		got.Describe = ""
		if got != want {
			t.Errorf("第 %d 个是 %+v，要 %+v", i, got, want)
		}
	}
	if !subs[0].Inited() || subs[1].Inited() || subs[1].StateText() != "未初始化" || subs[0].StateText() != "正常" {
		t.Errorf("Inited / StateText 不对：%+v", subs)
	}

	sub := m.In(filepath.Join(m.Root, "vendor", "lib"))
	sub.Git("checkout", "-q", "HEAD~1")
	subs, _ = ReadSubmodules(ctx, m.Root)
	if subs[0].State != '+' || subs[0].Head != head || subs[0].StateText() != "检出的不是记录的" {
		t.Errorf("检出别的提交以后是 %+v", subs[0])
	}
}

// git status 里子模块的那三位：记录的第 3 个字段 S 开头时取后三位；普通文件为空。在真的仓库里：子模块检出了别的提交、
// 里面有未跟踪的文件是 "C.U"，它的 Diff 是两次提交；暂存以后已暂存那一项是两次提交、不提里面的（未暂存那边剩 "..U"）。
// 提交里加子模块的那次也是两次提交。
func TestStatusSubField(t *testing.T) {
	t.Parallel()
	for rec, want := range map[string]string{
		"1 .M SC.U 160000 160000 160000 aaa aaa vendor/lib":      "C.U",
		"1 M. S... 160000 160000 160000 aaa bbb a b/c d":         "...",
		"1 .M N... 100644 100644 100644 aaa aaa f.txt":           "",
		"2 R. N... 100644 100644 100644 aaa aaa R100 n o\x00old": "",
	} {
		if st := parseStatus([]byte(rec + "\x00")); len(st.Changes) != 1 || st.Changes[0].Sub != want {
			t.Errorf("%q 的 Sub 要 %q：%+v", rec, want, st.Changes)
		}
	}
	for _, rec := range []string{"1 .M SCMU", "1 .M", "1", ""} { // 截断的不要
		if st := parseStatus([]byte(rec)); len(st.Changes) != 0 {
			t.Errorf("%q 解析成了 %+v", rec, st.Changes)
		}
	}

	ctx := context.Background()
	m, lib := testutil.SubmoduleRepo(t, "main")
	head := lib.Git("rev-parse", "HEAD")
	prev := lib.Git("rev-parse", "HEAD~1")
	sub := m.In(filepath.Join(m.Root, "vendor", "lib"))
	sub.Git("checkout", "-q", "HEAD~1")
	if err := os.WriteFile(filepath.Join(sub.Root, "new.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(ctx, m.Root)
	if err != nil || len(st.Changes) != 1 {
		t.Fatalf("status: %+v %v", st, err)
	}
	ch := st.Changes[0]
	if ch.Kind != Unstaged || ch.Path != "vendor/lib" || ch.Code != 'M' || ch.Sub != "C.U" {
		t.Fatalf("子模块那一项是 %+v", ch)
	}
	d, err := LoadDiffContent(ctx, m.Root, ch, MaxDiffBytes)
	if want := "子模块 vendor/lib：" + Short(head) + " → " + Short(prev) + "（里面有未跟踪的文件）"; err != nil || !d.Submodule || d.Note != want {
		t.Errorf("未暂存的 Diff：%q %v %v，要 %q", d.Note, d.Submodule, err, want)
	}
	if SubText(ch.Sub) != "检出的提交变了、里面有未跟踪的文件" {
		t.Errorf("SubText = %q", SubText(ch.Sub))
	}

	m.Git("add", "vendor/lib")
	st, _ = ReadStatus(ctx, m.Root)
	// 里面还有未跟踪的文件，未暂存那边也还有一项（"..U"，检出的提交没变）
	if len(st.Changes) != 2 || st.Changes[0].Kind != Staged || st.Changes[1].Kind != Unstaged || st.Changes[1].Sub != "..U" {
		t.Fatalf("暂存以后：%+v", st.Changes)
	}
	d, err = LoadDiffContent(ctx, m.Root, st.Changes[0], MaxDiffBytes)
	if want := "子模块 vendor/lib：" + Short(head) + " → " + Short(prev); err != nil || !d.Submodule || d.Note != want {
		t.Errorf("已暂存的 Diff：%q %v %v，要 %q", d.Note, d.Submodule, err, want)
	}

	// 提交里：加子模块的那次（父仓库里没有子模块的提交，cat-file 读不了）
	c, p := m.Git("rev-parse", "HEAD"), m.Git("rev-parse", "HEAD~1")
	d, err = LoadDiffContent(ctx, m.Root, Change{Kind: InCommit, Commit: c, Parent: p, Path: "vendor/lib", Code: 'A'}, MaxDiffBytes)
	if want := "子模块 vendor/lib：（没有） → " + Short(head); err != nil || !d.Submodule || d.Note != want {
		t.Errorf("提交里的 Diff：%q %v %v，要 %q", d.Note, d.Submodule, err, want)
	}
	// 同一次提交里的普通文件照旧
	d, err = LoadDiffContent(ctx, m.Root, Change{Kind: InCommit, Commit: c, Parent: p, Path: ".gitmodules", Code: 'A'}, MaxDiffBytes)
	if err != nil || d.Submodule || len(d.New) == 0 {
		t.Errorf(".gitmodules 的 Diff：%+v %v", d, err)
	}
}

// L20：子模块改名（git mv）暂存以后，HEAD 那边按原来的路径读，不是新路径（那里没有，写成“（没有）”）；
// 提交里的改名也一样按父提交里的原路径读。
func TestSubmoduleRenameNote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, lib := testutil.SubmoduleRepo(t, "main")
	head := lib.Git("rev-parse", "HEAD")
	m.Git("mv", "vendor/lib", "vendor/lib3")
	st, err := ReadStatus(ctx, m.Root)
	if err != nil {
		t.Fatal(err)
	}
	var ch Change
	for _, c := range st.Changes {
		if c.Kind == Staged && c.Path == "vendor/lib3" {
			ch = c
		}
	}
	if ch.Orig != "vendor/lib" || ch.Sub == "" {
		t.Fatalf("改名的子模块：%+v（全部 %+v）", ch, st.Changes)
	}
	d, err := LoadDiffContent(ctx, m.Root, ch, MaxDiffBytes)
	if want := "子模块 vendor/lib3：" + Short(head); err != nil || !d.Submodule || d.Note != want {
		t.Errorf("已暂存的改名：%q %v %v，要 %q", d.Note, d.Submodule, err, want)
	}
	m.Commit("改名")
	c, p := m.Git("rev-parse", "HEAD"), m.Git("rev-parse", "HEAD~1")
	d, err = LoadDiffContent(ctx, m.Root, Change{Kind: InCommit, Commit: c, Parent: p, Path: "vendor/lib3", Orig: "vendor/lib", Code: 'R'}, MaxDiffBytes)
	if want := "子模块 vendor/lib3：" + Short(head); err != nil || !d.Submodule || d.Note != want {
		t.Errorf("提交里的改名：%q %v %v，要 %q", d.Note, d.Submodule, err, want)
	}
}

// 没初始化的子模块是个空目录，不往上读到父仓库的 HEAD；.gitmodules 里路径末尾的斜杠去掉。
func TestSubmoduleUninitializedAndTrailingSlash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, lib := testutil.SubmoduleRepo(t, "main")
	libHead := lib.Git("rev-parse", "HEAD")
	parentHead := m.Git("rev-parse", "HEAD")

	// vendor/lib 2 是未初始化的空目录：Unstaged subDiffNote 不该把父仓库 HEAD 当成子模块检出的提交
	note, ok := subDiffNote(ctx, m.Root, Change{Kind: Unstaged, Path: "vendor/lib 2", Code: 'M', Sub: "C.."})
	if !ok {
		t.Fatal("未初始化子模块 subDiffNote 返回 false")
	}
	if strings.Contains(note, Short(parentHead)) && Short(parentHead) != Short(libHead) {
		t.Errorf("未初始化子模块误读了父仓库 HEAD：%q", note)
	}
	if !strings.Contains(note, "（没有）") {
		t.Errorf("未初始化子模块右侧应为（没有）：%q", note)
	}

	// .gitmodules 里 path 带尾斜杠时，ReadSubmodules 仍会规范成不带尾斜杠的路径，且 applySubmoduleStatus 能匹配上
	gmPath := filepath.Join(m.Root, ".gitmodules")
	raw, err := os.ReadFile(gmPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(raw), "path = vendor/lib\n", "path = vendor/lib/\n", 1)
	if err := os.WriteFile(gmPath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	subs, _ := ReadSubmodules(ctx, m.Root)
	if len(subs) != 2 || subs[0].Path != "vendor/lib" {
		t.Errorf("尾斜杠 .gitmodules 路径未规范：%+v", subs)
	}
	applySubmoduleStatus(subs, []byte(" "+libHead+" vendor/lib/ (v1.0)\n-"+libHead+" vendor/lib 2/\n"))
	if subs[0].State != ' ' || subs[0].Head != libHead || subs[0].Describe != "v1.0" || subs[1].Head != libHead {
		t.Errorf("applySubmoduleStatus 尾斜杠匹配不对：%+v", subs)
	}
}

// ReadSubmodules 过滤 .gitmodules 里的危险路径（越界 ..、绝对路径、反斜杠、.git 段、控制字符等），只留合法的。
func TestReadSubmodulesRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		p    string
		want bool
	}{
		{"vendor/lib", true},
		{"vendor/lib 2", true},
		{"vendor/.github/tools", true},
		{"vendor/foo.git", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../outside", false},
		{"vendor/../outside", false},
		{"vendor/./lib", false},
		{"vendor//lib", false},
		{"/etc/passwd", false},
		{`\outside`, false},
		{`vendor\lib`, false},
		{"C:/outside", false},
		{".git", false},
		{".GIT/hooks", false},
		{"vendor/.git/sub", false},
		{"vendor/.git.", false},
		{"vendor/a\x00b", false},
		{"vendor/a\nb", false},
		{"vendor/a\x7fb", false},
	} {
		if got := validSubmodulePath(tc.p); got != tc.want {
			t.Errorf("validSubmodulePath(%q) = %v，要 %v", tc.p, got, tc.want)
		}
	}

	ctx := context.Background()
	r := testutil.NewRepo(t, "subsec")
	r.Write("README.md", "hi\n")
	r.Write(".gitmodules", strings.Join([]string{
		`[submodule "escape1"]`,
		`	path = ../outside`,
		`	url = https://example.com/e1.git`,
		`[submodule "escape2"]`,
		`	path = vendor/../outside`,
		`	url = https://example.com/e2.git`,
		`[submodule "abs"]`,
		`	path = /tmp/evil`,
		`	url = https://example.com/abs.git`,
		`[submodule "bs"]`,
		`	path = vendor\\evil`,
		`	url = https://example.com/bs.git`,
		`[submodule "dotgit"]`,
		`	path = .git/hooks`,
		`	url = https://example.com/dg.git`,
		`[submodule "dotgit2"]`,
		`	path = sub/.GIT/x`,
		`	url = https://example.com/dg2.git`,
		`[submodule "dot"]`,
		`	path = .`,
		`	url = https://example.com/dot.git`,
		`[submodule "ctrl"]`,
		"	path = vendor/bad\tname",
		`	url = https://example.com/ctrl.git`,
		`[submodule "safe"]`,
		`	path = vendor/safe`,
		`	url = https://example.com/safe.git`,
		"",
	}, "\n"))
	r.Commit("init")

	subs, _ := ReadSubmodules(ctx, r.Root)
	if len(subs) != 1 || subs[0].Path != "vendor/safe" {
		t.Fatalf("ReadSubmodules 未拦住危险路径：%+v", subs)
	}
}

// 状态读不出来（索引里有一个 .gitmodules 没登记的子模块，git submodule status 整个停下）：错误要返回，列表照样有，
// 初始化过的不能说成没初始化。
func TestReadSubmodulesStatusError(t *testing.T) {
	t.Parallel()
	m, lib := testutil.SubmoduleRepo(t, "main")
	m.Git("update-index", "--add", "--cacheinfo", "160000,"+lib.Git("rev-parse", "HEAD")+",aaa")
	subs, err := ReadSubmodules(context.Background(), m.Root)
	if err == nil || len(subs) != 2 {
		t.Fatalf("读到 %+v，错误 %v", subs, err)
	}
	if !subs[0].Inited() || subs[0].StateText() != "读不出来" || subs[1].Inited() {
		t.Errorf("状态：%+v", subs)
	}
}
