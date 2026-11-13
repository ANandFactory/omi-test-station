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
| 1 | ~~`RELEASE_ID` not injected~~ | FIXED: builder injects `PROGRAM_RELEASE_ID` env var | Makefile: read `PROGRAM_RELEASE_ID` (not `RELEASE_ID`) |
| 2 | `HASH_APP` / `HASH_NET` not injected | Doctor shows "no hashes embedded (dev build)" WARN — firmware integrity check skipped | Builder: compute sha256 of hex files post-build and pass `HASH_APP=<sha256>` `HASH_NET=<sha256>` |
| 3 | FW_VERSION not in package-* targets | Builder passes `PROGRAM_VERSION` (release version), not `FW_VERSION` (firmware binary version). These are separate concepts. | Makefile: read FW_VERSION from versions.json directly |
| 4 | ~~`release_version` "v" prefix mismatch~~ | FIXED (e79a816): `ReleaseVersionString()` no longer prepends "v" — platform version sent as-is |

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

## Phase Workflows

Every test phase follows the same pattern: **edit → build → test on hardware → release**. The difference is *where you edit* and *what gets rebuilt*.

### Quick Reference — Where to Edit What

| Phase | Test logic lives in | Scripts | Build command | Run command |
|-------|-------------------|---------|---------------|-------------|
| **FCT** | `firmware/omi-fct-firmware/src/` (C) | — | `make fw-build-fct && make build-fct` | `./build/omi-fct all` |
| **RF** | `firmware/omi-rf-firmware/src/rf_test.c` (C) + `cmd/omi-rf/embed/scripts/ble_mfg_suite.py` (Python BLE host) | `scripts/rf/` | `make fw-build-rf && make build-rf` | `./build/omi-rf all` |
| **Acoustic** | `firmware/omi-acoustic-firmware/src/acoustic_test.c` (C) | `scripts/acoustic/` | `make fw-build-acoustic && make build-acoustic` | `./build/omi-acoustic all` |
| **SLT** | `firmware/omi-slt-firmware/src/slt.c` (C) | `scripts/slt/` | `make fw-build-slt && make build-slt` | `./build/omi-slt all` |
| **System** | `cmd/omi-system/embed/scripts/system_test_run.py` (Python BLE host) | `scripts/system/` | `make build-system` | `./build/omi-system run` |

### Universal Steps (all phases)

```bash
# 1. Edit test logic (see table above for the right file)
# 2. Build
make fw-build-<phase>   # compile firmware (skip for System — no custom FW)
make build-<phase>       # rebuild Go binary (embeds FW hex + scripts)
# 3. Test on hardware
./build/omi-<phase> all  # flash + run on connected device (System uses "run")
# 4. Sync standalone script copy (if phase has Python scripts)
cp cmd/omi-<phase>/embed/scripts/*.py scripts/<phase>/
# 5. Release to platform
make push                # push to VPS git
anandfactory --org based releases create --program-id <id> --version <ver> --build-ref $(git rev-parse HEAD)
anandfactory --org based releases publish <release_id>
anandfactory --org gettop stations build <station_id> darwin-arm64 --program <program_id>
```

### Firmware Submodules

Test logic for FCT/RF/Acoustic/SLT runs on the nRF5340. The Go station binary is a dumb runner — it flashes, sends UART commands, and records output.

| Submodule | Path | Key source files |
|-----------|------|-----------------|
| **omi-fct-firmware** | `firmware/omi-fct-firmware/` | `src/autotest.c` (test logic), `src/bom.h` (thresholds), `src/shell_*.c` (per-subsystem) |
| **omi-rf-firmware** | `firmware/omi-rf-firmware/` | `src/rf_test.c` (DTM, BLE scan/TX) |
| **omi-acoustic-firmware** | `firmware/omi-acoustic-firmware/` | `src/acoustic_test.c` (PDM capture, tone analysis) |
| **omi-slt-firmware** | `firmware/omi-slt-firmware/` | `src/slt.c` (mic→SD, mic→BLE, SD→BLE paths), `src/shell_sd.c` |
| **omi-cv1-bsp** | `firmware/omi-cv1-bsp/` | Board definition, pin config, Opus 1.2.1 library (shared by all) |

VPS bare repos: `ssh://vps/home/claude/git/<name>.git`

First-time clone: `git clone --recurse-submodules <repo-url>`
After pull: `git submodule update --init`

### Build Toolchain (Mac Mini)

- **NCS v2.9.0**: `~/ncs/v2.9.0/` (Nordic Connect SDK)
- **Zephyr SDK 0.16.8**: `~/zephyr-sdk-0.16.8/` (arm-zephyr-eabi-gcc)
- **Tools**: cmake, ninja, dtc, gperf, west (all via Homebrew)

### FCT — Functional Component Test

UART-based hardware tests (28 subsystems). Station sends `autotest` command, firmware runs all tests, prints structured results.

**Key files:**
- `firmware/omi-fct-firmware/src/bom.h` — thresholds (resistor values, voltage limits, MAC format)
- `firmware/omi-fct-firmware/src/autotest.c` — test sequencing and pass/fail logic
- `firmware/omi-fct-firmware/src/shell_*.c` — per-subsystem test commands (mic, ble, sd, flash, imu, etc.)

**What changes where:**

| Change | Edit | Rebuild |
|--------|------|---------|
| Test threshold (e.g. mic_hum 30→50%) | `firmware/omi-fct-firmware/src/bom.h` | `make fw-build-fct && make build-fct` |
| New test or change test logic | `firmware/omi-fct-firmware/src/autotest.c` | `make fw-build-fct && make build-fct` |
| Station behavior (parsing, upload) | `station/*.go` | `make build-fct` only |
| Board definition, pin mapping | `firmware/omi-cv1-bsp/` | `make fw-build-fct && make build-fct` |

### RF — Radio Frequency Test

UART-based RF tests (DTM, BLE scan, TX power) + optional BLE host suite from Mac.

**Key files:**
- `firmware/omi-rf-firmware/src/rf_test.c` — DTM commands, BLE scan, TX test
- `cmd/omi-rf/embed/scripts/ble_mfg_suite.py` — BLE host tests (throughput, PER, stability, bond)
- `scripts/rf/rf_test_run.py` — standalone RF test runner

**What changes where:**

| Change | Edit | Rebuild |
|--------|------|---------|
| RF test logic (DTM, scan, TX) | `firmware/omi-rf-firmware/src/rf_test.c` | `make fw-build-rf && make build-rf` |
| BLE host suite (throughput, PER) | `cmd/omi-rf/embed/scripts/ble_mfg_suite.py` | `make build-rf` only |

### Acoustic — Audio Quality Test

UART-based acoustic capture + Mac-side tone/speech analysis. Requires speaker playing test tones.

**Key files:**
- `firmware/omi-acoustic-firmware/src/acoustic_test.c` — PDM mic capture, PCMBIN2 output
- `scripts/acoustic/acoustic_test_run.py` — tone playback + SNR analysis
- `scripts/acoustic/audio_comparative_analysis.py` — speech correlation analysis
- `cmd/omi-acoustic/embed/tone_1khz_5s.wav` — embedded reference tone

**What changes where:**

| Change | Edit | Rebuild |
|--------|------|---------|
| Mic capture format or firmware commands | `firmware/omi-acoustic-firmware/src/acoustic_test.c` | `make fw-build-acoustic && make build-acoustic` |
| Tone analysis thresholds | `scripts/acoustic/acoustic_test_run.py` | `make build-acoustic` only |
| Reference tone WAV | `cmd/omi-acoustic/embed/tone_1khz_5s.wav` | `make build-acoustic` only |

### SLT — System Level Test

Tests the 3 production audio paths (mic→SD, mic→BLE, SD→BLE) using MFG SLT firmware + BLE host. Requires speaker playing speech clip.

**Key files:**
- `firmware/omi-slt-firmware/src/slt.c` — Opus encode paths, ring buffer write/read, BLE transport
- `firmware/omi-slt-firmware/src/shell_sd.c` — SD card commands
- `scripts/slt/slt_ble_central.py` — BLE host: subscribe audio, receive SD→BLE sync
- `cmd/omi-slt/embed/conv_speech_5s.wav` — embedded reference speech (5s)

**What changes where:**

| Change | Edit | Rebuild |
|--------|------|---------|
| Audio path logic (encode, buffer, transport) | `firmware/omi-slt-firmware/src/slt.c` | `make fw-build-slt && make build-slt` |
| BLE host capture/decode | `scripts/slt/slt_ble_central.py` | `make build-slt` only |
| Frame count thresholds | `scripts/slt/slt_full_run.py` | `make build-slt` only |

### System — Production Feature Test

Tests the **real production firmware** over BLE — the same path a user's phone takes. No custom MFG firmware. Flashes golden-base hex, then validates features + OTA.

**Key files:**
- `cmd/omi-system/embed/scripts/system_test_run.py` — BLE feature tests (GATT, audio, DIS, time sync, battery)
- `cmd/omi-system/embed/scripts/opus_walltime_decoder.py` — Opus → WAV with wall-time alignment
- `cmd/omi-system/embed/scripts/ota_test_run.py` — OTA chain validation (golden-base → mock)
- `cmd/omi-system/embed/firmware/golden-base/` — production hex files
- `cmd/omi-system/embed/firmware/mock/` — DFU zip for OTA target
- `cmd/omi-system/embed/scripts/audio/conv_speech_30s.wav` — reference speech for audio tests

**Test flow:**

```
[1/3] Flash Golden-Base (J-Link) → reset → wait for BLE advertising
[2/3] Production Feature Tests (BLE):
      boot_log → ble_advertising → ble_gatt_discovery → ble_dis →
      ble_audio_stream (online + transcribe) → ble_time_sync →
      offline_audio_sync (SD record + BLE sync + transcribe) → ble_battery
[3/3] OTA Validation: mcumgr DFU upload → verify hash + DIS version
```

**Two audio paths tested:**

| Path | How it works | Test method |
|------|-------------|-------------|
| **Online** | Mic → Opus → BLE GATT notify (19B10001) | Subscribe, capture 10s, decode Opus → WAV, transcribe via platform STT |
| **Offline** | Mic → Opus → SD ring buffer (BLE disconnected) | Disconnect, play speech 15s, reconnect, sync via Storage Service (30295780), decode → WAV, transcribe via platform STT |

**What changes where:**

| Change | Edit | Rebuild |
|--------|------|---------|
| Add/modify a BLE feature test | `cmd/omi-system/embed/scripts/system_test_run.py` | `make build-system` |
| Opus decoder / wall-time logic | `cmd/omi-system/embed/scripts/opus_walltime_decoder.py` | `make build-system` |
| OTA test (chain, hash check) | `cmd/omi-system/embed/scripts/ota_test_run.py` | `make build-system` |
| Update golden-base firmware | `cmd/omi-system/embed/firmware/golden-base/` | `make build-system` |
| Update mock DFU zip | `cmd/omi-system/embed/firmware/mock/` | `make build-system` |
| Go orchestration (step order, merge) | `cmd/omi-system/main.go` | `make build-system` |

### Prerequisites by Phase

| Requirement | FCT | RF | Acoustic | SLT | System |
|-------------|-----|-----|----------|-----|--------|
| J-Link probe | yes | yes | yes | yes | yes |
| UART (J-Link VCOM) | yes | yes | yes | yes | optional |
| BLE host (Mac + bleak) | no | optional | no | yes | yes |
| Speaker | no | no | yes | yes | yes |
| anandfactory CLI (STT) | no | no | no | no | yes |
| Python deps | no | optional | yes | yes | yes |

### Known Friction

| # | Issue | Affects | Workaround |
|---|-------|---------|------------|
| 1 | CoreBluetooth caches stale device names | RF/SLT/System BLE | Use `advertisement_data.local_name` from packet, not `device.name` |
| 2 | J-Link VCOM DTR resets nRF53 | All UART phases | Set `ser.dtr = False; ser.rts = False` before `ser.open()` |
| 3 | ~~CoreBluetooth binds to first event loop~~ | ~~SLT/System~~ | RESOLVED: persistent single-connection pattern replaces subprocess isolation |
| 4 | T5838 AAD silences mic during quiet | Acoustic/SLT/System | Play speech WAV via speaker; SKIP (not FAIL) on 0 frames |
| 5 | BLE advertising window is 20s | RF/SLT/System | Reset via nrfjprog right before scan; minimize dead time |
| 6 | ~~mlx_whisper not at Gettop factory~~ | ~~System~~ | RESOLVED: platform STT via anandfactory CLI replaces local whisper |
| 7 | SD card remount delay after BLE reconnect | System offline | Firmware waits 5s; test retries ring info 3x with 2s delay |
| 8 | UART unresponsive after multiple runs | FCT/RF/Acoustic/SLT | `nrfjprog --reset` between sessions |
| 9 | ~~Mac Mini speaker routing resets~~ | ~~Acoustic/SLT/System~~ | RESOLVED: `SwitchAudioSource` called in main() before tests |
| 10 | ~~BLE connection drops after GATT discovery~~ | ~~System (audio stream)~~ | RESOLVED: `_ensure_connected()` + `_reconnect()` + retry with service discovery verification |
| 11 | mcumgr BLE connect timeout after flash | System (OTA) | mcumgr `image list` fails 2x with "Failed to connect to peer after 1m0s" after golden-base flash. BT toggle + longer settle + retry needed |
| 12 | ~~**PLATFORM**: `RELEASE_ID` not injected by builder~~ | ~~All platform builds~~ | RESOLVED: builder injects `PROGRAM_RELEASE_ID` (not `RELEASE_ID`). Makefile should read this env var. |
| 13 | **PLATFORM**: `HASH_APP`/`HASH_NET` not injected by builder | All platform builds | Not computed by builder. `describe` shows "No hashes embedded (dev build)". Needs builder-side change. |
| 14 | **PLATFORM**: FW_VERSION not propagated in package targets | All platform builds | Builder passes `PROGRAM_VERSION` (release version), not `FW_VERSION` (firmware binary version from versions.json). These are separate concepts — Makefile must read FW_VERSION from versions.json itself. |
| 15 | **`release_version` "v" prefix mismatch on local runs** | System (manual upload) | `versions.json` stores `2.15.0` (no "v"), Go writes that to manifest. Platform releases use `v2.15.0`. Manual uploads 422. Fix: `ReleaseVersionString()` should prepend "v" when sourcing from versions.json, or versions.json should store with "v" prefix. Platform builds unaffected (builder injects correct value). |
| 16 | **`serial_number` empty in merged manifest** | System | Python BLE manifest writes `"serial"` field, Go merge reads `base["serial_number"]`. Field name mismatch → empty serial in final manifest. WATS report shows chip UID instead of human-readable serial. Fix: Go `mergeRunResults` should read `base["serial"]` or Python should write `serial_number`. |
| 17 | **No Makefile targets for upload/render** | All phases | No `af-upload` or `af-render` targets. Manual CLI invocations needed for `anandfactory stations upload-run` and `anandfactory reports render`. |
| 18 | **`af-pipeline` stops at `af-run` — no upload** | All phases | `af-pipeline` does push→release→build→download→run but doesn't upload results afterward. Full e2e pipeline should optionally upload after a successful run. |
| 19 | **`versions.json` inconsistent "v" prefix** | All phases | `phases` section: bare numbers (`2.15.0`). `mfg_bundle` section: "v" prefixed (`v2.10.0`). Should pick one convention. |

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

### Manifest Lint (dev only)

Validate manifest.json against AnandFactory schema v2.0 before uploading. Not bundled in the test binary — use during development on the dev machine only.

```bash
# After a test run, lint the output:
anandfactory runs lint <run_dir>/manifest.json <run_dir>/system_results.json
# Output goes to stderr. Exit 0 = upload will succeed. Warnings are advisory.
```

Known advisory warnings for local/unprovisioned runs:
- `using legacy "device_id"` — board not provisioned (no UICR serial). Expected.
- `prefer "program_release_id"` — only available in platform mode. Expected for local runs.

### WATS Report Workflow

**Local render (iterate on format without uploading):**

```bash
# After a test run, render WATS report locally:
anandfactory reports render <run_dir>/
# Reads manifest.json + system_results.json, writes report.html
# Open in browser: file://<run_dir>/report.html
```

**Upload results to platform:**

```bash
# 1. Ensure release exists and is published for the version in manifest.json
#    The release_version in manifest.json must match exactly (including "v" prefix)
anandfactory --org based releases create <program_id> <version> build_ref=$(git rev-parse HEAD)
anandfactory --org based releases update <release_id> status=published

# 2. Upload run results
anandfactory --org gettop stations upload-run <station_id> <run_dir>/manifest.json <run_dir>/system_results.json

# 3. View report on platform — URL returned in upload response
```

**Version prefix pitfall:** The platform stores release versions with "v" prefix (e.g., `v2.15.0`). The manifest's `release_version` field must match exactly. If versions.json stores `2.15.0`, the Go binary must prepend "v" when writing the manifest, or the upload will 422.

### WATS Report Structure

The report organizes test steps into groups via the `group` field in each result entry. The platform renderer uses `group` as the primary source (no hardcoded whitelist).

**System test groups:**
- Boot — UART boot log capture
- BLE Connectivity — advertising, GATT discovery, DIS
- Audio Path — Online — BLE audio stream, WER, keyword match (with transcripts)
- Audio Path — Offline — SD card sync, WER, keyword match (with transcripts)
- System Services — time sync, battery
- Firmware Flash — golden-base J-Link flash
- OTA — firmware update chain validation

**Transcript data:** WER and keyword_match steps include a `transcript` field with `{reference, captured, keywords}`. The renderer shows Reference Transcript, Captured Transcript, and per-keyword Passed/Failed results as StringValues.
