// ruleset <state-dir> <sing-box-bin> — обновляет antizapret rule-set:
// свежесть, fetch списков, компиляция, атомарная подмена, рестарт split-vpn.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"homelab/nixos-tools/internal/ruleset"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if len(os.Args) != 3 {
		slog.Error("usage: ruleset <state-dir> <sing-box-bin>")
		os.Exit(1)
	}
	stateDir, singBoxBin := os.Args[1], os.Args[2]
	srsPath := filepath.Join(stateDir, "antizapret.srs")

	fresh, err := ruleset.RulesetFresh(srsPath, time.Now())
	if err != nil {
		slog.Error("check ruleset freshness", "err", err)
		os.Exit(1)
	}
	_, domainsErr := os.Stat(filepath.Join(stateDir, "domains.srs"))
	_, subnetsErr := os.Stat(filepath.Join(stateDir, "subnets.srs"))
	if fresh && domainsErr == nil && subnetsErr == nil {
		slog.Info("rule-set is fresh, skipping")
		return
	}

	domainsAll, community, err := ruleset.FetchLists(context.Background())
	if err != nil {
		slog.Error("fetch lists", "err", err)
		os.Exit(1)
	}
	domains := ruleset.ParseDomains(domainsAll)
	subnets := ruleset.ParseSubnets(community)

	if err := ruleset.CompileAndPromote(singBoxBin, stateDir, domains, subnets); err != nil {
		slog.Error("compile and promote", "err", err)
		os.Exit(1)
	}
	slog.Info(fmt.Sprintf("antizapret: %d domains, %d subnets", len(domains), len(subnets)))

	restart := exec.Command("systemctl", "try-restart", "split-vpn.service", "--no-block")
	restart.Stdout, restart.Stderr = os.Stdout, os.Stderr
	if err := restart.Run(); err != nil {
		slog.Error("try-restart split-vpn", "err", err)
		os.Exit(1)
	}
}
