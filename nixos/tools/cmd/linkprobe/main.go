//go:build linux

// linkprobe — ARP-пробер соседа: живость линка меряется ARP'ом, без
// зависимости от ICMP-политик на той стороне.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"homelab/nixos-tools/internal/linkprobe"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	iface := flag.String("interface", "eno1", "interface to send ARP from")
	target := flag.String("target", "192.168.2.2", "neighbor IP to resolve")
	interval := flag.Duration("interval", time.Second, "probe cadence")
	timeout := flag.Duration("timeout", 500*time.Millisecond, "reply wait per probe")
	listen := flag.String("listen", "127.0.0.1:9119", "listen address")
	flag.Parse()

	targetIP := net.ParseIP(*target)
	if targetIP == nil {
		slog.Error("bad -target", "target", *target)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	pinger, err := linkprobe.DialARPPinger(*iface)
	if err != nil {
		slog.Error("start", "err", err)
		os.Exit(1)
	}

	prober := linkprobe.New(pinger, targetIP, *interval, *timeout, prometheus.Labels{
		"interface": *iface,
		"target":    *target,
	})
	prometheus.MustRegister(prober)

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	server := &http.Server{Addr: *listen, Handler: mux}

	g, egCtx := errgroup.WithContext(ctx)
	g.Go(func() error { return prober.Run(egCtx) })
	g.Go(func() error {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	g.Go(func() error {
		<-egCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	})

	slog.Info("listening", "addr", *listen, "interface", *iface, "target", *target)
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("exit", "err", err)
		os.Exit(1)
	}
	slog.Info("stopped")
}
