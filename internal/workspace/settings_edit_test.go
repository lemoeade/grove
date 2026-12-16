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

// TestSetFrostKeepsDraftProfile：改浮层底色、语言服务器闲置时间只整理自己那一项，
// 终端配置表里刚加、还没填完的行不能被顺手丢掉。
func TestSetFrostKeepsDraftProfile(t *testing.T) {
	var s Settings
	s.AddTermProfile()
	s.SetProfileName(0, "fish")
	s.SetFrost(70)
	s.SetLSPIdle(15)
	if len(s.TermProfiles) != 1 || s.TermProfiles[0].Name != "fish" {
		t.Fatalf("没填完的配置被丢了：%+v", s.TermProfiles)
	}
	if s.Frost != 70 || s.LSPIdle != 15 {
		t.Errorf("Frost %d LSPIdle %d", s.Frost, s.LSPIdle)
	}
	s.SetFrost(DefaultFrost)
	s.SetLSPIdle(MaxLSPIdle + 1)
	if s.Frost != 0 || s.LSPIdle != 0 {
		t.Errorf("越界 / 默认没存成 0：Frost %d LSPIdle %d", s.Frost, s.LSPIdle)
	}
	s.SetFrost(20)
	if s.Frost != 0 {
		t.Errorf("越界的 Frost 存成了 %d", s.Frost)
	}
}

// TestSettingsEditClamping：SetLang / SetHistoryDays / SetScrollback / SetWebHostKind 各自整理非法输入。
func TestSettingsEditClamping(t *testing.T) {
	var s Settings
	s.SetLang("zh")
	if s.Lang != "zh" {
		t.Fatalf("SetLang(zh) = %q", s.Lang)
	}
	s.SetLang("fr")
	if s.Lang != "" {
		t.Fatalf("SetLang(fr) = %q，要空", s.Lang)
	}

	s.SetHistoryDays(90)
	if s.HistoryDays != 90 {
		t.Fatalf("SetHistoryDays(90) = %d", s.HistoryDays)
	}
	s.SetHistoryDays(DefaultHistoryDays)
	if s.HistoryDays != 0 {
		t.Fatalf("SetHistoryDays(default) = %d，要 0", s.HistoryDays)
	}
	s.SetHistoryDays(13)
	if s.HistoryDays != 0 {
		t.Fatalf("SetHistoryDays(13) = %d，要 0", s.HistoryDays)
	}

	s.SetScrollback(200)
	if s.Scrollback != 200 {
		t.Fatalf("SetScrollback(200) = %d", s.Scrollback)
	}
	s.SetScrollback(-1)
	if s.Scrollback != 0 {
		t.Fatalf("SetScrollback(-1) = %d，要 0", s.Scrollback)
	}
	s.SetScrollback(5000)
	if s.Scrollback != 0 {
		t.Fatalf("SetScrollback(5000) = %d，要 0", s.Scrollback)
	}

	s.AddWebHost("git.internal", "gitlab")
	s.SetWebHostKind(0, "unknown")
	if s.WebHosts[0].Kind != "gitlab" {
		t.Fatalf("非法 kind 不应覆盖：%q", s.WebHosts[0].Kind)
	}
	s.SetWebHostKind(0, "gitea")
	if s.WebHosts[0].Kind != "gitea" {
		t.Fatalf("合法 kind 未生效：%q", s.WebHosts[0].Kind)
	}
}
