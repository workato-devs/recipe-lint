package lint

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ConfigFileName is the project-level lint config file. It lives at the
// project root (the folder that contains .wk/).
const ConfigFileName = ".wklintrc.json"

// LintConfig holds user-level lint configuration loaded from .wklintrc.json.
type LintConfig struct {
	Version     string            `json:"version"`
	Profile     string            `json:"profile,omitempty"`
	Rules       map[string]string `json:"rules"`
	IgnoreFiles []string          `json:"ignore_files"`
}

// FindProjectRoot walks up from startDir to the first directory containing
// .wk/wk.toml and returns that directory (the parent of .wk/, not .wk/
// itself). It mirrors wk's own FindProjectRoot (wk ADR-005 Decision 5), so
// the plugin sees the same project wk does. Returns "" if there is none.
func FindProjectRoot(startDir string) string {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".wk", "wk.toml")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// resolveProjectPaths picks the config file and project root for a run. The
// plugin owns this discovery; the host sends at most a project root (#39,
// ADR-0001). An explicit config path wins and its folder is the project root;
// if the path is itself a folder, that folder is the root. Otherwise the config
// is <projectRoot>/.wklintrc.json, which may not exist. With neither, there is
// no config and no project root.
func resolveProjectPaths(configPath, projectRoot string) (cfgPath, root string) {
	if configPath != "" {
		if info, err := os.Stat(configPath); err == nil && info.IsDir() {
			return configPath, configPath
		}
		return configPath, filepath.Dir(configPath)
	}
	if projectRoot != "" {
		return filepath.Join(projectRoot, ConfigFileName), projectRoot
	}
	return "", ""
}

// LoadConfig reads a .wklintrc.json config file. If path is empty or the file
// does not exist, it returns nil, nil (no error). Errors name the file: since
// #39 the config is discovered, so users can hit errors for a file they never
// passed on the command line.
func LoadConfig(path string) (*LintConfig, error) {
	if path == "" {
		return nil, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading config %s: %w", path, err)
	}

	var cfg LintConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config %s is not valid JSON: %w", path, err)
	}
	return &cfg, nil
}

// EffectiveSeverity returns the configured severity for a rule, or the default
// if the rule is not explicitly configured. A value of "off" means suppress.
func (c *LintConfig) EffectiveSeverity(ruleID, defaultLevel string) string {
	if c == nil || c.Rules == nil {
		return defaultLevel
	}
	if level, ok := c.Rules[ruleID]; ok {
		return level
	}
	return defaultLevel
}

// ShouldIgnoreFile checks whether the given filename matches any of the
// configured ignore glob patterns. A pattern matches the file's base name, the
// filename as given, or (when projectRoot is set) the path relative to the
// project root, written with forward slashes on every platform.
func (c *LintConfig) ShouldIgnoreFile(filename, projectRoot string) bool {
	if c == nil {
		return false
	}
	base := filepath.Base(filename)
	rel := relToRoot(filename, projectRoot)
	for _, pattern := range c.IgnoreFiles {
		if matched, err := filepath.Match(pattern, base); err == nil && matched {
			return true
		}
		// Also try matching against the full path
		if matched, err := filepath.Match(pattern, filename); err == nil && matched {
			return true
		}
		if rel != "" {
			if matched, err := path.Match(filepath.ToSlash(pattern), rel); err == nil && matched {
				return true
			}
		}
	}
	return false
}

// relToRoot returns filename relative to projectRoot with forward slashes, or
// "" if either is unset or the file is outside the root.
func relToRoot(filename, projectRoot string) string {
	if projectRoot == "" {
		return ""
	}
	absFile, err := filepath.Abs(filename)
	if err != nil {
		return ""
	}
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(absRoot, absFile)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}
