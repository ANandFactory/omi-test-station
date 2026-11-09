# omi-test-station

Unified Omi CV1 manufacturing test station — one binary for all 5 test phases.

## Architecture

```
omi-station <phase> <command> [options]
```

| Phase | Method | Description |
|-------|--------|-------------|
| `fct` | UART | Functional Component Test — firmware runs tests, host collects |
| `rf` | UART | BLE RF Characterization — DTM via UART |
| `acoustic` | UART | Acoustic Quality Test — mic capture via UART |
| `slt` | UART | System Level Test — firmware-driven with audio path |
| `system` | BLE+OTA | Production firmware integration — host-driven Python scripts |

**UART phases** (fct, rf, acoustic, slt): firmware runs autonomously on the DUT, the Go binary collects results over UART. Firmware hex files are provided at runtime via `--app-hex`/`--net-hex`.

**System phase**: host-driven Python scripts test production firmware via BLE and OTA. Firmware binaries + Python scripts are embedded in the binary at build time.

## Quick Start

```bash
make setup              # install Python + Go dependencies
make build              # build omi-station binary

# FCT (firmware hex provided at runtime)
./build/omi-station fct flash --app-hex path/to/app.hex --net-hex path/to/net.hex
./build/omi-station fct run --dut-id DUT001
./build/omi-station fct all

# System test (firmware embedded at build time)
./build/omi-station system doctor
./build/omi-station system run --dut-id DUT001
./build/omi-station system all
```

## Build with Station Identity

Station identity is burned at build time via ldflags:

```bash
make build \
  STATION_ID=FCT-SZ-01 \
  STATION_LOCATION="Shenzhen Factory" \
  STATION_OPERATOR="QA Team" \
  UPLOAD_URL=https://platform.anandfactory.com/api/v1/upload \
  AGE_PUBLIC=age1... \
  AUTH_TOKEN=tok_...
```

## Structure

```
cmd/omi-station/          Unified Go binary
  embed/scripts/          Embedded Python scripts (system phase)
  embed/firmware/         Embedded firmware (system phase)
station/                  Shared station library (flash, UART, upload, encrypt)
scripts/
  rf/                     RF host test scripts (Python)
  acoustic/               Acoustic host test scripts (Python)
  slt/                    SLT BLE host scripts (Python)
  system/                 System BLE + OTA test scripts (Python)
  shared/                 Shared utilities (ble_scan, opus decoder, config)
  power/                  PPK2 power measurement scripts
firmware/                 Production firmware binaries for system test
```

## Prerequisites

- Go 1.21+
- Python 3.10+ with bleak, pyserial, opuslib
- nrfjprog + J-Link probe
- mcumgr (for OTA tests in system phase)

## Replaces

This repo consolidates host-side test tooling from:
- `omi-fwkit` — Go station library + 5 phase binaries
- `omi-system-test` — Python system test scripts + Go wrapper

Firmware repos remain separate: `omi-fct-firmware`, `omi-rf-firmware`, `omi-acoustic-firmware`, `omi-slt-firmware`.
