//go:build !darwin

package version

import "runtime"

// System 是这台机器的系统和架构，如 "linux · amd64"。
func System() string { return runtime.GOOS + " · " + runtime.GOARCH }
