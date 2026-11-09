#!/usr/bin/env python3
"""BLE central for SLT tests — connects to Omi MFG, subscribes to audio, captures frames.

Usage:
    # As a module (called from slt_hardened_runner.py):
    from slt_ble_central import BLEAudioCentral
    central = BLEAudioCentral()
    result = await central.capture(duration_s=8)

    # Standalone test:
    python3 slt_ble_central.py
"""
import asyncio
import struct
import time
import json
import sys

from bleak import BleakClient, BleakScanner

AUDIO_SVC_UUID = "19b10000-e8f2-537e-4f6c-d104768a1214"
AUDIO_DATA_UUID = "19b10001-e8f2-537e-4f6c-d104768a1214"
AUDIO_CODEC_UUID = "19b10002-e8f2-537e-4f6c-d104768a1214"


class BLEAudioCentral:
    def __init__(self, device_name_contains="Omi"):
        self.device_name_contains = device_name_contains
        self.frames = []
        self.start_time = None
        self.client = None
        self._connected = asyncio.Event()
        self._subscribed = asyncio.Event()

    def _notification_handler(self, sender, data):
        now = time.monotonic()
        if self.start_time is None:
            self.start_time = now
        if len(data) >= 3:
            pkt_id = struct.unpack_from("<H", data, 0)[0]
            opus_data = data[3:]
            self.frames.append({
                "pkt_id": pkt_id,
                "size": len(opus_data),
                "total_size": len(data),
                "ts": now,
            })

    async def scan(self, timeout=10.0):
        """Scan for the device. Returns (device, advertisement_data) or None."""
        print(f"[BLE] Scanning for '{self.device_name_contains}'...")
        found = None
        found_ad = None

        def detection_cb(device, advertisement_data):
            nonlocal found, found_ad
            name = advertisement_data.local_name or device.name or ""
            if self.device_name_contains.lower() in name.lower():
                found = device
                found_ad = advertisement_data

        scanner = BleakScanner(detection_callback=detection_cb)
        await scanner.start()
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline and found is None:
            await asyncio.sleep(0.1)
        await scanner.stop()

        if found:
            rssi = found_ad.rssi if found_ad else "?"
            print(f"[BLE] Found: {found.name or found.address} RSSI={rssi}")
        else:
            print("[BLE] Device not found")
        return found

    async def connect_and_subscribe(self, device):
        """Connect to device, discover services, subscribe to audio notifications."""
        print(f"[BLE] Connecting to {device.address}...")
        self.client = BleakClient(device, timeout=15.0)
        await self.client.connect()
        print(f"[BLE] Connected. MTU={self.client.mtu_size}")
        self._connected.set()

        svcs = self.client.services
        audio_svc = None
        for svc in svcs:
            if AUDIO_SVC_UUID in svc.uuid.lower():
                audio_svc = svc
                break

        if not audio_svc:
            print("[BLE] ERROR: Audio service not found!")
            return False

        print(f"[BLE] Audio service found: {audio_svc.uuid}")

        codec_val = None
        data_char = None
        for char in audio_svc.characteristics:
            if AUDIO_CODEC_UUID in char.uuid.lower():
                codec_val = await self.client.read_gatt_char(char)
            if AUDIO_DATA_UUID in char.uuid.lower():
                data_char = char

        if codec_val:
            print(f"[BLE] Codec ID: {codec_val[0]} (expected 21=Opus)")

        if not data_char:
            print("[BLE] ERROR: Audio data characteristic not found!")
            return False

        await self.client.start_notify(data_char, self._notification_handler)
        print(f"[BLE] Subscribed to audio notifications")
        self._subscribed.set()
        return True

    async def wait_subscribed(self, timeout=15.0):
        """Wait until BLE is connected and subscribed."""
        try:
            await asyncio.wait_for(self._subscribed.wait(), timeout)
            return True
        except asyncio.TimeoutError:
            return False

    async def capture(self, duration_s=8, stop_event=None):
        """Capture frames for duration_s seconds after first frame arrives.
        Returns result dict."""
        print(f"[BLE] Waiting for frames (up to {duration_s}s)...")
        deadline = time.monotonic() + duration_s + 5  # extra margin
        while time.monotonic() < deadline:
            if stop_event and stop_event.is_set():
                break
            if self.start_time and (time.monotonic() - self.start_time) >= duration_s:
                break
            await asyncio.sleep(0.05)

        # Small drain window
        await asyncio.sleep(0.5)
        return self._build_result()

    def _build_result(self):
        n = len(self.frames)
        if n == 0:
            return {
                "verdict": "FAIL",
                "details": "No frames received",
                "total_frames": 0,
            }

        elapsed = self.frames[-1]["ts"] - self.frames[0]["ts"] if n > 1 else 1.0
        fps = (n - 1) / elapsed if elapsed > 0 and n > 1 else 0
        sizes = [f["size"] for f in self.frames]
        avg_size = sum(sizes) / n

        pkt_ids = [f["pkt_id"] for f in self.frames]
        expected_ids = list(range(pkt_ids[0], pkt_ids[0] + n))
        missing = set(expected_ids) - set(pkt_ids)
        duplicates = n - len(set(pkt_ids))
        sequential = (pkt_ids == sorted(pkt_ids))

        return {
            "verdict": "PASS" if n > 0 and len(missing) == 0 else "PASS" if n > 10 else "FAIL",
            "total_frames": n,
            "fps": round(fps, 1),
            "avg_frame_bytes": round(avg_size, 1),
            "min_frame_bytes": min(sizes),
            "max_frame_bytes": max(sizes),
            "first_pkt_id": pkt_ids[0],
            "last_pkt_id": pkt_ids[-1],
            "missing_packets": len(missing),
            "duplicate_packets": duplicates,
            "sequential": sequential,
            "elapsed_s": round(elapsed, 2),
        }

    async def disconnect(self):
        if self.client and self.client.is_connected:
            try:
                await self.client.disconnect()
            except Exception:
                pass
        self._connected.clear()
        self._subscribed.clear()

    def reset(self):
        """Reset frame buffer for next capture."""
        self.frames = []
        self.start_time = None


async def main():
    central = BLEAudioCentral()
    device = await central.scan()
    if not device:
        print("No device found")
        sys.exit(1)

    ok = await central.connect_and_subscribe(device)
    if not ok:
        print("Failed to subscribe")
        sys.exit(1)

    print("\n[BLE] Capturing for 10s — trigger audio on the device now...")
    result = await central.capture(duration_s=10)
    print(f"\n[BLE] Result: {json.dumps(result, indent=2)}")

    await central.disconnect()


if __name__ == "__main__":
    asyncio.run(main())
