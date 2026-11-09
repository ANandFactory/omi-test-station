#!/usr/bin/env python3
"""System test persistent run — saves all artifacts to runs/<id>/.

Runs production firmware system tests (BLE advertising, GATT, DIS, audio stream,
time sync, battery) and saves full results with UART logs and BLE capture data.

Usage:
    python3 system_test_run.py [--run-id RUN_ID] [--fw-version 3.0.21]
"""
import argparse
import asyncio
import base64
import json
import os
import re
import struct
import subprocess
import sys
import time
import wave

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
SHARED_DIR = os.path.join(os.path.dirname(TESTS_DIR), "shared")
sys.path.insert(0, TESTS_DIR)
sys.path.insert(0, SHARED_DIR)
from dataclasses import dataclass, field, asdict
from typing import Optional

import opuslib
import serial

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
FWKIT_DIR = os.path.dirname(os.path.dirname(TESTS_DIR))
RUNS_DIR = os.environ.get("OMI_RUNS_DIR") or os.path.join(FWKIT_DIR, "runs")

PORT = "/dev/cu.usbmodem0000697303291"
BAUD_PROD = 115200
SPEECH_WAV = "/tmp/conv_speech.wav"
BOARD_NAME = "Omi CV1"

# Only connect to production device names — reject FCT/test/dev names
PRODUCTION_BLE_NAMES = {"Omi", "Omi CV1"}

OPUS_SAMPLE_RATE = 16000
OPUS_CHANNELS = 1
OPUS_FRAME_SAMPLES = 320

# BLE UUIDs
AUDIO_SERVICE_UUID = "19b10000-e8f2-537e-4f6c-d104768a1214"
AUDIO_DATA_UUID = "19b10001-e8f2-537e-4f6c-d104768a1214"
AUDIO_CODEC_UUID = "19b10002-e8f2-537e-4f6c-d104768a1214"
SETTINGS_SERVICE_UUID = "19b10010-e8f2-537e-4f6c-d104768a1214"
FEATURES_SERVICE_UUID = "19b10020-e8f2-537e-4f6c-d104768a1214"
TIME_SYNC_SERVICE_UUID = "19b10030-e8f2-537e-4f6c-d104768a1214"
TIME_WRITE_UUID = "19b10031-e8f2-537e-4f6c-d104768a1214"
TIME_READ_UUID = "19b10032-e8f2-537e-4f6c-d104768a1214"
DIS_SERVICE_UUID = "0000180a-0000-1000-8000-00805f9b34fb"
DIS_MODEL_UUID = "00002a24-0000-1000-8000-00805f9b34fb"
DIS_MANUFACTURER_UUID = "00002a29-0000-1000-8000-00805f9b34fb"
DIS_FW_REV_UUID = "00002a26-0000-1000-8000-00805f9b34fb"
DIS_HW_REV_UUID = "00002a27-0000-1000-8000-00805f9b34fb"
BAS_SERVICE_UUID = "0000180f-0000-1000-8000-00805f9b34fb"
BAS_LEVEL_UUID = "00002a19-0000-1000-8000-00805f9b34fb"


def decode_opus_frames_to_wav(frames_data, output_path):
    decoder = opuslib.Decoder(OPUS_SAMPLE_RATE, OPUS_CHANNELS)
    pcm_samples = []
    decoded = 0
    errors = 0
    for frame in frames_data:
        try:
            pcm = decoder.decode(frame, OPUS_FRAME_SAMPLES)
            pcm_samples.append(pcm)
            decoded += 1
        except Exception:
            errors += 1
    if not pcm_samples:
        return {"decoded": 0, "errors": errors, "duration_s": 0}
    with wave.open(output_path, 'wb') as wf:
        wf.setnchannels(OPUS_CHANNELS)
        wf.setsampwidth(2)
        wf.setframerate(OPUS_SAMPLE_RATE)
        for pcm in pcm_samples:
            wf.writeframes(pcm)
    duration = decoded * OPUS_FRAME_SAMPLES / OPUS_SAMPLE_RATE
    return {
        "decoded": decoded, "errors": errors,
        "duration_s": round(duration, 2),
        "file": output_path,
        "size_bytes": os.path.getsize(output_path),
    }


@dataclass
class TestResult:
    name: str
    verdict: str = "NOT_RUN"
    details: str = ""
    metrics: dict = field(default_factory=dict)
    duration_ms: int = 0


class SystemTestRun:
    def __init__(self, run_dir, fw_version="3.0.21"):
        self.run_dir = run_dir
        self.run_id = os.path.basename(run_dir)
        self.fw_version = fw_version
        self.expected_fw_version = fw_version
        self.results = []
        self.artifacts = []
        self.start_time = time.time()
        self.device_address = None
        self.client = None
        os.makedirs(run_dir, exist_ok=True)

    async def _refresh_address(self):
        """Re-scan BLE to get a fresh CoreBluetooth UUID (macOS drops cached UUIDs after disconnect)."""
        from bleak import BleakScanner
        candidates = {}
        def cb(device, ad):
            adv_name = getattr(ad, 'local_name', None)
            name = adv_name or device.name
            if name and name in PRODUCTION_BLE_NAMES:
                candidates[device.address] = device
        scanner = BleakScanner(detection_callback=cb)
        await scanner.start()
        deadline = time.time() + 12
        while time.time() < deadline and not candidates:
            await asyncio.sleep(0.3)
        if candidates:
            await asyncio.sleep(2)
        await scanner.stop()
        found = None
        for dev in candidates.values():
            if dev.name == "Omi":
                found = dev
                break
        if found is None and candidates:
            found = next(iter(candidates.values()))
        if found:
            self.device_address = found.address

    async def _connect(self, timeout=30):
        """Connect with automatic re-scan retry on 'was not found' errors."""
        from bleak import BleakClient
        try:
            client = BleakClient(self.device_address, timeout=timeout)
            await client.connect()
            return client
        except Exception as e:
            if "was not found" in str(e):
                await self._refresh_address()
                client = BleakClient(self.device_address, timeout=timeout)
                await client.connect()
                return client
            raise

    def save_artifact(self, name, data=None, src_path=None):
        dest = os.path.join(self.run_dir, name)
        if src_path:
            import shutil
            shutil.copy2(src_path, dest)
        elif isinstance(data, (dict, list)):
            with open(dest, 'w') as f:
                json.dump(data, f, indent=2)
        elif isinstance(data, str):
            with open(dest, 'w') as f:
                f.write(data)
        elif isinstance(data, bytes):
            with open(dest, 'wb') as f:
                f.write(data)
        self.artifacts.append(name)
        sz = os.path.getsize(dest)
        print(f"  [ARTIFACT] {name} ({sz:,} bytes)")
        return dest

    def add_result(self, r):
        self.results.append(r)
        sym = {"PASS": "+", "FAIL": "!", "SKIP": "~"}.get(r.verdict, "?")
        print(f"  [{sym}] {r.name}: {r.verdict} — {r.details}")

    def test_boot_log(self):
        r = TestResult(name="boot_log")
        t0 = time.time()
        try:
            ser = serial.Serial()
            ser.port = PORT
            ser.baudrate = BAUD_PROD
            ser.timeout = 1
            ser.dtr = False
            ser.rts = False
            ser.open()
            time.sleep(0.3)
            ser.reset_input_buffer()
            lines = []
            deadline = time.time() + 3
            while time.time() < deadline:
                if ser.in_waiting:
                    raw = ser.readline()
                    line = raw.decode("utf-8", errors="replace").strip()
                    line = re.sub(r'\x1b\[[0-9;]*[a-zA-Z]', '', line)
                    if line:
                        lines.append(line)
                else:
                    time.sleep(0.05)
            ser.close()
            self.save_artifact("boot_log_uart.log", "\n".join(lines))
            if lines:
                r.verdict = "PASS"
                r.details = f"{len(lines)} lines captured"
            else:
                r.verdict = "SKIP"
                r.details = "No UART output (logging may be disabled)"
        except Exception as e:
            r.verdict = "SKIP"
            r.details = f"UART: {e}"
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_advertising(self):
        from bleak import BleakScanner
        r = TestResult(name="ble_advertising")
        t0 = time.time()
        candidates = {}
        rejected = {}

        def cb(device, advertisement_data):
            # Prefer advertisement_data.local_name (from actual BLE packet)
            # over device.name (may be stale macOS CoreBluetooth cache)
            adv_name = getattr(advertisement_data, 'local_name', None)
            name = adv_name or device.name
            if name and "Omi" in name:
                if name in PRODUCTION_BLE_NAMES:
                    candidates[device.address] = (device, advertisement_data)
                elif device.address not in candidates:
                    rejected[device.address] = name

        scanner = BleakScanner(detection_callback=cb)
        await scanner.start()
        deadline = time.time() + 30
        while time.time() < deadline and not candidates:
            await asyncio.sleep(0.3)
        await scanner.stop()

        if rejected:
            print(f"  Rejected non-production devices: {', '.join(rejected.values())}")

        found = None
        adv_data = None
        for _, (dev, adv) in candidates.items():
            adv_name = getattr(adv, 'local_name', None)
            name = adv_name or dev.name
            if name == "Omi":
                found, adv_data = dev, adv
                break
        if found is None and candidates:
            found, adv_data = next(iter(candidates.values()))

        if found is None:
            r.verdict = "FAIL"
            if rejected:
                r.details = f"No production device found. Rejected: {', '.join(rejected.values())} (not in {PRODUCTION_BLE_NAMES})"
            else:
                r.details = "No Omi device found in BLE scan"
        else:
            self.device_address = found.address
            rssi = adv_data.rssi if adv_data else None
            r.verdict = "PASS"
            r.details = f"Found '{found.name}' RSSI={rssi} dBm"
            r.metrics = {"address": found.address, "name": found.name, "rssi": rssi}
            from bleak import BleakClient
            try:
                self.client = BleakClient(found, timeout=30)
                await self.client.connect()
                r.details += f", connected (MTU={self.client.mtu_size})"
            except Exception as e:
                r.details += f", connect failed: {e}"
                self.client = None
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_gatt_discovery(self):
        r = TestResult(name="ble_gatt_discovery")
        t0 = time.time()
        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"; r.details = "No connection"
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r); return

        try:
            expected = {
                "audio": AUDIO_SERVICE_UUID, "settings": SETTINGS_SERVICE_UUID,
                "features": FEATURES_SERVICE_UUID, "time_sync": TIME_SYNC_SERVICE_UUID,
                "dis": DIS_SERVICE_UUID, "bas": BAS_SERVICE_UUID,
            }
            found_svcs = {}
            for label, uuid in expected.items():
                found_svcs[label] = self.client.services.get_service(uuid) is not None
            missing = [k for k, v in found_svcs.items() if not v]
            all_ok = not missing
            r.verdict = "PASS" if all_ok else "FAIL"
            r.details = f"{len(expected)} services, missing: {', '.join(missing) if missing else 'none'}"
            r.metrics = found_svcs
            r.metrics["mtu"] = self.client.mtu_size

            gatt_dump = []
            for svc in self.client.services:
                svc_info = {"uuid": svc.uuid, "chars": []}
                for ch in svc.characteristics:
                    svc_info["chars"].append({
                        "uuid": ch.uuid,
                        "properties": ch.properties,
                    })
                gatt_dump.append(svc_info)
            self.save_artifact("gatt_services.json", gatt_dump)
        except Exception as e:
            r.verdict = "FAIL"; r.details = str(e)
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_dis(self):
        r = TestResult(name="ble_dis")
        t0 = time.time()
        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"; r.details = "No connection"
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r); return

        try:
            model = (await self.client.read_gatt_char(DIS_MODEL_UUID)).decode("utf-8").rstrip("\x00")
            manuf = (await self.client.read_gatt_char(DIS_MANUFACTURER_UUID)).decode("utf-8").rstrip("\x00")
            fw_rev = (await self.client.read_gatt_char(DIS_FW_REV_UUID)).decode("utf-8").rstrip("\x00")
            hw_rev = (await self.client.read_gatt_char(DIS_HW_REV_UUID)).decode("utf-8").rstrip("\x00")
            r.metrics = {"model": model, "manufacturer": manuf, "fw_rev": fw_rev, "hw_rev": hw_rev}
            if fw_rev:
                self.fw_version = fw_rev
            if self.expected_fw_version and fw_rev and fw_rev != self.expected_fw_version:
                r.verdict = "FAIL"
                r.details = f"DIS FW={fw_rev}, expected={self.expected_fw_version}, Model={model}, HW={hw_rev}"
            else:
                r.verdict = "PASS"
                r.details = f"Model={model}, FW={fw_rev}, HW={hw_rev}"
        except Exception as e:
            r.verdict = "FAIL"; r.details = str(e)
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_audio_stream(self):
        from opus_walltime_decoder import WalltimeAudioCapture
        r = TestResult(name="ble_audio_stream")
        t0 = time.time()
        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"; r.details = "No connection"
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r); return

        capture = WalltimeAudioCapture()
        collect_s = 10

        try:
            codec_data = await self.client.read_gatt_char(AUDIO_CODEC_UUID)
            codec_id = codec_data[0] if codec_data else -1

            await self.client.start_notify(AUDIO_DATA_UUID, capture.notification_handler)
            capture.start()

            print(f"  Playing speech + capturing {collect_s}s (wall-time)...")
            tone_proc = None
            if os.path.exists(SPEECH_WAV):
                tone_proc = subprocess.Popen(
                    ["afplay", SPEECH_WAV],
                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                )

            await asyncio.sleep(collect_s)

            if tone_proc:
                tone_proc.terminate(); tone_proc.wait()

            await asyncio.sleep(0.5)
            capture.stop()
            await self.client.stop_notify(AUDIO_DATA_UUID)

            n = capture.frame_count
            if n == 0:
                r.verdict = "SKIP"
                r.details = "No frames (T5838 AAD, no sound detected)"
            else:
                ble_result = capture.build_ble_result()

                compact_path = os.path.join(self.run_dir, "ble_audio_compact.wav")
                walltime_path = os.path.join(self.run_dir, "ble_audio_walltime.wav")
                compact_info, walltime_info = capture.decode_both(compact_path, walltime_path)

                self.artifacts.append("ble_audio_compact.wav")
                self.artifacts.append("ble_audio_walltime.wav")

                print(f"  [COMPACT] {compact_info['decoded']} frames → {compact_info['duration_s']}s")
                print(f"  [WALLTIME] {walltime_info['duration_s']}s total: {walltime_info['audio_s']}s audio + {walltime_info['silence_s']}s silence ({walltime_info['audio_pct']}% active)")
                if walltime_info.get("gaps"):
                    for g in walltime_info["gap_details"]:
                        print(f"    gap: {g['start_s']}s-{g['end_s']}s ({g['duration_s']}s silence)")

                fps = n / max(1, collect_s)
                r.verdict = "PASS" if n > 10 else "FAIL"
                r.details = f"{n} frames in {collect_s}s window, codec_id={codec_id}, walltime={walltime_info['duration_s']}s ({walltime_info['audio_pct']}% audio)"
                r.metrics = {
                    "total_frames": n,
                    "fps": round(fps, 1),
                    "codec_id": codec_id,
                    "capture_window_s": collect_s,
                    "compact": compact_info,
                    "walltime": walltime_info,
                    "ble": ble_result,
                }

            self.save_artifact("ble_audio_capture.json",
                               [{"pkt_id": m["pkt_id"], "size": m["size"],
                                 "ts_offset": round(m["ts"] - capture.capture_start, 4) if capture.capture_start else 0}
                                for m in capture.frame_meta])

        except Exception as e:
            r.verdict = "FAIL"; r.details = str(e)
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_time_sync(self):
        r = TestResult(name="ble_time_sync")
        t0 = time.time()
        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"; r.details = "No connection"
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r); return

        try:
            now_epoch = int(time.time())
            await self.client.write_gatt_char(TIME_WRITE_UUID, struct.pack("<I", now_epoch))
            await asyncio.sleep(0.5)
            read_bytes = await self.client.read_gatt_char(TIME_READ_UUID)
            read_epoch = struct.unpack("<I", read_bytes)[0]
            diff = abs(read_epoch - now_epoch)
            r.verdict = "PASS" if diff <= 2 else "FAIL"
            r.details = f"Wrote {now_epoch}, read {read_epoch}, diff={diff}s"
            r.metrics = {"written": now_epoch, "read": read_epoch, "diff_s": diff}
        except Exception as e:
            r.verdict = "FAIL"; r.details = str(e)
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_battery(self):
        r = TestResult(name="ble_battery")
        t0 = time.time()
        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"; r.details = "No connection"
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r); return

        try:
            bat = (await self.client.read_gatt_char(BAS_LEVEL_UUID))[0]
            r.verdict = "PASS" if 0 <= bat <= 100 else "FAIL"
            r.details = f"Battery: {bat}%"
            r.metrics = {"battery_percent": bat}
        except Exception as e:
            r.verdict = "FAIL"; r.details = str(e)
        finally:
            if self.client and self.client.is_connected:
                await self.client.disconnect()
                self.client = None
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    def _results_with_attachments(self):
        rows = []
        for r in self.results:
            d = asdict(r)
            if r.name == "ble_audio_stream":
                atts = []
                for fname, label in [
                    ("ble_audio_compact.wav", "BLE Audio (compact)"),
                    ("ble_audio_walltime.wav", "BLE Audio (wall-time)"),
                ]:
                    if os.path.exists(os.path.join(self.run_dir, fname)):
                        atts.append({"file": fname, "type": "audio", "label": label})
                if atts:
                    d["attachments"] = atts
            rows.append(d)
        return rows

    def _top_attachments(self):
        atts = []
        for fname, label in [
            ("system_overview.png", "System Test Overview"),
            ("ble_services.png", "BLE Services Map"),
        ]:
            if os.path.exists(os.path.join(self.run_dir, fname)):
                atts.append({"file": fname, "type": "image", "label": label})
        return atts

    def _to_contract_result(self, r):
        """Convert TestResult to upload-contract format."""
        out = {"test_id": r.name, "verdict": r.verdict}
        if r.duration_ms:
            out["duration_ms"] = r.duration_ms
        if r.details:
            out["detail"] = r.details
        if r.metrics:
            for k in ("measured", "units", "lower_limit", "upper_limit"):
                if k in r.metrics:
                    out[k] = r.metrics[k]
        return out

    def save_manifest(self):
        passed = sum(1 for r in self.results if r.verdict == "PASS")
        failed = sum(1 for r in self.results if r.verdict == "FAIL")
        skipped = sum(1 for r in self.results if r.verdict in ("SKIP", "NOT_RUN"))
        overall = "PASS" if failed == 0 and passed >= 5 else "FAIL"
        elapsed_s = round(time.time() - self.start_time, 1)

        # Write system_results.json (upload contract format)
        contract_results = [self._to_contract_result(r) for r in self.results]
        results_payload = {
            "timestamp": time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
            "results": contract_results,
            "summary": {
                "total": len(self.results),
                "passed": passed,
                "failed": failed,
                "skipped": skipped,
            },
        }
        self.save_artifact("system_results.json", results_payload)

        from station_config import station_fields, detect_device_id
        stn = station_fields()

        manifest = {
            "run_id": self.run_id,
            "timestamp": time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
            "stage": "system",
            "purpose": "Production firmware system tests — BLE services, audio stream, time sync, battery",
            "device_id": detect_device_id(),
            "board": BOARD_NAME,
            "firmware": f"v{self.fw_version}" if self.fw_version and not self.fw_version.startswith("MFG") else self.fw_version,
            "fw_hash": "",
            "host": stn["host"],
            "location": stn["location"],
            "station_id": stn["station_id"],
            "operator": stn["operator"],
            "part_number": "OMI-CV1-NRF5340",
            "product_name": "Omi CV1 Wearable",
            "overall": overall,
            "verdict": overall,
            "passed": passed, "failed": failed, "skipped": skipped,
            "total": len(self.results),
            "elapsed_s": elapsed_s,
            "attachments": self._top_attachments(),
            "artifacts": self.artifacts,
        }
        self.save_artifact("manifest.json", manifest)
        return manifest

    def generate_report(self, manifest):
        overall = manifest["overall"]
        ts = manifest["timestamp"]
        p, f, s = manifest["passed"], manifest["failed"], manifest["skipped"]
        vc = "verdict-pass" if overall == "PASS" else "verdict-fail"

        # Audio players — both compact and wall-time
        audio_html = ""
        for r in self.results:
            if r.name == "ble_audio_stream" and r.metrics:
                compact = r.metrics.get("compact", {})
                walltime = r.metrics.get("walltime", {})
                window = r.metrics.get("capture_window_s", "?")

                # Wall-time player
                wt_path = os.path.join(self.run_dir, "ble_audio_walltime.wav")
                if os.path.exists(wt_path):
                    with open(wt_path, 'rb') as wf:
                        wt_b64 = base64.b64encode(wf.read()).decode('ascii')
                    audio_html += f"""
<div class="audio-section">
<h3>Wall-Time Recording ({walltime.get('duration_s',0)}s)</h3>
<p>Full {window}s capture window with silence for AAD-inactive periods.
{walltime.get('audio_s',0)}s audio + {walltime.get('silence_s',0)}s silence
({walltime.get('audio_pct',0)}% active). {walltime.get('gaps',0)} silence gap(s).</p>
<audio controls preload="metadata">
  <source src="data:audio/wav;base64,{wt_b64}" type="audio/wav">
</audio>
<p><small>This is what the device actually recorded over the full capture window.
Silence = AAD did not detect activity. Listen to verify speech + silence are in the right places.</small></p>
</div>"""

                # Compact player
                cp_path = os.path.join(self.run_dir, "ble_audio_compact.wav")
                if os.path.exists(cp_path):
                    with open(cp_path, 'rb') as wf:
                        cp_b64 = base64.b64encode(wf.read()).decode('ascii')
                    audio_html += f"""
<div class="audio-section">
<h3>Compact Recording ({compact.get('duration_s',0)}s)</h3>
<p>Only decoded Opus frames, no silence padding.
{compact.get('decoded',0)} frames at 16 kHz / 16-bit mono.</p>
<audio controls preload="metadata">
  <source src="data:audio/wav;base64,{cp_b64}" type="audio/wav">
</audio>
</div>"""

        rows = ""
        for r in self.results:
            rc = "pass" if r.verdict == "PASS" else ("fail" if r.verdict == "FAIL" else "skip")
            rows += f'<tr><td>{r.name}</td><td class="{rc}">{r.verdict}</td><td>{r.details}</td><td>{r.duration_ms}ms</td></tr>\n'

        html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>System Test Report — {self.run_id}</title>
<style>
  body {{ font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; max-width: 960px; margin: 2em auto; padding: 0 1em; background: #f8f9fa; color: #1a1a2e; line-height: 1.5; }}
  h1 {{ border-bottom: 3px solid #2d3436; padding-bottom: 0.3em; font-size: 1.5em; }}
  h2 {{ color: #2d3436; border-bottom: 1px solid #ddd; padding-bottom: 0.2em; font-size: 1.2em; }}
  h3 {{ color: #555; font-size: 1.05em; }}
  .meta {{ background: #fff; border: 1px solid #ddd; border-radius: 6px; padding: 1em 1.5em; margin: 1em 0; }}
  .meta dt {{ font-weight: 600; color: #555; }}
  .meta dd {{ margin: 0 0 0.5em 0; }}
  table {{ border-collapse: collapse; width: 100%; margin: 1em 0; }}
  th, td {{ border-bottom: 1px solid #ddd; padding: 8px 12px; text-align: left; }}
  th {{ background: #2d3436; color: #fff; }}
  .pass {{ background: #d4edda; color: #155724; font-weight: bold; }}
  .fail {{ background: #f8d7da; color: #721c24; font-weight: bold; }}
  .skip {{ background: #fff3cd; color: #856404; }}
  code {{ background: #e9ecef; padding: 2px 6px; border-radius: 3px; font-size: 0.9em; }}
  .verdict-box {{ display: inline-block; padding: 0.4em 1.2em; border-radius: 6px; font-size: 1.3em; font-weight: bold; }}
  .verdict-pass {{ background: #28a745; color: white; }}
  .verdict-fail {{ background: #dc3545; color: white; }}
  audio {{ display: block; margin: 0.5em 0 1em 0; width: 100%; max-width: 500px; }}
  .audio-section {{ background: #fff; border: 1px solid #ddd; border-radius: 6px; padding: 1em 1.5em; margin: 1em 0; }}
</style>
</head><body>
<h1>System Test Report — {self.run_id}</h1>
<p><strong>Board:</strong> {BOARD_NAME} (device_id={manifest.get('device_id', 'unknown')})<br>
<strong>Date:</strong> {ts}<br>
<strong>FW:</strong> Production v{self.fw_version} (NCS 2.9.0, Opus 1.2.1, MCUboot)<br>
<strong>Host:</strong> Mac Mini M4, Python 3 + bleak (BLE)</p>

<div style="text-align:center; margin: 1.5em 0;">
  <span class="verdict-box {vc}">VERDICT: {overall} — {p}P / {f}F / {s}S</span>
</div>

<div class="meta">
<dl>
<dt>Run ID</dt><dd><code>{self.run_id}</code></dd>
<dt>Duration</dt><dd>{manifest['elapsed_s']}s</dd>
<dt>Tests</dt><dd>boot_log, ble_advertising, ble_gatt_discovery, ble_dis, ble_audio_stream, ble_time_sync, ble_battery, dis_version_acceptance</dd>
</dl>
</div>

<h2>Test Results</h2>
<table>
<tr><th>Test</th><th>Verdict</th><th>Details</th><th>Duration</th></tr>
{rows}
</table>

{audio_html}

<h2>Artifacts</h2>
<ul>
{''.join(f'<li><code>{a}</code></li>' for a in self.artifacts)}
</ul>

<p style="color:#888; font-size:0.85em; margin-top:3em;">
Run: {self.run_id} | {ts} | {BOARD_NAME} ({manifest.get('device_id', 'unknown')}) | Mac Mini M4
</p>
</body></html>"""

        return self.save_artifact("report.html", html)


async def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--run-id", default=None)
    parser.add_argument("--fw-version", default="3.0.21")
    args = parser.parse_args()

    ts = time.strftime('%Y%m%d-%H%M%S', time.gmtime())
    run_id = args.run_id or f"SYSTEM_{ts}"
    run_dir = os.path.join(RUNS_DIR, run_id)

    print("=" * 60)
    print(f"System Test Run — {run_id}")
    print(f"Date: {time.strftime('%Y-%m-%d %H:%M:%S UTC', time.gmtime())}")
    print(f"Output: {run_dir}")
    print("=" * 60)

    run = SystemTestRun(run_dir, fw_version=args.fw_version)

    print("\n[1/8] Boot Log")
    run.test_boot_log()

    # Reset device to restart the 20s BLE advertising window.
    # Must happen AFTER UART (boot_log) and right BEFORE BLE scan
    # to maximize the time available for scan + connect.
    import subprocess as _sp
    print("\n  Resetting device for BLE advertising window...")
    _sp.run(["nrfjprog", "--reset", "-f", "NRF53", "--coprocessor", "CP_APPLICATION"],
            capture_output=True)
    _sp.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
    _sp.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)
    await asyncio.sleep(3)

    print("\n[2/8] BLE Advertising")
    await run.test_ble_advertising()

    print("\n[3/8] GATT Service Discovery")
    await run.test_ble_gatt_discovery()

    print("\n[4/8] Device Information Service")
    await run.test_ble_dis()

    print("\n[5/8] BLE Audio Stream (with speech)")
    await run.test_ble_audio_stream()

    print("\n[6/8] Time Sync")
    await run.test_ble_time_sync()

    print("\n[7/8] Battery Level")
    await run.test_ble_battery()

    return run


def _run_dis_acceptance(run):
    """Step 8: Independent DIS version check — runs outside asyncio to get a fresh BLE stack."""
    from ble_device_cache import read_dis_version
    print("\n[8/8] DIS Version Acceptance (independent reconnect)")
    r_dis = TestResult(name="dis_version_acceptance")
    t_dis = time.time()
    dis_ver = read_dis_version()
    r_dis.duration_ms = int((time.time() - t_dis) * 1000)
    if dis_ver:
        expected = run.expected_fw_version
        matches = dis_ver == expected
        r_dis.verdict = "PASS" if matches else "FAIL"
        r_dis.details = f"DIS={dis_ver}, expected={expected}"
        r_dis.metrics = {"dis_fw_rev": dis_ver, "expected": expected}
    else:
        r_dis.verdict = "FAIL"
        r_dis.details = "BLE DIS read failed (scan/connect timeout)"
    run.add_result(r_dis)


if __name__ == "__main__":
    run = asyncio.run(main())
    _run_dis_acceptance(run)

    manifest = run.save_manifest()
    report_path = run.generate_report(manifest)

    print("\n" + "=" * 60)
    print(f"RUN COMPLETE: {run.run_id}")
    print(f"Overall: {manifest['overall']} — {manifest['passed']}P / {manifest['failed']}F / {manifest['skipped']}S")
    print(f"Run dir: {run.run_dir}")
    print(f"Report: {report_path}")
    print(f"Artifacts: {len(run.artifacts)}")
    print("=" * 60)
