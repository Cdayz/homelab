package autovpn

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Evidence struct {
	Trial  bool      `json:"-"`
	At     time.Time `json:"at"`
	IP     string    `json:"ip"`
	Direct Outcome   `json:"direct"`
	VLESS  Outcome   `json:"vless"`
}

type DomainState struct {
	Name           string      `json:"name"`
	Evidence       []Evidence  `json:"evidence"`
	Tier           int         `json:"tier"`
	RuleExpires    time.Time   `json:"rule_expires,omitempty"`
	CleanDirect    []time.Time `json:"clean_direct,omitempty"`
	LastProbe      time.Time   `json:"last_probe,omitempty"`
	NoEvidenceRuns int         `json:"no_evidence_runs,omitempty"`
	ProbeBlockTill time.Time   `json:"probe_block_till,omitempty"`
}

type StateFile struct {
	Domains   map[string]*DomainState `json:"domains"`
	Paused    bool                    `json:"paused"`
	UpdatedAt time.Time               `json:"updated_at"`
}

type PolicyConfig struct {
	TrialDuration         time.Duration
	TierDurations         []time.Duration
	EvidenceCap           int
	RemovalSpacing        time.Duration
	MaxRules              int
	BackoffAfterNoEv      int
	BackoffDurations      []time.Duration
	ForgetAfterNoEvidence int
}

func DefaultPolicyConfig() PolicyConfig {
	return PolicyConfig{
		TrialDuration:         5 * time.Minute,
		TierDurations:         []time.Duration{30 * time.Minute, 6 * time.Hour, 24 * time.Hour},
		EvidenceCap:           8,
		RemovalSpacing:        5 * time.Minute,
		MaxRules:              64,
		BackoffAfterNoEv:      4,
		BackoffDurations:      []time.Duration{1 * time.Hour, 6 * time.Hour, 24 * time.Hour},
		ForgetAfterNoEvidence: 12, // 3 backoff tiers × BackoffAfterNoEv: the ladder is exhausted
	}
}

func LoadState(path string) (*StateFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	var state StateFile
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("parse state %s: %w", path, err)
	}
	if state.Domains == nil {
		return nil, fmt.Errorf("invalid state %s: missing domains", path)
	}
	return &state, nil
}

func (s *StateFile) Save(path string) error {
	s.UpdatedAt = time.Now()
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return fmt.Errorf("create temp state: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("write temp state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("close temp state: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("chmod state: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename state: %w", err)
	}
	return nil
}

func (s *StateFile) Domain(name string) *DomainState {
	domain, ok := s.Domains[name]
	if !ok {
		domain = &DomainState{Name: name}
		s.Domains[name] = domain
	}
	return domain
}

// ActiveRules lists domains whose temporary rule is still valid at now.
func (s *StateFile) ActiveRules(now time.Time) []string {
	var names []string
	for name, domain := range s.Domains {
		if domain.RuleExpires.After(now) {
			names = append(names, name)
		}
	}
	return names
}

// Expire drops rules whose validity ended and forgets ruleless domains not
// probed for a week; evidence alone never keeps a domain alive, since every
// probe caps into the state and a no-evidence domain would otherwise sit in
// it forever. It returns the domains whose rule set membership changed.
func (s *StateFile) Expire(now time.Time) []string {
	var changed []string
	for name, domain := range s.Domains {
		if !domain.RuleExpires.After(now) && !domain.RuleExpires.IsZero() {
			domain.RuleExpires = time.Time{}
			domain.Tier = 0
			domain.CleanDirect = nil
			changed = append(changed, name)
		}
		if domain.RuleExpires.IsZero() && !domain.LastProbe.IsZero() && domain.LastProbe.Before(now.Add(-7*24*time.Hour)) {
			delete(s.Domains, name)
		}
	}
	return changed
}

// activationReady reports whether the domain's evidence crosses the rule
// activation bar: two clean failing pairs, or three failures among the four
// most recent.
func (d *DomainState) activationReady() bool {
	failingPairs := 0
	for _, ev := range d.Evidence {
		if ev.Direct.DirectFailed() && ev.VLESS == OutcomeFullDownload {
			failingPairs++
		}
	}
	if failingPairs < 2 {
		return false
	}
	recent := d.Evidence
	if len(recent) > 4 {
		recent = recent[len(recent)-4:]
	}
	recentFails := 0
	for _, ev := range recent {
		if ev.Direct.DirectFailed() && ev.VLESS == OutcomeFullDownload {
			recentFails++
		}
	}
	return recentFails >= 3 || failingPairs == 2 && len(recent) == 2
}

// RuleCandidates counts qualifying evidence independently of rule expiry.
func (s *StateFile) RuleCandidates() int {
	count := 0
	for _, domain := range s.Domains {
		if domain.activationReady() {
			count++
		}
	}
	return count
}

// AddEvidence records one direct/vless probe pair and promotes the domain
// through the temporary-rule ladder. It reports whether a rule became active.
func (s *StateFile) AddEvidence(name string, pair Evidence, policy PolicyConfig, now time.Time) (bool, error) {
	domain := s.Domain(name)
	domain.LastProbe = now
	domain.Evidence = append(domain.Evidence, pair)
	if len(domain.Evidence) > policy.EvidenceCap {
		domain.Evidence = domain.Evidence[len(domain.Evidence)-policy.EvidenceCap:]
	}

	if !pair.Direct.DirectFailed() || pair.VLESS != OutcomeFullDownload {
		return false, nil
	}
	confirmed := domain.activationReady()
	if !confirmed && (!pair.Trial || domain.RuleExpires.After(now)) {
		return false, nil
	}
	if !domain.RuleExpires.After(now) {
		if len(s.ActiveRules(now)) >= policy.MaxRules {
			return false, fmt.Errorf("rule limit %d reached", policy.MaxRules)
		}
	}
	if !confirmed {
		domain.RuleExpires = now.Add(policy.TrialDuration)
		return true, nil
	}
	domain.Tier++
	if domain.Tier > len(policy.TierDurations) {
		domain.Tier = len(policy.TierDurations)
	}
	domain.RuleExpires = now.Add(policy.TierDurations[domain.Tier-1])
	return true, nil
}

// NoteCleanDirect records a successful direct probe against an active rule;
// two successes spaced RemovalSpacing apart retire the rule. A failed direct
// probe (ResetCleanDirect) restarts the count.
func (s *StateFile) NoteCleanDirect(name string, at time.Time, policy PolicyConfig) bool {
	domain, ok := s.Domains[name]
	if !ok || !domain.RuleExpires.After(at) {
		return false
	}
	if len(domain.CleanDirect) > 0 && at.Sub(domain.CleanDirect[0]) >= policy.RemovalSpacing {
		domain.RuleExpires = time.Time{}
		domain.Tier = 0
		domain.CleanDirect = nil
		return true
	}
	if len(domain.CleanDirect) == 0 {
		domain.CleanDirect = []time.Time{at}
	}
	return false
}

func (s *StateFile) ResetCleanDirect(name string) {
	if domain, ok := s.Domains[name]; ok {
		domain.CleanDirect = nil
	}
}

// NoteProbeOutcome tracks non-informative probe pairs; after
// BackoffAfterNoEv in a row the domain stops being probed for an escalating
// period. A real evidence pair resets the streak.
func (s *StateFile) NoteProbeOutcome(name string, pair Evidence, policy PolicyConfig, now time.Time) (time.Time, bool) {
	domain := s.Domain(name)
	if pair.Direct.DirectFailed() && pair.VLESS == OutcomeFullDownload {
		domain.NoEvidenceRuns = 0
		domain.ProbeBlockTill = time.Time{}
		return time.Time{}, false
	}
	domain.NoEvidenceRuns++
	if domain.NoEvidenceRuns < policy.BackoffAfterNoEv {
		return time.Time{}, false
	}
	tier := domain.NoEvidenceRuns / policy.BackoffAfterNoEv
	if tier > len(policy.BackoffDurations) {
		tier = len(policy.BackoffDurations)
	}
	domain.ProbeBlockTill = now.Add(policy.BackoffDurations[tier-1])
	return domain.ProbeBlockTill, true
}

// ForgetWithoutEvidence drops a domain whose probe streak reached
// policy.ForgetAfterNoEvidence without a single evidence pair, so noise
// domains cannot accumulate in the state forever; an active rule survives.
func (s *StateFile) ForgetWithoutEvidence(name string, policy PolicyConfig, now time.Time) bool {
	domain, ok := s.Domains[name]
	if !ok || domain.RuleExpires.After(now) {
		return false
	}
	if domain.NoEvidenceRuns < policy.ForgetAfterNoEvidence {
		return false
	}
	delete(s.Domains, name)
	return true
}

// ProbeBlocked reports whether the domain must not be probed at now.
func (s *StateFile) ProbeBlocked(name string, now time.Time) bool {
	domain, ok := s.Domains[name]
	return ok && domain.ProbeBlockTill.After(now)
}

// Forget drops all knowledge of a domain.
func (s *StateFile) Forget(name string) bool {
	if _, ok := s.Domains[name]; !ok {
		return false
	}
	delete(s.Domains, name)
	return true
}

// Rollback clears every automatic rule and its evidence.
func (s *StateFile) Rollback() {
	for name, domain := range s.Domains {
		domain.RuleExpires = time.Time{}
		domain.Tier = 0
		domain.Evidence = nil
		domain.CleanDirect = nil
		if domain.LastProbe.IsZero() {
			delete(s.Domains, name)
		}
	}
}
