package splitconfig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRuleSetsWriteSeedAndIdempotence(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, SeedRuleSets(dir))
	empty, err := os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"version":3,"rules":[]}`, string(empty))

	changed, err := WriteRuleSets(dir, []string{"a.example", "b.example"})
	require.NoError(t, err)
	require.True(t, changed)
	content, err := os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"version":3,"rules":[{"domain":["a.example","b.example"]}]}`, string(content))

	require.NoError(t, SeedRuleSets(dir), "seeding must not touch existing files")
	content, err = os.ReadFile(filepath.Join(dir, "autovpn-route.json"))
	require.NoError(t, err)
	require.Contains(t, string(content), "a.example")

	changed, err = WriteRuleSets(dir, []string{"a.example", "b.example"})
	require.NoError(t, err)
	require.False(t, changed, "identical content is not rewritten")
}
