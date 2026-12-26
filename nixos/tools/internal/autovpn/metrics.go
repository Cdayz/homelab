package autovpn

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type Metrics struct {
	RulesActive   prometheus.Gauge
	RulesPaused   prometheus.Gauge
	Candidates    *prometheus.CounterVec
	Probes        *prometheus.CounterVec
	ProbeSeconds  *prometheus.HistogramVec
	QueueLength   prometheus.Gauge
	SnapshotStale prometheus.Gauge
}

func NewMetrics() *Metrics {
	return &Metrics{
		RulesActive: promauto.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_rules_active", Help: "domains currently routed via VPN by auto rules",
		}),
		RulesPaused: promauto.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_paused", Help: "1 when automatic rule changes are paused",
		}),
		Candidates: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "split_autovpn_candidates_total", Help: "stall candidates detected, by reason",
		}, []string{"reason"}),
		Probes: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "split_autovpn_probes_total", Help: "probe outcomes, by route",
		}, []string{"route", "outcome"}),
		ProbeSeconds: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Name: "split_autovpn_probe_seconds", Help: "probe wall time by route",
			Buckets: []float64{0.1, 0.25, 0.5, 1, 2, 4, 8, 16},
		}, []string{"route"}),
		QueueLength: promauto.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_probe_queue", Help: "probe queue length",
		}),
		SnapshotStale: promauto.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_snapshot_age_seconds", Help: "age of last successful clash_api snapshot",
		}),
	}
}
