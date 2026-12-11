# Hardware Test Points — Omi CV1 PCB v05

Source: KiCad production PCB (v05, 2025-05-27), provided by mae (hardware engineer).

## 1. Test Points (TP1–TP18)

| TP | Net | Description | Layer | Pad Size |
|----|-----|-------------|-------|----------|
| TP1 | ~RESET | nRF5340 reset (active low) | B.Cu | 1x0.9mm |
| TP2 | SWDCLK | SWD clock (debug) | B.Cu | 1x0.9mm |
| TP3 | SWDIO | SWD data (debug) | B.Cu | 1x0.9mm |
| TP4 | P0.02/NFC1 | NFC antenna 1 | B.Cu | 1x0.9mm |
| TP5 | P0.03/NFC2 | NFC antenna 2 | B.Cu | 1x0.9mm |
| TP6 | M+ | Motor/haptic positive | F.Cu | 1.5x0.9mm |
| TP7 | M- | Motor/haptic negative | F.Cu | 1.5x0.9mm |
| TP8 | VDD_1V8 | nRF7002 1.8V LDO | B.Cu | 1x0.9mm |
| TP9 | 3V_SD | SD card 3.0V supply | B.Cu | 1x0.9mm |
| TP10 | VDD_3V3 | Main 3.3V from DCDC (U13) | B.Cu | 1x0.9mm |
| TP11 | bat+ | Battery terminal (before U14 OVP) | B.Cu | 1x0.9mm |
| TP12 | bat+ | Battery terminal (same net as TP11) | F.Cu | 1.6x0.8mm |
| TP13 | GND | Ground | F.Cu | 1.6x0.8mm |
| TP14 | VIN+ | Charger input from dock | B.Cu | 1x0.9mm |
| TP15 | GND | Ground | B.Cu | 1x0.9mm |
| TP16 | Antenna | RF antenna tune (via R46 0Ω) | F.Cu | dia 2.5mm |
| TP17 | Antenna | RF antenna tune (via R47 0Ω) | F.Cu | dia 2.5mm |
| TP18 | GND | Ground | B.Cu | 1x0.9mm |

## 2. Voltage Rails

| Rail | Test Points | Nominal | Source |
|------|-------------|---------|--------|
| bat+ | TP11/TP12 + TP13 | 3.0–4.2V | Li-ion cell |
| VIN+ | TP14 + TP13 | ~5V | Dock eFuse |
| VDD_3V3 | TP10 + TP18 | 3.3V | U13 DCDC |
| VDD_1V8 | TP8 + TP18 | 1.8V | Internal LDO |
| 3V_SD | TP9 + TP15 | 3.0V | SD card supply |

DCDC (U13) enables at VBAT > 2.79V (EN divider: R20=249KΩ / R7=100KΩ).

## 3. Charger IC — BQ25101 (U15)

| Pin | Net | Function |
|-----|-----|----------|
| A1 | VBAT | Battery output |
| A2 | VIN | Charge input from dock |
| B1 | TS | NTC thermistor (R28) |
| B2 | ISET | Charge current set (R8=1KΩ → 135mA) |
| C1 | CHG_STA_n | Charge status to nRF5340 P0.07 |
| C2 | GND | Ground |

### CHG_STA_n (P0.07) Logic

Open-drain output, firmware configures internal pull-up (`battery.c:532`).

| Pin State | Meaning | Firmware `is_charging` |
|-----------|---------|------------------------|
| LOW (0) | Actively charging | `true` |
| HIGH (1) | Not charging (complete, no VIN, or fault) | `false` |

Firmware reads via `gpio_pin_get()` (`battery.c:424-434`). GPIO interrupt on edge triggers `battery_charging_callback()` (`battery.c:175`).

### Charging Debug Procedure

If LED shows solid red while docked:
1. Probe TP14 + TP13 — VIN present (~5V)?
2. Probe U15-C1 / P0.07 — LOW (charging) or HIGH?
3. If VIN present but P0.07 HIGH → charge complete (bat ≥ 4.2V), NTC fault, or IC fault
4. If VIN absent → dock connection or eFuse issue

## 4. Protection IC — U14 (OVP)

Overvoltage protection on bat+ net. Trips at ~4.25V. Keep supply ≤ 4.2V on TP11/TP12.

No test point on board-side VBAT net (after U14) — only bat+ side is accessible.

## 5. Pogo Pads (PP1–PP6)

Six CA02-PG07 pogo pads (1.4×1.4×2.0mm) for dock/fixture contact.

| Pad | X (mm) | Y (mm) | Net |
|-----|--------|--------|-----|
| PP1 | 150.88 | 101.25 | — |
| PP2 | 143.85 | 98.83 | — |
| PP3 | 147.05 | 116.05 | — |
| PP4 | 136.53 | 110.58 | — |
| PP5 | 139.60 | 100.47 | — |
| PP6 | 152.67 | 111.42 | — |

Net assignments: 2× VIN+, 2× GND, 2× alignment/unused (connected via copper zones, not explicit KiCad net labels).

## 6. FPC Debug Connector — J1 (GT-B0353FSV06, 6-pin)

| Pin | Net | Function |
|-----|-----|----------|
| 1 | VDD_3V3 | 3.3V power |
| 2 | ~RESET | Reset (active low) |
| 3 | P0.03/NFC2 | NFC2 / debug |
| 4 | SWDCLK | SWD clock |
| 5 | P0.02/NFC1 | NFC1 / debug |
| 6 | SWDIO | SWD data |
| S1 | GND | Shield ground |
| S2 | VIN+ | Charger input |

## 7. Important Notes for Manufacturing

- **U14 OVP trips at ~4.25V** — never exceed 4.2V on bat+ (TP11/TP12)
- **ADC battery read** requires P0.06 driven LOW (firmware does this in `battery_get_millivolt()`)
- **VIN detect** (P1.06) has 10KΩ/10KΩ divider from VIN+ for dock wake detection
- **TP16/TP17** are RF antenna test pads via 0Ω jumpers R46/R47 — for RF tuning only
- **No board-side VBAT test point** after U14 protection IC
