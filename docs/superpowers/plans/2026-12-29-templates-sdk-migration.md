# Templates, Game Migration and Public SDK Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use executing-plans to implement this plan task-by-task. Do not proceed to the SDK until the Section 11 gate passes.

**Goal:** Finish reusable game templates, fully migrate Dino and Sharpshooter without changing gameplay, then expose the proven functionality as a small public Go SDK.

**Architecture:** Native presentation structs and pure layout remain in `internal/gametemplate`; one Glonk adapter owns standard screen rendering. Games own gameplay, input handling, statistics and rank calculations. A public `sdk` package exposes context/scoring/lifecycle conveniences and public template types; `sdk/glonk` forwards to the existing adapter without duplicating rendering.

**Tech Stack:** Existing Go 1.27.3 module, Glonk 0.19.0, existing display-width dependencies, standard library.

**Spec:** Original ArcadeTTY requirements, Sections 11 and 12, reproduced as acceptance boundaries below.

This plan supersedes the incomplete execution checklist in `2026-12-29-game-templates.md`. It plans future work; unchecked items are not implemented.

## Current state and scope

- Existing uncommitted work must be preserved: schemas, simple layout helpers, Glonk primitives, HUD/footer changes in both games and documentation.
- Start/result screens remain local. Sharpshooter does not consume platform context.
- The renderer has no tests. Existing layout tests do not establish Unicode safety, responsive rendering or complete schema coverage.
- Full native race suite, native build and vet previously passed. They do not prove visual correctness.
- Repair the foundation rather than replace it. No new engine, module, registry, manifests, CLI, migration, deployment or resource-management redesign.
- Estimated order: template implementation and migrations first; SDK second. Each task produces a tested result before the next begins.

## Global constraints

- Preserve both games' mechanics, assets, scoring, inputs, retry controls and best-completed-round submission.
- Keep SSH, admission, subprocess, sandbox, cgroup and database enforcement server-owned.
- Preserve 60-second start wait, 30-second warning, expiry exit code 42 and no score write after expiry.
- Preserve ENTER/SPACE start, R/r/ENTER retry and ESC exit.
- No per-frame JSON or database access in game presentation.
- No new third-party dependencies or separate Go modules. Promote an already-installed width library to direct dependency only if needed.
- No production deployment, live database access, commits of unrelated work or discarding existing changes.
- Record implemented, unit-tested, integration-tested and manually verified separately in `docs/development-progress.md`.

## Review focus

1. Missing personal best versus legitimate zero: explicit presence survives context loading and rendering.
2. Tiny terminals and long Unicode strings: bounded, column-aware rendering preserves platform actions/warnings where space permits.
3. Changing HUD widths and warning states: no stale digits, correct alignment, near-miss warning still visible.
4. Retry/disconnect/expiry: best completed score is preserved; incomplete/expired rounds are not accidentally submitted.
5. External developers: public imports work from a separate module and expose no internal types in public signatures.

## File map

Modify existing files where named; create only missing files.

| Area | Files and responsibility |
|---|---|
| Schemas/layout | `internal/gametemplate/{schema.go,layout.go,layout_test.go}`; optional data and column-aware geometry |
| Adapter | `internal/gametemplate/glonk/{renderer.go,renderer_test.go,start.go,start_test.go,hud.go,hud_test.go,result.go,result_test.go,controls.go,controls_test.go,leaderboard.go}` |
| Countdown | Existing `internal/gamestart` remains timing authority; adjust only presentation helpers if reused |
| Context presence | `internal/store/{scores.go,scores_test.go}`, `internal/arcade/{games.go,games_test.go}` |
| Games | `games/dino/{main.go,presentation.go,presentation_test.go}`, equivalent Sharpshooter files |
| SDK | `sdk/{doc.go,templates.go,context.go,context_test.go,score.go,score_test.go,lifecycle.go,lifecycle_test.go}` |
| Public adapter | `sdk/glonk/{renderer.go,renderer_test.go}` |
| External proof | `sdk/testdata/external/{go.mod,main.go}`, `sdk/external_test.go` |
| Documentation | `docs/{development-progress.md,game-development.md,game-template-verification.md}` |

Splitting presentation into separate game files is limited to the code being migrated; do not restructure world/engine code.

## Task 1 — Establish accurate inventory and regression fixtures

**Coverage:** GT-001, GT-003, GT-004.
**Depends on:** None.

- [ ] Read current git status/diff, repository instructions, existing game loops, context writer, score reader and gamestart tests again before editing.
- [ ] Record static/dynamic/platform fields for each game in `docs/development-progress.md`: Dino instructions, jump/duck inputs, distance/rank/target/best, leaderboard and result flags; Sharpshooter movement/aim/fire, score/time/misses/streak/accuracy, end reason/reaction/best streak; both phase transitions and timeout paths.
- [ ] Add deterministic game tests for distance conversion, rank boundaries/ties, retry preserving session best, Sharpshooter scoring/end reasons and default standalone construction. These are characterization tests and should pass before refactoring.
- [ ] Run `go test ./games/... ./internal/gamestart ./internal/arcade -count=1`.

**Acceptance:** Field inventory exists; regression tests use fixed state/seeds rather than sleeps; no gameplay edits.

## Task 2 — Complete schemas and bounded layout primitives

**Coverage:** GT-002–GT-006, GT-012–GT-015.
**Depends on:** Task 1.

**Interfaces:**
- Retain existing `StartScreen`, `HUD`, `ResultScreen` and `ScoreSummary`.
- Add `LeaderboardEntry{Username string; Score int}` and `StartContext{Player string; Leaderboard []LeaderboardEntry; PersonalBest *int}`. `*StartContext == nil` means standalone; a present context with an empty leaderboard means no scores.
- Add `Statistic.Emphasis bool` for game-selected warnings; no engine colors in schemas.
- Retain `Size`, `PanelSize`, `Clip`, `Center`; add `Rect{X,Y,Width,Height int}`, `Width(string) int`, `Wrap(string,int) []string`, `Fit(Size,Size) Size`, `Centered(Size,Size) Rect`.

- [ ] Write failing tests for wide CJK, combining characters, emoji supported by the width library, invalid UTF-8, negative/zero bounds, unbroken long text, empty statistics and different-length labels/values.
- [ ] Run `go test ./internal/gametemplate -count=1`; confirm new assertions fail for the intended shortcomings.
- [ ] Replace rune counting with one installed display-width implementation. Measure, clip and wrap consistently. Normalize invalid dimensions to zero. Bound rectangle sizes to available space.
- [ ] Make `PanelSize` include borders, padding and a label/value gap; test exact dimensions. Ensure nil personal best differs from `new(int)` containing zero, and represent both full game result schemas.
- [ ] Read Glonk framebuffer text behavior before relying on it for wide glyphs; if it advances per rune, draw measured cells explicitly in the adapter, with deterministic fallback for unsupported glyph clusters.
- [ ] Run package tests and format affected files.

**Acceptance:** Schemas have no engine/server dependencies; layout tests cover 80x24, 160x48, 30x12, 80x8, 1x1, zero and negative sizes.

## Task 3 — Correct shared HUD, panels and controls

**Coverage:** GT-006, GT-009, GT-010, GT-012–GT-015.
**Depends on:** Task 2.

**Interfaces:**
- Keep `HUD(fb, x, y, data)`, changing its return value to the actual bounded `gametemplate.Rect`; update both callers.
- Keep `ControlsFooter(fb, []Control)`.
- Keep drawing helpers internal to the adapter unless required by public SDK functionality.

- [ ] Add failing framebuffer tests: unequal labels yield the same right edge for values; 1000→9 clears obsolete digits; empty HUD is safe; oversized HUD stays inside bounds; negative-origin text clips the correct prefix, not suffix.
- [ ] Test warning emphasis, wrapping footer controls and a single automatic ESC instruction. Filter reserved platform keys case-insensitively (`ESC`, `ESCAPE`, `ENTER`, `RETURN`); preserve nonreserved keys in mixed controls.
- [ ] Fix panel geometry before calling framebuffer box methods; clamp iteration ranges before filling rather than iterating huge offscreen rectangles.
- [ ] Fit and paint whole HUD bounds every draw. Render `Emphasis` using the shared warning/error style. Preserve world ownership: return HUD bounds, do not resize the game viewport.
- [ ] Move reusable controls and HUD implementation into focused files, without duplicating helpers.
- [ ] Run `go test ./internal/gametemplate/... ./games/... -count=1`.

**Acceptance:** No game-specific branches, aligned values, changing values leave no trails, Sharpshooter can supply near-miss emphasis.

## Task 4 — Implement shared start screen, leaderboard and warning layout

**Coverage:** GT-007, GT-008, GT-013–GT-015.
**Depends on:** Tasks 2–3.

**Interface:** `Start(fb *engine.FrameBuffer, data gametemplate.StartScreen, context *gametemplate.StartContext, status gamestart.Status)`.

- [ ] Add failing framebuffer/layout tests for standalone, empty/full Top 10, nil/zero/positive personal best, current-player highlighting, long usernames, long instructions and multiple controls.
- [ ] Test warning immediately above ARCADE branding and combined-block centering using synthetic `gamestart.Status`; no sleeps.
- [ ] Implement measurement before drawing: warning → ARCADE logo → game metadata → leaderboard → best → instructions → controls → ENTER/ESC actions.
- [ ] Use existing countdown state; reuse/adapt `LayoutStartScreen`/warning formatting rather than adding another timing mechanism. Add pure responsive layout alongside template layout code as needed.
- [ ] Fit constrained screens by reducing decorative spacing/logo, then leaderboard rows, then clipping optional description. Retain warning and fixed actions ahead of optional leaderboard content. At sizes where all cannot fit, prioritize warning, then start/exit hint; test this explicitly.
- [ ] Show at most 10 leaderboard entries. Never mutate the supplied snapshot or invent ranks/scores in the renderer.
- [ ] Run template and gamestart tests.

**Acceptance:** One standard start-screen structure works for both games, including a full leaderboard at 80x24 through compact rendering.

## Task 5 — Implement shared result screen

**Coverage:** GT-011–GT-015.
**Depends on:** Tasks 2–3.

**Interface:** `Result(fb *engine.FrameBuffer, data gametemplate.ResultScreen)`.

- [ ] Add failing tests for no score, score zero, optional best/rank, new-best indicator, custom description and 0/3/8 arbitrary statistics.
- [ ] Test long values, 80x24 and constrained dimensions; action hints must remain visible when there is room.
- [ ] Implement dynamically measured centered panel with `R retry · ENTER retry · ESC back to arcade`, common styles and generic statistic rows.
- [ ] Keep score/rank calculation and phase transitions out of rendering.
- [ ] Run all template tests.

**Acceptance:** Both original games' result data can be rendered without adapter branches or fixed game-specific rows.

## Task 6 — Preserve context presence without replacing the protocol

**Coverage:** GT-003, GT-007, GT-021; foundation for SDK-002.
**Depends on:** Task 2.

**Interfaces:**
- Add `Store.LookupUserBestForGame(ctx, userID, gameSlug) (score int, found bool, err error)`; preserve `UserBestForGame` signature and behavior for existing callers.
- Add optional `userBestPresent` boolean metadata to existing context JSON, retaining `game`, `gameName`, `user`, `topScores`, `userBest`.
- While games are internal, share this wire structure/loader in `internal/gamecontext/{context.go,context_test.go}`; SDK later delegates to it, never creates a second JSON protocol.

- [ ] Write failing store/context tests for absent row, zero legacy best and positive best. No migration or live database required.
- [ ] Add loader API `LoadEnvironment() (*Context, error)`: unset environment returns nil/nil; configured missing/malformed/oversized file returns a descriptive error; bound input to 64 KiB and entries to 10.
- [ ] Support old context files without the new presence field: positive best is known; zero remains unknown, not falsely claimed to be a recorded score.
- [ ] Render optional best through `StartContext`; keep wire types distinct from presentation structs and convert at the caller boundary.
- [ ] Run `go test ./internal/store ./internal/arcade ./internal/gamecontext -count=1`.

**Acceptance:** Backward-compatible file protocol, genuine zero display supported, no database schema change.

## Task 7 — Fully migrate Dino

**Coverage:** GT-016–GT-020.
**Depends on:** Tasks 3–6.

- [ ] Add pure `startScreen()`, `hud()`, `resultScreen()` data builders in `games/dino/presentation.go`; tests assert existing metadata, jump/duck controls, score, rank/target, best and new-best semantics.
- [ ] Capture existing start/over update behavior in tests: ENTER/SPACE start, R/r/ENTER retry, ESC exit, deterministic countdown boundary expiry and cancellation.
- [ ] Replace local start/leaderboard/result rendering with shared calls; use the shared context loader. Log configured context errors once and continue standalone without fabricated data.
- [ ] Preserve `computeRank`, leaderboard update semantics, `endRound`, physics, obstacle generation and score-file write timing. Record any pre-existing scoring defect separately rather than silently changing it.
- [ ] Remove only now-unused generic presentation helpers. Keep world helpers still used by sprites, particles, ground and milestone effects.
- [ ] Use returned HUD bounds to avoid overlap with milestone messages without changing physics/world dimensions.
- [ ] Run Dino, template, gamestart and arcade tests.

**Acceptance:** Dino contains game data and world rendering, not its own standard screens/panels; zero gameplay/scoring drift.

## Task 8 — Fully migrate Sharpshooter

**Coverage:** GT-021–GT-025.
**Depends on:** Tasks 3–6; execute after Task 7 to reuse the proven integration pattern.

- [ ] Add equivalent presentation builders/tests for movement, mouse/arrows aim, SPACE/left-click fire, five HUD stats, time/miss end reasons, accuracy, best streak, average reaction and misses.
- [ ] Restore near-miss warning emphasis when `misses >= maxMisses-1`; verify its framebuffer appearance.
- [ ] Consume the shared context loader and populate shared leaderboard/best presentation; keep optional estimated rank absent unless supplied by existing game logic, rather than adding a second ranking implementation.
- [ ] Replace local start/result rendering and remove unused UI helpers.
- [ ] Preserve camera, 3D world, crosshair, targets, mouse tracking, keyboard fallback, score bonuses, timer and best completed round.
- [ ] Add lifecycle characterization tests matching Dino's supported controls and expiry behavior.
- [ ] Run both games and template/arcade/gamestart tests.

**Acceptance:** Both games use identical standard renderers; different statistics and world rendering remain game-owned.

## Task 9 — Section 11 gate: visual, behavioral and regression verification

**Coverage:** GT-026–GT-027.
**Depends on:** Tasks 7–8. This task blocks SDK implementation.

- [ ] Add framebuffer fixtures comparing standard branding, leaderboard, warning and actions for both games, not their game-specific wording.
- [ ] Run `gofmt` on affected Go files, then:

```sh
go test -race ./... -count=1 -timeout 180s
go vet ./...
go build ./...
GOOS=linux GOARCH=amd64 go vet ./...
GOOS=linux GOARCH=amd64 go build ./...
git diff --check
```

- [ ] Manually test direct and arcade execution: start, gameplay, completed score, retry, ESC, 60-second warning, 90-second expiry/no score, resize and standalone behavior. Sharpshooter additionally requires mouse and arrow fallback.
- [ ] Record actual commands and results in `docs/game-template-verification.md`; unavailable manual/Linux integration remains explicitly pending, not passed.
- [ ] Review the complete diff for gameplay changes, duplicate renderers and game-specific adapter conditions.

**Gate:** Automated checks must pass and renderer/data integration must be complete before Task 10. Section 11 is not declared fully verified until required manual checks pass.

## Task 10 — Expose public templates and context

**Coverage:** SDK-001, SDK-002, SDK-004.
**Depends on:** Task 9.

**Public import:** `github.com/shubhom/arcadeTTY/sdk`.
**Interfaces:** Public aliases for template data, layout types and countdown status; `sdk.LoadContext() (*sdk.Context, error)`; `sdk/glonk.Start`, `HUD`, `Result`, `ControlsFooter`.

- [ ] First write external-package tests (`package sdk_test`) using public type names, including pointer-zero best and standalone loading.
- [ ] Export aliases to the proven internal types, retaining a single implementation. Public function signatures and documentation must use public names, not `internal/...` imports.
- [ ] Expose pure layout helpers through thin forwarding functions only for helpers already required by templates.
- [ ] Add `sdk/glonk` forwarding functions with the same signatures established above but public SDK parameter types.
- [ ] Delegate context loading to `internal/gamecontext`; document legacy presence behavior and provisional leaderboard snapshots.
- [ ] Run `go test ./sdk/... -count=1` and inspect `go doc` output for private-type leakage.

**Acceptance:** SDK offers all existing template functionality without duplicated layout/rendering logic or server packages in its API.

## Task 11 — Add minimal scoring and lifecycle conveniences

**Coverage:** SDK-003, SDK-005.
**Depends on:** Task 10.

**Interfaces:**
- `sdk.SubmitScore(score int) error`: environment-selected score destination only; standalone no-op; negative rejected; zero does not create a submission, matching current eligibility.
- `sdk.Countdown`/`StartStatus` aliases and constants delegate to gamestart, including expiry code 42.
- `sdk.Rounds` zero-value helper: `Complete(score int) error`, `Best() (score int, found bool)`, `Submit() error`. It retains best completed round across retries and rejects invalid scores; it does not own the game loop.

- [ ] Write failing tests for multiple rounds 10→5→20, no completed rounds, zero/negative input, unset path, write failure and exact decimal score-file bytes.
- [ ] Implement score write to only `ARCADE_SCORE_FILE`, with no caller-provided user/game/path parameters, restricted creation permissions and surfaced errors. Preserve existing server finalization and score validation.
- [ ] Reuse gamestart countdown tests and add public lifecycle tests using explicit timestamps: 60s warning, 90s expiry, start before deadline and start at deadline.
- [ ] Document lifecycle recipe: caller-owned start/playing/over states, Complete only on round completion, retry does not clear best, expiry exits before Submit, error exit remains server-ineligible.
- [ ] Do not add framework callbacks, process-exit wrappers or server resource/security knobs to the SDK.
- [ ] Run SDK and workspace/arcade score-validation tests.

**Acceptance:** Convenient, tested helpers over the existing protocols; explicitly not a tamper-proof scoring boundary.

## Task 12 — Adopt SDK in both games and prove external usage

**Coverage:** SDK-006 and final integration.
**Depends on:** Task 11.

- [ ] Switch game imports from internal template/context/countdown packages to `sdk` and `sdk/glonk`; retain all passing presentation and gameplay characterization tests.
- [ ] Use `Rounds` for completed-session best tracking only where it replaces the existing semantics exactly. Do not write a score per retry or on an incomplete round.
- [ ] Replace duplicate score writes with Submit/SubmitScore; preserve expiry-before-write and nonzero engine-error exit behavior.
- [ ] Add an external fixture module under `sdk/testdata/external`, with a local replace to this repository. It imports only public SDK and Glonk and demonstrates custom HUD stats and result data.
- [ ] Add `sdk/external_test.go` to copy/build/run the fixture in a temporary module with `GOWORK=off`, using a noninteractive self-check path that loads test context and writes a score. Build with normal network/module resolution rules; never silently skip compilation failures.
- [ ] Add a small interactive example in `examples/template-game/main.go`, using the same public SDK. Registration/manifests remain out of scope for this plan.
- [ ] Write `docs/game-development.md`: schemas, optional fields, countdown ownership, completed-round scoring, retry, direct execution, context errors and sandbox constraints.
- [ ] Rerun Task 9 commands and manual game checks after SDK adoption.
- [ ] Update progress checklist with one row per GT/SDK task, test evidence and remaining manual checks; review final diff.

**Acceptance:** Both games consume the public API; an external module builds and performs context/score self-checks without internal imports; a third presentation needs no renderer modification.

## Completion definition

- Shared start, leaderboard, HUD, controls, result and warning presentation are implemented and tested.
- Both original games are fully migrated, including optional platform context and original input/scoring behavior.
- Public SDK compiles for external users and delegates to the same template/runtime implementations.
- No SDK or template code gains persistence, identity, sandbox or resource authority.
- Regression/native/Linux cross-build checks pass; Linux runtime and manual checks are reported separately.
- No claim of production readiness: 15-player homelab load tests and deployment/database operations remain separate roadmap work.
