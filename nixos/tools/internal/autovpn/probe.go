package autovpn

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Route string

const (
	RouteDirect Route = "direct"
	RouteVLESS  Route = "vless"
)

type Outcome string

const (
	OutcomeFullDownload Outcome = "full_download"
	OutcomeBodyStall    Outcome = "body_stall"
	OutcomeTCPTimeout   Outcome = "tcp_timeout"
	OutcomeTLSError     Outcome = "tls_error"
	OutcomeHTTPError    Outcome = "http_error"
	OutcomeRedirect     Outcome = "redirect"
	OutcomeDialFail     Outcome = "dial_fail"
	OutcomeProbeError   Outcome = "probe_error"
)

func (o Outcome) DirectFailed() bool {
	switch o {
	case OutcomeTCPTimeout, OutcomeTLSError, OutcomeBodyStall, OutcomeDialFail:
		return true
	}
	return false
}

type ProbeResult struct {
	Route     Route
	Outcome   Outcome
	Status    int
	Bytes     int64
	Connect   time.Duration
	TLS       time.Duration
	FirstByte time.Duration
	Detail    string
}

type ProbeConfig struct {
	DialTimeout time.Duration
	TLSTimeout  time.Duration
	StallWindow time.Duration
	MaxBody     int64
	UserAgent   string
}

func DefaultProbeConfig() ProbeConfig {
	return ProbeConfig{
		DialTimeout: 5 * time.Second,
		TLSTimeout:  5 * time.Second,
		StallWindow: 4 * time.Second,
		MaxBody:     128 * 1024,
		UserAgent:   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Safari/605.1.15",
	}
}

// Probe fetches GET / over TLS to a pinned IP with SNI set to host, routing
// the connection through the given pinned sing-box inbound.
func Probe(ctx context.Context, route Route, proxyAddr, host, ip string, cfg ProbeConfig) ProbeResult {
	result := ProbeResult{Route: route}

	proxyConn, err := dialContext(ctx, proxyAddr, cfg.DialTimeout)
	if err != nil {
		result.Outcome = OutcomeProbeError
		result.Detail = fmt.Sprintf("proxy dial: %v", err)
		return result
	}
	defer proxyConn.Close()
	reader := &bufferedConn{Conn: proxyConn, reader: bufio.NewReader(proxyConn)}

	connectStart := time.Now()
	err = connectTunnel(ctx, reader, ip, cfg.DialTimeout)
	result.Connect = time.Since(connectStart)
	if err != nil {
		result.Outcome = OutcomeTCPTimeout
		result.Detail = fmt.Sprintf("tunnel: %v", err)
		return result
	}

	tlsStart := time.Now()
	tlsConn := tls.Client(reader, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		result.Outcome = OutcomeTLSError
		result.Detail = fmt.Sprintf("tls: %v", err)
		return result
	}
	result.TLS = time.Since(tlsStart)
	defer tlsConn.Close()

	request := fmt.Sprintf(
		"GET / HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\nAccept: text/html\r\nAccept-Encoding: gzip\r\nConnection: close\r\n\r\n",
		host, cfg.UserAgent)
	if _, err := tlsConn.Write([]byte(request)); err != nil {
		result.Outcome = OutcomeProbeError
		result.Detail = fmt.Sprintf("write request: %v", err)
		return result
	}
	responseReader := bufio.NewReader(tlsConn)
	response, err := http.ReadResponse(responseReader, nil)
	if err != nil {
		result.Outcome = OutcomeProbeError
		result.Detail = fmt.Sprintf("read response: %v", err)
		return result
	}
	defer response.Body.Close()
	result.Status = response.StatusCode
	result.FirstByte = time.Since(tlsStart) - result.TLS

	switch {
	case response.StatusCode >= 300 && response.StatusCode < 400:
		result.Outcome = OutcomeRedirect
		result.Detail = response.Header.Get("Location")
		return result
	case response.StatusCode != http.StatusOK:
		result.Outcome = OutcomeHTTPError
		result.Detail = strconv.Itoa(response.StatusCode)
		return result
	}

	bytes, stalled := readBody(tlsConn, responseReader, cfg)
	result.Bytes = bytes
	switch {
	case stalled:
		result.Outcome = OutcomeBodyStall
	case bodyComplete(response, bytes):
		result.Outcome = OutcomeFullDownload
	case bytes > 0:
		result.Outcome = OutcomeBodyStall
		result.Detail = "eof before content-length"
	default:
		result.Outcome = OutcomeProbeError
		result.Detail = "empty body"
	}
	return result
}

func bodyComplete(response *http.Response, read int64) bool {
	if response.ContentLength <= 0 {
		return true
	}
	return read >= response.ContentLength
}

// readBody drains the response until EOF, the size cap or a no-progress
// window; the deadline lives on the connection so an abandoned read can
// never race with the next one.
func readBody(conn net.Conn, reader *bufio.Reader, cfg ProbeConfig) (int64, bool) {
	buffer := make([]byte, 16*1024)
	var total int64
	for total < cfg.MaxBody {
		_ = conn.SetReadDeadline(time.Now().Add(cfg.StallWindow))
		chunk, err := reader.Read(buffer)
		total += int64(chunk)
		if total >= cfg.MaxBody {
			return total, false
		}
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return total, true
			}
			if errors.Is(err, io.EOF) {
				return total, false
			}
			return total, true
		}
	}
	return total, false
}

// bufferedConn keeps one reader across the CONNECT handshake and the TLS
// session so proxy bytes never land in a discarded buffer.
type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func dialContext(ctx context.Context, addr string, timeout time.Duration) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: timeout}
	return dialer.DialContext(ctx, "tcp", addr)
}

func connectTunnel(ctx context.Context, conn net.Conn, target string, timeout time.Duration) error {
	_ = conn.SetDeadline(time.Now().Add(timeout))
	request := "CONNECT " + target + ":443 HTTP/1.1\r\nHost: " + target + ":443\r\n\r\n"
	if _, err := conn.Write([]byte(request)); err != nil {
		return fmt.Errorf("write connect: %w", err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect, URL: &url.URL{}})
	if err != nil {
		return fmt.Errorf("read connect response: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("proxy status %d", response.StatusCode)
	}
	_ = conn.SetDeadline(time.Time{})
	return nil
}
