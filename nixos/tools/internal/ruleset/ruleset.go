// Package ruleset собирает antizapret rule-set: список живых источников,
// нормализация доменов и подсетей, сборка source-json для sing-box.
package ruleset

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// FreshWindow перекрывает дневной таймер с запасом на задержки источника.
const FreshWindow = 19 * time.Hour

type List struct {
	Name    string
	URL     string
	Timeout time.Duration
}

func Lists() []List {
	return []List{
		{Name: "domains", URL: "https://antifilter.download/list/domains.lst", Timeout: 10 * time.Minute},
		{Name: "community", URL: "https://community.antifilter.download/list/community.lst", Timeout: 2 * time.Minute},
		{Name: "refilter", URL: "https://raw.githubusercontent.com/1andrevich/Re-filter-lists/main/domains_all.lst", Timeout: 2 * time.Minute},
	}
}

// RulesetFresh сообщает, менять ли rule-set: отсутствующий файл и файл
// старше FreshWindow требуют обновления.
func RulesetFresh(srsPath string, now time.Time) (bool, error) {
	info, err := os.Stat(srsPath)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", srsPath, err)
	}
	return now.Sub(info.ModTime()) < FreshWindow, nil
}

// FetchLists качает все списки параллельно; любая ошибка отменяет остальные.
func FetchLists(ctx context.Context) (domainsAll, community []byte, err error) {
	lists := Lists()
	results := make([][]byte, len(lists))
	group, ctx := errgroup.WithContext(ctx)
	for i, list := range lists {
		group.Go(func() error {
			body, err := fetchList(ctx, list)
			if err != nil {
				return fmt.Errorf("fetch %s: %w", list.Name, err)
			}
			results[i] = body
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, nil, err
	}
	domainsAll = append(append([]byte{}, results[0]...), results[2]...)
	return domainsAll, results[1], nil
}

func fetchList(ctx context.Context, list List) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, list.Timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, list.URL, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", list.URL, response.StatusCode)
	}
	var body bytes.Buffer
	if _, err := body.ReadFrom(response.Body); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

var domainRegexp = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// ParseDomains нормализует строки списков: кавычки, регистр, ведущие
// wildcard-метки; невалидные домены отбрасываются, результат уникален и
// отсортирован.
func ParseDomains(raw []byte) []string {
	seen := make(map[string]struct{})
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		value := strings.ToLower(strings.Trim(strings.Trim(scanner.Text(), `"`), "*."))
		if domainRegexp.MatchString(value) {
			seen[value] = struct{}{}
		}
	}
	domains := make([]string, 0, len(seen))
	for domain := range seen {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	return domains
}

// ParseSubnets приводит подсети к каноническому виду; строки без маски
// считаются одиночным адресом, невалидные отбрасываются.
func ParseSubnets(raw []byte) []string {
	seen := make(map[string]struct{})
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.Trim(strings.TrimSpace(scanner.Text()), `"`)
		if line == "" {
			continue
		}
		if !strings.Contains(line, "/") {
			if strings.Contains(line, ":") {
				line += "/128"
			} else {
				line += "/32"
			}
		}
		_, network, err := net.ParseCIDR(line)
		if err != nil {
			continue
		}
		seen[network.String()] = struct{}{}
	}
	subnets := make([]string, 0, len(seen))
	for subnet := range seen {
		subnets = append(subnets, subnet)
	}
	sort.Strings(subnets)
	return subnets
}

type sourceRuleset struct {
	Version int              `json:"version"`
	Rules   []map[string]any `json:"rules"`
}

// BuildRulesetJSON рендерит source-json для `sing-box rule-set compile`.
func BuildRulesetJSON(domains, subnets []string) []byte {
	var rules []map[string]any
	if len(domains) > 0 {
		rules = append(rules, map[string]any{"domain_suffix": domains})
	}
	if len(subnets) > 0 {
		rules = append(rules, map[string]any{"ip_cidr": subnets})
	}
	encoded, err := json.Marshal(sourceRuleset{Version: 3, Rules: rules})
	if err != nil {
		return []byte(`{"version":3,"rules":[]}`)
	}
	return encoded
}

// CompileAndPromote keeps the combined file for older NixOS generations.
// Compile everything before replacing any working file. The combined file
// is the freshness marker, so publish it last.
func CompileAndPromote(singBoxBin, stateDir string, domains, subnets []string) error {
	if len(domains) == 0 || len(subnets) == 0 {
		return fmt.Errorf("refusing empty domain or subnet list")
	}
	staging, err := os.MkdirTemp(stateDir, "ruleset-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	files := []struct {
		name             string
		domains, subnets []string
	}{
		{"domains.srs", domains, nil},
		{"subnets.srs", nil, subnets},
		{"antizapret.srs", domains, subnets},
	}
	for _, file := range files {
		cmd := exec.Command(singBoxBin, "rule-set", "compile", "stdin", "-o", filepath.Join(staging, file.name))
		cmd.Stdin = bytes.NewReader(BuildRulesetJSON(file.domains, file.subnets))
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("compile %s: %w: %s", file.name, err, out)
		}
	}
	for _, file := range files {
		if err := os.Rename(filepath.Join(staging, file.name), filepath.Join(stateDir, file.name)); err != nil {
			return fmt.Errorf("promote %s: %w", file.name, err)
		}
	}
	return nil
}
