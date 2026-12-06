//go:build !darwin && !linux && !windows

package termd

import (
	"errors"
	"io"
)

// proc 在不支持伪终端的平台上仅为编译占位。
type proc struct {
	done chan struct{}
	code int
}

func startProc(procSpec) (*proc, error) {
	return nil, errors.ErrUnsupported
}

func (p *proc) closeMaster()                              {}
func (p *proc) Read([]byte) (int, error)                  { return 0, io.EOF }
func (p *proc) Write([]byte) (int, error)                 { return 0, errors.ErrUnsupported }
func (p *proc) pid() int                                  { return 0 }
func (p *proc) resize(cols, rows, cellW, cellH int) error { return errors.ErrUnsupported }
func (p *proc) busy() bool                                { return false }
func (p *proc) hangup()                                   {}
