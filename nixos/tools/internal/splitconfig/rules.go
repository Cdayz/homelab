package splitconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// WriteRuleSets renders the two sing-box source rule-sets holding the active
// domains and swaps them in atomically; identical content is left alone so
// sing-box sees no file change and no reload.
func WriteRuleSets(dir string, domains []string) (changed bool, err error) {
	content, err := renderRuleSet(domains)
	if err != nil {
		return false, err
	}
	routeChanged, err := writeFileAtomic(filepath.Join(dir, "autovpn-route.json"), content)
	if err != nil {
		return false, err
	}
	dnsChanged, err := writeFileAtomic(filepath.Join(dir, "autovpn-dns.json"), content)
	if err != nil {
		return false, err
	}
	return routeChanged || dnsChanged, nil
}

// SeedRuleSets creates missing empty rule-set files; existing files with
// active rules are never touched.
func SeedRuleSets(dir string) error {
	content, err := renderRuleSet(nil)
	if err != nil {
		return err
	}
	for _, name := range []string{"autovpn-route.json", "autovpn-dns.json"} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", path, err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return fmt.Errorf("seed %s: %w", path, err)
		}
	}
	return nil
}

func renderRuleSet(domains []string) ([]byte, error) {
	ruleSet := struct {
		Version int   `json:"version"`
		Rules   []any `json:"rules"`
	}{Version: 3, Rules: []any{}}
	if len(domains) > 0 {
		ruleSet.Rules = []any{struct {
			Domain []string `json:"domain"`
		}{Domain: domains}}
	}
	content, err := json.Marshal(ruleSet)
	if err != nil {
		return nil, fmt.Errorf("encode rule-set: %w", err)
	}
	return content, nil
}

func writeFileAtomic(path string, content []byte) (bool, error) {
	if current, err := os.ReadFile(path); err == nil && string(current) == string(content) {
		return false, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".autovpn-*")
	if err != nil {
		return false, fmt.Errorf("create temp %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return false, fmt.Errorf("write temp %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return false, fmt.Errorf("close temp %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return false, fmt.Errorf("rename %s: %w", path, err)
	}
	return true, nil
}
