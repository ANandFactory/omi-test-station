# LED Specification — Omi CV1 Firmware v3.0.24

Source: `omi-cv1-firmware` tag `Omi_CV1_v3.0.24`

## 1. Hardware

Three PWM-controlled LEDs: Red, Green, Blue (`led_red`, `led_green`, `led_blue` in device tree).

Brightness controlled by `dim_ratio` setting (0–100%, default 50%). On boot, if settings load fails, dim_ratio is forced to 30%.

Source: `led.c:25-41`, `settings.c:13,20`

## 2. Main LED State Machine

`set_led_state()` runs every **1 second** in the main loop (`main.c:340-341`). Uses `blink_toggle` (flips each call) for 1s-on/1s-off blink patterns.

### 2a. Priority 1: Device Off

| Condition | Red | Green | Blue | Pattern |
|-----------|-----|-------|------|---------|
| `is_off == true` | OFF | OFF | OFF | All dark |

Source: `main.c:77-79`. Set by `turnoff_all()` in `button.c:349`.

### 2b. Priority 2: RTC Not Synced (offline storage enabled)

When `CONFIG_OMI_ENABLE_OFFLINE_STORAGE` is enabled and `rtc_is_valid() == false` (UTC time not yet set by phone app):

| Condition | Red | Green | Blue | Pattern |
|-----------|-----|-------|------|---------|
| RTC invalid, not charging, not connected | BLINK | OFF | OFF | Red blink 1Hz |
| RTC invalid, charging, not connected | BLINK | ON | OFF | Red blink + solid green |
| RTC invalid, not charging, connected | BLINK | OFF | BLINK (inverse) | Red blink + blue inverse blink |
| RTC invalid, charging, connected | BLINK | ON | BLINK (inverse) | Red blink + solid green + blue inverse blink |

Blue is `!blink_toggle && is_connected` — ON only when blink_toggle is false AND connected. So blue and red alternate: red ON → blue OFF, red OFF → blue ON.

Source: `main.c:82-91`

### 2c. Priority 3: Normal Operation

#### Charging + Battery Full (≥98%)

| Condition | Red | Green | Blue | Pattern |
|-----------|-----|-------|------|---------|
| Charging, battery ≥ 98% | OFF | ON | OFF | Solid green |

Source: `main.c:98-101`. Threshold: `BATTERY_FULL_THRESHOLD_PERCENT = 98` (`main.c:38`).

#### Charging + Battery Not Full (<98%)

| Condition | Red | Green | Blue | Pattern |
|-----------|-----|-------|------|---------|
| Charging, <98%, connected | BLINK (inverse) | BLINK | BLINK (inverse) | Green blink, blue inverse blink |
| Charging, <98%, not connected | BLINK (inverse) | BLINK | OFF | Green blink, red inverse blink |

`blink_toggle` flips each second:
- Toggle=true: green ON, blue OFF, red OFF (connected) or green ON, red OFF (not connected)
- Toggle=false: green OFF, blue ON (connected) or green OFF, red ON (not connected)

Source: `main.c:104-108`

#### Not Charging

| Condition | Red | Green | Blue | Pattern |
|-----------|-----|-------|------|---------|
| Not charging, connected | OFF | OFF | ON | Solid blue |
| Not charging, not connected | ON | OFF | OFF | Solid red |

Source: `main.c:110-113`

### 2d. Summary Table (Normal Operation, RTC valid)

| State | LED Color | Pattern |
|-------|-----------|---------|
| Not charging, BLE connected | Blue | Solid |
| Not charging, BLE disconnected | Red | Solid |
| Charging, battery < 98%, BLE connected | Green + Blue | Alternating blink (green/blue swap each 1s) |
| Charging, battery < 98%, BLE disconnected | Green + Red | Alternating blink (green/red swap each 1s) |
| Charging, battery ≥ 98% | Green | Solid |
| Device off (`is_off`) | — | All dark |

## 3. Safe Mode

When the device enters safe mode (`safe_mode.c:600-609`), the main loop is replaced by a safe mode loop:

| Pattern | Meaning |
|---------|---------|
| Red 50ms ON, 950ms OFF | Safe mode active, waiting for button press to exit |

Source: `safe_mode.c:606-609`

## 4. Error Feedback Patterns

Triggered during boot initialization. Each error plays a blocking sequence (not part of the 1Hz state machine):

1. **RED alert** — 300ms ON, then OFF
2. **500ms pause**
3. **Color-coded blinks** — identifies the failed component

| Error Function | Color | Blinks | Component |
|----------------|-------|--------|-----------|
| `error_settings()` | Red | 1 | Settings/NVS |
| `error_led_driver()` | Red | 2 | LED PWM driver |
| `error_battery_init()` | Yellow (R+G) | 1 | Battery init |
| `error_battery_charge()` | Yellow (R+G) | 2 | Battery charger |
| `error_button()` | Green | 1 | Button/GPIO |
| `error_haptic()` | Magenta (R+B) | 3 | Haptic motor |
| `error_sd_card()` | Cyan (G+B) | 1 | SD NAND card |
| `error_storage()` | Cyan (G+B) | 2 | Storage service |
| `error_transport()` | Blue | 1 | BLE transport |
| `error_codec()` | Magenta (R+B) | 1 | Opus codec |
| `error_microphone()` | Magenta (R+B) | 2 | Microphone/DMIC |

Source: `feedback.c:15-88`, `feedback.h:20-27`

## 5. Shutdown Sequence

`turnoff_all()` (`button.c:342-349`):
1. `led_off()` — all LEDs off immediately
2. `is_off = true` — prevents `set_led_state()` from turning LEDs back on
3. Haptic pulse (100ms), then system powers down peripherals

## 6. Shell Commands

Debug-only LED control via Zephyr shell (`lib/evt/led.c`):

```
led on <0|1|2>    # 0=red, 1=green, 2=blue
led off <0|1|2>
```

Uses direct GPIO (not PWM), bypasses dim_ratio. These are raw overrides — `set_led_state()` will reassert PWM control on the next 1s tick.

## 7. BLE LED Control

The firmware exposes no BLE characteristic for LED control in v3.0.24. LED state is purely driven by internal firmware state (`is_connected`, `is_charging`, `is_off`, `rtc_is_valid`).
