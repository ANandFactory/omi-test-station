# omi-test-station

Omi CV1 manufacturing test station — one repo, separate binary per phase.

## Programs

| Program | Binary | Description |
|---------|--------|-------------|
| `provision` | `omi-provision` | Device provisioning (serial, chip UID, board rev) |
| `fct` | `omi-fct` | Functional Component Test (UART) |
| `rf` | `omi-rf` | BLE RF Characterization (UART) |
| `acoustic` | `omi-acoustic` | Acoustic Quality Test (UART) |
| `slt` | `omi-slt` | System Level Test (UART) |
| `system` | `omi-system` | Production system test (BLE + OTA + audio WER) |
| `flash-golden` | `omi-flash-golden` | Flash golden production firmware |
| `mfg` | `omi-mfg` | Full manufacturing pipeline (provision → system → flash-golden) |
| `power-profile` | `omi-power-profile` | Power consumption profiling |

Each binary is standalone — ship only the one needed for each station.

## Quick Start

```bash
make setup                              # install dependencies + git hooks
make doctor                             # check Go, Python, J-Link, UART
make dev PROGRAM=mfg                    # build + run on hardware
make dev PROGRAM=mfg BOARD_REV=5.1      # build for HW rev 5.1
```

## Deploy to Production

```bash
make deploy PROGRAM=mfg                 # push → platform build → download → test (draft)
make promote PROGRAM=mfg                # publish to manufacturers (after passing report)
```

See `make help` for all targets.

## Config

`config.yaml` is the source of truth — station identity, instruments, firmware versions, platform IDs. Copy from `revisions/hw5.1/config.yaml.example` and customize.

HW5.1 uses 3.1.x versioning.

## Structure

```
cmd/                    One main.go per program binary
  mfg/                  Manufacturing pipeline (combines provision + system + flash-golden)
  omi-provision/        Provisioning
  omi-system/           System test (BLE + OTA + audio)
  omi-flash-golden/     Flash golden firmware
  omi-fct/              FCT
  omi-rf/               RF
  omi-acoustic/         Acoustic
  omi-slt/              SLT
  omi-power-profile/    Power profiling
  embed-ref/            Regenerate reference transcription
phases/                 Test phase implementations
  provision/            Device provisioning logic
  system/               System test (BLE, audio, OTA, WER)
  flashgolden/          Golden firmware flashing
  fct/, rf/, acoustic/, slt/, mfg/, powerprofile/
sdk/                    Git submodules (Go replace → local path)
  anf-station-sdk/      Station SDK (test framework, flash, BLE, SMP)
  anandfactory-sdk/     Platform SDK (API client, upload, transcribe)
firmware/
  golden-base/v3.0.24/  Production golden firmware (flashed at end of MFG)
  omi-*-firmware/       Test firmware source (submodules)
scripts/                Legacy Python scripts (rf, acoustic, slt, system)
revisions/              Per-HW-revision config examples
hooks/                  Git hooks (pre-push SDK drift check)
docs/                   Hardware protocol docs
```

## Prerequisites

- Go 1.21+
- Python 3.10+ with bleak, pyserial, opuslib
- nrfutil + J-Link probe
- [anandfactory CLI](https://github.com/ANandFactory/anandfactory-cli) (for `make deploy` / `make promote`)
- yq (auto-installed by `make setup`)

### Install anandfactory CLI

Download the binary for your platform from [GitHub Releases](https://github.com/ANandFactory/anandfactory-cli/releases):

```bash
# macOS (Apple Silicon)
curl -L https://github.com/ANandFactory/anandfactory-cli/releases/latest/download/anandfactory-darwin-arm64 -o anandfactory
chmod +x anandfactory
sudo mv anandfactory /usr/local/bin/
```

Other platforms: `anandfactory-linux-amd64`, `anandfactory-windows-amd64.exe`.

## Git Workflow

Branch → merge → push. No PRs. `make fmt` to format. `make lint` to check. `make test` before every commit.

SDK submodules use local `replace` directives — edit SDK files and `make dev` picks them up instantly. For cross-repo features: create matching branch names, push SDK first, then parent. The pre-push hook enforces this.
