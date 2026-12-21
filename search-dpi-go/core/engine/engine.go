// Package engine запускает и останавливает процессы ciadpi, проверяет
// готовность порта, раздаёт порты и проверяет поддержку ключей (Probe).
package engine

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	// DefaultIP — адрес, на котором слушает запущенный ciadpi.
	DefaultIP = "127.0.0.1"
	// DefaultReadyTimeout — сколько ждать, пока ciadpi начнёт слушать порт.
	DefaultReadyTimeout = 3 * time.Second
	// DefaultStopTimeout — сколько ждать после Terminate перед Kill.
	DefaultStopTimeout = 2 * time.Second

	dialTimeout  = 200 * time.Millisecond
	pollInterval = 50 * time.Millisecond
)

// EngineError — ошибка запуска/работы ciadpi. Текст сообщений сохраняет
// формулировки Python-эталона.
type EngineError struct {
	Msg string
}

func (e *EngineError) Error() string { return e.Msg }

// Engine — один запущенный экземпляр ciadpi на заданном порту.
// Объект одноразовый: после Start и Close повторный запуск не поддерживается.
type Engine struct {
	// Launcher запускает процесс; nil => ExecLauncher{}.
	Launcher ProcessLauncher
	// Binary — путь к ciadpi.
	Binary string
	// Port — локальный порт для SOCKS5.
	Port int
	// Args — аргументы стратегии (без --ip/--port).
	Args []string
	// IP — адрес прослушивания; пусто => DefaultIP.
	IP string
	// ReadyTimeout — ожидание готовности; <= 0 => DefaultReadyTimeout.
	ReadyTimeout time.Duration
	// StopTimeout — ожидание после Terminate перед Kill;
	// <= 0 => DefaultStopTimeout.
	StopTimeout time.Duration

	used      bool
	proc      Process
	watchDone chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// Start проверяет, что порт свободен, запускает ciadpi с
// --ip <ip> --port <N> <args> и ждёт, пока порт начнёт принимать соединения
// (до ReadyTimeout, опросом). Отмена ctx во время ожидания или работы
// завершает процесс. При ошибке запущенный процесс уже остановлен.
func (e *Engine) Start(ctx context.Context) error {
	if e.used {
		return &EngineError{Msg: "движок уже использован"}
	}
	e.used = true
	if err := ctx.Err(); err != nil {
		return err
	}
	ip := e.IP
	if ip == "" {
		ip = DefaultIP
	}
	readyTimeout := e.ReadyTimeout
	if readyTimeout <= 0 {
		readyTimeout = DefaultReadyTimeout
	}
	if err := checkPortBusy(ip, e.Port); err != nil {
		return err
	}
	args := make([]string, 0, 4+len(e.Args))
	args = append(args, "--ip", ip, "--port", strconv.Itoa(e.Port))
	args = append(args, e.Args...)
	launcher := e.Launcher
	if launcher == nil {
		launcher = ExecLauncher{}
	}
	p, err := launcher.Launch(LaunchSpec{Path: e.Binary, Args: args})
	if err != nil {
		return &EngineError{Msg: fmt.Sprintf("не удалось запустить %s: %v", e.Binary, err)}
	}
	e.proc = p

	addr := net.JoinHostPort(ip, strconv.Itoa(e.Port))
	deadline := time.Now().Add(readyTimeout)
	dialer := net.Dialer{Timeout: dialTimeout}
	for {
		if err := ctx.Err(); err != nil {
			_ = e.Close()
			return err
		}
		select {
		case <-p.Done():
			err := exitedError(p)
			_ = e.Close()
			return err
		case <-ctx.Done():
			_ = e.Close()
			return ctx.Err()
		default:
		}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			e.watch(ctx)
			return nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			// Процесс мог завершиться ровно на границе таймаута.
			select {
			case <-p.Done():
				exited := exitedError(p)
				_ = e.Close()
				return exited
			default:
			}
			_ = e.Close()
			return &EngineError{Msg: "не стал слушать порт вовремя"}
		}
		wait := pollInterval
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-p.Done():
			timer.Stop()
			exited := exitedError(p)
			_ = e.Close()
			return exited
		case <-ctx.Done():
			timer.Stop()
			_ = e.Close()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Close завершает процесс: Terminate, ожидание до StopTimeout, затем Kill.
// Безопасен для повторных и одновременных вызовов; после него процесс уже
// завершён и освободил порт.
func (e *Engine) Close() error {
	e.closeOnce.Do(func() {
		if e.watchDone != nil {
			close(e.watchDone)
		}
		p := e.proc
		if p == nil {
			return
		}
		e.closeErr = stopProcess(p, e.stopTimeout())
		if err := p.Close(); e.closeErr == nil {
			e.closeErr = err
		}
	})
	return e.closeErr
}

func (e *Engine) stopTimeout() time.Duration {
	if e.StopTimeout > 0 {
		return e.StopTimeout
	}
	return DefaultStopTimeout
}

// watch завершает движок при отмене ctx.
func (e *Engine) watch(ctx context.Context) {
	if ctx.Done() == nil {
		return
	}
	done := make(chan struct{})
	e.watchDone = done
	go func() {
		select {
		case <-ctx.Done():
			_ = e.Close()
		case <-done:
		}
	}()
}

// checkPortBusy повторяет проверку Python: если к порту удалось подключиться
// за 0.2 с, порт занят; любая ошибка подключения считается свободным портом.
func checkPortBusy(ip string, port int) error {
	addr := net.JoinHostPort(ip, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, dialTimeout)
	if err != nil {
		return nil
	}
	_ = conn.Close()
	return &EngineError{Msg: fmt.Sprintf("порт %d занят", port)}
}

func exitedError(p Process) *EngineError {
	return &EngineError{Msg: fmt.Sprintf("завершился с кодом %d: %s", p.ExitCode(), p.Stderr())}
}

// stopProcess повторяет Engine._stop: Terminate, ожидание timeout, затем Kill.
func stopProcess(p Process, timeout time.Duration) error {
	select {
	case <-p.Done():
		return nil
	default:
	}
	_ = p.Terminate()
	if timeout <= 0 {
		timeout = DefaultStopTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.Done():
		return nil
	case <-timer.C:
	}
	if err := p.Kill(); err != nil {
		select {
		case <-p.Done():
			return nil
		default:
			return err
		}
	}
	<-p.Done()
	return nil
}
