//go:build darwin || freebsd || dragonfly

package termd

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// verifyPeer 通过 LOCAL_PEERCRED 核对对端进程的有效 UID，防止套接字创建到 chmod 0600 之间的 TOCTOU 窗口。
func verifyPeer(c net.Conn) error {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return nil
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Xucred
	var serr error
	if err := raw.Control(func(fd uintptr) {
		cred, serr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return err
	}
	if serr != nil {
		return serr
	}
	if int(cred.Uid) != os.Geteuid() {
		return fmt.Errorf("termd: 对端 uid %d 与当前用户 %d 不符", cred.Uid, os.Geteuid())
	}
	return nil
}
