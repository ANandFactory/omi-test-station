# Omi CV1 BLE Protocol — v3.0.24

## Versions

| Component | Version | Source |
|---|---|---|
| Firmware | v3.0.24 | Tag `Omi_CV1_v3.0.24` in [omi repo](https://github.com/BasedHardware/omi) |
| NCS / Zephyr | v2.9.0 / SDK 0.16.8 | Nordic nRF Connect SDK |
| SoC | nRF5340-CLAA | Nordic Semiconductor |

## How to get sources

```bash
git clone https://github.com/BasedHardware/omi
cd omi && git checkout Omi_CV1_v3.0.24
ls firmware/omi/src/transport.c   # BLE services, GATT characteristics
ls firmware/omi/src/storage.c     # ring buffer, offline audio
ls firmware/omi/src/mic.c         # audio capture, PDM, Opus encode
ls firmware/omi/src/sd_card.c     # SD card ring buffer management
```

All line citations below reference `omi/firmware/omi/src/` in the firmware repo.
Companion doc: [`docs/hardware-protocol.md`](hardware-protocol.md) — schematics, pin assignments, memory map, UART protocol.

---

## 1. Services Overview

12 GATT services registered in `transport.c` via `bt_gatt_service_register()` (line 2037-2060):

| # | Service | UUID | Source File |
|---|---------|------|-------------|
| 1 | Audio | `19B10000-E8F2-537E-4F6C-D104768A1214` | `transport.c:212-250` |
| 2 | Settings | `19B10010-E8F2-537E-4F6C-D104768A1214` | `transport.c:252-358` |
| 3 | Features | `19B10020-E8F2-537E-4F6C-D104768A1214` | `transport.c:646-688` |
| 4 | Time Sync | `19B10030-E8F2-537E-4F6C-D104768A1214` | `transport.c:361-423` |
| 5 | Diagnostics | `19B10040-E8F2-537E-4F6C-D104768A1214` | `transport.c:425-690` |
| 6 | Storage | `30295780-4301-EABD-2904-2849ADFEAE43` | `storage.c:84-110` |
| 7 | Haptic | `CAB1AB95-2EA5-4F4D-BB56-874B72CFC984` | `haptic.c` |
| 8 | Button | `23BA7924-0000-1000-7450-346EAC492E92` | `button.c` |
| 9 | Accelerometer | `32403790-0000-1000-7450-BF445E5829A2` | `accel.c` |
| 10 | Capture Mute | (within Settings 19B10015) | `capture_mute_gatt.c` |
| 11 | DIS | `0000180A-…` (BT SIG standard) | Zephyr `CONFIG_BT_DIS` |
| 12 | BAS | `0000180F-…` (BT SIG standard) | Zephyr `CONFIG_BT_BAS` |

---

## 2. Audio Service — Online Streaming Path

**Service UUID:** `19B10000-E8F2-537E-4F6C-D104768A1214`

| Characteristic | UUID | Properties | Handler | Source |
|---|---|---|---|---|
| Audio Data | `19B10001` | READ, NOTIFY | `audio_data_read_characteristic` | `transport.c:225-228` |
| Audio CCC | — | READ, WRITE | `audio_ccc_config_changed_handler` | `transport.c:231` |
| Codec Format | `19B10002` | READ | `audio_codec_read_characteristic` | `transport.c:232-237` |
| Speaker Data | `19B10003` | WRITE, NOTIFY | `audio_data_write_handler` | `transport.c:239-246` (CONFIG_OMI_ENABLE_SPEAKER) |

### 2a. Codec Configuration

| Parameter | Value | Source |
|---|---|---|
| CODEC_ID | 21 (Opus) | `config.h:42` |
| Sample rate | 16000 Hz | `config.h:8` MIC_BUFFER_SAMPLES=1600 for 100ms |
| Channels | 1 (mono) | `codec.c:99` opus_encoder_init(..., 16000, 1, ...) |
| Application | OPUS_APPLICATION_RESTRICTED_LOWDELAY | `config.h:32` |
| Bitrate | 32000 bps | `config.h:33` |
| VBR | enabled (1) | `config.h:34` |
| Complexity | 3 | `config.h:35` |
| DTX | disabled (0) | `codec.c:106` |
| FEC | disabled (0) | `codec.c:107` |
| Frame size | 320 samples (20ms) | `config.h:30` CODEC_PACKAGE_SAMPLES = 160*2 |
| Max output | 160 bytes/frame | `config.h:31` CODEC_OUTPUT_MAX_BYTES = 320/2 |

### 2b. Audio Pipeline

```
mic.c                    codec.c                    transport.c
 mic_thread               codec_entry                pusher
   │                        │                          │
   ├─ dmic_read (100ms)     │                          │
   ├─ stereo→mono           │                          │
   ├─ aad_track_silence     │                          │
   └─ callback_func ──────► codec_receive_pcm          │
       (mic.c:131)           ├─ ring_buf_put           │
                             ├─ k_sem_give             │
                             └─ codec_entry loop:      │
                                ├─ ring_buf_get         │
                                ├─ opus_encode          │
                                └─ _callback ────────► write_to_tx_queue
                                    (codec.c:84)         ├─ ring_buf_put
                                                         └─ k_sem_give → pusher loop:
                                                            ├─ read_from_tx_queue
                                                            ├─ push_to_gatt (BLE notify)
                                                            └─ write_to_storage (SD card)
```

**Sources:**
- `mic.c:138-175` — mic_thread_function: dmic_read loop
- `mic.c:93-107` — interleaved_stereo_to_mono
- `mic.c:110-136` — process_audio_buffer → callback_func (= codec_receive_pcm)
- `codec.c:34-47` — codec_receive_pcm: ring_buf_put + sem_give
- `codec.c:69-89` — codec_entry: ring_buf_get → execute_codec → _callback
- `codec.c:134-144` — execute_codec: opus_encode
- `transport.c:1486-1510` — write_to_tx_queue: ring_buf_put + sem_give
- `transport.c:1752-1813` — pusher: read_from_tx_queue → push_to_gatt + write_to_storage

### 2c. BLE Audio Notification Format

Each notification from `push_to_gatt` (`transport.c:1567-1634`):

```
Offset  Size  Field          Source
 0      1     packet_id_lo   transport.c:1585  id & 0xFF
 1      1     packet_id_hi   transport.c:1586  (id >> 8) & 0xFF
 2      1     index          transport.c:1587  fragment index (0 if single)
 3      N     opus_data      transport.c:1588  memcpy from buffer
```

- `packet_id` (2 bytes LE): monotonic 16-bit counter (`packet_next_index++`, `transport.c:1584`)
- `index`: fragment index within a codec frame (0 if frame fits in one notification)
- `opus_data`: raw Opus CELT encoded audio

**MTU:** Firmware requests 498 (`CONFIG_BT_L2CAP_TX_MTU=498`). Frame size per notification: `min(MTU - 6, remaining_data)` (`transport.c:1576-1577`). `ATT_NOTIFICATION_HEADER_SIZE=3`, `NET_BUFFER_HEADER_SIZE=3` (`transport.c:1471-1472`).

### 2d. TX Throttling

| Constant | Value | Source |
|---|---|---|
| CONFIG_BT_CONN_TX_MAX | 20 | Kconfig |
| AUDIO_TX_RESERVED_SLOTS | 2 | `transport.c:1139` |
| Audio semaphore count | 18 | `transport.c:1144-1146` audio_tx_sem |

Audio pusher blocks on `k_sem_take(&audio_tx_sem, K_FOREVER)` before each notification (`transport.c:1582`). Semaphore released in `on_audio_tx_done` callback when BLE controller confirms TX. This guarantees 2 TX slots always available for battery/diagnostic/status notifications.

### 2e. Subscription Check

Pusher checks subscription every 100 iterations (`transport.c:1733`):
```c
bt_gatt_is_subscribed(conn, &audio_service.attrs[1], BT_GATT_CCC_NOTIFY)
```

If not subscribed (`!conn || !is_subscribed`): frame is not sent over BLE. Audio IS written to ring buffer with session=0 if `is_sd_on()`. If connected AND subscribed but no custody (`live_session == 0`), frames are NOT stored — `invalidate_next = true`. See §3b for the full three-branch breakdown.

### 2f. Mute

Capture mute (`19B10015`) stops frames from reaching both BLE and SD (`transport.c:1781,1794`):
```c
if (conn && is_subscribed && capture_mute_should_capture()) { push_to_gatt(conn); }
if (!capture_mute_should_capture()) { continue; }  // skip SD write too
```

---

## 3. Audio Offline Path — SD Card Recording

### 3a. Live Persistence to SD

When BLE is connected AND `storage_live_session() != 0` (custody LIVE_PERSIST granted), audio frames are simultaneously streamed over BLE and written to the SD ring buffer.

```
pusher loop (transport.c:1785-1813):
  if live_session != 0:
    write_to_storage(frame_session, packet_next_index)
      → omi_live_pack_frame()      // pack Opus frames into 440-byte records
      → storage_submit_record()    // sd_ring_write_record() to SD worker
```

**Sources:**
- `transport.c:1801-1804` — write_to_storage with live_session
- `transport.c:1689-1712` — write_to_storage: omi_live_pack_frame → storage_submit_record
- `transport.c:1659-1677` — storage_submit_record: sd_ring_write_record

### 3b. When BLE Disconnected

Without BLE, the pusher still runs. `conn` is NULL, so the else branch fires (`transport.c:1810-1813`):
```c
} else {  // !conn || !is_subscribed
    if (is_sd_on()) {
        write_to_storage(0U, packet_next_index);  // session=0 → ring buffer
    }
}
```

Audio frames are written to the **same ring buffer** with session=0 (no live-persist token). There is no separate "direct recording path" — all audio (online and offline) goes through `sd_ring_write_record()`.

**Three branches in the pusher** (`transport.c:1801-1813`):
1. `conn && is_subscribed && live_session != 0` — custody active → ring with session token
2. `conn && is_subscribed && live_session == 0` — online-only → `invalidate_next` (NOT stored)
3. `!conn || !is_subscribed` — offline → ring with session=0 (if SD is on)

**Key implication:** When connected with Audio CCCD subscribed but no custody, frames are streamed over BLE but NOT written to ring. Only the disconnected path (branch 3) or custody path (branch 1) stores to SD.

### 3c. SD Card Raw Audio Packet Format

| Constant | Value | Source |
|---|---|---|
| MAX_WRITE_SIZE | 440 bytes | `sd_card.h:10` |
| RAW_AUDIO_TIMESTAMP_BYTES | 4 bytes | `sd_card.h:11` |
| RAW_AUDIO_PACKET_BYTES | 444 bytes | `sd_card.h:12` = 4 + 440 |

Each packet stored on SD:
```
Offset  Size  Field
 0      4     timestamp (seconds since epoch, from RTC)
 4      440   audio_data (Opus frames, length-prefixed within 440 bytes)
```

### 3d. Ring Buffer on SD

| Constant | Value | Source |
|---|---|---|
| RAW_BATCH_SECTORS | 32 | `sd_card.c:35` |
| RAW_BATCH_BYTES | 32 × 512 = 16384 | `sd_card.c:36` |
| RAW_BATCH_HEADER_BYTES | 32 | `sd_card.c:37` |
| RAW_PACKETS_PER_BATCH | (16384 - 32) / 444 = 36 | `sd_card.c:38` |
| RAW_BATCH_MAGIC | 0x4F4D4942 ("OMIB") | `sd_card.c:42` |
| RAW_BATCH_VERSION | 2 | `sd_card.c:45` |

Ring state tracked per-slot:
```c
struct ring_state {
    uint64_t read_seq;      // first unread packet
    uint64_t write_seq;     // next write position
    uint64_t dropped;       // dropped packet count
    uint64_t ring_id;       // regenerated on clear
};
```

---

## 4. Storage Service — Ring Buffer Sync Protocol

**Service UUID:** `30295780-4301-EABD-2904-2849ADFEAE43`

| Characteristic | UUID | Properties | Source |
|---|---|---|---|
| Write (Control) | `30295781` | WRITE, NOTIFY | `storage.c:90-91` |
| CCC (Write) | — | READ, WRITE | `storage.c:96` → `storage_config_changed_handler` |
| Read (Status) | `30295782` | READ, NOTIFY | `storage.c:97-98` |
| CCC (Read) | — | READ, WRITE | `storage.c:103` |

**Write handler GATT index:** `STORAGE_WRITE_NOTIFY_ATTR_IDX = 2` (`storage.c:47`). All notifications go through this attribute.

### 4a. Commands (Write to 30295781)

| Command | Opcode | Payload | Total Len | Source |
|---|---|---|---|---|
| CMD_STOP_SYNC | 0x03 | — | 1 | `storage.c:810-812` immediate: `atomic_set(&stop_requested, 1)`, returns 0 |
| CMD_RING_INFO | 0x10 | — | 1 | `storage.c:528-529` sets `info_requested = 1` |
| CMD_RING_READ | 0x11 | `[start_seq:8BE]` or `[start_seq:8BE][count:4BE]` | 9 or 13 | `storage.c:532-539` |
| CMD_RING_ADVANCE | 0x12 | `[new_read_seq:8BE]` | 9 | `storage.c:542-549` |
| CMD_RING_CLEAR | 0x13 | — | 1 | `storage.c:563-568` stops transfer + `sd_ring_clear()` |
| CMD_CUSTODY_ENABLE | 0x14 | `[version:1][caps:1]` | 3 | `storage.c:571-593` version must == 1 |
| CMD_RING_ADVANCE_ID | 0x15 | `[ring_id:8BE][new_read_seq:8BE]` | 17 | `storage.c:552-560` |

**Length validation** (`storage.c:798-799`): CMD_RING_READ accepts len==9 (count=0 → read all) or len==13. Invalid → ACK(INVALID_COMMAND=6).

### 4b. Notifications (From 30295781)

| Type | Opcode | Format | Source |
|---|---|---|---|
| NOTIFY_ACK | 0x01 | `[0x01][status:1]` (2 bytes) | `storage.c:371-377` |
| NOTIFY_INFO | 0x02 | 41 bytes (see §4c) | `storage.c:390-409` |
| NOTIFY_DATA | 0x03 | `[0x03][raw_audio:N]` | `storage.c:286-313` via `transport_bulk_tx_acquire` |
| NOTIFY_DONE | 0x04 | `[0x04][status:1][next_seq:8BE]` (10 bytes) | `storage.c:382-388` |
| NOTIFY_READ_BEGIN | 0x05 | `[0x05][start_seq:8BE][pkt_count:4BE]` (13 bytes) | `storage.c:660-682` |
| NOTIFY_LIVE_MARK | 0x06 | varies | `storage.c` live persistence marks |

### Status Codes (ACK and DONE)

| Code | Name | Meaning | Source |
|---|---|---|---|
| 0 | OK | Success | — |
| 6 | INVALID_COMMAND | Bad opcode or payload length | `storage.c:814,818` |
| 9 | STORAGE_NOT_READY | SD not mounted, busy, or IO error | `storage.c:340` |
| 10 | SEQ_OUT_OF_RANGE | start_seq < read_seq or > write_seq | `storage.c:333` from `-ERANGE` |
| 11 | RING_ID_MISMATCH | ring_id doesn't match current ring | `storage.c:335` from `-ESTALE` |

Error mapping (`storage.c:329-343`):
```c
-ERANGE    → SEQ_OUT_OF_RANGE (10)
-ESTALE    → RING_ID_MISMATCH (11)
-ETIMEDOUT / -EBUSY / -ECANCELED / -EAGAIN → STORAGE_NOT_READY (9)
default    → fallback (9)
```

### 4c. NOTIFY_INFO Response (41 bytes)

```
Offset  Size   Encoding    Field                Source
 0      1      —           opcode = 0x02        storage.c:401
 1      8      BE u64      read_seq             storage.c:402
 9      8      BE u64      write_seq            storage.c:403
17      4      BE u32      capacity_packets     storage.c:404
21      8      BE u64      dropped_packets      storage.c:405
29      2      BE u16      packet_size (=444)   storage.c:406
31      1      —           supported_caps       storage.c:407  = 0x0F (custody.h:16)
32      1      —           custody_version      storage.c:408  = 1 (custody.h:17)
33      8      BE u64      ring_id              storage.c:409
```

**MTU requirement:** `STORAGE_INFO_MIN_ATT_MTU = 44` (41 + 3 ATT overhead) (`storage.c:56`). INFO cannot be sent if MTU < 44.

### 4d. StorageReadUUID (30295782) — Status Read

```
Offset  Size   Encoding    Field                Source
 0      4      LE u32      used_bytes           storage.c:770
 4      4      LE u32      unread_packets       storage.c:773
 8      4      LE u32      free_bytes           storage.c:774
12      4      LE u32      rtc_valid            storage.c:777
```

**Total: 16 bytes.** Values cached in atomics, refreshed periodically (`storage.c:244-250`).

### 4e. Connection Gate

Every write goes through `storage_write_handler` (`storage.c:833-864`):

```c
// storage.c:849-856  — SILENT DROP if connection doesn't match
uint32_t epoch = (uint32_t)atomic_get(&custody_epoch);
struct bt_conn *held = get_current_connection_ref();
if (held == NULL || held != conn || epoch != (uint32_t)atomic_get(&custody_epoch)) {
    if (held != NULL) { bt_conn_unref(held); }
    return len;  // ← silently dropped, NO ACK, NO error
}
```

If the BLE connection doesn't match `current_connection` from `transport.c:1082`, commands are **silently dropped** — no ACK, no error, no indication.

### 4f. Storage Worker Thread

Dedicated thread (`storage.c:981-985`). Each iteration (`storage.c:867-979`):

1. **Epoch reset** (line 881-890): On new epoch → `storage_stop_transfer()`, clear all pending flags
2. **Consume stop** (line 892): Process CMD_STOP_SYNC
3. **Drain commands** (line 896): Process queued commands from `storage_cmd_msgq`
4. **Handle info_requested** (line 899-924): Wait for `sd_is_ready()` (5s timeout), then `send_ring_info_response()`
5. **Handle read_request_pending** (line 926-946): Wait for SD, then `start_pending_read()`
6. **Handle transfer_active** (line 948-963): If `done_pending` → `send_done()`, else → `write_to_gatt()`

### 4g. Data Transfer — write_to_gatt (storage.c:645-764)

Three DONE paths:

| Path | Condition | Status | Source |
|---|---|---|---|
| Normal completion | `remaining_packets == 0` | 0 | `storage.c:685-688` |
| SD error | `sd_ring_read` returns < 0 | 9/10/11 | `storage.c:701-707` |
| Empty read | `packets_read == 0 \|\| bytes_read == 0` | 0 | `storage.c:709-712` |

**Critical silent failure:** If client is NOT subscribed when `NOTIFY_READ_BEGIN` is sent, `storage_notify()` returns `-EAGAIN` (`storage.c:264-265`). Transfer silently stops — **no DONE notification**. Client sees 60s timeout.

### 4h. sd_ring_read Internals (sd_card.c:940-1016)

| Condition | Return | DONE Status |
|---|---|---|
| !is_mounted | -ENODEV → -EIO | 9 |
| start_seq < read_seq or > write_seq | -ERANGE | 10 |
| start_seq == write_seq | 0 (packets_read=0) | 0 (empty) |
| disk_access_read fails | -EIO | 9 |
| Invalid batch header | -EBADMSG | 9 |
| Stale batch (overwritten) | -ERANGE | 10 |

### 4i. Ring Clear (sd_card.c:912-938)

```c
next.read_seq = 0;
next.write_seq = 0;
next.dropped_packets = 0;
ring_generate_id(&next.ring_id);  // NEW ring_id on every clear
```

### 4j. Custody Protocol

CMD_CUSTODY_ENABLE (0x14) sets `custody_granted_caps` (`storage.c:584`). This ONLY affects `storage_live_session()` (`storage.c:435-443`) — the live-persistence token. The ring read/advance/clear path does NOT check `custody_granted_caps`.

**Conclusion:** CMD_CUSTODY_ENABLE is unnecessary for ring buffer sync. Only needed if you want LIVE_PERSIST (simultaneous BLE stream + SD write).

---

## 5. Settings Service

**Service UUID:** `19B10010-E8F2-537E-4F6C-D104768A1214`

| Characteristic | UUID | Properties | Handler | Source |
|---|---|---|---|---|
| Dim Ratio | `19B10011` | READ, WRITE | settings_dim_ratio_{read,write}_handler | `transport.c:295-299` |
| Mic Gain | `19B10012` | READ, WRITE | settings_mic_gain_{read,write}_handler | `transport.c:301-305` |
| Charging Status | `19B10013` | READ, NOTIFY | settings_charging_status_read_handler | `transport.c:307-313` |
| Mute (Capture) | `19B10015` | READ, WRITE | settings_mute_{read,write}_handler | `transport.c:315-320` |
| Power Control | `19B10016` | READ, WRITE | settings_power_control_{read,write}_handler | `transport.c:322-326` |
| Device Name | `19B10014` | READ, WRITE | settings_device_name_{read,write}_handler | `transport.c:328-332` |

### Charging Status
Notified on change. Single byte via CCC subscription (`transport.c:307-313`).

### Power Control
Write 1 byte (`power_control_gatt.h:19-43`):
- `0x00` (`OMI_POWER_CMD_ACTIVE`) — resume normal operation
- `0x01` (`OMI_POWER_CMD_POWER_OFF`) — orderly shutdown → `turnoff_all()` → `sys_poweroff()` (SYSTEM_OFF)
- `0x02` (`OMI_POWER_CMD_PAUSE_CAPTURE`) — mute mic capture (BLE + SD), does not power off

Shutdown runs on a dedicated thread (`transport.c:185-197`): 50 ms delay for ATT response, then `turnoff_all()` from `button.c:342`.

Read: returns current state as 1 byte — `0x01` if off/pending, `0x02` if muted, `0x00` if active (`power_control_gatt.h:45-51`).

### Mute
NVS-persisted (`capture_mute_gatt.c`). Feature bit 10 (`CAPTURE_MUTE`). When muted, frames are dropped from both BLE and SD (`transport.c:1781,1794`).

---

## 6. Features Service

**Service UUID:** `19B10020-E8F2-537E-4F6C-D104768A1214`

| Characteristic | UUID | Properties | Handler | Source |
|---|---|---|---|---|
| Features | `19B10021` | READ | features_read_handler | `transport.c:148,646-688` |

Returns `uint32_t` feature bitmask:

| Bit | Mask | Feature | Kconfig Guard |
|-----|------|---------|---------------|
| 0 | 0x001 | SPEAKER | CONFIG_OMI_ENABLE_SPEAKER |
| 1 | 0x002 | ACCELEROMETER | CONFIG_OMI_ENABLE_ACCELEROMETER |
| 2 | 0x004 | BUTTON | CONFIG_OMI_ENABLE_BUTTON |
| 3 | 0x008 | BATTERY | CONFIG_BT_BAS |
| 4 | 0x010 | USB | CONFIG_OMI_ENABLE_USB_STATUS |
| 5 | 0x020 | HAPTIC | CONFIG_OMI_ENABLE_HAPTIC |
| 6 | 0x040 | OFFLINE_STORAGE | CONFIG_OMI_ENABLE_OFFLINE_STORAGE |
| 7 | 0x080 | LED_DIMMING | always set |
| 8 | 0x100 | MIC_GAIN | always set |
| 9 | 0x200 | DEVICE_NAME | always set |
| 10 | 0x400 | CAPTURE_MUTE | always set |
| 11 | 0x800 | POWER_CONTROL | always set |

**CV1 with full features:** all bits set = 0xFFF (4095).

---

## 7. Time Sync Service

**Service UUID:** `19B10030-E8F2-537E-4F6C-D104768A1214`

| Characteristic | UUID | Properties | Handler | Source |
|---|---|---|---|---|
| Write | `19B10031` | WRITE | time_sync_write_handler | `transport.c:368-397` |
| Read | `19B10032` | READ | time_sync_read_handler | `transport.c:399-405` |

### Write (19B10031)
4 bytes LE uint32_t — UTC epoch seconds.

```c
// transport.c:375-396
if (len != sizeof(uint32_t)) return BT_GATT_ERR(BT_ATT_ERR_INVALID_ATTRIBUTE_LEN);
uint32_t epoch_s;
memcpy(&epoch_s, buf, sizeof(epoch_s));
rtc_set_utc_time((uint64_t)epoch_s);
sd_notify_time_synced(epoch_s);
```

### Read (19B10032)
Returns 4 bytes LE uint32_t — current epoch from `get_utc_time()`.

**Mobile app behavior:** Syncs time on EVERY new BLE connection. After sync, `rtc_is_valid()` returns true. This affects timestamp quality in SD recordings and status caching.

---

## 8. Diagnostics Service

**Service UUID:** `19B10040-E8F2-537E-4F6C-D104768A1214`

| Characteristic | UUID | Properties | Handler | Source |
|---|---|---|---|---|
| Diagnostics | `19B10041` | READ | diagnostics_read_handler | `transport.c:518-544` |
| Recovery | `19B10042` | READ | recovery_diagnostics_read | `transport.c:468-490` |

Both use per-connection read caches (snapshot on first offset-0 read). Long reads supported (ATT Read Blob). Cache invalidated on connect/disconnect (`transport.c:503-516`).

In safe mode, only Recovery Diagnostics (19B10042) is exposed.

---

## 9. DIS (Device Information Service)

**Service UUID:** `0000180A-0000-1000-8000-00805F9B34FB` (BT SIG standard)

| Characteristic | UUID | Value | Source |
|---|---|---|---|
| Model Number | `00002A24` | "Omi CV 1" | Kconfig `CONFIG_BT_DIS_MODEL` |
| Manufacturer | `00002A29` | "Based Hardware" | Kconfig `CONFIG_BT_DIS_MANUF` |
| FW Revision | `00002A26` | "3.0.24" | `omi.conf` `CONFIG_BT_DIS_FW_REV_STR` |
| HW Revision | `00002A27` | "5.0" | Kconfig `CONFIG_BT_DIS_HW_REV_STR` |
| Serial Number | `00002A25` | From UICR (default "unknown") | `CONFIG_BT_DIS_SETTINGS=y` persistent |

---

## 10. BAS (Battery Service)

**Service UUID:** `0000180F-0000-1000-8000-00805F9B34FB` (BT SIG standard)

| Characteristic | UUID | Properties |
|---|---|---|
| Battery Level | `00002A19` | READ, NOTIFY |

Updated periodically by `battery_work` handler via `bt_bas_set_battery_level()`.

---

## 11. Haptic Service

**Service UUID:** `CAB1AB95-2EA5-4F4D-BB56-874B72CFC984`

| Characteristic | UUID | Properties |
|---|---|---|
| Haptic | `CAB1AB96` | WRITE |

Write 1 byte: 1→100ms, 2→300ms, 3→500ms vibration. Max 5000ms.

---

## 12. Button Service

**Service UUID:** `23BA7924-0000-1000-7450-346EAC492E92`

| Characteristic | UUID | Properties |
|---|---|---|
| Button Data | `23BA7925` | READ, NOTIFY |

Notifies single byte on press/release. Supports: single, double, triple, long press, hold.

---

## 13. Accelerometer Service

**Service UUID:** `32403790-0000-1000-7450-BF445E5829A2`

| Characteristic | UUID | Properties |
|---|---|---|
| Accel Data | `32403791` | READ, NOTIFY |

Notifies `mega_sensor` struct (accelerometer + gyroscope data).

---

## 14. BLE Advertising

### Advertisement Data (`transport.c`)

```
Flags: BT_LE_AD_GENERAL | BT_LE_AD_NO_BREDR
UUID128: Audio Service (19B10000-E8F2-537E-4F6C-D104768A1214)
```

### Scan Response

```
UUID16: DIS (0x180A)
Complete Local Name: device name (default "Omi", configurable via 19B10014)
```

**Parameters:** Connectable undirected. Recovery mode: slow interval 1600-3200 (1000-2000ms). Normal: standard fast intervals. Dynamic device name (`CONFIG_BT_DEVICE_NAME_DYNAMIC=y`).

---

## 15. Connection Lifecycle

### On Connect — `_transport_connected` (`transport.c:1062-1135`)

| Step | Delay | Action | Source |
|---|---|---|---|
| 1 | 0ms | `current_connection = bt_conn_ref(conn)` | `transport.c:1079-1082` |
| 2 | 0ms | `storage_connection_changed()` → bump `custody_epoch` | `transport.c:1084` → `storage.c:424-432` |
| 3 | 0ms | `sd_request_power(true)` → kick SD remount | `transport.c:1094` |
| 4 | 0ms | `update_conn_params()` — request 7.5-15ms interval | `transport.c:1110` |
| 5 | +300ms | `update_phy()` — request 2M PHY | `transport.c:1113,1116` |
| 6 | +1300ms | `update_data_length()` + `update_mtu()` — request 498 | `transport.c:1119-1121` |
| 7 | — | `schedule_mtu_recheck()` | `transport.c:1122` |
| 8 | — | `is_connected = true` | `transport.c:1124` |
| 9 | — | `sd_notify_ble_state(true)` — flush current SD file | `transport.c:1132` |

### On Disconnect — `_transport_disconnected` (`transport.c:1148-1200`)

| Step | Action | Source |
|---|---|---|
| 1 | `is_connected = false` | `transport.c:1155` |
| 2 | `sd_notify_ble_state(false)` | `transport.c:1163` |
| 3 | `current_connection = NULL` | `transport.c:1171` |
| 4 | `storage_connection_changed()` → bump epoch | `transport.c:1173` |
| 5 | If AAD sleeping: `sd_request_power(false)` | `transport.c:1184-1186` |
| 6 | Reset audio TX semaphore | `transport.c:1195-1197` |
| 7 | Auto-resume advertising | `transport.c:1199` |

### Connection Parameters

| Phase | Interval | PHY | MTU |
|---|---|---|---|
| Initial | OS default | 1M | 23 |
| After connect | 7.5-15ms (6-12 × 1.25ms) | 1M | 23 |
| After 300ms | 7.5-15ms | 2M | 23 |
| After 1300ms | 7.5-15ms | 2M | 498 (requested) |
| MTU recheck | 800ms intervals, up to 6 attempts | 2M | 498 |

---

## 16. AAD (Activity Audio Detection) — T5838

The T5838 MEMS mic has hardware AAD. Silence timer: `CONFIG_OMI_VAD_HOLD_MS`.

### Enter Sleep — `enter_hw_aad` (`mic.c:365-395`)

| Step | Action | Source |
|---|---|---|
| 1 | Disable WAKE IRQ | `mic.c:367` |
| 2 | Pause PDM mic | `mic.c:368` |
| 3 | Disable PDM hardware (release CLK) | `mic.c:370` |
| 4 | Program T5838 AAD mode-A | `mic.c:371` |
| 5 | Wait CONFIG_OMI_AAD_SETTLE_MS | `mic.c:372` |
| 6 | **If NOT connected:** `sd_request_power(false)` | `mic.c:379-380` |
| 7 | **If connected:** SD stays powered | `mic.c:379` condition |
| 8 | Arm WAKE IRQ | `mic.c:386` |

### Exit Sleep — `exit_hw_aad` (`mic.c:398-407`)

| Step | Action | Source |
|---|---|---|
| 1 | Disable WAKE IRQ | `mic.c:400` |
| 2 | Release T5838 AAD CLK | `mic.c:401` |
| 3 | Clear `aad_in_sleep` flag | `mic.c:402` |
| 4 | `sd_request_power(true)` — power on + remount SD | `mic.c:404` |
| 5 | Resume mic (PDM reclaims CLK) | `mic.c:405` |

### Implications

| State | SD Power | Ring Commands Work? |
|---|---|---|
| BLE connected + AAD sleep | ON | Yes |
| BLE connected + AAD awake | ON | Yes |
| BLE disconnected + AAD sleep | **OFF** | No (STORAGE_NOT_READY after 5s timeout) |
| BLE reconnect after AAD sleep | ON (after `sd_request_power(true)` on connect) | Yes (after SD remount, up to 5s) |

---

## 17. Test Station Sync Sequences

### 17a. Online Audio Capture

```
Step  Action                                    Source
 1    BLE connect + service discovery            —
 2    Read Features (19B10021)                   transport.c:148
 3    Write TimeSync (19B10031) [u32 LE epoch]   transport.c:368-396
 4    Subscribe Audio Data (19B10001) CCCD       transport.c:231
 5    Receive notifications [id_lo][id_hi][idx][opus]  transport.c:1567-1634
 6    Reassemble fragments by packet_id          —
 7    Decode Opus → PCM 16kHz mono               codec matches: 16kHz, 1ch, 20ms frames
 8    Transcribe via platform AI                 —
```

### 17b. Offline Ring Buffer Sync

```
Step  Action                                    Why                                     Source
 1    Play AAD wake tone (2s)                    Wake mic from AAD sleep, power on SD    mic.c:404
 2    Wait 3s                                    SD remount time                         sd_card.c
 3    READ StorageReadUUID (30295782)            Confirm SD accessible                   storage.c:767-781
 4    WRITE TimeSync (19B10031) [u32 LE epoch]   Match mobile app behavior               transport.c:368-396
 5    SUBSCRIBE StorageWriteUUID (30295781)       Enable notifications (CCCD write)       storage.c:315-325
 6    Wait 500ms                                 CCCD propagation                        —
 7    WRITE CMD_STOP_SYNC (0x03)                 Stop any in-progress transfer           storage.c:810-812
 8    WAIT for NOTIFY_ACK                        Probe: verify notifications work        —
 9    WRITE CMD_RING_INFO (0x10)                 Request ring state (retry 5×, 8s each)  storage.c:528,899-924
10    RECEIVE NOTIFY_INFO (41 bytes)             Parse read_seq, write_seq, ring_id      storage.c:390-409
11    WRITE CMD_RING_READ (0x11) [read_seq:8BE]  9 bytes, count=0 (read all)             storage.c:532-539
12    RECEIVE NOTIFY_READ_BEGIN                   Confirms transfer started               storage.c:660-682
13    RECEIVE NOTIFY_DATA (many)                  Raw audio chunks                        storage.c:715-764
14    RECEIVE NOTIFY_DONE                         [status:1][next_seq:8BE]                storage.c:382-388
15    If status==0: WRITE CMD_RING_ADVANCE        [next_seq:8BE]                          storage.c:542-549
16    RECEIVE NOTIFY_ACK                          Confirm advance                         —
```

### 17c. BLE Reconnect (Between Online and Offline)

```
Step  Action                                    Why                                     Source
 1    Wait 8s                                    SD flush time for recorded data          —
 2    Bridge Close (kill bleak process)           Clear CoreBluetooth per-process CCCD    macOS-specific
 3    BT toggle off/on                           Clear BLE controller state              macOS-specific
 4    Bridge Open (new bleak process)             Fresh CCCD, fresh GATT cache            —
 5    Scan for device (20s timeout)              Device auto-advertises after disconnect  transport.c:1199
 6    Connect + service discovery                —
 7    Wait 3s                                    GATT settle time                        —
```

### 17d. Failure Modes

| Step | Failure | Cause | Status Code |
|---|---|---|---|
| 3 | 0 bytes or all-zero | SD not mounted | — |
| 8 | No ACK after 5s | Notifications broken (CCCD stale) | — |
| 9 | ACK(9) instead of INFO | SD not ready within 5s | 9 |
| 9 | Timeout (no response) | Connection gate: `held != conn` | — (silent drop) |
| 11 | ACK(6) | Invalid command length (not 9 or 13) | 6 |
| 12 | Missing READ_BEGIN | CCCD not subscribed → -EAGAIN → silent stop | — (60s timeout) |
| 14 | DONE(0) with 0 data | `start_seq == write_seq` or batch read empty | 0 |
| 14 | DONE(9) | SD error (unmounted, IO, corrupt batch) | 9 |
| 14 | DONE(10) | Seq out of range (ring state changed) | 10 |
| 14 | DONE(11) | Ring ID mismatch | 11 |
| 14 | 60s timeout, no DONE | READ_BEGIN failed silently or data pump hung | — |

---

## 18. Custody Epoch — Why J-Link Reset is Unnecessary

`custody_epoch` is an atomic counter (`storage.c:424-432`):
- Bumped on EVERY `storage_connection_changed()` call (both connect AND disconnect)
- Storage worker detects epoch change → resets ALL transfer state (line 881-890)
- Commands carry epoch at write-time; stale commands silently dropped

This means: BLE disconnect + reconnect automatically resets the storage service. No device reboot or J-Link reset needed.

---

## 19. Mobile App vs Ring Buffer Protocol

The mobile app (`omi_connection.dart`) uses the **multi-file protocol** (FW < 3.0.20), where opcodes 0x10-0x12 have different semantics:

| Byte | Multi-file (FW < 3.0.20) | Ring buffer (FW >= 3.0.20) |
|------|--------------------------|---------------------------|
| 0x10 | CMD_LIST_FILES | CMD_RING_INFO |
| 0x11 | CMD_READ_FILE | CMD_RING_READ |
| 0x12 | CMD_DELETE_FILE | CMD_RING_ADVANCE |
| 0x03 | stop | CMD_STOP_SYNC |

The Python test baseline detects firmware version and uses ring buffer protocol for FW >= 3.0.20:
```python
RING_BUFFER_MIN_FW = (3, 0, 20)
```

The Go test station assumes ring buffer protocol (v3.0.24+). No multi-file fallback needed.
