// Package peer 核对 unix 套接字那头的进程是不是同一个用户的：termd 和 askpass 的套接字都是 0600 的，
// 但从创建到 chmod 之间有个空当，别的用户可能正好连上。
package peer

import (
	"errors"
	"net"
)

var errOther = errors.New("peer: 对面是别的用户的进程")

// Check 在 c 那头的进程不是当前用户的、或者问不出来时返回错误。
func Check(c net.Conn) error {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return errors.New("peer: 不是 unix 套接字")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return err
	}
	var cerr error
	err = raw.Control(func(fd uintptr) { cerr = check(fd) })
	return errors.Join(err, cerr)
}
