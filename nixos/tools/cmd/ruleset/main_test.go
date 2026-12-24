package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBootstrapStaleAndLegacy(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "sing-box")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\ntest \"$2\" = match && grep -q valid \"$5\"\n"), 0700))
	for _, name := range []string{"domains.srs", "subnets.srs", "antizapret.srs"} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte("valid"), 0600))
		old := time.Now().Add(-48 * time.Hour)
		require.NoError(t, os.Chtimes(path, old, old))
	}
	require.NoError(t, run(dir, bin, true))
	require.NoFileExists(t, filepath.Join(dir, "last-success"))
	path := filepath.Join(dir, "domains.srs")
	require.NoError(t, os.WriteFile(path, []byte("bad"), 0600))
	require.NoError(t, run(dir, bin, true))
	require.NoFileExists(t, path)
	require.FileExists(t, path+".broken")
	require.NoError(t, run(dir, bin, true))
}

func TestRestartOnlyForLegacy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CALL", filepath.Join(dir, "args"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\necho \"$@\" >> \"$CALL\"\n"), 0700))
	path := filepath.Join(dir, "config.json")
	require.NoError(t, migrateLegacy(path))
	require.NoError(t, os.WriteFile(path, []byte(`{"route":{"rule_set":[{"path":"/var/lib/split-vpn/domains.srs"},{"path":"/var/lib/split-vpn/subnets.srs"}]}}`), 0600))
	require.NoError(t, migrateLegacy(path))
	require.NoFileExists(t, os.Getenv("CALL"))
	require.NoError(t, os.WriteFile(path, []byte(`{"route":{"rule_set":[{"path":"/var/lib/split-vpn/antizapret.srs"}]}}`), 0600))
	require.NoError(t, migrateLegacy(path))
	data, err := os.ReadFile(os.Getenv("CALL"))
	require.NoError(t, err)
	require.Equal(t, "try-restart split-vpn.service --no-block\n", string(data))
}
