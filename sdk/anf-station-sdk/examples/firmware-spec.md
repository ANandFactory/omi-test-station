# [Product Name] Firmware Spec

> Fill in this template before writing BLE or UART test phases. Your test
> station talks to the firmware via these protocols — document the contract.

## Versions

| Component | Version | Source |
|-----------|---------|--------|
| Firmware | | Git tag |
| SDK / RTOS | | e.g. NCS v2.9.0 / Zephyr |
| SoC | | e.g. nRF5340 |

## How to get sources

```bash
# TODO: replace with your firmware repo
git clone <firmware-repo>
cd firmware && git checkout <tag>
ls src/   # source files referenced below
```

---

## UART Autotest Protocol (if applicable)

> For FCT phases that run on-chip self-tests via UART.
> Document the command, output format, and expected test IDs.

### Command

```
autotest\r\n
```

### Output format

```
[AUTOTEST START]
test_id: flash_rw PASS 2 ms
test_id: imu_accel PASS 9760 mm/s2
test_id: mic_rms PASS 393 rms
...
[AUTOTEST PASS] 28/28
```

### Line format

```
test_id: <id> <PASS|FAIL|SKIP> <value> <unit>
```

### Test IDs

> List every test ID the firmware reports, with expected ranges.

| Test ID | Component | Unit | Min | Max | Source |
|---------|-----------|------|-----|-----|--------|
| `flash_rw` | QSPI NOR | ms | 0 | 500 | `autotest_flash()` |
| `imu_accel` | IMU | mm/s2 | 7000 | 12000 | `autotest_imu()` |
| `mic_rms` | Microphone | rms | 20 | 20000 | `autotest_mic()` |

---

## BLE Services (if applicable)

> For System/RF phases that test over BLE.
> Document every service, characteristic, and expected behavior.

### Services Overview

| # | Service | UUID | Purpose |
|---|---------|------|---------|
| 1 | Audio | `19B10000-...` | Audio streaming (online) |
| 2 | Storage | `30295780-...` | Offline audio ring buffer |
| 3 | DIS | `0000180A-...` | Device Information (standard) |
| 4 | BAS | `0000180F-...` | Battery Service (standard) |

### Characteristic Detail

> For each characteristic your tests read/write, document the UUID,
> properties, and data format.

```
Service: Audio (19B10000-...)
├── Audio Data    19B10001-...  [notify]     Opus frames, 20ms each
├── Audio Codec   19B10002-...  [read]       uint8: codec ID (1=PCM, 20=Opus16, 21=Opus8)
└── Audio Control 19B10003-...  [write]      0x00=stop, 0x01=start
```

### Connection Parameters

| Parameter | Value | Notes |
|-----------|-------|-------|
| Advertising interval | | ms |
| Advertising duration | | seconds before stopping |
| Connection interval | | ms |
| MTU | | bytes (negotiated) |
| PHY | | 1M / 2M / Coded |

---

## OTA Update Protocol (if applicable)

> Document the DFU mechanism if your System phase tests OTA.

| Field | Value |
|-------|-------|
| Protocol | MCUboot SMP / DFU / custom |
| Transport | BLE / UART / USB |
| Image format | signed bin / zip / raw |
| Slot layout | dual-slot / single |
| Verification | DIS firmware version / hash / custom |

---

## Audio Pipeline (if applicable)

> For products with microphone → codec → BLE/storage audio path.

```
Mic (PDM) → Codec (Opus) → BLE notify (online)
                          → SD card ring buffer (offline)
```

| Stage | Format | Sample rate | Frame size |
|-------|--------|-------------|------------|
| Capture | PCM 16-bit | 16000 Hz | |
| Encode | Opus | 16000 Hz | 20ms |
| BLE frame | | | bytes per notify |
| Storage frame | | | bytes per packet |
