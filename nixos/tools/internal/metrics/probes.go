package metrics

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Probe only accepts fixed local targets, even if an arbitrary target is passed.
func Probe(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var d time.Duration
	var err error
	switch r.URL.Query().Get("module") {
	case "dns_warm":
		d, err = warmDNS(ctx, "127.0.0.1:15354")
	case "stun_game":
		d, err = stun(ctx, "127.0.0.1:13479")
	case "stun_vless":
		d, err = stun(ctx, "127.0.0.1:13478")
	default:
		http.Error(w, "unknown module", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if err != nil {
		fmt.Fprintln(w, "probe_success 0")
		return
	}
	fmt.Fprintf(w, "probe_success 1\nprobe_duration_seconds %g\n", d.Seconds())
}

func warmDNS(ctx context.Context, addr string) (time.Duration, error) {
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	// Use a trailing dot to avoid search domains. Measure only the second query.
	if _, err := resolver.LookupIP(ctx, "ip4", "github.com."); err != nil {
		return 0, err
	}
	start := time.Now()
	_, err := resolver.LookupIP(ctx, "ip4", "github.com.")
	return time.Since(start), err
}

// One STUN Binding request, without retransmission. Match the response to
// this request and never export the mapped address.
func stun(ctx context.Context, addr string) (time.Duration, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "udp4", addr)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	if until, ok := ctx.Deadline(); ok {
		if err := c.SetDeadline(until); err != nil {
			return 0, err
		}
	}
	req := [20]byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42}
	rand.Read(req[8:])
	start := time.Now()
	if _, err := c.Write(req[:]); err != nil {
		return 0, err
	}
	var reply [2048]byte
	n, err := c.Read(reply[:])
	if err != nil {
		return 0, err
	}
	if n < 20 || binary.BigEndian.Uint16(reply[:2]) != 0x0101 || int(binary.BigEndian.Uint16(reply[2:4])) != n-20 || !bytes.Equal(req[4:], reply[4:20]) {
		return 0, fmt.Errorf("invalid STUN binding response")
	}
	return time.Since(start), nil
}

// CPU time of the systemd unit includes brief startup helpers. Missing data
// must not look like an idle process.
func SplitCPUSeconds() float64 {
	data, err := os.ReadFile("/sys/fs/cgroup/system.slice/split-vpn.service/cpu.stat")
	if err != nil {
		return math.NaN()
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if raw, ok := strings.CutPrefix(line, "usage_usec "); ok {
			if us, err := strconv.ParseUint(raw, 10, 64); err == nil {
				return float64(us) / 1e6
			}
		}
	}
	return math.NaN()
}
