package autovpn

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type Metrics struct {
	StoreBytes        prometheus.Gauge
	StoreErrors       prometheus.Counter
	StoreSeconds      prometheus.Histogram
	Decisions         *prometheus.CounterVec
	Skipped           *prometheus.CounterVec
	ActivationSeconds prometheus.Histogram
	SyncErrors        prometheus.Counter
	RulesActive       prometheus.Gauge
	RuleCandidates    prometheus.Gauge
	RulesPaused       prometheus.Gauge
	Observe           prometheus.Gauge
	Candidates        *prometheus.CounterVec
	Probes            *prometheus.CounterVec
	ProbeSeconds      *prometheus.HistogramVec
	QueueLength       prometheus.Gauge
	FetchFailures     prometheus.Counter
	Forgets           prometheus.Counter
	DomainsTracked    prometheus.Gauge
}

func newMetrics(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)
	return &Metrics{
		StoreBytes: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_db_bytes", Help: "SQLite database, WAL and shared memory bytes",
		}),
		StoreErrors: factory.NewCounter(prometheus.CounterOpts{
			Name: "split_autovpn_db_errors_total", Help: "Failed state commits",
		}),
		StoreSeconds: factory.NewHistogram(prometheus.HistogramOpts{
			Name: "split_autovpn_db_save_seconds", Help: "State persistence latency, including reconciliation",
		}),
		Decisions: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "split_autovpn_decisions_total", Help: "Committed decisions by action, including observation mode",
		}, []string{"action"}),
		Skipped: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "split_autovpn_skipped_total", Help: "Probe requests skipped by reason",
		}, []string{"reason"}),
		ActivationSeconds: factory.NewHistogram(prometheus.HistogramOpts{
			Name: "split_autovpn_activation_seconds", Help: "Time from client stall detection to committed activation",
			Buckets: []float64{1, 2, 4, 8, 16, 30, 60, 120},
		}),
		SyncErrors: factory.NewCounter(prometheus.CounterOpts{
			Name: "split_autovpn_sync_errors_total", Help: "Failed writes of sing-box rule sets",
		}),
		RulesActive: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_rules_active", Help: "domains currently routed via VPN by auto rules",
		}),
		RuleCandidates: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_rule_candidates", Help: "domains whose evidence qualifies for a rule right now",
		}),
		RulesPaused: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_paused", Help: "1 when automatic rule changes are paused",
		}),
		Observe: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_observe", Help: "1 when running in observe mode, rules are never written",
		}),
		Candidates: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "split_autovpn_candidates_total", Help: "stall candidates detected, by reason",
		}, []string{"reason"}),
		Probes: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "split_autovpn_probes_total", Help: "probe outcomes, by route",
		}, []string{"route", "outcome"}),
		ProbeSeconds: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name: "split_autovpn_probe_seconds", Help: "probe wall time by route",
			Buckets: []float64{0.1, 0.25, 0.5, 1, 2, 4, 8, 16},
		}, []string{"route"}),
		QueueLength: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_probe_queue", Help: "probe queue length",
		}),
		FetchFailures: factory.NewCounter(prometheus.CounterOpts{
			Name: "split_autovpn_fetch_failures_total", Help: "clash_api snapshot fetch failures since start",
		}),
		Forgets: factory.NewCounter(prometheus.CounterOpts{
			Name: "split_autovpn_forgets_total", Help: "domains forgotten after useless probes",
		}),
		DomainsTracked: factory.NewGauge(prometheus.GaugeOpts{
			Name: "split_autovpn_domains_tracked", Help: "domains currently present in the state file",
		}),
	}
}
