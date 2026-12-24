package ruleset_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"homelab/nixos-tools/internal/ruleset"

	"github.com/stretchr/testify/require"
)

func TestParseDomainsNormalizes(t *testing.T) {
	raw := []byte(`
"EXAMPLE.COM"
*.Mail.Example.ORG
**.double-star.com
sub.example.com
-has-leading-dash.org
-double-leading.org
not a domain, just words
.md-only.org
Example.COM
`)

	domains := ruleset.ParseDomains(raw)
	require.Equal(t, []string{
		"double-star.com",
		"example.com",
		"mail.example.org",
		"md-only.org",
		"sub.example.com",
	}, domains, "quotes stripped, lowercased, wildcard labels trimmed, invalid (leading dash) dropped, unique+sorted")
}

func TestParseSubnetsCanonicalizes(t *testing.T) {
	raw := []byte(`
1.2.3.4
1.2.3.5/24
2001:db8::5
2001:db8::/32
not-a-subnet
`)

	subnets := ruleset.ParseSubnets(raw)
	require.Equal(t, []string{
		"1.2.3.0/24",
		"1.2.3.4/32",
		"2001:db8::/32",
		"2001:db8::5/128",
	}, subnets, "bare ip -> host mask, non-strict masked, invalid dropped, unique+sorted")
}

func TestBuildRulesetJSONShape(t *testing.T) {
	// вход приходит отсортированным из ParseDomains/ParseSubnets — порядок сохраняется
	data := ruleset.BuildRulesetJSON([]string{"a.com", "b.com"}, []string{"10.0.0.0/8"})

	var parsed struct {
		Version int              `json:"version"`
		Rules   []map[string]any `json:"rules"`
	}
	require.NoError(t, json.Unmarshal(data, &parsed), "unmarshal")
	require.Equal(t, 3, parsed.Version)
	require.Len(t, parsed.Rules, 2, "domains rule then ip rule")
	require.Equal(t, []any{"a.com", "b.com"}, parsed.Rules[0]["domain_suffix"])
	require.Equal(t, []any{"10.0.0.0/8"}, parsed.Rules[1]["ip_cidr"])
}

func TestBuildRulesetJSONEmpty(t *testing.T) {
	var parsed struct {
		Version int              `json:"version"`
		Rules   []map[string]any `json:"rules"`
	}
	require.NoError(t, json.Unmarshal(ruleset.BuildRulesetJSON(nil, nil), &parsed), "unmarshal")
	require.Empty(t, parsed.Rules, "no rules for empty lists")
}

func TestCompileAndPromote(t *testing.T) {
	dir := t.TempDir()
	compiler := filepath.Join(dir, "compiler")
	// Echo the compiler input so we can inspect the contents of each file.
	require.NoError(t, os.WriteFile(compiler, []byte(`#!/bin/sh
set -eu
if [ "$2" = match ]; then grep -q version "$5"; exit; fi
test "$3" = stdin
cat > "$5"
`), 0700))
	domains, ips := []string{"example.org"}, []string{"192.0.2.0/24"}
	require.NoError(t, ruleset.CompileAndPromote(compiler, dir, domains, ips))
	check := func() {
		t.Helper()
		for name, want := range map[string][]byte{
			"domains.srs":    ruleset.BuildRulesetJSON(domains, nil),
			"subnets.srs":    ruleset.BuildRulesetJSON(nil, ips),
			"antizapret.srs": ruleset.BuildRulesetJSON(domains, ips),
		} {
			data, err := os.ReadFile(filepath.Join(dir, name))
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(data))
		}
	}
	check()
	stat := func(name string) os.FileInfo {
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		return info
	}
	prevDomain, prevIP := stat("domains.srs"), stat("subnets.srs")
	require.NoError(t, ruleset.CompileAndPromote(compiler, dir, domains, ips))
	require.True(t, os.SameFile(prevDomain, stat("domains.srs")))
	require.True(t, os.SameFile(prevIP, stat("subnets.srs")))
	require.NoFileExists(t, filepath.Join(dir, "domains.srs.prev"))
	require.NoError(t, ruleset.CompileAndPromote(compiler, dir, []string{"other.example"}, ips))
	require.True(t, os.SameFile(prevDomain, stat("domains.srs.prev")))
	require.True(t, os.SameFile(prevIP, stat("subnets.srs")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "domains.srs"), []byte("broken"), 0600))
	require.True(t, ruleset.LocalReady(compiler, dir))
	require.True(t, os.SameFile(prevDomain, stat("domains.srs")))
	require.NoError(t, ruleset.CompileAndPromote(compiler, dir, domains, ips))
	require.Error(t, ruleset.CompileAndPromote(compiler, dir, domains, nil))
	require.NoError(t, os.WriteFile(compiler, []byte(`#!/bin/sh
case "$5" in */subnets.srs) exit 1 ;; esac
cat > "$5"
`), 0700))
	require.Error(t, ruleset.CompileAndPromote(compiler, dir, []string{"other.example"}, ips))
	check()
}
