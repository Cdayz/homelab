package metrics_test

import (
	"testing"

	"homelab/nixos-tools/internal/metrics"

	"github.com/stretchr/testify/require"
)

func TestCountsFromJournalTakesLastLine(t *testing.T) {
	lines := []string{
		"rule-set is fresh, skipping",
		"antizapret: 1800000 domains, 900 subnets",
		"antizapret: 100 domains, 5 subnets",
		"some other noise 42",
	}
	domains, subnets := metrics.CountsFromJournal(lines)
	require.Equal(t, int64(100), domains, "last antizapret line wins")
	require.Equal(t, int64(5), subnets)
}

func TestCountsFromJournalEmpty(t *testing.T) {
	domains, subnets := metrics.CountsFromJournal([]string{"noise", "more noise"})
	require.Zero(t, domains)
	require.Zero(t, subnets)
}
