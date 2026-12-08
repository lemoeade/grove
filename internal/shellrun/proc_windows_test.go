//go:build windows

package shellrun

import (
	"os/exec"
	"testing"
)

func TestSetProcGroupHidesConsole(t *testing.T) {
	c := exec.Command("git", "--version")
	SetProcGroup(c, 0)
	if c.SysProcAttr == nil || c.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Fatal("没设 CREATE_NO_WINDOW")
	}
	if out, err := c.CombinedOutput(); err != nil || len(out) == 0 {
		t.Fatalf("隐藏控制台后读不到输出：%q %v", out, err)
	}
}
