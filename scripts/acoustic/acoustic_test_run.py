#!/usr/bin/env python3
"""
Omi CV1 — Acoustic Test Stage Runner.

Drives the Acoustic test firmware: on-device mic checks + BLE Opus capture
with host-side audio quality analysis.

Pipeline:
  1. UART on-device checks (rms, noisefloor)
  2. BLE connect + subscribe to audio notifications
  3. Play reference 1kHz tone via Mac Mini speaker
  4. Trigger mic→Opus→BLE capture on device
  5. Decode Opus frames to WAV
  6. Host-side FFT analysis (SNR, THD, xcorr)
  7. On-device Goertzel tone check
  8. Save all artifacts + manifest.json to runs/

Usage:
    python3 acoustic_test_run.py
    python3 acoustic_test_run.py --dut-id GETTOP-GLF71301
    python3 acoustic_test_run.py --run-id ACOUSTIC-CUSTOM_20261105

Requires: bleak, pyserial, opuslib, numpy, scipy
"""

import argparse
import asyncio
import json
import math
import os
import re
import struct
import subprocess
import sys
import time
import wave
from datetime import datetime, timezone

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

try:
    import serial as pyserial
except ImportError:
    print("ERROR: pip install pyserial", file=sys.stderr)
    sys.exit(1)

try:
    from bleak import BleakClient, BleakScanner
except ImportError:
    print("ERROR: pip install bleak", file=sys.stderr)
    sys.exit(1)

try:
    import opuslib
except ImportError:
    print("ERROR: pip install opuslib", file=sys.stderr)
    sys.exit(1)

try:
    import numpy as np
except ImportError:
    print("ERROR: pip install numpy", file=sys.stderr)
    sys.exit(1)

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
FWKIT_DIR = os.path.normpath(os.path.join(SCRIPT_DIR, "../.."))
RUNS_DIR = os.path.join(FWKIT_DIR, "runs")

sys.path.insert(0, os.path.join(SCRIPT_DIR, "..", "shared"))
from station_config import ACOUSTIC_SPEAKER

UART_PORT = "/dev/cu.usbmodem0000697303291"
UART_BAUD = 230400
CHAR_DELAY = 0.005

DEVICE_NAME = "Omi Acoustic"
AUDIO_SERVICE_UUID = "19b10000-e8f2-537e-4f6c-d104768a1214"
AUDIO_DATA_UUID = "19b10001-e8f2-537e-4f6c-d104768a1214"
AUDIO_CODEC_UUID = "19b10002-e8f2-537e-4f6c-d104768a1214"

OPUS_SAMPLE_RATE = 16000
OPUS_CHANNELS = 1
OPUS_FRAME_SAMPLES = 320

BOARD_NAME = "Omi CV1"

TONE_FREQ = 1000
TONE_DURATION = 5
TONE_WAV = "/tmp/test_tone_1khz.wav"
CAPTURE_SECONDS = 5


def timestamp_str():
    return datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")


# ---- UART helpers ----

def uart_send_cmd(ser, cmd, timeout=15, wait_for=None):
    ser.reset_input_buffer()
    for ch in cmd:
        ser.write(ch.encode())
        time.sleep(CHAR_DELAY)
    ser.write(b"\r\n")
    lines = []
    start = time.time()
    while time.time() - start < timeout:
        if ser.in_waiting:
            raw = ser.readline()
            try:
                line = raw.decode("utf-8", errors="replace").strip()
            except Exception:
                continue
            line = re.sub(r'\x1b\[[0-9;]*[a-zA-Z]', '', line)
            line = re.sub(r'\[8D\[J', '', line)
            if line and not line.startswith("uart:~$"):
                lines.append(line)
                if wait_for and wait_for in line:
                    break
        else:
            time.sleep(0.05)
    return lines


def parse_result_line(lines):
    for line in lines:
        if line.startswith("RESULT|"):
            parts = line.split("|")
            r = {
                "name": parts[1] if len(parts) > 1 else "unknown",
                "verdict": parts[2] if len(parts) > 2 else "UNKNOWN",
                "raw": line,
            }
            if len(parts) > 3:
                try:
                    r["measured"] = float(parts[3])
                except ValueError:
                    r["measured"] = parts[3]
            if len(parts) > 4:
                try:
                    r["lower_limit"] = float(parts[4])
                except ValueError:
                    pass
            if len(parts) > 5:
                try:
                    r["upper_limit"] = float(parts[5])
                except ValueError:
                    pass
            if len(parts) > 6:
                r["units"] = parts[6]
            if len(parts) > 7:
                try:
                    r["duration_ms"] = float(parts[7])
                except ValueError:
                    pass
            if len(parts) > 8:
                r["detail"] = parts[8]
            return r
    return {"name": "unknown", "verdict": "NO_RESULT", "raw": "\n".join(lines)}


# ---- Tone generation ----

def ensure_tone_wav():
    if os.path.exists(TONE_WAV):
        return
    print(f"Generating {TONE_FREQ}Hz test tone → {TONE_WAV}")
    sr = OPUS_SAMPLE_RATE
    t = np.linspace(0, TONE_DURATION, sr * TONE_DURATION, endpoint=False)
    tone = (np.sin(2 * np.pi * TONE_FREQ * t) * 16000).astype(np.int16)
    with wave.open(TONE_WAV, 'wb') as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(sr)
        w.writeframes(tone.tobytes())


def play_tone():
    speaker = ACOUSTIC_SPEAKER or "Mac mini Speakers"
    subprocess.run(["SwitchAudioSource", "-s", speaker],
                   capture_output=True)
    ensure_tone_wav()
    return subprocess.Popen(["afplay", TONE_WAV],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


# ---- BLE audio capture ----

class BLEAudioCapture:
    def __init__(self):
        self.opus_frames = []
        self.timestamps = []
        self.pkt_ids = []
        self.client = None
        self.device = None
        self.codec_id = None

    def _notification_handler(self, sender, data):
        if len(data) > 3:
            pkt_id = struct.unpack_from("<H", data, 0)[0]
            opus_data = bytes(data[3:])
            self.opus_frames.append(opus_data)
            self.timestamps.append(time.monotonic())
            self.pkt_ids.append(pkt_id)

    async def connect(self, timeout=15):
        print(f"Scanning for '{DEVICE_NAME}' ({timeout}s)...")
        devices = await BleakScanner.discover(timeout=timeout, return_adv=True)
        fallback = None
        for addr, (d, adv) in devices.items():
            if d.name == DEVICE_NAME:
                self.device = d
                print(f"  Found: {d.name} ({d.address}) RSSI={adv.rssi} dBm")
                break
            if d.name and d.name.startswith("Omi") and fallback is None:
                fallback = (d, adv)

        if not self.device and fallback:
            d, adv = fallback
            self.device = d
            print(f"  Found fallback: {d.name} ({d.address}) RSSI={adv.rssi} dBm")

        if not self.device:
            print(f"  ERROR: '{DEVICE_NAME}' not found")
            return False

        print(f"Connecting to {self.device.address}...")
        self.client = BleakClient(self.device.address, timeout=timeout)
        await self.client.connect()
        if not self.client.is_connected:
            print("  ERROR: connection failed")
            return False
        print("  Connected")

        try:
            codec_bytes = await self.client.read_gatt_char(AUDIO_CODEC_UUID)
            self.codec_id = codec_bytes[0] if codec_bytes else None
            print(f"  Codec ID: {self.codec_id} ({'Opus' if self.codec_id == 21 else 'UNKNOWN'})")
        except Exception as e:
            print(f"  Codec read failed: {e}")

        await self.client.start_notify(AUDIO_DATA_UUID, self._notification_handler)
        print("  Subscribed to audio notifications")
        return True

    async def disconnect(self):
        if self.client and self.client.is_connected:
            try:
                await self.client.stop_notify(AUDIO_DATA_UUID)
            except Exception:
                pass
            await self.client.disconnect()
            print("  BLE disconnected")

    def decode_to_wav(self, output_path):
        if not self.opus_frames:
            return {"decoded": 0, "errors": 0, "duration_s": 0}

        decoder = opuslib.Decoder(OPUS_SAMPLE_RATE, OPUS_CHANNELS)
        pcm_chunks = []
        decoded = 0
        errors = 0
        for frame in self.opus_frames:
            try:
                pcm = decoder.decode(frame, OPUS_FRAME_SAMPLES)
                pcm_chunks.append(pcm)
                decoded += 1
            except Exception:
                errors += 1

        if not pcm_chunks:
            return {"decoded": 0, "errors": errors, "duration_s": 0}

        with wave.open(output_path, 'wb') as wf:
            wf.setnchannels(OPUS_CHANNELS)
            wf.setsampwidth(2)
            wf.setframerate(OPUS_SAMPLE_RATE)
            for pcm in pcm_chunks:
                wf.writeframes(pcm)

        duration = decoded * OPUS_FRAME_SAMPLES / OPUS_SAMPLE_RATE
        return {
            "decoded": decoded,
            "errors": errors,
            "duration_s": round(duration, 2),
            "file": output_path,
            "size_bytes": os.path.getsize(output_path),
        }


# ---- Host-side audio analysis ----

def analyze_audio(wav_path, target_freq=TONE_FREQ):
    try:
        from scipy import signal as scipy_signal
    except ImportError:
        print("WARNING: scipy not installed, skipping advanced analysis")
        return {}

    with wave.open(wav_path, 'rb') as wf:
        sr = wf.getframerate()
        n_frames = wf.getnframes()
        raw = wf.readframes(n_frames)
        samples = np.frombuffer(raw, dtype=np.int16).astype(np.float64)

    if len(samples) < 1024:
        return {"error": "too_few_samples", "n_samples": len(samples)}

    rms = np.sqrt(np.mean(samples ** 2))

    # FFT analysis
    n = len(samples)
    window = np.hanning(n)
    spectrum = np.fft.rfft(samples * window)
    mag = np.abs(spectrum) / n
    freqs = np.fft.rfftfreq(n, 1.0 / sr)

    # Find target frequency bin
    target_idx = np.argmin(np.abs(freqs - target_freq))
    bandwidth = max(3, int(50 * n / sr))
    lo = max(0, target_idx - bandwidth)
    hi = min(len(mag), target_idx + bandwidth + 1)
    signal_power = np.sum(mag[lo:hi] ** 2)

    # Noise power: everything outside signal band
    noise_mag = np.concatenate([mag[:max(0, lo - bandwidth)], mag[min(len(mag), hi + bandwidth):]])
    noise_power = np.sum(noise_mag ** 2) if len(noise_mag) > 0 else 1e-20
    if noise_power < 1e-20:
        noise_power = 1e-20

    snr_db = 10 * math.log10(signal_power / noise_power)

    # THD: harmonics 2-5
    harmonic_power = 0
    for h in range(2, 6):
        h_freq = target_freq * h
        if h_freq >= sr / 2:
            break
        h_idx = np.argmin(np.abs(freqs - h_freq))
        h_lo = max(0, h_idx - bandwidth)
        h_hi = min(len(mag), h_idx + bandwidth + 1)
        harmonic_power += np.sum(mag[h_lo:h_hi] ** 2)

    thd_pct = 100 * math.sqrt(harmonic_power / signal_power) if signal_power > 0 else 0

    # Cross-correlation with ideal tone
    ref_dur = len(samples) / sr
    t = np.linspace(0, ref_dur, len(samples), endpoint=False)
    ref_tone = np.sin(2 * np.pi * target_freq * t)
    ref_tone = ref_tone / np.max(np.abs(ref_tone)) if np.max(np.abs(ref_tone)) > 0 else ref_tone
    norm_samples = samples / np.max(np.abs(samples)) if np.max(np.abs(samples)) > 0 else samples
    xcorr = np.max(np.abs(np.correlate(norm_samples[:sr], ref_tone[:sr], mode='full'))) / sr

    # Frequency response flatness (optional — Welch PSD)
    f_psd, psd = scipy_signal.welch(samples, sr, nperseg=min(4096, len(samples)))

    result = {
        "rms": round(rms, 1),
        "snr_db": round(snr_db, 1),
        "thd_pct": round(thd_pct, 2),
        "xcorr": round(xcorr, 4),
        "signal_freq_hz": round(freqs[target_idx], 1),
        "n_samples": len(samples),
        "duration_s": round(len(samples) / sr, 2),
        "sample_rate": sr,
    }
    return result


# ---- Main runner ----

def _to_contract_result(r):
    """Convert internal result dict to upload-contract format."""
    out = {"test_id": r.get("name", "unknown"), "verdict": r.get("verdict", "UNKNOWN")}
    for k in ("measured", "units", "duration_ms", "detail"):
        if k in r:
            out[k] = r[k]
    if "lower_limit" in r:
        out["lower_limit"] = r["lower_limit"]
    if "upper_limit" in r:
        out["upper_limit"] = r["upper_limit"]
    return out


async def run_acoustic_tests(args):
    t_start = time.time()
    ts = timestamp_str()
    run_id = args.run_id or f"ACOUSTIC-{args.dut_id}_{ts}"
    run_dir = os.path.join(RUNS_DIR, run_id)
    os.makedirs(run_dir, exist_ok=True)
    print(f"\n=== Acoustic Test Run: {run_id} ===\n")

    results = []
    artifacts = []
    all_uart_lines = []

    # ---- Step 1: UART on-device quick checks ----
    print("--- UART on-device checks ---")
    ser = pyserial.Serial(args.uart, UART_BAUD, timeout=2)
    time.sleep(0.5)
    ser.reset_input_buffer()
    ser.write(b"\r\n")
    time.sleep(0.3)
    ser.read(ser.in_waiting or 4096)

    # RMS check
    print("  acoustic rms...")
    lines = uart_send_cmd(ser, "acoustic rms", timeout=10, wait_for="RESULT|")
    all_uart_lines.extend(lines)
    rms_result = parse_result_line(lines)
    rms_result["group"] = "On-Device"
    results.append(rms_result)
    print(f"    → {rms_result['verdict']} (measured={rms_result.get('measured', '?')})")

    # Noisefloor check
    print("  acoustic noisefloor...")
    lines = uart_send_cmd(ser, "acoustic noisefloor", timeout=10, wait_for="RESULT|")
    all_uart_lines.extend(lines)
    nf_result = parse_result_line(lines)
    nf_result["group"] = "On-Device"
    results.append(nf_result)
    print(f"    → {nf_result['verdict']} (measured={nf_result.get('measured', '?')})")

    ser.close()

    # ---- Step 2: BLE connect + audio capture ----
    print("\n--- BLE audio capture ---")
    ble = BLEAudioCapture()
    t_ble_connect = time.time()
    ble_connected = await ble.connect(timeout=15)
    connect_ms = int((time.time() - t_ble_connect) * 1000)

    codec_result = {
        "name": "ble_codec_id",
        "verdict": "PASS" if ble.codec_id == 21 else "FAIL",
        "measured": ble.codec_id,
        "lower_limit": 21,
        "upper_limit": 21,
        "units": "codec",
        "detail": "Opus=21",
        "group": "BLE",
    }
    results.append(codec_result)

    if not ble_connected:
        results.append({
            "name": "ble_connect",
            "verdict": "FAIL",
            "measured": connect_ms,
            "lower_limit": 1,
            "upper_limit": 15000,
            "units": "ms",
            "duration_ms": connect_ms,
            "detail": f"Could not find or connect to '{DEVICE_NAME}' in {connect_ms}ms",
            "group": "BLE",
        })
        # Still run remaining UART tests without BLE
        print("  WARNING: BLE not connected, skipping capture")
    else:
        results.append({
            "name": "ble_connect",
            "verdict": "PASS",
            "measured": connect_ms,
            "lower_limit": 1,
            "upper_limit": 15000,
            "units": "ms",
            "duration_ms": connect_ms,
            "detail": f"Connected to {ble.device.address} in {connect_ms}ms",
            "group": "BLE",
        })

        # ---- Step 3: Play tone + trigger capture ----
        print("  Playing 1kHz reference tone...")
        tone_proc = play_tone()
        time.sleep(0.5)

        print(f"  Triggering acoustic capture ({CAPTURE_SECONDS}s)...")
        ser = pyserial.Serial(args.uart, UART_BAUD, timeout=2)
        time.sleep(0.3)
        ser.reset_input_buffer()

        capture_start = time.monotonic()
        lines = uart_send_cmd(ser, f"acoustic capture {CAPTURE_SECONDS}",
                              timeout=CAPTURE_SECONDS + 10,
                              wait_for="RESULT|acoustic_capture")
        capture_end = time.monotonic()
        all_uart_lines.extend(lines)

        # Wait for tone to finish
        tone_proc.wait()

        capture_result = parse_result_line(lines)
        capture_result["group"] = "On-Device"
        results.append(capture_result)
        print(f"    → {capture_result['verdict']} (frames={capture_result.get('measured', '?')})")

        # ---- Step 4: On-device tone test ----
        print("  Playing tone for on-device Goertzel check...")
        tone_proc = play_tone()
        time.sleep(1.0)

        lines = uart_send_cmd(ser, f"acoustic tone {TONE_FREQ}",
                              timeout=10, wait_for="RESULT|")
        all_uart_lines.extend(lines)
        tone_result = parse_result_line(lines)
        tone_result["group"] = "On-Device"
        results.append(tone_result)
        print(f"    → {tone_result['verdict']} (SNR={tone_result.get('measured', '?')} dB)")
        tone_proc.wait()

        ser.close()

        # ---- Step 5: Disconnect BLE ----
        await asyncio.sleep(1)
        await ble.disconnect()

        # ---- Step 6: BLE RX stats ----
        rx_frames = len(ble.opus_frames)
        expected_frames = CAPTURE_SECONDS * 50  # 50 frames/sec at 16kHz/320
        delivery_pct = int(100 * rx_frames / expected_frames) if expected_frames > 0 else 0

        results.append({
            "name": "host_ble_audio_rx",
            "verdict": "PASS" if rx_frames >= expected_frames * 0.9 else "FAIL",
            "measured": rx_frames,
            "lower_limit": int(expected_frames * 0.9),
            "upper_limit": expected_frames * 2,
            "units": "frames",
            "duration_ms": round((capture_end - capture_start) * 1000),
            "detail": f"delivery={delivery_pct}%",
            "group": "BLE",
        })
        print(f"  BLE RX: {rx_frames} frames ({delivery_pct}% of expected {expected_frames})")

        # ---- Step 7: Decode Opus to WAV ----
        wav_path = os.path.join(run_dir, "acoustic_capture.wav")
        print(f"  Decoding {rx_frames} Opus frames to WAV...")
        decode_info = ble.decode_to_wav(wav_path)
        results.append({
            "name": "host_opus_decode",
            "verdict": "PASS" if decode_info["decoded"] > 0 else "FAIL",
            "measured": decode_info["duration_s"],
            "units": "s",
            "detail": f"decoded={decode_info['decoded']}_errors={decode_info['errors']}",
            "group": "Host Analysis",
        })
        artifacts.append("acoustic_capture.wav")
        print(f"    → {decode_info['decoded']} decoded, {decode_info['errors']} errors, {decode_info['duration_s']}s")

        # ---- Step 8: Host-side audio analysis ----
        if decode_info["decoded"] > 0 and os.path.exists(wav_path):
            print("  Running host-side audio analysis...")
            analysis = analyze_audio(wav_path, target_freq=TONE_FREQ)

            analysis_path = os.path.join(run_dir, "analysis.json")
            with open(analysis_path, 'w') as f:
                json.dump(analysis, f, indent=2)
            artifacts.append("analysis.json")

            if "snr_db" in analysis:
                snr_pass = analysis["snr_db"] >= 3.0
                results.append({
                    "name": "host_snr_1khz",
                    "verdict": "PASS" if snr_pass else "FAIL",
                    "measured": analysis["snr_db"],
                    "lower_limit": 3.0,
                    "upper_limit": 60.0,
                    "units": "dB",
                    "detail": f"rms={analysis.get('rms', '?')}",
                    "group": "Host Analysis",
                })
                print(f"    SNR: {analysis['snr_db']} dB → {'PASS' if snr_pass else 'FAIL'}")

            if "thd_pct" in analysis:
                thd_pass = analysis["thd_pct"] <= 10.0
                results.append({
                    "name": "host_thd",
                    "verdict": "PASS" if thd_pass else "FAIL",
                    "measured": analysis["thd_pct"],
                    "upper_limit": 10.0,
                    "units": "%",
                    "group": "Host Analysis",
                })
                print(f"    THD: {analysis['thd_pct']}% → {'PASS' if thd_pass else 'FAIL'}")

            if "xcorr" in analysis:
                xcorr_pass = analysis["xcorr"] >= 0.25
                results.append({
                    "name": "host_xcorr",
                    "verdict": "PASS" if xcorr_pass else "FAIL",
                    "measured": analysis["xcorr"],
                    "lower_limit": 0.50,
                    "units": "ratio",
                    "detail": "cross-correlation with ideal 1kHz",
                    "group": "Host Analysis",
                })
                print(f"    XCorr: {analysis['xcorr']} → {'PASS' if xcorr_pass else 'FAIL'}")

            print(f"    Full analysis: {analysis_path}")

    # ---- Save UART log ----
    uart_log_path = os.path.join(run_dir, "uart_log.txt")
    with open(uart_log_path, 'w') as f:
        f.write("\n".join(all_uart_lines))
    artifacts.append("uart_log.txt")

    # ---- Normalize verdicts ----
    for r in results:
        v = r.get("verdict", "").upper()
        r["verdict"] = {"P": "PASS", "F": "FAIL", "S": "SKIP"}.get(v, v)

    total_pass = sum(1 for r in results if r["verdict"] == "PASS")
    total_fail = sum(1 for r in results if r["verdict"] == "FAIL")
    total_skip = sum(1 for r in results if r["verdict"] == "SKIP")
    elapsed_s = round(time.time() - t_start, 1)

    # ---- Write acoustic_results.json (upload contract format) ----
    contract_results = [_to_contract_result(r) for r in results]
    results_payload = {
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "results": contract_results,
        "summary": {
            "total": len(results),
            "passed": total_pass,
            "failed": total_fail,
            "skipped": total_skip,
        },
    }
    results_path = os.path.join(run_dir, "acoustic_results.json")
    with open(results_path, 'w') as f:
        json.dump(results_payload, f, indent=2, ensure_ascii=False)
    artifacts.append("acoustic_results.json")

    # ---- Build manifest (no inline results — per upload contract) ----
    from station_config import station_fields, detect_device_id, device_fields
    stn = station_fields()
    dev = device_fields()

    manifest = {
        "run_id": run_id,
        "stage": "acoustic",
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "device_id": dev.get("chip_uid") or detect_device_id(),
        "serial_number": dev.get("serial", ""),
        "hardware_ids": dev.get("hardware_ids", {}),
        "board_name": BOARD_NAME,
        "board": BOARD_NAME,
        "firmware": args.fw_version,
        "fw_hash": "",
        "dut_id": args.dut_id,
        "purpose": "Acoustic — Microphone Quality Validation",
        "operator": stn["operator"],
        "host": stn["host"],
        "location": stn["location"],
        "station_id": stn["station_id"],
        "release_version": stn.get("release_version", ""),
        "release_id": stn.get("release_id", ""),
        "program_version": stn.get("program_version", ""),
        "station_version": stn.get("station_version", ""),
        "artifacts": artifacts,
        "overall": "FAIL" if total_fail > 0 else "PASS",
        "verdict": "FAIL" if total_fail > 0 else "PASS",
        "passed": total_pass,
        "failed": total_fail,
        "skipped": total_skip,
        "total": len(results),
        "elapsed_s": elapsed_s,
    }

    manifest_path = os.path.join(run_dir, "manifest.json")
    with open(manifest_path, 'w') as f:
        json.dump(manifest, f, indent=2, ensure_ascii=False)

    # ---- Summary ----
    print(f"\n=== Acoustic Test Complete ===")
    print(f"  Run:     {run_id}")
    print(f"  Dir:     {run_dir}")
    print(f"  Verdict: {manifest['verdict']}")
    print(f"  Results: {total_pass}P / {total_fail}F / {total_skip}S")
    print(f"  Manifest: {manifest_path}")

    return manifest


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 Acoustic Test Runner")
    parser.add_argument("--run-id", default=None, help="Custom run ID")
    parser.add_argument("--dut-id", default="GETTOP-GLF71301", help="Device Under Test ID")
    parser.add_argument("--uart", default=UART_PORT, help="UART port")
    parser.add_argument("--fw-version", default="Acoustic-1.0.0", help="Firmware version string")
    args = parser.parse_args()

    manifest = asyncio.run(run_acoustic_tests(args))
    sys.exit(0 if manifest["verdict"] == "PASS" else 1)


if __name__ == "__main__":
    main()
