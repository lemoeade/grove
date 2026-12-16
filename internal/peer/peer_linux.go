package peer

import (
	"os"

	"golang.org/x/sys/unix"
)

func check(fd uintptr) error {
	cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err == nil && int(cred.Uid) != os.Geteuid() {
		err = errOther
	}
	return err
}
