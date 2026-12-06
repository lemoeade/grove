//go:build !darwin && !freebsd && !dragonfly && !linux && !windows

package termd

import "net"

// verifyPeer 在非 Unix 平台上为空操作。
func verifyPeer(net.Conn) error { return nil }
