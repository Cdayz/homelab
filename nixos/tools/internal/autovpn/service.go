package autovpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"homelab/nixos-tools/internal/splitconfig"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"
)

type Config struct {
	ClashAPIAddr        string
	ClashAPISecret      string
	PollInterval        time.Duration
	ProbeDirectAddr     string
	ProbeVLESSAddr      string
	VPNResolverAddr     string
	DirectDNS           string
	StatePath           string
	RuleSetDir          string
	Observe             bool
	ManualDirect        []string
	ManualVPN           []string
	ForbiddenIPs        []netip.Addr
	Detector            DetectorConfig
	Policy              PolicyConfig
	Probe               ProbeConfig
	MaxConcurrentProbes int
	ProbeRate           time.Duration
	RecheckInterval     time.Duration
	RecheckBatch        int
	MetricsAddr         string
	ControlSocketPath   string
}

type Service struct {
	cfg      Config
	log      *slog.Logger
	client   *Client
	detector *Detector
	metrics  *Metrics
	queue    chan probeJob
	pending  map[string]bool

	mu    sync.Mutex
	state *StateFile
	prev  map[string]ConnSnapshot
}

func NewService(cfg Config, log *slog.Logger) (*Service, error) {
	state, err := LoadState(cfg.StatePath)
	if err != nil && !isNotExist(err) {
		return nil, err
	}
	if state == nil {
		state = &StateFile{Domains: make(map[string]*DomainState)}
	}
	return &Service{
		cfg:      cfg,
		log:      log,
		client:   NewClient(cfg.ClashAPIAddr, cfg.ClashAPISecret),
		detector: NewDetector(cfg.Detector),
		metrics:  newMetrics(prometheus.DefaultRegisterer),
		queue:    make(chan probeJob, 32),
		pending:  make(map[string]bool),
		state:    state,
		prev:     make(map[string]ConnSnapshot),
	}, nil
}

func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

func (s *Service) reconcile() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Expire(time.Now())
	if purged := s.purgeExcluded(); len(purged) > 0 {
		s.log.Info("purged excluded domains", "count", len(purged))
	}
	s.metrics.DomainsTracked.Set(float64(len(s.state.Domains)))
	s.metrics.RuleCandidates.Set(float64(s.state.RuleCandidates()))
	if err := s.state.Save(s.cfg.StatePath); err != nil {
		return err
	}
	return s.syncRulesLocked()
}

func (s *Service) Run(ctx context.Context) error {
	if err := s.reconcile(); err != nil {
		return fmt.Errorf("initialize rules: %w", err)
	}
	if s.state.Paused {
		s.metrics.RulesPaused.Set(1)
	}
	if s.cfg.Observe {
		s.metrics.Observe.Set(1)
	}
	if !s.cfg.Observe && !s.state.Paused {
		// Expired evidence triggers a fresh probe, never a blind promotion.
		for host, domain := range s.state.Domains {
			if domain.activationReady() {
				s.enqueueProbe(probeJob{host: host})
			}
		}
	}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error { return s.pollLoop(ctx) })
	for range s.cfg.MaxConcurrentProbes {
		group.Go(func() error { return s.probeWorker(ctx) })
	}
	group.Go(func() error { return s.expiryLoop(ctx) })
	group.Go(func() error { return s.recheckLoop(ctx) })
	group.Go(func() error { return s.metricsServer(ctx) })
	group.Go(func() error { return s.controlSocket(ctx) })
	return group.Wait()
}

func (s *Service) pollLoop(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		snap, err := s.client.Fetch(ctx)
		if err != nil {
			s.log.Warn("clash_api fetch failed", "err", err)
			s.metrics.FetchFailures.Inc()
			continue
		}
		now := time.Now()
		events := Diff(s.prev, snap.Connections, now)
		s.prev = snap.Connections
		candidates := s.detector.Detect(events, now)
		for _, candidate := range candidates {
			s.metrics.Candidates.WithLabelValues(string(candidate.Reason)).Inc()
			s.log.Info("stall candidate", "client", candidate.SourceIP, "host", candidate.Host,
				"reason", candidate.Reason,
				"bytes", candidate.DownloadBytes, "lifetime", candidate.Lifetime)
			s.enqueueProbe(probeJob{
				host: candidate.Host, client: candidate.SourceIP, reason: candidate.Reason, ip: candidate.IP,
			})
		}
	}
}

type probeJob struct {
	host, client, ip string
	reason           Reason
	priority         bool
}

func (job probeJob) matchesStall(ip string, direct, vless ProbeResult, cfg DetectorConfig) bool {
	return job.reason == ReasonBodyStall && job.ip != "" && job.ip == ip &&
		direct.Outcome == OutcomeBodyStall && direct.Bytes >= cfg.MinBodyBytes && direct.Bytes < cfg.MaxEvidenceBytes &&
		vless.Outcome == OutcomeFullDownload && vless.Bytes > direct.Bytes
}

func (s *Service) enqueueProbe(job probeJob) {
	host := job.host
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.pending[host]; s.state.Paused || exists {
		return
	}
	now := time.Now()
	if s.excluded(host) || s.isRuleActive(host, now) {
		return
	}
	if !job.priority && s.state.ProbeBlocked(host, now) {
		return
	}
	select {
	case s.queue <- job:
		s.pending[host] = true
		s.metrics.QueueLength.Set(float64(len(s.queue)))
	default:
		s.log.Warn("probe queue full, dropping", "host", host, "client", job.client)
	}
}

func (s *Service) excluded(host string) bool {
	for _, suffix := range append(append([]string{}, s.cfg.ManualDirect...), s.cfg.ManualVPN...) {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (s *Service) isRuleActive(host string, now time.Time) bool {
	for _, name := range s.state.ActiveRules(now) {
		if name == host {
			return true
		}
	}
	return false
}

func (s *Service) probeWorker(ctx context.Context) error {
	rate := time.NewTicker(s.cfg.ProbeRate)
	defer rate.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-rate.C:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case job := <-s.queue:
			s.metrics.QueueLength.Set(float64(len(s.queue)))
			s.probeHost(ctx, job)
			s.mu.Lock()
			delete(s.pending, job.host)
			s.mu.Unlock()
		}
	}
}

func (s *Service) probeHost(ctx context.Context, job probeJob) {
	host := job.host
	log := s.log.With("host", host, "client", job.client)
	s.mu.Lock()
	skip := s.state.Paused || !s.pending[host]
	s.mu.Unlock()
	if skip || ctx.Err() != nil {
		return
	}
	directAddrs, err := Resolve(ctx, s.cfg.DirectDNS, host)
	if err != nil {
		log.Warn("probe skipped, direct dns failed", "err", err)
		return
	}
	public := PublicIPs(directAddrs, s.cfg.ForbiddenIPs)
	if len(public) == 0 {
		log.Warn("probe skipped, no public addresses")
		return
	}
	vpnAddrs, _ := Resolve(ctx, s.cfg.VPNResolverAddr, host)
	dnsMismatch := !sameAddrSet(public, PublicIPs(vpnAddrs, s.cfg.ForbiddenIPs))
	// Prefer the stalled endpoint only when the resolver confirms it.
	for i, ip := range public {
		if ip.String() == job.ip {
			public[0], public[i] = public[i], public[0]
			break
		}
	}
	if len(public) > 2 {
		public = public[:2]
	}

	for _, ip := range public {
		started := time.Now()
		direct := Probe(ctx, RouteDirect, s.cfg.ProbeDirectAddr, host, ip.String(), s.cfg.Probe)
		s.recordProbe(RouteDirect, direct, started)
		if ctx.Err() != nil {
			return
		}
		vlessStarted := time.Now()
		vless := Probe(ctx, RouteVLESS, s.cfg.ProbeVLESSAddr, host, ip.String(), s.cfg.Probe)
		s.recordProbe(RouteVLESS, vless, vlessStarted)
		log.Info("probe pair", "ip", ip, "direct", direct.Outcome, "vless", vless.Outcome,
			"direct_bytes", direct.Bytes, "vless_bytes", vless.Bytes, "dns_mismatch", dnsMismatch)

		s.mu.Lock()
		if ctx.Err() != nil || s.state.Paused || !s.pending[host] {
			s.mu.Unlock()
			return
		}
		pair := Evidence{At: started, IP: ip.String(), Direct: direct.Outcome, VLESS: vless.Outcome}
		pair.Trial = job.matchesStall(pair.IP, direct, vless, s.cfg.Detector)
		activated, err := s.state.AddEvidence(host, pair, s.cfg.Policy, time.Now())
		if err == nil && activated {
			log.Info("rule activated", "tier", s.state.Domain(host).Tier, "observe", s.cfg.Observe)
		}
		blockedTill, blocked := s.state.NoteProbeOutcome(host, pair, s.cfg.Policy, time.Now())
		forgotten := s.state.ForgetWithoutEvidence(host, s.cfg.Policy, time.Now())
		if forgotten {
			s.metrics.Forgets.Inc()
			log.Info("domain forgotten after useless probes", "no_evidence_runs", s.cfg.Policy.ForgetAfterNoEvidence)
		} else if blocked {
			log.Info("probe backoff", "host", host, "no_evidence_runs", s.state.Domain(host).NoEvidenceRuns, "till", blockedTill)
		}
		saveErr := s.state.Save(s.cfg.StatePath)
		s.mu.Unlock()
		if err != nil {
			log.Warn("evidence rejected", "err", err)
			continue
		}
		if saveErr != nil {
			log.Error("save state", "err", saveErr)
			return
		}
		if activated && !s.cfg.Observe {
			if err := s.syncRules(); err != nil {
				log.Error("sync rules", "err", err)
			}
		}
	}
}

// purgeExcluded drops state entries for domains the exclusion lists removed
// from probing: they can no longer produce evidence, so without the purge
// they would sit in the state forever. Caller holds s.mu.
func (s *Service) purgeExcluded() []string {
	var purged []string
	for name := range s.state.Domains {
		if s.excluded(name) && s.state.Forget(name) {
			purged = append(purged, name)
		}
	}
	return purged
}

func (s *Service) recordProbe(route Route, result ProbeResult, started time.Time) {
	s.metrics.Probes.WithLabelValues(string(route), string(result.Outcome)).Inc()
	s.metrics.ProbeSeconds.WithLabelValues(string(route)).Observe(time.Since(started).Seconds())
}

func sameAddrSet(a, b []netip.Addr) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[netip.Addr]struct{}, len(a))
	for _, addr := range a {
		set[addr] = struct{}{}
	}
	for _, addr := range b {
		if _, ok := set[addr]; !ok {
			return false
		}
	}
	return true
}

func (s *Service) syncRules() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncRulesLocked()
}

func (s *Service) syncRulesLocked() error {
	if s.cfg.Observe {
		return nil
	}
	names := s.state.ActiveRules(time.Now())
	sort.Strings(names)
	changed, err := splitconfig.WriteRuleSets(s.cfg.RuleSetDir, names)
	if err != nil {
		return err
	}
	s.metrics.RulesActive.Set(float64(len(names)))
	if changed {
		s.log.Info("rule sets updated", "domains", len(names))
	}
	return nil
}

func (s *Service) expiryLoop(ctx context.Context) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if err := s.reconcile(); err != nil {
			s.log.Error("reconcile rules", "err", err)
		}
	}
}

// recheckLoop probes active rules directly: two clean direct fetches spaced
// RemovalSpacing apart retire the rule.
func (s *Service) recheckLoop(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.RecheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		now := time.Now()
		s.mu.Lock()
		active := s.state.ActiveRules(now)
		s.mu.Unlock()
		sort.Strings(active)
		if len(active) > s.cfg.RecheckBatch {
			active = active[:s.cfg.RecheckBatch]
		}
		for _, host := range active {
			addrs, err := Resolve(ctx, s.cfg.DirectDNS, host)
			if err != nil {
				s.log.Warn("recheck resolve failed", "host", host, "err", err)
				continue
			}
			public := PublicIPs(addrs, s.cfg.ForbiddenIPs)
			if len(public) == 0 {
				continue
			}
			result := Probe(ctx, RouteDirect, s.cfg.ProbeDirectAddr, host, public[0].String(), s.cfg.Probe)
			s.metrics.Probes.WithLabelValues(string(RouteDirect), string(result.Outcome)).Inc()
			if result.Outcome != OutcomeFullDownload {
				s.mu.Lock()
				s.state.ResetCleanDirect(host)
				s.mu.Unlock()
				continue
			}
			s.mu.Lock()
			removed := s.state.NoteCleanDirect(host, time.Now(), s.cfg.Policy)
			saveErr := s.state.Save(s.cfg.StatePath)
			s.mu.Unlock()
			if saveErr != nil {
				s.log.Error("save state", "err", saveErr)
			}
			s.log.Info("direct recheck", "host", host, "removed", removed)
			if removed && !s.cfg.Observe {
				if err := s.syncRules(); err != nil {
					s.log.Error("sync rules", "err", err)
				}
			}
		}
	}
}

func (s *Service) metricsServer(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	server := &http.Server{Addr: s.cfg.MetricsAddr, Handler: mux}
	group, runCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		err := server.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	})
	group.Go(func() error {
		<-runCtx.Done()
		return server.Close()
	})
	return group.Wait()
}

type ControlRequest struct {
	Cmd  string `json:"cmd"`
	Name string `json:"name"`
}

type ControlResponse struct {
	Ok   bool   `json:"ok"`
	Data any    `json:"data,omitempty"`
	Err  string `json:"err,omitempty"`
}

func (s *Service) controlSocket(ctx context.Context) error {
	listener, err := net.Listen("unix", s.cfg.ControlSocketPath)
	if err != nil {
		return fmt.Errorf("listen control socket: %w", err)
	}
	group, runCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		<-runCtx.Done()
		return listener.Close()
	})
	group.Go(func() error {
		for {
			conn, err := listener.Accept()
			if err != nil {
				if runCtx.Err() != nil {
					return runCtx.Err()
				}
				return err
			}
			s.handleControl(conn)
		}
	})
	return group.Wait()
}

func (s *Service) handleControl(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	var request ControlRequest
	if err := json.NewDecoder(conn).Decode(&request); err != nil {
		writeControl(conn, ControlResponse{Err: "decode request: " + err.Error()})
		return
	}
	response := s.controlCommand(request)
	writeControl(conn, response)
}

// Marshal while holding the state lock, before the next worker mutates evidence.
func snapshotResponse(data any) ControlResponse {
	raw, err := json.Marshal(data)
	if err != nil {
		return ControlResponse{Err: err.Error()}
	}
	return ControlResponse{Ok: true, Data: json.RawMessage(raw)}
}

func (s *Service) controlCommand(request ControlRequest) ControlResponse {
	switch request.Cmd {
	case "list":
		s.mu.Lock()
		defer s.mu.Unlock()
		return snapshotResponse(s.state.Domains)
	case "why":
		s.mu.Lock()
		defer s.mu.Unlock()
		domain, ok := s.state.Domains[request.Name]
		if !ok {
			return ControlResponse{Err: "unknown domain " + request.Name}
		}
		return snapshotResponse(domain)
	case "check":
		s.enqueueProbe(probeJob{host: request.Name, priority: true})
		return ControlResponse{Ok: true}
	case "forget":
		s.mu.Lock()
		if _, exists := s.pending[request.Name]; exists {
			s.pending[request.Name] = false
		}
		removed := s.state.Forget(request.Name)
		err := s.state.Save(s.cfg.StatePath)
		s.mu.Unlock()
		if err != nil {
			return ControlResponse{Err: err.Error()}
		}
		if removed && !s.cfg.Observe {
			if err := s.syncRules(); err != nil {
				return ControlResponse{Err: err.Error()}
			}
		}
		return ControlResponse{Ok: true, Data: removed}
	case "pause":
		s.mu.Lock()
		s.state.Paused = true
		for host := range s.pending {
			s.pending[host] = false
		}
		err := s.state.Save(s.cfg.StatePath)
		s.mu.Unlock()
		if err != nil {
			return ControlResponse{Err: err.Error()}
		}
		s.metrics.RulesPaused.Set(1)
		return ControlResponse{Ok: true}
	case "resume":
		s.mu.Lock()
		s.state.Paused = false
		err := s.state.Save(s.cfg.StatePath)
		s.mu.Unlock()
		if err != nil {
			return ControlResponse{Err: err.Error()}
		}
		s.metrics.RulesPaused.Set(0)
		return ControlResponse{Ok: true}
	case "rollback":
		s.mu.Lock()
		s.state.Rollback()
		for host := range s.pending {
			s.pending[host] = false
		}
		err := s.state.Save(s.cfg.StatePath)
		s.mu.Unlock()
		if err != nil {
			return ControlResponse{Err: err.Error()}
		}
		if !s.cfg.Observe {
			if err := s.syncRules(); err != nil {
				return ControlResponse{Err: err.Error()}
			}
		}
		return ControlResponse{Ok: true}
	default:
		return ControlResponse{Err: "unknown command " + request.Cmd}
	}
}

func writeControl(conn net.Conn, response ControlResponse) {
	_ = json.NewEncoder(conn).Encode(response)
}
