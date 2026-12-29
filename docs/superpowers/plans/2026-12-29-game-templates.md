# Game Templates Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Provide reusable, engine-independent game presentation schemas and safe layout primitives for ArcadeTTY.

**Architecture:** Keep data schemas in `internal/gametemplate`, with pure layout calculations independent of Glonk. Preserve existing game loops and migrate presentation incrementally; rendering adapters follow only where the existing engine API makes that practical.

**Tech Stack:** Go 1.27, standard library, existing Glonk engine.

**Spec:** User-provided ArcadeTTY Section 11 requirements.

## Global Constraints

- Preserve gameplay, scoring, timeout lifecycle, and platform security.
- Do not add dependencies.
- Do not serialize schema values during game frames.
- Layout must tolerate zero, narrow, and short terminal dimensions.

## Review Focus

- Personal-best score `0` must remain distinguishable from missing data; test with pointer presence.
- Long labels and values must be clipped safely; test narrow layout.
- Empty statistics must produce a valid minimal panel.
- Invalid terminal dimensions must not yield negative coordinates.
- Arbitrary statistics must not require game-specific renderer branches.

### Task 1: Schema and pure layout package

**Files:**
- Create: `internal/gametemplate/schema.go`
- Create: `internal/gametemplate/layout.go`
- Test: `internal/gametemplate/layout_test.go`
- Create/update: `docs/development-progress.md`

**Interfaces:**
- `Control`, `Statistic`, `GameInfo`, `StartScreen`, `HUD`, `ScoreSummary`, `ResultScreen`
- `PanelSize`, `Center`, `Clip`, `HUDLayout`, `ResultLayout`

- [ ] Add failing unit tests covering schema construction and all review-focus layout cases.
- [ ] Implement minimal structs and deterministic layout helpers using rune/display-width-safe behavior available without new dependencies.
- [ ] Run `go test ./internal/gametemplate`.
- [ ] Record GT-001 through GT-004 status in the progress checklist.

### Task 2: Shared Glonk rendering primitives

**Files:**
- Create: `internal/gametemplate/glonk/renderer.go`
- Test: `internal/gametemplate/glonk/renderer_test.go`

- [ ] Add tests for bounded text, centered content, empty HUD and arbitrary statistic rows.
- [ ] Implement reusable panel, text, HUD, controls footer and result rendering primitives.
- [ ] Reuse `gamestart.Countdown` status and `LayoutStartScreen`; do not create another timer.
- [ ] Run package tests and `gofmt`.

### Task 3: Migrate Dino and Sharpshooter presentation

**Files:**
- Modify: `games/dino/main.go`
- Modify: `games/sharpshooter/main.go`
- Add focused tests only if extracted logic needs coverage.

- [ ] Populate shared schemas from each game's existing metadata, controls, HUD and result values.
- [ ] Replace only duplicated generic rendering; retain world rendering and input/scoring behavior.
- [ ] Verify game builds and existing arcade/gamestart tests pass.

### Task 4: Regression verification

- [ ] Run `go test -race ./... -count=1 -timeout 180s`.
- [ ] Run `go vet ./...`, native and Linux-targeted builds/vet, and `git diff --check`.
- [ ] Mark Section 11 status accurately; document unavailable Linux/manual checks.
