#!/usr/bin/env python3
"""
Omi CV1 — Acoustic Test Stage Runner (FCT firmware).

Runs acoustic validation tests via FCT firmware's UART commands:
  1. Noise floor measurement (ambient)
  2. Mic RMS check (mic alive)
  3. Tone detection (host plays 1kHz, device Goertzel check)

Usage:
    python3 fct_acoustic_run.py
    python3 fct_acoustic_run.py --dut-id GETTOP-GLF71301
"""

import argparse
import json
import os
import re
import subprocess
import sys
import time
import wave
from datetime import datetime, timezone

try:
    import serial as pyserial
except ImportError:
    print("ERROR: pip install pyserial", file=sys.stderr)
    sys.exit(1)

try:
    import numpy as np
except ImportError:
    np = None

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
FWKIT_DIR = os.path.normpath(os.path.join(SCRIPT_DIR, "../.."))
RUNS_DIR = os.path.join(FWKIT_DIR, "runs")

sys.path.insert(0, os.path.join(SCRIPT_DIR, "..", "shared"))
from station_config import ACOUSTIC_SPEAKER

UART_PORT = "/dev/cu.usbmodem0000697303291"
UART_BAUD = 230400
CHAR_DELAY = 0.005

TONE_FREQ = 1000
TONE_DURATION = 5
TONE_WAV = "/tmp/test_tone_1khz.wav"

DEVICE_ID = "0494A11CD68D0441"
BOARD_NAME = "Gettop GLF71301"


def timestamp_str():
    return datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")


def strip_ansi(text):
    return re.sub(r'\x1b\[[0-9;]*[a-zA-Z]|\[8D\[J', '', text)


def uart_open(port, baud=UART_BAUD):
    ser = pyserial.Serial(port, baud, timeout=2)
    time.sleep(0.5)
    ser.reset_input_buffer()
    ser.write(b"\r\n")
    time.sleep(0.3)
    ser.read(ser.in_waiting or 4096)
    ser.reset_input_buffer()
    return ser


def uart_send(ser, cmd, timeout=30, wait_for=None):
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
                line = strip_ansi(raw.decode("utf-8", errors="replace")).strip()
            except Exception:
                continue
            if line and not line.startswith("uart:~$"):
                lines.append(line)
                if wait_for and wait_for in line:
                    break
        else:
            time.sleep(0.05)
    return lines


def parse_result_line(line):
    parts = line.split("|")
    if len(parts) < 3:
        return None
    r = {
        "test_id": parts[1],
        "verdict": {"P": "PASS", "F": "FAIL", "S": "SKIP"}.get(parts[2], parts[2]),
    }
    if len(parts) > 3 and parts[3]:
        try:
            r["measured"] = float(parts[3]) if "." in parts[3] else int(parts[3])
        except ValueError:
            r["measured"] = parts[3]
    if len(parts) > 4 and parts[4]:
        try:
            r["low_limit"] = float(parts[4]) if "." in parts[4] else int(parts[4])
        except ValueError:
            pass
    if len(parts) > 5 and parts[5]:
        try:
            r["high_limit"] = float(parts[5]) if "." in parts[5] else int(parts[5])
        except ValueError:
            pass
    if len(parts) > 6 and parts[6]:
        r["units"] = parts[6]
    if len(parts) > 7 and parts[7]:
        try:
            r["duration_ms"] = int(parts[7])
        except ValueError:
            pass
    if len(parts) > 8 and parts[8]:
        r["detail"] = parts[8]
    return r


def ensure_tone_wav():
    if os.path.exists(TONE_WAV):
        return
    if np is None:
        print("WARNING: numpy not available, generating simple tone via sox")
        subprocess.run(["sox", "-n", TONE_WAV, "synth", str(TONE_DURATION),
                       "sine", str(TONE_FREQ), "rate", "16000",
                       "channels", "1", "encoding", "signed-integer"],
                      capture_output=True)
        return
    print(f"Generating {TONE_FREQ}Hz test tone → {TONE_WAV}")
    sr = 16000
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


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 Acoustic Test (FCT firmware)")
    parser.add_argument("--dut-id", default="GETTOP-GLF71301")
    parser.add_argument("--run-id", help="Override run ID")
    parser.add_argument("--uart", default=UART_PORT)
    parser.add_argument("--fw-version", default="FCT-1.0.0")
    parser.add_argument("--skip-tone", action="store_true", help="Skip tone playback test")
    args = parser.parse_args()

    ts = timestamp_str()
    run_id = args.run_id or f"ACOUSTIC-{args.dut_id}_{ts}"
    run_dir = os.path.join(RUNS_DIR, run_id)
    os.makedirs(run_dir, exist_ok=True)

    print(f"=== Omi CV1 Acoustic Test: {run_id} ===")
    print(f"Output: {run_dir}")

    all_results = []
    raw_lines = []

    ser = uart_open(args.uart)

    # 1. Noise floor (no tone playing — measure ambient)
    print("\n--- Noise Floor ---")
    lines = uart_send(ser, "acoustic noisefloor", timeout=15, wait_for="RESULT|")
    raw_lines.extend(lines)
    for line in lines:
        if line.startswith("RESULT|"):
            r = parse_result_line(line)
            if r:
                all_results.append({
                    "name": r["test_id"],
                    "verdict": r["verdict"],
                    "measured": r.get("measured"),
                    "units": r.get("units"),
                    "low_limit": r.get("low_limit"),
                    "high_limit": r.get("high_limit"),
                    "duration_ms": r.get("duration_ms", 0),
                    "detail": r.get("detail", ""),
                    "group": "Acoustic On-Device",
                })
                print(f"  {r['test_id']}: {r['verdict']} = {r.get('measured', '')} {r.get('units', '')}")

    # 2. Mic RMS (checks mic is alive)
    print("\n--- Mic RMS ---")
    lines = uart_send(ser, "acoustic rms", timeout=15, wait_for="RESULT|")
    raw_lines.extend(lines)
    for line in lines:
        if line.startswith("RESULT|"):
            r = parse_result_line(line)
            if r:
                all_results.append({
                    "name": r["test_id"],
                    "verdict": r["verdict"],
                    "measured": r.get("measured"),
                    "units": r.get("units"),
                    "low_limit": r.get("low_limit"),
                    "high_limit": r.get("high_limit"),
                    "duration_ms": r.get("duration_ms", 0),
                    "detail": r.get("detail", ""),
                    "group": "Acoustic On-Device",
                })
                print(f"  {r['test_id']}: {r['verdict']} = {r.get('measured', '')} {r.get('units', '')}")

    # 3. Tone detection (play 1kHz via Mac Mini speaker, device listens)
    if not args.skip_tone:
        print("\n--- Tone Detection (1kHz) ---")
        print("  Playing reference tone...")
        tone_proc = play_tone()
        time.sleep(1.5)

        lines = uart_send(ser, "acoustic tone", timeout=15, wait_for="RESULT|")
        raw_lines.extend(lines)
        for line in lines:
            if line.startswith("RESULT|"):
                r = parse_result_line(line)
                if r:
                    all_results.append({
                        "name": r["test_id"],
                        "verdict": r["verdict"],
                        "measured": r.get("measured"),
                        "units": r.get("units"),
                        "low_limit": r.get("low_limit"),
                        "high_limit": r.get("high_limit"),
                        "duration_ms": r.get("duration_ms", 0),
                        "detail": r.get("detail", ""),
                        "group": "Acoustic On-Device",
                    })
                    print(f"  {r['test_id']}: {r['verdict']} = {r.get('measured', '')} {r.get('units', '')}")

        tone_proc.wait()
    else:
        print("\n--- Tone Detection: SKIPPED ---")

    ser.close()

    # Save raw UART log
    with open(os.path.join(run_dir, "acoustic_raw.txt"), "w") as f:
        f.write("\n".join(raw_lines))

    # Build manifest
    pass_count = sum(1 for r in all_results if r["verdict"] == "PASS")
    fail_count = sum(1 for r in all_results if r["verdict"] == "FAIL")
    skip_count = sum(1 for r in all_results if r["verdict"] == "SKIP")

    manifest = {
        "run_id": run_id,
        "stage": "acoustic",
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "device_id": DEVICE_ID,
        "board_name": BOARD_NAME,
        "firmware": args.fw_version,
        "purpose": "Acoustic — Microphone Quality Validation",
        "dut_id": args.dut_id,
        "host": os.uname().nodename,
        "operator": "hal",
        "results": all_results,
        "summary": {
            "total": len(all_results),
            "pass": pass_count,
            "fail": fail_count,
            "skip": skip_count,
        },
        "verdict": "FAIL" if fail_count > 0 else "PASS",
    }

    with open(os.path.join(run_dir, "manifest.json"), "w") as f:
        json.dump(manifest, f, indent=2, ensure_ascii=False)

    print(f"\n=== Acoustic Test Complete: {pass_count}P / {fail_count}F / {skip_count}S → {manifest['verdict']} ===")
    print(f"Results: {run_dir}/manifest.json")
    return 0 if fail_count == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
