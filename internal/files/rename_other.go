//go:build !darwin && !linux

package files

import "errors"

func renameExcl(string, string) error { return errors.ErrUnsupported }
