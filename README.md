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
make setup                # install Python + Go dependencies
make build-all            # build all 5 binaries

# FCT station
./build/omi-fct flash     # flash FCT firmware
./build/omi-fct run       # run tests
./build/omi-fct all       # full pipeline: flash → run → encrypt → upload

# System test station
./build/omi-system doctor # check prerequisites
./build/omi-system run    # run BLE host + OTA chain tests
./build/omi-system all    # full pipeline
```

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

## Prerequisites

- Go 1.21+
- Python 3.10+ with bleak, pyserial, opuslib (system phase)
- nrfjprog + J-Link probe
- mcumgr (for OTA tests in system phase)

## Replaces

This repo consolidates host-side test tooling from:
- `omi-fwkit` — Go station library + phase binaries + system-ota/
- `omi-system-test` — Python system test scripts + Go wrapper

Firmware repos remain separate: `omi-fct-firmware`, `omi-rf-firmware`, `omi-acoustic-firmware`, `omi-slt-firmware`.
