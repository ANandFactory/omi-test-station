# omi-test-station

Omi CV1 manufacturing test station — one repo, separate binary per phase.

Same CLI as omi-fwkit: `omi-fct run`, `omi-system doctor`, etc.

## Binaries

| Binary | Phase | Method | Description |
|--------|-------|--------|-------------|
| `omi-fct` | FCT | UART | Functional Component Test |
| `omi-rf` | RF | UART | BLE RF Characterization |
| `omi-acoustic` | Acoustic | UART | Acoustic Quality Test |
| `omi-slt` | SLT | UART | System Level Test |
| `omi-system` | System | BLE+OTA | Production firmware integration |

Each binary is standalone — ship only the one needed for each station.

## Quick Start

```bash
# 1. Install dependencies
make setup                # install Python + Go dependencies

# 2. Create config (required — no fallback)
cp config.yaml.example config.yaml
# Edit config.yaml: set station identity, instruments, calibration for your station

# 3. Build
make build-all            # build all binaries

# FCT station
./build/omi-fct flash     # flash FCT firmware
./build/omi-fct run       # run tests
./build/omi-fct all       # full pipeline: flash → run → encrypt → upload

# System test station
./build/omi-system doctor # check prerequisites
./build/omi-system run    # run BLE host + OTA chain tests
./build/omi-system all    # full pipeline
```

> **Note:** `config.yaml` is required. It contains station identity, instruments, calibration, platform IDs, and build versions. Without it, `make` and the binaries will not work correctly. Copy from `config.yaml.example` and customize for your station.

## Build with Station Identity

```bash
make build-fct \
  STATION_ID=FCT-SZ-01 \
  STATION_LOCATION="Shenzhen Factory" \
  STATION_OPERATOR="QA Team" \
  UPLOAD_URL=https://platform.anandfactory.com/api/v1/upload \
  AGE_PUBLIC=age1... \
  AUTH_TOKEN=tok_...
```

## Firmware Embedding

**UART phases** (fct/rf/acoustic/slt): copy firmware hex files into the embed directory before building:
```bash
cp merged.hex cmd/omi-fct/embed/merged.hex
cp merged_CPUNET.hex cmd/omi-fct/embed/merged_CPUNET.hex
make build-fct
```

**System phase**: Python scripts and OTA firmware are pre-populated in `cmd/omi-system/embed/`. Update with `make embed-system-firmware` if scripts/firmware change.

## Structure

```
cmd/
  omi-fct/              FCT binary (28 lines + embed)
  omi-rf/               RF binary
  omi-acoustic/         Acoustic binary
  omi-slt/              SLT binary
  omi-system/           System binary (custom BLE+OTA orchestration)
    embed/scripts/      Embedded Python scripts
    embed/firmware/     Embedded OTA firmware
station/                Shared Go library (flash, UART, upload, encrypt)
scripts/
  rf/                   RF host test scripts (Python)
  acoustic/             Acoustic host test scripts (Python)
  slt/                  SLT BLE host scripts (Python)
  system/               System BLE + OTA test scripts (Python)
  shared/               Shared utilities (ble_scan, opus decoder, config)
  power/                PPK2 power measurement scripts
firmware/               Production firmware binaries (source for embed)
```

## Station Configurations & Instruments

Each test station has an **instrument set** — the hardware peripherals it uses to interact with the DUT (device under test). The station binary auto-detects instruments on the current OS, or you can provide a `config.yaml` for explicit configuration.

| Config | Environment | Instruments |
|--------|-------------|-------------|
| **A — Mac Mini** | macOS + J-Link | J-Link (programmer, UART), bleak (BLE), afplay (audio), imagesnap (camera), human actuator |
| **B — Linux + Android** | Linux + J-Link + Android phone | J-Link (programmer, UART), companion app (BLE, audio, camera), human actuator |
| **C — Fixture** | Production fixture | Custom programmer, fixture UART, BLE dongle, fixture audio/camera/actuator |

### Instrument types

| Role | Interface | Config A (Mac) | Config B (Android) |
|------|-----------|----------------|-------------------|
| `programmer` | Flash, recover, reset, memory read/write | nrfjprog + J-Link | nrfjprog + J-Link |
| `dut_identifier` | Read serial, chip UID, FICR, provision check | J-Link UICR/FICR reads | J-Link UICR/FICR reads |
| `uart` | Serial command/response | J-Link VCOM (pyUART on macOS) | J-Link VCOM (direct serial) |
| `ble_host` | BLE scan, connect, GATT | bleak (Python) | Companion app HTTP API on phone |
| `audio_output` | Play WAV/tone near DUT | afplay / sox | adb push + am start |
| `camera` | Capture DUT image | imagesnap / ffmpeg | Companion app Camera2 API |
| `actuator` | Press/hold/release buttons | Human prompt (stdin) | Human prompt (stdin) |
| `power_supply` | Power on/off, measure current | (PPK2 — optional) | (PPK2 — optional) |

### Auto-detection (default)

Without a `config.yaml`, the binary auto-detects based on OS:
- **macOS**: Config A — full Mac Mini instrument set (J-Link + BLE + audio + camera + actuator)
- **Linux**: J-Link only — BLE/audio/camera require `config.yaml` with Android or fixture instruments

### Explicit station config

Place a `config.yaml` in the working directory. See `config.yaml` at the repo root for the full schema with all sections (station, instruments, calibration, run, platform, build).

### Companion app (Config B)

The Android companion app (`com.anandfactory.omi`) provides BLE, camera, and audio instruments over HTTP.
With `--phone`, the Go binary auto-installs the embedded APK — no manual setup needed:

```bash
omi-fct run --phone   # auto-installs companion, sets up BLE+camera+speaker
```

Manual install:
```bash
adb install -r companion/android/anandfactory-omi.apk
adb shell am start -n com.anandfactory.omi/.MainActivity
adb forward tcp:8585 tcp:8585
curl http://localhost:8585/health   # → {"status":"ok","version":"1.1.0"}
```

### Report metadata

Every run writes station + instrument info into both `manifest.json` and `*_results.json`:
- `station.id`, `station.location`, `station.operator` — from build-time ldflags
- `station.instruments[]` — role + name for each active instrument (e.g., `programmer: jlink:69730329`)

### Platform builds

Platform-built binaries have station identity baked in via ldflags:

```bash
make package-fct \
  STATION_ID=FCT-SZ-01 \
  STATION_LOCATION="Shenzhen Factory" \
  STATION_OPERATOR="Gettop QA" \
  BUILD_MODE=platform \
  ANF_TOKEN=tok_... \
  ANF_PUBLIC_KEY=age1...
```

The `STATION_ID`, `STATION_LOCATION`, and `STATION_OPERATOR` values appear in every report generated by that binary. Instrument names are captured at runtime from the actual hardware detected.

## Prerequisites

- Go 1.21+
- Python 3.10+ with bleak, pyserial, opuslib (system phase)
- nrfjprog + J-Link probe
- mcumgr (for OTA tests in system phase)
- (Config B) Android phone with companion app + ADB

## Replaces

This repo consolidates host-side test tooling from:
- `omi-fwkit` — Go station library + phase binaries + system-ota/
- `omi-system-test` — Python system test scripts + Go wrapper

Firmware repos remain separate: `omi-fct-firmware`, `omi-rf-firmware`, `omi-acoustic-firmware`, `omi-slt-firmware`.
