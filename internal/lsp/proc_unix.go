//go:build unix

package lsp

import (
	"errors"
	"os/exec"
	"syscall"
	"time"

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
	if err := syscall.Kill(r.Pid, 0); errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM) {
		return orphanStale // 不在了，或者是别的用户的进程
	}
	pi, err := procFacts(r.Pid)
	if err != nil {
		if errors.Is(err, errNoProc) {
			return orphanStale
		}
		return orphanAlive // ps 超时或输出异常时保守跳过，不误删记录也不杀进程
	}
	if !isOrphanOf(r, pi) {
		return orphanStale
	}
	if pi.ppid != 1 {
		return orphanAlive
	}
	target := r.Pid
	if pi.pgid == r.Pid {
		target = -r.Pid
	}
	syscall.Kill(target, syscall.SIGTERM)
	for end := time.Now().Add(orphanGrace); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(target, 0) != nil {
			return orphanKilled
		}
	}
	// 宽限期后先重新核对 procFacts，防止宽限期内 PID 被其他进程复用导致误杀
	switch pi2, err := procFacts(r.Pid); {
	case err == nil:
		if isOrphanOf(r, pi2) && pi2.ppid == 1 {
			killTarget := r.Pid
			if target < 0 && pi2.pgid == r.Pid {
				killTarget = -r.Pid
			}
			syscall.Kill(killTarget, syscall.SIGKILL)
		}
	case errors.Is(err, errNoProc):
		if target < 0 && syscall.Kill(target, 0) == nil {
			// 组长已退出但组内仍有子进程占着该 pgid（内核此时不会复用此 pgid），补发 SIGKILL 清理子进程
			syscall.Kill(target, syscall.SIGKILL)
		}
	default:
		// ps 超时或输出异常：核对不了不补杀，也不算杀掉（以前照样报 orphanKilled，记录被删，不理 SIGTERM 的进程就再没人管了）；
		// 留着记录，下次启动再清
		return orphanAlive
	}
	return orphanKilled
}
