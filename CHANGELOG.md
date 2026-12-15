# Changelog

All notable changes to the recipe-lint plugin will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- `.wklintrc.json` is now discovered automatically (#39). It was only read with an explicit
  `--config-path`, and the `wk push` pre-push check never read it, so severity overrides
  couldn't unblock a push (#38). The config now lives at the project root, the folder that
  contains `.wk/`. Pre-push uses the project root wk sends; `wk lint` walks up from the
  current directory to the first `.wk/wk.toml`. `--config-path` still wins when given.
  `.wklint/rules/` and `.wklint/profiles/` are discovered from the same root.
- `ignore_files` patterns now match the path relative to the project root, as documented
  (#39). Previously a pattern like `legacy/*.recipe.json` never matched the absolute paths
  pre-push sends. Base-name patterns like `*.draft.recipe.json` still work.

### Added

- `CONFIG_PATH_INVALID` (#39): a `--config-path` that doesn't exist or isn't a file now emits a
  warning instead of silently applying no config.

### Changed

- **This can make `wk push` stricter.** Project files that were ignored without
  `--config-path` now apply automatically, in `wk lint` and at pre-push. Pre-push lints every
  `.recipe.json` in the sync folder, unchanged ones included, so a single new error can block
  a push for recipes nobody touched. Check these before upgrading:
  - **`.wklintrc.json`**: a `"profile": "strict"`, a rule raised to `"error"`, or a profile
    name that doesn't exist now takes effect.
  - **`.wklint/rules/`**: project rules now load even when there is no `.wklintrc.json`.
    Any rule at `"error"` level can block pushes.
  - **A malformed `.wklintrc.json`** now fails every lint and blocks every push, with an
    error that names the file. Fix the file or remove it.
- Config errors now name the file (e.g. `config /path/.wklintrc.json is not valid JSON: …`).
  Before, a malformed config gave only the JSON parser's message.

## [1.2.0] -- 2026-10-17

### Added

- `ACTION_NAME_UNVERIFIED` (#31): `ACTION_NAME_VALID` only checks providers that have a
  connector `lint-rules.json` under `--skills-path`. For every other provider it skipped
  silently, so a clean lint couldn't be told apart from one where nothing was checked. The
  new rule emits one `info` diagnostic per provider whose action/trigger names were not
  validated (`warn` in the strict profile). Set it to `"error"` in `.wklintrc.json` to fail
  CI on unverified connectors, or `"off"` to silence it. Expect it on most recipes for now:
  Workato platform connectors such as `logger`, `workato_recipe_function` and
  `workato_api_platform` don't have skills rules yet.
- `SKILLS_PATH_INVALID` (#31): a `--skills-path` that doesn't exist or isn't a directory now
  emits a warning instead of silently loading no connector rules.

### Changed

- `plugin.toml` declares `files = ["profiles/*.json"]` (wk#101). With wk 1.1.0+,
  `wk plugins install` copies only the manifest, the binary and the profiles instead of the
  whole directory. Older wk versions ignore the key.
- CI (#29): pushes and PRs to `develop`/`main` now run build, `go vet`, a gofmt check and
  tests (`make ci` runs the same checks locally).

### Fixed

- Loop control flow (#32): the control-flow graph that Tier 2-3 rules run on dropped
  `foreach` and `repeat` blocks entirely, producing false positives on any recipe with a
  loop. The bug was wider than #32 describes. The 1.1.0 build:
  - didn't register the loop's own `as` alias, so `provider: "foreach"` datapills for the
    current item failed `DP_LINE_RESOLVES`;
  - didn't register the alias of any step inside a loop body (e.g. `get_email_detail` and
    `find_contact` in the recipe-skills Gmail template), so datapills referencing them also
    failed `DP_LINE_RESOLVES`;
  - disconnected the steps after a loop, so datapills referencing steps before the loop
    failed `DP_STEP_REACHABLE`;
  - reported `ALL_PATHS_RETURN` on the step before a loop in API endpoint and callable
    recipes, even when a return follows the loop.

  Loops are now modeled in the graph. A recipe that genuinely ends in a loop without a
  return is still flagged by `ALL_PATHS_RETURN`, now on the loop step itself.
- Plugin version (#30): `plugin.toml`'s `version` had been stuck at `0.1.0` since the plugin
  was scaffolded, so `wk plugins install` and `wk plugins list` reported `v0.1.0` whatever
  release was installed. It now matches the release.

## [1.1.0] -- 2026-08-01

### Added

- Plugin-owned text rendering (#26): `lint.render` turns an existing `lint.run`
  result into stable, human-readable per-file diagnostics and summaries. Compatible
  `wk` hosts call it only for text output; `--json` continues to emit the canonical
  `lint.run` result and the renderer cannot alter the command exit code.
- Trigger-level `filter` (#28): the "only continue if..." condition is now a recognized field
  on trigger steps and covered by the same Tier 1 datapill checks (`DP_VALID_JSON`,
  `DP_LHS_NO_FORMULA`, `DP_INTERPOLATION_SINGLE`, etc.) already applied to an if-block's
  `input.conditions[].lhs`. Previously this key was entirely unparsed and invisible to
  every rule, including the general datapill walk. `filter.{field}` is also now a valid
  custom-rule field path (see docs/rule-authoring.md#field-paths).

### Fixed

- `RETURN_RESPONSE_SCHEMA_CONSISTENT` suggested fix (#25): the previous text told
  authors to unify the schema across `return_response` blocks but omitted that any
  field a given block does not populate needs `"optional": true`. Followed verbatim
  it produced a recipe that lints clean but cannot activate (`success:false`,
  "can't be blank" per missing field). The fix text now names that requirement.

## [1.0.0] -- 2026-06-28

### Added

- Datapill path resolution (#22): `DP_PATH_RESOLVES` (Tier 3) flags a datapill whose `path`
  points at a field not declared in the referenced step's `extended_output_schema` — the
  "made-up field" failure mode that previously passed lint and only surfaced in the Workato
  UI as "Please replace invalid datapill(s)". Conservative and recipe-EOS-only: it validates
  only where the recipe materializes a schema and skips absent/open/dynamic schemas to avoid
  false positives on raw-JSON outputs. `warn` in `standard`, `error` in `strict`. Validating
  against connector-declared schemas (for steps with no recipe EOS) is a tracked follow-up.
- Loop structural validation for `repeat`/`while_condition` (#13): `REPEAT_NO_PROVIDER`
  and `WHILE_CONDITION_NO_PROVIDER` (Tier 1), `REPEAT_HAS_WHILE_CONDITION` and
  `WHILE_CONDITION_LAST_IN_REPEAT` (Tier 2). A malformed loop missing its
  `while_condition` child — which silently fails UI reconstruction after push —
  is now caught.
- `inside` containment clause for custom-rule step selectors (#14): match a step
  by where it sits in the recipe tree (e.g. `{ "provider": "logger", "inside":
  { "keyword": "repeat" } }`). Works in both rule-level `where` and
  `step_count.where`. Capped at one level; nested `inside` is rejected as
  `CUSTOM_RULE_INVALID`.
- Recipe tree-ancestry layer (`pkg/recipe`): `Parent`/`Ancestors`/`Children`/
  `StepByPointer` lookups derived from step JSON pointers, shared by the loop
  structural checks and the `inside` selector.

### Fixed

- `CATCH_LAST_IN_TRY` and `ELSE_LAST_IN_IF` previously never fired because the
  IGM-based implementation inspected the wrong graph children. They were migrated
  to the recipe tree layer and now correctly flag out-of-order catch/else blocks.

## [0.1.0] -- 2026-04-13

### Added

- Tier 0 schema validation (10 rules): JSON validity, required top-level keys,
  code/config structure, step field presence, UUID length checks
- Tier 1 step-level validation (16 rules): sequential numbering, UUID
  uniqueness and format, trigger numbering, filename matching, config provider
  checks, control flow keyword validation (if/else/catch/try), action name
  validation against connector allowlists
- Tier 1 datapill validation (7 rules): formula vs interpolation mode detection,
  JSON payload parsing, concatenation pattern checks, native connector body
  path validation, catch provider binding
- Tier 1 formula method validation (2 rules): allowlist-based validation against
  ~120 Workato formula methods with specific suggestions for common mistakes
- Tier 1 EIS validation (5 rules): extended_input_schema mirror checks against
  input fields, nested object matching, connector-internal field exclusion,
  output schema mirroring
- Tier 2 inter-step structure validation (7 rules): catch/else ordering within
  parent blocks, success response placement relative to catch, terminal response
  code coverage, control flow path termination, catch field completeness, recipe
  call zip_name presence
- Tier 3 cross-step data flow validation (4 rules): datapill alias resolution
  against step aliases, provider matching between datapill and resolved step,
  BFS-based reachability analysis, API endpoint trigger path validation
- Go port of IGM transformer (`pkg/igm/`) for Tier 2-3 graph analysis, with
  build-tag-gated snapshot conformance testing against the TypeScript
  implementation
- Profile system with two shipped profiles: `standard` (29 rules, baseline
  severities) and `strict` (extends standard, escalates 14 rules to errors),
  supporting single-parent inheritance
- `.wklintrc.json` project configuration: per-rule severity overrides
  (`off`/`info`/`warn`/`error`), file ignore patterns via globs, profile
  selection
- Connector-specific rule loading from `--skills-path` via `lint-rules.json`
  files (valid action names, connector-internal fields, custom action rules)
- Pre-push hook integration: `wk push` automatically lints `.recipe.json` files;
  errors block the push, warnings display but allow it, `--skip-lint` bypasses
- JSON-RPC plugin binary (`cmd/recipe-lint`) with `lint.run` and `lint.pre_push`
  methods
- CLI flags: `--skills-path`, `--config-path`, `--tiers`, `--profile`

### Fixed

- Pre-push hook type mismatch: hook was receiving empty file paths due to type
  mismatch with the CLI wire format
