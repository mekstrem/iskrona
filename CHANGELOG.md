# Changelog

## v0.5.0 — Unreleased

### Added

- Market Relay shows 5% depth prices, eligible volume and a fee-adjusted depth margin. Use `Y` / `B` to copy depth prices, or set `display.copy_price = "depth"` for automatic copy and `c`. Best prices remain the default. (#42)
- First-run EVE setup searches an offline NPC station catalog as you type. Exact names, numeric IDs and blank input for Jita 4-4 still work. (#51)
- The [user guide](docs/user-guide.md) and its screenshots are included in release archives. (#41, #59)

### Fixed

- Broker fees now apply the 100 ISK minimum per new NPC order. EVE login uses the station owner's faction for standings, and a stale fee review cannot overwrite a newer login. (#45, #47, #49, #51)
- Depth excludes bids below the exact 10% cutoff. Zero-priced orders trigger a row-specific export error. Profit examples fit at 23 rows. (#46, #58, #61)
- Market Relay retries temporary export read failures, clears retry messages after recovery and clears stale copy confirmations when no price is available. (#44, #50, #60)

### Changed

- Startup and `doctor` now use only `iskrona/config.toml`. Flat settings at that path still migrate automatically. (#48)
- Updated terminal, operating system and credential store dependencies, including `x/sys` 0.51.0, `x/ansi` 0.12.1 and `go-keyring` 0.2.9. (#55, #56, #57)

## v0.4.0 — 2026-11-08

### Added

- First-run fee setup in interactive Market Relay offers EVE SSO, manual percentages, or estimates, with a final fee review. Estimates remain labelled on the dashboard; existing and migrated configurations are not prompted. (#36)

### Changed

- Configuration decode errors identify the file and suggest `iskrona doctor`; unknown settings receive guidance about typos, newer versions, and backing up before manual edits. (#35)

## v0.3.2 — 2026-11-07

### Changed

- Updated the Market Relay dashboard and Details screenshots. (#33)

## v0.3.1 — 2026-11-07

### Changed

- Profit examples always include one unit; Details shows trade costs for an adjustable quantity, with quantity-entry help. (#19, #20, #29, #30)
- Added the `fees.buy_location` setting, defaulting to `structure`; use `npc` for NPC buy orders. (#21)
- Added ISK donation information to the README. (#32)

### Fixed

- Structure buy-order estimates now include the 0.5% SCC surcharge and a 100 ISK broker minimum per order. Dashboard margins estimate a one-unit order. (#21)
- Automatically copied prices now match the dashboard; changing the distance filter also copies a newly selected price when available. (#27, #31)
- Market folder scanning reports errors and resumes after recovery. (#22)
- Concurrent settings updates no longer overwrite each other; failed login settings saves restore previous credentials where possible. (#23, #24)
- EVE login reports saved-authorization errors instead of unnecessarily reopening browser authorization, and the callback page directs users to the terminal for the final result. (#25, #28)

## v0.3.0 — 2026-11-02

### Added

- Market Relay checks for newer stable GitHub releases in the background at startup and shows the available version and releases-page URL. Checks time out after three seconds, silently ignore failures, and skip source builds reporting `dev`. Updates must be downloaded and installed manually. (#15)

### Changed

- Reorganized keyboard help into two columns grouped by copy actions, views, distance, and app controls. Help clarifies that shortcuts require closing the help sheet and distinguishes closing a sheet from quitting the app. (#16)

## v0.2.0 — 2026-10-30

- Initial public release.
