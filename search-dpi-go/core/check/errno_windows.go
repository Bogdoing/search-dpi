//go:build windows

package check

import (
	"errors"
	"syscall"
)

// На Windows коды сокетов — WSA*, а не POSIX. syscall.WSAECONNREFUSED
// не экспортирован, значение берётся из winsock2.h.
const wsaECONNREFUSED = syscall.Errno(10061)

func isResetErrno(err error) bool {
	return errors.Is(err, syscall.WSAECONNRESET) ||
		errors.Is(err, syscall.WSAECONNABORTED) ||
		errors.Is(err, syscall.EPIPE)
}

func isRefusedErrno(err error) bool {
	return errors.Is(err, wsaECONNREFUSED)
}
