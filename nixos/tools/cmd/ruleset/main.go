// ruleset refreshes local lists. --bootstrap only downloads on a cold start.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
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
	bootstrap := flag.Bool("bootstrap", false, "ensure usable local lists before sing-box starts")
	flag.Parse()
	if flag.NArg() != 2 {
		slog.Error("usage: ruleset [--bootstrap] <state-dir> <sing-box-bin>")
		os.Exit(1)
	}
	if err := run(flag.Arg(0), flag.Arg(1), *bootstrap); err != nil {
		slog.Error("ruleset", "err", err)
		os.Exit(1)
	}
}

func run(dir, bin string, bootstrap bool) error {
	if bootstrap && ruleset.LocalReady(bin, dir) {
		return nil
	}
	if !bootstrap {
		fresh, err := ruleset.RulesetFresh(filepath.Join(dir, "last-success"), time.Now())
		if err != nil {
			return err
		}
		if fresh && ruleset.HasSplit(dir) {
			slog.Info("rule-set is fresh, skipping")
			return migrateLegacy("/run/split-vpn/config.json")
		}
	}
	domainsAll, community, err := ruleset.FetchLists(context.Background())
	if err != nil {
		return err
	}
	domains := ruleset.ParseDomains(domainsAll)
	subnets := ruleset.ParseSubnets(community)
	if err := ruleset.CompileAndPromote(bin, dir, domains, subnets); err != nil {
		return err
	}
	slog.Info(fmt.Sprintf("antizapret: %d domains, %d subnets", len(domains), len(subnets)))
	if bootstrap {
		return nil
	}
	return migrateLegacy("/run/split-vpn/config.json")
}

// Hot reload replaces list contents, but cannot change paths in the running config.
func migrateLegacy(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var cfg struct {
		Route struct {
			Lists []struct{ Path string } `json:"rule_set"`
		} `json:"route"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	for _, list := range cfg.Route.Lists {
		if list.Path == "/var/lib/split-vpn/antizapret.srs" {
			slog.Info("switching legacy configuration to separate domain and subnet lists")
			cmd := exec.Command("systemctl", "try-restart", "split-vpn.service", "--no-block")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		}
	}
	return nil
}
