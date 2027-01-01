package autovpn

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"time"

	"homelab/nixos-tools/internal/autovpn/db"
)

// No URLs, request bodies, TLS details or headers in the local journal.
type historyEvent = db.AppendEventParams

// ReadHistory returns recent decisions, including those for domains already forgotten.
func ReadHistory(ctx context.Context, path, host, client string) ([]db.Event, error) {
	conn, err := openDatabase(path, true)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	q := db.New(conn)
	switch {
	case client != "":
		addr, err := netip.ParseAddr(client)
		if err != nil {
			return nil, err
		}
		return q.ClientEvents(ctx, db.ClientEventsParams{Client: addr.String(), Limit: historyLimit})
	case host != "":
		return q.DomainEvents(ctx, db.DomainEventsParams{Domain: host, Limit: historyLimit})
	default:
		return q.RecentEvents(ctx, historyLimit)
	}
}

func ReadDatabase(ctx context.Context, path string) (*StateFile, error) {
	conn, err := openDatabase(path, true)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return loadDatabase(ctx, conn)
}

// Caller holds mu. Never publish rule sets derived from an aborted transaction.
func (s *Service) saveLocked(ctx context.Context, host string, events ...historyEvent) error {
	for i := range events {
		events[i].Observe = s.cfg.Observe
	}
	start := time.Now()
	err := s.store.save(ctx, s.state, host, events)
	s.metrics.StoreSeconds.Observe(time.Since(start).Seconds())
	if err != nil {
		s.state = s.store.snapshot()
		s.metrics.StoreErrors.Inc()
		return fmt.Errorf("commit autovpn state: %w", err)
	}
	for _, event := range events {
		s.metrics.Decisions.WithLabelValues(event.Action).Inc()
		if event.Action == "activate" && event.Client != "" && !event.Observe {
			s.metrics.ActivationSeconds.Observe(float64(event.ElapsedMS) / 1000)
		}
	}
	return nil
}

func (s *Service) measureStore() {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(s.store.path + suffix)
		if err == nil {
			total += info.Size()
		} else if !errors.Is(err, os.ErrNotExist) {
			s.log.Warn("measure database", "err", err)
			return
		}
	}
	s.metrics.StoreBytes.Set(float64(total))
}
