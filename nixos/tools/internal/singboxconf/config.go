// Package singboxconf собирает конфиг sing-box из доменных списков и
// vless:// ссылки из секретов.
package singboxconf

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Domains описывает domains.json: какие домены куда маршрутизируем.
type Domains struct {
	VPN           []string `json:"vpn"`
	VPNTCP        []string `json:"vpn-tcp"`
	ResolveDirect []string `json:"resolve-direct"`
	Direct        []string `json:"direct"`
}

type dnsServer struct {
	Type   string `json:"type"`
	Tag    string `json:"tag"`
	Server string `json:"server"`
	Detour string `json:"detour,omitempty"`
}

type dnsRule struct {
	Inbound      []string `json:"inbound,omitempty"`
	DisableCache bool     `json:"disable_cache,omitempty"`
	DomainSuffix []string `json:"domain_suffix"`
	RuleSet      string   `json:"rule_set,omitempty"`
	Server       string   `json:"server"`
}

type inbound struct {
	Network         string   `json:"network,omitempty"`
	OverrideAddress string   `json:"override_address,omitempty"`
	OverridePort    uint16   `json:"override_port,omitempty"`
	Type            string   `json:"type"`
	Tag             string   `json:"tag"`
	InterfaceName   string   `json:"interface_name,omitempty"`
	Address         []string `json:"address,omitempty"`
	AutoRoute       *bool    `json:"auto_route,omitempty"`
	AutoRedirect    *bool    `json:"auto_redirect,omitempty"`
	StrictRoute     *bool    `json:"strict_route,omitempty"`
	Stack           string   `json:"stack,omitempty"`
	Gso             *bool    `json:"gso,omitempty"`
	Listen          string   `json:"listen,omitempty"`
	ListenPort      uint16   `json:"listen_port,omitempty"`
}

type reality struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key"`
	ShortID   string `json:"short_id,omitempty"`
}

type uTLS struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint"`
}

type tlsOutbound struct {
	Enabled    bool      `json:"enabled"`
	ServerName string    `json:"server_name"`
	ALPN       *[]string `json:"alpn"`
	UTLS       uTLS      `json:"utls"`
	Reality    reality   `json:"reality"`
}

type grpcTransport struct {
	Type        string `json:"type"`
	ServiceName string `json:"service_name"`
}

type vlessOutbound struct {
	RoutingMark int            `json:"routing_mark"`
	Type        string         `json:"type"`
	Tag         string         `json:"tag"`
	Server      string         `json:"server"`
	ServerPort  uint16         `json:"server_port"`
	UUID        string         `json:"uuid"`
	TLS         tlsOutbound    `json:"tls"`
	Flow        string         `json:"flow,omitempty"`
	Transport   *grpcTransport `json:"transport,omitempty"`
}

type routeRule struct {
	Inbound      []string `json:"inbound,omitempty"`
	Action       string   `json:"action,omitempty"`
	Protocol     string   `json:"protocol,omitempty"`
	IPIsPrivate  *bool    `json:"ip_is_private,omitempty"`
	DomainSuffix []string `json:"domain_suffix,omitempty"`
	SourceIPCIDR []string `json:"source_ip_cidr,omitempty"`
	Network      string   `json:"network,omitempty"`
	Port         []uint16 `json:"port,omitempty"`
	PortRange    []string `json:"port_range,omitempty"`
	RuleSet      string   `json:"rule_set,omitempty"`
	Outbound     string   `json:"outbound,omitempty"`
}

type localRuleSet struct {
	Type   string `json:"type"`
	Tag    string `json:"tag"`
	Format string `json:"format"`
	Path   string `json:"path"`
}

type cacheFile struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
}

type clashAPI struct {
	ExternalController string `json:"external_controller"`
	Secret             string `json:"secret,omitempty"`
}

// Debug HTTP server has no authentication, hence the loopback bind only.
// /debug/memory serves goroutines and memory stats, /debug/pprof serves
// profiles; both feed the split-metrics exporter.
const DebugListen = "127.0.0.1:9121"

type debugOptions struct {
	Listen string `json:"listen,omitempty"`
}

type experimental struct {
	CacheFile cacheFile     `json:"cache_file"`
	ClashAPI  *clashAPI     `json:"clash_api,omitempty"`
	Debug     *debugOptions `json:"debug,omitempty"`
}

type logSection struct {
	Level     string `json:"level"`
	Timestamp bool   `json:"timestamp"`
}

type optimisticCache struct {
	Enabled bool   `json:"enabled"`
	Timeout string `json:"timeout"`
}

type dnsSection struct {
	Optimistic optimisticCache `json:"optimistic"`
	Strategy   string          `json:"strategy"`
	Servers    []dnsServer     `json:"servers"`
	Rules      []dnsRule       `json:"rules"`
	Final      string          `json:"final"`
}

type directOutbound struct {
	Type string `json:"type"`
	Tag  string `json:"tag"`
}

type domainResolver struct {
	Server string `json:"server"`
}

type routeSection struct {
	Rules                 []routeRule    `json:"rules"`
	RuleSet               []localRuleSet `json:"rule_set"`
	Final                 string         `json:"final"`
	DefaultDomainResolver domainResolver `json:"default_domain_resolver"`
	AutoDetectInterface   bool           `json:"auto_detect_interface"`
}

type config struct {
	Log          logSection   `json:"log"`
	DNS          dnsSection   `json:"dns"`
	Inbounds     []inbound    `json:"inbounds"`
	Outbounds    []any        `json:"outbounds"`
	Route        routeSection `json:"route"`
	Experimental experimental `json:"experimental"`
}

func boolPtr(v bool) *bool { return &v }

// Build keeps IP prefixes out of DNS response filtering.
func Build(domains Domains, vlessURI, clashAPISecret string) ([]byte, error) {
	return build(domains, vlessURI, clashAPISecret, false)
}

// BuildLegacy keeps the old gateway usable if the first list refresh fails.
func BuildLegacy(domains Domains, vlessURI, clashAPISecret string) ([]byte, error) {
	return build(domains, vlessURI, clashAPISecret, true)
}

func build(domains Domains, vlessURI, clashAPISecret string, legacy bool) ([]byte, error) {
	outbound, err := buildVlessOutbound(vlessURI)
	if err != nil {
		return nil, err
	}

	resolveDirect := domains.ResolveDirect
	if resolveDirect == nil {
		resolveDirect = []string{}
	}

	// Separate gRPC connection so bulk transfers cannot stall game streams.
	// Socket marks identify the three transports in ss without relying on port order.
	outbound.RoutingMark = 0x5b01
	game := outbound
	game.RoutingMark = 0x5b02
	dns := outbound
	dns.Tag = "dns-transport"
	dns.RoutingMark = 0x5b03
	game.Tag = "game-vpn"
	cfg := config{
		Log: logSection{Level: "info", Timestamp: true},
		Inbounds: []inbound{
			{
				Type: "tun", Tag: "tun-in", InterfaceName: "split-vpn",
				Address:      []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
				AutoRoute:    boolPtr(true),
				AutoRedirect: boolPtr(false),
				StrictRoute:  boolPtr(false),
				Stack:        "gvisor",
				Gso:          boolPtr(false),
			},
			{Type: "mixed", Tag: "proxy-in", Listen: "127.0.0.1", ListenPort: 2080},
			{Type: "direct", Tag: "dns-cold", Listen: "127.0.0.1", ListenPort: 15353, Network: "udp"},
			{Type: "direct", Tag: "dns-warm", Listen: "127.0.0.1", ListenPort: 15354, Network: "udp"},
			{Type: "direct", Tag: "stun-vless", Listen: "127.0.0.1", ListenPort: 13478, Network: "udp", OverrideAddress: "stun.cloudflare.com", OverridePort: 3478},
			{Type: "direct", Tag: "stun-game", Listen: "127.0.0.1", ListenPort: 13479, Network: "udp", OverrideAddress: "stun.cloudflare.com", OverridePort: 3478},
			{Type: "direct", Tag: "dns-vpn", Listen: "127.0.0.1", ListenPort: 15355, Network: "udp"},
			{Type: "mixed", Tag: "probe-direct", Listen: "127.0.0.1", ListenPort: 2081},
			{Type: "mixed", Tag: "probe-vpn", Listen: "127.0.0.1", ListenPort: 2082},
		},
		Outbounds: []any{
			directOutbound{Type: "direct", Tag: "direct"},
			outbound, game, dns,
		},
	}
	cfg.Experimental.CacheFile = cacheFile{Enabled: true, Path: "/var/lib/split-vpn/cache.db"}
	cfg.Experimental.Debug = &debugOptions{Listen: DebugListen}
	if clashAPISecret != "" {
		cfg.Experimental.ClashAPI = &clashAPI{
			ExternalController: "127.0.0.1:9120",
			Secret:             clashAPISecret,
		}
	}

	// Skip sniffing for match ports, keeping private destinations local.
	const (
		fortniteGamePorts   = "9000:9199"
		fortniteBeaconPorts = "15000:15199"
	)

	match := routeRule{
		SourceIPCIDR: []string{"192.168.2.2/32"},
		Network:      "udp",
		Port:         []uint16{22222},
		PortRange:    []string{fortniteGamePorts, fortniteBeaconPorts},
		Outbound:     game.Tag,
	}
	localMatch := match
	localMatch.IPIsPrivate = boolPtr(true)
	localMatch.Outbound = "direct"
	rules := []routeRule{
		{Inbound: []string{"stun-vless"}, Outbound: "via-vpn"},
		{Inbound: []string{"dns-cold", "dns-warm", "dns-vpn"}, Action: "hijack-dns"},
		{Inbound: []string{"stun-game"}, Outbound: "game-vpn"},
		{Inbound: []string{"probe-direct"}, Outbound: "direct"},
		{Inbound: []string{"probe-vpn"}, Outbound: "via-vpn"},
		localMatch, match,
		{Action: "sniff"},
		{Action: "hijack-dns", Protocol: "dns"},
		{IPIsPrivate: boolPtr(true), Outbound: "direct"},
		{DomainSuffix: domains.Direct, Outbound: "direct"},
		{Network: "tcp", DomainSuffix: domains.VPNTCP, Outbound: "via-vpn"},
		{RuleSet: "antizapret", Outbound: "via-vpn"},
	}
	sets := []localRuleSet{
		{Type: "local", Tag: "antizapret", Format: "binary", Path: "/var/lib/split-vpn/domains.srs"},
		{Type: "local", Tag: "autovpn-route", Format: "source", Path: "/var/lib/split-vpn/autovpn-route.json"},
		{Type: "local", Tag: "autovpn-dns", Format: "source", Path: "/var/lib/split-vpn/autovpn-dns.json"},
	}
	if legacy {
		sets[0].Path = "/var/lib/split-vpn/antizapret.srs"
	} else {
		sets = append(sets, localRuleSet{Type: "local", Tag: "antizapret-ip", Format: "binary", Path: "/var/lib/split-vpn/subnets.srs"})
		rules = append(rules, routeRule{RuleSet: "antizapret-ip", Outbound: "via-vpn"})
	}
	rules = append(rules,
		routeRule{RuleSet: "autovpn-route", Network: "tcp", Port: []uint16{443}, Outbound: "via-vpn"},
		routeRule{RuleSet: "autovpn-route", Network: "udp", Port: []uint16{443}, Outbound: "via-vpn"},
		routeRule{DomainSuffix: domains.VPN, Outbound: "via-vpn"},
	)

	cfg.DNS = dnsSection{
		// Ограничиваем выдачу устаревших адресов при фоновом обновлении.
		Optimistic: optimisticCache{Enabled: true, Timeout: "60s"},
		Strategy:   "ipv4_only",
		Servers: []dnsServer{
			{Type: "https", Tag: "vpn-dns", Server: "1.1.1.1", Detour: "dns-transport"},
			{Type: "udp", Tag: "direct-dns", Server: "77.88.8.8"},
		},
		Rules: []dnsRule{
			{Inbound: []string{"dns-cold"}, Server: "direct-dns", DisableCache: true},
			{Inbound: []string{"dns-warm"}, Server: "direct-dns"},
			{Inbound: []string{"dns-vpn"}, Server: "vpn-dns", DisableCache: true},
			{DomainSuffix: resolveDirect, Server: "direct-dns"},
			{DomainSuffix: domains.Direct, Server: "direct-dns"},
			{RuleSet: "antizapret", Server: "vpn-dns"},
			{RuleSet: "autovpn-dns", Server: "vpn-dns"},
			{DomainSuffix: domains.VPN, Server: "vpn-dns"},
		},
		Final: "direct-dns",
	}
	cfg.Route = routeSection{
		Rules:                 rules,
		RuleSet:               sets,
		Final:                 "direct",
		DefaultDomainResolver: domainResolver{Server: "direct-dns"},
		AutoDetectInterface:   true,
	}

	return json.MarshalIndent(cfg, "", "  ")
}

func buildVlessOutbound(uri string) (vlessOutbound, error) {
	parsed, err := url.Parse(uri)
	if err != nil {
		return vlessOutbound{}, fmt.Errorf("parse vless uri: %w", err)
	}
	query := parsed.Query()

	var user string
	if parsed.User != nil {
		user = parsed.User.Username()
	}
	publicKey := query.Get("pbk")
	if user == "" || publicKey == "" {
		return vlessOutbound{}, fmt.Errorf("vless uri: missing uuid or pbk (fill vpn.vless-uri in secrets)")
	}

	serverPort := uint16(443)
	if rawPort := parsed.Port(); rawPort != "" {
		if _, err := fmt.Sscanf(rawPort, "%d", &serverPort); err != nil || serverPort == 0 {
			return vlessOutbound{}, fmt.Errorf("vless uri: bad port %q", rawPort)
		}
	}

	server := strings.ToLower(parsed.Hostname())
	var alpn *[]string
	if rawALPN := query.Get("alpn"); rawALPN != "" {
		alpn = &[]string{rawALPN}
	}
	reality := reality{Enabled: true, PublicKey: publicKey, ShortID: query.Get("sid")}

	outbound := vlessOutbound{
		Type: "vless", Tag: "via-vpn", Server: server, ServerPort: serverPort,
		UUID: user,
		TLS: tlsOutbound{
			Enabled:    true,
			ServerName: fallback(query.Get("sni"), server),
			ALPN:       alpn,
			UTLS:       uTLS{Enabled: true, Fingerprint: fallback(query.Get("fp"), "chrome")},
			Reality:    reality,
		},
		Flow: query.Get("flow"),
	}
	if query.Get("type") == "grpc" {
		outbound.Transport = &grpcTransport{Type: "grpc", ServiceName: query.Get("serviceName")}
	}
	return outbound, nil
}

func fallback(value, defaultValue string) string {
	if value != "" {
		return value
	}
	return defaultValue
}
