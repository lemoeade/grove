package workspace

import (
	"maps"
	"slices"
	"testing"
)

// TestSettingsEditTables：表格一样的几项带下标（语言名）的改法。
func TestSettingsEditTables(t *testing.T) {
	var s Settings
	// 网页风格：主机名整理成小写、去空白；越界不动
	s.AddWebHost("", "gitlab")
	s.SetWebHost(0, "  Git.Example.COM ")
	s.SetWebHost(3, "x")
	if s.WebHosts[0].Host != "git.example.com" || len(s.WebHosts) != 1 {
		t.Errorf("网页风格表 %+v", s.WebHosts)
	}
	// 其他配置：名字、命令存敲的
	s.AddTermProfile()
	s.SetProfileName(0, "fish ")
	s.SetProfileShell(0, "/bin/fish")
	s.SetProfileName(5, "x")
	if p := s.TermProfiles[0]; p.Name != "fish " || p.Shell != "/bin/fish" || len(s.TermProfiles) != 1 {
		t.Errorf("其他配置 %+v", s.TermProfiles)
	}
	// 格式化表：没有表时建；有内置默认的空着回到默认（拿掉），没有的空着也留一行
	s.SetFormatter("Go", "gofumpt", true)
	s.SetFormatter("Zig", "", false)
	if !maps.Equal(s.Formatters, map[string]string{"Go": "gofumpt", "Zig": ""}) {
		t.Errorf("格式化表 %v", s.Formatters)
	}
	s.SetFormatter("Go", "", true)
	s.RemoveFormatter("Zig")
	if len(s.Formatters) != 0 {
		t.Errorf("格式化表该空了：%v", s.Formatters)
	}
	s.SetLinter("Go", "-", true)
	s.RemoveLinter("Nope")
	if !maps.Equal(s.Linters, map[string]string{"Go": "-"}) {
		t.Errorf("检查表 %v", s.Linters)
	}
	var z Settings
	z.RemoveLinter("Go") // 没有表时也不出错
}

// TestSetZoom：夹到 ZoomSteps 两头，100 存 0。
func TestSetZoom(t *testing.T) {
	var s Settings
	for _, c := range []struct{ in, want int }{{125, 125}, {100, 0}, {10, 50}, {900, 300}, {105, 105}} {
		s.SetZoom(c.in)
		if s.Zoom != c.want {
			t.Errorf("SetZoom(%d) 存了 %d，要 %d", c.in, s.Zoom, c.want)
		}
	}
	if !slices.Contains(ZoomSteps, 50) || !slices.Contains(ZoomSteps, 300) {
		t.Error("ZoomSteps 两头变了，看看 Number(\"zoom\") 的范围")
	}
}
