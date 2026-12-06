//go:build windows

package askpass

import (
	"errors"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioAFUnixGetPeerPID 是 Windows AF_UNIX 获取对端进程 PID 的 WSAIoctl 控制码（SIO_AF_UNIX_GETPEERPID）。
const sioAFUnixGetPeerPID = 0x58000100

// peerSameUser 通过 SIO_AF_UNIX_GETPEERPID 核对 AF_UNIX 对端进程的访问令牌用户 SID 与当前进程一致。
// 旧版 Windows 不支持该控制码（WSAEOPNOTSUPP / WSAEINVAL）时优雅回退放行。
func peerSameUser(conn net.Conn) bool {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var peerPID uint32
	var ret uint32
	var ierr error
	if err := rc.Control(func(fd uintptr) {
		ierr = syscall.WSAIoctl(
			syscall.Handle(fd),
			sioAFUnixGetPeerPID,
			nil, 0,
			(*byte)(unsafe.Pointer(&peerPID)), uint32(unsafe.Sizeof(peerPID)),
			&ret, nil, 0,
		)
	}); err != nil {
		return false
	}
	if ierr != nil {
		return errors.Is(ierr, windows.WSAEOPNOTSUPP) || errors.Is(ierr, windows.WSAEINVAL)
	}
	if peerPID == 0 {
		return true
	}
	return sameTokenUser(peerPID)
}

// sameTokenUser 比较 pid 对应进程的令牌用户 SID 是否与当前进程一致。
func sameTokenUser(pid uint32) bool {
	peerProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(peerProc)
	var peerTok windows.Token
	if err := windows.OpenProcessToken(peerProc, windows.TOKEN_QUERY, &peerTok); err != nil {
		return false
	}
	defer peerTok.Close()
	peerUser, err := peerTok.GetTokenUser()
	if err != nil {
		return false
	}
	var selfTok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &selfTok); err != nil {
		return false
	}
	defer selfTok.Close()
	selfUser, err := selfTok.GetTokenUser()
	if err != nil {
		return false
	}
	return windows.EqualSid(peerUser.User.Sid, selfUser.User.Sid)
}
