# omi-test-station — Agent Guide

## Overview

Omi CV1 manufacturing test station. One repo, 8 binaries — each binary is a standalone CLI for one manufacturing phase. All binaries share the `station/` Go library.

| Binary | Phase | Firmware | Test Method |
|--------|-------|----------|-------------|
| `omi-provision` | Provision | none | J-Link recover → chip UID → mint serial → UICR write |
| `omi-fct` | FCT | MFG-FCT | UART autotest (28 HW tests) |
| `omi-rf` | RF | MFG-RF | UART rf_test + BLE host suite |
| `omi-acoustic` | Acoustic | MFG-ACOUSTIC | UART acoustic commands + speaker playback |
| `omi-slt` | SLT | MFG-SLT | UART SLT commands (mic→SD, mic→BLE, SD→BLE) |
| `omi-system` | System | production (golden-base) | Production feature tests (GATT, audio, DIS, time sync, battery) + OTA validation |
| `omi-flash-golden` | Flash Golden | production | J-Link flash APP+NET, verify UICR preserved |
| `omi-mfg` | Manufacturing | none | Orchestrates: Provision → FCT → Flash Golden |

## Two Build Modes

### Local Mode (development/testing)

Build locally with `make build-*`. No platform identity — dev builds only.

```bash
make build-fct STATION_ID=HAL-MAC-01 STATION_LOCATION="Lab" STATION_OPERATOR=hal \
  PROGRAM_ID=8b2b4615-a514-49a0-9913-8035af1ce623
```

Local builds lack: encryption key (AGE_PUBLIC_KEY), upload token (AUTH_TOKEN), release ID. Test results cannot be encrypted or uploaded.

### Platform Mode (AnandFactory production)

The platform builds the binary with station identity, encryption keys, and upload tokens burned in. This is the production path.

**Token roles — who does what:**

| Action | Token | Profile |
|--------|-------|---------|
| Create/publish releases | Based Hardware Inc. (product owner) | `--org based` |
| Build + download binaries | Gettop or AN&F (manufacturer/station) | `--org gettop` or `--org andf` |
| Upload test results | Station upload token (`st_` prefix) | burned into binary at build time |
| Provision API (mint serial) | Station upload token (`st_` prefix) | burned into binary at build time |

**Release flow (product owner):**

```bash
# 1. Create release — must use full commit hash, not short
anandfactory --org based releases create \
  --program-id <program_id> \
  --version v2.10.2 \
  --build-ref $(git rev-parse HEAD)

# 2. Publish (makes it available for station builds)
anandfactory --org based releases publish <release_id>
```

**Build + download flow (station/manufacturer):**

```bash
# 3. Build for target platform — uses station's build-config
anandfactory --org gettop stations build <station_id> darwin-arm64 \
  --program <program_id>

# 4. Download the built binary (zip archive)
anandfactory --org gettop stations download <station_id> darwin-arm64 \
  --program <program_id>

# 5. Extract and run
unzip station-*.zip -d ./
chmod +x omi-fct-*/omi-fct
./omi-fct-*/omi-fct describe   # verify contents
./omi-fct-*/omi-fct all        # full pipeline
```

**What the platform burns into the binary (from station build-config):**
- `STATION_ID` — station identifier (e.g., `12321560-...`)
- `STATION_LOCATION` — physical location
- `STATION_OPERATOR` — operator name
- `AGE_PUBLIC_KEY` — age encryption public key (results encrypted, only server decrypts)
- `AUTH_TOKEN` — station upload token (`st_...`)
- `UPLOAD_URL` — platform upload endpoint
- `PROGRAM_ID`, `RELEASE_ID` — traceability

## AnandFactory Platform

### CLI Config

Config: `~/.config/anandfactory/config.json`

```bash
anandfactory configure --org based --token <based_hw_token> --default
anandfactory configure --org gettop --token <gettop_token>
anandfactory configure --org andf --token <andf_token>
```

### Program IDs

| Program | ID |
|---------|-----|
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
| HAL (AN&F) | `8df6bf85-4bf0-46c5-83b0-c48d286022b9` | AN & FACTORY |
| Gettop | `12321560-c45f-4da0-a9b2-ae534753b50b` | Gettop Electroacoustics |

### Builder

The platform builder runs on triassic-4 (`100.88.68.3`). It fetches from VPS (`claude@100.125.36.102:/home/claude/git/omi-test-station.git`) at build time, checks out the ref, and runs the Makefile target. Push to VPS (`git push origin main`) is sufficient — no need to push to triassic-4 separately.

### Known Issues

- **`releases create` short hashes**: Work for branch/tag tips only (resolved via `ls-remote`). Non-tip commits need full 40-char hash (`git rev-parse HEAD`).
- **Draft releases block version reuse**: If a draft exists for a version, creating another returns 409. Delete the draft first: `anandfactory releases delete <id>`.

### Platform Build Integrity Gaps

These are frictions in the platform build pipeline — the builder doesn't inject all available integrity fields.

| # | Gap | Impact | Fix location |
|---|-----|--------|-------------|
| 1 | `RELEASE_ID` not injected | Manifest links by `release_version` string instead of UUID — fragile if version strings don't match exactly | Builder: pass `RELEASE_ID=<release_uuid>` in build_cmd |
| 2 | `HASH_APP` / `HASH_NET` not injected | Doctor shows "no hashes embedded (dev build)" WARN — firmware integrity check skipped | Builder: compute sha256 of hex files post-build and pass `HASH_APP=<sha256>` `HASH_NET=<sha256>` |
| 3 | FW_VERSION not in package-* targets | Platform builds use `PROGRAM_VERSION` but not `FW_VERSION` — FW version shows compile-time default from versions.json, not the release's firmware version | Makefile: `package-*` targets should accept `FW_VERSION` override |
| 4 | `release_version` "v" prefix mismatch | FIXED (e79a816): `ReleaseVersionString()` no longer prepends "v" — platform version sent as-is |

## Hardware Testing

### Prerequisites

- J-Link probe connected (nrfjprog)
- Device provisioned (UICR serial present) — all phases except Provision require this
- UART auto-detected from J-Link serial

### UART Responsiveness

**UART becomes unresponsive after multiple consecutive autotest runs.** Between test sessions, reset the device:

```bash
nrfjprog --reset -f NRF53 --snr <jlink_serial>
```

Wait 2-3 seconds after reset before sending UART commands.

### Flash Sequence

All phases use APPROTECT-safe nRF5340 flash:

1. Detect UICR serial → if present, use `--sectorerase` (preserves serial)
2. If no serial (fresh device), use full erase + recover
3. Flash APP core → verify
4. Flash NET core → verify (skipped for APP-only phases: RF, Acoustic)
5. Reset device

### Phase Test Requirements

| Phase | Needs Flash | Needs UART | Needs BLE Host | Needs Speaker |
|-------|-------------|------------|----------------|---------------|
| Provision | no | no | no | no |
| FCT | yes (APP+NET) | yes | no (UART BLE tests) | no |
| RF | yes (APP only) | yes | optional (BLE suite) | no |
| Acoustic | yes (APP only) | yes | no | yes (tone playback) |
| SLT | yes (APP+NET) | yes | yes (mic→BLE, SD→BLE) | yes (speech playback) |
| System | yes (golden-base APP+NET) | optional (boot log) | yes (feature tests + OTA via BLE) | yes (audio stream test) |
| Flash Golden | yes (APP+NET) | no | no | no |

### UICR Serial

Serial stored at UICR address `0x00FF8200`:
- Bytes 0-3: Magic `0x4F4D4931` ("OMI1" little-endian)
- Bytes 4-7: Length (uint32 LE)
- Bytes 8+: Serial string (ASCII)

If serial is lost (e.g., after `nrfjprog --recover`), write it back manually:

```bash
nrfjprog --memwr 0x00FF8200 --val 0x4F4D4931 -f NRF53 --snr <jlink>  # magic
nrfjprog --memwr 0x00FF8204 --val 0x00000010 -f NRF53 --snr <jlink>  # length=16
nrfjprog --memwr 0x00FF8208 --val <word1> -f NRF53 --snr <jlink>     # serial bytes 0-3 (LE)
nrfjprog --memwr 0x00FF820C --val <word2> -f NRF53 --snr <jlink>     # serial bytes 4-7 (LE)
# ... continue for remaining serial bytes
```

### Encryption

Production binaries encrypt test results with age. Dev builds (no AGE_PUBLIC_KEY) skip encryption — `--no-encrypt` flag or the error "no age public key burned into binary" is expected.

## Versioning

All versions tracked in `versions.json`:
- `station` — shared station library version
- `firmware` — firmware version built into embedded hex files
- `phases.*` — per-phase program version
- `programs.*` — program IDs on platform
- `mfg_bundle.*` — release IDs for omi-mfg sub-programs

When bumping versions: update `versions.json`, then rebuild. The Makefile reads versions from this file via `python3 -c "..."` shell calls.

## Firmware Update Workflow

FCT tests (thresholds, logic, new tests) live in the **firmware** running on the nRF5340, not in the Go station binary. The station is a dumb reader — it sends `autotest` over UART and records what the firmware prints.

### Submodules

Firmware source lives as git submodules inside this repo:

| Submodule | Path | Role |
|-----------|------|------|
| **omi-fct-firmware** | `firmware/omi-fct-firmware/` | Firmware C source — test logic, thresholds (`src/bom.h`), sensor drivers |
| **omi-cv1-bsp** | `firmware/omi-cv1-bsp/` | Board Support Package — device tree, pin config, Opus library |

VPS bare repos: `ssh://vps/home/claude/git/<name>.git`

First-time clone: `git clone --recurse-submodules <repo-url>`
After pull: `git submodule update --init`

### Build Toolchain (Mac Mini)

- **NCS v2.9.0**: `~/ncs/v2.9.0/` (Nordic Connect SDK — Zephyr RTOS + Nordic HAL)
- **Zephyr SDK 0.16.8**: `~/zephyr-sdk-0.16.8/` (cross-compiler: arm-zephyr-eabi-gcc)
- **Tools**: cmake, ninja, dtc, gperf, west (all via Homebrew)

### Steps to Update FCT Tests

```bash
# 1. Edit firmware source (inside submodule)
cd firmware/omi-fct-firmware
vi src/bom.h              # change thresholds
vi src/autotest.c         # change test logic

# 2. Build firmware + embed hex (one command)
cd ../..                  # back to station root
make fw-build-fct         # builds from submodule, copies hex to embed/

# 3. Rebuild Go station binary
make build-fct            # ~1s cached

# 4. Test on hardware
./build/omi-fct all       # flash + autotest on connected device
```

### What Changes Where

| Change | Edit | Needs FW Rebuild |
|--------|------|-----------------|
| Test threshold (e.g. mic_hum 30→50%) | `firmware/omi-fct-firmware/src/bom.h` | Yes — `make fw-build-fct` |
| New test or change test logic | `firmware/omi-fct-firmware/src/autotest.c` | Yes — `make fw-build-fct` |
| Station behavior (parsing, upload, pipeline) | `station/*.go` | No — `make build-fct` only |
| Board definition, pin mapping | `firmware/omi-cv1-bsp/` | Yes — `make fw-build-fct` |

## System Test Workflow

System tests validate **production firmware features** on the golden-base image. Unlike FCT/SLT (which use custom MFG firmware + UART), system tests run against the real shipping firmware over BLE — the same path a user's phone takes.

### Architecture

```
omi-system (Go binary)
  ├── embed/firmware/golden-base/   # production hex for J-Link flash
  ├── embed/firmware/mock/          # DFU zip for OTA validation
  └── embed/scripts/
        ├── system_test_run.py      # BLE feature tests (Python + bleak)
        ├── opus_walltime_decoder.py # Opus → WAV with wall-time alignment
        ├── ota_test_run.py         # OTA chain validation
        └── station_config.py       # shared manifest metadata
```

The Go binary orchestrates: flash golden-base → run Python feature tests → run OTA test → merge results.

### Test Flow

```
[1/3] Flash Golden-Base (J-Link)
  └── nrfjprog flash APP+NET hex → reset → wait for BLE advertising

[2/3] Production Feature Tests (BLE)
  ├── boot_log          — UART capture (optional, logging may be off)
  ├── ble_advertising   — scan for "Omi" + connect
  ├── ble_gatt_discovery — verify 7 GATT services present
  ├── ble_dis           — read Device Information (model, FW, HW rev)
  ├── ble_audio_stream  — online: subscribe notifications, capture Opus, decode WAV, transcribe
  ├── ble_time_sync     — write epoch → read back → verify ≤2s drift
  ├── offline_audio_sync — offline: disconnect → SD record → reconnect → BLE sync → decode → transcribe
  └── ble_battery       — read BAS level 0-100%

[3/3] OTA Validation (golden-base → mock)
  └── mcumgr DFU upload → nrfjprog reset → verify hash changed + DIS version
```

### Two Audio Paths Tested

| Path | Firmware behavior | Test method |
|------|-------------------|-------------|
| **Online** (real-time stream) | Mic → Opus encode → BLE GATT notify (Audio Data 19B10001) | Subscribe to audio char, capture 10s, decode Opus → WAV, transcribe via mlx_whisper |
| **Offline** (SD record + sync) | Mic → Opus encode → SD card ring buffer (when BLE disconnected) | Disconnect BLE, play speech 15s, reconnect, sync via Storage Service (30295780), decode → WAV, transcribe |

**Storage sync protocol (offline path):**
- Service UUID: `30295780-4301-EABD-2904-2849ADFEAE43`
- Write char `30295781`: send commands (CMD_RING_INFO=0x10, CMD_RING_READ=0x11, CMD_RING_ADVANCE=0x12)
- Notifications on write char: NOTIFY_INFO (0x02), NOTIFY_DATA (0x03), NOTIFY_DONE (0x04)
- Ring packets: 444 bytes each (4B timestamp + 440B packed Opus frames)
- Packed Opus format: `[1B frame_len][opus_data...]` repeated

### Steps to Update System Tests

```bash
# 1. Edit Python test script
vi cmd/omi-system/embed/scripts/system_test_run.py

# 2. Rebuild Go binary (embeds scripts)
make build-system

# 3. Test on hardware (device must have production FW flashed)
./build/omi-system run

# 4. Sync standalone copy (for direct Python testing)
cp cmd/omi-system/embed/scripts/system_test_run.py scripts/system/
```

### What Changes Where (System)

| Change | Edit | Needs Go Rebuild |
|--------|------|-----------------|
| Add/modify a BLE feature test | `cmd/omi-system/embed/scripts/system_test_run.py` | Yes — `make build-system` |
| Change Opus decoder / wall-time logic | `cmd/omi-system/embed/scripts/opus_walltime_decoder.py` | Yes — `make build-system` |
| Change OTA test (chain, hash check) | `cmd/omi-system/embed/scripts/ota_test_run.py` | Yes — `make build-system` |
| Update golden-base firmware hex | `cmd/omi-system/embed/firmware/golden-base/` | Yes — `make build-system` |
| Update mock DFU zip | `cmd/omi-system/embed/firmware/mock/` | Yes — `make build-system` |
| Change Go orchestration (step order, merge) | `cmd/omi-system/main.go` | Yes — `make build-system` |
| Station config (toml fields, manifest) | `cmd/omi-system/embed/scripts/station_config.py` | Yes — `make build-system` |

### Prerequisites (System-specific)

- **Speaker**: required for audio tests (plays reference speech clip via `afplay`)
- **BLE**: Mac host with Bluetooth (bleak library, CoreBluetooth)
- **Python deps**: `bleak`, `opuslib`, `numpy`, `pyserial` — installed in system Python
- **mlx_whisper**: `/opt/homebrew/bin/mlx_whisper` — Apple Silicon Whisper for audio transcription
- **Reference audio**: `embed/scripts/audio/conv_speech_30s.wav` — 30s speech clip played during tests

### Known Friction

| # | Issue | Impact | Workaround |
|---|-------|--------|------------|
| 1 | macOS CoreBluetooth caches stale device names by address | BLE scan finds "Omi FCT" name from previous MFG flash, rejects it | Use `advertisement_data.local_name` from packet, not `device.name` |
| 2 | J-Link VCOM DTR line resets nRF53 | Opening pyserial with default DTR=True restarts device mid-test | Set `ser.dtr = False; ser.rts = False` before `ser.open()` |
| 3 | CoreBluetooth `CentralManagerDelegate` binds to first event loop | Second `asyncio.run()` with BleakScanner returns empty | Run independent BLE ops in subprocess isolation |
| 4 | T5838 AAD silences mic during quiet periods | Audio test captures 0 frames if no sound playing | Play speech WAV via speaker during capture; SKIP (not FAIL) on 0 frames |
| 5 | BLE advertising window is 20s on fresh boot | Slow scan + connect misses the window | Reset via nrfjprog right before scan; minimize dead time |
| 6 | `mlx_whisper` not available at Gettop factory | Transcription test cannot run | Transcription is best-effort — decode + frame count is the gate, transcription validates but doesn't block |
| 7 | SD card remount delay after BLE reconnect | Storage sync CMD_RING_INFO returns NOT_READY | Firmware waits up to 5s (STORAGE_SD_READY_TIMEOUT_MS); test waits 3s before first command |

## Formatting

| Language | Command |
|----------|---------|
| Go | `gofmt -w <files>` |
| Python | `black --line-length 120 --skip-string-normalization <files>` |

## Testing

```bash
make build-all              # compile check — all 8 binaries
go vet ./...                # static analysis
./build/omi-fct describe    # verify embedded contents
./build/omi-mfg describe    # verify all 3 sub-programs
```

Hardware tests are the primary verification — run on a real board with J-Link probe.
