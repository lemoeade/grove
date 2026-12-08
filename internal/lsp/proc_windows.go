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

func (p *execProc) killProc() error {
	p.mu.Lock()
	if p.reaped {
		p.mu.Unlock()
		return nil
	}
	proc := p.cmd.Process
	p.mu.Unlock()
	if proc == nil {
		return nil
	}
	err := proc.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// killOrphan 在 Windows 上暂未接入进程查询，直接按过期记录清理。
func killOrphan(_ *pidRecord) orphanVerdict { return orphanStale }
