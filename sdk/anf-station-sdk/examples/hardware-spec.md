# [Product Name] Hardware Spec

> Fill in this template before writing test phases. Your test station validates
> against this spec — every component listed here maps to a test.

## Versions

| Component | Version | Source |
|-----------|---------|--------|
| Board revision | | Schematic title block |
| Schematic | | PDF or KiCad source |
| SoC | | Datasheet |
| Production firmware | | Git tag or release |

## How to get sources

```bash
# Hardware design files (schematic, BOM, assembly)
# TODO: replace with your repo/paths
ls hardware/schematic.pdf
ls hardware/bom.csv
```

## Board Overview

> List every testable component. For each: part number, interface, and which
> schematic sheet it appears on. This table drives your phase design —
> if it's not here, it won't get tested.

| Component | Part | Interface | Test Method |
|-----------|------|-----------|-------------|
| Main SoC | | | J-Link / UART |
| Flash | | SPI / QSPI | UART autotest |
| IMU | | I2C | UART autotest |
| Microphone | | PDM / I2S | UART autotest |
| LED | | GPIO PWM | UART autotest / camera |
| Motor | | GPIO PWM | UART autotest |
| Button | | GPIO | UART autotest |
| Battery charger | | analog | UART autotest |
| Wireless | | BLE / WiFi | BLE host test |

## Debug Interface

> How you connect to the board for flashing and testing.

| Interface | Connector | Pins | Tool |
|-----------|-----------|------|------|
| SWD | | SWDIO, SWDCLK, GND, VTref | J-Link / nrfjprog |
| UART | | TX, RX, GND | J-Link VCOM / USB-CDC |
| USB | | D+, D-, VBUS, GND | esptool / USB-CDC |

## Power Tree

> Document the power path from USB/battery to each rail.
> Critical for PPK2 power profiling — you need to know where to inject current.

```
USB VBUS (5V)
  → Charger (U?) → VBAT (3.7-4.2V)
    → DCDC (U?) → VDD_3V3 (3.3V)
      → SoC, Flash, IMU, ...
    → LDO (U?) → VDD_1V8 (1.8V)
      → Mic, ...
```

| Rail | Voltage | Source | Consumers |
|------|---------|--------|-----------|
| VBAT | 3.7-4.2V | Battery / Charger | DCDC, LDO |
| VDD_3V3 | 3.3V | DCDC | SoC, Flash, IMU |

## Memory Map (if applicable)

> For SoCs with UICR/OTP/eFuse — document where identity and config are stored.

| Address | Size | Contents | Written by |
|---------|------|----------|------------|
| | | Serial number | Provisioning |
| | | Board revision | Provisioning |
| | | MAC address | Factory (eFuse) |

## Component Test Map

> Map each component to the test phase and test ID that validates it.
> Fill this in AFTER writing your phases — it's the cross-reference.

| Component | Phase | Test ID | Pass Criteria |
|-----------|-------|---------|---------------|
| Flash | FCT | `flash_rw` | Read matches write |
| IMU | FCT | `imu_accel` | 7000-12000 mm/s2 |
| Mic | FCT | `mic_rms` | 20-20000 RMS |
| BLE | System | `ble_connect` | GATT discovery OK |
