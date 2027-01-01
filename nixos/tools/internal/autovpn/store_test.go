package autovpn

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"homelab/nixos-tools/internal/autovpn/db"
)

func TestImportSurvivesRestartAndRestoresRules(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "state.json")
	const host = "mobile.example"
	now := time.Now().UTC()
	state := &StateFile{Paused: true, Domains: make(map[string]*DomainState)}
	d := state.Domain(host)
	d.RuleExpires = now.Add(time.Hour)
	d.LastProbe = now
	d.Tier = 2
	d.CleanDirect = []time.Time{now}
	d.NoEvidenceRuns = 4
	d.ProbeBlockTill = now.Add(10 * time.Minute)
	d.Evidence = []Evidence{{At: now, IP: "1.2.3.4", Direct: OutcomeBodyStall, VLESS: OutcomeFullDownload}}
	require.NoError(t, state.Save(legacy))
	original, err := os.ReadFile(legacy)
	require.NoError(t, err)
	s := testService(t, dir)
	require.Equal(t, state.Domains, s.state.Domains)
	require.True(t, s.state.Paused)
	require.True(t, s.controlCommand(t.Context(), ControlRequest{Cmd: "resume"}).Ok)
	require.NoError(t, s.store.db.Close())
	restored := testService(t, dir)
	require.False(t, restored.state.Paused)
	require.Equal(t, state.Domains, restored.state.Domains)
	require.NoError(t, restored.reconcile(t.Context()))
	for _, file := range []string{"autovpn-route.json", "autovpn-dns.json"} {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		require.NoError(t, err)
		require.JSONEq(t, `{"version":3,"rules":[{"domain":["mobile.example"]}]}`, string(raw))
	}
	after, err := os.ReadFile(legacy)
	require.NoError(t, err)
	require.Equal(t, original, after)
	require.True(t, restored.controlCommand(t.Context(), ControlRequest{Cmd: "forget", Name: host}).Ok)
	require.NoError(t, restored.store.db.Close())
	restarted := testService(t, dir)
	require.Empty(t, restarted.state.Domains)
	events, err := ReadHistory(t.Context(), restarted.store.path, host, "")
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, "forget", events[0].Action)
}

func TestImportRetriesMalformedLegacyWithoutPartialState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "autovpn.db")
	legacy := filepath.Join(dir, "state.json")
	for _, raw := range []string{"{", "{}", `{"domains":{"ok":{"name":"ok"},"bad":null}}`} {
		require.NoError(t, os.WriteFile(legacy, []byte(raw), 0o600))
		_, err := openStore(t.Context(), path, legacy)
		require.Error(t, err)
		conn, err := openDatabase(path, true)
		require.NoError(t, err)
		rows, err := db.New(conn).ListDomains(t.Context())
		require.NoError(t, err)
		require.Empty(t, rows)
		require.NoError(t, conn.Close())
	}
	require.NoError(t, os.WriteFile(legacy, []byte(`{"domains":{},"paused":true}`), 0o600))
	s := testService(t, dir)
	require.True(t, s.state.Paused)
}

func TestEmbeddedMigrationDownAndUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	require.NoError(t, migrateDatabase(path))
	m, err := newMigrator(path)
	require.NoError(t, err)
	version, dirty, err := m.Version()
	require.NoError(t, err)
	require.False(t, dirty)
	require.Positive(t, version)
	require.NoError(t, m.Down())
	sourceErr, dbErr := m.Close()
	require.NoError(t, sourceErr)
	require.NoError(t, dbErr)
	require.NoError(t, migrateDatabase(path))
}

func TestFailedCommitRestoresCacheAndKeepsRules(t *testing.T) {
	dir := t.TempDir()
	s := testService(t, dir)
	require.NoError(t, s.reconcile(t.Context()))
	s.state.Domain("unstable.example").RuleExpires = time.Now().Add(time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := s.saveLocked(ctx, "unstable.example", historyEvent{Action: "activate", Domain: "unstable.example"})
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, s.state.Domains)
	require.NoError(t, s.reconcile(t.Context()))
	events, err := ReadHistory(t.Context(), s.store.path, "", "")
	require.NoError(t, err)
	require.Empty(t, events)
	raw, err := os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"version":3,"rules":[]}`, string(raw))
}

func TestHistoryRetentionAndClientFilter(t *testing.T) {
	s := testService(t, t.TempDir())
	const client = "192.168.1.146"
	const host = "test.example"
	q := db.New(s.store.db)
	for _, age := range []time.Duration{retention + time.Hour, clientRetention + time.Hour} {
		err := q.AppendEvent(t.Context(), db.AppendEventParams{
			Domain: host, Client: client, Action: "probe", AtMs: time.Now().Add(-age).UnixMilli(),
		})
		require.NoError(t, err)
	}
	s.state.Domain(host).Tier = 1
	event := historyEvent{Domain: host, Client: client, Action: "activate", ElapsedMS: 9300}
	require.NoError(t, s.saveLocked(t.Context(), host, event))
	events, err := ReadHistory(t.Context(), s.store.path, host, "")
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Empty(t, events[1].Client)
	events, err = ReadHistory(t.Context(), s.store.path, "", client)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, "activate", events[0].Action)
	persisted, err := ReadDatabase(t.Context(), s.store.path)
	require.NoError(t, err)
	require.Equal(t, 1, persisted.Domains[host].Tier)
}
