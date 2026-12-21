# MOEX Risks engineering notes

- Keep this a local Windows x64 desktop tool. Use Go, Wails v2, embedded HTML/CSS/JS and SQLite. No listening ports, telemetry, remote scripts or account access.
- Keep the interface and user documentation in Russian. The repository is public. Do not commit portfolios, real ISS exports, personal paths, private archives, API credentials or executables. Use small synthetic test cases.
- Preserve the anonymous HTTPS-only allowlist for iss.moex.com. Keep TLS hostname and chain verification enabled. The scoped root certificate and its origin are documented in README.md.
- Use internal/iss for structured ISS pages, internal/cache for transactional storage, internal/market for units, internal/engine for pure replay, app.go for orchestration, frontend for display. Keep the financial calculations in Go.
- Keep holdings signed and use one cash account. Never silently zero missing funding, backfill missing MR1, use later information for an earlier day, or count truncated periods. Ignore entry-day funding. Compare thresholds strictly below zero. Keep the base, exclusions and crossing dates visible.
- Never describe the current margin approximation as exact exchange margin. Extend the instrument allowlist only after validating instrument-specific lots, settlement, FX, dividend and expiry rules.
- Read docs/METHOD.md before changing model behavior. Add a failing test for a bug, then fix it. Run gofmt, go test ./..., go vet ./... and the Windows production build. Use docs/WINDOWS_CHECK.md for a native smoke test. Do not auto-publish releases.
