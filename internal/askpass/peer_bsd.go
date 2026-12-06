//go:build darwin || freebsd || dragonfly

package askpass

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// peerSameUser 通过 LOCAL_PEERCRED 核对 unix 套接字对端进程的有效 UID 与当前用户一致。
func peerSameUser(conn net.Conn) bool {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var allowed bool
	if err := rc.Control(func(fd uintptr) {
		cred, cerr := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		allowed = cerr == nil && int(cred.Uid) == os.Geteuid()
	}); err != nil {
		return false
	}
	return allowed
}
