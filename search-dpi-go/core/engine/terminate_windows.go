//go:build windows

package engine

import "os"

// terminateProcess на Windows завершает процесс, как Popen.terminate().
func terminateProcess(p *os.Process) error {
	return p.Kill()
}
