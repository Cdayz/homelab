package autovpn

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func TestProbeRequestsUncompressedPage(t *testing.T) {
	raw := probeRequest("mobile.example", "/docs", "test")
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	require.NoError(t, err)
	defer req.Body.Close()
	require.Equal(t, "identity", req.Header.Get("Accept-Encoding"))
	require.Equal(t, "/docs", req.RequestURI)
	require.Equal(t, "mobile.example", req.Host)
}

func TestDetectBeforeClose(t *testing.T) {
	now := time.Now()
	d := detector()
	conn := testConn("a", "mobile.example", "1.2.3.4", 16000)
	conn.Metadata.SourceIP = "192.168.1.70"
	conn.Start = now.Format(time.RFC3339Nano)
	current := map[string]ConnSnapshot{"a": conn}
	d.Detect(Diff(nil, current, now), now)
	poll := func(elapsed time.Duration) []Candidate {
		at := now.Add(elapsed)
		return d.Detect(Diff(current, current, at), at)
	}
	require.Empty(t, poll(3*time.Second))
	got := poll(4 * time.Second)
	require.Len(t, got, 1)
	require.Equal(t, conn.Metadata.SourceIP, got[0].SourceIP)
	require.Empty(t, poll(70*time.Second), "same stalled download")
}

func TestDownloadCapIsSuccess(t *testing.T) {
	cfg := DefaultProbeConfig()
	require.True(t, bodyComplete(&http.Response{ContentLength: 2 * cfg.MaxBody}, cfg.MaxBody, cfg.MaxBody))
}

func TestObserveAndActiveStartup(t *testing.T) {
	dir := t.TempDir()
	s := testService(t, dir)
	now := time.Now()
	for _, host := range []string{"live.example", "skip.example", "expired.example"} {
		s.state.Domain(host).RuleExpires = now.Add(time.Hour)
	}
	s.state.Domain("expired.example").RuleExpires = now.Add(-time.Hour)
	s.cfg.ManualDirect = []string{"skip.example"}
	s.cfg.Observe = true
	require.NoError(t, s.reconcile(t.Context()))
	require.NoFileExists(t, filepath.Join(dir, "autovpn-route.json"))
	s.cfg.Observe = false
	require.NoError(t, s.reconcile(t.Context()))
	for _, name := range []string{"autovpn-route.json", "autovpn-dns.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		require.JSONEq(t, `{"version":3,"rules":[{"domain":["live.example"]}]}`, string(data))
	}
	require.True(t, s.controlCommand(t.Context(), ControlRequest{Cmd: "rollback"}).Ok)
	data, err := os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"version":3,"rules":[]}`, string(data))
}

func testService(t *testing.T, dir string) *Service {
	t.Helper()
	db, err := openStore(t.Context(), filepath.Join(dir, "autovpn.db"), filepath.Join(dir, "state.json"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.db.Close()) })
	return &Service{
		cfg: Config{StatePath: filepath.Join(dir, "state.json"), RuleSetDir: dir},
		log: slog.Default(), store: db, state: db.snapshot(),
		pending: make(map[string]bool), queue: make(chan probeJob, 2),
		metrics: newMetrics(prometheus.NewRegistry()),
	}
}

func TestQueueDedupAndRollback(t *testing.T) {
	s := testService(t, t.TempDir())
	job := probeJob{host: "phone.example"}
	s.enqueueProbe(job)
	s.enqueueProbe(job)
	require.Len(t, s.queue, 1)
	require.True(t, s.controlCommand(t.Context(), ControlRequest{Cmd: "rollback"}).Ok)
	require.False(t, s.pending[job.host])
	s.enqueueProbe(job)
	require.Len(t, s.queue, 1)
}

func TestTrialRequiresSuccessfulVPNAndExpires(t *testing.T) {
	now := time.Now()
	policy := DefaultPolicyConfig()
	const host = "mobile.example"
	for _, outcome := range []Outcome{OutcomeFullDownload, OutcomeHTTPError} {
		state := &StateFile{Domains: make(map[string]*DomainState)}
		pair := Evidence{Trial: true, Direct: OutcomeBodyStall, VLESS: outcome, At: now}
		changed, err := state.AddEvidence(host, pair, policy, now)
		require.NoError(t, err)
		require.Equal(t, outcome == OutcomeFullDownload, changed)
		require.Zero(t, state.Domain(host).Tier)
		require.Empty(t, state.ActiveRules(now.Add(policy.TrialDuration)))
		if changed {
			require.Equal(t, []string{host}, state.ActiveRules(now))
			changed, err = state.AddEvidence(host, pair, policy, now.Add(time.Second))
			require.NoError(t, err)
			require.True(t, changed)
			require.Equal(t, 1, state.Domain(host).Tier)
		}
	}
}

func TestNoGameProbes(t *testing.T) {
	for _, port := range []string{"9065", "15034", "22222", "443"} {
		d := detector()
		conn := testConn("a", "match.example", "1.2.3.4", 16000)
		conn.Metadata.Network = "udp"
		conn.Metadata.SourceIP = "192.168.1.146"
		conn.Metadata.DestinationPort = port
		if port == "443" {
			conn.Chains = []string{"game-vpn"}
		}
		require.False(t, d.watched(conn))
	}
}

func TestProbeTLSDeadlineAndCancellation(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		var group errgroup.Group
		group.Go(func() error {
			conn, err := listener.Accept()
			if err != nil {
				return err
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				return err
			}
			reader := bufio.NewReader(conn)
			req, err := http.ReadRequest(reader)
			if err != nil {
				return err
			}
			defer req.Body.Close()
			if _, err := io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n"); err != nil {
				return err
			}
			if _, err := reader.ReadByte(); err != nil {
				return err
			}
			if cancelEarly {
				cancel()
			}
			_, err = io.Copy(io.Discard, reader)
			return err
		})
		cfg := DefaultProbeConfig()
		cfg.TLSTimeout = 100 * time.Millisecond
		if cancelEarly {
			cfg.TLSTimeout = time.Minute
		}
		start := time.Now()
		result := Probe(ctx, RouteDirect, listener.Addr().String(), "example.com", "1.2.3.4", cfg)
		cancel()
		closeErr := listener.Close()
		waitErr := group.Wait()
		require.NoError(t, closeErr)
		require.NoError(t, waitErr)
		require.Equal(t, OutcomeTLSError, result.Outcome)
		require.Less(t, time.Since(start), time.Second)
	}
}

func TestFirstPairMustReproduceClientStall(t *testing.T) {
	cfg := DefaultDetectorConfig()
	job := probeJob{reason: ReasonBodyStall, ip: "1.2.3.4"}
	direct := ProbeResult{Outcome: OutcomeBodyStall, Bytes: 16000}
	vpn := ProbeResult{Outcome: OutcomeFullDownload, Bytes: 42000}
	require.True(t, job.matchesStall(job.ip, direct, vpn, cfg))
	require.False(t, job.matchesStall("1.2.3.5", direct, vpn, cfg))
	require.False(t, job.matchesStall(job.ip, direct, direct, cfg))
	require.False(t, job.matchesStall(job.ip, vpn, vpn, cfg))
	job.reason = ReasonRetryPattern
	require.False(t, job.matchesStall(job.ip, direct, vpn, cfg))
}

func TestClientRetriesStaySeparate(t *testing.T) {
	d := detector()
	now := time.Now()
	require.Empty(t, d.noteClose("host.example", "192.168.1.146", now))
	require.Empty(t, d.noteClose("host.example", "192.168.1.70", now))
	require.Len(t, d.noteClose("host.example", "192.168.1.70", now), 1)
}

func TestServiceStopsOnCancellation(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "ctl")
	if len(socket) > 100 {
		short, err := os.MkdirTemp("/tmp", "autovpn-")
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, os.Remove(short)) })
		socket = filepath.Join(short, "ctl")
	}
	s := testService(t, dir)
	s.cfg.ControlSocketPath = socket
	s.cfg.MetricsAddr = "127.0.0.1:0"
	s.cfg.PollInterval = time.Hour
	s.cfg.RecheckInterval = time.Hour
	s.cfg.ProbeRate = time.Second
	s.cfg.MaxConcurrentProbes = 2
	ctx, cancel := context.WithCancel(t.Context())
	var g errgroup.Group
	g.Go(func() error { return s.Run(ctx) })
	started := false
	for range 100 {
		if _, err := os.Stat(socket); err == nil {
			started = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	err := g.Wait()
	require.True(t, started)
	require.ErrorIs(t, err, context.Canceled)
	require.NoFileExists(t, socket)
}
