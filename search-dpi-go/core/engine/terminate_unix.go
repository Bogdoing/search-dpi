//go:build !windows

package engine

import (
	"os"
	"syscall"
)

// terminateProcess на Unix посылает SIGTERM, как Popen.terminate().
func terminateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}
