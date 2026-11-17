#!/usr/bin/env python3
"""Focused offline audio path test.

Tests the complete offline recording → BLE sync pipeline reliably.

Root cause of previous flaky failures:
  The T5838 mic has hardware AAD (Audio Activity Detection). After 10s of
  silence (CONFIG_OMI_VAD_HOLD_MS=10000), AAD enters hardware sleep. When
  BLE is disconnected (!is_connected), entering AAD sleep also powers OFF
  the SD card (sd_request_power(false) in mic.c:379). On AAD wake, SD must
  remount (1-5s) — audio during remount is lost.

Fix: Start audio playback BEFORE disconnecting BLE, so the mic always
hears sound and AAD never enters sleep. This keeps SD powered throughout.

Ordering per manager guidance: time sync + battery read happen FIRST after
BLE connect. Firmware uses synced time for SD filenames (omi_record_timestamp
in custody.h returns UTC if rtc_is_valid(), else uptime with flag bit).
rtc_set_utc_time → rtc_persist_work → sd_notify_time_synced: time must be
set before any SD recording so files get proper UTC-based names.

Usage:
    python3 test_offline_audio.py <speech_wav> [--record-s 15] [--repeat N]
"""

import argparse
import asyncio
import json
import os
import struct
import subprocess
import sys
import time

SCRIPT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                          "phases", "system", "embed", "scripts")
sys.path.insert(0, SCRIPT_DIR)

AUDIO_BACKEND = os.environ.get("AUDIO_BACKEND", "")
OMI_BINARY = os.environ.get("OMI_BINARY", "")
BLE_BACKEND = os.environ.get("BLE_BACKEND", "http")

# BLE UUIDs
STORAGE_SERVICE_UUID = "30295780-4301-eabd-2904-2849adfeae43"
STORAGE_WRITE_UUID = "30295781-4301-eabd-2904-2849adfeae43"
STORAGE_READ_UUID = "30295782-4301-eabd-2904-2849adfeae43"
FEATURES_CHAR_UUID = "19b10021-e8f2-537e-4f6c-d104768a1214"
TIME_WRITE_UUID = "19b10031-e8f2-537e-4f6c-d104768a1214"
BAS_LEVEL_UUID = "00002a19-0000-1000-8000-00805f9b34fb"

CMD_RING_INFO = 0x10
CMD_RING_CLEAR = 0x13
CMD_STOP_SYNC = 0x03
NOTIFY_ACK = 0x01
NOTIFY_INFO = 0x02

OMI_FEATURE_OFFLINE_STORAGE = 1 << 6

PRODUCTION_BLE_NAMES = {"Omi", "Omi CV1"}


def parse_ring_info(data):
    # Firmware uses big-endian. Field order (from storage.c send_ring_info_response):
    #   [0]    NOTIFY_INFO (0x02)
    #   [1-8]  read_seq    (uint64 BE)
    #   [9-16] write_seq   (uint64 BE)
    #   [17-20] capacity   (uint32 BE)
    #   [21-28] dropped    (uint64 BE)
    #   [29-30] pkt_size   (uint16 BE) = RAW_AUDIO_PACKET_BYTES
    #   [31]   capabilities
    #   [32]   custody_version
    #   [33-40] ring_id    (uint64 BE)
    if not data or len(data) < 31 or data[0] != NOTIFY_INFO:
        return None
    read_seq = struct.unpack_from(">Q", data, 1)[0]
    write_seq = struct.unpack_from(">Q", data, 9)[0]
    capacity_packets = struct.unpack_from(">I", data, 17)[0]
    packet_size = struct.unpack_from(">H", data, 29)[0]
    ring_id = struct.unpack_from(">Q", data, 33)[0] if len(data) >= 41 else 0
    return {
        "ring_id": ring_id,
        "read_seq": read_seq,
        "write_seq": write_seq,
        "capacity_packets": capacity_packets,
        "packet_size": packet_size,
    }


def parse_ring_status(data):
    if not data or len(data) < 12:
        return None
    return {
        "unread_packets": struct.unpack_from("<I", data, 0)[0],
        "used_bytes": struct.unpack_from("<I", data, 4)[0],
        "free_bytes": struct.unpack_from("<I", data, 8)[0],
    }


def start_audio_playback(wav_path):
    # Always use Mac afplay — the Mac Mini speakers are physically closest
    # to the Omi device and produce reliable audio. Android speaker via ADB
    # may not be loud enough to prevent AAD sleep.
    subprocess.run(["SwitchAudioSource", "-s", "Mac mini Speakers"],
                   capture_output=True)
    return subprocess.Popen(
        ["afplay", wav_path],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )


def stop_audio_playback(proc):
    if proc and proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()


async def get_ble_client(max_retries=3):
    if BLE_BACKEND == "http":
        from ble_http_transport import BleakClient, BleakScanner
    else:
        from bleak import BleakClient, BleakScanner

    for attempt in range(max_retries):
        print(f"  [BLE] Scanning for Omi device (attempt {attempt+1}/{max_retries})...")
        try:
            devices = await BleakScanner.discover(timeout=15)
        except Exception as e:
            print(f"  [BLE] Scan error: {e}")
            if attempt < max_retries - 1:
                await asyncio.sleep(3)
                continue
            return None, None, None

        target = None
        for d in devices:
            name = d.name or ""
            if name in PRODUCTION_BLE_NAMES:
                target = d
                break

        if target:
            break
        if attempt < max_retries - 1:
            print(f"  [BLE] No Omi device found, retrying in 5s...")
            await asyncio.sleep(5)

    if not target:
        print("  [BLE] No Omi device found after all retries!")
        return None, None, None

    print(f"  [BLE] Found: {target.name} ({target.address})")
    client = BleakClient(target.address)
    await client.connect()
    if not client.is_connected:
        print("  [BLE] Connection failed!")
        return None, None, None

    print(f"  [BLE] Connected (MTU={client.mtu_size if hasattr(client, 'mtu_size') else '?'})")
    return client, BleakClient, BleakScanner


async def sync_time(client):
    utc_now = int(time.time())
    time_data = struct.pack("<I", utc_now)
    await client.write_gatt_char(TIME_WRITE_UUID, time_data)
    print(f"  [TIME] Synced UTC={utc_now} ({time.strftime('%Y-%m-%d %H:%M:%S', time.gmtime(utc_now))})")


async def read_battery(client):
    try:
        bat_data = await client.read_gatt_char(BAS_LEVEL_UUID)
        level = bat_data[0] if bat_data else -1
        print(f"  [BATTERY] Level: {level}%")
        return level
    except Exception as e:
        print(f"  [BATTERY] Read failed: {e}")
        return -1


async def get_storage_chars(client):
    write_char = None
    read_char = None
    for svc in client.services:
        if svc.uuid.lower() == STORAGE_SERVICE_UUID:
            for ch in svc.characteristics:
                if ch.uuid.lower() == STORAGE_WRITE_UUID:
                    write_char = ch
                elif ch.uuid.lower() == STORAGE_READ_UUID:
                    read_char = ch
    return write_char, read_char


async def check_offline_feature(client):
    feat_data = await client.read_gatt_char(FEATURES_CHAR_UUID)
    feat_mask = struct.unpack("<H", feat_data[:2])[0] if len(feat_data) >= 2 else 0
    has_offline = bool(feat_mask & OMI_FEATURE_OFFLINE_STORAGE)
    print(f"  [FEATURES] mask=0x{feat_mask:04x}, offline_storage={'YES' if has_offline else 'NO'}")
    return has_offline


async def clear_ring(client, write_char):
    ack_event = asyncio.Event()
    last_status = [None]

    def handler(sender, data):
        if data and data[0] == NOTIFY_ACK:
            last_status[0] = data[1] if len(data) > 1 else 0
            ack_event.set()

    await client.start_notify(write_char, handler)
    await asyncio.sleep(0.3)

    await client.write_gatt_char(write_char, bytes([CMD_STOP_SYNC]))
    await asyncio.sleep(0.5)

    ack_event.clear()
    await client.write_gatt_char(write_char, bytes([CMD_RING_CLEAR]))
    try:
        await asyncio.wait_for(ack_event.wait(), timeout=5)
    except asyncio.TimeoutError:
        pass

    await client.stop_notify(write_char)
    status = last_status[0]
    print(f"  [RING] Cleared (ack_status={status})")


async def read_ring_info(client, write_char, label=""):
    ack_event = asyncio.Event()
    info_result = [None]

    def handler(sender, data):
        if data:
            if data[0] == NOTIFY_INFO:
                info_result[0] = data
                ack_event.set()
            elif data[0] == NOTIFY_ACK:
                ack_event.set()

    await client.start_notify(write_char, handler)
    await asyncio.sleep(0.3)

    await client.write_gatt_char(write_char, bytes([CMD_STOP_SYNC]))
    await asyncio.sleep(0.5)

    info = None
    for attempt in range(5):
        info_result[0] = None
        ack_event.clear()
        await client.write_gatt_char(write_char, bytes([CMD_RING_INFO]))
        try:
            await asyncio.wait_for(ack_event.wait(), timeout=8)
        except asyncio.TimeoutError:
            pass
        info = parse_ring_info(info_result[0]) if info_result[0] else None
        if info:
            break
        if attempt < 4:
            print(f"  [{label}] Ring info attempt {attempt+1}/5 failed, retrying...")
            await asyncio.sleep(2)

    await client.stop_notify(write_char)

    if info:
        pending = info["write_seq"] - info["read_seq"]
        print(f"  [{label}] Ring: {pending} packets pending "
              f"(read={info['read_seq']}, write={info['write_seq']}, "
              f"cap={info['capacity_packets']}, pkt_size={info['packet_size']})")
    else:
        print(f"  [{label}] Ring info FAILED (no response)")
    return info


def ble_disconnect_radios():
    if BLE_BACKEND == "http":
        subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "disable"],
                       capture_output=True, timeout=10)
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    print("  [RADIO] Both BLE radios OFF")


def ble_reconnect_radios():
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    if BLE_BACKEND == "http":
        subprocess.run(["adb", "forward", "tcp:8585", "tcp:8585"], capture_output=True)
        subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "enable"],
                       capture_output=True, timeout=10)
    print("  [RADIO] BLE radios ON")


def stop_companion_app():
    subprocess.run(["adb", "shell", "am", "force-stop", "com.friend.ios"],
                   capture_output=True, timeout=5)


async def run_offline_test(speech_wav, record_s=15, iteration=1):
    print(f"\n--- Iteration {iteration} ---")
    try:
        return await _run_offline_test_inner(speech_wav, record_s, iteration)
    except Exception as e:
        print(f"\n  ERROR: {e}")
        return {"verdict": "FAIL", "detail": f"Unexpected error: {e}"}


async def _run_offline_test_inner(speech_wav, record_s, iteration):
    # Step 0: Stop companion app — it auto-reconnects and steals BLE
    stop_companion_app()
    await asyncio.sleep(1)

    # Step 1: Connect BLE
    print("\n[1] BLE Connect")
    client, BleakClient_cls, BleakScanner_cls = await get_ble_client()
    if not client:
        return {"verdict": "FAIL", "detail": "BLE connection failed"}

    # Step 2: System services FIRST — time sync + battery
    # Time sync must happen before any SD operations so firmware uses
    # UTC for filenames (omi_record_timestamp needs rtc_is_valid=true)
    print("\n[2] System Services (time sync + battery)")
    await sync_time(client)
    battery = await read_battery(client)
    # Allow time for firmware to process rtc_persist_work → sd_notify_time_synced
    print("  Settling 2s for firmware time propagation...")
    await asyncio.sleep(2)

    # Step 3: Check offline feature
    print("\n[3] Check Offline Feature")
    if not await check_offline_feature(client):
        await client.disconnect()
        return {"verdict": "FAIL", "detail": "Offline storage not supported"}

    # Step 4: Get storage chars and clear ring
    # Force a fresh connection — BLE goes stale after repeated cycles
    print("\n[4] Clear Ring Buffer")
    try:
        write_char, read_char = await get_storage_chars(client)
    except Exception:
        print("  [BLE] Connection stale, reconnecting...")
        try:
            await client.disconnect()
        except Exception:
            pass
        stop_companion_app()
        await asyncio.sleep(2)
        client, _, _ = await get_ble_client()
        if not client:
            return {"verdict": "FAIL", "detail": "BLE reconnect failed"}
        await sync_time(client)
        write_char, read_char = await get_storage_chars(client)

    if not write_char or not read_char:
        await client.disconnect()
        return {"verdict": "FAIL", "detail": "Storage characteristics not found"}

    status_data = await client.read_gatt_char(read_char)
    ring_status = parse_ring_status(status_data) if status_data else None
    if ring_status:
        print(f"  [SD] Status: used={ring_status['used_bytes']}, "
              f"free={ring_status['free_bytes']}, "
              f"unread={ring_status['unread_packets']}")
        if ring_status['used_bytes'] == 0 and ring_status['free_bytes'] == 0:
            await client.disconnect()
            return {"verdict": "FAIL", "detail": "SD card not mounted (all zeros)"}

    if ring_status and ring_status['used_bytes'] > 0:
        try:
            await clear_ring(client, write_char)
        except Exception as e:
            print(f"  [RING] Clear failed ({e}), reconnecting...")
            try:
                await client.disconnect()
            except Exception:
                pass
            stop_companion_app()
            await asyncio.sleep(2)
            client, _, _ = await get_ble_client()
            if not client:
                return {"verdict": "FAIL", "detail": "BLE reconnect failed during clear"}
            await sync_time(client)
            write_char, read_char = await get_storage_chars(client)
            if not write_char:
                await client.disconnect()
                return {"verdict": "FAIL", "detail": "Storage chars lost after reconnect"}
            await clear_ring(client, write_char)

    # Step 5: Verify ring is empty
    print("\n[5] Verify Ring Empty (pre-test)")
    try:
        info_pre = await read_ring_info(client, write_char, label="PRE")
    except Exception as e:
        print(f"  [PRE] BLE error: {e}, reconnecting...")
        try:
            await client.disconnect()
        except Exception:
            pass
        stop_companion_app()
        await asyncio.sleep(2)
        client, _, _ = await get_ble_client()
        if not client:
            return {"verdict": "FAIL", "detail": "BLE reconnect failed in pre-read"}
        await sync_time(client)
        write_char, read_char = await get_storage_chars(client)
        if not write_char:
            await client.disconnect()
            return {"verdict": "FAIL", "detail": "Storage chars lost after reconnect"}
        info_pre = await read_ring_info(client, write_char, label="PRE")
    if not info_pre:
        await client.disconnect()
        return {"verdict": "FAIL", "detail": "Cannot read ring info (SD not ready)"}

    if info_pre["write_seq"] != info_pre["read_seq"]:
        print(f"  [WARN] Ring not empty after clear "
              f"(pending={info_pre['write_seq'] - info_pre['read_seq']})")

    # Step 6: START AUDIO BEFORE DISCONNECT (prevents AAD sleep → SD power-off)
    print(f"\n[6] Start Audio Playback (before BLE disconnect)")
    print(f"  Playing: {os.path.basename(speech_wav)}")
    audio_proc = start_audio_playback(speech_wav)
    await asyncio.sleep(2)
    print(f"  Audio playing — mic hears sound, AAD stays awake, SD stays powered")

    # Step 7: Disconnect BLE while audio is playing
    print(f"\n[7] BLE Disconnect (audio still playing)")
    await client.disconnect()
    client = None
    await asyncio.sleep(1)
    ble_disconnect_radios()
    print(f"  Device now offline — recording to SD card")

    # Step 8: Continue audio for recording duration
    print(f"\n[8] Recording for {record_s}s...")
    t0_record = time.time()
    await asyncio.sleep(record_s)
    stop_audio_playback(audio_proc)
    elapsed_record = time.time() - t0_record
    print(f"  Recording complete ({elapsed_record:.1f}s)")

    # Step 9: Wait for SD flush
    flush_wait = 5
    print(f"\n[9] Wait {flush_wait}s for SD flush")
    await asyncio.sleep(flush_wait)

    # Step 10: Reconnect BLE (with retry — companion can be flaky after radio toggle)
    print(f"\n[10] BLE Reconnect")
    ble_reconnect_radios()
    await asyncio.sleep(8)

    client2 = None
    for ble_retry in range(2):
        stop_companion_app()
        await asyncio.sleep(1)
        client2, _, _ = await get_ble_client()
        if client2:
            break
        if ble_retry == 0:
            print("  [BLE] Reconnect attempt 1 failed, toggling radios...")
            ble_disconnect_radios()
            await asyncio.sleep(3)
            ble_reconnect_radios()
            await asyncio.sleep(8)

    if not client2:
        return {"verdict": "FAIL", "detail": "BLE reconnect failed"}

    # Step 11: Read ring info — verify data was recorded
    print(f"\n[11] Verify Ring Has Data")
    write_char2, read_char2 = await get_storage_chars(client2)
    if not write_char2:
        await client2.disconnect()
        return {"verdict": "FAIL", "detail": "Storage chars not found after reconnect"}

    try:
        info_post = await read_ring_info(client2, write_char2, label="POST")
    except Exception as e:
        print(f"  [POST] BLE error reading ring info: {e}")
        await client2.disconnect()
        return {"verdict": "FAIL", "detail": f"BLE error reading ring: {e}"}
    if not info_post:
        await client2.disconnect()
        return {"verdict": "FAIL", "detail": "Cannot read ring info after recording"}

    # Use delta (new packets written) not absolute pending count.
    # After ERASEALL + fresh flash, ring metadata on SD can be stale/corrupt
    # (e.g. write_seq=3.1B, capacity=0). Absolute values are meaningless;
    # only the delta proves new audio was written during this test.
    delta = info_post["write_seq"] - info_pre["write_seq"]
    pending = info_post["write_seq"] - info_post["read_seq"]

    # Each ring packet = 444 bytes (4B timestamp + 440B packed Opus).
    # At typical Opus bitrate (~32kbps = 4000 bytes/s), that's ~9 packets/s.
    # Use conservative minimum: 5 packets/s to account for variable bitrate.
    expected_min = int(record_s * 5)

    # Sanity check: if capacity=0 or pkt_size is unreasonable, ring metadata is corrupt
    pkt_size = info_post.get("packet_size", 0)
    cap = info_post.get("capacity_packets", 0)
    ring_healthy = (cap > 0 and 100 <= pkt_size <= 1000)

    await client2.disconnect()

    result = {
        "delta_packets": delta,
        "pending_packets": pending,
        "expected_min": expected_min,
        "record_s": record_s,
        "battery": battery,
        "ring_healthy": ring_healthy,
        "ring_pre": {"read": info_pre["read_seq"], "write": info_pre["write_seq"]},
        "ring_post": {"read": info_post["read_seq"], "write": info_post["write_seq"]},
    }

    if not ring_healthy:
        result["verdict"] = "FAIL"
        result["detail"] = (f"Ring metadata corrupt (cap={cap}, pkt_size={pkt_size}). "
                            f"Device needs reset + SD reinit after ERASEALL flash.")
        print(f"\n  FAIL: Ring metadata corrupt")
        print(f"    capacity={cap}, pkt_size={pkt_size} (expected >0, 100-1000)")
        print(f"    write_seq pre={info_pre['write_seq']}, post={info_post['write_seq']}, delta={delta}")
        print(f"    SD may need reformat or device power cycle after fresh flash")
    elif delta == 0:
        result["verdict"] = "FAIL"
        result["detail"] = "No new packets written — write_seq unchanged"
        print(f"\n  FAIL: write_seq unchanged after {record_s}s recording")
        print(f"  Possible causes:")
        print(f"    - AAD entered sleep before audio started (SD powered off)")
        print(f"    - SD card not mounted (check boot log)")
        print(f"    - capture_mute active")
    elif delta < expected_min:
        result["verdict"] = "WARN"
        result["detail"] = f"Only {delta} new packets (expected >={expected_min})"
        print(f"\n  WARN: Only {delta} new packets recorded (expected >= {expected_min})")
    else:
        result["verdict"] = "PASS"
        result["detail"] = f"{delta} new packets recorded in {record_s}s"
        print(f"\n  PASS: {delta} new packets recorded in {record_s}s")

    return result


async def main():
    parser = argparse.ArgumentParser(description="Offline audio path test")
    parser.add_argument("speech_wav", help="Path to speech WAV file")
    parser.add_argument("--record-s", type=int, default=15, help="Offline recording duration (s)")
    parser.add_argument("--repeat", type=int, default=1, help="Number of iterations")
    args = parser.parse_args()

    if not os.path.exists(args.speech_wav):
        print(f"ERROR: WAV file not found: {args.speech_wav}")
        sys.exit(1)

    print("=" * 60)
    print("  Offline Audio Path Test")
    print(f"  Speech:   {os.path.basename(args.speech_wav)}")
    print(f"  Record:   {args.record_s}s")
    print(f"  Repeat:   {args.repeat}x")
    print(f"  Backend:  {BLE_BACKEND}")
    print("=" * 60)

    jlink_sn = os.environ.get("JLINK_SN", "69730329")

    results = []
    for i in range(1, args.repeat + 1):
        if i > 1:
            # Reset device between iterations — without this, the device enters
            # deep sleep (IMU idle → system_off) during cooldown and stops advertising
            print(f"\n  Resetting device before iteration {i}...")
            subprocess.run(["nrfjprog", "-s", jlink_sn, "--reset"],
                           capture_output=True, timeout=10)
            await asyncio.sleep(8)

        r = await run_offline_test(args.speech_wav, args.record_s, iteration=i)
        results.append(r)
        print(f"\n  Result: {r['verdict']} — {r['detail']}")

    print("\n" + "=" * 60)
    print("  Summary")
    print("=" * 60)
    for i, r in enumerate(results, 1):
        v = r["verdict"]
        d = r["detail"]
        marker = "[P]" if v == "PASS" else "[W]" if v == "WARN" else "[F]"
        print(f"  {marker} Iteration {i}: {d}")

    pass_count = sum(1 for r in results if r["verdict"] == "PASS")
    total = len(results)
    print(f"\n  Overall: {pass_count}/{total} PASS")

    out_path = "/tmp/offline_audio_test_results.json"
    with open(out_path, "w") as f:
        json.dump(results, f, indent=2)
    print(f"  Results: {out_path}")

    sys.exit(0 if pass_count == total else 1)


if __name__ == "__main__":
    asyncio.run(main())
