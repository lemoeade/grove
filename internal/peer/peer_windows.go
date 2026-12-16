package peer

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioAFUnixGetPeerPID 是问 AF_UNIX 对端进程号的控制码（SIO_AF_UNIX_GETPEERPID）。
const sioAFUnixGetPeerPID = 0x58000100

// check 比对端进程和自己的访问令牌是不是同一个用户（SID）。旧的 Windows 不认这个控制码，问不出来，放行。
func check(fd uintptr) error {
	var pid, ret uint32
	err := syscall.WSAIoctl(syscall.Handle(fd), sioAFUnixGetPeerPID, nil, 0,
		(*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &ret, nil, 0)
	if errors.Is(err, windows.WSAEOPNOTSUPP) || errors.Is(err, windows.WSAEINVAL) || err == nil && pid == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	theirs, err := tokenUser(proc)
	if err != nil {
		return err
	}
	ours, err := tokenUser(windows.CurrentProcess())
	if err != nil {
		return err
	}
	if !windows.EqualSid(theirs.User.Sid, ours.User.Sid) {
		return errOther
	}
	return nil
}

func tokenUser(proc windows.Handle) (*windows.Tokenuser, error) {
	var tok windows.Token
	if err := windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &tok); err != nil {
		return nil, err
	}
	defer tok.Close()
	return tok.GetTokenUser()
}
