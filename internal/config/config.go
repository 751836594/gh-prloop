package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/i18n"
)

const (
	configFileName    = "config.json"
	maxConfigFileSize = 1 << 20 // 1 MiB
)

// Config holds optional persistent user defaults loaded from config.json.
type Config struct {
	IgnoreBots        []string      `json:"ignoreBots,omitempty"`
	IgnoreRepos       []string      `json:"ignoreRepos,omitempty"`
	ExcludeDrafts     bool          `json:"excludeDrafts,omitempty"`
	MaxDiffLines      *int          `json:"maxDiffLines,omitempty"`
	CacheTTL          string        `json:"cacheTTL,omitempty"`
	Lang              string        `json:"lang,omitempty"`
	DefaultPlatform   string        `json:"defaultPlatform,omitempty"`
	GitLabHost        string        `json:"gitlabHost,omitempty"`
	GitLabRemoteHosts []string      `json:"gitlabRemoteHosts,omitempty"`
	CacheTTLDuration  time.Duration `json:"-"`
}

// LoadConfig reads user configuration from dir/config.json. Missing files return a zero Config.
func LoadConfig(dir string) (Config, error) {
	if strings.TrimSpace(dir) == "" {
		return Config{}, nil
	}
	f, err := os.Open(filepath.Join(dir, configFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, fmt.Errorf("open config file: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxConfigFileSize+1))
	if err != nil {
		return Config{}, fmt.Errorf("read config file: %w", err)
	}
	if len(data) > maxConfigFileSize {
		return Config{}, fmt.Errorf("config file exceeds %d bytes", maxConfigFileSize)
	}
	if strings.TrimSpace(string(data)) == "" {
		return Config{}, nil
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config file: %w", err)
	}
	return normalizeAndValidateConfig(cfg)
}

// SaveConfig validates and atomically writes user configuration to dir/config.json with 0600 permissions.
func SaveConfig(dir string, cfg Config) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("empty config directory")
	}
	norm, err := normalizeAndValidateConfig(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	encoded, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	encoded = append(encoded, '\n')
	return writeFileAtomic(filepath.Join(dir, configFileName), encoded)
}

// CheckInboxCache reports read and parse errors for the entire cache store.
func CheckInboxCache(dir string) error {
	_, err := readInboxCacheFile(dir)
	return err
}

// CheckSnapshotStore reports read and parse errors for the entire snapshot store.
func CheckSnapshotStore(dir string) error {
	_, err := readSnapshotStore(dir)
	return err
}

func normalizeAndValidateConfig(cfg Config) (Config, error) {
	if cfg.MaxDiffLines != nil && *cfg.MaxDiffLines < 0 {
		return Config{}, errors.New("config maxDiffLines must be >= 0")
	}
	if rawTTL := strings.TrimSpace(cfg.CacheTTL); rawTTL != "" {
		d, err := time.ParseDuration(rawTTL)
		if err != nil {
			return Config{}, fmt.Errorf("parse config cacheTTL %q: %w", rawTTL, err)
		}
		if d < 0 {
			return Config{}, errors.New("config cacheTTL must be >= 0")
		}
		cfg.CacheTTL = rawTTL
		cfg.CacheTTLDuration = d
	} else {
		cfg.CacheTTL = ""
		cfg.CacheTTLDuration = 0
	}
	if rawLang := strings.TrimSpace(cfg.Lang); rawLang != "" {
		norm, err := i18n.NormalizeLang(rawLang)
		if err != nil {
			return Config{}, fmt.Errorf("parse config lang: %w", err)
		}
		cfg.Lang = string(norm)
	} else {
		cfg.Lang = ""
	}
	cfg.IgnoreBots = cleanStringList(cfg.IgnoreBots)
	cfg.IgnoreRepos = cleanStringList(cfg.IgnoreRepos)
	cfg.DefaultPlatform = strings.TrimSpace(cfg.DefaultPlatform)
	cfg.GitLabHost = strings.TrimSpace(cfg.GitLabHost)
	cfg.GitLabRemoteHosts = cleanStringList(cfg.GitLabRemoteHosts)
	return cfg, nil
}

func cleanStringList(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		s := strings.TrimSpace(entry)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	return out
}
