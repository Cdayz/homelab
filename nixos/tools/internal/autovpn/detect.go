package autovpn

import (
	"net/netip"
	"strings"
	"time"
)

type Reason string

const (
	ReasonBodyStall    Reason = "body_stall"
	ReasonTCPTimeout   Reason = "tcp_timeout"
	ReasonRetryPattern Reason = "retry_pattern"
)

type Candidate struct {
	SourceIP      string
	Host          string
	IP            string
	Reason        Reason
	DownloadBytes int64
	Lifetime      time.Duration
	At            time.Time
}

type DetectorConfig struct {
	StallWindow      time.Duration
	MinBodyBytes     int64
	MaxEvidenceBytes int64
	MinStallLifetime time.Duration
	DialTimeoutFloor time.Duration
	RetryWindow      time.Duration
	HostCooldown     time.Duration
	MaxTracked       int
}

func DefaultDetectorConfig() DetectorConfig {
	return DetectorConfig{
		StallWindow:      4 * time.Second,
		MinBodyBytes:     8 * 1024,
		MaxEvidenceBytes: 64 * 1024,
		MinStallLifetime: 2 * time.Second,
		DialTimeoutFloor: 4 * time.Second,
		RetryWindow:      45 * time.Second,
		HostCooldown:     60 * time.Second,
		MaxTracked:       4096,
	}
}

type progressPoint struct {
	opened, at time.Time
	reported   bool
}

type hostClose struct {
	host, client string
	at           time.Time
}

type Detector struct {
	cfg           DetectorConfig
	progress      map[string]progressPoint
	closes        []hostClose
	lastCandidate map[string]time.Time
}

func NewDetector(cfg DetectorConfig) *Detector {
	return &Detector{
		cfg:           cfg,
		progress:      make(map[string]progressPoint),
		lastCandidate: make(map[string]time.Time),
	}
}

func (d *Detector) watched(conn ConnSnapshot) bool {
	if conn.Metadata.Network != "tcp" && conn.Metadata.Network != "udp" {
		return false
	}
	if conn.Metadata.DestinationPort != "443" {
		return false
	}
	if !strings.HasPrefix(conn.Metadata.Inbound, "tun") {
		return false
	}
	if conn.Metadata.Host == "" {
		return false
	}
	return len(conn.Chains) == 1 && conn.Chains[0] == "direct"
}

// Detect consumes one poll cycle of events and returns stall candidates.
func (d *Detector) Detect(events []Event, now time.Time) []Candidate {
	var found []Candidate
	for _, ev := range events {
		conn := ev.Conn
		if !d.watched(conn) {
			continue
		}
		first := len(found)
		switch ev.Kind {
		case EventOpened:
			d.track(conn.ID, progressPoint{opened: now, at: now})
		case EventUpdated:
			last, ok := d.progress[conn.ID]
			if !ok {
				d.track(conn.ID, progressPoint{opened: now, at: now})
				continue
			}
			if ev.DownDelta > 0 {
				last.at = now
				last.reported = false
				d.progress[conn.ID] = last
			} else if candidate := d.classify(conn, last, now.Sub(last.opened), now); candidate != nil {
				found = append(found, *candidate)
				last.reported = true
				d.progress[conn.ID] = last
			}
		case EventClosed:
			last := d.progress[conn.ID]
			delete(d.progress, conn.ID)
			candidate := d.classify(conn, last, ev.Lifetime, now)
			if candidate != nil {
				found = append(found, *candidate)
			}
			found = append(found, d.noteClose(conn.Metadata.Host, conn.Metadata.SourceIP, now)...)
		}
		for i := range found[first:] {
			found[first+i].SourceIP = conn.Metadata.SourceIP
		}
	}
	d.prune(now)
	return found
}

func (d *Detector) classify(conn ConnSnapshot, last progressPoint, lifetime time.Duration, now time.Time) *Candidate {
	down := conn.Download
	if last.reported || down >= d.cfg.MaxEvidenceBytes || lifetime < d.cfg.MinStallLifetime {
		return nil
	}
	var reason Reason
	switch {
	case down == 0 && lifetime >= d.cfg.DialTimeoutFloor:
		reason = ReasonTCPTimeout
	case down >= d.cfg.MinBodyBytes && now.Sub(last.at) >= d.cfg.StallWindow:
		reason = ReasonBodyStall
	}
	if reason == "" {
		return nil
	}
	return d.emit(conn.Metadata.Host, conn.Metadata.DestinationIP, reason, down, lifetime, now)
}

func (d *Detector) noteClose(host, client string, now time.Time) []Candidate {
	keep := d.closes[:0]
	for _, c := range d.closes {
		if now.Sub(c.at) <= d.cfg.RetryWindow {
			keep = append(keep, c)
		}
	}
	d.closes = append(keep, hostClose{host: host, client: client, at: now})

	var retries int
	for _, c := range d.closes {
		if c.host == host && c.client == client {
			retries++
		}
	}
	if retries < 2 {
		return nil
	}
	if c := d.emit(host, "", ReasonRetryPattern, 0, 0, now); c != nil {
		return []Candidate{*c}
	}
	return nil
}

func (d *Detector) emit(host, ip string, reason Reason, down int64, lifetime time.Duration, now time.Time) *Candidate {
	if last, ok := d.lastCandidate[host]; ok && now.Sub(last) < d.cfg.HostCooldown {
		return nil
	}
	d.lastCandidate[host] = now
	return &Candidate{
		Host:          host,
		IP:            ip,
		Reason:        reason,
		DownloadBytes: down,
		Lifetime:      lifetime,
		At:            now,
	}
}

func (d *Detector) track(id string, point progressPoint) {
	if _, seen := d.progress[id]; !seen && len(d.progress) >= d.cfg.MaxTracked {
		return
	}
	d.progress[id] = point
}

func (d *Detector) prune(now time.Time) {
	if len(d.progress) < d.cfg.MaxTracked {
		return
	}
	for id, p := range d.progress {
		if now.Sub(p.at) > 10*time.Minute {
			delete(d.progress, id)
		}
	}
}

// PublicIPs filters resolver answers down to routable public addresses.
func PublicIPs(addrs []netip.Addr, forbidden []netip.Addr) []netip.Addr {
	var out []netip.Addr
	for _, addr := range addrs {
		if !addr.Is4() || !isRoutablePublic(addr) || containsAddr(forbidden, addr) {
			continue
		}
		out = append(out, addr)
	}
	return out
}

func isRoutablePublic(addr netip.Addr) bool {
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	if inPrefix(addr, "100.64.0.0/10") || inPrefix(addr, "198.18.0.0/15") || inPrefix(addr, "192.0.0.0/24") {
		return false
	}
	return true
}

func inPrefix(addr netip.Addr, prefix string) bool {
	p, err := netip.ParsePrefix(prefix)
	if err != nil {
		return false
	}
	return p.Contains(addr)
}

func containsAddr(addrs []netip.Addr, want netip.Addr) bool {
	for _, addr := range addrs {
		if addr == want {
			return true
		}
	}
	return false
}
