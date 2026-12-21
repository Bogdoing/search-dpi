package check

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"
)

// ---------- mock SOCKS5 ----------

type socksFixture struct {
	addr     string
	hosts    chan string
	requests chan []byte
}

var standardReply = []byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}

func startSocks(t *testing.T, behavior func(net.Conn)) *socksFixture {
	t.Helper()
	return startSocksReply(t, standardReply, behavior)
}

func startSocksReply(t *testing.T, reply []byte, behavior func(net.Conn)) *socksFixture {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f := &socksFixture{
		addr:     ln.Addr().String(),
		hosts:    make(chan string, 4),
		requests: make(chan []byte, 4),
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				if err := socksHandshake(conn, f, reply); err != nil {
					return
				}
				if behavior != nil {
					behavior(conn)
				}
			}(conn)
		}
	}()
	return f
}

func socksHandshake(conn net.Conn, f *socksFixture, reply []byte) error {
	greeting := make([]byte, 3)
	if _, err := io.ReadFull(conn, greeting); err != nil {
		return err
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return err
	}
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return err
	}
	switch header[3] {
	case 0x01: // IPv4
		if _, err := io.ReadFull(conn, make([]byte, 6)); err != nil {
			return err
		}
	case 0x03: // домен
		size := make([]byte, 1)
		if _, err := io.ReadFull(conn, size); err != nil {
			return err
		}
		name := make([]byte, int(size[0]))
		if _, err := io.ReadFull(conn, name); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, make([]byte, 2)); err != nil {
			return err
		}
		select {
		case f.hosts <- string(name):
		default:
		}
	case 0x04: // IPv6
		if _, err := io.ReadFull(conn, make([]byte, 18)); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unexpected atyp %d", header[3])
	}
	_, err := conn.Write(reply)
	return err
}

func drainRequest(conn net.Conn) []byte {
	var buf []byte
	tmp := make([]byte, 1024)
	for !bytes.Contains(buf, []byte("\r\n\r\n")) {
		n, err := conn.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			return buf
		}
	}
	return buf
}

func hostPort(t *testing.T, addr net.Addr) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr.String())
	if err != nil {
		t.Fatalf("split addr %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("port %q: %v", portStr, err)
	}
	return host, port
}

// ---------- сценарии из CheckSiteTests (Python) ----------

func TestCheckMockSocks(t *testing.T) {
	cases := []struct {
		name       string
		behavior   func(net.Conn)
		timeout    time.Duration
		wantOK     bool
		wantReason string
		wantStage  string
		wantStatus int
	}{
		{
			name: "ok",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello")
			},
			wantOK:     true,
			wantReason: ReasonOK,
			wantStage:  StageBody,
			wantStatus: 200,
		},
		{
			name: "short_read",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nabc")
			},
			wantReason: ReasonShortRead,
			wantStage:  StageBody,
			wantStatus: 200,
		},
		{
			name: "bad_http",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "garbage garbage\r\n\r\n")
			},
			wantReason: ReasonBadHTTP,
			wantStage:  StageHTTP,
		},
		{
			name: "bad_status",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "HTTP/1.1 999 Nope\r\n\r\n")
			},
			wantReason: ReasonBadHTTP,
			wantStage:  StageHTTP,
		},
		{
			name: "reset",
			behavior: func(c net.Conn) {
				drainRequest(c)
				if tcp, ok := c.(*net.TCPConn); ok {
					_ = tcp.SetLinger(0)
				}
				_ = c.Close()
			},
			wantReason: ReasonReset,
			wantStage:  StageHTTP,
		},
		{
			name: "timeout_http",
			behavior: func(c net.Conn) {
				drainRequest(c)
				time.Sleep(1 * time.Second)
			},
			timeout:    200 * time.Millisecond,
			wantReason: ReasonTimeout,
			wantStage:  StageHTTP,
		},
		{
			name: "eof",
			behavior: func(c net.Conn) {
				drainRequest(c)
			},
			wantReason: ReasonEOF,
			wantStage:  StageHTTP,
		},
		{
			name: "204_needs_no_body",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "HTTP/1.1 204 No Content\r\n\r\n")
			},
			wantOK:     true,
			wantReason: ReasonOK,
			wantStage:  StageBody,
			wantStatus: 204,
		},
		{
			name: "chunked",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n0\r\n\r\n")
			},
			wantOK:     true,
			wantReason: ReasonOK,
			wantStage:  StageBody,
			wantStatus: 200,
		},
		{
			name: "truncated_chunked_still_ok",
			behavior: func(c net.Conn) {
				drainRequest(c)
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhel")
			},
			wantOK:     true,
			wantReason: ReasonOK,
			wantStage:  StageBody,
			wantStatus: 200,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := startSocks(t, tc.behavior)
			timeout := tc.timeout
			if timeout == 0 {
				timeout = 2 * time.Second
			}
			got := Check(context.Background(), "example.test", 80, Options{
				Proxy:     f.addr,
				Plaintext: true,
				Timeout:   timeout,
			})
			if got.OK != tc.wantOK || got.Reason != tc.wantReason || got.Stage != tc.wantStage {
				t.Fatalf("got ok=%v reason=%q stage=%q, want ok=%v reason=%q stage=%q",
					got.OK, got.Reason, got.Stage, tc.wantOK, tc.wantReason, tc.wantStage)
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d, want %d", got.Status, tc.wantStatus)
			}
		})
	}
}

func TestCheckSocksHostNameAndRequest(t *testing.T) {
	var f *socksFixture
	f = startSocks(t, func(c net.Conn) {
		f.requests <- drainRequest(c)
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	})

	got := Check(context.Background(), "example.test", 80, Options{
		Proxy:     f.addr,
		Plaintext: true,
		Timeout:   2 * time.Second,
	})
	if !got.OK {
		t.Fatalf("check failed: %+v", got)
	}

	select {
	case host := <-f.hosts:
		if host != "example.test" {
			t.Fatalf("CONNECT host = %q, want example.test", host)
		}
	case <-time.After(time.Second):
		t.Fatal("SOCKS CONNECT with host name was not sent")
	}

	select {
	case req := <-f.requests:
		want := "GET / HTTP/1.1\r\n" +
			"Host: example.test\r\n" +
			"User-Agent: dpi-tuner/1\r\n" +
			"Accept: */*\r\n" +
			"Accept-Encoding: identity\r\n" +
			"Connection: close\r\n\r\n"
		if string(req) != want {
			t.Fatalf("request:\n got: %q\nwant: %q", req, want)
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP request was not received")
	}
}

func TestCheckSocksReplyError(t *testing.T) {
	// REP=5 (connection refused by destination) — ошибка SOCKS.
	f := startSocksReply(t, []byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0}, nil)
	got := Check(context.Background(), "example.test", 80, Options{
		Proxy:     f.addr,
		Plaintext: true,
		Timeout:   2 * time.Second,
	})
	if got.Reason != ReasonSocks || got.Stage != StageSocks {
		t.Fatalf("got %q@%q, want %q@%q", got.Reason, got.Stage, ReasonSocks, StageSocks)
	}
}

func TestCheckSocksDomainReply(t *testing.T) {
	reply := append([]byte{0x05, 0x00, 0x00, 0x03, 4}, []byte("test")...)
	reply = append(reply, 0, 0)
	f := startSocksReply(t, reply, func(c net.Conn) {
		drainRequest(c)
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	})
	got := Check(context.Background(), "example.test", 80, Options{
		Proxy:     f.addr,
		Plaintext: true,
		Timeout:   2 * time.Second,
	})
	if !got.OK {
		t.Fatalf("check failed: %+v", got)
	}
}

// ---------- прямой режим и TLS ----------

func TestCheckDirectPlaintext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	host, port := hostPort(t, srv.Listener.Addr())

	got := Check(context.Background(), host, port, Options{Plaintext: true, Timeout: 2 * time.Second})
	if !got.OK || got.Status != 200 {
		t.Fatalf("got %+v", got)
	}
}

func TestCheckDirectTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	host, port := hostPort(t, srv.Listener.Addr())

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	got := Check(context.Background(), host, port, Options{
		RootCAs: pool,
		Timeout: 2 * time.Second,
	})
	if !got.OK || got.Status != 200 {
		t.Fatalf("got %+v", got)
	}
}

func TestCheckTLSUnknownAuthority(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	host, port := hostPort(t, srv.Listener.Addr())

	got := Check(context.Background(), host, port, Options{Timeout: 2 * time.Second})
	if got.Reason != ReasonTLSCert || got.Stage != StageTLS {
		t.Fatalf("got %q@%q, want %q@%q", got.Reason, got.Stage, ReasonTLSCert, StageTLS)
	}
}

func TestCheckTLSWrongName(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	host, port := hostPort(t, srv.Listener.Addr())

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	got := Check(context.Background(), host, port, Options{
		RootCAs:    pool,
		ServerName: "wrong.example",
		Timeout:    2 * time.Second,
	})
	if got.Reason != ReasonTLSCert || got.Stage != StageTLS {
		t.Fatalf("got %q@%q, want %q@%q", got.Reason, got.Stage, ReasonTLSCert, StageTLS)
	}
}

func TestCheckTLSExpired(t *testing.T) {
	addr, pool := expiredTLSServer(t)
	host, port := hostPort(t, addr)

	got := Check(context.Background(), host, port, Options{
		RootCAs:    pool,
		ServerName: "expired.test",
		Timeout:    2 * time.Second,
	})
	if got.Reason != ReasonTLSCert || got.Stage != StageTLS {
		t.Fatalf("got %q@%q, want %q@%q", got.Reason, got.Stage, ReasonTLSCert, StageTLS)
	}
}

func TestCheckTLSHandshakeInterrupted(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		// Дочитываем ClientHello, чтобы закрытие дало чистый EOF, а не RST.
		header := make([]byte, 5)
		if _, err := io.ReadFull(conn, header); err == nil {
			size := int(binary.BigEndian.Uint16(header[3:5]))
			_, _ = io.ReadFull(conn, make([]byte, size))
		}
	}()

	host, port := hostPort(t, ln.Addr())
	got := Check(context.Background(), host, port, Options{Timeout: 2 * time.Second})
	if got.Reason != ReasonTLSError || got.Stage != StageTLS {
		t.Fatalf("got %q@%q, want %q@%q", got.Reason, got.Stage, ReasonTLSError, StageTLS)
	}
}

func TestCheckAborted(t *testing.T) {
	f := startSocks(t, func(c net.Conn) {
		drainRequest(c)
		time.Sleep(2 * time.Second)
	})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	defer cancel()

	got := Check(ctx, "example.test", 80, Options{
		Proxy:     f.addr,
		Plaintext: true,
		Timeout:   5 * time.Second,
	})
	if got.Reason != ReasonAborted {
		t.Fatalf("got %+v, want reason %q", got, ReasonAborted)
	}
}

func TestCheckRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr()
	_ = ln.Close()
	host, port := hostPort(t, addr)

	got := Check(context.Background(), host, port, Options{Plaintext: true, Timeout: time.Second})
	if got.Reason != ReasonRefused || got.Stage != StageConnect {
		t.Fatalf("got %q@%q, want %q@%q", got.Reason, got.Stage, ReasonRefused, StageConnect)
	}
}

// ---------- классификация ошибок ----------

func TestClassify(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name  string
		ctx   context.Context
		stage string
		err   error
		want  string
	}{
		{"canceled", canceled, StageHTTP, errors.New("boom"), ReasonAborted},
		{"peer_closed", context.Background(), StageHTTP, errPeerClosed, ReasonEOF},
		{"socks", context.Background(), StageSocks, errSocks, ReasonSocks},
		{"bad_http", context.Background(), StageHTTP, errBadResponse, ReasonBadHTTP},
		{"deadline", context.Background(), StageBody, os.ErrDeadlineExceeded, ReasonTimeout},
		{"reset", context.Background(), StageHTTP, testConnReset, ReasonReset},
		{"broken_pipe", context.Background(), StageHTTP, fmt.Errorf("write: %w", testBrokenPipe), ReasonReset},
		{"unknown_authority", context.Background(), StageTLS, x509.UnknownAuthorityError{}, ReasonTLSCert},
		{"hostname", context.Background(), StageTLS, x509.HostnameError{Host: "x"}, ReasonTLSCert},
		{"tls_eof", context.Background(), StageTLS, io.EOF, ReasonTLSError},
		{"dns", context.Background(), StageConnect, &net.DNSError{Err: "no such host", Name: "x"}, ReasonDNS},
		{"refused", context.Background(), StageConnect, fmt.Errorf("dial: %w", testConnRefused), ReasonRefused},
		{"oserror", context.Background(), StageConnect, errors.New("boom"), ReasonOSError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(tc.ctx, tc.stage, tc.err); got != tc.want {
				t.Fatalf("classify = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseHead(t *testing.T) {
	status, headers, err := parseHead([]byte("HTTP/1.1 200 OK\r\nContent-Length: 5\r\nTransfer-Encoding: chunked"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	if headers["content-length"] != "5" || headers["transfer-encoding"] != "chunked" {
		t.Fatalf("headers = %#v", headers)
	}

	for _, bad := range []string{
		"garbage",
		"HTTP/1.1 99 Nope",
		"HTTP/1.1 600 Nope",
		"HTTP/1.1 abc Nope",
		"HTTP/1.1",
	} {
		if _, _, err := parseHead([]byte(bad)); !errors.Is(err, errBadResponse) {
			t.Fatalf("parseHead(%q) err = %v, want bad response", bad, err)
		}
	}
}

// ---------- вспомогательное: сервер с просроченным сертификатом ----------

func expiredTLSServer(t *testing.T) (net.Addr, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ca key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "check-test-ca"},
		NotBefore:             time.Now().Add(-48 * time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("ca cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse ca: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("leaf key: %v", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "expired.test"},
		DNSNames:     []string{"expired.test"},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().Add(-24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("leaf cert: %v", err)
	}
	cert := tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				_ = conn.(*tls.Conn).Handshake()
				_, _ = io.Copy(io.Discard, conn)
			}(conn)
		}
	}()
	return ln.Addr(), pool
}
