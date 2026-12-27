// Package linkprobe periodically resolves a neighbor over raw ARP and
// exposes link liveness as prometheus metrics.
package linkprobe

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Pinger resolves an IP to a hardware address, bounded by timeout.
type Pinger interface {
	Resolve(ip net.IP, timeout time.Duration) (net.HardwareAddr, time.Duration, error)
}

const (
	metricUp  = "link_probe_up"
	metricRTT = "link_probe_rtt_seconds"
)

// Prober probes a neighbor on a fixed cadence and tracks its state.
type Prober struct {
	pinger      Pinger
	target      net.IP
	interval    time.Duration
	timeout     time.Duration
	constLabels prometheus.Labels

	upDesc  *prometheus.Desc
	rttDesc *prometheus.Desc

	mu  sync.Mutex
	up  float64
	rtt float64
}

// New builds a Prober for target on the given cadence. constLabels are
// attached to every metric.
func New(pinger Pinger, target net.IP, interval, timeout time.Duration, constLabels prometheus.Labels) *Prober {
	return &Prober{
		pinger:      pinger,
		target:      target,
		interval:    interval,
		timeout:     timeout,
		constLabels: constLabels,
		upDesc:      prometheus.NewDesc(metricUp, "1 when the ARP probe got a reply within timeout.", nil, constLabels),
		rttDesc:     prometheus.NewDesc(metricRTT, "Round-trip of the last successful ARP resolve, seconds.", nil, constLabels),
	}
}

// Describe implements prometheus.Collector.
func (p *Prober) Describe(ch chan<- *prometheus.Desc) {
	ch <- p.upDesc
	ch <- p.rttDesc
}

// Collect implements prometheus.Collector.
func (p *Prober) Collect(ch chan<- prometheus.Metric) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch <- prometheus.MustNewConstMetric(p.upDesc, prometheus.GaugeValue, p.up)
	ch <- prometheus.MustNewConstMetric(p.rttDesc, prometheus.GaugeValue, p.rtt)
}

// Run probes until ctx is canceled. The first probe fires immediately,
// later ones on the interval cadence. State transitions are logged.
func (p *Prober) Run(ctx context.Context) error {
	if err := p.probeOnce(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("probe", "err", err)
	}
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := p.probeOnce(); err != nil {
				slog.Error("probe", "err", err)
			}
		}
	}
}

func (p *Prober) probeOnce() error {
	_, rtt, err := p.pinger.Resolve(p.target, p.timeout)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		if p.up == 1 {
			slog.Warn("link down", "target", p.target, "err", err)
		}
		p.up = 0
		return fmt.Errorf("resolve %s: %w", p.target, err)
	}
	if p.up == 0 {
		slog.Info("link up", "target", p.target, "rtt", rtt)
	}
	p.up = 1
	p.rtt = rtt.Seconds()
	return nil
}
