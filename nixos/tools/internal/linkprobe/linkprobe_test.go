package linkprobe

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

var testLabels = prometheus.Labels{"interface": "eno1", "target": "192.168.2.2"}

type fakePinger struct {
	calls atomic.Int64
	err   error
	delay time.Duration
}

func (f *fakePinger) Resolve(ip net.IP, timeout time.Duration) (net.HardwareAddr, time.Duration, error) {
	f.calls.Add(1)
	if f.err != nil {
		return nil, 0, f.err
	}
	return net.HardwareAddr{0x50, 0xff, 0x20, 0xa5, 0x57, 0xa3}, f.delay, nil
}

func newTestProber(t *testing.T, pinger Pinger) *Prober {
	t.Helper()
	target := net.ParseIP("192.168.2.2")
	require.NotNil(t, target)
	return New(pinger, target, time.Second, 500*time.Millisecond, testLabels)
}

func TestProbeOnceSuccessSetsUpAndRTT(t *testing.T) {
	pinger := &fakePinger{delay: 250 * time.Microsecond}
	p := newTestProber(t, pinger)

	require.NoError(t, p.probeOnce())

	p.mu.Lock()
	defer p.mu.Unlock()
	require.Equal(t, 1.0, p.up)
	require.Equal(t, 250e-6, p.rtt)
	require.Equal(t, int64(1), pinger.calls.Load())
}

func TestProbeOnceTimeoutMarksDown(t *testing.T) {
	pinger := &fakePinger{err: errors.New("i/o timeout")}
	p := newTestProber(t, pinger)

	require.Error(t, p.probeOnce())

	p.mu.Lock()
	defer p.mu.Unlock()
	require.Equal(t, 0.0, p.up)
}

func TestProbeOnceRecoversAfterFailure(t *testing.T) {
	pinger := &fakePinger{err: errors.New("i/o timeout")}
	p := newTestProber(t, pinger)

	require.Error(t, p.probeOnce())
	pinger.err = nil
	require.NoError(t, p.probeOnce())

	p.mu.Lock()
	defer p.mu.Unlock()
	require.Equal(t, 1.0, p.up)
}

func TestCollectEmitsMetricsWithConstLabels(t *testing.T) {
	pinger := &fakePinger{delay: time.Millisecond}
	p := newTestProber(t, pinger)
	require.NoError(t, p.probeOnce())

	reg := prometheus.NewRegistry()
	require.NoError(t, reg.Register(p))

	const expected = `
# HELP link_probe_rtt_seconds Round-trip of the last successful ARP resolve, seconds.
# TYPE link_probe_rtt_seconds gauge
link_probe_rtt_seconds{interface="eno1",target="192.168.2.2"} 0.001
# HELP link_probe_up 1 when the ARP probe got a reply within timeout.
# TYPE link_probe_up gauge
link_probe_up{interface="eno1",target="192.168.2.2"} 1
`
	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(expected),
		"link_probe_up", "link_probe_rtt_seconds"))
}

func TestCollectDefaultsToDownBeforeFirstProbe(t *testing.T) {
	p := newTestProber(t, &fakePinger{})

	reg := prometheus.NewRegistry()
	require.NoError(t, reg.Register(p))

	const expected = `
# HELP link_probe_rtt_seconds Round-trip of the last successful ARP resolve, seconds.
# TYPE link_probe_rtt_seconds gauge
link_probe_rtt_seconds{interface="eno1",target="192.168.2.2"} 0
# HELP link_probe_up 1 when the ARP probe got a reply within timeout.
# TYPE link_probe_up gauge
link_probe_up{interface="eno1",target="192.168.2.2"} 0
`
	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(expected),
		"link_probe_up", "link_probe_rtt_seconds"))
}

func TestRunStopsOnContextCancel(t *testing.T) {
	pinger := &fakePinger{}
	p := newTestProber(t, pinger)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()

	require.Eventually(t, func() bool { return pinger.calls.Load() > 0 },
		time.Second, time.Millisecond, "first probe never fired")
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
