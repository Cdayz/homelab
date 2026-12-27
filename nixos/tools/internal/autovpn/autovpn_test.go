package autovpn

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

func testConn(id string, host, ip string, download int64) ConnSnapshot {
	conn := ConnSnapshot{ID: id, Download: download}
	conn.Metadata.Network = "tcp"
	conn.Metadata.Inbound = "tun/tun-in"
	conn.Metadata.DestinationIP = ip
	conn.Metadata.DestinationPort = "443"
	conn.Metadata.Host = host
	conn.Chains = []string{"direct"}
	return conn
}

func TestDiffReportsOpenedAndClosed(t *testing.T) {
	now := time.Now()
	prev := map[string]ConnSnapshot{}
	cur := map[string]ConnSnapshot{
		"a": testConn("a", "stalled.example", "1.2.3.4", 100),
	}
	events := Diff(prev, cur, now)
	require.Len(t, events, 1)
	require.Equal(t, EventOpened, events[0].Kind)

	events = Diff(cur, map[string]ConnSnapshot{}, now)
	require.Len(t, events, 1)
	require.Equal(t, EventClosed, events[0].Kind)
}

func TestDiffReportsProgressAsUpdated(t *testing.T) {
	now := time.Now()
	prev := map[string]ConnSnapshot{"a": testConn("a", "x.example", "1.2.3.4", 100)}
	cur := map[string]ConnSnapshot{"a": testConn("a", "x.example", "1.2.3.4", 500)}
	events := Diff(prev, cur, now)
	require.Len(t, events, 1)
	require.Equal(t, EventUpdated, events[0].Kind)
	require.EqualValues(t, 400, events[0].DownDelta)
}

func detector() *Detector {
	cfg := DefaultDetectorConfig()
	cfg.StallWindow = 4 * time.Second
	return NewDetector(cfg)
}

func TestDetectorFlagsBodyStall(t *testing.T) {
	d := detector()
	t0 := time.Now()

	opened := Event{Kind: EventOpened, Conn: testConn("a", "stalled.example", "1.2.3.4", 0)}
	progress := Event{Kind: EventUpdated, Conn: testConn("a", "stalled.example", "1.2.3.4", 18000), DownDelta: 18000}
	stillOpen := Diff(map[string]ConnSnapshot{"a": testConn("a", "stalled.example", "1.2.3.4", 18000)},
		map[string]ConnSnapshot{"a": testConn("a", "stalled.example", "1.2.3.4", 18000)}, t0.Add(6*time.Second))
	require.Empty(t, stillOpen)

	closed := Diff(map[string]ConnSnapshot{"a": testConn("a", "stalled.example", "1.2.3.4", 18000)},
		map[string]ConnSnapshot{}, t0.Add(6*time.Second))
	closed[0].Lifetime = 6 * time.Second

	found := d.Detect([]Event{opened}, t0)
	require.Empty(t, found)
	found = d.Detect([]Event{progress}, t0.Add(time.Second))
	require.Empty(t, found)
	found = d.Detect([]Event{}, t0.Add(2*time.Second))
	require.Empty(t, found)
	found = d.Detect(closed, t0.Add(6*time.Second))
	require.Len(t, found, 1)
	require.Equal(t, ReasonBodyStall, found[0].Reason)
	require.Equal(t, "stalled.example", found[0].Host)
	require.EqualValues(t, 18000, found[0].DownloadBytes)
}

func TestDetectorFlagsTCPTimeout(t *testing.T) {
	d := detector()
	t0 := time.Now()
	closed := Diff(map[string]ConnSnapshot{"a": testConn("a", "dark.example", "1.2.3.4", 0)},
		map[string]ConnSnapshot{}, t0)
	closed[0].Lifetime = 5 * time.Second
	found := d.Detect([]Event{Event{Kind: EventOpened, Conn: testConn("a", "dark.example", "1.2.3.4", 0)}}, t0)
	require.Empty(t, found)
	found = d.Detect(closed, t0.Add(5*time.Second))
	require.Len(t, found, 1)
	require.Equal(t, ReasonTCPTimeout, found[0].Reason)
}

func TestDetectorIgnoresHealthyTransfers(t *testing.T) {
	d := detector()
	t0 := time.Now()
	closed := Diff(map[string]ConnSnapshot{"a": testConn("a", "big.example", "1.2.3.4", 0)},
		map[string]ConnSnapshot{}, t0)
	closed[0].Conn.Download = 10 * 1024 * 1024
	closed[0].Lifetime = time.Hour
	found := d.Detect([]Event{Event{Kind: EventOpened, Conn: testConn("a", "big.example", "1.2.3.4", 0)}}, t0)
	require.Empty(t, found)
	found = d.Detect(closed, t0.Add(time.Hour))
	require.Empty(t, found)
}

func TestDetectorIgnoresVLESSAndHostless(t *testing.T) {
	d := detector()
	t0 := time.Now()
	vpn := testConn("a", "x.example", "1.2.3.4", 0)
	vpn.Chains = []string{"via-vpn"}
	hostless := testConn("b", "", "1.2.3.5", 0)
	for _, conn := range []ConnSnapshot{vpn, hostless} {
		closed := Diff(map[string]ConnSnapshot{conn.ID: conn}, map[string]ConnSnapshot{}, t0)
		closed[0].Lifetime = 30 * time.Second
		found := d.Detect([]Event{Event{Kind: EventOpened, Conn: conn}}, t0)
		require.Empty(t, found)
		found = d.Detect(closed, t0.Add(time.Second))
		require.Empty(t, found)
	}
}

func TestDetectorRetryPattern(t *testing.T) {
	d := detector()
	t0 := time.Now()
	first := Diff(map[string]ConnSnapshot{"a": testConn("a", "flaky.example", "1.2.3.4", 1000)},
		map[string]ConnSnapshot{}, t0)
	first[0].Lifetime = time.Second
	second := Diff(map[string]ConnSnapshot{"b": testConn("b", "flaky.example", "1.2.3.4", 1200)},
		map[string]ConnSnapshot{}, t0.Add(5*time.Second))
	second[0].Lifetime = time.Second

	found := d.Detect([]Event{Event{Kind: EventOpened, Conn: testConn("a", "flaky.example", "1.2.3.4", 0)}}, t0)
	found = append(found, d.Detect(first, t0.Add(time.Second))...)
	require.Empty(t, found)
	found = append(found, d.Detect([]Event{Event{Kind: EventOpened, Conn: testConn("b", "flaky.example", "1.2.3.4", 0)}}, t0.Add(5*time.Second))...)
	found = append(found, d.Detect(second, t0.Add(6*time.Second))...)
	require.Len(t, found, 1)
	require.Equal(t, ReasonRetryPattern, found[0].Reason)
}

func TestDetectorHostCooldown(t *testing.T) {
	d := detector()
	t0 := time.Now()
	closed := Diff(map[string]ConnSnapshot{"a": testConn("a", "x.example", "1.2.3.4", 0)},
		map[string]ConnSnapshot{}, t0)
	closed[0].Lifetime = 5 * time.Second
	_ = d.Detect([]Event{Event{Kind: EventOpened, Conn: testConn("a", "x.example", "1.2.3.4", 0)}}, t0)
	found := d.Detect(closed, t0.Add(5*time.Second))
	require.Len(t, found, 1)

	closed2 := Diff(map[string]ConnSnapshot{"b": testConn("b", "x.example", "1.2.3.4", 0)},
		map[string]ConnSnapshot{}, t0.Add(30*time.Second))
	closed2[0].Lifetime = 5 * time.Second
	_ = d.Detect([]Event{Event{Kind: EventOpened, Conn: testConn("b", "x.example", "1.2.3.4", 0)}}, t0.Add(30*time.Second))
	found = d.Detect(closed2, t0.Add(35*time.Second))
	require.Empty(t, found, "second candidate within cooldown suppressed")
}

func TestPublicIPsFiltering(t *testing.T) {
	public := netip.MustParseAddr("93.184.216.34")
	cgnat := netip.MustParseAddr("100.100.1.1")
	private := netip.MustParseAddr("192.168.1.10")
	bench := netip.MustParseAddr("198.18.0.5")
	got := PublicIPs([]netip.Addr{public, cgnat, private, bench, private}, []netip.Addr{public})
	require.Empty(t, got, "forbidden list removes even public addresses")

	got = PublicIPs([]netip.Addr{public, cgnat, private, bench}, nil)
	require.Equal(t, []netip.Addr{public}, got)
}

func TestStateLadder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	t0 := time.Now()

	failing := Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}
	activated, err := state.AddEvidence("x.example", failing, policy, t0)
	require.NoError(t, err)
	require.False(t, activated, "one pair is not enough")

	activated, err = state.AddEvidence("x.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.5", Direct: OutcomeTCPTimeout, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, activated)
	require.Equal(t, 1, state.Domain("x.example").Tier)
	require.True(t, state.Domain("x.example").RuleExpires.After(t0))

	activated, err = state.AddEvidence("x.example", Evidence{At: t0.Add(2 * time.Minute), IP: "1.2.3.4", Direct: OutcomeDialFail, VLESS: OutcomeFullDownload}, policy, t0.Add(2*time.Minute))
	require.NoError(t, err)
	require.True(t, activated)
	require.Equal(t, 2, state.Domain("x.example").Tier)

	require.NoError(t, state.Save(path))
	loaded, err := LoadState(path)
	require.NoError(t, err)
	require.Len(t, loaded.ActiveRules(t0.Add(3*time.Minute)), 1)
}

func TestStateMixedEvidenceBar(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	t0 := time.Now()

	// w.example: two failing pairs out of four stay below the 3-of-4 bar.
	_, err := state.AddEvidence("w.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0)
	require.NoError(t, err)
	_, err = state.AddEvidence("w.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.4", Direct: OutcomeFullDownload, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	_, err = state.AddEvidence("w.example", Evidence{At: t0.Add(2 * time.Minute), IP: "1.2.3.4", Direct: OutcomeFullDownload, VLESS: OutcomeFullDownload}, policy, t0.Add(2*time.Minute))
	require.NoError(t, err)
	_, err = state.AddEvidence("w.example", Evidence{At: t0.Add(3 * time.Minute), IP: "1.2.3.4", Direct: OutcomeTLSError, VLESS: OutcomeFullDownload}, policy, t0.Add(3*time.Minute))
	require.NoError(t, err)
	require.Empty(t, state.ActiveRules(t0.Add(4*time.Minute)), "2-of-4 failing pairs stay below the bar")

	// y.example: three failures in the last four pairs cross the bar.
	_, err = state.AddEvidence("y.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0)
	require.NoError(t, err)
	_, err = state.AddEvidence("y.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.4", Direct: OutcomeFullDownload, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	_, err = state.AddEvidence("y.example", Evidence{At: t0.Add(2 * time.Minute), IP: "1.2.3.4", Direct: OutcomeTLSError, VLESS: OutcomeFullDownload}, policy, t0.Add(2*time.Minute))
	require.NoError(t, err)
	_, err = state.AddEvidence("y.example", Evidence{At: t0.Add(3 * time.Minute), IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0.Add(3*time.Minute))
	require.NoError(t, err)
	require.Len(t, state.ActiveRules(t0.Add(4*time.Minute)), 1, "3-of-4 failing pairs activate")
}

func TestStateCleanDirectRemoval(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	t0 := time.Now()
	_, err := state.AddEvidence("z.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0)
	require.NoError(t, err)
	_, err = state.AddEvidence("z.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.5", Direct: OutcomeTCPTimeout, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, state.ActiveRules(t0.Add(2*time.Minute)), 1)

	require.False(t, state.NoteCleanDirect("z.example", t0.Add(10*time.Minute), policy), "first clean check keeps the rule")
	require.False(t, state.NoteCleanDirect("z.example", t0.Add(13*time.Minute), policy), "checks closer than 5 minutes do not count")
	require.True(t, state.NoteCleanDirect("z.example", t0.Add(16*time.Minute), policy), "second spaced check removes the rule")
	require.Empty(t, state.ActiveRules(t0.Add(17*time.Minute)))
}

func TestRuleSetsWriteSeedAndIdempotence(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, SeedRuleSets(dir))
	empty, err := os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"version":3,"rules":[]}`, string(empty))

	changed, err := WriteRuleSets(dir, []string{"a.example", "b.example"})
	require.NoError(t, err)
	require.True(t, changed)
	content, err := os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"version":3,"rules":[{"domain":["a.example","b.example"]}]}`, string(content))

	require.NoError(t, SeedRuleSets(dir), "seeding must not touch existing files")
	content, err = os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.Contains(t, string(content), "a.example")

	changed, err = WriteRuleSets(dir, []string{"a.example", "b.example"})
	require.NoError(t, err)
	require.False(t, changed, "identical content is not rewritten")
}

func TestRedirectTarget(t *testing.T) {
	host, path, ok := redirectTarget("superlogical.com", "https://www.superlogical.com/page")
	require.True(t, ok)
	require.Equal(t, "www.superlogical.com", host)
	require.Equal(t, "/page", path)

	host, path, ok = redirectTarget("www.superlogical.com", "https://superlogical.com/")
	require.True(t, ok)
	require.Equal(t, "superlogical.com", host)
	require.Equal(t, "/", path)

	_, _, ok = redirectTarget("www.gravatar.com", "https://en.gravatar.com/")
	require.True(t, ok, "language subdomain is the same site")

	host, _, ok = redirectTarget("a.example", "/relative/path")
	require.True(t, ok)
	require.Equal(t, "a.example", host)

	_, _, ok = redirectTarget("a.example", "https://evil.example/steal")
	require.False(t, ok, "cross-domain redirects are not followed")

	_, _, ok = redirectTarget("x.pages.dev", "https://y.pages.dev/")
	require.False(t, ok, "shared-hosting neighbours are not the same site")

	_, _, ok = redirectTarget("a.example", "http://a.example/downgrade")
	require.False(t, ok, "plaintext redirects are not followed")

	_, _, ok = redirectTarget("a.example", "")
	require.False(t, ok)
}

func TestProbeBackoffEscalatesAndResets(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	t0 := time.Now()
	useless := Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeHTTPError, VLESS: OutcomeHTTPError}

	for i := 1; i <= 3; i++ {
		_, blocked := state.NoteProbeOutcome("tracker.example", useless, policy, t0.Add(time.Duration(i)*time.Minute))
		require.False(t, blocked, "runs %d below the backoff threshold", i)
		require.False(t, state.ProbeBlocked("tracker.example", t0.Add(time.Duration(i)*time.Minute)))
	}
	_, blocked := state.NoteProbeOutcome("tracker.example", useless, policy, t0.Add(4*time.Minute))
	require.True(t, blocked)
	require.True(t, state.ProbeBlocked("tracker.example", t0.Add(5*time.Minute)), "1h block holds")

	require.False(t, state.ProbeBlocked("tracker.example", t0.Add(2*time.Hour)), "block expired")

	for i := 5; i <= 7; i++ {
		_, blocked = state.NoteProbeOutcome("tracker.example", useless, policy, t0.Add(time.Duration(i)*time.Hour))
		require.True(t, blocked, "streak %d keeps a 1h block", i)
	}
	_, blocked = state.NoteProbeOutcome("tracker.example", useless, policy, t0.Add(8*time.Hour))
	require.True(t, blocked, "streak 8 escalates to 6h")
	require.True(t, state.ProbeBlocked("tracker.example", t0.Add(9*time.Hour)))

	state.NoteProbeOutcome("tracker.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeTCPTimeout, VLESS: OutcomeFullDownload}, policy, t0.Add(10*time.Hour))
	require.False(t, state.ProbeBlocked("tracker.example", t0.Add(10*time.Hour)), "real evidence resets the block")

	state.Forget("tracker.example")
	require.False(t, state.ProbeBlocked("tracker.example", t0), "forget clears backoff too")
}

func TestStateExpire(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	t0 := time.Now()
	_, err := state.AddEvidence("gone.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0)
	require.NoError(t, err)
	_, err = state.AddEvidence("gone.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.5", Direct: OutcomeTCPTimeout, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, state.ActiveRules(t0.Add(2*time.Minute)), 1)

	changed := state.Expire(t0.Add(31 * time.Minute))
	require.Contains(t, changed, "gone.example")
	require.Empty(t, state.ActiveRules(t0.Add(32*time.Minute)))
}

func TestExpireForgetsDomainsNotProbedForWeek(t *testing.T) {
	t0 := time.Now()
	state := &StateFile{Domains: map[string]*DomainState{
		"stale.example": {Name: "stale.example", LastProbe: t0.Add(-8 * 24 * time.Hour),
			Evidence: []Evidence{{At: t0.Add(-8 * 24 * time.Hour), IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}}},
		"fresh.example":    {Name: "fresh.example", LastProbe: t0.Add(-time.Hour)},
		"ruled.example":    {Name: "ruled.example", LastProbe: t0.Add(-8 * 24 * time.Hour), RuleExpires: t0.Add(time.Hour), Tier: 1},
		"unprobed.example": {Name: "unprobed.example"},
	}}

	state.Expire(t0)
	require.NotContains(t, state.Domains, "stale.example", "stale domain is forgotten even with evidence")
	require.Contains(t, state.Domains, "fresh.example", "recently probed domain stays")
	require.Contains(t, state.Domains, "ruled.example", "domain with an active rule stays")
	require.Contains(t, state.Domains, "unprobed.example", "never-probed domain is not forgotten")
}

func TestPurgeExcludedDropsUnprobeableDomains(t *testing.T) {
	service := &Service{
		cfg: Config{ManualDirect: []string{"ru", "icloud.com"}},
		state: &StateFile{Domains: map[string]*DomainState{
			"wildberries.ru":     {Name: "wildberries.ru"},
			"gateway.icloud.com": {Name: "gateway.icloud.com"},
			"api.z.ai":           {Name: "api.z.ai"},
		}},
	}

	purged := service.purgeExcluded()
	require.ElementsMatch(t, []string{"wildberries.ru", "gateway.icloud.com"}, purged)
	require.NotContains(t, service.state.Domains, "wildberries.ru")
	require.NotContains(t, service.state.Domains, "gateway.icloud.com")
	require.Contains(t, service.state.Domains, "api.z.ai", "probeable domain stays")
}

func TestExcludedCoversSuffixesAndWholeTLD(t *testing.T) {
	service := &Service{cfg: Config{ManualDirect: []string{"ru", "github.com"}}}

	require.True(t, service.excluded("wildberries.ru"), "TLD entry covers every .ru domain")
	require.True(t, service.excluded("api.geobasket.ru"), "nested subdomain covered")
	require.True(t, service.excluded("github.com"), "exact entry covered")
	require.True(t, service.excluded("api.github.com"), "subdomain of exact entry covered")
	require.False(t, service.excluded("vkuserapi.com"), "bare TLD must not match lookalike domains")
	require.False(t, service.excluded("example.org"), "unlisted domain stays probeable")
}

func TestStateForgetsDomainAfterUselessProbes(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	policy.ForgetAfterNoEvidence = 3
	t0 := time.Now()
	useless := Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeHTTPError, VLESS: OutcomeHTTPError}

	state.NoteProbeOutcome("noise.example", useless, policy, t0)
	require.False(t, state.ForgetWithoutEvidence("noise.example", policy, t0), "streak below the threshold keeps the domain")

	state.NoteProbeOutcome("noise.example", useless, policy, t0.Add(time.Minute))
	require.False(t, state.ForgetWithoutEvidence("noise.example", policy, t0.Add(time.Minute)))
	require.Contains(t, state.Domains, "noise.example")

	state.NoteProbeOutcome("noise.example", useless, policy, t0.Add(2*time.Minute))
	require.True(t, state.ForgetWithoutEvidence("noise.example", policy, t0.Add(2*time.Minute)), "streak at the threshold forgets the domain")
	require.NotContains(t, state.Domains, "noise.example")
}

func TestStateForgetKeepsActiveRuleAndResetsOnEvidence(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	policy.ForgetAfterNoEvidence = 2
	t0 := time.Now()
	_, err := state.AddEvidence("blocked.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0)
	require.NoError(t, err)
	_, err = state.AddEvidence("blocked.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.5", Direct: OutcomeTCPTimeout, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, state.ActiveRules(t0.Add(2*time.Minute)), 1)

	useless := Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeHTTPError, VLESS: OutcomeHTTPError}
	state.NoteProbeOutcome("blocked.example", useless, policy, t0.Add(3*time.Minute))
	state.NoteProbeOutcome("blocked.example", useless, policy, t0.Add(4*time.Minute))
	require.False(t, state.ForgetWithoutEvidence("blocked.example", policy, t0.Add(4*time.Minute)), "active rule survives the threshold")

	state.NoteProbeOutcome("blocked.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0.Add(5*time.Minute))
	require.False(t, state.ForgetWithoutEvidence("blocked.example", policy, t0.Add(5*time.Minute)), "a real evidence pair resets the streak")
}

func TestExpireClearsCleanDirectForFreshRule(t *testing.T) {
	state := &StateFile{Domains: make(map[string]*DomainState)}
	policy := DefaultPolicyConfig()
	t0 := time.Now()
	_, err := state.AddEvidence("x.example", Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0)
	require.NoError(t, err)
	_, err = state.AddEvidence("x.example", Evidence{At: t0.Add(time.Minute), IP: "1.2.3.5", Direct: OutcomeTCPTimeout, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, state.ActiveRules(t0.Add(2*time.Minute)), 1)

	require.False(t, state.NoteCleanDirect("x.example", t0.Add(10*time.Minute), policy), "first clean check keeps the rule")

	require.Contains(t, state.Expire(t0.Add(31*time.Minute)), "x.example")

	_, err = state.AddEvidence("x.example", Evidence{At: t0.Add(time.Hour), IP: "1.2.3.4", Direct: OutcomeTLSError, VLESS: OutcomeFullDownload}, policy, t0.Add(time.Hour))
	require.NoError(t, err)
	_, err = state.AddEvidence("x.example", Evidence{At: t0.Add(61 * time.Minute), IP: "1.2.3.5", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}, policy, t0.Add(61*time.Minute))
	require.NoError(t, err)
	require.Len(t, state.ActiveRules(t0.Add(62*time.Minute)), 1, "rule re-activated")

	require.False(t, state.NoteCleanDirect("x.example", t0.Add(65*time.Minute), policy), "one clean check must not retire a fresh rule")
	require.True(t, state.NoteCleanDirect("x.example", t0.Add(71*time.Minute), policy), "second spaced check removes the rule")
}

func TestRuleCandidatesCountsActivationReadyDomains(t *testing.T) {
	t0 := time.Now()
	failing := func() Evidence {
		return Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}
	}
	clean := func() Evidence {
		return Evidence{At: t0, IP: "1.2.3.4", Direct: OutcomeFullDownload, VLESS: OutcomeFullDownload}
	}
	state := &StateFile{Domains: map[string]*DomainState{
		"ready.example":    {Name: "ready.example", Evidence: []Evidence{failing(), failing()}},
		"streak.example":   {Name: "streak.example", Evidence: []Evidence{failing(), failing(), failing(), failing()}},
		"mixed.example":    {Name: "mixed.example", Evidence: []Evidence{failing(), failing(), failing(), failing()}},
		"approach.example": {Name: "approach.example", Evidence: []Evidence{failing(), clean()}},
		"noise.example":    {Name: "noise.example", Evidence: []Evidence{clean(), clean()}},
	}}

	require.Equal(t, 3, state.RuleCandidates(), "two clean pairs, a 4-fail streak and 3-of-4 qualify; one fail and clean noise do not")
}

func TestProbeMetricsCarryRouteLabels(t *testing.T) {
	service := &Service{metrics: NewMetrics()}
	started := time.Now()
	service.recordProbe(RouteDirect, ProbeResult{Outcome: OutcomeFullDownload}, started)
	service.recordProbe(RouteVLESS, ProbeResult{Outcome: OutcomeTLSError}, started)

	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	routes := map[string]bool{}
	for _, family := range families {
		if family.GetName() != "split_autovpn_probe_seconds" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "route" {
					routes[label.GetValue()] = true
				}
			}
		}
	}
	require.Equal(t, map[string]bool{"direct": true, "vless": true}, routes, "each route observes its own histogram series")
}
