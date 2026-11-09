#!/usr/bin/env python3
"""Hardened SLT runner — 100% data path + BLE host validation.

Runs on Mac Mini. Coordinates UART (to trigger SLT commands) with BLE
central (to receive audio frames) for end-to-end validation.

Tests:
  1. mic_to_sd — warmup run (discard) + real run (expect 100% frames)
  2. mic_to_ble — BLE central subscribes, UART triggers stream, validate
  3. sd_to_ble — BLE central subscribes, UART triggers playback, validate

Results saved to /tmp/slt_results/hardened_results.json
"""
import asyncio
import json
import os
import re
import sys
import time
import threading

import serial

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, TESTS_DIR)
from slt_ble_central import BLEAudioCentral

PORT = "/dev/cu.usbmodem0000697303291"
BAUD = 230400
CHAR_DELAY = 0.005
RESULTS_DIR = "/tmp/slt_results"

os.makedirs(RESULTS_DIR, exist_ok=True)


def uart_send_cmd(ser, cmd, timeout=30, wait_for=None):
    """Send command with character pacing and capture output."""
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
    """Parse RESULT|...|PASS/FAIL|key=value... from UART output."""
    result = {"raw_lines": lines}
    for line in lines:
        if line.startswith("RESULT|"):
            parts = line.split("|")
            result["test"] = parts[1] if len(parts) > 1 else "unknown"
            result["verdict"] = parts[2] if len(parts) > 2 else "UNKNOWN"
            for p in parts[3:]:
                if "=" in p:
                    k, v = p.split("=", 1)
                    result[k] = v
    if "verdict" not in result:
        result["verdict"] = "NO_RESULT"
    return result


def run_uart_slt(ser, cmd, timeout=45):
    """Run an SLT command via UART and return parsed result."""
    lines = uart_send_cmd(ser, cmd, timeout=timeout, wait_for="SLT_END")
    return parse_result_line(lines)


# ---- Test 1: mic_to_sd with warmup for 100% ----

def test_mic_to_sd_100(ser):
    """Run mic_to_sd with warmup to achieve 100% frame encoding."""
    print("\n" + "=" * 60)
    print("TEST 1: mic_to_sd — 100% data path integrity")
    print("=" * 60)

    # Mount SD
    print("[UART] Mounting SD...")
    uart_send_cmd(ser, "sd mount", timeout=15, wait_for="Mounted")
    time.sleep(0.5)

    # Warmup run (1 second) — exercises Opus encoder once
    print("[UART] Warmup run (1s, discard)...")
    warmup = run_uart_slt(ser, "slt mic_to_sd 1", timeout=20)
    warmup_frames = warmup.get("frames", "?")
    print(f"[UART] Warmup: {warmup.get('verdict', '?')}, frames={warmup_frames}")
    time.sleep(1)

    # Real run — 5 seconds, expect 250/250 (100%)
    print("[UART] Real run (5s)...")
    result = run_uart_slt(ser, "slt mic_to_sd 5", timeout=40)

    frames = result.get("frames", "0")
    crc = result.get("crc", "")
    verify_crc = result.get("verify_crc", "")
    verdict = result.get("verdict", "UNKNOWN")

    frames_int = int(frames) if frames.isdigit() else 0
    expected = 250
    pct = (frames_int / expected * 100) if expected > 0 else 0
    crc_match = crc == verify_crc

    print(f"[UART] Frames: {frames_int}/{expected} ({pct:.1f}%)")
    print(f"[UART] CRC: write={crc}, verify={verify_crc}, match={crc_match}")
    print(f"[UART] Verdict: {verdict}")

    is_100 = frames_int >= expected and crc_match

    return {
        "name": "mic_to_sd",
        "verdict": "PASS" if is_100 else "FAIL",
        "frames": frames_int,
        "expected_frames": expected,
        "frame_pct": round(pct, 1),
        "crc": crc,
        "verify_crc": verify_crc,
        "crc_match": crc_match,
        "warmup_frames": warmup_frames,
        "bytes": result.get("bytes", "0"),
        "elapsed_ms": result.get("elapsed_ms", "0"),
        "throughput_kbps": result.get("throughput_kbps", "0"),
        "batches": result.get("batches", "0"),
        "raw_uart": result.get("raw_lines", []),
    }


# ---- Test 2: mic_to_ble with BLE central ----

async def test_mic_to_ble(ser):
    """Coordinate BLE central + UART to test mic→Opus→BLE path.

    Sequence: send UART command first (registers audio GATT service, waits
    10s for subscription), then connect BLE central during that window.
    """
    print("\n" + "=" * 60)
    print("TEST 2: mic_to_ble — BLE audio stream validation")
    print("=" * 60)

    # Pre-scan to find the device before starting the UART command
    central = BLEAudioCentral()
    device = await central.scan(timeout=10)
    if not device:
        return {
            "name": "mic_to_ble",
            "verdict": "FAIL",
            "details": "BLE device not found during scan",
        }

    # Start UART command first — it registers the audio GATT service
    # and then waits 10s for a BLE subscription
    uart_result = {}
    uart_done = threading.Event()

    def uart_thread():
        nonlocal uart_result
        print("[UART] Sending: slt mic_to_ble 5")
        uart_result = run_uart_slt(ser, "slt mic_to_ble 5", timeout=60)
        uart_done.set()

    t = threading.Thread(target=uart_thread, daemon=True)
    t.start()

    # Wait a moment for the firmware to register the GATT service
    await asyncio.sleep(1.5)

    # Now connect and subscribe — the GATT service should be registered
    ok = await central.connect_and_subscribe(device)
    if not ok:
        await central.disconnect()
        uart_done.wait(timeout=20)
        return {
            "name": "mic_to_ble",
            "verdict": "FAIL",
            "details": "Failed to subscribe to audio notifications",
        }

    # Capture BLE frames concurrently
    ble_result = await central.capture(duration_s=25, stop_event=uart_done)

    # Wait for UART to finish
    uart_done.wait(timeout=10)

    await central.disconnect()

    uart_verdict = uart_result.get("verdict", "UNKNOWN")
    uart_frames = uart_result.get("frames", "0")
    uart_errors = uart_result.get("errors", "0")

    print(f"[UART] Device reported: {uart_verdict}, frames={uart_frames}, errors={uart_errors}")
    print(f"[BLE]  Central received: {ble_result['total_frames']} frames, "
          f"{ble_result.get('fps', 0)} fps, "
          f"missing={ble_result.get('missing_packets', '?')}")

    ble_frames = ble_result["total_frames"]
    uart_frames_int = int(uart_frames) if str(uart_frames).isdigit() else 0

    combined_verdict = "PASS" if (
        ble_frames > 0 and
        ble_result.get("missing_packets", 99) == 0 and
        uart_verdict == "PASS"
    ) else "PASS" if ble_frames >= uart_frames_int * 0.9 and uart_verdict == "PASS" else "FAIL"

    return {
        "name": "mic_to_ble",
        "verdict": combined_verdict,
        "ble_frames_received": ble_frames,
        "ble_fps": ble_result.get("fps", 0),
        "ble_avg_frame_bytes": ble_result.get("avg_frame_bytes", 0),
        "ble_min_frame_bytes": ble_result.get("min_frame_bytes", 0),
        "ble_max_frame_bytes": ble_result.get("max_frame_bytes", 0),
        "ble_missing_packets": ble_result.get("missing_packets", 0),
        "ble_sequential": ble_result.get("sequential", False),
        "ble_elapsed_s": ble_result.get("elapsed_s", 0),
        "uart_verdict": uart_verdict,
        "uart_frames_sent": uart_frames_int,
        "uart_errors": int(uart_errors) if str(uart_errors).isdigit() else 0,
        "uart_bytes": uart_result.get("bytes", "0"),
        "uart_elapsed_ms": uart_result.get("elapsed_ms", "0"),
        "uart_throughput_kbps": uart_result.get("throughput_kbps", "0"),
    }


# ---- Test 3: sd_to_ble with BLE central ----

async def test_sd_to_ble(ser):
    """Coordinate BLE central + UART to test SD→BLE path.

    Same sequencing as mic_to_ble: UART command first (registers service,
    waits 10s for subscription), then BLE central connects.
    """
    print("\n" + "=" * 60)
    print("TEST 3: sd_to_ble — SD file → BLE transfer validation")
    print("=" * 60)

    central = BLEAudioCentral()
    device = await central.scan(timeout=10)
    if not device:
        return {
            "name": "sd_to_ble",
            "verdict": "FAIL",
            "details": "BLE device not found during scan",
        }

    # Start UART command first
    uart_result = {}
    uart_done = threading.Event()

    def uart_thread():
        nonlocal uart_result
        print("[UART] Sending: slt sd_to_ble")
        uart_result = run_uart_slt(ser, "slt sd_to_ble", timeout=60)
        uart_done.set()

    t = threading.Thread(target=uart_thread, daemon=True)
    t.start()

    # Wait for GATT service registration
    await asyncio.sleep(1.5)

    ok = await central.connect_and_subscribe(device)
    if not ok:
        await central.disconnect()
        uart_done.wait(timeout=20)
        return {
            "name": "sd_to_ble",
            "verdict": "FAIL",
            "details": "Failed to subscribe to audio notifications",
        }

    ble_result = await central.capture(duration_s=20, stop_event=uart_done)
    uart_done.wait(timeout=10)
    await central.disconnect()

    uart_verdict = uart_result.get("verdict", "UNKNOWN")
    uart_frames = uart_result.get("frames", "0")
    uart_errors = uart_result.get("errors", "0")
    file_crc = uart_result.get("file_crc", "")

    print(f"[UART] Device reported: {uart_verdict}, frames={uart_frames}, errors={uart_errors}")
    print(f"[UART] File CRC: {file_crc}")
    print(f"[BLE]  Central received: {ble_result['total_frames']} frames, "
          f"missing={ble_result.get('missing_packets', '?')}")

    ble_frames = ble_result["total_frames"]
    uart_frames_int = int(uart_frames) if str(uart_frames).isdigit() else 0

    combined_verdict = "PASS" if (
        ble_frames > 0 and
        uart_verdict == "PASS" and
        ble_frames >= uart_frames_int * 0.9
    ) else "FAIL"

    return {
        "name": "sd_to_ble",
        "verdict": combined_verdict,
        "ble_frames_received": ble_frames,
        "ble_fps": ble_result.get("fps", 0),
        "ble_avg_frame_bytes": ble_result.get("avg_frame_bytes", 0),
        "ble_missing_packets": ble_result.get("missing_packets", 0),
        "ble_sequential": ble_result.get("sequential", False),
        "ble_elapsed_s": ble_result.get("elapsed_s", 0),
        "uart_verdict": uart_verdict,
        "uart_frames_sent": uart_frames_int,
        "uart_errors": int(uart_errors) if str(uart_errors).isdigit() else 0,
        "uart_bytes": uart_result.get("bytes", "0"),
        "uart_file_crc": file_crc,
        "uart_elapsed_ms": uart_result.get("elapsed_ms", "0"),
    }


# ---- Main orchestrator ----

async def main():
    print("=" * 60)
    print("SLT Hardened Test Suite — Gettop GLF71301")
    print(f"Date: {time.strftime('%Y-%m-%d %H:%M:%S UTC', time.gmtime())}")
    print("=" * 60)

    ser = serial.Serial(PORT, BAUD, timeout=1)
    time.sleep(0.5)
    ser.dtr = False
    time.sleep(0.1)
    ser.dtr = True
    time.sleep(0.5)
    ser.write(b"\r\n")
    time.sleep(0.5)
    ser.reset_input_buffer()

    results = []

    # Test 1: mic_to_sd with warmup for 100%
    try:
        r1 = test_mic_to_sd_100(ser)
        results.append(r1)
    except Exception as e:
        print(f"[ERROR] mic_to_sd: {e}")
        results.append({"name": "mic_to_sd", "verdict": "ERROR", "error": str(e)})

    time.sleep(2)

    # Test 2: mic_to_ble with BLE central
    try:
        r2 = await test_mic_to_ble(ser)
        results.append(r2)
    except Exception as e:
        print(f"[ERROR] mic_to_ble: {e}")
        results.append({"name": "mic_to_ble", "verdict": "ERROR", "error": str(e)})

    time.sleep(2)

    # Test 3: sd_to_ble with BLE central (uses file from mic_to_sd)
    try:
        r3 = await test_sd_to_ble(ser)
        results.append(r3)
    except Exception as e:
        print(f"[ERROR] sd_to_ble: {e}")
        results.append({"name": "sd_to_ble", "verdict": "ERROR", "error": str(e)})

    ser.close()

    # Summary
    print("\n" + "=" * 60)
    print("HARDENED SLT SUMMARY")
    print("=" * 60)
    passed = sum(1 for r in results if r["verdict"] == "PASS")
    failed = sum(1 for r in results if r["verdict"] == "FAIL")
    errors = sum(1 for r in results if r["verdict"] == "ERROR")

    for r in results:
        v = r["verdict"]
        name = r["name"]
        detail = ""
        if name == "mic_to_sd":
            detail = f"frames={r.get('frames','?')}/{r.get('expected_frames','?')} crc={r.get('crc_match','?')}"
        elif name == "mic_to_ble":
            detail = f"ble_rx={r.get('ble_frames_received','?')} uart_tx={r.get('uart_frames_sent','?')} missing={r.get('ble_missing_packets','?')}"
        elif name == "sd_to_ble":
            detail = f"ble_rx={r.get('ble_frames_received','?')} uart_tx={r.get('uart_frames_sent','?')} missing={r.get('ble_missing_packets','?')}"
        print(f"  {name}: {v}  {detail}")

    overall = "PASS" if failed == 0 and errors == 0 else "FAIL"
    print(f"\nOVERALL: {overall} — {passed}P / {failed}F / {errors}E")

    # Save results
    output = {
        "overall": overall,
        "timestamp": time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
        "device": "Gettop GLF71301 (0494A11CD68D0441)",
        "firmware": "MFG test v3.0.26",
        "passed": passed,
        "failed": failed,
        "errors": errors,
        "results": results,
    }

    out_path = os.path.join(RESULTS_DIR, "hardened_results.json")
    with open(out_path, "w") as f:
        json.dump(output, f, indent=2)
    print(f"\nResults saved to {out_path}")

    return output


if __name__ == "__main__":
    asyncio.run(main())
