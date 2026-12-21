package engine

import (
	"io"
	"os"
	"os/exec"
	"strings"
)

// LaunchSpec описывает один запуск процесса.
type LaunchSpec struct {
	Path string
	Args []string
}

// ProcessLauncher запускает процесс. На ПК и в тестах используется ExecLauncher,
// на Android будет отдельная реализация (путь из nativeLibraryDir, этап S).
type ProcessLauncher interface {
	Launch(spec LaunchSpec) (Process, error)
}

// Process — запущенный дочерний процесс ciadpi.
type Process interface {
	// Done закрывается после завершения процесса.
	Done() <-chan struct{}
	// ExitCode возвращает код выхода; осмыслен после закрытия Done.
	ExitCode() int
	// Stderr возвращает последние ~300 символов stderr без крайних пробелов.
	Stderr() string
	// Terminate просит процесс завершиться (на Unix SIGTERM, на Windows Kill).
	Terminate() error
	// Kill завершает процесс принудительно.
	Kill() error
	// Close освобождает ресурсы процесса.
	Close() error
}

// ExecLauncher запускает процессы через os/exec.
type ExecLauncher struct {
	// Env добавляется к окружению текущего процесса; переменные с теми же
	// именами заменяются. Нужен тестам фальшивого ciadpi.
	Env []string
}

// Launch запускает процесс с перенаправленными stdout (в /dev/null) и
// stderr (в хвостовой буфер).
func (l ExecLauncher) Launch(spec LaunchSpec) (Process, error) {
	cmd := exec.Command(spec.Path, spec.Args...)
	if len(l.Env) > 0 {
		cmd.Env = mergeEnv(os.Environ(), l.Env)
	}
	buf := newTailBuffer(stderrBufferLimit)
	cmd.Stdout = io.Discard
	cmd.Stderr = buf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &execProcess{cmd: cmd, buf: buf, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		if cmd.ProcessState != nil {
			p.exitCode = cmd.ProcessState.ExitCode()
		} else {
			p.exitCode = -1
		}
		close(p.done)
	}()
	return p, nil
}

type execProcess struct {
	cmd      *exec.Cmd
	buf      *tailBuffer
	done     chan struct{}
	exitCode int
}

func (p *execProcess) Done() <-chan struct{} { return p.done }

func (p *execProcess) ExitCode() int {
	<-p.done
	return p.exitCode
}

func (p *execProcess) Stderr() string {
	return p.buf.Tail(stderrTailLimit)
}

func (p *execProcess) Terminate() error {
	if p.cmd.Process == nil {
		return nil
	}
	return terminateProcess(p.cmd.Process)
}

func (p *execProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func (p *execProcess) Close() error { return nil }

// mergeEnv накладывает дополнительные переменные на базовое окружение.
func mergeEnv(base, extra []string) []string {
	out := append([]string(nil), base...)
	if len(extra) == 0 {
		return out
	}
	index := make(map[string]int, len(out))
	for i, kv := range out {
		if key, _, ok := strings.Cut(kv, "="); ok {
			index[key] = i
		}
	}
	for _, kv := range extra {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		if i, exists := index[key]; exists {
			out[i] = kv
		} else {
			index[key] = len(out)
			out = append(out, kv)
		}
	}
	return out
}
