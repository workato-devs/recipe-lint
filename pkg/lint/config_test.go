package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newWKProject creates a temp wk project (a folder containing .wk/wk.toml) and
// returns its root.
func newWKProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".wk", "wk.toml"), "")
	return root
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// levelOf returns the level of the first diagnostic with ruleID, or "" if absent.
func levelOf(diags []LintDiagnostic, ruleID string) string {
	for _, d := range diags {
		if d.RuleID == ruleID {
			return d.Level
		}
	}
	return ""
}

// lintMismatchedRecipe lints the simple_connector fixture under a filename
// that doesn't match its name, so FILENAME_MATCH (default warn) fires. The
// tests below change that rule's level through config to show which config
// was applied.
func lintMismatchedRecipe(t *testing.T, opts LintOptions) []LintDiagnostic {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "fixtures", "simple_connector.recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	if opts.Filename == "" {
		opts.Filename = filepath.Join(t.TempDir(), "other_name.recipe.json")
	}
	diags, err := LintRecipe(data, opts)
	if err != nil {
		t.Fatalf("LintRecipe: %v", err)
	}
	return diags
}

// --- FindProjectRoot ---

func TestFindProjectRoot_FromNestedDir(t *testing.T) {
	root := newWKProject(t)
	nested := filepath.Join(root, "recipes", "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindProjectRoot(nested); got != root {
		t.Errorf("FindProjectRoot(%q) = %q, want %q", nested, got, root)
	}
	if got := FindProjectRoot(root); got != root {
		t.Errorf("FindProjectRoot(root) = %q, want %q", got, root)
	}
}

func TestFindProjectRoot_NoProject(t *testing.T) {
	// A .wk folder without wk.toml is not a project (matches wk).
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".wk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindProjectRoot(dir); got != "" {
		t.Errorf("FindProjectRoot = %q, want \"\"", got)
	}
}

// --- resolveProjectPaths ---

func TestResolveProjectPaths(t *testing.T) {
	tests := []struct {
		name, configPath, projectRoot string
		wantCfg, wantRoot             string
	}{
		{"neither", "", "", "", ""},
		{"discovered", "", "/proj", filepath.Join("/proj", ConfigFileName), "/proj"},
		{"explicit wins", "/other/custom.json", "/proj", "/other/custom.json", "/other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, root := resolveProjectPaths(tt.configPath, tt.projectRoot)
			if cfg != tt.wantCfg || root != tt.wantRoot {
				t.Errorf("got (%q, %q), want (%q, %q)", cfg, root, tt.wantCfg, tt.wantRoot)
			}
		})
	}
}

// --- ShouldIgnoreFile ---

func TestShouldIgnoreFile_RootRelativePattern(t *testing.T) {
	root := t.TempDir()
	cfg := &LintConfig{IgnoreFiles: []string{"legacy/*.recipe.json"}}

	// Absolute paths, as pre-push sends them.
	if !cfg.ShouldIgnoreFile(filepath.Join(root, "legacy", "old.recipe.json"), root) {
		t.Error("expected root-relative pattern to match a file under the project root")
	}
	if cfg.ShouldIgnoreFile(filepath.Join(root, "current", "new.recipe.json"), root) {
		t.Error("pattern should not match a file in another folder")
	}
	// '*' doesn't cross folders.
	if cfg.ShouldIgnoreFile(filepath.Join(root, "legacy", "deep", "old.recipe.json"), root) {
		t.Error("pattern should not match a nested file")
	}
	// Without a project root, the absolute path can't match.
	if cfg.ShouldIgnoreFile(filepath.Join(root, "legacy", "old.recipe.json"), "") {
		t.Error("root-relative pattern should not match without a project root")
	}
}

func TestShouldIgnoreFile_BaseNamePatternStillWorks(t *testing.T) {
	root := t.TempDir()
	cfg := &LintConfig{IgnoreFiles: []string{"*.draft.recipe.json"}}
	if !cfg.ShouldIgnoreFile(filepath.Join(root, "any", "where", "x.draft.recipe.json"), root) {
		t.Error("expected base-name pattern to match")
	}
	if !cfg.ShouldIgnoreFile(filepath.Join(root, "x.draft.recipe.json"), "") {
		t.Error("expected base-name pattern to match without a project root")
	}
}

func TestShouldIgnoreFile_OutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	cfg := &LintConfig{IgnoreFiles: []string{"legacy/*.recipe.json"}}
	if cfg.ShouldIgnoreFile(filepath.Join(outside, "legacy", "old.recipe.json"), root) {
		t.Error("a file outside the project root should not match a root-relative pattern")
	}
}

// --- LintRecipe config discovery (#39) ---

func TestLintRecipe_DiscoversConfigAtProjectRoot(t *testing.T) {
	root := newWKProject(t)
	writeTestFile(t, filepath.Join(root, ConfigFileName), `{"rules": {"FILENAME_MATCH": "error"}}`)

	diags := lintMismatchedRecipe(t, LintOptions{ProjectRoot: root})
	if got := levelOf(diags, "FILENAME_MATCH"); got != LevelError {
		t.Errorf("FILENAME_MATCH level = %q, want %q from discovered config", got, LevelError)
	}
}

func TestLintRecipe_NoProjectRootUsesDefaults(t *testing.T) {
	diags := lintMismatchedRecipe(t, LintOptions{})
	if got := levelOf(diags, "FILENAME_MATCH"); got != LevelWarn {
		t.Errorf("FILENAME_MATCH level = %q, want default %q", got, LevelWarn)
	}
	if hasDiag(diags, "CONFIG_PATH_INVALID") {
		t.Error("no config path was given; CONFIG_PATH_INVALID should not fire")
	}
}

func TestLintRecipe_ProjectRootWithoutConfig(t *testing.T) {
	root := newWKProject(t)
	diags := lintMismatchedRecipe(t, LintOptions{ProjectRoot: root})
	if got := levelOf(diags, "FILENAME_MATCH"); got != LevelWarn {
		t.Errorf("FILENAME_MATCH level = %q, want default %q", got, LevelWarn)
	}
	if hasDiag(diags, "CONFIG_PATH_INVALID") {
		t.Error("a discovered config that doesn't exist is not an error")
	}
}

func TestLintRecipe_ExplicitConfigWinsOverDiscovered(t *testing.T) {
	root := newWKProject(t)
	writeTestFile(t, filepath.Join(root, ConfigFileName), `{"rules": {"FILENAME_MATCH": "error"}}`)
	explicit := filepath.Join(t.TempDir(), "custom.json")
	writeTestFile(t, explicit, `{"rules": {"FILENAME_MATCH": "info"}}`)

	diags := lintMismatchedRecipe(t, LintOptions{ConfigPath: explicit, ProjectRoot: root})
	if got := levelOf(diags, "FILENAME_MATCH"); got != LevelInfo {
		t.Errorf("FILENAME_MATCH level = %q, want %q from explicit config", got, LevelInfo)
	}
}

func TestLintRecipe_MissingExplicitConfigIsReported(t *testing.T) {
	root := newWKProject(t)
	writeTestFile(t, filepath.Join(root, ConfigFileName), `{"rules": {"FILENAME_MATCH": "error"}}`)
	missing := filepath.Join(t.TempDir(), "nope.json")

	diags := lintMismatchedRecipe(t, LintOptions{ConfigPath: missing, ProjectRoot: root})
	if got := levelOf(diags, "CONFIG_PATH_INVALID"); got != LevelWarn {
		t.Errorf("CONFIG_PATH_INVALID level = %q, want %q", got, LevelWarn)
	}
	// The explicit path wins even when it's wrong: no fallback to the
	// discovered config.
	if got := levelOf(diags, "FILENAME_MATCH"); got != LevelWarn {
		t.Errorf("FILENAME_MATCH level = %q, want default %q (no fallback)", got, LevelWarn)
	}
}

func TestLintRecipe_ConfigPathIsDirectory(t *testing.T) {
	diags := lintMismatchedRecipe(t, LintOptions{ConfigPath: t.TempDir()})
	if !hasDiag(diags, "CONFIG_PATH_INVALID") {
		t.Error("expected CONFIG_PATH_INVALID for a directory")
	}
}

func TestLintRecipe_ConfigPathInvalidSurvivesTier0Halt(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	diags, err := LintRecipe([]byte(`{not json`), LintOptions{ConfigPath: missing})
	if err != nil {
		t.Fatal(err)
	}
	if !hasDiag(diags, "CONFIG_PATH_INVALID") {
		t.Error("CONFIG_PATH_INVALID should be reported even when tier 0 halts the pipeline")
	}
}

func TestLintRecipe_DiscoversProjectRules(t *testing.T) {
	root := newWKProject(t)
	writeTestFile(t, filepath.Join(root, ".wklint", "rules", "team.json"), `{
		"version": "0.2.0",
		"rules": [{
			"rule_id": "TEAM_RULE",
			"tier": 1,
			"level": "warn",
			"message": "team rule",
			"scope": "step",
			"where": { "keyword": "trigger" },
			"assert": { "field_exists": { "path": "input.no_such_field" } }
		}]
	}`)

	if hasDiag(lintMismatchedRecipe(t, LintOptions{}), "TEAM_RULE") {
		t.Fatal("TEAM_RULE should not load without a project root")
	}
	if !hasDiag(lintMismatchedRecipe(t, LintOptions{ProjectRoot: root}), "TEAM_RULE") {
		t.Error("expected project rule from .wklint/rules/ to load via the project root")
	}
}

func TestLintRecipe_DiscoversProjectProfiles(t *testing.T) {
	root := newWKProject(t)
	writeTestFile(t, filepath.Join(root, ".wklint", "profiles", "team.json"),
		`{"name": "team", "extends": "standard", "rules": {"FILENAME_MATCH": "off"}}`)
	writeTestFile(t, filepath.Join(root, ConfigFileName), `{"profile": "team"}`)

	diags := lintMismatchedRecipe(t, LintOptions{ProjectRoot: root})
	if hasDiag(diags, "FILENAME_MATCH") {
		t.Error("expected project profile (selected by discovered config) to turn FILENAME_MATCH off")
	}
}

func TestLintRecipe_IgnoreFilesRelativeToDiscoveredRoot(t *testing.T) {
	root := newWKProject(t)
	writeTestFile(t, filepath.Join(root, ConfigFileName), `{"ignore_files": ["legacy/*.recipe.json"]}`)

	diags := lintMismatchedRecipe(t, LintOptions{
		ProjectRoot: root,
		Filename:    filepath.Join(root, "legacy", "old.recipe.json"),
	})
	if len(diags) != 0 {
		t.Errorf("expected ignored file to produce no diagnostics, got %d", len(diags))
	}
}

func TestResolveProjectPaths_DirectoryIsRoot(t *testing.T) {
	dir := t.TempDir()
	if _, root := resolveProjectPaths(dir, ""); root != dir {
		t.Errorf("root = %q, want the folder itself (%q), not its parent", root, dir)
	}
}

// A malformed config is an error, and the message must name the file: since
// #39 it may be a discovered file the user never passed.
func TestLintRecipe_MalformedDiscoveredConfigNamesFile(t *testing.T) {
	root := newWKProject(t)
	cfgPath := filepath.Join(root, ConfigFileName)
	writeTestFile(t, cfgPath, `{"rules": {"FILENAME_MATCH": "error",}}`)

	data, err := os.ReadFile(filepath.Join("testdata", "fixtures", "simple_connector.recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = LintRecipe(data, LintOptions{ProjectRoot: root, Filename: "x.recipe.json"})
	if err == nil {
		t.Fatal("expected an error for a malformed .wklintrc.json")
	}
	if !strings.Contains(err.Error(), cfgPath) {
		t.Errorf("error %q should name the config file %q", err, cfgPath)
	}
}
