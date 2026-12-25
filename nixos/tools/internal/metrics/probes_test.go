package metrics

import (
	"context"
	"encoding/binary"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func udpServer(t *testing.T) *net.UDPConn {
	t.Helper()
	s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.SetDeadline(time.Now().Add(2*time.Second)))
	return s
}

func TestWarmDNS(t *testing.T) {
	t.Setenv("GODEBUG", "netedns0=0")
	s := udpServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := warmDNS(ctx, s.LocalAddr().String()); done <- err }()
	for range 2 {
		buf := make([]byte, 512)
		n, peer, err := s.ReadFromUDP(buf)
		require.NoError(t, err)
		require.Zero(t, binary.BigEndian.Uint16(buf[10:12]), "no EDNS OPT record")
		require.Equal(t, []byte("\x06github\x03com\x00\x00\x01\x00\x01"), buf[12:n])
		buf[2], buf[3], buf[7] = 0x81, 0x80, 1
		response := append(buf[:n], 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 192, 0, 2, 1)
		_, err = s.WriteToUDP(response, peer)
		require.NoError(t, err)
	}
	require.NoError(t, <-done)
}

func TestSTUN(t *testing.T) {
	for _, valid := range []bool{true, false} {
		s := udpServer(t)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan error, 1)
		go func() { _, err := stun(ctx, s.LocalAddr().String()); done <- err }()
		b := make([]byte, 512)
		n, peer, err := s.ReadFromUDP(b)
		require.NoError(t, err)
		require.Equal(t, 20, n)
		require.Equal(t, []byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42}, b[:8])
		b[0] = 1
		if !valid {
			b[9] ^= 1
		}
		_, err = s.WriteToUDP(b[:n], peer)
		require.NoError(t, err)
		err = <-done
		cancel()
		require.Equal(t, valid, err == nil)
	}
}

func TestProbeRejectsUnknownModule(t *testing.T) {
	w := httptest.NewRecorder()
	Probe(w, httptest.NewRequest("GET", "/probe?module=unknown", nil))
	require.Equal(t, 400, w.Code)
}

func TestTCPMarks(t *testing.T) {
	got := parseTCP(`0 0 fwmark:0x5b01 cubic retrans:1/34
0 0 fwmark:0x5b02 cubic
0 0 fwmark:0x5b03 cubic retrans:0/5
0 0 fwmark:0x5b03 cubic retrans:0/2
0 0 fwmark:0x80000 cubic retrans:0/99
0 0 cubic retrans:0/888`)
	require.Equal(t, map[string]tcpStats{"main": {1, 34}, "game": {1, 0}, "dns": {2, 7}}, got)
}
