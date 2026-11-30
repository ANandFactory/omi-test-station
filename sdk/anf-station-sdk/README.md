# anf-station-sdk

Go SDK for building hardware test stations on the AnandFactory platform. Provides reusable instrument interfaces, test runner, CLI orchestration, and platform integration — so product repos only need to define their test phases.

**Code-in-repo model:** Every product repo gets its own copy of the SDK source. Modify it to support your hardware, test on real boards, then upstream reusable changes back. The SDK doesn't need to support your chip/tool before you start — you add what you need. See [Contributing](#contributing-to-the-sdk) for the upstream workflow.

## What You Get

Write a `Phase` interface (Info + Run + Doctor) and a 3-line `main.go`. The SDK gives you everything else:

| Feature | What it does |
|---------|-------------|
| `run` | Flash firmware, run tests, generate HTML report, encrypt + upload results |
| `run --no-flash` | Skip flash, re-run tests on already-flashed device |
| `run --no-upload` | Local dev mode — no platform upload |
| `run --only <tag>` | Run only tests matching a tag (e.g. `--only ble`) |
| `run --skip <tag>` | Skip tests matching a tag |
| `doctor` | Check all prerequisites (tools, probes, serial ports, Python deps) |
| `describe` | Show build info, embedded firmware hashes, platform config |
| `config` | Print resolved config (YAML + env + flags merged) |
| `dump` | Dump raw instrument data for debugging |
| `ports` | List available serial ports |
| `transcribe <wav>` | Speech-to-text via platform STT |
| `play-audio <wav>` | Play audio through connected speaker instrument |
| `upload <run-dir>` | Re-upload a previous run to the platform |

Instruments are auto-detected from connected hardware and `config.yaml`. No manual wiring needed for standard setups.

## Developer Workflow

Checklist for bringing up a new product test station from scratch. Each step has a template in [`examples/`](examples/) you can copy.

### Step 1: Document your hardware

Write a hardware spec before any code. It maps components → test methods and prevents "what should we test?" guessing later.

- [ ] List every testable component (SoC, flash, IMU, mic, LED, motor, button, charger, wireless)
- [ ] Document the debug interface (SWD pins, UART pins, USB port)
- [ ] Draw the power tree (USB → charger → battery → DCDC → rails → consumers)
- [ ] Map the memory layout for identity storage (UICR, eFuse, OTP)
- [ ] Cross-reference schematic sheet numbers for each component

**Template:** [`examples/hardware-spec.md`](examples/hardware-spec.md)

### Step 2: Document your firmware protocol

Write a firmware spec for every interface your test station talks to. UART autotest protocol for FCT, BLE GATT for System tests, OTA mechanism for update tests.

- [ ] UART autotest: command, output format, test IDs with expected ranges
- [ ] BLE services: UUID table, characteristic properties, data formats
- [ ] Connection parameters: advertising interval/duration, MTU, PHY
- [ ] OTA: protocol, image format, slot layout, verification method
- [ ] Audio pipeline (if applicable): capture → codec → transport → storage

**Template:** [`examples/firmware-spec.md`](examples/firmware-spec.md)

### Step 3: Create your repo

- [ ] Create repo with submodules ([Quick Start](#quick-start) below)
- [ ] Copy [`config.yaml.example`](config.yaml.example) to `config.yaml` and fill in your station details
- [ ] Copy `Makefile` from [`examples/Makefile`](examples/Makefile)
- [ ] Set `ProductConfig` in your entry point (name, env prefix, config dir)
- [ ] Run `make doctor` — verify tools and instruments are detected

### Step 4: Write your first phase

Start with FCT — it's the most common first phase and exercises flash + UART.

- [ ] Copy [`examples/phase/phase.go`](examples/phase/phase.go) and [`examples/phase/main.go`](examples/phase/main.go)
- [ ] Embed your test firmware hex files via `//go:embed`
- [ ] Set capabilities (Programmer, UART, BLE, etc.)

For phases that don't flash firmware (provisioning, identity-only, post-flash validation), see [`examples/phase/provision_esp32.go`](examples/phase/provision_esp32.go) — omit `FirmwareImages` and skip the `ctx.Flash()` call.
- [ ] Map firmware autotest IDs to `TestResult` fields
- [ ] Run `make dev PHASE=fct` on real hardware

### Step 5: Iterate

```bash
make dev PHASE=fct                # build + flash + test + report
make dev PHASE=fct NO_FLASH=1     # re-run without reflashing
```

Check the HTML report in `runs/` after each run. Tune pass/fail thresholds against your hardware spec.

### Step 6: Deploy to platform

When tests pass locally, deploy to the AnandFactory platform for factory use.

```bash
make deploy PHASE=fct VERSION=v1.0.0   # push → build → test → report (draft)
make promote PHASE=fct                  # publish to manufacturers
```

### Examples directory

```
examples/
├── hardware-spec.md     # hardware documentation template
├── firmware-spec.md     # firmware protocol documentation template
├── config.yaml          # station config with all options commented
├── Makefile             # dev/deploy/promote workflow
└── phase/
    ├── phase.go              # example FCT phase (flash + UART autotest)
    ├── provision_esp32.go    # example provision phase (no flash, identity only)
    └── main.go               # example entry point with ProductConfig
```

## Manufacturing Phases — Best Practices

A test station typically has 4–6 phases, run in order. Each phase validates one layer of the product — from bare silicon to production-ready device.

### Standard phases

| Phase | Purpose | Runs on | Typical tests |
|-------|---------|---------|---------------|
| **Provision** | Assign identity to bare hardware | Bare board (no firmware) | Read chip UID (FICR/eFuse), mint serial number, write to permanent storage (UICR/OTP), register on platform |
| **FCT** | Validate every hardware component works | Test firmware | Flash test FW, run on-chip self-test via UART: each IC, sensor, LED, button, flash, IMU, mic, wireless radio |
| **RF** | Validate wireless performance | Test firmware | TX power, RX sensitivity, frequency accuracy, BLE advertising/connection from host |
| **Acoustic** | Validate audio path | Test firmware | Mic sensitivity, frequency response, THD, speaker playback |
| **System** | Validate production firmware behavior | Golden (production) firmware | BLE GATT services, audio streaming, OTA update, LED/button behavior, DIS version check |
| **Flash Golden** | Ship production-ready firmware | Golden firmware | Flash pre-built binaries (nrfjprog/esptool — never compile on the station), verify identity preserved, verify firmware boots |

### Why this order matters

```
Provision → FCT → RF/Acoustic → System → Flash Golden
   │          │        │            │          │
   │          │        │            │          └── ship-ready firmware
   │          │        │            └── software integration on production FW
   │          │        └── wireless/audio performance (specialized)
   │          └── all hardware components work
   └── device has an identity (required by all later phases)
```

**Provision first** — every later phase needs a serial number to tag results. Without identity, test results can't be traced to a device.

**FCT before System** — validate hardware before software. If the BLE radio is dead (FCT failure), there's no point testing BLE GATT services (System). FCT catches solder defects, missing components, and dead ICs.

**System on golden firmware** — tests run on the same firmware that ships to customers. This catches integration bugs that test firmware can't: BLE service discovery, audio codec pipeline, OTA update path.

**Flash Golden last** — the final step writes production firmware and verifies identity is preserved. The device leaves the line ready to ship.

### What to test where

| Test in... | When... | Examples |
|------------|---------|---------|
| **FCT** | The test validates a single hardware component | SPI flash read/write, IMU WHO_AM_I, LED on/off, mic RMS level, button press detect |
| **System** | The test validates firmware behavior or component integration | BLE connect + discover services, audio streaming over BLE, OTA firmware update, LED pattern triggered by firmware |
| **Neither** | The test requires specialized equipment not on every station | RF chamber measurements, acoustic chamber calibration, power profiling (PPK2) |

**Don't duplicate.** If FCT already validates the BLE radio responds to AT commands, System doesn't need to re-test radio presence — it tests BLE *services* that only exist in production firmware.

### FCT firmware design

FCT firmware is purpose-built for testing — it's not production firmware. Best practices:

- **One command, all tests.** A single UART command (`autotest`) runs every hardware test sequentially and prints structured results. No interactive menu.
- **Structured output.** Each test prints: `test_id | PASS/FAIL | measured_value | units | detail`. The station parses this directly into test results.
- **Start/end markers.** Define clear start/end markers so the station knows when testing is complete. Common patterns: `[AUTOTEST START]` / `[AUTOTEST PASS|FAIL]`, or `AUTOTEST:DONE <total> <pass> <fail>` with counts.
- **Self-contained.** FCT firmware initializes all peripherals itself — no dependency on prior state, bootloader, or external setup.
- **Fail fast, test everything.** Don't stop on first failure. Run all tests so the report shows every defect at once — a technician can fix all solder issues in one rework pass.

### MFG pipeline — combining phases

For high-volume manufacturing, combine phases into a single binary:

```go
station.RunMultiV2("my-mfg", []station.Phase{
    provision.New(), fct.New(), system.New(), flashgolden.New(),
})
```

**When to combine:** Factory floor, single operator, one device at a time. The MFG binary runs Provision → FCT → System → Flash Golden in sequence. If any phase fails, the pipeline stops and the device is rejected.

**When to keep separate:** Development, debugging, re-test after rework. Separate binaries let you re-run one phase without repeating the entire pipeline (`omi-fct run --no-flash`).

### Adding a new phase

1. Decide what layer it validates (hardware component, integration, performance)
2. Decide what firmware it needs (test FW, golden FW, or none)
3. Write the hardware-spec and firmware-spec sections for it (see [templates](examples/))
4. Implement the `Phase` interface: `Info()` declares capabilities, `Run()` does the work
5. Test standalone first (`RunSingle`), then add to the MFG pipeline (`RunMultiV2`)
6. Set pass/fail thresholds from real hardware data — never guess limits

## Packages

| Package | Purpose |
|---------|---------|
| `station` | Core: instrument interfaces, InstrumentSet, RunContext, TestNode tree, test results, config, reports, platform upload |
| `nrf` | nRF5340/nRF53 family: J-Link programmer, nrfutil flash, FICR/UICR identity, UART |
| `esp32` | ESP32-S3 family: esptool programmer, USB CDC serial, eFuse identity |

## Quick Start

### Setup model: code-in-repo

Every product repo gets its own copy of the SDK source. This means:

1. **You can modify the SDK** to support your hardware, instruments, or workflow without waiting for upstream
2. **You test changes on real hardware** in your own repo before proposing them upstream
3. **Good changes get upstreamed** back to the main SDK via PR (see [Contributing](#contributing-to-the-sdk))

This avoids the chicken-and-egg problem: the SDK doesn't need to support your hardware before you start. You add what you need, and the SDK grows from real usage.

### 1. Create your product repo

```bash
mkdir my-test-station && cd my-test-station
go mod init my-test-station
git init

# Add SDK as submodules — your code, your copy
git submodule add ssh://vps/home/claude/git/anf-station-sdk.git sdk/anf-station-sdk
git submodule add ssh://vps/home/claude/git/anandfactory-sdk.git sdk/anandfactory-sdk

# Create phase and entry point dirs
mkdir -p phases/fct cmd/fct

# Ignore build outputs and test run results
cat > .gitignore << 'EOF'
build/
runs/
*.age
EOF
```

Final structure:

```
my-test-station/
├── .gitignore                 # build/, runs/, *.age
├── go.mod
├── sdk/anf-station-sdk/       # your copy — modify freely
├── sdk/anandfactory-sdk/      # platform client
├── phases/
│   └── fct/
│       └── phase.go           # your test logic
├── cmd/
│   └── fct/
│       └── main.go            # entry point
└── config.yaml
```

### 2. Set up go.mod

```
module my-test-station

go 1.25.0

require anf-station-sdk v0.0.0

replace anf-station-sdk => ./sdk/anf-station-sdk
replace anandfactory/sdk => ./sdk/anandfactory-sdk
```

Only `anf-station-sdk` needs an explicit require — `anandfactory/sdk` is pulled in as an indirect dependency by `go mod tidy`. Both need `replace` directives to point to local submodules.

### 3. Write a phase

```go
package fct

import (
    "fmt"
    "anf-station-sdk/station"
    "anf-station-sdk/nrf"
)

//go:embed embed/app.hex
var appHex []byte

type Phase struct{}

func New() *Phase { return &Phase{} }

func (p *Phase) Info() station.PhaseInfo {
    return station.PhaseInfo{
        ID:       "fct",
        Name:     "FCT",
        FullName: "Functional Test",
        Capabilities: station.Capabilities{
            Programmer:    station.Required,
            DUTIdentifier: station.Required,
            UART:          station.Required,
        },
        FirmwareImages: map[string][]byte{
            "app": appHex,
        },
    }
}

func (p *Phase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
    // 1. Preflight — verify device identity
    preflight, err := ctx.Preflight()
    if err != nil {
        return &station.PhaseResult{Results: []station.TestResult{preflight}}, err
    }

    // 2. Flash firmware
    flash, err := ctx.Flash(p.Info().FirmwareImages)
    if err != nil {
        return &station.PhaseResult{Results: []station.TestResult{preflight, flash}}, err
    }

    // 3. Run UART autotest
    _, uartResults, meta, err := ctx.RunUARTTest(station.UARTConfig{
        Commands:   []string{"autotest"},
        StartMark:  "[AUTOTEST START]",
        EndPrefix:  "[AUTOTEST",
        MetaPrefix: "[META]",
    })

    result := &station.PhaseResult{
        Results: append([]station.TestResult{preflight, flash}, uartResults...),
        Meta:    meta,
    }
    return result, err
}

func (p *Phase) Doctor() {
    fmt.Println("Checking prerequisites...")
    for _, c := range nrf.RunDoctorChecks() {
        label := "OK"
        if c.Status != 0 {
            label = "FAIL"
        }
        fmt.Printf("  [%s] %s — %s\n", label, c.Name, c.Detail)
    }
}
```

### 4. Entry point

`station.RunSingle()` gives your binary a full manufacturing CLI — config loading, instrument auto-detection, flash, test, encrypt, upload, doctor, describe, dump, and more.

```go
package main

import (
    "my-test-station/phases/fct"
    "anf-station-sdk/station"
    _ "anf-station-sdk/nrf" // registers J-Link/nrfutil instrument factories
)

func init() {
    station.SetProduct(station.ProductConfig{
        Name:         "My Product",
        PartNumber:   "MY-PROD-NRF5340",
        ShortName:    "MyProd",
        EnvPrefix:    "MY",        // MY_STATION_ID, MY_CONFIG, etc.
        ConfigEnvVar: "MY_CONFIG", // env var for config file path
        ConfigDir:    "my-test-station",
    })
}

func main() { station.RunSingle(fct.New()) }
```

The blank import `_ "anf-station-sdk/nrf"` registers J-Link and nrfutil instrument factories. The SDK auto-detects connected hardware and wires instruments from CLI flags and config.

For multi-phase binaries (manufacturing pipeline):

```go
func main() {
    station.RunMultiV2("my-mfg", []station.Phase{
        provision.New(), fct.New(), system.New(), flashgolden.New(),
    })
}
```

### 5. Build and run

```bash
go build -o my-fct ./cmd/fct/
./my-fct run                     # flash + test + report
./my-fct run --no-flash          # test only
./my-fct run --no-upload         # skip platform upload
./my-fct doctor                  # check prerequisites
./my-fct describe                # show build info
```

**Config priority:** values from multiple sources merge at runtime. Higher priority wins:

```
CLI flags  >  env vars  >  config.yaml  >  ldflags  >  SDK defaults
```

Example: your Makefile sets `StationID=DEV` via ldflags, but `config.yaml` has `station.id: GLASS-HAL`. At runtime, `config.yaml` wins — the binary uses `GLASS-HAL`. To override again, use `MY_STATION_ID=TEST ./my-fct run` (env var beats YAML).

## Instruments

The SDK defines instrument interfaces in `station/instrument.go`. Products wire implementations via CLI flags or config.

| Interface | What it does | Implementations |
|-----------|-------------|-----------------|
| `Programmer` | Debug probe: flash, recover, reset, verify, memory read/write | `nrf.JLinkProgrammer`, `nrf.NrfutilProgrammer`, `esp32.EsptoolProgrammer` |
| `DUTIdentifier` | Read device identity: chip UID, serial, board rev, hardware IDs | `nrf.JLinkDUTIdentifier`, `esp32.EsptoolIdentifier` |
| `UARTTransport` | Serial command/response with DUT | `nrf.JLinkUART`, `esp32.USBCDCTransport` |
| `BLEHost` | BLE central: scan, connect, GATT | `station.AndroidBLEHost`, `station.BleakBridgeBLEHost` |
| `AudioOutput` | Play WAV files, tones | `station.AndroidAudioOutput` |
| `Camera` | Capture images for visual verification | `station.AndroidCamera` |
| `PowerProfiler` | Current measurement via external analyzer | `station.PPK2Profiler` |

All instruments implement the base `Instrument` interface:

```go
type Instrument interface {
    Name() string
    Open(ctx context.Context) error
    Close() error
    IsOpen() bool
}
```

`InstrumentSet` holds all instruments for a station and manages their lifecycle:

```go
set := &station.InstrumentSet{
    Programmer:    nrf.NewJLinkProgrammer("69730329"),
    DUTIdentifier: nrf.NewJLinkDUTIdentifier("69730329"),
    UART:          nrf.NewJLinkUART("69730329", 230400),  // resolves VCOM port from J-Link serial
}

// Open all, use, then close all
set.OpenAll(ctx)
defer set.CloseAll()

// Check a phase's requirements are met
err := set.CheckCapabilities(phase.Info().Capabilities)
```

### Adding a custom instrument

Custom instruments live in your product repo, not the SDK:

```go
type MyLaserSensor struct {
    port   string
    isOpen bool
}

func (s *MyLaserSensor) Name() string                    { return "laser:" + s.port }
func (s *MyLaserSensor) Open(ctx context.Context) error  { /* connect */ return nil }
func (s *MyLaserSensor) Close() error                    { /* disconnect */ return nil }
func (s *MyLaserSensor) IsOpen() bool                    { return s.isOpen }
func (s *MyLaserSensor) Measure() (float64, error)       { /* read */ return 0, nil }
```

### nRF Quick Start

```go
import "anf-station-sdk/nrf"

// Flash firmware (file paths, not []byte)
err := nrf.FlashDevice("69730329", "/tmp/app.hex", "/tmp/net.hex", station.FlashOpts{
    PreserveState: true,  // sector erase to keep UICR serial
})

// Read device identity via J-Link memory reads
id := nrf.NewJLinkDUTIdentifier("69730329")
id.Open(ctx)
serial := id.ReadSerial()
chipUID := id.ReadChipUID()
```

### ESP32 Quick Start

```go
import "anf-station-sdk/esp32"

// Flash firmware via esptool
prog := esp32.NewEsptoolProgrammer("/dev/tty.usbmodem1101")
prog.Open(ctx)
prog.Flash([]string{"/tmp/firmware.bin"}, station.FlashOpts{})

// Read identity via eFuse MAC
ident := esp32.NewEsptoolIdentifier("/dev/tty.usbmodem1101")
ident.Open(ctx)
mac := ident.ReadChipUID()

// Serial communication via USB CDC
uart := esp32.NewUSBCDCTransport("/dev/tty.usbmodem1101", 115200)
uart.Open(ctx)
uart.Send("AT\r\n")
line, _ := uart.ReadLine()
```

## Configuration

The SDK loads config from three sources, in priority order: **CLI flags > env vars > config.yaml**. This means you can set defaults in YAML and override per-run via flags or environment.

### config.yaml

Place `config.yaml` in your working directory, or point to it with the `{PREFIX}_CONFIG` env var (e.g. `MY_CONFIG=/path/to/config.yaml`).

```yaml
station:
  id: "STATION-01"
  location: "factory-floor-2"
  operator: "line-a"

instruments:
  programmer: "nrfutil:69730329"      # backend:address
  ble: "android:http"                 # android companion app
  speaker: "android:adb"
  uart:
    baud: 230400
  power: "ppk2:FAC414B4A86C2"
  # Phone shorthand — set this instead of ble/speaker/camera individually.
  # Uses the Android companion app on the device with this ADB serial number.
  # Equivalent to: ble: "android:http", speaker: "android:adb", camera: "android:http"
  phone: "33041JEHN18287"

calibration:
  board_center_x: 1708
  board_center_y: 522
  board_radius_px: 275
  camera_crop: 70

run:
  timeout: 120                        # seconds per phase
  dut_id: "DUT001"
  board: "My Product"
  verbose: true
  output: "runs"                      # run result directory

platform:
  base_url: "https://platform.anandfactory.com"
  token: "..."                        # or set ANF_TOKEN env var
  programs:
    fct: "uuid-here"
    system: "uuid-here"
```

### Environment variables

Env vars use the product's `EnvPrefix` (set in `ProductConfig`). Examples with prefix `MY`:

| Env var | Overrides |
|---------|-----------|
| `MY_STATION_ID` | `station.id` |
| `MY_CONFIG` | config file path |
| `MY_TIMEOUT` | `run.timeout` |
| `ANF_TOKEN` | `platform.token` |
| `ANF_BASE_URL` | `platform.base_url` |

### CLI flags

```bash
./my-fct run --programmer nrfutil:69730329 --ble android:http --timeout 60
./my-fct run --phone 33041JEHN18287    # shorthand: sets ble + speaker + camera
./my-fct run --power ppk2:FAC414B4A86C2
```

### Build-time variables (ldflags)

For platform deployments, variables are baked at compile time. The SDK reads them from package-level vars that your product repo defines and syncs via `init()`:

```go
// your product's station/exports.go
var StationID string   // -X 'my-test-station/station.StationID=...'
var ANFToken  string   // -X 'my-test-station/station.ANFToken=...'

func init() { SyncBuildVarsToSDK() }
```

Priority: **CLI flag > env var > config.yaml > ldflags > SDK default**.

## Platform Integration

The SDK integrates with the AnandFactory platform via the `anandfactory/sdk` package:

- **Result upload** — test results encrypted (age X25519) and uploaded after each run
- **Transcription** — speech-to-text via platform STT providers
- **Vision** — board detection and alignment via platform vision API
- **Releases** — manage firmware versions, drafts, and deployments
- **Identity** — device provisioning (serial minting, product/revision registration)

Platform mode activates when `BuildMode=platform` is set via ldflags. In local mode (default), upload and encryption are skipped — results stay as plaintext JSON in the `runs/` directory.

## TestNode Tree

Tests are organized as a tree using `TestNode`. The `Walk` engine traverses depth-first, checks capability requirements, runs Setup/Teardown lifecycle, and respects `--only`/`--skip` tag filters.

```go
import "anf-station-sdk/station"

func buildTree(ctx *station.RunContext) *station.TestNode {
    return &station.TestNode{
        ID: "system", Name: "System Test",
        Children: []*station.TestNode{
            {
                ID: "power", Name: "Power Tests", Tag: "power",
                Children: []*station.TestNode{
                    {
                        ID: "3v3", Name: "3V3 Rail",
                        Requires: []station.Capability{station.CapUART},
                        Run: func(nc *station.NodeCtx) {
                            // measure voltage, report result
                            nc.AddResult(station.TestResult{
                                TestID: "voltage_3v3", Group: "Power",
                                Verdict: "PASS", Detail: "3.28V",
                            })
                        },
                    },
                },
            },
            {
                ID: "ble", Name: "BLE Tests", Tag: "ble",
                Requires: []station.Capability{station.CapBLE},
                Children: []*station.TestNode{
                    {ID: "scan", Name: "BLE Scan", Run: testScan},
                    {ID: "connect", Name: "BLE Connect", Run: testConnect},
                },
            },
        },
    }
}

// In your Phase.Run():
func (p *Phase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
    nc := station.NewNodeCtx(ctx)
    tree := buildTree(ctx)
    nr := station.Walk(tree, nc)

    return &station.PhaseResult{
        Results: nc.Results,
        Meta:    nc.Meta,
    }, nil
}
```

Nodes with unmet capabilities are skipped (not failed). Use `--only ble` or `--skip power` to filter by tag. Tags are set via the `Tag` field on `TestNode` — the `--only`/`--skip` flags match against these values.

## Companion App

The SDK includes an Android companion app (`anf-instrument.apk`) that provides BLE, audio, and camera instruments over a single WebSocket connection on port 8585. The SDK manages app lifecycle automatically:

- Install/upgrade on first run
- ADB port forward setup
- WebSocket connection management
- Graceful teardown

## Troubleshooting

### Flash fails on NET core with "NotAvailableBecauseProtection"

The nRF5340 has separate AP-Protect per core. The SDK auto-recovers the correct core (CP_APPLICATION or CP_NETWORK) and retries. If it still fails, manually recover both cores:

```bash
nrfutil device recover --serial-number <probe> --core Application
nrfutil device recover --serial-number <probe> --core Network
```

Note: `nrfjprog --recover` erases ALL flash including UICR. Re-provision after a full recovery.

### UART unresponsive after multiple runs

The nRF5340 UART can lock up after repeated flash cycles. Reset the device between sessions:

```bash
nrfjprog --reset
```

Or use `--no-flash` to skip flash and re-run tests on the same firmware.

### BLE scan can't find device / stale device name

macOS CoreBluetooth caches GATT data aggressively. The SDK toggles Bluetooth after each flash to clear the cache. If you still see stale data:

1. The device advertises for ~20 seconds after boot — reset via nrfjprog before scanning
2. Use `advertisement_data.local_name` (live) instead of `peripheral.name` (cached)
3. On Android, the companion app handles cache clearing automatically

### J-Link VCOM resets the nRF53

The DTR/RTS lines on J-Link's virtual COM port trigger a reset on the nRF53. The SDK handles this per-platform:

- **macOS**: `DTR=false, RTS=false` (asserting DTR resets the nRF53 via the J-Link VCOM)
- **Linux/Windows**: `DTR=true, RTS=true` (some USB-serial drivers need DTR asserted to enable the port)

If you're using the UART directly outside the SDK, match the platform behavior:

```go
if runtime.GOOS == "darwin" {
    port.SetDTR(false)
    port.SetRTS(false)
} else {
    port.SetDTR(true)
    port.SetRTS(true)
}
```

### ESP32-S3 enters download mode when opening serial port

ESP32-S3's USB-CDC is software-emulated. Opening the port with DTR asserted pulls GPIO0 low (strapping pin), which puts the chip into ROM download mode. The firmware stops running and you need a physical USB cable unplug to recover.

The SDK handles this (`esp32/usbcdc.go` sets `DTR=false` before opening). But if you open the port directly for debugging (e.g. with `screen`, `minicom`, or a custom script), disable DTR first:

```bash
# minicom: disable DTR in settings (Ctrl-A O → Serial port setup → Hardware flow control: No)
# screen: doesn't assert DTR by default — safe to use
# Python: ser = serial.Serial(port, baud, dsrdtr=False); ser.dtr = False
```

If you're already stuck in download mode, unplug and replug the USB cable.

### "no Programmer instrument" error

The SDK couldn't find or auto-detect a debug probe. Check:

1. `./my-fct doctor` — shows detected instruments
2. J-Link connected? `nrfjprog --ids` should return a serial number
3. Config correct? `instruments.programmer: "nrfutil:69730329"` in config.yaml or `--programmer nrfutil:69730329` flag

### Results upload fails with HTTP 422

Verify `program_release_id` is set in the manifest. The platform resolves `release_version` against the station's program config, which can match the wrong program. Use the UUID from the `releases create` response.

## Contributing to the SDK

### Fork-first, upstream-later

The SDK grows from real hardware usage. The workflow:

1. **Build your station** — your repo has a copy of the SDK. Modify it freely to support your hardware: add a new programmer driver, serial transport, instrument, or chip family.
2. **Test on real hardware** — your changes are battle-tested on your boards before anyone else sees them.
3. **Upstream the reusable parts** — once your changes work, extract the generic parts and PR them back to the main SDK. Product-specific code stays in your repo.

This means the SDK doesn't need to support esptool, STM32 SWD, or any new tool upfront. Each team adds what they need, and the SDK grows organically.

### What belongs upstream (in the SDK)

- Instrument interfaces and drivers usable by multiple products (e.g. `esp32/` package, PPK2 profiler)
- New chip family support (new top-level package)
- Station infrastructure: config, reports, results, identity, upload
- Bug fixes and performance improvements to existing code

### What stays in your product repo

- Test phases (sequences, firmware embeds, thresholds)
- Product-specific BOM tests and UART autotest firmware
- Custom instruments only used by one product
- Product-specific CLI commands (register via `station.RegisterCommand`)

### Upstream workflow

When you have changes worth sharing:

```bash
# 1. In your product repo, your SDK changes are already working
cd ~/my-test-station/sdk/anf-station-sdk
git diff   # review what you changed

# 2. Clone the upstream SDK separately
git clone ssh://vps/home/claude/git/anf-station-sdk.git /tmp/anf-station-sdk
cd /tmp/anf-station-sdk

# 3. Set up dependency
git clone ssh://vps/home/claude/git/anandfactory-sdk.git /tmp/anandfactory-sdk

# 4. Create a branch and cherry-pick or rewrite your changes
git checkout -b feat/esp32-esptool
# Copy the reusable files from your product repo's SDK copy.
# Strip product-specific code, keep only the generic parts.
#
# Example: you added esp32/uart_identifier.go in your product repo's
# SDK copy. Copy that file to the upstream clone, verify it has no
# product-specific imports, then commit.
go build ./...
go vet ./...

# 5. Push for review
git push origin feat/esp32-esptool
```

### Keeping your copy in sync

When the upstream SDK gets new features (from your PRs or others'):

```bash
cd ~/my-test-station/sdk/anf-station-sdk
git fetch origin
git merge origin/main   # or rebase
cd ../..
go build ./...          # verify no breakage
make dev PHASE=fct      # test on hardware
```

### Module path

The SDK module path is `anf-station-sdk`. Product repos reference it via `replace` directives pointing to a local submodule:

```
replace anf-station-sdk => ./sdk/anf-station-sdk
```

The `anandfactory/sdk` platform client uses the same pattern:

```
replace anandfactory/sdk => ./sdk/anandfactory-sdk
```

## Directory Structure

```
anf-station-sdk/
├── station/                    # core library
│   ├── iface.go                   # Phase, PhaseInfo, PhaseResult, Capabilities
│   ├── instrument.go              # instrument interfaces, InstrumentSet, lifecycle
│   ├── instrument_adb.go          # Android: BLE, audio, camera via companion app
│   ├── instrument_macos.go        # macOS: BLE (bleak bridge), audio (afplay), camera
│   ├── instrument_ppk2.go         # PPK2 power profiler
│   ├── instrument_factory.go      # PlatformSetup registry (nrf/esp32 register at init)
│   ├── instrument_flags.go        # InstrumentSpec, InstrumentFlags, BuildInstrumentSet
│   ├── instrument_registry.go     # VisionCalibration
│   ├── product.go                 # ProductConfig — product-level customization
│   ├── orchestrator.go            # RunSingle, RunMultiV2, CLI framework
│   ├── viper.go                   # Viper config: YAML + env + flags, ConfigToRunContext
│   ├── serial.go                  # serial port listing, auto-detection
│   ├── ble_ws_client.go           # WebSocket BLE client
│   ├── ble_ws_types.go            # WebSocket protocol types
│   ├── ble_bridge.go              # Python bleak BLE bridge (macOS)
│   ├── context.go                 # RunContext: preflight, flash, UART, scripts
│   ├── testnode.go                # TestNode tree, Walk engine, NodeCtx, Capability
│   ├── phase.go                   # PhaseConfig
│   ├── config.go                  # config helpers
│   ├── report.go                  # HTML report generation
│   ├── results.go                 # TestResult types
│   ├── setup_results.go           # helper constructors for setup/measured results
│   ├── upload.go                  # platform upload + age encryption
│   ├── platform.go                # platform client singleton
│   ├── transcribe.go              # STT integration
│   ├── companion.go               # companion app lifecycle (install, forward, health)
│   ├── audio.go                   # audio playback helpers
│   ├── audio_embed.go             # embedded reference audio (speech, wake tone)
│   ├── describe.go                # describe command (build info, firmware hashes)
│   ├── firmware.go                # firmware hash utilities
│   ├── identity.go                # device identity resolution
│   ├── vars.go                    # build-time variables (ldflags)
│   ├── buildinfo.go               # version info
│   └── embed/                     # embedded assets
│       ├── ble_bridge.py              # bleak BLE bridge script
│       ├── ppk2_server.py             # PPK2 WebSocket bridge
│       ├── companion/anf-instrument.apk
│       └── audio/                     # reference audio files
├── nrf/                        # nRF5340/nRF53 family
│   ├── register.go                # init() — registers J-Link/nrfutil instrument factories
│   ├── flash.go                   # FlashDevice: sector/full erase, APP+NET
│   ├── instrument_jlink.go        # JLinkProgrammer, JLinkDUTIdentifier, JLinkUART
│   ├── instrument_nrfutil.go      # NrfutilProgrammer (nrfutil device program)
│   ├── smp.go                     # MCUboot OTA over BLE (SMP protocol)
│   ├── jlink_uart.go              # J-Link VCOM info
│   ├── serial.go                  # serial number generation
│   ├── reprovision.go             # UICR re-provisioning
│   └── doctor.go                  # prerequisite checks (nrfjprog, nrfutil)
├── esp32/                      # ESP32-S3 family
│   ├── esptool.go                 # EsptoolProgrammer, EsptoolIdentifier
│   ├── usbcdc.go                  # USBCDCTransport (USB CDC serial)
│   └── doctor.go                  # prerequisite checks (esptool)
├── go.mod
└── go.sum
```
