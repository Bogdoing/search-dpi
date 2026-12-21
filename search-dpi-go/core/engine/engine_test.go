package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/fakeciadpi"
)

func TestMain(m *testing.M) {
	if code, ok := fakeciadpi.RunIfEnabled(); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func fakeBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("не удалось найти тестовый бинарник: %v", err)
	}
	return exe
}

func fakeLauncher(mode string, extra ...string) ExecLauncher {
	env := []string{fakeciadpi.EnvMode + "=" + mode}
	env = append(env, extra...)
	return ExecLauncher{Env: env}
}

func mustFreePort(t *testing.T) int {
	t.Helper()
	port, err := FreePort()
	if err != nil {
		t.Fatalf("FreePort: %v", err)
	}
	return port
}

func localAddr(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

func dialPort(port int) error {
	conn, err := net.DialTimeout("tcp", localAddr(port), 300*time.Millisecond)
	if err != nil {
		return err
	}
	_ = conn.Close()
	return nil
}

func waitPortClosed(t *testing.T, port int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if err := dialPort(port); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("порт %d всё ещё принимает соединения", port)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEngineStartsAndStops(t *testing.T) {
	port := mustFreePort(t)
	e := &Engine{
		Launcher: fakeLauncher(fakeciadpi.ModeEngine),
		Binary:   fakeBinary(t),
		Port:     port,
		Args:     []string{"--disorder", "1"},
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := dialPort(port); err != nil {
		t.Fatalf("запущенный движок не принимает соединения: %v", err)
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitPortClosed(t, port, time.Second)
	if err := e.Close(); err != nil {
		t.Fatalf("повторный Close: %v", err)
	}
}

func TestEngineInvalidArgsRaise(t *testing.T) {
	port := mustFreePort(t)
	e := &Engine{
		Launcher: fakeLauncher(fakeciadpi.ModeEngine),
		Binary:   fakeBinary(t),
		Port:     port,
		Args:     []string{"--bad"},
	}
	err := e.Start(context.Background())
	if err == nil {
		t.Fatal("ожидалась ошибка EngineError")
	}
	var ee *EngineError
	if !errors.As(err, &ee) {
		t.Fatalf("ошибка не EngineError: %T %v", err, err)
	}
	if !strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("в ошибке нет stderr процесса: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "завершился с кодом 2") {
		t.Fatalf("в ошибке нет кода выхода: %q", err.Error())
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestEngineBusyPortDetected(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	e := &Engine{
		Launcher: fakeLauncher(fakeciadpi.ModeEngine),
		Binary:   fakeBinary(t),
		Port:     port,
	}
	err = e.Start(context.Background())
	if err == nil {
		t.Fatal("ожидалась ошибка занятого порта")
	}
	var ee *EngineError
	if !errors.As(err, &ee) {
		t.Fatalf("ошибка не EngineError: %T %v", err, err)
	}
	if !strings.Contains(err.Error(), "занят") || !strings.Contains(err.Error(), strconv.Itoa(port)) {
		t.Fatalf("неожиданный текст ошибки занятого порта: %q", err.Error())
	}
}

func TestEngineMissingBinary(t *testing.T) {
	e := &Engine{
		Launcher: fakeLauncher(fakeciadpi.ModeEngine),
		Binary:   filepath.Join(t.TempDir(), "no-such-ciadpi"),
		Port:     mustFreePort(t),
	}
	err := e.Start(context.Background())
	if err == nil {
		t.Fatal("ожидалась ошибка запуска отсутствующего бинарника")
	}
	var ee *EngineError
	if !errors.As(err, &ee) {
		t.Fatalf("ошибка не EngineError: %T %v", err, err)
	}
	if !strings.Contains(err.Error(), "не удалось запустить") {
		t.Fatalf("неожиданный текст ошибки: %q", err.Error())
	}
}

func TestEngineReadyTimeout(t *testing.T) {
	port := mustFreePort(t)
	e := &Engine{
		Launcher:     fakeLauncher(fakeciadpi.ModeEngine),
		Binary:       fakeBinary(t),
		Port:         port,
		Args:         []string{"--no-listen"},
		ReadyTimeout: 150 * time.Millisecond,
	}
	started := time.Now()
	err := e.Start(context.Background())
	elapsed := time.Since(started)
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута готовности")
	}
	var ee *EngineError
	if !errors.As(err, &ee) {
		t.Fatalf("ошибка не EngineError: %T %v", err, err)
	}
	if !strings.Contains(err.Error(), "не стал слушать порт вовремя") {
		t.Fatalf("неожиданный текст ошибки: %q", err.Error())
	}
	if elapsed >= 1800*time.Millisecond {
		t.Fatalf("зависший процесс не был завершён вовремя: %v", elapsed)
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestEngineContextCancelStopsProcess(t *testing.T) {
	port := mustFreePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		Launcher: fakeLauncher(fakeciadpi.ModeEngine),
		Binary:   fakeBinary(t),
		Port:     port,
	}
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := dialPort(port); err != nil {
		t.Fatalf("движок не слушает: %v", err)
	}
	cancel()
	waitPortClosed(t, port, 2*time.Second)
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestEngineCancelDuringStartStopsProcess(t *testing.T) {
	port := mustFreePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		Launcher:     fakeLauncher(fakeciadpi.ModeEngine),
		Binary:       fakeBinary(t),
		Port:         port,
		Args:         []string{"--no-listen"},
		ReadyTimeout: 3 * time.Second,
	}
	done := make(chan error, 1)
	go func() {
		done <- e.Start(ctx)
	}()
	// Дадим процессу запуститься и подождать немного, затем отменим.
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ожидалась context.Canceled, получено %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start не завершился после отмены ctx")
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestGroupCleansUpOnPanic(t *testing.T) {
	launcher := fakeLauncher(fakeciadpi.ModeEngine)
	binary := fakeBinary(t)
	ports := []int{mustFreePort(t), mustFreePort(t)}
	var group Group
	func() {
		defer func() {
			if recover() == nil {
				t.Error("паника не была перехвачена тестом")
			}
		}()
		defer group.CloseAll()
		for _, port := range ports {
			e := &Engine{Launcher: launcher, Binary: binary, Port: port}
			if err := group.Start(context.Background(), e); err != nil {
				t.Fatalf("Group.Start: %v", err)
			}
			if err := dialPort(port); err != nil {
				t.Fatalf("движок на порту %d не слушает: %v", port, err)
			}
		}
		panic("тестовая паника")
	}()
	for _, port := range ports {
		waitPortClosed(t, port, time.Second)
	}
	latePort := mustFreePort(t)
	late := &Engine{Launcher: launcher, Binary: binary, Port: latePort}
	if err := group.Start(context.Background(), late); !errors.Is(err, ErrGroupClosed) {
		t.Fatalf("ожидалась ErrGroupClosed, получено %v", err)
	}
	waitPortClosed(t, latePort, time.Second)
	group.CloseAll()
}

func TestProbe(t *testing.T) {
	binary := fakeBinary(t)
	ctx := context.Background()

	ok, err := Probe(ctx, fakeLauncher(fakeciadpi.ModeEngine), binary, "--disorder", "1")
	if err != nil || !ok {
		t.Fatalf("Probe(--disorder 1): ok=%v err=%v", ok, err)
	}
	reject := fakeLauncher(fakeciadpi.ModeEngine, fakeciadpi.EnvReject+"=--md5sig")
	ok, err = Probe(ctx, reject, binary, "--md5sig")
	if err != nil || ok {
		t.Fatalf("Probe(--md5sig с отказом): ok=%v err=%v", ok, err)
	}
	missing := filepath.Join(t.TempDir(), "no-such-ciadpi")
	if _, err := Probe(ctx, fakeLauncher(fakeciadpi.ModeEngine), missing, "--disorder"); err == nil {
		t.Fatal("ожидалась ошибка Probe для отсутствующего бинарника")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := Probe(canceled, fakeLauncher(fakeciadpi.ModeEngine), binary, "--disorder"); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("Probe с отменённым ctx: ok=%v err=%v", ok, err)
	}
	timeoutCtx, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	started := time.Now()
	ok, err = Probe(timeoutCtx, fakeLauncher(fakeciadpi.ModeEngine), binary, "--probe-hang")
	if ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Probe с таймаутом: ok=%v err=%v", ok, err)
	}
	if elapsed := time.Since(started); elapsed >= 1800*time.Millisecond {
		t.Fatalf("Probe не завершил зависший процесс вовремя: %v", elapsed)
	}
}

func TestTailBuffer(t *testing.T) {
	buf := newTailBuffer(8)
	_, _ = buf.Write([]byte("abcdef"))
	_, _ = buf.Write([]byte("ghijkl"))
	if got := buf.Tail(300); got != "efghijkl" {
		t.Fatalf("Tail: %q", got)
	}
	if got := buf.Tail(3); got != "jkl" {
		t.Fatalf("Tail(3): %q", got)
	}
	text := newTailBuffer(64)
	_, _ = text.Write([]byte("  привет  \n"))
	if got := text.Tail(300); got != "привет" {
		t.Fatalf("Tail strip: %q", got)
	}
	if got := text.Tail(3); got != "вет" {
		t.Fatalf("Tail unicode: %q", got)
	}
	if got := text.Tail(100); got != "привет" {
		t.Fatalf("Tail длинный лимит: %q", got)
	}
}

func TestEngineCheckThroughFakeProxy(t *testing.T) {
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2")
		_, _ = io.WriteString(w, "ok")
	}))
	defer httpSrv.Close()
	httpPort := httpSrv.Listener.Addr().(*net.TCPAddr).Port

	t.Run("с --disorder проходит", func(t *testing.T) {
		port := mustFreePort(t)
		launcher := ExecLauncher{Env: []string{
			fakeciadpi.EnvMode + "=" + fakeciadpi.ModeProxy,
			fakeciadpi.EnvHTTPPort + "=" + strconv.Itoa(httpPort),
		}}
		e := &Engine{
			Launcher: launcher,
			Binary:   fakeBinary(t),
			Port:     port,
			Args:     []string{"--disorder", "1"},
		}
		if err := e.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer e.Close()
		res := check.Check(context.Background(), "example.test", 80, check.Options{
			Proxy:     localAddr(port),
			Timeout:   2 * time.Second,
			Plaintext: true,
		})
		if !res.OK || res.Status != 200 {
			t.Fatalf("check через фальшивый ciadpi: %+v", res)
		}
	})

	t.Run("без --disorder не проходит", func(t *testing.T) {
		port := mustFreePort(t)
		launcher := ExecLauncher{Env: []string{
			fakeciadpi.EnvMode + "=" + fakeciadpi.ModeProxy,
			fakeciadpi.EnvHTTPPort + "=" + strconv.Itoa(httpPort),
		}}
		e := &Engine{
			Launcher: launcher,
			Binary:   fakeBinary(t),
			Port:     port,
		}
		if err := e.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer e.Close()
		res := check.Check(context.Background(), "example.test", 80, check.Options{
			Proxy:     localAddr(port),
			Timeout:   1 * time.Second,
			Plaintext: true,
		})
		if res.OK {
			t.Fatalf("без --disorder проверка не должна проходить: %+v", res)
		}
	})
}
