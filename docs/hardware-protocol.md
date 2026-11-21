# Omi CV1 Hardware Protocol

## Versions

| Component | Version | Source |
|---|---|---|
| Board revision | 5.0 (schematic v0.5) | Firmware DIS `CONFIG_BT_DIS_HW_REV_STR`, schematic title block |
| Schematic | Rev v0.5 | `electrical/mainboard/schematic.pdf` (Seeed Studio, KiCad 9.0.0) |
| Board spec (DTS) | omi-cv1-bsp `bccb1af` | `firmware/omi-cv1-bsp/boards/omi/` (Zephyr module) |
| Production firmware | v3.0.24 | Tag `Omi_CV1_v3.0.24` in [omi repo](https://github.com/BasedHardware/omi) |
| NCS / Zephyr | v2.9.0 / SDK 0.16.8 | Nordic nRF Connect SDK |
| SoC | nRF5340-CLAA | Nordic Semiconductor |

## How to get sources

```bash
# 1. Hardware design files (schematic, BOM, assembly)
git clone https://github.com/BasedHardware/omi
ls omi/hardware/consumer/electrical/mainboard/schematic.pdf
ls omi/hardware/consumer/bom/omi-bom.csv

# 2. Board spec (device tree) — submodule in this repo
git submodule update --init firmware/omi-cv1-bsp
ls firmware/omi-cv1-bsp/boards/omi/omi_nrf5340_cpuapp.dts

# 3. Production firmware source
cd omi && git checkout Omi_CV1_v3.0.24
ls firmware/omi/src/transport.c   # BLE services
ls firmware/omi/src/storage.c     # ring buffer
ls firmware/omi/src/mic.c         # audio capture
```

Companion doc: [`docs/ble-protocol.md`](ble-protocol.md) — firmware BLE services, GATT characteristics, audio/storage protocols.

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

## 2. Pin Assignment — Device Tree

Source: `firmware/omi-cv1-bsp/boards/omi/` — Zephyr device tree (.dts/.dtsi) files. These are the actual pin assignments the firmware uses.

### 2a. GPIO Pin Map

| Peripheral | Signal | nRF5340 Pin | Direction | DTS Node | DTS File |
|---|---|---|---|---|---|
| UART | TX | P0.03 | Out | `uart0` | `omi-pinctrl.dtsi` |
| UART | RX | P0.02 | In (pullup) | `uart0` | `omi-pinctrl.dtsi` |
| I2C (IMU) | SDA | P1.15 | I/O (pullup) | `i2c2` | `omi-pinctrl.dtsi` |
| I2C (IMU) | SCL | P1.14 | Out (pullup) | `i2c2` | `omi-pinctrl.dtsi` |
| PDM (Mic) | CLK | P1.01 | Out | `pdm0` | `omi-pinctrl.dtsi` |
| PDM (Mic) | DIN | P1.00 | In | `pdm0` | `omi-pinctrl.dtsi` |
| PDM | EN | P1.04 | Out | `pdm_en_pin` | `omi_nrf5340_cpuapp.dts` |
| PDM | THSEL | P1.05 | Out | `pdm_thsel_pin` | `omi_nrf5340_cpuapp.dts` |
| PDM | WAKE | P1.02 | In | `pdm_wake_pin` | `omi_nrf5340_cpuapp.dts` |
| QSPI (nRF7002) | SCK | P0.17 | Out | `qspi` | `omi-pinctrl.dtsi` |
| QSPI (nRF7002) | IO0 | P0.13 | I/O | `qspi` | `omi-pinctrl.dtsi` |
| QSPI (nRF7002) | IO1 | P0.14 | I/O | `qspi` | `omi-pinctrl.dtsi` |
| QSPI (nRF7002) | IO2 | P0.15 | I/O | `qspi` | `omi-pinctrl.dtsi` |
| QSPI (nRF7002) | IO3 | P0.16 | I/O | `qspi` | `omi-pinctrl.dtsi` |
| QSPI (nRF7002) | CSN | P0.18 | Out | `qspi` | `omi-pinctrl.dtsi` |
| SPI3 (SD+Flash) | SCK | P1.07 | Out | `spi3` | `omi-pinctrl.dtsi` |
| SPI3 (SD+Flash) | MOSI | P1.09 | Out | `spi3` | `omi-pinctrl.dtsi` |
| SPI3 (SD+Flash) | MISO | P1.08 | In (pullup) | `spi3` | `omi-pinctrl.dtsi` |
| SPI3 | CS0 (SD) | P1.11 | Out | `sdhc0` | `omi_nrf5340_cpuapp.dts` |
| SPI3 | CS1 (NOR Flash) | P0.11 | Out | `spi_flash` | `omi_nrf5340_cpuapp.dts` |
| NOR Flash | WP | P0.19 | Out | `spi_flash` | `omi_nrf5340_cpuapp.dts` |
| NOR Flash | HOLD | P0.10 | Out | `spi_flash` | `omi_nrf5340_cpuapp.dts` |
| PWM0 (LED) | CH0 (Blue) | P0.20 | Out | `pwm0` | `omi-pinctrl.dtsi` |
| PWM0 (LED) | CH1 (Green) | P0.21 | Out | `pwm0` | `omi-pinctrl.dtsi` |
| PWM0 (LED) | CH2 (Red) | P0.22 | Out | `pwm0` | `omi-pinctrl.dtsi` |
| Button | USR_BTN | P0.26 | In (pullup, active low) | `usr_btn` | `omi_nrf5340_cpuapp.dts` |
| Motor | MOTOR_PWM | P0.25 | Out (active high) | `motor_pin` | `omi_nrf5340_cpuapp.dts` |
| Power | SYS_SHNTB_n | P0.05 | Out (active low) | `power_pin` | `omi_nrf5340_cpuapp.dts` |
| Battery | VBAT_READ | P0.06 | In (ADC) | `bat_read_pin` | `omi_nrf5340_cpuapp.dts` |
| Battery | CHG_STA_n | P0.07 | In | `bat_chg_pin` | `omi_nrf5340_cpuapp.dts` |
| IMU | EN | P1.12 | Out (high drive) | `lsm6dsl_en_pin` | `omi_nrf5340_cpuapp.dts` |
| IMU | IRQ | P1.13 | In (active high) | `lsm6ds3tr_c` | `omi_nrf5340_cpuapp.dts` |
| SD Card | EN | P1.10 | Out (default high) | `sdcard_en_pin` | `omi_nrf5340_cpuapp.dts` |
| RF Switch | EN | P1.03 | Out (active high) | `rfsw_en_pin` | `omi_nrf5340_cpuapp.dts` |

### 2b. Peripheral Configuration

| Peripheral | DTS Node | Key Config | Source |
|---|---|---|---|
| UART0 | `&uart0` | 115200 baud, 8N1 | `omi_nrf5340_cpuapp.dts:149-155` |
| I2C2 (IMU) | `&i2c2` | Standard mode (100 kHz), addr 0x6A | `omi_nrf5340_cpuapp.dts:186-199` |
| PDM0 (Mic) | `&pdm0` | Clock source PCLK32M_HFXO | `omi_nrf5340_cpuapp.dts:169-184` |
| SPI3 (SD+Flash) | `&spi3` | SD max 24 MHz, NOR Flash max 10 MHz | `omi_nrf5340_cpuapp.dts:201-236` |
| QSPI (nRF7002) | `&qspi` | 24 MHz, quad mode | `omi_nrf5340_cpuapp.dts:245-259` |
| PWM0 (LED) | `&pwm0` | 1 kHz, inverted polarity | `omi_nrf5340_cpuapp.dts:12-26, 238-243` |
| ADC | `&adc` | Battery voltage via AIN0 (P0.06) | `omi_nrf5340_cpuapp.dts:161-163` |
| Audio clock | `&clock` | HFCLKAUDIO = 12.288 MHz | `omi_nrf5340_cpuapp.dts:165-167` |

### 2c. NOR Flash Identity (JEDEC)

From DTS `spi_flash` node — used by test station to verify correct flash IC:

| Field | Value |
|---|---|
| JEDEC ID | `85 60 15` (Puya P25Q16SH) |
| Size | 16 Mbit (2 MB) |
| Quad enable | S2B1v1 |

### 2d. Flash Partitions (APP Core)

Source: `omi-cpuapp_partitioning.dtsi`

| Partition | Label | Address | Size | Purpose |
|---|---|---|---|---|
| MCUboot | `mcuboot` | 0x00000000 | 64 KB | Bootloader |
| Slot 0 (Secure) | `image-0` | 0x00010000 | 256 KB | Active firmware (secure) |
| Slot 0 (Non-Secure) | `image-0-nonsecure` | 0x00050000 | 192 KB | Active firmware (non-secure) |
| Slot 1 (Secure) | `image-1` | 0x00080000 | 256 KB | OTA staging (secure) |
| Slot 1 (Non-Secure) | `image-1-nonsecure` | 0x000C0000 | 192 KB | OTA staging (non-secure) |
| Storage | `storage` | 0x000F8000 | 32 KB | NVS / settings |

### 2e. SRAM Layout

| Region | Address | Size | Purpose |
|---|---|---|---|
| Secure image | 0x20000000 | 256 KB | Secure Zephyr (TF-M) |
| Non-Secure image | 0x20040000 | 192 KB | Application Zephyr |
| Shared | 0x20070000 | 64 KB | IPC shared memory (APP ↔ NET) |

---

## 3. Debug Interface — J-Link/SWD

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

### 3a. nRF5340 Dual-Core Architecture

| Core | Name | Flash Region | Purpose |
|---|---|---|---|
| Application (APP) | Cortex-M33 | 0x00000000 - 0x000FFFFF (1MB) | Main firmware, BLE host, audio pipeline |
| Network (NET) | Cortex-M33 | 0x01000000 - 0x0103FFFF (256KB) | BLE controller (SoftDevice) |

Both cores have independent flash. Test station flashes APP hex then NET hex separately.

### 3b. FICR — Factory Information Configuration Registers (Read-Only)

FICR is factory-programmed by Nordic. Survives ERASEALL. Source of immutable chip identity.

| Register | Address | Size | nrfjprog |
|---|---|---|---|
| DEVICEID[0..1] (Chip UID) | 0x00FF0204 | 8 bytes | `--memrd 0x00FF0204 --n 8` |
| INFO.PART | 0x00FF020C | 4 bytes | `--memrd 0x00FF020C --n 4` |
| INFO.VARIANT | 0x00FF0210 | 4 bytes (ASCII) | `--memrd 0x00FF0210 --n 4` |
| INFO.PACKAGE | 0x00FF0214 | 4 bytes | `--memrd 0x00FF0214 --n 4` |
| INFO.RAM | 0x00FF0218 | 4 bytes (KB) | `--memrd 0x00FF0218 --n 4` |
| INFO.FLASH | 0x00FF021C | 4 bytes (KB) | `--memrd 0x00FF021C --n 4` |
| DEVICEADDR[0..1] (BT addr) | 0x00FF00A4 | 8 bytes (48-bit) | `--memrd 0x00FF00A4 --n 8` |

**Expected values for nRF5340-CLAA:**

| Field | Value |
|---|---|
| PART | 0x5340 |
| VARIANT | CLAA |
| PACKAGE | QF (QFN, 0x2005) |
| RAM | 512 KB |
| FLASH | 1024 KB |

### 3c. UICR — User Information Configuration Registers

UICR is writable via nrfjprog. Survives `--sectorerase` but is lost on `--recover` (ERASEALL).

**Omi UICR cache format** at 0x00FF8200 (48 bytes):

```
Offset  Size  Field
 0      4     magic          0x4F4D4931 ("OMI1" little-endian)
 4      4     length         serial string byte count
 8      24    serial         ASCII serial string (null-padded)
32      4     rev_len        board revision byte count (0xFFFFFFFF = not set)
36      12    board_rev      ASCII board revision (null-padded, e.g. "5.0")
```

Old devices: offset 32 reads 0xFFFFFFFF (erased flash) — no board revision, still valid.
New devices: `rev_len` holds a small number (1–12) and `board_rev` contains the PCB revision string.

| Operation | nrfjprog Command |
|---|---|
| Check if provisioned | `--memrd 0x00FF8200 --n 4 -f NRF53` → check for `4F4D4931` |
| Read serial | `--memrd 0x00FF8200 --n 32 -f NRF53` → parse magic+length+string |
| Read board rev | `--memrd 0x00FF8200 --n 48 -f NRF53` → parse rev_len+board_rev at offset 32 |
| Write serial | `--memwr 0x00FF8200 --val <word> -f NRF53` (word by word, 4 bytes each) |
| Write board rev | `--memwr 0x00FF8220 --val <word> -f NRF53` (rev_len then rev words) |

### 3d. APPROTECT — Access Port Protection

The nRF5340 has hardware access protection that blocks SWD debug access. Golden firmware re-enables APPROTECT on boot.

| Register | Address | Unlock Value | nrfjprog |
|---|---|---|---|
| PROTECT | 0x50004000 | 0x50FA50FA | `--memwr 0x50004000 --val 0x50FA50FA` |
| SECUREPROTECT | 0x50004004 | 0x50FA50FA | `--memwr 0x50004004 --val 0x50FA50FA` |

Both registers must be written after every `--recover` to re-enable SWD access.

---

## 4. Flash Sequence

APPROTECT-safe nRF5340 flash procedure using `nrfjprog`.

### 4a. Standard Flash (Provisioned Device)

```
1. nrfjprog --memrd 0x00FF8200 --n 4 -f NRF53           # check for "OMI1" magic
   ├─ if 4F4D4931 → use --sectorerase (preserves UICR serial)
   └─ if FFFFFFFF → full flash with --recover (see 3b)

2. nrfjprog --sectorerase --program <app.hex> --verify -f NRF53 --snr <jlink_sn>
3. nrfjprog --sectorerase --program <net.hex> --verify -f NRF53 --snr <jlink_sn> --coprocessor CP_NETWORK
4. nrfjprog --reset -f NRF53 --snr <jlink_sn>
```

### 4b. Fresh Device (No UICR)

```
1. nrfjprog --recover -f NRF53 --snr <jlink_sn>         # ERASEALL (clears everything)
2. nrfjprog --memwr 0x50004000 --val 0x50FA50FA -f NRF53 # unlock APPROTECT
   nrfjprog --memwr 0x50004004 --val 0x50FA50FA -f NRF53 # unlock SECUREPROTECT
3. nrfjprog --program <app.hex> --verify -f NRF53 --snr <jlink_sn>
4. nrfjprog --program <net.hex> --verify -f NRF53 --snr <jlink_sn> --coprocessor CP_NETWORK
5. nrfjprog --reset -f NRF53 --snr <jlink_sn>
```

### 4c. Flash Regions per Phase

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

## 5. UART Protocol — Firmware Autotest

Test firmware communicates results over UART via J-Link VCOM. The nRF5340 UART TX/RX connects through the BTB connector J1 to the J-Link probe's virtual COM port.

### 5a. UART Settings

| Parameter | Value |
|---|---|
| Baud rate | 115200 |
| Data bits | 8 |
| Stop bits | 1 |
| Parity | None |
| Flow control | None |

**Known issue:** J-Link VCOM DTR pin is wired to nRF5340 RESET. Setting DTR high resets the chip. On macOS, set `DTR=false; RTS=false` before opening the port.

### 5b. Test Modes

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
Host → "acoustic noisefloor\n"
FW   → RESULT|mic_noisefloor|P|...
       RESULT|mic_alive|P|...
Host → "acoustic rms\n"
FW   → RESULT|mic_rms_ref|P|...
Host → "acoustic tone 1000\n"
FW   → RESULT|tone_1k_rms|P|...
```

### 5c. Result Line Format

```
RESULT|<test_id>|<verdict>|<measured>|<lower>|<upper>|<units>|<duration_ms>|<detail>
```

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

### 5d. Metadata Line Format

```
META|key1=value1|key2=value2|...
```

### 5e. UART Commands per Phase

| Phase | Commands | StartMark | EndPrefix | Mode |
|---|---|---|---|---|
| FCT | `autotest` | `FCT_START` | `FCT_END` | Marked |
| RF | `rf_test` | `RF_TEST_START` | `RF_TEST_END` | Marked |
| Acoustic | `acoustic noisefloor`, `acoustic rms`, `acoustic tone 1000` | — | — | Sequential |
| SLT | `slt mic_to_sd 5`, `slt mic_to_ble 5`, `slt sd_to_ble` | — | — | Sequential |

---

## 6. Component Test Map — FCT Phase

28 hardware tests mapped to schematic components. Groups match firmware `autotest_*` functions in test firmware.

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

## 7. Power Architecture

### 10a. Power Rails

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

### 10b. Charger

| Parameter | Value | Source |
|---|---|---|
| Charger IC | BQ25101YFPR (U15) | Schematic 5/5 |
| Charge current | 135mA (Icharge = 135/RISET, RISET = 1K) | Schematic note |
| Battery | 3.7V 150mAh LiPo (D16×H6.1mm) | BOM #84 |
| Status pin | CHG_STA_n (active low during charge) | Schematic 5/5 |
| Pogo pins | 6× CA02-PG07 magnetic (PP1-PP6) | BOM #57 |

### 8c. Battery Test Parameters

| Test ID | Measurement | Limits | Source |
|---|---|---|---|
| `battery_v` | ADC on VBAT via AIN0 | 2700–4200 mV | FCT firmware |
| `battery_chg` | CHG_STA_n pin level | LOW = charging | FCT firmware |

### 7d. System Shutdown

SYS_SHNTB_n controls the main DCDC (U13). When MCU detects battery < 3.0V, it pulls SYS_SHNTB_n low to cut power. DCDC restarts when battery charges above 3.2V. Source: Schematic 5/5 note.

---

## 8. Audio Path — Hardware

### 10a. Microphone

| Parameter | Value | Source |
|---|---|---|
| Part | TDK T5838 (MMICT5838-00-012) | BOM #29 |
| Quantity | 2 (MIC1, MIC2) | Schematic 4/5 |
| Interface | PDM (clock + data) | PDM_CLK, PDM_DATA |
| Power | VDD via PDM_EN (NAND gate U9 + LDO U8) | Schematic 4/5 |
| Level shift | TXS0104EYZTR (U4) | 1.8V ↔ 3.3V for PDM signals |
| AAD | T5838 Activity Audio Detect (hardware) | WAKE pin |
| Config | Stereo capture → mono downmix in firmware | `mic.c:93-107` |

#### AAD (Activity Audio Detection) — T5838 Hardware

The T5838 has built-in AAD: a hardware voice-activity detector that puts the mic into ultra-low-power sleep (~15 µA) when no speech is detected, and wakes on acoustic activity.

**Pin map:**

| Pin | nRF5340 | Dir | Function | Source |
|---|---|---|---|---|
| PDM_CLK | P1.01 | Out | Shared: PDM clock (normal) / FAKE2C bit-bang (AAD config) | `omi-pinctrl.dtsi` |
| PDM_DIN | P1.00 | In | PDM audio data | `omi-pinctrl.dtsi` |
| PDM_EN | P1.04 | Out | 1.8V rail enable (mic VDD + TXS0104 VCCA) | `omi_nrf5340_cpuapp.dts:57-61` |
| THSEL | P1.05 | Out | FAKE2C data line for register writes | `omi_nrf5340_cpuapp.dts:63-67` |
| WAKE | P1.02 | In | AAD wake output — HIGH when speech detected | `omi_nrf5340_cpuapp.dts:69-73` |

**AAD configuration (Mode-A):**

| Parameter | Value | Register | Source |
|---|---|---|---|
| AAD Mode | Mode-A (voice activity) | `REG_AAD_MODE` (0x29) = 0x08 | `t5838_aad.c:28` |
| LPF cutoff | 2.0 kHz | `REG_AAD_A_LPF` (0x35) = 0x02 | `t5838_aad.c:33` |
| Wake threshold | 75 dB SPL | `REG_AAD_A_THR` (0x36) = 0x06 | `t5838_aad.c:34` |
| Config protocol | FAKE2C bit-bang on CLK+THSEL | — | `t5838_aad.c:60-100` |

**Firmware silence detection (`mic.c:aad_track_silence`):**

| Parameter | Kconfig | Default | Effect |
|---|---|---|---|
| Amplitude threshold | `CONFIG_OMI_VAD_ABS_THRESHOLD` | 250 | Avg absolute amplitude per 100ms frame; ≥250 resets silence timer |
| Hold time | `CONFIG_OMI_VAD_HOLD_MS` | 10000 ms | Continuous silence before entering AAD sleep |
| Settle time | `CONFIG_OMI_AAD_SETTLE_MS` | 800 ms | Wait after entering AAD sleep before arming WAKE IRQ |

**AAD lifecycle:**

```
                  10s silence         WAKE pin HIGH
     MIC ACTIVE ──────────► AAD SLEEP ───────────► MIC ACTIVE
     (PDM on)       enter_hw_aad()     exit_hw_aad()   (PDM resumes)
                    ~20ms PDM settle                    ~20ms PDM settle
                    + bit-bang config                   + sd_request_power
                    + 800ms AAD settle                  + mic_resume()
```

1. After boot, mic captures audio normally (PDM active, 16 kHz stereo → mono)
2. `aad_track_silence()` runs per 100ms frame: if `avg_abs_amplitude < 250` for 10 continuous seconds, sets `aad_req_sleep`
3. `enter_hw_aad()`: pauses PDM, disables PDM hardware, bit-bangs T5838 into Mode-A (75 dB, 2.0 kHz LPF), waits 800ms settle, arms WAKE IRQ
4. T5838 hardware monitors ambient sound. When sound >75 dB SPL reaches the mic, WAKE pin asserts HIGH
5. `exit_hw_aad()`: disables WAKE IRQ, releases AAD CLK, powers on SD, resumes PDM
6. First audio frames available ~20ms after PDM resume

**Test implications:**

- After J-Link reset + 15s boot wait, mic enters AAD sleep within 10s of quiet (total ~25s after flash)
- Playing speech WAV may not reliably wake AAD if sound level at mic is <75 dB SPL
- **Must play an AAD wake tone before any audio capture** — a 2s loud tone at -6 dBFS reliably exceeds 75 dB at the mic
- After AAD wake, allow ~1s for PDM to stabilize before measuring audio activity
- During BLE disconnect (offline recording), AAD also powers off SD if >10s quiet — must wake AAD before ring sync
- BLE stays connected during AAD sleep (advertising continues, conn params unchanged since v3.0.24)
- AAD sleep is blocked while a BLE sync transfer is active (`storage_transfer_active()`)

**Test firmware vs production firmware:**

Test firmwares (FCT, SLT, Acoustic) control T5838 via direct GPIO: set THSEL=HIGH for high sensitivity, EN=HIGH for power. They do NOT use the FAKE2C register protocol or AAD mode — the mic is always on during test.

Production firmware (golden-base v3.0.24+) uses the full `t5838_aad.c` driver: `t5838_aad_init()` powers the 1.8V rail via PDM_EN, then `aad_hw_start()` configures the WAKE pin ISR and starts the AAD thread. After 10s silence, the firmware bit-bangs T5838 registers via FAKE2C protocol to enter AAD Mode-A sleep (~15 µA).

**During system test, the golden firmware is production firmware with AAD enabled.** The system test must account for AAD sleep/wake cycles throughout all BLE audio and offline recording phases.

### 10b. SD Card Storage

| Parameter | Value | Source |
|---|---|---|
| Part | CSNP4GCR01-DPW 8GB NAND | BOM #5 |
| Interface | SD/MMC (4-wire: SCK, MISO, MOSI, CS) | Schematic 4/5 |
| Power | 3.3V via TPS22916 load switch (SD_EN) | U6, Schematic 4/5 |
| Ring buffer | Firmware manages circular buffer on SD | `sd_card.c` |
| Packet size | 444 bytes (4 timestamp + 440 audio data) | `sd_card.h:10-12` |

### 8c. QSPI NOR Flash

| Parameter | Value | Source |
|---|---|---|
| Part | P25Q16SH-UXH-IR 16Mbit (2MB) | BOM #22 |
| Interface | QSPI (4-wire data + clock + CS) | Schematic 4/5 |
| Purpose | Code storage, firmware XIP | nRF5340 QSPI controller |

---

## 9. Wireless — Hardware

### 10a. BLE (nRF5340)

| Parameter | Value | Source |
|---|---|---|
| SoC | nRF5340-CLAA | BOM #21 |
| RF path | Through diplexer U3 (LFD182G45DCHD277) | Schematic 3/5 |
| Antenna | Shared BLE/WiFi dual-band antenna | Via diplexer |
| RF switch | FM8625H (U10) for antenna path control | Schematic 2/5, SW_CTRL1 |
| TX power | Configurable, up to +3dBm | nRF5340 spec |

### 10b. WiFi (nRF7002)

| Parameter | Value | Source |
|---|---|---|
| IC | nRF7002-CEAA-R7 | BOM #20 |
| Interface | QSPI to nRF5340 (host) | Schematic 3/5 |
| Antenna | Shared with BLE via diplexer U3 | Schematic 3/5 |
| Standard | WiFi 6 (802.11ax) | nRF7002 spec |
| Purpose | WiFi scan only (no data transfer in current FW) | FCT test |

---

## 10. Peripherals — Hardware

### 10a. RGB LED

| Parameter | Value | Source |
|---|---|---|
| Part | MHPA0606RGBDT (0.69×0.69mm) | BOM #55 |
| Quantity | 2 (D2, D7) | Schematic 4/5 |
| Control | GPIO direct: LED_RED, LED_GREEN, LED_BLUE | nRF5340 P0 pins |
| Current limit | R1=3.3K (red), R2=10K (green), R3/R51/R52=2.2K/1.2K (blue) | Schematic 4/5 |
| Light pipe | PC light guide (custom D6×H1.9mm) | BOM #78 |

**Test method:** Camera captures baseline (LEDs off) then stimulus (each color on). Delta analysis determines LED color by comparing per-channel brightness change.

### 10b. Vibration Motor

| Parameter | Value | Source |
|---|---|---|
| Part | LBM0525A4123F (D5.0×H2.5mm) | BOM #85 |
| Control | MOTOR_PWM → load switch U10 (SGM2036S) | Schematic 4/5 |
| Test point | TP6 (motor+), TP7 (motor-) | Schematic 4/5 |
| Voltage | 3V, 85mA, 10000rpm | BOM spec |

### 10c. User Button

| Parameter | Value | Source |
|---|---|---|
| Part | TS-1001S (163gf, 2.6×1.6mm) | BOM #56 |
| Designator | K2 | Schematic 4/5 |
| Signal | USER_BTN with 10K pullup (R12) to VDD_3V3 | Schematic 4/5 |
| Test | Button press detection via GPIO interrupt | FCT firmware |

### 10d. IMU

| Parameter | Value | Source |
|---|---|---|
| Part | LSM6DS3TR-C (LGA-14L) | BOM #26 |
| Interface | I2C (I6E_SDA, I6E_SCL) + interrupt (I6E_INT) | Schematic 4/5 |
| WHO_AM_I | 0x6A | LSM6DS3TR-C datasheet |
| Test | ID register read + accelerometer range check | FCT firmware |

---

## 11. Mechanical

| Part | Material | Dimensions | Manufacturing |
|---|---|---|---|
| Front cover | Aluminium (CNC) | D25.5×H5.5mm | CNC machined |
| Back cover | Aluminium (CNC) | D25.5×H5.5mm | CNC machined |
| Middle frame | PC+ABS | D23.2×H6.35mm | Injection molding |
| Light pipe | PC (translucent) | D6×H1.9mm | SLA/injection |
| Touch pins (x6) | Copper | 1.4×1.4×2.0mm | CNC |
| Wrapper/shell | PC+ABS | — | Injection molding |

---

## 12. Provisioning Protocol

### 12a. Provisioning Sequence

```
1. nrfjprog --recover -f NRF53                           # ERASEALL → clean slate
2. nrfjprog --memwr 0x50004000 --val 0x50FA50FA -f NRF53 # unlock APPROTECT
   nrfjprog --memwr 0x50004004 --val 0x50FA50FA -f NRF53 # unlock SECUREPROTECT
3. nrfjprog --memrd 0x00FF0204 --n 8 -f NRF53            # read FICR DEVICEID (chip UID, immutable)
4. Platform mint serial (chip_uid → serial string)
5. Write UICR serial cache via nrfjprog --memwr:
   a. 0x00FF8200 ← 0x4F4D4931 (magic "OMI1")
   b. 0x00FF8204 ← serial string length
   c. 0x00FF8208 ← serial string (up to 24 bytes, word-aligned writes)
6. Write UICR board revision (if BoardRev is set in binary):
   a. 0x00FF8220 ← board rev string length
   b. 0x00FF8224 ← board rev string (up to 12 bytes, word-aligned writes)
7. nrfjprog --memrd 0x00FF8200 --n 48 -f NRF53           # verify readback matches
8. Record: chip_uid, serial, board_rev, FICR info (part, variant, package, RAM, flash, BT addr)
```

### 12b. Board Revision Enforcement

One binary = one board revision. The `BoardRev` variable is baked at build time via ldflags.

- **Provisioning**: writes board rev to UICR at offset 32 alongside the serial.
- **All other phases**: reads UICR board rev and compares with the binary's `BoardRev`. Mismatch = FAIL before any test runs. Prevents running a 5.0 binary on a 6.0 board.
- **Old devices** (provisioned before this feature): offset 32 reads 0xFFFFFFFF — no board rev, check is skipped.

### 12c. Identity Resolution Chain

For all phases after provisioning:

```
1. Read FICR DEVICEID at 0x00FF0204 (immutable chip UID)
2. Read UICR at 0x00FF8200 → check for "OMI1" magic + serial + board_rev
   ├─ if found → use serial from UICR (fast path)
   ├─ if board_rev at offset 32 ≠ binary's BoardRev → FAIL: revision mismatch
   └─ if 0xFFFFFFFF (after ERASEALL) → look up chip_uid in local cache
      ├─ if cached → use cached serial
      └─ if not → FAIL: device not provisioned
```

---

## 13. Test Phase ↔ Hardware Map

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

## 14. Charger Board

Separate PCB connected via pogo pins. Source: `electrical/charger-board/schematic.pdf`

| Component | Part | Purpose |
|---|---|---|
| eFuse | TPS25200DRVR (U1) | USB overcurrent protection, 6.5V/2.8A |
| ESD | TPD1E10B06DPYR (D3) | 5.5V ESD protection |
| Pogo pins (x2) | CA62-PG308 (WH3.3mm) | Magnetic charging contact |
| Magnets (x4) | N52 D3×H3mm | Alignment + retention |

---

## 15. FPC Board

Flexible PCB connecting mainboard to charger contact. Source: `electrical/fpc-board/schematic.pdf`

| Component | Part | Purpose |
|---|---|---|
| BTB Male Connector | ST-BTB-K3570606M (J3) | Mates with mainboard J1 |
| Charging ring | D9.9×H1.0mm | Pogo pin contact surface |
