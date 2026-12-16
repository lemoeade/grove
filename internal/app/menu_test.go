package app

import (
	"testing"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestMenuSignature 验证 menuSignature 在勾选项、语言、终端配置、快捷键变更时变化。
func TestMenuSignature(t *testing.T) {
	a := Blank()
	a.Ws.Repos = []*Repo{repo.New("/tmp/r1")}
	a.W.Shared.RecentWs = []string{"/tmp/ws1"}
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fish", Shell: "/bin/sh", Args: []string{"-l"}}}

	s0 := a.menuSignature()

	// 勾选项变化
	a.W.Lay.Sidebar = !a.W.Lay.Sidebar
	s1 := a.menuSignature()
	if s1 == s0 {
		t.Fatal("勾选项（侧栏开关）变化后 menuSignature 未变")
	}

	// 语言变化
	oldLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(oldLang) })
	i18n.Set("en")
	s2 := a.menuSignature()
	if s2 == s1 {
		t.Fatal("语言变化后 menuSignature 未变")
	}
	i18n.Set(oldLang)

	// 终端配置变化（包括 Args）
	a.W.Shared.Settings.TermProfiles[0].Args = []string{"-i"}
	s3 := a.menuSignature()
	if s3 == s1 {
		t.Fatal("终端配置参数变化后 menuSignature 未变")
	}

	// 快捷键录键状态变化
	a.Prefs().SetKeyRecording(true)
	s4 := a.menuSignature()
	if s4 == s3 {
		t.Fatal("快捷键录制状态变化后 menuSignature 未变")
	}
	a.Prefs().SetKeyRecording(false)
}
