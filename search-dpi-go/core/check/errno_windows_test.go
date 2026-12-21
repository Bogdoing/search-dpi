//go:build windows

package check

import "syscall"

var (
	testConnReset   error = syscall.WSAECONNRESET
	testConnRefused error = syscall.Errno(10061)
	testBrokenPipe  error = syscall.WSAECONNABORTED
)
