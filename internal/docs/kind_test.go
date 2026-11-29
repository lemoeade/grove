package docs

import "testing"

// 每种标签都归了类：要么只在内存里，要么关了能再开，要么是编辑器区的终端（记进会话、关了就没了）；
// 新加一种 Kind 时这里先报，提醒去 InMemory / Reopenable / Titled 里把它归好。
func TestKindClasses(t *testing.T) {
	for k := Kind(0); k < numKinds; k++ {
		n := 0
		for _, in := range []bool{k.InMemory(), k.Reopenable(), k == Term} {
			if in {
				n++
			}
		}
		if n != 1 {
			t.Errorf("Kind %d 归了 %d 类，该正好 1 类", k, n)
		}
	}
	if !Term.Titled() || File.Titled() || ReplacePreview.Titled() || !RefactorPreview.Titled() || !RefactorPreview.InMemory() {
		t.Error("Titled 分错了")
	}
}

// 按能力问的问题（caps.go）不打架：文件的全文和生成的文本不重叠，单栏编辑器画的标签不是 diff。
func TestKindCaps(t *testing.T) {
	for k := Kind(0); k < numKinds; k++ {
		d := &Doc{Kind: k}
		if d.WholeFile() && d.Generated() {
			t.Errorf("Kind %d 既是文件的全文又是生成的文本", k)
		}
		if d.TextTab() && d.IsDiffView() {
			t.Errorf("Kind %d 既用单栏编辑器画又是 diff", k)
		}
		if d.FromGit() && !d.WholeFile() && !d.IsChangeDiff() {
			t.Errorf("Kind %d 从 Git 读却既不是版本也不是 Diff", k)
		}
	}
}
