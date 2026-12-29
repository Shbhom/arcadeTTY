# ArcadeTTY Development Progress

| ID | Task | Status | Dependencies | Tests completed | Remaining issues |
|---|---|---|---|---|---|
| GT-001 | Inspect Dino and Sharpshooter UI data | Complete | — | Source inspection | None |
| GT-002 | Create template schemas | Complete | GT-001 | `go test ./internal/gametemplate` | — |
| GT-003 | Separate static/dynamic/platform data | Partial | GT-002 | Source inspection | Context presence protocol pending |
| GT-004 | Validate schemas represent both games | Complete | GT-002, GT-003 | Schema construction/layout tests | — |
| GT-005–GT-015 | Shared rendering and responsive layout | Partial | GT-002 | Package tests; build passed | Display-width and framebuffer coverage pending |
| GT-016–GT-020 | Dino migration and verification | Partial | GT-005–GT-015 | Targeted tests/build passed | Shared start/result now wired; behavioral/manual verification pending |
| GT-021–GT-025 | Sharpshooter migration and verification | Partial | GT-005–GT-015 | Targeted tests/build passed | Shared start/result now wired; context/manual verification pending |
| GT-026–GT-027 | Cross-game/regression verification | Pending | GT-016–GT-025 | Baseline build; targeted race tests | Full suite pending |
| SDK-001–SDK-006 | Public SDK and external example | Partial | GT-026–GT-027 | SDK package tests/build passed | Game adoption and external fixture pending |

## Baseline

- `go build ./...` — passed
- `go test -race ./internal/gamestart ./games/... ./internal/arcade -count=1 -timeout 180s` — passed
- Linux production integration — not run on macOS
