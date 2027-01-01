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
	"net/netip"
	"net/url"
	"strconv"
	"strings"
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
	DialTimeout   time.Duration
	TLSTimeout    time.Duration
	HeaderTimeout time.Duration
	TotalTimeout  time.Duration
	StallWindow   time.Duration
	MaxBody       int64
	UserAgent     string
	Resolve       func(ctx context.Context, host string) ([]netip.Addr, error)
	ForbiddenIPs  []netip.Addr
}

func DefaultProbeConfig() ProbeConfig {
	return ProbeConfig{
		DialTimeout:   5 * time.Second,
		TLSTimeout:    5 * time.Second,
		HeaderTimeout: 5 * time.Second,
		TotalTimeout:  20 * time.Second,
		StallWindow:   4 * time.Second,
		MaxBody:       128 * 1024,
		UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) " +
			"AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Safari/605.1.15",
	}
}

// Probe fetches GET / over TLS to a pinned IP with SNI set to host, routing
// the connection through the given pinned sing-box inbound. A single
// same-site redirect (exact host or www crossover) is followed once to the
// real page; cross-domain and plaintext targets are recorded, not followed.
func Probe(ctx context.Context, route Route, proxyAddr, host, ip string, cfg ProbeConfig) ProbeResult {
	ctx, cancel := context.WithTimeout(ctx, cfg.TotalTimeout)
	defer cancel()
	result := probeOnce(ctx, route, proxyAddr, host, ip, "/", cfg)
	if result.Outcome != OutcomeRedirect || cfg.Resolve == nil {
		return result
	}
	target, path, ok := redirectTarget(host, result.Detail)
	if !ok {
		return result
	}
	addrs, err := cfg.Resolve(ctx, target)
	if err != nil {
		result.Detail = "redirect resolve: " + err.Error()
		return result
	}
	public := PublicIPs(addrs, cfg.ForbiddenIPs)
	if len(public) == 0 {
		result.Detail = "redirect target has no public address"
		return result
	}
	followed := probeOnce(ctx, route, proxyAddr, target, public[0].String(), path, cfg)
	followed.Detail = strings.TrimPrefix("redirect→"+target+": "+followed.Detail, ": ")
	return followed
}

// redirectTarget resolves a Location header against the original host; ok is
// false for cross-domain and plaintext http targets. Same site means the
// hosts have the same label count and differ at most in the leftmost label
// (example.com to www./en./m.example.com), which keeps shared-hosting
// domains like pages.dev from vouching for each other.
func redirectTarget(host, location string) (target, path string, ok bool) {
	if location == "" {
		return "", "", false
	}
	if strings.HasPrefix(location, "/") {
		return host, location, true
	}
	parsed, err := url.Parse(location)
	if err != nil || parsed.Host == "" {
		return "", "", false
	}
	if parsed.Scheme != "https" {
		return "", "", false
	}
	if !sameSiteHost(host, parsed.Host) {
		return "", "", false
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.Host, parsed.Path, true
}

// sameSiteHost compares hosts after stripping common mirror prefixes, so
// www./en./m. variants vouch for each other while shared-hosting neighbours
// (x.pages.dev vs y.pages.dev) do not.
func sameSiteHost(a, b string) bool {
	return stripMirrorPrefix(a) == stripMirrorPrefix(b)
}

func stripMirrorPrefix(host string) string {
	if i := strings.IndexByte(host, '.'); i > 0 && mirrorPrefixes[host[:i]] {
		return host[i+1:]
	}
	return host
}

var mirrorPrefixes = map[string]bool{"www": true, "en": true, "m": true, "mobile": true}

// A compressed landing page can fit below the stall threshold even when its JS and CSS cannot.
func probeRequest(host, path, userAgent string) string {
	return fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\n"+
		"Accept: text/html\r\nAccept-Encoding: identity\r\nConnection: close\r\n\r\n", path, host, userAgent)
}

func probeOnce(ctx context.Context, route Route, proxyAddr, host, ip, path string, cfg ProbeConfig) ProbeResult {
	result := ProbeResult{Route: route}

	proxyConn, err := dialContext(ctx, proxyAddr, cfg.DialTimeout)
	if err != nil {
		result.Outcome = OutcomeProbeError
		result.Detail = fmt.Sprintf("proxy dial: %v", err)
		return result
	}
	var body io.ReadCloser
	defer func() {
		_ = proxyConn.Close()
		if body != nil {
			_ = body.Close()
		}
	}()
	// Cancellation must also interrupt reads after the TLS handshake.
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = proxyConn.Close()
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	reader := &bufferedConn{Conn: proxyConn, reader: bufio.NewReader(proxyConn)}

	connectStart := time.Now()
	err = connectTunnel(reader, ip, cfg.DialTimeout)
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
	tlsCtx, cancel := context.WithTimeout(ctx, cfg.TLSTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(tlsCtx); err != nil {
		result.Outcome = OutcomeTLSError
		result.Detail = fmt.Sprintf("tls: %v", err)
		return result
	}
	result.TLS = time.Since(tlsStart)
	if err := tlsConn.SetDeadline(time.Now().Add(cfg.HeaderTimeout)); err != nil {
		result.Outcome = OutcomeProbeError
		result.Detail = err.Error()
		return result
	}

	request := probeRequest(host, path, cfg.UserAgent)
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
	body = response.Body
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

	bytes, stalled := readBody(tlsConn, response.Body, cfg)
	result.Bytes = bytes
	switch {
	case stalled:
		result.Outcome = OutcomeBodyStall
	case bodyComplete(response, bytes, cfg.MaxBody):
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

func bodyComplete(response *http.Response, read, limit int64) bool {
	if read >= limit {
		return true
	}
	return read > 0 && (response.ContentLength < 0 || read >= response.ContentLength)
}

// readBody drains the response until EOF, the size cap or a no-progress
// window; the deadline lives on the connection so an abandoned read can
// never race with the next one.
func readBody(conn net.Conn, reader io.Reader, cfg ProbeConfig) (int64, bool) {
	buffer := make([]byte, 16*1024)
	var total int64
	for total < cfg.MaxBody {
		_ = conn.SetReadDeadline(time.Now().Add(cfg.StallWindow))
		chunk, err := reader.Read(buffer[:min(int64(len(buffer)), cfg.MaxBody-total)])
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

func connectTunnel(conn net.Conn, target string, timeout time.Duration) error {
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
	return conn.SetDeadline(time.Time{})
}
