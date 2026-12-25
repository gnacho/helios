# Roadmap

This is a personal project. The roadmap reflects the direction I have in mind,
not promises or dates. The four phases below are done. What comes next lives
in the [issues](https://github.com/gnacho/helios/issues) rather than in a new
phase.

| Phase | Focus | Status |
|---|---|---|
| 1 | Live read-only panel (production vs consumption) | Done |
| 2 | Real backend, multi-user, history, battery, alerts, PWA, hardening | Done (~0.6.x) |
| 3 | Configurable hardware (still under HAOS) | Done (0.7.x) |
| 4 | Multi-installation: a hub that brings several Helios together via API | Done (1.5 to 1.13) |

## Phase 3: Configurable hardware, still under HAOS

The installation topology (inverters, panels, battery, grid source) and the
HAOS sensor mapping used to be hardcoded for one setup. Since 0.7.x it is
resolved from `install_config` (a JSON in the kv store) and can be edited
without touching code:

- N inverters (each with its own power/energy sensors and units), optional
  battery with language-neutral charge/discharge states, and a configurable
  grid source: the Solis Cloud scraper **or** plain grid sensors.
- `GET /api/install` returns the resolved topology + entities; the UI reads it
  instead of hardcoding entity IDs.
- Fresh installs get a generic profile (no scraper); existing installs keep
  the legacy Solis/Fox/scraper profile automatically, so nothing breaks.

HAOS stays the source of truth for live data: Helios consumes, it does not
talk to the inverters directly. The topology is editable from Settings
(admin) since 0.7.2, no code or env changes required.

## Phase 4: Multi-installation

There were two ways to do it: one Helios talking to several HAOS instances, or
several Helios instances exposing their data over an API and one of them
aggregating. It went the second way. Each installation keeps its own Helios,
its own database and its own Home Assistant, and an instance started with
`HELIOS_MODE=hub` brings them together. Tracked in issue #43.

- **1.5**: the hub mode and its board, one card per installation, read over
  `GET /api/site/summary` with a read token.
- **1.7**: push mode, for installations behind CGNAT that post their summary
  to the hub with outbound connections only.
- **1.10**: every installation in full inside the hub, with its today,
  inverters, battery, history and charger pages.
- **1.12**: the hub takes the whole screen, and an admin can drive the
  chargers of an installation from it.
- **1.13**: a global summary with combined figures, the installation settings
  editable from the hub, and the charger page at parity with the local one.

Reading needs a token with read scope. Anything that changes something
(chargers, photos, settings) needs a token with write scope that belongs to an
admin of the installation. Operating details are in
[docs/operations.md](docs/operations.md#hub-mode).
