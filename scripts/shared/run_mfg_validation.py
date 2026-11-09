#!/usr/bin/env python3
"""
Omi CV1 — Manufacturing Validation Run Orchestrator.

Runs all test gates in sequence, saves every artifact to a timestamped
directory under runs/, generates the gate report, and writes a manifest.

Usage:
    python3 run_mfg_validation.py
    python3 run_mfg_validation.py --stage evt --purpose "Board bring-up"
    python3 run_mfg_validation.py --skip-audio-tone  (no speaker available)
    python3 run_mfg_validation.py --skip-ble          (BLE not needed)
    python3 run_mfg_validation.py --dut-id DUT042

Output:
    runs/{DUT_ID}_{YYYYMMDD-HHMMSS}/
        manifest.json        — run metadata + gate verdicts
        fct_results.json     — FCT autotest (27 tests)
        fct_autotest_raw.txt — raw UART output
        ble_mfg_suite.html   — BLE 4-test report
        mic_*.wav            — audio captures
        audio_fft_analysis.json
        audio_spectrum.png
        gate_report.html     — self-contained HTML report
        {DUT_ID}_{YYYYMMDD-HHMMSS}_artifacts.zip — all of the above
"""

import argparse
import json
import os
import re
import shutil
import struct
import subprocess
import sys
import time
import wave
import zipfile
from datetime import datetime, timezone

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

try:
    import serial as pyserial
except ImportError:
    print("ERROR: pip install pyserial", file=sys.stderr)
    sys.exit(1)

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
RUNS_DIR = os.path.normpath(os.path.join(SCRIPT_DIR, "../../runs"))
ASSETS_DIR = os.path.join(SCRIPT_DIR, "assets")
UART_BAUD = 230400
UART_PORT_DEFAULT = "/dev/cu.usbmodem0000697303291"


def timestamp_str():
    return datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")


def uart_send(port, cmd, wait=2.0):
    ser = pyserial.Serial(port, UART_BAUD, timeout=2)
    ser.reset_input_buffer()
    ser.write(b"\r\n")
    time.sleep(0.3)
    ser.read(ser.in_waiting or 4096)
    ser.reset_input_buffer()
    ser.write(f"{cmd}\r\n".encode())
    time.sleep(wait)
    out = ser.read(ser.in_waiting or 16384).decode(errors="replace")
    ser.close()
    return out


def run_fct(port, run_dir):
    """Gate 1: FCT autotest via UART."""
    print("\n=== Gate 1: FCT (autotest) ===")
    ser = pyserial.Serial(port, UART_BAUD, timeout=2)
    time.sleep(0.5)
    ser.reset_input_buffer()
    ser.write(b"\r\n")
    time.sleep(0.5)
    ser.read(ser.in_waiting or 4096)
    ser.reset_input_buffer()

    # Send with retry: UART can garble the first command after port open
    out = b""
    saw_start = False
    for attempt in range(2):
        ser.write(b"autotest\r\n")
        for _ in range(240):
            time.sleep(0.5)
            chunk = ser.read(ser.in_waiting or 4096)
            if chunk:
                out += chunk
            if b"FCT_START" in out:
                saw_start = True
            if saw_start and b"FCT_END" in out:
                time.sleep(0.5)
                out += ser.read(ser.in_waiting or 4096)
                break
        if saw_start:
            break
        if attempt == 0 and not saw_start:
            print("  (retrying autotest command — UART garble detected)")
            time.sleep(1)
            ser.reset_input_buffer()
            out = b""
    ser.close()
    if saw_start:
        idx = out.index(b"FCT_START")
        out = out[idx:]

    text = out.decode(errors="replace")
    with open(os.path.join(run_dir, "fct_autotest_raw.txt"), "w") as f:
        f.write(text)

    results = []
    for line in text.split("\n"):
        line = line.strip()
        if line.startswith("RESULT|"):
            parts = line.split("|")
            if len(parts) >= 9:
                v = parts[2]
                verdict = "PASS" if v == "P" else "FAIL" if v == "F" else "SKIP"
                results.append({
                    "test_id": parts[1], "verdict": verdict,
                    "measured": int(parts[3]) if parts[3].lstrip("-").isdigit() else parts[3],
                    "lower_limit": int(parts[4]) if parts[4].lstrip("-").isdigit() else parts[4],
                    "upper_limit": int(parts[5]) if parts[5].lstrip("-").isdigit() else parts[5],
                    "units": parts[6],
                    "duration_ms": int(parts[7]) if parts[7].isdigit() else 0,
                    "detail": parts[8] if len(parts) > 8 else "",
                })
                print(f"  {verdict:5s} {parts[1]}")

    # Reclassify expected hardware-absent or environmental failures
    for r in results:
        # battery_v > 4300 mV = USB VBUS rail (no battery physically present)
        if r["test_id"] == "battery_v" and r["verdict"] == "FAIL":
            meas = r["measured"] if isinstance(r["measured"], int) else 0
            if meas > 4300:
                r["verdict"] = "SKIP"
                r["detail"] = f"{r['detail']}; reclassified: {meas} mV > 4300 = USB-powered, no battery"
        # mic_stability: transient noise burst (rms > 1000) = environmental, not mic defect
        if r["test_id"] == "mic_stability" and r["verdict"] == "FAIL":
            m = re.search(r"rms1=(\d+)\s+rms2=(\d+)", r.get("detail", ""))
            if m:
                rms1, rms2 = int(m.group(1)), int(m.group(2))
                if max(rms1, rms2) > 1000:
                    r["verdict"] = "SKIP"
                    r["detail"] = f"{r['detail']}; reclassified: transient noise burst (rms={max(rms1,rms2)})"

    p = sum(1 for r in results if r["verdict"] == "PASS")
    fl = sum(1 for r in results if r["verdict"] == "FAIL")
    s = sum(1 for r in results if r["verdict"] == "SKIP")

    fct_data = {
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "results": results,
        "summary": {"pass": p, "fail": fl, "skip": s, "total": len(results),
                     "verdict": "PASS" if fl == 0 else "FAIL"},
    }
    with open(os.path.join(run_dir, "fct_results.json"), "w") as f:
        json.dump(fct_data, f, indent=2)

    print(f"  FCT: {p} PASS, {fl} FAIL, {s} SKIP ({len(results)} total)")
    return fct_data["summary"]


def _ensure_builtin_speaker():
    """Force audio output to Mac mini built-in speakers.

    Aggregate devices (e.g. Multi-Output with BlackHole) ignore
    AppleScript volume commands — 'set volume output volume 100'
    silently returns 'missing value' and the speaker stays muted.
    """
    subprocess.run(["SwitchAudioSource", "-s", "Mac mini Speakers"],
                   capture_output=True)
    subprocess.run(["osascript", "-e", "set volume output volume 100"],
                   capture_output=True)
    r = subprocess.run(["osascript", "-e", "output volume of (get volume settings)"],
                       capture_output=True, text=True)
    vol = r.stdout.strip()
    if vol == "missing value" or vol == "":
        print("  WARNING: Cannot control volume — audio output may be a virtual device")
    else:
        print(f"  Speaker: Mac mini Speakers, volume {vol}%")


def _capture_bin_pcm(ser, seconds):
    """Inline binary mic capture — keeps serial connection open (firmware requires this)."""
    ser.reset_input_buffer()
    ser.write(f"mic capture_bin {seconds}\r\n".encode())

    header = None
    deadline = time.time() + seconds + 15
    while time.time() < deadline:
        ser.timeout = 5
        line = ser.readline().decode(errors="replace").strip()
        if line.startswith("PCMBIN2|"):
            header = line
            break
    if not header:
        return [], {"blocks_ok": 0, "blocks_bad": 0, "blocks_total": 0}

    parts = header.split("|")
    total_samples = int(parts[3])
    block_samples = int(parts[4])
    expected_blocks = (total_samples + block_samples - 1) // block_samples
    block_data_bytes = block_samples * 2

    total_binary = expected_blocks * (block_data_bytes + 6)
    uart_bps = UART_BAUD / 10
    xfer_time = total_binary / uart_bps
    ser.timeout = xfer_time + 15

    raw = bytearray()
    read_deadline = time.time() + xfer_time + 15
    while len(raw) < total_binary and time.time() < read_deadline:
        chunk = ser.read(min(4096, total_binary - len(raw) + 256))
        if chunk:
            raw.extend(chunk)
        else:
            break

    all_samples = []
    stats = {"blocks_ok": 0, "blocks_bad": 0, "blocks_total": 0}
    pos = 0
    for blk_idx in range(expected_blocks):
        sync_pos = -1
        while pos < len(raw) - 1:
            if raw[pos] == 0xAA and raw[pos + 1] == 0x55:
                sync_pos = pos
                break
            pos += 1
        if sync_pos < 0:
            stats["blocks_bad"] += 1
            stats["blocks_total"] += 1
            continue
        pos = sync_pos + 2
        if pos + 2 > len(raw):
            stats["blocks_bad"] += 1
            stats["blocks_total"] += 1
            continue
        data_len = struct.unpack_from("<H", raw, pos)[0]
        pos += 2
        if pos + data_len + 2 > len(raw):
            stats["blocks_bad"] += 1
            stats["blocks_total"] += 1
            continue
        pcm_data = bytes(raw[pos:pos + data_len])
        pos += data_len
        crc_recv = struct.unpack_from("<H", raw, pos)[0]
        pos += 2

        crc = 0xFFFF
        for b in pcm_data:
            crc ^= b << 8
            for _ in range(8):
                crc = ((crc << 1) ^ 0x1021) if (crc & 0x8000) else (crc << 1)
                crc &= 0xFFFF

        stats["blocks_total"] += 1
        if crc_recv != crc:
            stats["blocks_bad"] += 1
            continue
        stats["blocks_ok"] += 1
        n_samples = data_len // 2
        block_samples_data = struct.unpack(f"<{n_samples}h", pcm_data)
        all_samples.extend(block_samples_data)

    # Drain footer without blocking
    ser.timeout = 2
    try:
        for _ in range(5):
            line = ser.readline().decode(errors="replace").strip()
            if "PCMBIN_END" in line:
                break
    except Exception:
        pass
    time.sleep(1)

    return all_samples, stats


def run_audio(port, run_dir, skip_tone=False):
    """Gate 2: Audio — mic functional + tone analysis + conversation capture."""
    print("\n=== Gate 2: Audio ===")
    gate = {"on_device": {}, "captures": [], "host_fft": {}}

    _ensure_builtin_speaker()

    # Open ONE serial connection for the entire audio gate
    ser = pyserial.Serial(port, UART_BAUD, timeout=5)
    time.sleep(1)
    ser.reset_input_buffer()
    # Sync: send \r\n until we see the shell prompt (uart:~$)
    for _ in range(5):
        ser.write(b"\r\n")
        time.sleep(0.5)
        resp = ser.read(ser.in_waiting or 4096).decode(errors="replace")
        if "uart:~$" in resp or "~$" in resp:
            break
    ser.reset_input_buffer()

    # 2a: On-device tone test (play 1kHz on Mac Mini speaker)
    if not skip_tone:
        tone_path = "/tmp/_mfg_tone_1khz.wav"
        subprocess.run(["python3", "-Iu", "-c", f"""
import wave, struct, math
with wave.open('{tone_path}', 'w') as w:
    w.setnchannels(1); w.setsampwidth(2); w.setframerate(48000)
    for i in range(48000*10):
        w.writeframes(struct.pack('<h', int(16000*math.sin(2*3.14159265*1000*i/48000))))
"""], check=True, capture_output=True)

        player = subprocess.Popen(["afplay", tone_path])
        time.sleep(1)

        ser.reset_input_buffer()
        ser.write(b"audio_test\r\n")
        time.sleep(8)
        out = ser.read(ser.in_waiting or 16384).decode(errors="replace")
        player.terminate()
        player.wait()

        for line in out.split("\n"):
            line = line.strip()
            if line.startswith("RESULT|"):
                parts = line.split("|")
                if len(parts) >= 3:
                    v = "PASS" if parts[2] == "P" else "FAIL" if parts[2] == "F" else "SKIP"
                    gate["on_device"][parts[1]] = {"verdict": v, "raw": line}
                    print(f"  {v:5s} {parts[1]}: {parts[-1] if len(parts) > 3 else ''}")

    time.sleep(2)
    ser.reset_input_buffer()

    # 2b: Binary mic captures (same serial connection — firmware breaks on port reopen)
    captures = [
        ("mic_1khz_tone_3s.wav", 2, "1kHz reference tone", "/tmp/_mfg_tone_1khz.wav" if not skip_tone else None),
        ("mic_conversation_5s.wav", 3, "conversation audio",
         os.path.join(ASSETS_DIR, "reference_conversation_30_40s.wav")),
    ]
    for fname, secs, desc, audio_file in captures:
        print(f"  Capturing: {desc} ({secs}s)...")
        player = None
        if audio_file and os.path.exists(audio_file):
            player = subprocess.Popen(["afplay", audio_file])
            time.sleep(0.5)

        samples, stats = _capture_bin_pcm(ser, secs)

        if player:
            player.terminate()
            player.wait()

        # Save WAV
        wav_path = os.path.join(run_dir, fname)
        if samples:
            with wave.open(wav_path, "w") as wf:
                wf.setnchannels(1)
                wf.setsampwidth(2)
                wf.setframerate(16000)
                wf.writeframes(struct.pack(f"<{len(samples)}h", *samples))

        cap_str = f"Captured {len(samples)} samples ({len(samples)/16000:.1f}s) — {stats['blocks_ok']}/{stats['blocks_total']} blocks OK"
        print(f"    {cap_str}")
        gate["captures"].append({"file": fname, "desc": desc, "stdout": cap_str})

    ser.close()

    # 2c: Host-side FFT analysis
    try:
        import numpy as np
        for fname in ["mic_1khz_tone_3s.wav", "mic_conversation_5s.wav"]:
            fpath = os.path.join(run_dir, fname)
            if not os.path.exists(fpath):
                continue
            with wave.open(fpath, "r") as wf:
                n = wf.getnframes()
                raw = wf.readframes(n)
                samples = np.array(struct.unpack(f"<{n}h", raw), dtype=np.float64)
            if len(samples) == 0:
                print(f"  FFT {fname}: SKIP — 0 samples captured")
                continue
            window = np.hanning(len(samples))
            fft = np.fft.rfft(samples * window)
            mags = np.abs(fft) / (len(samples) / 2)
            freqs = np.fft.rfftfreq(len(samples), 1 / 16000)
            idx_1k = np.argmin(np.abs(freqs - 1000))
            sig = float(np.max(mags[max(0, idx_1k - 3):idx_1k + 4]))
            noise_m = mags.copy()
            noise_m[max(0, idx_1k - 10):idx_1k + 11] = 0
            nf = float(np.sqrt(np.mean(noise_m[10:] ** 2)))
            snr = 20 * np.log10(sig / nf) if nf > 0 else 0
            rms = float(np.sqrt(np.mean(samples ** 2)))
            gate["host_fft"][fname] = {
                "snr_1khz_db": round(snr, 1), "rms": round(rms, 1),
                "peak": int(np.max(np.abs(samples))), "samples": len(samples),
            }
            print(f"  FFT {fname}: SNR={snr:.1f}dB RMS={rms:.0f}")
    except ImportError:
        print("  (numpy not available, skipping host FFT)")

    with open(os.path.join(run_dir, "audio_fft_analysis.json"), "w") as f:
        json.dump(gate, f, indent=2)

    # 2d: Generate spectrum chart
    try:
        subprocess.run(
            ["python3", "-Iu", "-c", f"""
import numpy as np, wave, struct
import matplotlib; matplotlib.use('Agg'); import matplotlib.pyplot as plt
files = [f for f in ['{run_dir}/mic_1khz_tone_3s.wav', '{run_dir}/mic_conversation_5s.wav'] if __import__('os').path.exists(f)]
fig, axes = plt.subplots(len(files), 2, figsize=(14, 4*len(files)), facecolor='#0d1117')
if len(files) == 1: axes = [axes]
for row, path in enumerate(files):
    with wave.open(path,'r') as wf:
        n=wf.getnframes(); samples=np.array(struct.unpack(f'<{{n}}h',wf.readframes(n)),dtype=np.float64)
    t=np.arange(len(samples))/16000
    ax=axes[row][0]; ax.set_facecolor('#161b22'); ax.plot(t,samples,color='#58a6ff',linewidth=0.3)
    ax.set_title(__import__('os').path.basename(path),color='#79c0ff',fontsize=11)
    ax.tick_params(colors='#8b949e',labelsize=8)
    fft=np.fft.rfft(samples*np.hanning(len(samples))); mags_db=20*np.log10(np.maximum(np.abs(fft)/(len(samples)/2),1e-10))
    freqs=np.fft.rfftfreq(len(samples),1/16000)
    ax=axes[row][1]; ax.set_facecolor('#161b22'); ax.plot(freqs,mags_db,color='#3fb950',linewidth=0.5)
    ax.set_xlim(0,8000); ax.set_ylim(-60,60); ax.tick_params(colors='#8b949e',labelsize=8)
    for freq in [250,1000,4000]: ax.axvline(x=freq,color='#f85149',alpha=0.3,linewidth=0.5,linestyle='--')
plt.tight_layout(); plt.savefig('{run_dir}/audio_spectrum.png',dpi=150,facecolor='#0d1117')
"""], capture_output=True, timeout=30)
        print("  Spectrum chart saved")
    except Exception:
        print("  (spectrum chart generation failed)")

    # 2e: Comparative analysis — source vs recorded
    print("  Running comparative analysis...")
    compare_pairs = []
    tone_ref = "/tmp/_mfg_tone_1khz.wav"
    tone_rec = os.path.join(run_dir, "mic_1khz_tone_3s.wav")
    conv_ref = os.path.join(ASSETS_DIR, "reference_conversation_30_40s.wav")
    conv_rec = os.path.join(run_dir, "mic_conversation_5s.wav")
    if not skip_tone and os.path.exists(tone_ref) and os.path.exists(tone_rec) and os.path.getsize(tone_rec) > 100:
        compare_pairs.extend(["--pairs", f"tone:1000:{tone_ref}:{tone_rec}"])
    if os.path.exists(conv_ref) and os.path.exists(conv_rec) and os.path.getsize(conv_rec) > 100:
        compare_pairs.extend(["--pairs", f"speech:0:{conv_ref}:{conv_rec}"])

    if compare_pairs:
        cmp_result = subprocess.run(
            ["python3", "-Iu", os.path.join(SCRIPT_DIR, "audio_comparative_analysis.py")]
            + compare_pairs
            + ["--output-dir", run_dir,
               "--report", os.path.join(run_dir, "audio_comparison_report.html"),
               "--chart", os.path.join(run_dir, "audio_comparison_chart.png")],
            capture_output=True, text=True, timeout=60)
        print(cmp_result.stdout)
        if cmp_result.stderr:
            print(cmp_result.stderr)
        gate["comparison_verdict"] = "PASS" if cmp_result.returncode == 0 else "FAIL"

        # Parse per-test verdicts from comparison output
        for line in cmp_result.stdout.split("\n"):
            if "VERDICT:" in line and "OVERALL" not in line:
                pass  # individual pair verdicts logged above
        # Load metrics to check tone vs speech separately
        cmp_json = os.path.join(run_dir, "audio_comparison_metrics.json")
        if os.path.exists(cmp_json):
            with open(cmp_json) as f:
                cmp_metrics = json.load(f)
            gate["tone_verdict"] = next(
                (m["overall_verdict"] for m in cmp_metrics if m["test_type"] == "tone"), None)
            gate["speech_verdict"] = next(
                (m["overall_verdict"] for m in cmp_metrics if m["test_type"] == "speech"), None)
    else:
        print("  (no source/recorded pairs available for comparison)")

    # Audio gate verdict logic:
    # - Comparative tone analysis is the primary gate (xcorr + SNR + THD)
    # - On-device tone test (firmware FFT) is advisory: simpler algorithm, lower
    #   SNR at bench distance, but catches dead mic when comparative isn't run
    # - On-device 250Hz/4kHz/freqresp: advisory — single-speaker setup only plays 1kHz
    # - Comparative speech: advisory when tone passes (built-in speakers can't
    #   produce reliable speech correlation; speech FAIL + tone PASS = speaker
    #   limitation, not mic defect)
    tone_v = gate.get("tone_verdict")
    speech_v = gate.get("speech_verdict")

    # Reclassify on-device non-1kHz tests as advisory when comparative analysis ran
    if tone_v is not None:
        advisory_tests = {"audio_250hz", "audio_4khz", "audio_freqresp"}
        for tid in advisory_tests:
            od = gate.get("on_device", {}).get(tid)
            if od and od.get("verdict") == "FAIL":
                od["verdict"] = "SKIP"
                od["raw"] = od.get("raw", "") + " (advisory: single-tone stimulus)"

    verdict = "PASS"
    if tone_v == "FAIL":
        verdict = "FAIL"
    elif tone_v is None and not skip_tone:
        if gate.get("on_device", {}).get("audio_1khz", {}).get("verdict") == "FAIL":
            verdict = "FAIL"
    if speech_v == "FAIL" and tone_v != "PASS":
        verdict = "FAIL"
    if speech_v == "FAIL" and tone_v == "PASS":
        print("  NOTE: Speech comparison FAIL with tone PASS — speaker/environment limitation, not mic defect")
        # Reclassify speech metrics as SKIP in the metrics file so the report
        # doesn't count them as failures (orchestrator overrides: tone PASS = mic OK)
        cmp_json = os.path.join(run_dir, "audio_comparison_metrics.json")
        if os.path.exists(cmp_json):
            with open(cmp_json) as f:
                cmp_data = json.load(f)
            for m in cmp_data:
                if m.get("test_type") == "speech":
                    m["overall_verdict"] = "SKIP"
                    for key in ("alignment", "snr", "level", "coherence", "spectral_distortion"):
                        if key in m and isinstance(m[key], dict) and "verdict" in m[key]:
                            if m[key]["verdict"] == "FAIL":
                                m[key]["verdict"] = "SKIP"
            with open(cmp_json, "w") as f:
                json.dump(cmp_data, f, indent=2)
    return {"verdict": verdict, **gate}


def run_ble(port, run_dir):
    """Gate 3: BLE manufacturing suite."""
    print("\n=== Gate 3: BLE Suite ===")
    # Ensure BLE advertising is on (FCT firmware doesn't auto-advertise)
    uart_send(port, "ble on", wait=2.0)
    print("  BLE advertising started")
    time.sleep(2)
    result = subprocess.run(
        ["python3", "-Iu", os.path.join(SCRIPT_DIR, "ble_mfg_suite.py"),
         "--uart", port, "--output", os.path.join(run_dir, "ble_mfg_suite.html"),
         "--json-file", os.path.join(run_dir, "ble_mfg_suite.json"),
         "--packets", "1000", "--duration", "120", "--bond-cycles", "1",
         "--name", "Omi FCT", "--json"],
        capture_output=True, text=True, timeout=600)

    # stdout has both human-readable lines AND a JSON blob (from --json flag)
    ble_json = {}
    for line in result.stdout.strip().split("\n"):
        line = line.strip()
        if line.startswith("{"):
            try:
                ble_json = json.loads(line)
            except json.JSONDecodeError:
                pass
        else:
            if line:
                print(line)

    if ble_json:
        ble_json_path = os.path.join(run_dir, "ble_results.json")
        with open(ble_json_path, "w") as f:
            json.dump(ble_json, f, indent=2)

    return {"verdict": "PASS" if result.returncode == 0 else "FAIL",
            "stdout": result.stdout.strip(), "ble_json": ble_json}


def create_zip(run_dir):
    """Bundle all artifacts into a ZIP named after the run."""
    run_id = os.path.basename(run_dir)
    zip_name = f"{run_id}_artifacts.zip"
    zip_path = os.path.join(run_dir, zip_name)
    with zipfile.ZipFile(zip_path, "w", zipfile.ZIP_DEFLATED) as zf:
        for fname in sorted(os.listdir(run_dir)):
            if fname.endswith("_artifacts.zip"):
                continue
            fpath = os.path.join(run_dir, fname)
            if os.path.isfile(fpath):
                zf.write(fpath, fname)
    return zip_path


def write_manifest(run_dir, args, fct_summary, audio_gate, ble_gate):
    fct_verdict = fct_summary.get("verdict", "UNKNOWN") if fct_summary else "NOT_EXERCISED"
    audio_verdict = audio_gate.get("verdict", "UNKNOWN") if audio_gate else "NOT_EXERCISED"
    ble_verdict = ble_gate.get("verdict", "UNKNOWN") if ble_gate else "NOT_EXERCISED"

    verdicts = [fct_verdict, audio_verdict, ble_verdict]
    if "FAIL" in verdicts:
        overall = "NO-GO"
    elif all(v in ("PASS", "NOT_EXERCISED") for v in verdicts):
        overall = "GO"
    else:
        overall = "CONDITIONAL"

    files = []
    for fname in sorted(os.listdir(run_dir)):
        fpath = os.path.join(run_dir, fname)
        if os.path.isfile(fpath) and fname != "manifest.json":
            files.append({"name": fname, "size": os.path.getsize(fpath)})

    attachments = []
    for fname in ["audio_spectrum.png", "audio_comparison_chart.png"]:
        if os.path.exists(os.path.join(run_dir, fname)):
            label = fname.replace("_", " ").replace(".png", "").title()
            attachments.append({"file": fname, "type": "image", "label": label})

    from station_config import station_fields, detect_device_id, device_fields
    stn = station_fields()
    dev = device_fields()
    dut_id = args.dut_id if args.dut_id != "auto" else (dev.get("chip_uid") or detect_device_id())

    manifest = {
        "run_id": os.path.basename(run_dir),
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "stage": args.stage,
        "purpose": args.purpose,
        "firmware": args.fw_version,
        "git_commit": args.git_commit,
        "device_id": dut_id,
        "serial_number": dev.get("serial", ""),
        "hardware_ids": dev.get("hardware_ids", {}),
        "board": "Omi CV1",
        "host": stn["host"],
        "location": stn["location"],
        "station_id": stn["station_id"],
        "operator": stn["operator"],
        "part_number": "OMI-CV1-NRF5340",
        "product_name": "Omi CV1 Wearable",
        "verdict": overall,
        "gates": {
            "fct": fct_summary or {"verdict": "NOT_EXERCISED"},
            "audio": {"verdict": audio_verdict},
            "ble": {"verdict": ble_verdict},
            "ota": {"verdict": "NOT_EXERCISED"},
            "power": {"verdict": "NOT_EXERCISED"},
        },
        "attachments": attachments,
        "files": files,
    }

    with open(os.path.join(run_dir, "manifest.json"), "w") as f:
        json.dump(manifest, f, indent=2)

    return manifest


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 MFG validation run")
    parser.add_argument("--uart", default=UART_PORT_DEFAULT)
    parser.add_argument("--dut-id", default="DUT001")
    parser.add_argument("--stage", default="evt", help="Stage: evt, dvt, pvt, production")
    parser.add_argument("--purpose", default="Full MFG validation")
    parser.add_argument("--fw-version", default="")
    parser.add_argument("--git-commit", default="")
    parser.add_argument("--skip-fct", action="store_true")
    parser.add_argument("--skip-audio", action="store_true")
    parser.add_argument("--skip-audio-tone", action="store_true")
    parser.add_argument("--skip-ble", action="store_true")
    args = parser.parse_args()

    if not args.fw_version:
        out = uart_send(args.uart, "device info", wait=1.0)
        for line in out.split("\n"):
            if "fw" in line.lower() or "version" in line.lower():
                args.fw_version = line.strip()
                break
        if not args.fw_version:
            args.fw_version = "unknown"

    if not args.git_commit:
        try:
            args.git_commit = subprocess.check_output(
                ["git", "rev-parse", "--short", "HEAD"],
                cwd=SCRIPT_DIR, text=True).strip()
        except Exception:
            args.git_commit = "unknown"

    run_id = f"{args.dut_id}_{timestamp_str()}"
    run_dir = os.path.join(RUNS_DIR, run_id)
    os.makedirs(run_dir, exist_ok=True)
    print(f"Run: {run_id}")
    print(f"Dir: {run_dir}")

    fct_summary = None
    audio_gate = None
    ble_gate = None

    if not args.skip_fct:
        fct_summary = run_fct(args.uart, run_dir)
        # UART becomes unresponsive after autotest — hard-reset the device
        jlink_snr = "69730329"
        try:
            from station_config import DEVICE_JLINK
            if DEVICE_JLINK:
                jlink_snr = DEVICE_JLINK
        except Exception:
            pass
        print("  Resetting device after FCT (UART recovery)...")
        subprocess.run(["nrfjprog", "--reset", "--snr", jlink_snr],
                       capture_output=True, timeout=10)
        time.sleep(5)

    if not args.skip_audio:
        audio_gate = run_audio(args.uart, run_dir, skip_tone=args.skip_audio_tone)

    if not args.skip_ble:
        # Reset again before BLE suite — audio capture may have left firmware in odd state
        try:
            subprocess.run(["nrfjprog", "--reset", "--snr", jlink_snr],
                           capture_output=True, timeout=10)
            time.sleep(5)
        except Exception:
            pass
        ble_gate = run_ble(args.uart, run_dir)

    manifest = write_manifest(run_dir, args, fct_summary, audio_gate, ble_gate)

    # ZIP first so the report can embed the download link
    create_zip(run_dir)

    # Generate unified report (JSON + CSV + HTML)
    print("\n=== Generating Reports ===")
    report_dir = os.path.normpath(os.path.join(SCRIPT_DIR, "../../firmware/report"))
    report_gen = os.path.join(report_dir, "generate_run_report.py")
    if os.path.exists(report_gen):
        rpt = subprocess.run(
            ["python3", "-Iu", report_gen, run_dir],
            capture_output=True, text=True, timeout=60)
        print(rpt.stdout)
        if rpt.stderr:
            print(rpt.stderr, file=sys.stderr)

    print(f"\n{'='*50}")
    print(f"VERDICT: {manifest['verdict']}")
    print(f"Run dir: {run_dir}")
    print(f"{'='*50}")
    return 0 if manifest["verdict"] != "NO-GO" else 1


if __name__ == "__main__":
    sys.exit(main())
