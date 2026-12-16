package termd

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// unlockPty 让伪终端主端 fd 的从端可以打开，返回从端的路径（unlockpt、ptsname）。
func unlockPty(fd int) (string, error) {
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return "", err
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	return fmt.Sprintf("/dev/pts/%d", n), err
}
