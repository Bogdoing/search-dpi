// Package fakeciadpi — тестовый «перезапуск тестового бинарника» вместо
// Python-скрипта с shebang: TestMain вызывает RunIfEnabled, и если задана
// переменная окружения, процесс ведёт себя как фальшивый ciadpi. Так тесты
// движка и сквозные тесты работают и на Windows, и на Linux.
package fakeciadpi

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// EnvMode включает фальшивый режим.
	EnvMode = "DPI_FAKE_CIADPI"
	// ModeEngine — фальшивый ciadpi: слушает --port и принимает соединения.
	ModeEngine = "engine"
	// ModeProxy — фальшивый SOCKS5-прокси: работает только с --disorder и
	// перенаправляет соединения на 127.0.0.1:$DPI_FAKE_HTTP_PORT.
	ModeProxy = "proxy"
	// EnvReject — список ключей через запятую, которые фальшивый бинарник
	// отвергает как unknown option (для тестов Probe/Caps).
	EnvReject = "DPI_FAKE_REJECT"
	// EnvHTTPPort — порт локального HTTP-сервера для ModeProxy.
	EnvHTTPPort = "DPI_FAKE_HTTP_PORT"
	// EnvProxyAlways — если равно "1", ModeProxy проксирует и без --disorder.
	// Нужно CLI-тестам: шаг 2 запускает ciadpi без параметров.
	EnvProxyAlways = "DPI_FAKE_PROXY_ALWAYS"
)

// RunIfEnabled проверяет EnvMode. Если переменная пуста, возвращает (0, false).
// Иначе выполняет роль фальшивого процесса и возвращает код выхода и true.
func RunIfEnabled() (int, bool) {
	mode := os.Getenv(EnvMode)
	if mode == "" {
		return 0, false
	}
	return run(mode, os.Args[1:]), true
}

func run(mode string, args []string) int {
	if hasArg(args, "--bad") {
		fmt.Fprintln(os.Stderr, "unknown option -- bad")
		return 2
	}
	if rejected := rejectedFlags(); len(rejected) > 0 {
		for _, a := range args {
			if rejected[a] {
				fmt.Fprintf(os.Stderr, "unknown option -- %s\n", strings.TrimLeft(a, "-"))
				return 2
			}
		}
	}
	if hasArg(args, "--probe-hang") {
		time.Sleep(30 * time.Second)
		return 0
	}
	if hasArg(args, "--help") {
		fmt.Fprintln(os.Stdout, "fake ciadpi --help")
		return 0
	}
	switch mode {
	case ModeEngine:
		return runEngine(args)
	case ModeProxy:
		return runProxy(args)
	default:
		fmt.Fprintf(os.Stderr, "fakeciadpi: неизвестный режим %q\n", mode)
		return 2
	}
}

func rejectedFlags() map[string]bool {
	raw := strings.TrimSpace(os.Getenv(EnvReject))
	if raw == "" {
		return nil
	}
	out := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out[p] = true
		}
	}
	return out
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func findOption(args []string, name string) (string, bool) {
	prefix := name + "="
	for i := 0; i < len(args); i++ {
		if args[i] == name && i+1 < len(args) {
			return args[i+1], true
		}
		if strings.HasPrefix(args[i], prefix) {
			return strings.TrimPrefix(args[i], prefix), true
		}
	}
	return "", false
}

func parsePort(args []string) (int, error) {
	raw, ok := findOption(args, "--port")
	if !ok {
		return 0, errors.New("fakeciadpi: нет --port")
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port <= 0 || port > 65535 {
		return 0, fmt.Errorf("fakeciadpi: неверный --port %q", raw)
	}
	return port, nil
}

func runEngine(args []string) int {
	if hasArg(args, "--no-listen") {
		time.Sleep(30 * time.Second)
		return 0
	}
	port, err := parsePort(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	ip := "127.0.0.1"
	if v, ok := findOption(args, "--ip"); ok && v != "" {
		ip = v
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer ln.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_ = conn.Close()
	}
}

func runProxy(args []string) int {
	port, err := parsePort(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	rawHTTP := os.Getenv(EnvHTTPPort)
	httpPort, err := strconv.Atoi(rawHTTP)
	if err != nil || httpPort <= 0 || httpPort > 65535 {
		fmt.Fprintf(os.Stderr, "fakeciadpi: неверный %s=%q\n", EnvHTTPPort, rawHTTP)
		return 2
	}
	works := hasArg(args, "--disorder") || os.Getenv(EnvProxyAlways) == "1"
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer ln.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		go handleProxy(conn, works, httpPort)
	}
}

func handleProxy(conn net.Conn, works bool, httpPort int) {
	defer conn.Close()
	if err := readGreeting(conn); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	if err := readConnectRequest(conn); err != nil {
		return
	}
	if !works {
		return
	}
	up, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(httpPort)), 2*time.Second)
	if err != nil {
		return
	}
	defer up.Close()
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(up, conn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, up)
		done <- struct{}{}
	}()
	<-done
}

func readGreeting(r io.Reader) error {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return err
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(r, methods); err != nil {
		return err
	}
	if head[0] != 0x05 {
		return errors.New("fakeciadpi: не SOCKS5")
	}
	return nil
}

func readConnectRequest(r io.Reader) error {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return err
	}
	var rest int
	switch head[3] {
	case 0x01: // IPv4
		rest = 4 + 2
	case 0x03: // домен
		var n [1]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return err
		}
		rest = int(n[0]) + 2
	case 0x04: // IPv6
		rest = 16 + 2
	default:
		return errors.New("fakeciadpi: неизвестный ATYP")
	}
	buf := make([]byte, rest)
	_, err := io.ReadFull(r, buf)
	return err
}
