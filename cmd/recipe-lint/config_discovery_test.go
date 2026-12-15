package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// setupProject creates a temp wk project containing a recipe whose filename
// doesn't match its name, so FILENAME_MATCH (default warn) fires. Returns the
// project root and the recipe path.
func setupProject(t *testing.T) (root, recipePath string) {
	t.Helper()
	root = t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, ".wk", "wk.toml"), "")
	data, err := os.ReadFile(filepath.Join(testdataDir(t), "fixtures", "simple_connector.recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	recipePath = filepath.Join(root, "recipes", "other_name.recipe.json")
	write(recipePath, string(data))
	// Raising FILENAME_MATCH to error makes the discovered config visible as a
	// failed push.
	write(filepath.Join(root, ".wklintrc.json"), `{"rules": {"FILENAME_MATCH": "error"}}`)
	return root, recipePath
}

func runPrePush(t *testing.T, params prePushParams) prePushResult {
	t.Helper()
	raw, _ := json.Marshal(params)
	resp := handleRequest(RPCRequest{JSONRPC: "2.0", ID: float64(1), Method: "lint.pre_push", Params: raw})
	if resp.Error != nil {
		t.Fatalf("unexpected error: %s", resp.Error.Message)
	}
	b, _ := json.Marshal(resp.Result)
	var result prePushResult
	if err := json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func prePushSeverity(result prePushResult, rule string) string {
	for _, d := range result.Diagnostics {
		if d.Rule == rule {
			return d.Severity
		}
	}
	return ""
}

// wk sends project_root and relative file paths; the hook must apply the
// project's .wklintrc.json (#39).
func TestPrePush_AppliesDiscoveredConfig(t *testing.T) {
	root, _ := setupProject(t)

	result := runPrePush(t, prePushParams{
		ProjectRoot: root,
		Files:       []hookFile{{Path: filepath.Join("recipes", "other_name.recipe.json"), Status: "modified"}},
	})
	if got := prePushSeverity(result, "FILENAME_MATCH"); got != "error" {
		t.Errorf("FILENAME_MATCH severity = %q, want error from discovered .wklintrc.json", got)
	}
	if result.Passed {
		t.Error("expected push to be blocked by the config-escalated rule")
	}
}

func TestPrePush_NoConfigInProject(t *testing.T) {
	root, _ := setupProject(t)
	if err := os.Remove(filepath.Join(root, ".wklintrc.json")); err != nil {
		t.Fatal(err)
	}

	result := runPrePush(t, prePushParams{
		ProjectRoot: root,
		Files:       []hookFile{{Path: filepath.Join("recipes", "other_name.recipe.json"), Status: "modified"}},
	})
	if got := prePushSeverity(result, "FILENAME_MATCH"); got != "warn" {
		t.Errorf("FILENAME_MATCH severity = %q, want default warn", got)
	}
}

// chdir switches the working directory for one test. Go 1.23 has no t.Chdir,
// so these tests must not run in parallel.
func chdir(t *testing.T, dir string) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
}

// lint.run gets no project root from wk; it walks up from the working
// directory, which the plugin inherits from wk.
func TestLintRun_DiscoversConfigFromWorkingDir(t *testing.T) {
	root, recipePath := setupProject(t)
	chdir(t, filepath.Join(root, "recipes"))

	raw, _ := json.Marshal(lintRunParams{Files: []string{recipePath}})
	resp := handleRequest(RPCRequest{JSONRPC: "2.0", ID: float64(1), Method: "lint.run", Params: raw})
	if resp.Error != nil {
		t.Fatalf("unexpected error: %s", resp.Error.Message)
	}
	b, _ := json.Marshal(resp.Result)
	var result lintRunResult
	if err := json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range result.Files {
		for _, d := range f.Diagnostics {
			if d.RuleID == "FILENAME_MATCH" {
				found = true
				if d.Level != "error" {
					t.Errorf("FILENAME_MATCH level = %q, want error from discovered config", d.Level)
				}
			}
		}
	}
	if !found {
		t.Fatal("expected a FILENAME_MATCH diagnostic")
	}
}

func TestLintRun_MissingConfigPathReported(t *testing.T) {
	_, recipePath := setupProject(t)
	missing := filepath.Join(t.TempDir(), "nope.json")

	raw, _ := json.Marshal(lintRunParams{Files: []string{recipePath}, ConfigPath: missing})
	resp := handleRequest(RPCRequest{JSONRPC: "2.0", ID: float64(1), Method: "lint.run", Params: raw})
	if resp.Error != nil {
		t.Fatalf("unexpected error: %s", resp.Error.Message)
	}
	b, _ := json.Marshal(resp.Result)
	var result lintRunResult
	if err := json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Files {
		for _, d := range f.Diagnostics {
			if d.RuleID == "CONFIG_PATH_INVALID" {
				return
			}
		}
	}
	t.Error("expected CONFIG_PATH_INVALID for a --config-path that doesn't exist")
}

func lintRunDiags(t *testing.T, params lintRunParams) map[string]string {
	t.Helper()
	raw, _ := json.Marshal(params)
	resp := handleRequest(RPCRequest{JSONRPC: "2.0", ID: float64(1), Method: "lint.run", Params: raw})
	if resp.Error != nil {
		t.Fatalf("unexpected error: %s", resp.Error.Message)
	}
	b, _ := json.Marshal(resp.Result)
	var result lintRunResult
	if err := json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	levels := map[string]string{}
	for _, f := range result.Files {
		for _, d := range f.Diagnostics {
			levels[d.RuleID] = d.Level
		}
	}
	return levels
}

func TestLintRun_ExplicitConfigPathWinsOverDiscovered(t *testing.T) {
	root, recipePath := setupProject(t)
	chdir(t, root)
	explicit := filepath.Join(t.TempDir(), "custom.json")
	if err := os.WriteFile(explicit, []byte(`{"rules": {"FILENAME_MATCH": "info"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	levels := lintRunDiags(t, lintRunParams{Files: []string{recipePath}, ConfigPath: explicit})
	if got := levels["FILENAME_MATCH"]; got != "info" {
		t.Errorf("FILENAME_MATCH level = %q, want info from --config-path", got)
	}
}

func TestLintRun_OutsideProjectUsesDefaults(t *testing.T) {
	_, recipePath := setupProject(t)
	chdir(t, t.TempDir()) // not inside any wk project

	levels := lintRunDiags(t, lintRunParams{Files: []string{recipePath}})
	if got := levels["FILENAME_MATCH"]; got != "warn" {
		t.Errorf("FILENAME_MATCH level = %q, want default warn outside a project", got)
	}
}

// A host that sends no project_root falls back to the working directory.
func TestPrePush_EmptyProjectRootFallsBackToWorkingDir(t *testing.T) {
	root, recipePath := setupProject(t)
	chdir(t, filepath.Join(root, "recipes"))

	result := runPrePush(t, prePushParams{
		Files: []hookFile{{Path: recipePath, Status: "modified"}},
	})
	if got := prePushSeverity(result, "FILENAME_MATCH"); got != "error" {
		t.Errorf("FILENAME_MATCH severity = %q, want error from config found via cwd", got)
	}
}

// Project rules in .wklint/rules/ apply at pre-push even with no
// .wklintrc.json, and an error-level one blocks the push (QA finding on #39).
func TestPrePush_ProjectRulesApplyWithoutConfig(t *testing.T) {
	root, _ := setupProject(t)
	if err := os.Remove(filepath.Join(root, ".wklintrc.json")); err != nil {
		t.Fatal(err)
	}
	rulesDir := filepath.Join(root, ".wklint", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rule := `{"version": "0.2.0", "rules": [{
		"rule_id": "TEAM_RULE", "tier": 1, "level": "error", "message": "team rule",
		"scope": "step", "where": {"keyword": "trigger"},
		"assert": {"field_exists": {"path": "input.no_such_field"}}
	}]}`
	if err := os.WriteFile(filepath.Join(rulesDir, "team.json"), []byte(rule), 0o644); err != nil {
		t.Fatal(err)
	}

	result := runPrePush(t, prePushParams{
		ProjectRoot: root,
		Files:       []hookFile{{Path: filepath.Join("recipes", "other_name.recipe.json"), Status: "unchanged"}},
	})
	if got := prePushSeverity(result, "TEAM_RULE"); got != "error" {
		t.Errorf("TEAM_RULE severity = %q, want error", got)
	}
	if result.Passed {
		t.Error("expected the error-level project rule to block the push")
	}
}
