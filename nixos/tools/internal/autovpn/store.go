package autovpn

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"homelab/nixos-tools/internal/autovpn/db"

	// Register the SQLite driver for database/sql.
	_ "github.com/mattn/go-sqlite3"
)

const (
	historyLimit    = 100
	retention       = 30 * 24 * time.Hour
	clientRetention = 14 * 24 * time.Hour
)

type store struct {
	db          *sql.DB
	path        string
	committed   *StateFile
	lastCleanup time.Time
}

func rollback(tx *sql.Tx) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		slog.Error("rollback SQLite transaction", "err", err)
	}
}

func DatabasePath(path, legacy string) string {
	if path != "" {
		return path
	}
	return filepath.Join(filepath.Dir(legacy), "autovpn.db")
}

func openDatabase(path string, readOnly bool) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: abs, RawQuery: "_busy_timeout=3000&mode=ro"}
	if !readOnly {
		uri.RawQuery = "_busy_timeout=3000&_journal_mode=WAL&_synchronous=FULL&_txlock=immediate"
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	conn, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	return conn, nil
}

func openStore(ctx context.Context, path, legacy string) (*store, error) {
	if err := migrateDatabase(path); err != nil {
		return nil, fmt.Errorf("migrate autovpn: %w", err)
	}
	conn, err := openDatabase(path, false)
	if err != nil {
		return nil, err
	}
	s := &store{db: conn, path: path}
	if err := s.importLegacy(ctx, legacy); err != nil {
		return nil, errors.Join(fmt.Errorf("import legacy state: %w", err), conn.Close())
	}
	s.committed, err = loadDatabase(ctx, conn)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return s, nil
}

// The settings row is the import marker. It commits together with all imported domains.
func (s *store) importLegacy(ctx context.Context, legacy string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	q := db.New(tx)
	if _, err := q.GetSettings(ctx); err == nil {
		return tx.Commit()
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	state, err := LoadState(legacy)
	if errors.Is(err, os.ErrNotExist) {
		state = &StateFile{Domains: make(map[string]*DomainState)}
	} else if err != nil {
		return err
	}
	for name, domain := range state.Domains {
		if domain == nil || name == "" || name != domain.Name {
			return fmt.Errorf("invalid legacy domain %q", name)
		}
		if err := writeDomain(ctx, q, domain); err != nil {
			return err
		}
	}
	if err := q.PutSettings(ctx, db.PutSettingsParams{
		Paused: state.Paused, UpdatedAt: state.UpdatedAt.Format(time.RFC3339Nano),
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	slog.Info("initialized SQLite state", "domains", len(state.Domains), "paused", state.Paused)
	return nil
}

func writeDomain(ctx context.Context, q *db.Queries, d *DomainState) error {
	evidence, err := json.Marshal(d.Evidence)
	if err != nil {
		return err
	}
	clean, err := json.Marshal(d.CleanDirect)
	if err != nil {
		return err
	}
	return q.PutDomain(ctx, db.PutDomainParams{
		Name: d.Name, Tier: int64(d.Tier), RuleExpires: d.RuleExpires.Format(time.RFC3339Nano),
		LastProbe: d.LastProbe.Format(time.RFC3339Nano), NoEvidenceRuns: int64(d.NoEvidenceRuns),
		ProbeBlockTill: d.ProbeBlockTill.Format(time.RFC3339Nano), Evidence: string(evidence), CleanDirect: string(clean),
	})
}

func loadDatabase(ctx context.Context, conn *sql.DB) (*StateFile, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollback(tx)
	q := db.New(tx)
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	state := &StateFile{Domains: make(map[string]*DomainState), Paused: settings.Paused}
	state.UpdatedAt, err = time.Parse(time.RFC3339Nano, settings.UpdatedAt)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		d := DomainState{Name: row.Name, Tier: int(row.Tier), NoEvidenceRuns: int(row.NoEvidenceRuns)}
		d.RuleExpires, err = time.Parse(time.RFC3339Nano, row.RuleExpires)
		if err != nil {
			return nil, err
		}
		d.LastProbe, err = time.Parse(time.RFC3339Nano, row.LastProbe)
		if err != nil {
			return nil, err
		}
		d.ProbeBlockTill, err = time.Parse(time.RFC3339Nano, row.ProbeBlockTill)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(row.Evidence), &d.Evidence); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(row.CleanDirect), &d.CleanDirect); err != nil {
			return nil, err
		}
		state.Domains[d.Name] = &d
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return state, nil
}

func cloneDomain(d *DomainState) *DomainState {
	copyDomain := *d
	copyDomain.Evidence = slices.Clone(d.Evidence)
	copyDomain.CleanDirect = slices.Clone(d.CleanDirect)
	return &copyDomain
}

func (s *store) snapshot() *StateFile {
	state := *s.committed
	state.Domains = make(map[string]*DomainState, len(s.committed.Domains))
	for name, d := range s.committed.Domains {
		state.Domains[name] = cloneDomain(d)
	}
	return &state
}

// Ordinary probes touch one host. Expiry and rollback can change multiple hosts.
func (s *store) changes(state *StateFile, host string) []string {
	if host != "" {
		return []string{host}
	}
	var names []string
	for name, d := range state.Domains {
		if !reflect.DeepEqual(d, s.committed.Domains[name]) {
			names = append(names, name)
		}
	}
	for name := range s.committed.Domains {
		if state.Domains[name] == nil {
			names = append(names, name)
		}
	}
	return names
}

func (s *store) save(ctx context.Context, state *StateFile, host string, events []historyEvent) error {
	names := s.changes(state, host)
	now := time.Now()
	cleanup := now.Sub(s.lastCleanup) >= time.Hour
	if !cleanup && len(names) == 0 && len(events) == 0 && state.Paused == s.committed.Paused {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	q := db.New(tx)
	for _, name := range names {
		if d := state.Domains[name]; d != nil {
			err = writeDomain(ctx, q, d)
		} else {
			err = q.DeleteDomain(ctx, name)
		}
		if err != nil {
			return err
		}
	}
	for _, event := range events {
		event.AtMs = now.UnixMilli()
		if err := q.AppendEvent(ctx, event); err != nil {
			return err
		}
	}
	if cleanup {
		if err := q.DeleteOldEvents(ctx, now.Add(-retention).UnixMilli()); err != nil {
			return err
		}
		if err := q.AnonymizeEvents(ctx, now.Add(-clientRetention).UnixMilli()); err != nil {
			return err
		}
	}
	settings := db.PutSettingsParams{Paused: state.Paused, UpdatedAt: now.Format(time.RFC3339Nano)}
	if err := q.PutSettings(ctx, settings); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if cleanup {
		s.lastCleanup = now
	}
	state.UpdatedAt = now
	s.committed.UpdatedAt = now
	s.committed.Paused = state.Paused
	for _, name := range names {
		if d := state.Domains[name]; d != nil {
			s.committed.Domains[name] = cloneDomain(d)
		} else {
			delete(s.committed.Domains, name)
		}
	}
	return nil
}
