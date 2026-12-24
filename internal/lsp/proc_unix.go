//go:build unix

package lsp

import (
	"os/exec"
	"syscall"
	"time"

	"github.com/lemoeade/grove/internal/procs"
	"github.com/lemoeade/grove/internal/shellrun"
)

// setProcAttr 让语言服务器进程成为独立进程组组长，便于停止时连同子进程一并终止。
func setProcAttr(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killGroupLocked 在主进程刚退出（c.Wait 返回）后清理同进程组里的残留孙进程：
// 只要组内还有活着的孙进程，POSIX 会保留该 pgid 而不复用，这时候 SIGKILL 不会误杀复用的 PID；组里没人了什么都不发。
func (p *execProc) killGroupLocked() {
	_ = shellrun.KillGroup(p.cmd.Process.Pid, 0)
}

// Kill 终止进程组；若进程已被 Wait 回收则直接返回，避免误杀复用的 PID。
func (p *execProc) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reaped {
		return nil
	}
	return shellrun.KillGroup(p.cmd.Process.Pid, 0)
}

func killOrphan(r *pidRecord) orphanVerdict {
	p, ok := procs.Get(r.Pid)
	if !ok || !r.isOf(p) {
		return orphanStale
	}
	if p.Parent != 1 {
		return orphanAlive
	}
	shellrun.SignalGroup(r.Pid, syscall.SIGTERM)
	for end := time.Now().Add(orphanGrace); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if shellrun.SignalGroup(r.Pid, 0) != nil {
			return orphanKilled
		}
	}
	// 宽限里它自己退了、pid 又给了别的进程的，不能杀。组长退了、组里还有子进程的照杀：组还在，内核就不会把这个号给别人
	if p, ok := procs.Get(r.Pid); !ok || r.isOf(p) {
		shellrun.SignalGroup(r.Pid, syscall.SIGKILL)
	}
	return orphanKilled
}
