// split-autovpn watches sing-box clash_api for stalled direct sites, probes
// them direct-vs-vless and maintains hot-reloaded routing rule-sets.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"homelab/nixos-tools/internal/autovpn"
	"homelab/nixos-tools/internal/splitconfig"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	args := os.Args[1:]
	command := "watch"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}

	switch command {
	case "watch":
		watch(args)
	case "list", "why", "history", "client", "export-state", "check", "forget", "pause", "resume", "rollback":
		control(command, args)
	default:
		fmt.Fprint(os.Stderr, "usage: split-autovpn [watch|list|why|history|client|export-state|"+
			"check|forget|pause|resume|rollback] [flags]\n")
		os.Exit(2)
	}
}

func watch(args []string) {
	flags := flag.NewFlagSet("watch", flag.ExitOnError)
	clashAPI := flags.String("clash-api", "127.0.0.1:9120", "clash_api external_controller address")
	secretFile := flags.String("clash-api-secret-file", "", "file with clash_api bearer secret")
	probeDirect := flags.String("probe-direct", "127.0.0.1:2081", "pinned direct inbound")
	probeVLESS := flags.String("probe-vless", "127.0.0.1:2082", "pinned vless inbound")
	vpnResolver := flags.String("vpn-resolver", "127.0.0.1:15355", "dns-vpn resolver for comparison")
	directDNS := flags.String("direct-dns", "77.88.8.8:53", "direct resolver")
	statePath := flags.String("state", "/var/lib/split-autovpn/state.json", "legacy JSON for first import")
	database := flags.String("db", "", "SQLite path (default autovpn.db beside --state)")
	rulesDir := flags.String("rules-dir", "/var/lib/split-vpn", "directory holding autovpn-*.json rule-sets")
	observe := flags.Bool("observe", true, "record candidates and probes without writing rules")
	metricsAddr := flags.String("metrics", "127.0.0.1:9118", "metrics listen address")
	socketPath := flags.String("socket", "/run/split-autovpn/control.sock", "control socket path")
	domainsFile := flags.String("domains-file", "", "domains.json whose lists are excluded from auto-routing")
	forbidden := flags.String("forbidden-ip", "", "comma-separated extra addresses never probed")
	poll := flags.Duration("poll", time.Second, "clash_api poll interval")
	_ = flags.Parse(args)

	secret := ""
	if *secretFile != "" {
		raw, err := os.ReadFile(*secretFile)
		if err != nil {
			slog.Error("read clash api secret", "err", err)
			os.Exit(1)
		}
		secret = strings.TrimSpace(string(raw))
	}

	var manualDirect, manualVPN []string
	if *domainsFile != "" {
		raw, err := os.ReadFile(*domainsFile)
		if err != nil {
			slog.Error("read domains file", "err", err)
			os.Exit(1)
		}
		var domains splitconfig.Domains
		if err := json.Unmarshal(raw, &domains); err != nil {
			slog.Error("parse domains file", "err", err)
			os.Exit(1)
		}
		manualDirect = append(append(slices.Clone(domains.Direct), domains.ResolveDirect...), domains.VPN...)
		manualVPN = domains.VPNTCP
	}

	forbiddenAddrs := parseAddrs(*forbidden)
	probeCfg := autovpn.DefaultProbeConfig()
	probeCfg.Resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return autovpn.Resolve(ctx, *directDNS, host)
	}
	probeCfg.ForbiddenIPs = forbiddenAddrs
	cfg := autovpn.Config{
		ClashAPIAddr:        *clashAPI,
		ClashAPISecret:      secret,
		PollInterval:        *poll,
		ProbeDirectAddr:     *probeDirect,
		ProbeVLESSAddr:      *probeVLESS,
		VPNResolverAddr:     *vpnResolver,
		DirectDNS:           *directDNS,
		StatePath:           *statePath,
		DatabasePath:        *database,
		RuleSetDir:          *rulesDir,
		Observe:             *observe,
		ManualDirect:        manualDirect,
		ManualVPN:           manualVPN,
		ForbiddenIPs:        forbiddenAddrs,
		Detector:            autovpn.DefaultDetectorConfig(),
		Policy:              autovpn.DefaultPolicyConfig(),
		Probe:               probeCfg,
		MaxConcurrentProbes: 4,
		ProbeRate:           time.Second,
		RecheckInterval:     10 * time.Minute,
		RecheckBatch:        4,
		MetricsAddr:         *metricsAddr,
		ControlSocketPath:   *socketPath,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	service, err := autovpn.NewService(ctx, cfg, slog.Default())
	if err != nil {
		slog.Error("create service", "err", err)
		os.Exit(1)
	}
	slog.Info("split-autovpn started", "observe", *observe, "clash_api", *clashAPI)
	if err := service.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("service stopped", "err", err)
		os.Exit(1)
	}
}

func control(command string, args []string) {
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	socketPath := flags.String("socket", "/run/split-autovpn/control.sock", "control socket path")
	legacy := flags.String("state", "/var/lib/split-autovpn/state.json", "legacy state for list and why before migration")
	database := flags.String("db", "", "SQLite path (default autovpn.db beside --state)")
	_ = flags.Parse(args)
	name := flags.Arg(0)
	switch command {
	case "list", "why", "history", "client", "export-state":
		path := autovpn.DatabasePath(*database, *legacy)
		if err := inspect(command, path, *legacy, name); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	request := autovpn.ControlRequest{Cmd: command, Name: name}
	conn, err := net.Dial("unix", *socketPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "control socket: %v (is the daemon running?)\n", err)
		os.Exit(1)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		fmt.Fprintf(os.Stderr, "send request: %v\n", err)
		os.Exit(1)
	}
	var buffer bytes.Buffer
	if _, err := readFull(conn, &buffer); err != nil {
		fmt.Fprintf(os.Stderr, "read response: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(buffer.String())
	var response autovpn.ControlResponse
	if err := json.Unmarshal(buffer.Bytes(), &response); err != nil {
		os.Exit(1)
	}
	if !response.Ok {
		os.Exit(1)
	}
}

func readFull(conn net.Conn, buffer *bytes.Buffer) (int64, error) {
	chunk := make([]byte, 4096)
	var total int64
	for {
		n, err := conn.Read(chunk)
		total += int64(n)
		buffer.Write(chunk[:n])
		if err != nil || (n > 0 && bytes.ContainsRune(chunk[:n], '\n')) {
			return total, err
		}
	}
}

func inspect(command, path, legacy, name string) error {
	output := json.NewEncoder(os.Stdout)
	output.SetIndent("", "  ")
	switch command {
	case "history", "client":
		host, client := name, ""
		if command == "client" {
			if name == "" {
				return fmt.Errorf("client requires an IP address")
			}
			host, client = "", name
		}
		events, err := autovpn.ReadHistory(context.Background(), path, host, client)
		if err != nil {
			return err
		}
		return output.Encode(events)
	}
	var state *autovpn.StateFile
	var err error
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) && command != "export-state" {
		state, err = autovpn.LoadState(legacy)
	} else {
		state, err = autovpn.ReadDatabase(context.Background(), path)
	}
	if err != nil {
		return err
	}
	switch command {
	case "list":
		return output.Encode(state.Domains)
	case "why":
		domain, ok := state.Domains[name]
		if !ok {
			return fmt.Errorf("unknown domain %s", name)
		}
		return output.Encode(domain)
	case "export-state":
		if name == "" || name == path {
			return fmt.Errorf("export-state requires a new JSON path")
		}
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return fmt.Errorf("refusing to overwrite %s", name)
		}
		return state.Save(name)
	}
	return fmt.Errorf("unknown command %s", command)
}

func splitList(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseAddrs(raw string) []netip.Addr {
	var out []netip.Addr
	for _, part := range splitList(raw) {
		if addr, err := netip.ParseAddr(part); err == nil {
			out = append(out, addr)
		}
	}
	return out
}
