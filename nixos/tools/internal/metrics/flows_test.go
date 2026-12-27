package metrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

func TestAggregateFlowsClassifiesUDPByOutboundAndRiot(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 35, 0, 0, time.UTC)
	cons := []clashConn{
		{Metadata: clashConnMetadata{Network: "udp", DestinationIP: "185.40.64.1"}, Upload: 100, Download: 900, Start: "2026-12-27T00:34:30Z", Chains: []string{"direct"}},
		{Metadata: clashConnMetadata{Network: "udp", DestinationIP: "1.2.3.4"}, Upload: 10, Download: 20, Start: "2026-12-27T00:34:40Z", Chains: []string{"direct"}},
		{Metadata: clashConnMetadata{Network: "udp", DestinationIP: "35.234.98.35"}, Upload: 500, Download: 5000, Start: "2026-12-27T00:30:00Z", Chains: []string{"game-vpn"}},
		{Metadata: clashConnMetadata{Network: "tcp", DestinationIP: "185.40.64.1"}, Upload: 1, Download: 2, Start: "2026-12-27T00:34:00Z", Chains: []string{"direct"}},
	}
	stats := AggregateFlows(cons, "udp", now)

	riot := stats["direct-riot"]
	require.Equal(t, uint64(1), riot.Flows, "single riot flow")
	require.Equal(t, uint64(100), riot.Upload)
	require.Equal(t, uint64(900), riot.Download)
	require.Equal(t, 30*time.Second, riot.MaxAge)

	direct := stats["direct"]
	require.Equal(t, uint64(1), direct.Flows)

	game := stats["game-vpn"]
	require.Equal(t, uint64(1), game.Flows)
	require.Equal(t, 5*time.Minute, game.MaxAge, "oldest flow drives max age")

	require.NotContains(t, stats, "unknown", "tcp flow filtered out by network")
}

func TestFlowClassEmptyChainsIsUnknown(t *testing.T) {
	require.Equal(t, "unknown", FlowClass(clashConn{Metadata: clashConnMetadata{DestinationIP: "185.40.64.1"}}))
}

func TestIsRiotGameDestinationBoundaries(t *testing.T) {
	require.True(t, IsRiotGameDestination("185.40.64.1"))
	require.True(t, IsRiotGameDestination("185.40.67.255"), "last address of the /22")
	require.False(t, IsRiotGameDestination("185.40.68.0"), "first address past the /22")
	require.True(t, IsRiotGameDestination("162.249.75.1"))
	require.False(t, IsRiotGameDestination("35.234.98.35"))
	require.False(t, IsRiotGameDestination("not-an-ip"))
}

func TestReadSingboxEndpoints(t *testing.T) {
	config := map[string]any{
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"external_controller": "127.0.0.1:9120",
				"secret":              "hunter2",
			},
			"debug": map[string]any{
				"listen": "127.0.0.1:9121",
			},
		},
	}
	raw, err := json.Marshal(config)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	endpoints, err := ReadSingboxEndpoints(path)
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:9120", endpoints.ClashAPI)
	require.Equal(t, "http://127.0.0.1:9121", endpoints.DebugAPI)
	require.Equal(t, "hunter2", endpoints.Secret)
}

func TestReadSingboxEndpointsWithoutDebug(t *testing.T) {
	config := map[string]any{
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"external_controller": "127.0.0.1:9120",
			},
		},
	}
	raw, err := json.Marshal(config)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	endpoints, err := ReadSingboxEndpoints(path)
	require.NoError(t, err)
	require.Empty(t, endpoints.DebugAPI)
}

func TestReadSingboxEndpointsRequiresClashAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))

	_, err := ReadSingboxEndpoints(path)
	require.Error(t, err)
}

// split-metrics starts before split-vpn wrote the config: a failed resolve
// must skip the scrape, not kill the exporter, and retry on the next scrape.
func TestCollectorWithoutConfigEmitsNothingAndKeepsRetry(t *testing.T) {
	clash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"memory": 12345, "connections": []}`))
	}))
	defer clash.Close()

	configPath := filepath.Join(t.TempDir(), "config.json")
	collector := NewClashFlowCollector(configPath)

	ch := make(chan prometheus.Metric, 16)
	collector.Collect(ch)
	require.Empty(t, ch, "unresolved endpoints emit nothing")

	config := map[string]any{
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"external_controller": strings.TrimPrefix(clash.URL, "http://"),
			},
		},
	}
	raw, err := json.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, raw, 0o600))

	collector.Collect(ch)
	require.NotEmpty(t, ch, "resolve retries on the next scrape and serves metrics")
}
