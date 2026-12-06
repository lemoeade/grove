//go:build !darwin && !freebsd && !dragonfly && !linux && !windows

package askpass

import "net"

// peerSameUser 在不支持对端凭据检查的平台上直接放行（依赖目录权限保护）。
func peerSameUser(net.Conn) bool { return true }
