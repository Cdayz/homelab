package singboxconf_test

import (
	"encoding/json"
	"testing"

	"homelab/nixos-tools/internal/splitconfig"

	"homelab/nixos-tools/internal/singboxconf"

	"github.com/stretchr/testify/require"
)

const grpcURI = "vless://9e1c15f6-0be3-4c2f-9f0e-1e9b52f7af77@Node43.Example.RU:8443" +
	"?type=grpc&security=reality&encryption=none&sni=node43.lmdscdn.ru&fp=firefox" +
	"&pbk=PublicKeyBase64%3D&sid=27c145d02732ce77&alpn=h2&serviceName=livestreamcontent&flow=xtls-rprx-vision"

func testDomains() splitconfig.Domains {
	return splitconfig.Domains{
		VPN:           []string{"openai.com"},
		VPNTCP:        []string{"epicgames.com"},
		ResolveDirect: []string{"github.com"},
		Direct:        []string{"github.com", "nixos.org"},
	}
}

func TestBuildVlessOutboundFull(t *testing.T) {
	config, err := singboxconf.Build(testDomains(), grpcURI, "api-secret")
	require.NoError(t, err, "build config")

	var parsed struct {
		Outbounds []struct {
			Mark       int    `json:"routing_mark"`
			Type       string `json:"type"`
			Tag        string `json:"tag"`
			Server     string `json:"server"`
			ServerPort int    `json:"server_port"`
			UUID       string `json:"uuid"`
			Flow       string `json:"flow"`
			TLS        struct {
				ServerName string    `json:"server_name"`
				ALPN       *[]string `json:"alpn"`
				UTLS       struct {
					Fingerprint string `json:"fingerprint"`
				} `json:"utls"`
				Reality struct {
					ShortID   string `json:"short_id"`
					PublicKey string `json:"public_key"`
				} `json:"reality"`
			} `json:"tls"`
			Transport *struct {
				Type        string `json:"type"`
				ServiceName string `json:"service_name"`
			} `json:"transport"`
		} `json:"outbounds"`
	}
	require.NoError(t, json.Unmarshal(config, &parsed), "unmarshal config")

	require.Len(t, parsed.Outbounds, 4, "direct + general, game and DNS VLESS")
	vless := parsed.Outbounds[1]
	game := parsed.Outbounds[2]
	require.Equal(t, "game-vpn", game.Tag)
	require.Equal(t, 0x5b01, vless.Mark)
	require.Equal(t, 0x5b02, game.Mark)
	dns := parsed.Outbounds[3]
	require.Equal(t, 0x5b03, dns.Mark)
	require.Equal(t, "dns-transport", dns.Tag)
	dns.Mark, dns.Tag = vless.Mark, vless.Tag
	require.Equal(t, vless, dns)
	game.Mark = vless.Mark
	game.Tag = vless.Tag
	require.Equal(t, vless, game)
	require.Equal(t, "vless", vless.Type)
	require.Equal(t, "node43.example.ru", vless.Server, "host lowercased")
	require.Equal(t, 8443, vless.ServerPort)
	require.Equal(t, "xtls-rprx-vision", vless.Flow)
	require.Equal(t, "node43.lmdscdn.ru", vless.TLS.ServerName)
	require.NotNil(t, vless.TLS.ALPN, "alpn set in uri -> present")
	require.Equal(t, []string{"h2"}, *vless.TLS.ALPN)
	require.Equal(t, "firefox", vless.TLS.UTLS.Fingerprint)
	require.Equal(t, "27c145d02732ce77", vless.TLS.Reality.ShortID)
	require.Equal(t, "PublicKeyBase64=", vless.TLS.Reality.PublicKey, "query percent-encoding decoded")
	require.NotNil(t, vless.Transport, "grpc transport present")
	require.Equal(t, "livestreamcontent", vless.Transport.ServiceName)
}

func TestBuildVlessOutboundDefaults(t *testing.T) {
	config, err := singboxconf.Build(testDomains(), "vless://uuid@example.com?pbk=SomeKey", "api-secret")
	require.NoError(t, err, "build minimal config")

	var parsed map[string]any
	require.NoError(t, json.Unmarshal(config, &parsed), "unmarshal config")
	outbound := parsed["outbounds"].([]any)[1].(map[string]any)
	require.Equal(t, "example.com", outbound["server"])
	require.Equal(t, float64(443), outbound["server_port"], "port defaults to 443")
	require.NotContains(t, outbound, "flow", "empty flow omitted")
	require.NotContains(t, outbound, "transport", "non-grpc has no transport")
	tls := outbound["tls"].(map[string]any)
	require.Contains(t, tls, "alpn", "alpn key present even when absent")
	require.Nil(t, tls["alpn"], "absent alpn renders null")
	require.Equal(t, "chrome", tls["utls"].(map[string]any)["fingerprint"], "fingerprint defaults to chrome")
	reality := tls["reality"].(map[string]any)
	require.NotContains(t, reality, "short_id", "absent sid omitted")
}

func TestBuildRejectsIncompleteURI(t *testing.T) {
	_, err := singboxconf.Build(testDomains(), "vless://uuid-only@example.com", "")
	require.Error(t, err, "missing pbk")
	_, err = singboxconf.Build(testDomains(), "not-a-uri", "")
	require.Error(t, err, "missing uuid and pbk")
}

func TestBuildRoutesDomains(t *testing.T) {
	config, err := singboxconf.Build(testDomains(), grpcURI, "api-secret")
	require.NoError(t, err, "build config")

	var parsed struct {
		DNS struct {
			Servers    []struct{ Detour string }
			Optimistic struct {
				Enabled bool   `json:"enabled"`
				Timeout string `json:"timeout"`
			} `json:"optimistic"`
			Rules []struct {
				DomainSuffix []string `json:"domain_suffix"`
				Server       string   `json:"server"`
			} `json:"rules"`
		} `json:"dns"`
		Route struct {
			Rules []struct {
				Action       string
				SourceIPCIDR []string `json:"source_ip_cidr"`
				Private      bool     `json:"ip_is_private"`
				Network      string   `json:"network"`
				Port         []int    `json:"port"`
				PortRange    []string `json:"port_range"`
				DomainSuffix []string `json:"domain_suffix"`
				Outbound     string   `json:"outbound"`
			} `json:"rules"`
		} `json:"route"`
	}
	require.NoError(t, json.Unmarshal(config, &parsed), "unmarshal config")

	require.True(t, parsed.DNS.Optimistic.Enabled)
	require.Equal(t, "60s", parsed.DNS.Optimistic.Timeout)

	require.GreaterOrEqual(t, len(parsed.Route.Rules), 10)
	require.Equal(t, "dns-transport", parsed.DNS.Servers[0].Detour)
	require.Equal(t, "direct", parsed.Route.Rules[3].Outbound, "probe-direct pinned first")
	require.Equal(t, "via-vpn", parsed.Route.Rules[4].Outbound, "probe-vpn pinned before sniffing")
	require.True(t, parsed.Route.Rules[5].Private)
	require.Equal(t, "direct", parsed.Route.Rules[5].Outbound)
	require.Equal(t, "sniff", parsed.Route.Rules[7].Action)
	fortnite := parsed.Route.Rules[6]
	require.Equal(t, "game-vpn", fortnite.Outbound)
	require.ElementsMatch(t, []string{"192.168.2.2/32", "192.168.1.0/24"}, fortnite.SourceIPCIDR)
	require.Equal(t, fortnite.SourceIPCIDR, parsed.Route.Rules[5].SourceIPCIDR)
	require.False(t, fortnite.Private)
	require.Equal(t, "udp", fortnite.Network, "fortnite rule is udp")
	require.Equal(t, []int{22222}, fortnite.Port)
	require.Equal(t, []string{"9000:9199", "15000:15199"}, fortnite.PortRange)
	require.Equal(t, fortnite.PortRange, parsed.Route.Rules[5].PortRange)

	tcpRule := parsed.Route.Rules[11]
	require.Equal(t, []string{"epicgames.com"}, tcpRule.DomainSuffix, "vpn-tcp domains routed")
	require.Equal(t, "via-vpn", tcpRule.Outbound)

	dnsRules := parsed.DNS.Rules[3:]
	require.Equal(t, []string{"github.com"}, dnsRules[0].DomainSuffix, "resolve-direct first")
	require.Equal(t, "direct-dns", dnsRules[0].Server)
}

func TestDNSUsesOnlyDomainList(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		build := singboxconf.Build
		if legacy {
			build = singboxconf.BuildLegacy
		}
		data, err := build(testDomains(), grpcURI, "api-secret")
		require.NoError(t, err)
		var cfg struct {
			DNS struct {
				Rules []struct {
					RuleSet string `json:"rule_set"`
					Server  string
				}
			}
			Route struct {
				Lists []struct{ Tag, Path string } `json:"rule_set"`
				Rules []struct {
					RuleSet  string `json:"rule_set"`
					Outbound string
				}
			}
		}
		require.NoError(t, json.Unmarshal(data, &cfg))
		paths := map[string]string{}
		for _, list := range cfg.Route.Lists {
			paths[list.Tag] = list.Path
		}
		var dns, route []string
		for _, rule := range cfg.DNS.Rules {
			if rule.RuleSet != "" {
				require.Equal(t, "vpn-dns", rule.Server)
				dns = append(dns, paths[rule.RuleSet])
			}
		}
		for _, rule := range cfg.Route.Rules {
			if rule.RuleSet != "" {
				require.Equal(t, "via-vpn", rule.Outbound)
				route = append(route, paths[rule.RuleSet])
			}
		}
		const base = "/var/lib/split-vpn/"
		if legacy {
			require.Equal(t, []string{base + "antizapret.srs", base + "autovpn-dns.json"}, dns)
			require.Equal(t, []string{base + "antizapret.srs", base + "autovpn-route.json", base + "autovpn-route.json"}, route)
		} else {
			require.Equal(t, []string{base + "domains.srs", base + "autovpn-dns.json"}, dns)
			require.Equal(t, []string{base + "domains.srs", base + "subnets.srs", base + "autovpn-route.json", base + "autovpn-route.json"}, route)
		}
	}
}

func TestProbeInboundsPinnedBeforeSniff(t *testing.T) {
	data, err := singboxconf.Build(testDomains(), grpcURI, "api-secret")
	require.NoError(t, err)
	var cfg struct {
		Inbounds []struct {
			Tag    string `json:"tag"`
			Type   string `json:"type"`
			Listen string `json:"listen"`
			Port   int    `json:"listen_port"`
		} `json:"inbounds"`
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
				Secret             string `json:"secret"`
			} `json:"clash_api"`
		} `json:"experimental"`
		Route struct {
			Rules []struct {
				Inbound  []string `json:"inbound"`
				Outbound string   `json:"outbound"`
				Network  string   `json:"network"`
				Port     []int    `json:"port"`
				RuleSet  string   `json:"rule_set"`
			} `json:"rules"`
		} `json:"route"`
	}
	require.NoError(t, json.Unmarshal(data, &cfg))

	pinned := map[string]string{}
	inbounds := map[string]string{}
	for _, rule := range cfg.Route.Rules {
		if len(rule.Inbound) == 1 && (rule.Inbound[0] == "probe-direct" || rule.Inbound[0] == "probe-vpn") {
			pinned[rule.Inbound[0]] = rule.Outbound
		}
	}
	for _, in := range cfg.Inbounds {
		if in.Tag == "probe-direct" || in.Tag == "probe-vpn" {
			inbounds[in.Tag] = in.Type
			require.Equal(t, "127.0.0.1", in.Listen)
		}
	}
	require.Equal(t, map[string]string{"probe-direct": "direct", "probe-vpn": "via-vpn"}, pinned)
	require.Equal(t, map[string]string{"probe-direct": "mixed", "probe-vpn": "mixed"}, inbounds)
	require.Equal(t, "127.0.0.1:9120", cfg.Experimental.ClashAPI.ExternalController)
	require.Equal(t, "api-secret", cfg.Experimental.ClashAPI.Secret)
}

func TestLocalMonitoringProbes(t *testing.T) {
	data, err := singboxconf.Build(testDomains(), grpcURI, "api-secret")
	require.NoError(t, err)
	var cfg struct {
		Inbounds []struct {
			Tag, Listen, Network string
			Port                 int    `json:"listen_port"`
			Host                 string `json:"override_address"`
			Destination          int    `json:"override_port"`
		}
		Route struct {
			Rules []struct {
				Inbound          []string
				Action, Outbound string
			}
		}
		DNS struct {
			Rules []struct {
				Inbound []string
				Server  string
				NoCache bool `json:"disable_cache"`
			}
		}
	}
	require.NoError(t, json.Unmarshal(data, &cfg))
	ports := map[string]int{}
	for _, in := range cfg.Inbounds {
		if in.Network != "udp" {
			continue
		}
		require.Equal(t, "127.0.0.1", in.Listen)
		ports[in.Tag] = in.Port
		if in.Tag == "stun-vless" || in.Tag == "stun-game" {
			require.Equal(t, "stun.cloudflare.com", in.Host)
			require.Equal(t, 3478, in.Destination)
		}
	}
	require.Equal(t, map[string]int{"stun-vless": 13478, "dns-cold": 15353, "dns-warm": 15354, "dns-vpn": 15355, "stun-game": 13479}, ports)
	require.Equal(t, []string{"stun-vless"}, cfg.Route.Rules[0].Inbound)
	require.Equal(t, "via-vpn", cfg.Route.Rules[0].Outbound)
	require.Equal(t, "hijack-dns", cfg.Route.Rules[1].Action)
	require.Equal(t, "game-vpn", cfg.Route.Rules[2].Outbound)
	require.Contains(t, cfg.Route.Rules[1].Inbound, "dns-vpn")
	require.Equal(t, []string{"dns-vpn"}, cfg.DNS.Rules[2].Inbound)
	require.True(t, cfg.DNS.Rules[2].NoCache)
	require.Equal(t, "vpn-dns", cfg.DNS.Rules[2].Server)
	for i, tag := range []string{"dns-cold", "dns-warm"} {
		require.Contains(t, cfg.Route.Rules[1].Inbound, tag)
		require.Equal(t, []string{tag}, cfg.DNS.Rules[i].Inbound)
		require.Equal(t, i == 0, cfg.DNS.Rules[i].NoCache)
		require.Equal(t, "direct-dns", cfg.DNS.Rules[i].Server)
	}
}
