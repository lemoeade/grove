package termd

// procSpec 描述要启动的伪终端 shell 进程参数。
type procSpec struct {
	Path         string
	Args, Env    []string
	Dir          string
	Cols, Rows   int
	CellW, CellH int
}

func clamp16(v int) uint16 { return uint16(max(1, min(v, 0xFFFF))) }

// pixels 是 n 格占多少像素，不知道格子多大时是 0。
func pixels(n, cell int) uint16 { return uint16(max(0, min(n*cell, 0xFFFF))) }
