// Package metrics экспортирует состояние split-vpn в prometheus:
// gauge'ы обновляются на каждый скрейп из файлов, journalctl и systemctl.
package metrics

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const journalWindow = "-48h"

// Exporter держит gauge'и и пути, по которым собирает их значения.
type Exporter struct {
	srsPath     string
	rulesetUnit string
	vpnUnit     string

	RulesetMTime    prometheus.Gauge
	RulesetAge      prometheus.Gauge
	RulesetDomains  prometheus.Gauge
	RulesetSubnets  prometheus.Gauge
	Restarts        prometheus.Gauge
	RulesetLastExit prometheus.Gauge
}

// New регистрирует gauge'и в дефолтном registry.
func New(srsPath, rulesetUnit, vpnUnit string) *Exporter {
	exporter := &Exporter{
		srsPath:     srsPath,
		rulesetUnit: rulesetUnit,
		vpnUnit:     vpnUnit,
	}
	exporter.RulesetMTime = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "split_vpn_ruleset_mtime_seconds", Help: "epoch mtime of last successful rule-set refresh",
	})
	exporter.RulesetAge = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "split_vpn_ruleset_age_seconds", Help: "age of last successful rule-set refresh in seconds",
	})
	exporter.RulesetDomains = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "split_vpn_ruleset_domains", Help: "domains in last ruleset",
	})
	exporter.RulesetSubnets = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "split_vpn_ruleset_subnets", Help: "subnets in last ruleset",
	})
	exporter.Restarts = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "split_vpn_nrestarts", Help: "NRestarts of split-vpn.service",
	})
	exporter.RulesetLastExit = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "split_vpn_ruleset_last_exit", Help: "last ruleset exit status",
	})
	return exporter
}

// Refresh собирает свежие значения и выставляет gauge'и; вызывается
// перед отдачей /metrics.
func (e *Exporter) Refresh(now time.Time) {
	if info, err := os.Stat(e.srsPath); err == nil {
		mtime := float64(info.ModTime().Unix())
		e.RulesetMTime.Set(mtime)
		e.RulesetAge.Set(float64(now.Unix()) - mtime)
	} else {
		e.RulesetAge.Set(-1)
	}

	domains, subnets := e.rulesetCounts()
	e.RulesetDomains.Set(float64(domains))
	e.RulesetSubnets.Set(float64(subnets))
	e.Restarts.Set(parseFloatOrZero(e.systemctlShow(e.vpnUnit, "NRestarts")))
	e.RulesetLastExit.Set(parseFloatOrZero(e.systemctlShow(e.rulesetUnit, "ExecMainStatus")))
}

func (e *Exporter) systemctlShow(unit, property string) string {
	out, err := exec.Command("systemctl", "show", unit, "-p"+property, "--value").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (e *Exporter) rulesetCounts() (int64, int64) {
	out, err := exec.Command("journalctl", "-u", e.rulesetUnit, "-o", "cat", "--since", journalWindow).Output()
	if err != nil {
		return 0, 0
	}
	return CountsFromJournal(strings.SplitAfter(string(out), "\n"))
}

func parseFloatOrZero(value string) float64 {
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return parsed
}

// CountsFromJournal достаёт домены и подсети из последней строки
// "antizapret: N domains, M subnets" в журнале ruleset-юнита.
func CountsFromJournal(lines []string) (int64, int64) {
	var last string
	for _, line := range lines {
		if strings.Contains(line, "antizapret:") {
			last = line
		}
	}
	if last == "" {
		return 0, 0
	}
	numbers := parseInts(last)
	if len(numbers) < 2 {
		return 0, 0
	}
	return numbers[0], numbers[1]
}

func parseInts(line string) []int64 {
	var out []int64
	for _, field := range strings.Fields(line) {
		if n, err := strconv.ParseInt(field, 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// TCPCollector reads socket marks set by singboxconf. Never expose peer addresses.
type TCPCollector struct{}

var (
	retrans = prometheus.NewDesc("split_vpn_tcp_retransmissions_total", "TCP retransmissions on established VLESS sockets, reset on reconnect.", []string{"tunnel"}, nil)
	sockets = prometheus.NewDesc("split_vpn_tcp_connections", "Established VLESS TCP sockets.", []string{"tunnel"}, nil)
)

func (TCPCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- retrans
	ch <- sockets
}

func (TCPCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "ss", "-HteinO", "state", "established").Output()
	if err != nil {
		return
	}
	totals := parseTCP(string(output))
	for _, name := range []string{"main", "game", "dns"} {
		v := totals[name]
		ch <- prometheus.MustNewConstMetric(sockets, prometheus.GaugeValue, float64(v.connections), name)
		if v.connections > 0 {
			ch <- prometheus.MustNewConstMetric(retrans, prometheus.CounterValue, float64(v.retries), name)
		}
	}
}

type tcpStats struct{ connections, retries uint64 }

func parseTCP(output string) map[string]tcpStats {
	totals := map[string]tcpStats{}
	for line := range strings.SplitSeq(output, "\n") {
		var name string
		var count uint64
		for _, field := range strings.Fields(line) {
			switch field {
			case "fwmark:0x5b01":
				name = "main"
			case "fwmark:0x5b02":
				name = "game"
			case "fwmark:0x5b03":
				name = "dns"
			}
			if pair, ok := strings.CutPrefix(field, "retrans:"); ok {
				_, total, _ := strings.Cut(pair, "/")
				count, _ = strconv.ParseUint(total, 10, 64)
			}
		}
		if name != "" {
			v := totals[name]
			v.connections++
			v.retries += count
			totals[name] = v
		}
	}
	return totals
}
