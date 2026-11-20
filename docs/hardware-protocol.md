# Omi CV1 Hardware Protocol — Test Station Reference

Hardware source: [github.com/BasedHardware/omi](https://github.com/BasedHardware/omi) `hardware/consumer/`
Schematic: `electrical/mainboard/schematic.pdf` (Seeed Studio, Rev v0.5, KiCad E.D.A. 9.0.0)
Test station code: `station/*.go` and `phases/*/phase.go` in this repo.
Firmware BLE protocol: see [`docs/ble-protocol.md`](ble-protocol.md).

---

## 1. Board Overview

**Mainboard:** Omi 2, 5 schematic sheets (nRF5340, nRF7002/RF, Peripherals, Charger/Power, Revision History)

| Component | Part | Designator | Interface | Schematic Sheet |
|---|---|---|---|---|
| Main SoC | nRF5340-CLAA (dual-core BLE) | U1/U19 | — | nRF5340 (2/5) |
| Wi-Fi | nRF7002-CEAA-R7 | U2/U20 | QSPI to nRF5340 | nRF7002 (3/5) |
| NAND Flash 8GB | CSNP4GCR01-DPW | U7 | SD/MMC (SD_SCK, SD_MISO, SD_MOSI, SD_CS) | Peripherals (4/5) |
| QSPI NOR Flash 2MB | P25Q16SH-UXH-IR | U12 | QSPI (QSPLDI0-3, QSPLCLK, QSPLCS) | Peripherals (4/5) |
| IMU 6-axis | LSM6DS3TR-C | U5 | I2C (I6E_SDA, I6E_SCL, I6E_INT) | Peripherals (4/5) |
| Microphone 1 | TDK T5838 (MMICT5838-00-012) | MIC1 | PDM (PDM_DATA, PDM_CLK, PDM_THSEL, PDM_WAKE) | Peripherals (4/5) |
| Microphone 2 | TDK T5838 | MIC2 | PDM (shared bus with MIC1) | Peripherals (4/5) |
| RGB LED (x2) | MHPA0606RGBDT | D2, D7 | GPIO (LED_RED, LED_GREEN, LED_BLUE) | Peripherals (4/5) |
| Vibration Motor | LBM0525A4123F | D5 | GPIO PWM (MOTOR_PWM) via U10 load switch | Peripherals (4/5) |
| User Button | TS-1001S | K2 | GPIO (USER_BTN) with 10K pullup | Peripherals (4/5) |
| Battery Charger | BQ25101YFPR | U15 | VBAT, CHG_STA_n, Icharge=135mA | Charger (5/5) |
| Battery Protection | LLT73091-0003 | U14 (GLF73910) | VBAT, over-discharge cutoff at 3.0V | Charger (5/5) |
| DCDC Buck | TPS628438YKAR | U13 | 3.3V from VBAT, SYS_SHNTB_n shutdown | Charger (5/5) |
| Diplexer | LFD182G45DCHD277 | U3 | 2.4GHz BLE/WiFi antenna path | nRF7002 (3/5) |
| Level Shifter | TXS0104EYZTR | U4 | Mic PDM voltage translation | Peripherals (4/5) |
| PDM Enable Switch | SGM2036S (via NAND gate U9) | U8/U9 | PDM_EN controls mic power | Peripherals (4/5) |
| RF Switch | FM8625H | U10 (analog switch) | SW_CTRL1, CDET_REQ for antenna path | nRF5340 (2/5) |

---

## 2. Debug Interface — J-Link/SWD

**Connector:** J1 (GT-BD353FSV06—D6B0201) BTB connector, 6+4 pin

| Pin | Signal | Purpose |
|---|---|---|
| 1 | VBUS | 5V from charger USB |
| 2 | RESET | nRF5340 reset |
| 3 | TxD | UART TX (nRF5340 → J-Link VCOM) |
| 4 | SWDCLK | SWD clock |
| 5 | RxD | UART RX (J-Link VCOM → nRF5340) |
| 6 | SWDIO | SWD data |
| S1-S5 | GND | Signal ground |

**J-Link probe:** SEGGER J-Link V9+ (station uses S/N 69730329). Connected via SWD (SWDIO + SWDCLK) for debug access and UART VCOM for serial communication.

**Tool:** `nrfjprog` (Nordic command-line programmer), always called with `-f NRF53` for nRF5340 family.

### 2a. nRF5340 Dual-Core Architecture

| Core | Name | Flash Region | Purpose |
|---|---|---|---|
| Application (APP) | Cortex-M33 | 0x00000000 - 0x000FFFFF (1MB) | Main firmware, BLE host, audio pipeline |
| Network (NET) | Cortex-M33 | 0x01000000 - 0x0103FFFF (256KB) | BLE controller (SoftDevice) |

Both cores have independent flash. Test station flashes APP hex then NET hex separately.

### 2b. FICR — Factory Information Configuration Registers (Read-Only)

FICR is factory-programmed by Nordic. Survives ERASEALL. Source of immutable chip identity.

| Register | Address | Size | Go Code |
|---|---|---|---|
| DEVICEID[0..1] (Chip UID) | 0x00FF0204 | 8 bytes | `flash.go:277` `ReadChipUID()` |
| INFO.PART | 0x00FF020C | 4 bytes | `flash.go:325` |
| INFO.VARIANT | 0x00FF0210 | 4 bytes (ASCII) | `flash.go:332` |
| INFO.PACKAGE | 0x00FF0214 | 4 bytes | `flash.go:334` |
| INFO.RAM | 0x00FF0218 | 4 bytes (KB) | `flash.go:328` |
| INFO.FLASH | 0x00FF021C | 4 bytes (KB) | `flash.go:329` |
| DEVICEADDR[0..1] (BT addr) | 0x00FF00A4 | 8 bytes (48-bit) | `flash.go:340-358` |

**Expected values for nRF5340-CLAA:**

| Field | Value |
|---|---|
| PART | 0x5340 |
| VARIANT | CLAA |
| PACKAGE | QF (QFN, 0x2005) |
| RAM | 512 KB |
| FLASH | 1024 KB |

### 2c. UICR — User Information Configuration Registers

UICR is writable via nrfjprog. Survives `--sectorerase` but is lost on `--recover` (ERASEALL).

**Omi serial cache format** at 0x00FF8200 (32 bytes):

```
Offset  Size  Field          Go Code
 0      4     magic          0x4F4D4931 ("OMI1" LE)    flash.go:384-385
 4      4     length         serial string length       flash.go:388
 8      24    serial         ASCII serial string        flash.go:392
```

| Operation | Go Function | nrfjprog Command |
|---|---|---|
| Check if provisioned | `hasUICRCache()` | `--memrd 0x00FF8200 --n 4` → check for `4F4D4931` |
| Read serial | `ReadUICRSerial()` | `--memrd 0x00FF8200 --n 32` → parse magic+length+string |
| Write serial | `uicrMemwr()` | `--memwr 0x00FF8200 --val <word>` (word by word, 4 bytes each) |

### 2d. APPROTECT — Access Port Protection

The nRF5340 has hardware access protection that blocks SWD debug access. Golden firmware re-enables APPROTECT on boot.

| Register | Address | Unlock Value | Go Code |
|---|---|---|---|
| PROTECT | 0x50004000 | 0x50FA50FA | `flash.go:400` |
| SECUREPROTECT | 0x50004004 | 0x50FA50FA | `flash.go:400` |

`DisableSecureAPProtect()` writes unlock value to both registers after every `--recover`.

---

## 3. Flash Sequence

APPROTECT-safe flash procedure used by all phases. Source: `station/flash.go:105-245`.

### 3a. Standard Flash (Provisioned Device)

```
1. hasUICRCache() → check 0x00FF8200 for magic "OMI1"
   ├─ if YES → use --sectorerase (preserves UICR serial)
   └─ if NO  → full flash with --recover

2. nrfjprog --sectorerase --program <app.hex> --verify -f NRF53 --snr <serial>
3. nrfjprog --sectorerase --program <net.hex> --verify -f NRF53 --snr <serial> --coprocessor CP_NETWORK
4. nrfjprog --reset -f NRF53 --snr <serial>
```

### 3b. Fresh Device (No UICR)

```
1. nrfjprog --recover -f NRF53 --snr <serial>           # ERASEALL (clears everything)
2. DisableSecureAPProtect()                               # Unlock SWD after golden FW APPROTECT
3. nrfjprog --program <app.hex> --verify -f NRF53 --snr <serial>
4. nrfjprog --program <net.hex> --verify -f NRF53 --snr <serial> --coprocessor CP_NETWORK
5. nrfjprog --reset -f NRF53 --snr <serial>
```

### 3c. Flash Regions per Phase

| Phase | APP Core | NET Core | Method |
|---|---|---|---|
| Provision | — | — | No flash (provision only) |
| FCT | Test firmware | Test firmware | Sector erase |
| RF | Test firmware | — | Sector erase |
| Acoustic | Test firmware | — | Sector erase |
| SLT | Test firmware | Test firmware | Sector erase |
| System | Golden firmware | Golden firmware | Sector erase |
| Flash Golden | Production firmware | Production firmware | Sector erase |

---

## 4. UART Protocol — Firmware Autotest

Test firmware communicates results over UART via J-Link VCOM. The nRF5340 UART TX/RX connects through the BTB connector J1 to the J-Link probe's virtual COM port.

### 4a. UART Settings

| Parameter | Value | Go Code |
|---|---|---|
| Baud rate | 115200 (default), configurable per phase | `orchestrator.go:331` |
| DTR | false on macOS, true on Linux | `runner.go:154-157` |
| RTS | false on macOS, true on Linux | `runner.go:154-157` |

**Known issue:** J-Link VCOM DTR pin resets the nRF5340. Go serial sets `dtr=false; rts=false` before open on macOS to prevent reset.

### 4b. Test Modes

**Marked mode** (FCT, RF): firmware sends start/end markers around results.

```
<boot output>
FCT_START                          ← StartMark
RESULT|flash_id|P|...|...|...|ms   ← result lines
RESULT|sd_detect|P|...|...|...|ms
...
META|chip_uid=ABCD1234|...         ← metadata
FCT_END                            ← EndPrefix
```

**Sequential mode** (Acoustic, SLT): host sends commands one at a time, firmware responds with results.

```
Host → "acoustic noisefloor\n"    ← command from UARTConfig.Commands[]
FW   → RESULT|mic_noisefloor|P|...
       RESULT|mic_alive|P|...
Host → "acoustic rms\n"
FW   → RESULT|mic_rms_ref|P|...
Host → "acoustic tone 1000\n"
FW   → RESULT|tone_1k_rms|P|...
```

### 4c. Result Line Format

```
RESULT|<test_id>|<verdict>|<measured>|<lower>|<upper>|<units>|<duration_ms>|<detail>
```

Go parser: `station/runner.go:312-344`

| Field | Index | Values | Example |
|---|---|---|---|
| Prefix | 0 | `RESULT` (literal) | `RESULT` |
| Test ID | 1 | snake_case identifier | `flash_id` |
| Verdict | 2 | `P`/`F`/`S` (mapped to PASS/FAIL/SKIP) | `P` |
| Measured | 3 | numeric or string | `2850` |
| Lower Limit | 4 | numeric or empty | `2700` |
| Upper Limit | 5 | numeric or empty | `4200` |
| Units | 6 | string | `mV` |
| Duration (ms) | 7 | integer | `150` |
| Detail | 8+ | free text (pipe-separated remainder) | `Battery OK` |

### 4d. Metadata Line Format

```
META|key1=value1|key2=value2|...
```

Go parser: `station/runner.go:346-355`

### 4e. UART Commands per Phase

| Phase | Commands | StartMark | EndPrefix | Go Code |
|---|---|---|---|---|
| FCT | `autotest` | `FCT_START` | `FCT_END` | `phases/fct/phase.go:80-83` |
| RF | `rf_test` | `RF_TEST_START` | `RF_TEST_END` | `phases/rf/phase.go:76-79` |
| Acoustic | `acoustic noisefloor`, `acoustic rms`, `acoustic tone 1000` | — | — | `phases/acoustic/phase.go:79-80` |
| SLT | `slt mic_to_sd 5`, `slt mic_to_ble 5`, `slt sd_to_ble` | — | — | `phases/slt/phase.go:80-81` |

---

## 5. Component Test Map — FCT Phase

28 hardware tests mapped to schematic components. Groups match firmware `autotest_*` functions.

| Test ID | Group | Component | Designator | Schematic Signal | What It Tests |
|---|---|---|---|---|---|
| `flash_id` | SPI NOR Flash | P25Q16SH 2MB | U12 | QSPLCS, QSPLCLK, QSPLDI0-3 | JEDEC ID read via QSPI |
| `flash_rw` | SPI NOR Flash | P25Q16SH | U12 | QSPI bus | Write pattern → read back → compare |
| `flash_write_speed` | SPI NOR Flash | P25Q16SH | U12 | QSPI bus | Write throughput (KB/s) |
| `flash_read_speed` | SPI NOR Flash | P25Q16SH | U12 | QSPI bus | Read throughput (KB/s) |
| `sd_detect` | SD Card | CSNP4GCR01 8GB | U7 | SD_SCK, SD_MISO, SD_MOSI, SD_CS | Card detect + init |
| `sd_rw` | SD Card | CSNP4GCR01 | U7 | SD/MMC bus | Write pattern → read back → compare |
| `sd_write_speed` | SD Card | CSNP4GCR01 | U7 | SD/MMC bus | Write throughput (KB/s) |
| `sd_read_speed` | SD Card | CSNP4GCR01 | U7 | SD/MMC bus | Read throughput (KB/s) |
| `imu_id` | IMU Sensor | LSM6DS3TR-C | U5 | I6E_SDA, I6E_SCL | WHO_AM_I register (0x6A) |
| `imu_accel` | IMU Sensor | LSM6DS3TR-C | U5 | I6E_INT | Accelerometer reading within range |
| `mic_noisefloor` | Microphone | T5838 (x2) | MIC1, MIC2 | PDM_DATA, PDM_CLK | Noise floor level in quiet |
| `mic_alive` | Microphone | T5838 | MIC1, MIC2 | PDM bus | Audio energy above threshold |
| `mic_hum` | Microphone | T5838 | MIC1, MIC2 | PDM bus | 50/60Hz hum rejection |
| `battery_v` | Battery | GRP1654M1 150mAh | — | VBAT → AIN0 | Voltage: 2700-4200 mV |
| `battery_chg` | Battery | BQ25101YFPR | U15 | CHG_STA_n | Charge status pin state |
| `ble_addr` | BLE Radio | nRF5340 | U1 | — | BT address from FICR |
| `ble_scan` | BLE Radio | nRF5340 | U1 | ANT via diplexer U3 | BLE scan for nearby devices |
| `ble_throughput` | BLE Radio | nRF5340 | U1 | RF_LE | TX/RX throughput (kbps) |
| `ble_per` | BLE Radio | nRF5340 | U1 | RF_LE | Packet Error Rate |
| `ble_stability` | BLE Radio | nRF5340 | U1 | RF_LE | Connection stability over time |
| `ble_bond` | BLE Radio | nRF5340 | U1 | RF_LE | Pairing + bonding |
| `ble_phy` | BLE Radio | nRF5340 | U1 | RF_LE | PHY mode (1M/2M) |
| `rfsw` | BLE Radio | FM8625H RF switch | U10 | SW_CTRL1 | RF switch control |
| `wifi_scan` | WiFi Radio | nRF7002 | U2 | QSPI to nRF5340 | WiFi scan for APs |
| `wifi_ssid` | WiFi Radio | nRF7002 | U2 | Antenna via diplexer U3 | Target SSID found |
| `led_rgb` | Peripherals | MHPA0606RGBDT (x2) | D2, D7 | LED_RED, LED_GREEN, LED_BLUE | RGB LED on/off via GPIO |
| `motor_vib` | Peripherals | LBM0525A4123F | D5 | MOTOR_PWM | Motor vibration via PWM |
| `button` | Peripherals | TS-1001S | K2 | USER_BTN | Button press detection |

---

## 6. Power Architecture

### 6a. Power Rails

```
USB VBUS (5V) ─→ BQ25101 (U15) ─→ VBAT (3.7V LiPo)
                                      │
                                      ├─→ TPS628438 DCDC (U13) ─→ VDD_3V3 (3.3V)
                                      │     └─→ nRF5340, nRF7002, peripherals
                                      │
                                      └─→ GLF73910 Battery Protection (U14)
                                            └─→ Over-discharge cutoff at 3.0V

VDD_3V3 ─→ SGM2036S LDO (U16) ─→ 3.3V analog
VDD_3V3 ─→ SGM2036S LDO (U8)  ─→ 1.8V (IOVDD for nRF7002)
```

### 6b. Charger

| Parameter | Value | Source |
|---|---|---|
| Charger IC | BQ25101YFPR (U15) | Schematic 5/5 |
| Charge current | 135mA (Icharge = 135/RISET, RISET = 1K) | Schematic note |
| Battery | 3.7V 150mAh LiPo (D16×H6.1mm) | BOM #84 |
| Status pin | CHG_STA_n (active low during charge) | Schematic 5/5 |
| Pogo pins | 6× CA02-PG07 magnetic (PP1-PP6) | BOM #57 |

### 6c. Battery Test Parameters

| Test ID | Measurement | Limits | Source |
|---|---|---|---|
| `battery_v` | ADC on VBAT via AIN0 | 2700–4200 mV | FCT firmware |
| `battery_chg` | CHG_STA_n pin level | LOW = charging | FCT firmware |

### 6d. System Shutdown

SYS_SHNTB_n controls the main DCDC (U13). When MCU detects battery < 3.0V, it pulls SYS_SHNTB_n low to cut power. DCDC restarts when battery charges above 3.2V. Source: Schematic 5/5 note.

---

## 7. Audio Path — Hardware

### 7a. Microphone

| Parameter | Value | Source |
|---|---|---|
| Part | TDK T5838 (MMICT5838-00-012) | BOM #29 |
| Quantity | 2 (MIC1, MIC2) | Schematic 4/5 |
| Interface | PDM (clock + data) | PDM_CLK, PDM_DATA |
| Power | VDD via PDM_EN (NAND gate U9 + LDO U8) | Schematic 4/5 |
| Level shift | TXS0104EYZTR (U4) | 1.8V ↔ 3.3V for PDM signals |
| AAD | T5838 Activity Audio Detect (hardware) | WAKE pin |
| Config | Stereo capture → mono downmix in firmware | `mic.c:93-107` |

### 7b. SD Card Storage

| Parameter | Value | Source |
|---|---|---|
| Part | CSNP4GCR01-DPW 8GB NAND | BOM #5 |
| Interface | SD/MMC (4-wire: SCK, MISO, MOSI, CS) | Schematic 4/5 |
| Power | 3.3V via TPS22916 load switch (SD_EN) | U6, Schematic 4/5 |
| Ring buffer | Firmware manages circular buffer on SD | `sd_card.c` |
| Packet size | 444 bytes (4 timestamp + 440 audio data) | `sd_card.h:10-12` |

### 7c. QSPI NOR Flash

| Parameter | Value | Source |
|---|---|---|
| Part | P25Q16SH-UXH-IR 16Mbit (2MB) | BOM #22 |
| Interface | QSPI (4-wire data + clock + CS) | Schematic 4/5 |
| Purpose | Code storage, firmware XIP | nRF5340 QSPI controller |

---

## 8. Wireless — Hardware

### 8a. BLE (nRF5340)

| Parameter | Value | Source |
|---|---|---|
| SoC | nRF5340-CLAA | BOM #21 |
| RF path | Through diplexer U3 (LFD182G45DCHD277) | Schematic 3/5 |
| Antenna | Shared BLE/WiFi dual-band antenna | Via diplexer |
| RF switch | FM8625H (U10) for antenna path control | Schematic 2/5, SW_CTRL1 |
| TX power | Configurable, up to +3dBm | nRF5340 spec |

### 8b. WiFi (nRF7002)

| Parameter | Value | Source |
|---|---|---|
| IC | nRF7002-CEAA-R7 | BOM #20 |
| Interface | QSPI to nRF5340 (host) | Schematic 3/5 |
| Antenna | Shared with BLE via diplexer U3 | Schematic 3/5 |
| Standard | WiFi 6 (802.11ax) | nRF7002 spec |
| Purpose | WiFi scan only (no data transfer in current FW) | FCT test |

---

## 9. Peripherals — Hardware

### 9a. RGB LED

| Parameter | Value | Source |
|---|---|---|
| Part | MHPA0606RGBDT (0.69×0.69mm) | BOM #55 |
| Quantity | 2 (D2, D7) | Schematic 4/5 |
| Control | GPIO direct: LED_RED, LED_GREEN, LED_BLUE | nRF5340 P0 pins |
| Current limit | R1=3.3K (red), R2=10K (green), R3/R51/R52=2.2K/1.2K (blue) | Schematic 4/5 |
| Light pipe | PC light guide (custom D6×H1.9mm) | BOM #78 |

**Test method:** Camera captures baseline (LEDs off) then stimulus (each color on). Delta analysis determines LED color. See `station/led_analysis.go`.

### 9b. Vibration Motor

| Parameter | Value | Source |
|---|---|---|
| Part | LBM0525A4123F (D5.0×H2.5mm) | BOM #85 |
| Control | MOTOR_PWM → load switch U10 (SGM2036S) | Schematic 4/5 |
| Test point | TP6 (motor+), TP7 (motor-) | Schematic 4/5 |
| Voltage | 3V, 85mA, 10000rpm | BOM spec |

### 9c. User Button

| Parameter | Value | Source |
|---|---|---|
| Part | TS-1001S (163gf, 2.6×1.6mm) | BOM #56 |
| Designator | K2 | Schematic 4/5 |
| Signal | USER_BTN with 10K pullup (R12) to VDD_3V3 | Schematic 4/5 |
| Test | Button press detection via GPIO interrupt | FCT firmware |

### 9d. IMU

| Parameter | Value | Source |
|---|---|---|
| Part | LSM6DS3TR-C (LGA-14L) | BOM #26 |
| Interface | I2C (I6E_SDA, I6E_SCL) + interrupt (I6E_INT) | Schematic 4/5 |
| WHO_AM_I | 0x6A | LSM6DS3TR-C datasheet |
| Test | ID register read + accelerometer range check | FCT firmware |

---

## 10. Mechanical

| Part | Material | Dimensions | Manufacturing |
|---|---|---|---|
| Front cover | Aluminium (CNC) | D25.5×H5.5mm | CNC machined |
| Back cover | Aluminium (CNC) | D25.5×H5.5mm | CNC machined |
| Middle frame | PC+ABS | D23.2×H6.35mm | Injection molding |
| Light pipe | PC (translucent) | D6×H1.9mm | SLA/injection |
| Touch pins (x6) | Copper | 1.4×1.4×2.0mm | CNC |
| Wrapper/shell | PC+ABS | — | Injection molding |

---

## 11. Provisioning Protocol

Source: `phases/provision/phase.go`, `station/identity.go`, `station/flash.go`

### 11a. Provisioning Sequence

```
1. J-Link recover → ERASEALL → clean slate
2. DisableSecureAPProtect()
3. ReadChipUID() → FICR DEVICEID[0..1] at 0x00FF0204 (8 bytes, immutable)
4. Platform mint serial → ANF SDK ProvisionDevice(chip_uid) → returns serial string
5. Write UICR serial cache:
   a. Magic "OMI1" (0x4F4D4931) at 0x00FF8200
   b. Length at 0x00FF8204
   c. Serial string at 0x00FF8208 (up to 24 bytes)
6. ReadUICRSerial() → verify readback matches
7. Record: chip_uid, serial, FICR info (part, variant, package, RAM, flash, BT addr)
```

### 11b. Identity Resolution Chain

For all phases after provisioning (`station/identity.go:65-115`):

```
1. ReadChipUID() → FICR DEVICEID (immutable)
2. ReadUICRSerial() → check 0x00FF8200 for "OMI1" magic + serial
   ├─ if found → use it (fast path)
   └─ if empty (after ERASEALL) → check local cache (chip_uid → serial mapping)
      ├─ if cached → use it
      └─ if not → FAIL: "No serial found"
```

---

## 12. Test Phase ↔ Hardware Map

Which hardware is tested by which phase:

| Hardware | Provision | FCT | RF | Acoustic | SLT | System | Flash Golden |
|---|---|---|---|---|---|---|---|
| FICR/UICR | Write | — | — | — | — | — | Verify |
| QSPI Flash | — | R/W + speed | — | — | — | — | — |
| SD Card | — | R/W + speed | — | — | mic→SD | offline audio | — |
| IMU | — | ID + accel | — | — | — | — | — |
| Microphone | — | noise/alive/hum | — | noisefloor/rms/tone | mic tests | online+offline audio | — |
| Battery | — | voltage + charge | — | — | — | battery level (BAS) | — |
| BLE Radio | — | addr/scan/throughput/PER | full RF suite | — | BLE tests | full BLE suite | — |
| WiFi | — | scan + SSID | — | — | — | — | — |
| LED | — | RGB toggle | — | — | — | camera verification | — |
| Motor | — | vibration | — | — | — | — | — |
| Button | — | press detect | — | — | — | — | — |
| Speaker (ext) | — | — | — | playback | playback | playback (online/offline) | — |

---

## 13. Charger Board

Separate PCB connected via pogo pins. Source: `electrical/charger-board/schematic.pdf`

| Component | Part | Purpose |
|---|---|---|
| eFuse | TPS25200DRVR (U1) | USB overcurrent protection, 6.5V/2.8A |
| ESD | TPD1E10B06DPYR (D3) | 5.5V ESD protection |
| Pogo pins (x2) | CA62-PG308 (WH3.3mm) | Magnetic charging contact |
| Magnets (x4) | N52 D3×H3mm | Alignment + retention |

---

## 14. FPC Board

Flexible PCB connecting mainboard to charger contact. Source: `electrical/fpc-board/schematic.pdf`

| Component | Part | Purpose |
|---|---|---|
| BTB Male Connector | ST-BTB-K3570606M (J3) | Mates with mainboard J1 |
| Charging ring | D9.9×H1.0mm | Pogo pin contact surface |
