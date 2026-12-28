// make-singbox <out> <domains.json> <vless-uri> <clash-api-secret> <state-dir> — рендер конфига sing-box.
package main

import (
	"encoding/json"
	"log/slog"
	"os"

	"homelab/nixos-tools/internal/ruleset"
	"homelab/nixos-tools/internal/singboxconf"
	"homelab/nixos-tools/internal/splitconfig"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if len(os.Args) != 6 {
		slog.Error("usage: make-singbox <out> <domains.json> <vless-uri> <clash-api-secret> <state-dir>")
		os.Exit(1)
	}

	domainsRaw, err := os.ReadFile(os.Args[2])
	if err != nil {
		slog.Error("read domains", "err", err)
		os.Exit(1)
	}
	var domains splitconfig.Domains
	if err := json.Unmarshal(domainsRaw, &domains); err != nil {
		slog.Error("parse domains.json", "err", err)
		os.Exit(1)
	}

	uri, err := os.ReadFile(os.Args[3])
	if err != nil {
		slog.Error("read vless uri", "err", err)
		os.Exit(1)
	}

	secret, err := os.ReadFile(os.Args[4])
	if err != nil {
		slog.Error("read clash api secret", "err", err)
		os.Exit(1)
	}
	stateDir := os.Args[5]

	if err := splitconfig.SeedRuleSets(stateDir); err != nil {
		slog.Error("seed autovpn rule-sets", "err", err)
		os.Exit(1)
	}

	build := singboxconf.Build
	if !ruleset.HasSplit(stateDir) {
		slog.Warn("split lists unavailable, using legacy combined ruleset")
		build = singboxconf.BuildLegacy
	}
	config, err := build(domains, string(uri), string(secret))
	if err != nil {
		slog.Error("build config", "err", err)
		os.Exit(1)
	}
	if err := os.WriteFile(os.Args[1], config, 0o644); err != nil {
		slog.Error("write config", "err", err)
		os.Exit(1)
	}
}
