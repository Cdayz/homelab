// secrets encrypt|decrypt — синхронизация *.raw.yaml и sops-шифрованных
// *.yaml по всем secrets-каталогам репы. Корень ищется по .sops.yaml.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	goYaml "go.yaml.in/yaml/v3"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if len(os.Args) != 2 || (os.Args[1] != "encrypt" && os.Args[1] != "decrypt") {
		slog.Error("usage: secrets encrypt|decrypt")
		os.Exit(1)
	}
	root, err := findRepoRoot()
	if err != nil {
		slog.Error("find repo root", "err", err)
		os.Exit(1)
	}
	dirs, err := findSecretDirs(root)
	if err != nil {
		slog.Error("find secret dirs", "err", err)
		os.Exit(1)
	}
	for _, dir := range dirs {
		if os.Args[1] == "encrypt" {
			if err := encryptDir(dir); err != nil {
				slog.Error("encrypt", "dir", dir, "err", err)
				os.Exit(1)
			}
			continue
		}
		if err := decryptDir(dir); err != nil {
			slog.Error("decrypt", "dir", dir, "err", err)
			os.Exit(1)
		}
	}
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".sops.yaml")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%s: no .sops.yaml above, not a repo root", dir)
		}
		dir = parent
	}
}

// findSecretDirs собирает каталоги с секретами; служебные каталоги
// (.git, .venv, vendor) не обходим.
func findSecretDirs(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		switch entry.Name() {
		case "secrets":
			dirs = append(dirs, path)
			return filepath.SkipDir
		case ".git", ".venv", "vendor":
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", root, err)
	}
	sort.Strings(dirs)
	return dirs, nil
}

func encryptDir(dir string) error {
	rawFiles, err := dirEntries(dir, true)
	if err != nil {
		return err
	}
	for _, raw := range rawFiles {
		encrypted := strings.TrimSuffix(raw, ".raw.yaml") + ".yaml"
		rawContent, err := os.ReadFile(raw)
		if err != nil {
			return fmt.Errorf("read %s: %w", raw, err)
		}
		if _, err := os.ReadFile(encrypted); err == nil {
			plain, err := sops("decrypt", encrypted)
			if err != nil {
				return fmt.Errorf("decrypt %s: %w", encrypted, err)
			}
			if sameYAML(plain, string(rawContent)) {
				continue
			}
		}
		slog.Info("encrypting", "raw", raw, "encrypted", encrypted)
		out, err := sops("encrypt", "--input-type", "yaml", "--output-type", "yaml", raw)
		if err != nil {
			return fmt.Errorf("encrypt %s: %w", raw, err)
		}
		if err := os.WriteFile(encrypted, []byte(out), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", encrypted, err)
		}
	}
	return nil
}

func decryptDir(dir string) error {
	encryptedFiles, err := dirEntries(dir, false)
	if err != nil {
		return err
	}
	for _, encrypted := range encryptedFiles {
		raw := strings.TrimSuffix(encrypted, ".yaml") + ".raw.yaml"
		plain, err := sops("decrypt", encrypted)
		if err != nil {
			return fmt.Errorf("decrypt %s: %w", encrypted, err)
		}
		if rawContent, err := os.ReadFile(raw); err == nil && sameYAML(string(rawContent), plain) {
			continue
		}
		slog.Info("decrypting", "encrypted", encrypted, "raw", raw)
		if err := os.WriteFile(raw, []byte(plain), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", raw, err)
		}
	}
	return nil
}

// sameYAML reports whether two YAML documents carry the same data regardless
// of formatting, so unchanged secrets skip re-encryption: sops canonicalizes
// YAML on decrypt, and a text comparison against the hand-written raw file
// never matches, churning the ciphertext on every run.
func sameYAML(a, b string) bool {
	var left, right any
	if err := goYaml.Unmarshal([]byte(a), &left); err != nil {
		return false
	}
	if err := goYaml.Unmarshal([]byte(b), &right); err != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}

// dirEntries — отсортированные файлы каталога: либо только raw-версии,
// либо все yaml кроме raw.
func dirEntries(dir string, onlyRaw bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		isRaw := strings.HasSuffix(entry.Name(), ".raw.yaml")
		if onlyRaw && isRaw {
			out = append(out, filepath.Join(dir, entry.Name()))
			continue
		}
		if !onlyRaw && strings.HasSuffix(entry.Name(), ".yaml") && !isRaw {
			out = append(out, filepath.Join(dir, entry.Name()))
		}
	}
	return out, nil
}

func sops(args ...string) (string, error) {
	out, err := exec.Command("sops", args...).Output()
	if err != nil {
		stderr := ""
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr = strings.TrimSpace(string(exitErr.Stderr))
		}
		return "", fmt.Errorf("sops %s: %w: %s", strings.Join(args, " "), err, stderr)
	}
	return string(out), nil
}
