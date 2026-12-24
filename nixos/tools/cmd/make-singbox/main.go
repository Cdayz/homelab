// make-singbox <out> <domains.json> <vless-uri> — рендер конфига sing-box.
package main

import (
	"encoding/json"
	"log/slog"
	"os"

	"homelab/nixos-tools/internal/singboxconf"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if len(os.Args) != 4 {
		slog.Error("usage: make-singbox <out> <domains.json> <vless-uri>")
		os.Exit(1)
	}

	domainsRaw, err := os.ReadFile(os.Args[2])
	if err != nil {
		slog.Error("read domains", "err", err)
		os.Exit(1)
	}
	var domains singboxconf.Domains
	if err := json.Unmarshal(domainsRaw, &domains); err != nil {
		slog.Error("parse domains.json", "err", err)
		os.Exit(1)
	}

	uri, err := os.ReadFile(os.Args[3])
	if err != nil {
		slog.Error("read vless uri", "err", err)
		os.Exit(1)
	}

	build := singboxconf.Build
	for _, name := range []string{"domains.srs", "subnets.srs"} {
		if _, err := os.Stat("/var/lib/split-vpn/" + name); os.IsNotExist(err) {
			slog.Warn("split lists unavailable, using legacy combined ruleset")
			build = singboxconf.BuildLegacy
			break
		}
	}
	config, err := build(domains, string(uri))
	if err != nil {
		slog.Error("build config", "err", err)
		os.Exit(1)
	}
	if err := os.WriteFile(os.Args[1], config, 0o644); err != nil {
		slog.Error("write config", "err", err)
		os.Exit(1)
	}
}
