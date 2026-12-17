//go:build windows

package lsp

import (
	"errors"
	"os"
	"os/exec"

	"github.com/lemoeade/grove/internal/shellrun"
)

func setProcAttr(c *exec.Cmd) { shellrun.HideConsole(c) }

func setEnvProcAttr(c *exec.Cmd) { shellrun.HideConsole(c) }

func (p *execProc) killGroupLocked() {}

// Kill 终止进程；已经被 Wait 回收时什么都不做。
func (p *execProc) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reaped {
		return nil
	}
	err := p.cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// killOrphan 在 Windows 上暂未接入进程查询，直接按过期记录清理。
func killOrphan(_ *pidRecord) orphanVerdict { return orphanStale }
