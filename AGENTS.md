# omi-test-station — Agent Guide

## Overview

Omi CV1 manufacturing test station. One repo, 8 binaries. Each binary maps 1:1 to an ANF platform program. Phases are reusable test logic — a binary can compose multiple phases. All share the `station/` Go library.

| Binary | ANF Program | Phases | Test Method |
|--------|------------|--------|-------------|
| `omi-provision` | Provision | provision | J-Link recover → chip UID → mint serial → UICR write |
| `omi-fct` | FCT | fct | UART autotest (28 HW tests) |
| `omi-rf` | RF | rf | UART rf_test + BLE host suite |
| `omi-acoustic` | Acoustic | acoustic | UART acoustic + speaker playback |
| `omi-slt` | SLT | slt | UART SLT (mic→SD, mic→BLE, SD→BLE) |
| `omi-system` | System | system | BLE host tests (GATT, audio, DIS, OTA) on production FW |
| `omi-flash-golden` | Flash Golden | flashgolden | J-Link flash APP+NET, verify UICR preserved |
| `omi-mfg` | Manufacturing | provision → system → flashgolden | Composite program: runs 3 phases, uploads one merged report |

## CLI

Every binary has one pipeline command: `run`. It does flash → test → encrypt → upload.

```bash
omi-fct run                   # full pipeline
omi-fct run --no-flash        # skip flash, test only
omi-fct run --no-upload       # skip upload
omi-fct run --no-encrypt      # skip encryption
omi-fct describe              # show build info
omi-fct doctor                # check prerequisites
```

## Build Modes

Two modes, baked at compile time via `BuildMode` ldflags:

| | Local (default) | Platform (`BuildMode=platform`) |
|---|---|---|
| Purpose | Dev bench | Factory floor (AnandFactory) |
| Encrypt | skipped | age X25519 (`ANFPublicKey`) |
| Upload | skipped | via ANF Go SDK (`ANFToken`) |
| Identity | `STATION_ID` override | burned by platform build |

### Build-Time Variables (15 total)

**Local (8)** — always present:

| Var | Makefile override | Purpose |
|-----|-------------------|---------|
| `StationID` | `STATION_ID` | Station identifier |
| `StationLocation` | `STATION_LOCATION` | Physical location |
| `StationOperator` | `STATION_OPERATOR` | Operator name |
| `BoardRev` | `BOARD_REV` | Hardware revision (e.g. "5.0") from `station.board_revision`, written to UICR during provisioning |
| `GitSHA` | (auto) | Git commit hash |
| `AppHash` | (auto) | sha256 of embedded APP hex |
| `NetHash` | (auto) | sha256 of embedded NET hex |
| `Version` | (from `programs.<phase>.version`) | Program version |

**Platform (7)** — only meaningful when `BuildMode=platform`:

| Var | Makefile override | Purpose |
|-----|-------------------|---------|
| `BuildMode` | `BUILD_MODE` | `"platform"` or empty |
| `ANFBaseURL` | `ANF_BASE_URL` | Platform URL |
| `ANFProgramID` | `ANF_PROGRAM_ID` | Program UUID |
| `ANFToken` | `ANF_TOKEN` | Auth token |
| `ANFPublicKey` | `ANF_PUBLIC_KEY` | age encryption key |
| `ANFProductID` | `ANF_PRODUCT_ID` | Product UUID (provisioning) |
| `ANFRevisionID` | `ANF_REVISION_ID` | Revision UUID (provisioning) |

### Key functions

- `IsPlatformMode()` — returns true when `BuildMode == "platform"`
- `Platform()` — lazy-initialized AnandFactory Go SDK client singleton

## Makefile Workflow

The Makefile is the single interface for all development, deployment, and maintenance. Run `make` (no args) to see the full help.

### Layer 1 — Daily Workflow (3 commands)

```bash
make dev PROGRAM=fct                    # build + run on hardware + report
make dev PROGRAM=fct NO_FLASH=1         # re-run without flashing
make deploy PROGRAM=fct                 # push → build → test on hardware (draft)
make promote PROGRAM=fct                # publish draft to manufacturers
```

This is what you type 95% of the time. `dev` for local iteration, `deploy` to ship to platform, `promote` to publish.

### Layer 2 — Diagnostics

```bash
make doctor                           # check Go, Python, J-Link, UART
make mode                             # show build mode + station config
make status PROGRAM=fct                 # show latest platform release
make report-preview                   # preview report from latest run
```

### Layer 3 — Maintenance

```bash
make build-all                        # compile all binaries
make programs-sync                    # sync build configs to platform
make firmware-build-fct               # build test firmware + embed hex
make update-golden-fw VERSION=3.0.24  # update golden production firmware
make companion-build                  # build companion APK (requires VPS)
```

### Design Principles

- **`config.yaml` is the only file you edit** — versions, program IDs, instruments, station identity. Makefile reads everything from there.
- **Program name everywhere, UUID nowhere** — `PROGRAM=fct` maps to the program UUID internally. You never type a UUID.
- **Guard rails built into deploy** — uncommitted changes? blocked. Program not in config.yaml? blocked. Version exists? error with guidance.
- **Internal targets prefixed with `_`** — `_deploy-push`, `_deploy-build` etc. exist but aren't in `make help`.

## AnandFactory Platform

### CLI Config

```bash
anandfactory configure --org based --token <token> --default
anandfactory configure --org gettop --token <token>
```

### Programs

| Program | Program ID |
|---------|-----------|
| Provision | `f7dc6a58-d754-4699-9890-207fd65735f5` |
| FCT | `8b2b4615-a514-49a0-9913-8035af1ce623` |
| RF | `e096e63c-ee86-421d-a8f1-7894396ac479` |
| Acoustic | `0ca194b4-1d47-411f-a5ca-4354df503cb4` |
| SLT | `63e1d035-55a8-4f94-b9f7-5a2b85c6450c` |
| System | `e0da1973-c3e2-412f-8d00-8c5d3223d0d9` |
| Flash Golden | `c5d1347c-f0b6-45db-aa51-3073c2a6b82e` |
| Manufacturing | `2dfa1489-56c3-4b68-a0d1-a3874287bac5` |

### Stations

| Station | ID | Org |
|---------|-----|-----|
| HAL | `8df6bf85-4bf0-46c5-83b0-c48d286022b9` | AN & FACTORY |
| Gettop | `12321560-c45f-4da0-a9b2-ae534753b50b` | Gettop Electroacoustics |

### Three-Command Workflow

The primary workflow for shipping firmware test binaries (see Makefile Layer 1).

```bash
# 1. Develop locally — build + run on hardware + auto-generate WATS report
make dev PROGRAM=fct
make dev PROGRAM=fct NO_FLASH=1          # skip flash, test only

# 2. Deploy to platform — push → draft release → build → download → run on hardware
#    Release stays DRAFT (invisible to manufacturers) until you promote.
make deploy PROGRAM=mfg

# 3. After verifying the report, publish to manufacturers
make promote PROGRAM=mfg

# Check release status anytime
make status PROGRAM=fct
```

### Deploy Details

`make deploy` runs these steps in order. If any step fails, the chain stops.

| Step | Target | What it does |
|------|--------|--------------|
| 1 | `_deploy-push` | `git push origin main --tags` to VPS bare repo |
| 2 | `_deploy-release` | Create a DRAFT release on the platform (version must not exist yet) |
| 3 | `_deploy-build` | Trigger platform build on triassic-4 (clones from VPS, cross-compiles) |
| 4 | `_deploy-download` | Download built binary from platform |
| 5 | `_deploy-run` | Run on hardware with `OMI_CONFIG` pointing to local `config.yaml` |

**Before running `make deploy`:**
- `config.yaml` must have the program under `programs.<program>` with `id` + `version` — this is where `deploy` reads the program UUID and version from
- Code must be committed and pushed to VPS. `_deploy-push` does this, but stale local tags can cause conflicts (fix: `git tag -d <stale-tag>` first)
- The version in `programs.<program>.version` must be new for that program. The platform rejects duplicate versions. To redo a deploy: bump the version in config.yaml, or delete the existing draft via `anandfactory releases delete <id>`

**If deploy failed:**
- **Version exists (409):** Delete the stale draft, then re-run full `make deploy`
  ```bash
  anandfactory releases list <program-id> --limit 3   # find the draft ID
  anandfactory releases delete <draft-id>              # delete it
  make deploy PROGRAM=fct                                # re-run
  ```
- **Push rejected:** `git pull --rebase` then re-run `make deploy`
- **Runtime crash:** Fix the code, bump version in `programs.<program>.version`, commit, re-deploy
- **Build error:** Check with `anandfactory tasks get <task-id>` to see the full error

Always re-run the full `make deploy` chain — don't call `_deploy-*` steps individually.

### Other Platform Operations

```bash
make status PROGRAM=fct                  # show latest release for a program
make programs-sync                     # sync build configs to platform
make report-preview RUN_DIR=runs/...   # preview ANF report locally
```

Builder runs on triassic-4, fetches from VPS bare repo (`ssh://vps/home/claude/git/omi-test-station.git`). Push to VPS is sufficient.

## Where to Edit

| Change | Edit | Rebuild |
|--------|------|---------|
| Test threshold (FCT) | `firmware/omi-fct-firmware/src/bom.h` | `make firmware-build-fct && make build-fct` |
| UART test logic | `firmware/omi-<phase>-firmware/src/` | `make firmware-build-<phase> && make build-<program>` |
| BLE host tests (RF) | `phases/rf/embed/scripts/ble_mfg_suite.py` | `make build-rf` |
| System test scripts | `phases/system/embed/scripts/` | `make build-system` |
| Phase logic (Go) | `phases/<phase>/phase.go` | `make build-<program>` |
| Station library (Go) | `station/*.go` | `make build-<program>` |
| Golden firmware | `phases/flashgolden/embed/` | `make update-golden-fw VERSION=x.y.z` |

### Firmware Submodules

| Submodule | Path |
|-----------|------|
| omi-fct-firmware | `firmware/omi-fct-firmware/` |
| omi-rf-firmware | `firmware/omi-rf-firmware/` |
| omi-acoustic-firmware | `firmware/omi-acoustic-firmware/` |
| omi-slt-firmware | `firmware/omi-slt-firmware/` |
| omi-cv1-bsp | `firmware/omi-cv1-bsp/` (shared board def + Opus) |

Build: `make firmware-build-<phase>` (needs NCS v2.9.0 + Zephyr SDK 0.16.8)

## Hardware Testing

### Prerequisites

- J-Link probe connected (nrfjprog)
- Device provisioned (UICR serial) — all phases except Provision require this

### Phase Requirements

| Phase | Flash | UART | BLE Host | Speaker |
|-------|-------|------|----------|---------|
| Provision | no | no | no | no |
| FCT | APP+NET | yes | no | no |
| RF | APP only | yes | optional | no |
| Acoustic | APP only | yes | no | yes |
| SLT | APP+NET | yes | yes | yes |
| System | APP+NET (golden) | optional | yes | yes |
| Flash Golden | APP+NET | no | no | no |

### Flash Sequence

APPROTECT-safe nRF5340 flash:
1. Detect UICR serial → if present, `--sectorerase` (preserves serial)
2. If fresh device, full erase + recover
3. Flash APP → verify → Flash NET → verify → reset

### Known Issues

| Issue | Affects | Fix |
|-------|---------|-----|
| UART unresponsive after multiple runs | FCT/RF/Acoustic/SLT | `nrfjprog --reset` between sessions |
| CoreBluetooth caches stale names | RF/SLT/System | Use `advertisement_data.local_name` |
| J-Link VCOM DTR resets nRF53 | All UART | `ser.dtr = False; ser.rts = False` before open |
| T5838 AAD silences mic in quiet | Acoustic/SLT/System | Play speech WAV; SKIP on 0 frames |
| BLE advertising window is 20s | RF/SLT/System | Reset via nrfjprog before scan |

## Config Files

| File | Contents | Who edits |
|------|----------|-----------|
| `config.yaml` | **Source of truth** — station-first schema. Programs (`programs.<program>.id` + `programs.<program>.version`), station identity + platform refs (`station.*`), instruments, calibration. `make deploy` reads program UUID and version from here. When adding a new program: add a `programs.<program>` entry with `id` + `version`. | Dev (bump versions on release), Platform ops (program IDs) |
| `docs/ble-protocol.md` | Omi CV1 BLE protocol spec — all 12 services, online/offline audio paths, ring buffer sync, AAD, connection lifecycle. Line-by-line firmware source citations. Source of truth for system tests. | Dev (update on FW version bump) |
| `docs/hardware-protocol.md` | Omi CV1 hardware protocol — schematics, BOM, FICR/UICR memory map, J-Link/SWD, UART autotest protocol, component test map, power architecture. Citations to `omi/hardware/consumer/` schematics, BOM, and nRF5340 datasheet. | Dev (update on HW revision) |


## Formatting

| Language | Command |
|----------|---------|
| Go | `gofmt -w <files>` |
| Python | `black --line-length 120 --skip-string-normalization <files>` |

## Testing

```bash
make build-all              # compile all binaries
go vet ./...                # static analysis
./build/omi-fct describe    # verify embedded contents
```

Hardware tests are the primary verification — run on a real board with J-Link probe.
