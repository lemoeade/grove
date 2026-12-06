//go:build windows

package termd

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioAFUnixGetPeerPID 是 Windows AF_UNIX 获取对端进程 PID 的 WSAIoctl 控制码（SIO_AF_UNIX_GETPEERPID）。
const sioAFUnixGetPeerPID = 0x58000100

// verifyPeer 通过 SIO_AF_UNIX_GETPEERPID 取出对端进程 PID，比对其访问令牌用户 SID 与当前进程一致。
// 旧版 Windows 不支持该控制码（WSAEOPNOTSUPP / WSAEINVAL）时优雅回退放行。
func verifyPeer(c net.Conn) error {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return nil
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return err
	}
	var peerPID uint32
	var ret uint32
	var ierr error
	if err := raw.Control(func(fd uintptr) {
		ierr = syscall.WSAIoctl(
			syscall.Handle(fd),
			sioAFUnixGetPeerPID,
			nil, 0,
			(*byte)(unsafe.Pointer(&peerPID)), uint32(unsafe.Sizeof(peerPID)),
			&ret, nil, 0,
		)
	}); err != nil {
		return err
	}
	if ierr != nil {
		if errors.Is(ierr, windows.WSAEOPNOTSUPP) || errors.Is(ierr, windows.WSAEINVAL) {
			return nil
		}
		return ierr
	}
	if peerPID == 0 {
		return nil
	}
	same, err := sameTokenUser(peerPID)
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("termd: 对端进程 %d 与当前用户 SID 不符", peerPID)
	}
	return nil
}

// sameTokenUser 比较 pid 对应进程的令牌用户 SID 是否与当前进程一致。
func sameTokenUser(pid uint32) (bool, error) {
	peerProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(peerProc)
	var peerTok windows.Token
	if err := windows.OpenProcessToken(peerProc, windows.TOKEN_QUERY, &peerTok); err != nil {
		return false, err
	}
	defer peerTok.Close()
	peerUser, err := peerTok.GetTokenUser()
	if err != nil {
		return false, err
	}
	var selfTok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &selfTok); err != nil {
		return false, err
	}
	defer selfTok.Close()
	selfUser, err := selfTok.GetTokenUser()
	if err != nil {
		return false, err
	}
	return windows.EqualSid(peerUser.User.Sid, selfUser.User.Sid), nil
}
