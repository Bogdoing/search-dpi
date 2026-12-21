// Package check проверяет доступность сайта через SOCKS5-прокси (ciadpi)
// или напрямую. Повторяет dpi_tuner.check_site: TLS с проверкой сертификата
// и имени, ручной HTTP/1.1, чтение тела до body_limit.
package check

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Причины отказа. Строки не меняются: на них завязаны report.csv и отбор целей.
const (
	ReasonOK        = "ok"
	ReasonTimeout   = "timeout"
	ReasonReset     = "reset"
	ReasonEOF       = "eof"
	ReasonTLSCert   = "tls_cert"
	ReasonTLSError  = "tls_error"
	ReasonDNS       = "dns"
	ReasonRefused   = "refused"
	ReasonBadHTTP   = "bad_http"
	ReasonSocks     = "socks"
	ReasonShortRead = "short_read"
	ReasonOSError   = "oserror"
	ReasonAborted   = "aborted"
)

// Этапы проверки, на которых произошёл отказ.
const (
	StageConnect = "connect"
	StageSocks   = "socks"
	StageTLS     = "tls"
	StageHTTP    = "http"
	StageBody    = "body"
)

const (
	// DefaultTimeout — таймаут одной операции, как в Python (timeout=6.0).
	DefaultTimeout = 6 * time.Second
	// DefaultBodyLimit — сколько байт тела достаточно прочитать.
	DefaultBodyLimit = 32768
	// headLimit — предел заголовка ответа (как _read_head(limit=16384)).
	headLimit = 16384
)

// CheckResult — результат одной проверки.
// Status == 0 означает, что HTTP-статус не был получен.
type CheckResult struct {
	OK     bool
	Reason string
	Stage  string
	Ms     float64
	Status int
}

// Options — параметры проверки.
type Options struct {
	// Proxy — адрес SOCKS5 "host:port"; пусто = напрямую.
	Proxy string
	// Timeout — таймаут одной сетевой операции; <= 0 => DefaultTimeout.
	Timeout time.Duration
	// BodyLimit — предел чтения тела; <= 0 => DefaultBodyLimit.
	BodyLimit int
	// Path — путь запроса; пусто => "/".
	Path string
	// Plaintext отключает TLS. Только для тестов и отладки.
	Plaintext bool
	// RootCAs заменяет системные корни сертификатов. Обычно nil.
	// Проверка сертификата и имени при этом не отключается.
	RootCAs *x509.CertPool
	// ServerName подменяет имя для проверки сертификата (dial идёт на host).
	// Нужен для тестов; в обычной работе пусто.
	ServerName string
}

var (
	errPeerClosed  = errors.New("check: peer closed")
	errSocks       = errors.New("check: socks")
	errBadResponse = errors.New("check: bad response")
)

// Check проверяет host:port. Успех — TLS-рукопожатие с проверкой
// сертификата и имени, корректный HTTP-ответ и дочитанное тело.
// Отмена ctx даёт причину aborted.
func Check(ctx context.Context, host string, port int, opts Options) CheckResult {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	bodyLimit := opts.BodyLimit
	if bodyLimit <= 0 {
		bodyLimit = DefaultBodyLimit
	}
	path := opts.Path
	if path == "" {
		path = "/"
	}

	start := time.Now()
	stage := StageConnect
	res := func(ok bool, reason string, status int) CheckResult {
		return CheckResult{
			OK:     ok,
			Reason: reason,
			Stage:  stage,
			Ms:     float64(time.Since(start)) / float64(time.Millisecond),
			Status: status,
		}
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if opts.Proxy != "" {
		addr = opts.Proxy
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return res(false, classify(ctx, stage, err), 0)
	}
	defer conn.Close()

	// Отмена ctx закрывает соединение и прерывает любую блокирующую операцию.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	touch := func() { _ = conn.SetDeadline(time.Now().Add(timeout)) }

	if opts.Proxy != "" {
		stage = StageSocks
		if err := socks5Connect(conn, host, port, touch); err != nil {
			return res(false, classify(ctx, stage, err), 0)
		}
	}

	if !opts.Plaintext {
		stage = StageTLS
		serverName := host
		if opts.ServerName != "" {
			serverName = opts.ServerName
		}
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: serverName,
			RootCAs:    opts.RootCAs,
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return res(false, classify(ctx, stage, err), 0)
		}
		conn = tlsConn
		touch = func() { _ = conn.SetDeadline(time.Now().Add(timeout)) }
	}

	stage = StageHTTP
	touch()
	req := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + host + "\r\n" +
		"User-Agent: dpi-tuner/1\r\n" +
		"Accept: */*\r\n" +
		"Accept-Encoding: identity\r\n" +
		"Connection: close\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		return res(false, classify(ctx, stage, err), 0)
	}

	head, rest, err := readHead(conn, headLimit, touch)
	if err != nil {
		return res(false, classify(ctx, stage, err), 0)
	}
	status, headers, err := parseHead(head)
	if err != nil {
		return res(false, classify(ctx, stage, err), 0)
	}

	stage = StageBody
	ok, reason, err := readBody(conn, rest, status, headers, bodyLimit, touch)
	if err != nil {
		return res(false, classify(ctx, stage, err), status)
	}
	return res(ok, reason, status)
}

// socks5Connect выполняет CONNECT с именем хоста (ATYP=3): DNS разрешает
// прокси, как на телефоне.
func socks5Connect(conn net.Conn, host string, port int, touch func()) error {
	touch()
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return err
	}
	greeting, err := readN(conn, 2, touch)
	if err != nil {
		return err
	}
	if greeting[0] != 0x05 || greeting[1] != 0x00 {
		return errSocks
	}

	name := []byte(host)
	if len(name) == 0 || len(name) > 255 {
		return errSocks
	}
	req := make([]byte, 0, 7+len(name))
	req = append(req, 0x05, 0x01, 0x00, 0x03, byte(len(name)))
	req = append(req, name...)
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(port))
	req = append(req, portBuf[:]...)

	touch()
	if _, err := conn.Write(req); err != nil {
		return err
	}

	reply, err := readN(conn, 4, touch)
	if err != nil {
		return err
	}
	if reply[1] != 0x00 {
		return errSocks
	}
	switch reply[3] {
	case 0x01: // IPv4
		_, err = readN(conn, 6, touch)
	case 0x04: // IPv6
		_, err = readN(conn, 18, touch)
	case 0x03: // домен
		var size []byte
		size, err = readN(conn, 1, touch)
		if err == nil {
			_, err = readN(conn, int(size[0])+2, touch)
		}
	default:
		return errSocks
	}
	return err
}

// readN читает ровно n байт. Обрыв соединения — errPeerClosed.
func readN(conn net.Conn, n int, touch func()) ([]byte, error) {
	buf := make([]byte, n)
	off := 0
	for off < n {
		touch()
		m, err := conn.Read(buf[off:])
		off += m
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, errPeerClosed
			}
			return nil, err
		}
	}
	return buf, nil
}

// readHead читает заголовок ответа до пустой строки. Возвращает заголовок
// и уже прочитанный остаток (начало тела).
func readHead(r io.Reader, limit int, touch func()) (head, rest []byte, err error) {
	delim := []byte("\r\n\r\n")
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		touch()
		n, readErr := r.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > limit {
				return nil, nil, errBadResponse
			}
			if i := bytes.Index(buf, delim); i >= 0 {
				return buf[:i], buf[i+len(delim):], nil
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if len(buf) == 0 {
					return nil, nil, errPeerClosed
				}
				return nil, nil, errBadResponse
			}
			return nil, nil, readErr
		}
	}
}

// parseHead разбирает статусную строку и заголовки.
func parseHead(head []byte) (int, map[string]string, error) {
	lines := strings.Split(string(head), "\r\n")
	parts := strings.SplitN(lines[0], " ", 3)
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "HTTP/") || !isDigits(parts[1]) {
		return 0, nil, errBadResponse
	}
	status, err := strconv.Atoi(parts[1])
	if err != nil || status < 100 || status > 599 {
		return 0, nil, errBadResponse
	}
	headers := make(map[string]string, len(lines)-1)
	for _, line := range lines[1:] {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		headers[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
	return status, headers, nil
}

// readBody читает тело до min(Content-Length, limit). Обрыв раньше — short_read.
func readBody(r io.Reader, got []byte, status int, headers map[string]string, limit int, touch func()) (bool, string, error) {
	if status == 204 || status == 304 || (status >= 100 && status < 200) {
		return true, ReasonOK, nil
	}
	chunked := strings.Contains(strings.ToLower(headers["transfer-encoding"]), "chunked")
	need := -1
	if cl := headers["content-length"]; isDigits(cl) && !chunked {
		if v, err := strconv.Atoi(cl); err != nil {
			// Переполнение: Python min(int(cl), limit) дал бы limit.
			need = limit
		} else if v < limit {
			need = v
		} else {
			need = limit
		}
	}

	have := len(got)
	tmp := make([]byte, 8192)
	for {
		if need >= 0 && have >= need {
			return true, ReasonOK, nil
		}
		if need < 0 && have >= limit {
			return true, ReasonOK, nil
		}
		touch()
		n, err := r.Read(tmp)
		if n > 0 {
			have += n
			continue
		}
		if err != nil {
			if isTimeout(err) {
				if need < 0 && have > 0 {
					return true, ReasonOK, nil
				}
				return false, ReasonTimeout, nil
			}
			if errors.Is(err, io.EOF) {
				break
			}
			return false, "", err
		}
	}
	if need < 0 || have >= need {
		return true, ReasonOK, nil
	}
	return false, ReasonShortRead, nil
}

// classify переводит ошибку Go в строку причины.
func classify(ctx context.Context, stage string, err error) string {
	if ctx.Err() != nil {
		return ReasonAborted
	}
	switch {
	case errors.Is(err, errPeerClosed):
		return ReasonEOF
	case errors.Is(err, errSocks):
		return ReasonSocks
	case errors.Is(err, errBadResponse):
		return ReasonBadHTTP
	case isTimeout(err):
		return ReasonTimeout
	case isReset(err):
		return ReasonReset
	}

	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return ReasonTLSCert
	}
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &unknownAuth) {
		return ReasonTLSCert
	}
	var hostname x509.HostnameError
	if errors.As(err, &hostname) {
		return ReasonTLSCert
	}
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) {
		return ReasonTLSCert
	}
	if stage == StageTLS {
		return ReasonTLSError
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ReasonDNS
	}
	if isRefusedErrno(err) {
		return ReasonRefused
	}
	return ReasonOSError
}

func isTimeout(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout()
	}
	return false
}

func isReset(err error) bool {
	return isResetErrno(err)
}

// isDigits повторяет str.isdigit() для ASCII-цифр.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
