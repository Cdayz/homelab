// split-metrics — HTTP-экспортер состояния split-vpn: обновляет gauge'и
// на каждый скрейп и отдаёт дефолтный registry prometheus.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"homelab/nixos-tools/internal/metrics"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	listen := flag.String("listen", "127.0.0.1:9117", "listen address")
	configPath := flag.String("config", "/run/split-vpn/config.json", "sing-box config with clash_api endpoint")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	prometheus.MustRegister(metrics.TCPCollector{})
	flowCollector, err := metrics.NewClashFlowCollector(*configPath)
	if err != nil {
		slog.Error("clash flow collector", "err", err)
		os.Exit(1)
	}
	prometheus.MustRegister(flowCollector)
	exporter := metrics.New(
		"/var/lib/split-vpn/last-success",
		"split-vpn-ruleset.service",
		"split-vpn.service",
	)

	prometheus.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Name: "split_vpn_cpu_seconds_total", Help: "CPU seconds of the split-vpn.service cgroup.",
	}, metrics.SplitCPUSeconds))
	mux := http.NewServeMux()
	mux.HandleFunc("/probe", metrics.Probe)
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		exporter.Refresh(time.Now())
		promhttp.Handler().ServeHTTP(w, r)
	})

	server := &http.Server{Addr: *listen, Handler: mux}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.ListenAndServe()
	}()

	slog.Info("listening", "addr", *listen)
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serve", "err", err)
			os.Exit(1)
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown", "err", err)
	}
	slog.Info("stopped")
}
