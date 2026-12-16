//go:build darwin || freebsd || dragonfly

package peer

import (
	"os"

	"golang.org/x/sys/unix"
)

func check(fd uintptr) error {
	cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err == nil && int(cred.Uid) != os.Geteuid() {
		err = errOther
	}
	return err
}
