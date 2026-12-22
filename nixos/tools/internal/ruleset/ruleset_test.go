package ruleset_test

import (
	"encoding/json"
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
