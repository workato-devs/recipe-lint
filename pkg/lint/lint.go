package lint

import (
	"fmt"
	"os"

	"github.com/workato-devs/recipe-lint/pkg/igm"
	"github.com/workato-devs/recipe-lint/pkg/recipe"
)

// LintOptions configures a lint run.
type LintOptions struct {
	Tiers      []int
	SkillsPath string
	ConfigPath string
	// ProjectRoot is the wk project root (the folder that contains .wk/). When
	// ConfigPath is empty, the config is discovered at
	// ProjectRoot/.wklintrc.json and project rules/profiles load from
	// ProjectRoot/.wklint/. Ignored when ConfigPath is set.
	ProjectRoot string
	Filename    string
	Profile     string
	PluginDir   string
}

// LintRecipe lints raw recipe JSON bytes and returns diagnostics.
//
// The tiered pipeline below (Tier 0 schema → parse → load rules → Tiers 1-3 →
// overrides) implements ADR-0001 (docs/adrs/0001-tiered-lint-architecture.md).
// If you change tier ordering or semantics, amend that ADR in the same PR.
func LintRecipe(data []byte, opts LintOptions) ([]LintDiagnostic, error) {
	// 1. Resolve and load config. An explicit config path that doesn't point
	// at a file would otherwise be skipped silently, so surface it (#31, #39).
	var diags []LintDiagnostic
	configPath, projectRoot := resolveProjectPaths(opts.ConfigPath, opts.ProjectRoot)
	if opts.ConfigPath != "" {
		if info, statErr := os.Stat(opts.ConfigPath); statErr != nil || info.IsDir() {
			diags = append(diags, LintDiagnostic{
				Level:   LevelWarn,
				RuleID:  "CONFIG_PATH_INVALID",
				Message: fmt.Sprintf("config path %s is not a file; no %s settings were applied", opts.ConfigPath, ConfigFileName),
			})
			configPath = ""
		}
	}
	cfg, err := LoadConfig(configPath)
	if err != nil {
		return nil, err
	}

	// 2. Resolve profile (CLI flag > config file > none)
	profileName := opts.Profile
	if profileName == "" && cfg != nil {
		profileName = cfg.Profile
	}

	var resolvedProfile *ResolvedProfile
	if profileName != "" {
		discovered, err := discoverProfiles(projectRoot, opts.PluginDir)
		if err != nil {
			return nil, err
		}
		resolvedProfile, err = resolveProfileChain(profileName, discovered)
		if err != nil {
			return nil, err
		}
	}

	// 3. Check ShouldIgnoreFile
	if cfg != nil && cfg.ShouldIgnoreFile(opts.Filename, projectRoot) {
		return nil, nil
	}

	// Determine which tiers to run (empty = all)
	tierSet := make(map[int]bool)
	if len(opts.Tiers) == 0 {
		tierSet[0] = true
		tierSet[1] = true
		tierSet[2] = true
		tierSet[3] = true
	} else {
		for _, t := range opts.Tiers {
			tierSet[t] = true
		}
	}

	// 4. Run Tier 0 if requested
	if tierSet[0] {
		tier0Diags := lintTier0(data)
		diags = append(diags, tier0Diags...)

		// Backfill suggested_fix from builtin rule definitions: tier 0
		// diagnostics are emitted before rules are loaded, so they miss
		// the JSON-defined suggested_fix. Build a lookup once and stamp.
		if len(tier0Diags) > 0 {
			if builtinRules, err := loadBuiltinRules(); err == nil {
				fixMap := make(map[string]string, len(builtinRules))
				for _, r := range builtinRules {
					if r.SuggestedFix != "" {
						fixMap[r.RuleID] = r.SuggestedFix
					}
				}
				for i := range diags {
					if diags[i].Tier == 0 && diags[i].SuggestedFix == "" {
						diags[i].SuggestedFix = fixMap[diags[i].RuleID]
					}
				}
			}
		}

		// 5. If tier 0 has errors, stop
		hasErrors := false
		for _, d := range tier0Diags {
			if d.Level == LevelError {
				hasErrors = true
				break
			}
		}
		if hasErrors {
			diags = applyOverrides(diags, resolvedProfile, cfg)
			return filterOff(diags), nil
		}
	}

	// 6. Parse recipe
	parsed, err := recipe.Parse(data)
	if err != nil {
		return diags, err
	}

	// 7. Load connector rules. The loader treats a missing skills path as "no
	// rules", so surface a path that was given but isn't a directory (#31).
	if opts.SkillsPath != "" {
		if info, statErr := os.Stat(opts.SkillsPath); statErr != nil || !info.IsDir() {
			diags = append(diags, LintDiagnostic{
				Level:   LevelWarn,
				RuleID:  "SKILLS_PATH_INVALID",
				Message: fmt.Sprintf("skills path %s is not a directory; no connector lint rules were loaded", opts.SkillsPath),
			})
		}
	}
	connRules, err := LoadConnectorRules(opts.SkillsPath)
	if err != nil {
		return diags, err
	}

	// 7b. Load built-in rules (embedded JSON)
	builtinRules, err := loadBuiltinRules()
	if err != nil {
		return diags, err
	}

	// 7c. Load custom rules from skills + project .wklint/rules/
	customRules, loadWarnings, err := LoadCustomRules(opts.SkillsPath, projectRoot)
	if err != nil {
		return diags, err
	}
	diags = append(diags, loadWarnings...)
	// Also collect custom rules embedded in connector rule files (v0.2.0)
	for _, cr := range connRules {
		customRules = append(customRules, cr.Rules...)
	}

	// Prepend built-in rules so they can be overridden by user rules
	customRules = append(builtinRules, customRules...)

	// Build context for rule evaluation
	ctx := &BuiltinContext{
		Parsed:    parsed,
		ConnRules: connRules,
		Filename:  opts.Filename,
	}

	// 7d. Run Tier 0 custom rules (requires parsed recipe, so runs after parsing)
	if tierSet[0] {
		diags = append(diags, evalCustomRules(ctx, customRules, 0)...)
	}

	// 8. Run Tier 1 if requested
	if tierSet[1] {
		diags = append(diags, evalCustomRules(ctx, customRules, 1)...)
	}

	// 9. Build IGM graph for Tier 2-3 if needed
	if tierSet[2] || tierSet[3] {
		graph, igmErr := igm.Transform(data)
		if igmErr != nil {
			diags = append(diags, LintDiagnostic{
				Level:   LevelWarn,
				Message: "IGM graph build failed; skipping Tier 2-3 rules: " + igmErr.Error(),
				RuleID:  "IGM_BUILD_FAILED",
				Tier:    2,
			})
		}
		if graph != nil {
			ctx.Graph = graph
		}
	}

	// 10. Run Tier 2 if requested
	if tierSet[2] && ctx.Graph != nil {
		diags = append(diags, evalCustomRules(ctx, customRules, 2)...)
	}

	// 11. Run Tier 3 if requested
	if tierSet[3] && ctx.Graph != nil {
		diags = append(diags, evalCustomRules(ctx, customRules, 3)...)
	}

	// 12. Apply overrides (profile first, then config)
	diags = applyOverrides(diags, resolvedProfile, cfg)

	// 13. Filter out "off" rules
	diags = filterOff(diags)

	return diags, nil
}

// applyOverrides applies severity overrides in order: profile layer first,
// then .wklintrc.json layer (config always wins over profile).
func applyOverrides(diags []LintDiagnostic, profile *ResolvedProfile, cfg *LintConfig) []LintDiagnostic {
	for i := range diags {
		level := diags[i].Level

		// Layer 1: profile overrides
		if profile != nil {
			if v, ok := profile.Rules[diags[i].RuleID]; ok {
				level = v
			}
		}

		// Layer 2: config overrides (highest priority)
		if cfg != nil {
			if v, ok := cfg.Rules[diags[i].RuleID]; ok {
				level = v
			}
		}

		diags[i].Level = level
	}
	return diags
}

// filterOff removes diagnostics whose level is "off".
func filterOff(diags []LintDiagnostic) []LintDiagnostic {
	var filtered []LintDiagnostic
	for _, d := range diags {
		if d.Level != "off" {
			filtered = append(filtered, d)
		}
	}
	if filtered == nil {
		return diags[:0]
	}
	return filtered
}
