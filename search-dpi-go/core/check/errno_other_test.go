//go:build !windows

package check

import "syscall"

var (
	testConnReset   error = syscall.ECONNRESET
	testConnRefused error = syscall.ECONNREFUSED
	testBrokenPipe  error = syscall.EPIPE
)
