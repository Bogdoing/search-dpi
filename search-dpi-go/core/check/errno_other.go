//go:build !windows

package check

import (
	"errors"
	"syscall"
)

func isResetErrno(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED)
}

func isRefusedErrno(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
