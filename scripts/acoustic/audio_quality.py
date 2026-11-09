#!/usr/bin/env python3
"""
Audio quality test for Omi CV1 manufacturing line.

Host-side script that:
1. Plays a reference tone through the test fixture speaker
2. Sends 'mic capture' to the DUT via UART to get raw PCM samples
3. Analyzes: sensitivity (RMS at 1kHz), SNR, THD, frequency response

Requires: pyserial, numpy, sounddevice (optional, for speaker playback)

Usage:
    # On-device SNR (no external speaker needed — uses ambient + Goertzel):
    python3 audio_quality.py --port /dev/cu.usbmodem0000697303291 --mode ondevice

    # Full audio quality (needs reference speaker):
    python3 audio_quality.py --port /dev/cu.usbmodem0000697303291 --mode full --freq 1000

    # Raw PCM capture only (save to WAV for offline analysis):
    python3 audio_quality.py --port /dev/cu.usbmodem0000697303291 --mode capture --output /tmp/capture.wav
"""

import argparse
import sys
import time
import struct
import json

try:
    import serial
except ImportError:
    print("ERROR: pip install pyserial", file=sys.stderr)
    sys.exit(1)

try:
    import numpy as np
except ImportError:
    np = None

SAMPLE_RATE = 16000
SAMPLE_BITS = 16
BAUD_RATE = 230400
UART_TIMEOUT = 5


def open_port(port, baud=BAUD_RATE):
    ser = serial.Serial(port, baud, timeout=UART_TIMEOUT)
    ser.reset_input_buffer()
    time.sleep(0.1)
    return ser


def send_command(ser, cmd):
    ser.write((cmd + "\r\n").encode())
    ser.flush()


def capture_raw_pcm(ser, seconds=1):
    """Send 'mic capture <seconds>' and collect raw PCM samples from UART (text mode)."""
    send_command(ser, f"mic capture {seconds}")

    samples = []
    started = False
    deadline = time.time() + seconds + UART_TIMEOUT

    while time.time() < deadline:
        line = ser.readline().decode(errors="replace").strip()
        if not line:
            continue

        if line == "S":
            started = True
            continue
        if line == "E":
            break

        if started:
            try:
                samples.append(int(line))
            except ValueError:
                pass

    return samples


def _crc16_ccitt(data):
    """CRC-16/CCITT (poly 0x1021, init 0xFFFF) — matches firmware."""
    crc = 0xFFFF
    for b in data:
        crc ^= b << 8
        for _ in range(8):
            crc = ((crc << 1) ^ 0x1021) if (crc & 0x8000) else (crc << 1)
            crc &= 0xFFFF
    return crc


def capture_bin_pcm(ser, seconds=1):
    """Send 'mic capture_bin <seconds>' and collect PCM via framed binary protocol.

    Protocol (PCMBIN2): header line, then per block:
      SYNC (0xAA 0x55) | LEN (LE16, byte count) | DATA (PCM LE16) | CRC16 (LE)
    Footer line: PCMBIN_END|<total_sent>
    """
    ser.reset_input_buffer()
    send_command(ser, f"mic capture_bin {seconds}")

    header = None
    deadline = time.time() + seconds + UART_TIMEOUT + 5
    while time.time() < deadline:
        line = ser.readline().decode(errors="replace").strip()
        if line.startswith("PCMBIN2|"):
            parts = line.split("|")
            header = {
                "rate": int(parts[1]),
                "bits": int(parts[2]),
                "total_samples": int(parts[3]),
                "block_samples": int(parts[4]),
            }
            break
    if not header:
        print("ERROR: no PCMBIN2 header received", file=sys.stderr)
        return [], {"blocks_ok": 0, "blocks_bad": 0, "blocks_total": 0}

    expected_blocks = (header["total_samples"] + header["block_samples"] - 1) // header["block_samples"]
    block_data_bytes = header["block_samples"] * 2

    all_samples = []
    stats = {"blocks_ok": 0, "blocks_bad": 0, "blocks_total": 0}

    # Read all binary data in one shot — total bytes = blocks * (2 sync + 2 len + data + 2 crc)
    total_binary = expected_blocks * (block_data_bytes + 6)
    # UART byte rate at configured baud (8N1 = 10 bits/byte)
    uart_bytes_per_sec = BAUD_RATE / 10
    xfer_time = total_binary / uart_bytes_per_sec
    ser.timeout = xfer_time + UART_TIMEOUT + 10

    raw = bytearray()
    read_deadline = time.time() + xfer_time + UART_TIMEOUT + 10
    while len(raw) < total_binary and time.time() < read_deadline:
        chunk = ser.read(min(4096, total_binary - len(raw) + 256))
        if chunk:
            raw.extend(chunk)
        else:
            break

    # Parse blocks from the raw buffer by scanning for sync markers
    pos = 0
    for blk_idx in range(expected_blocks):
        # Find sync 0xAA 0x55
        sync_pos = -1
        while pos < len(raw) - 1:
            if raw[pos] == 0xAA and raw[pos + 1] == 0x55:
                sync_pos = pos
                break
            pos += 1
        if sync_pos < 0:
            print(f"  block {blk_idx}: sync not found (buf pos {pos}/{len(raw)})", file=sys.stderr)
            stats["blocks_bad"] += 1
            stats["blocks_total"] += 1
            continue

        pos = sync_pos + 2

        # Length
        if pos + 2 > len(raw):
            print(f"  block {blk_idx}: short length", file=sys.stderr)
            stats["blocks_bad"] += 1
            stats["blocks_total"] += 1
            continue
        data_len = struct.unpack_from("<H", raw, pos)[0]
        pos += 2

        # Data + CRC
        if pos + data_len + 2 > len(raw):
            print(f"  block {blk_idx}: short payload ({len(raw) - pos}/{data_len + 2})", file=sys.stderr)
            stats["blocks_bad"] += 1
            stats["blocks_total"] += 1
            continue

        pcm_data = bytes(raw[pos:pos + data_len])
        pos += data_len
        crc_recv = struct.unpack_from("<H", raw, pos)[0]
        pos += 2

        crc_calc = _crc16_ccitt(pcm_data)
        stats["blocks_total"] += 1
        if crc_recv != crc_calc:
            print(f"  block {blk_idx}: CRC mismatch (recv=0x{crc_recv:04X}, calc=0x{crc_calc:04X})", file=sys.stderr)
            stats["blocks_bad"] += 1
            continue

        stats["blocks_ok"] += 1
        n_samples = data_len // 2
        block_samples = struct.unpack(f"<{n_samples}h", pcm_data)
        all_samples.extend(block_samples)

    # Drain the PCMBIN_END footer
    ser.timeout = UART_TIMEOUT
    try:
        end_deadline = time.time() + 2
        while time.time() < end_deadline:
            line = ser.readline().decode(errors="replace").strip()
            if "PCMBIN_END" in line:
                break
    except Exception:
        pass

    return all_samples, stats


def run_ondevice_tone_test(ser, freq=1000):
    """Use firmware's built-in Goertzel SNR test (no external speaker needed)."""
    send_command(ser, f"mic tone {freq}")

    deadline = time.time() + UART_TIMEOUT
    while time.time() < deadline:
        line = ser.readline().decode(errors="replace").strip()
        if not line:
            continue
        if line.startswith("RESULT:mic_tone:"):
            parts = line.split(":")
            verdict = parts[2]
            detail = parts[3] if len(parts) > 3 else ""
            return {"test": "mic_tone", "verdict": verdict, "detail": detail,
                    "freq": freq}

    return {"test": "mic_tone", "verdict": "FAIL", "detail": "timeout",
            "freq": freq}


def analyze_pcm(samples, freq=1000):
    """Analyze raw PCM samples: RMS, SNR at target frequency, THD."""
    if np is None:
        print("ERROR: pip install numpy (required for PCM analysis)", file=sys.stderr)
        return None

    data = np.array(samples, dtype=np.float64)
    n = len(data)
    if n < 100:
        return {"error": f"too few samples ({n})"}

    rms = np.sqrt(np.mean(data ** 2))

    fft = np.fft.rfft(data)
    magnitudes = np.abs(fft) / (n / 2)

    freq_resolution = SAMPLE_RATE / n
    target_bin = int(round(freq / freq_resolution))

    signal_mag = magnitudes[target_bin] if target_bin < len(magnitudes) else 0
    signal_power = signal_mag ** 2

    noise_power = np.sum(magnitudes ** 2) - signal_power
    if noise_power <= 0:
        noise_power = 1e-10

    snr_db = 10 * np.log10(signal_power / noise_power)

    harmonics_power = 0
    for h in range(2, 6):
        h_bin = target_bin * h
        if h_bin < len(magnitudes):
            harmonics_power += magnitudes[h_bin] ** 2
    thd_pct = 100 * np.sqrt(harmonics_power / signal_power) if signal_power > 0 else 0

    return {
        "rms": float(rms),
        "signal_magnitude": float(signal_mag),
        "snr_db": float(snr_db),
        "thd_pct": float(thd_pct),
        "num_samples": n,
        "freq_resolution_hz": float(freq_resolution),
        "target_freq": freq,
    }


def save_wav(samples, path):
    """Save raw PCM samples as a WAV file."""
    n = len(samples)
    data = struct.pack(f"<{n}h", *[max(-32768, min(32767, s)) for s in samples])

    with open(path, "wb") as f:
        f.write(b"RIFF")
        f.write(struct.pack("<I", 36 + len(data)))
        f.write(b"WAVE")
        f.write(b"fmt ")
        f.write(struct.pack("<IHHIIHH", 16, 1, 1, SAMPLE_RATE,
                            SAMPLE_RATE * 2, 2, SAMPLE_BITS))
        f.write(b"data")
        f.write(struct.pack("<I", len(data)))
        f.write(data)

    print(f"Saved {n} samples to {path}")


def run_noisefloor(ser):
    """Check ambient noise floor via firmware's mic noisefloor command."""
    send_command(ser, "mic noisefloor")

    deadline = time.time() + UART_TIMEOUT
    while time.time() < deadline:
        line = ser.readline().decode(errors="replace").strip()
        if not line:
            continue
        if line.startswith("RESULT:noisefloor:"):
            parts = line.split(":")
            verdict = parts[2]
            detail = parts[3] if len(parts) > 3 else ""
            return {"test": "noisefloor", "verdict": verdict, "detail": detail}

    return {"test": "noisefloor", "verdict": "FAIL", "detail": "timeout"}


def run_ondevice_audio_test(ser):
    """Run the firmware's multi-frequency audio_test command."""
    send_command(ser, "audio_test")

    results = []
    deadline = time.time() + 15
    while time.time() < deadline:
        line = ser.readline().decode(errors="replace").strip()
        if not line:
            continue
        if line.startswith("RESULT|"):
            parts = line.split("|")
            results.append({
                "test_id": parts[1],
                "verdict": parts[2],
                "measured": parts[3],
                "lo": parts[4],
                "hi": parts[5],
                "units": parts[6],
                "dur_ms": parts[7],
                "detail": parts[8] if len(parts) > 8 else "",
            })
        if "AUDIO_TEST_END" in line:
            break

    return results


def analyze_multi_freq(samples):
    """Analyze PCM at 250Hz, 1kHz, 4kHz — host-side FFT equivalent of on-device Goertzel."""
    if np is None:
        print("ERROR: pip install numpy", file=sys.stderr)
        return None

    data = np.array(samples, dtype=np.float64)
    n = len(data)
    if n < 100:
        return {"error": f"too few samples ({n})"}

    rms = np.sqrt(np.mean(data ** 2))
    fft = np.fft.rfft(data)
    magnitudes = np.abs(fft) / (n / 2)
    freq_resolution = SAMPLE_RATE / n

    results = {"rms": float(rms), "num_samples": n, "freq_resolution_hz": float(freq_resolution)}

    for freq in [250, 1000, 4000]:
        target_bin = int(round(freq / freq_resolution))
        if target_bin >= len(magnitudes):
            results[f"snr_{freq}hz_db"] = None
            continue

        signal_mag = magnitudes[target_bin]
        signal_power = signal_mag ** 2
        noise_power = np.sum(magnitudes ** 2) - signal_power
        if noise_power <= 0:
            noise_power = 1e-10

        snr_db = 10 * np.log10(signal_power / noise_power)

        harmonics_power = 0
        for h in range(2, 6):
            h_bin = target_bin * h
            if h_bin < len(magnitudes):
                harmonics_power += magnitudes[h_bin] ** 2
        thd_pct = 100 * np.sqrt(harmonics_power / signal_power) if signal_power > 0 else 0

        results[f"mag_{freq}hz"] = float(signal_mag)
        results[f"snr_{freq}hz_db"] = float(snr_db)
        results[f"thd_{freq}hz_pct"] = float(thd_pct)

    # Frequency response relative to 1kHz
    mag_1k = results.get("mag_1000hz", 0)
    if mag_1k and mag_1k > 0:
        for freq in [250, 4000]:
            mag = results.get(f"mag_{freq}hz", 0)
            if mag and mag > 0:
                results[f"freqresp_{freq}hz_db"] = float(20 * np.log10(mag / mag_1k))

    # Sensitivity estimate: RMS in dBFS (relative to 16-bit full scale)
    if rms > 0:
        results["sensitivity_dbfs"] = float(20 * np.log10(rms / 32768))

    return results


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 audio quality test")
    parser.add_argument("--port", required=True, help="UART port")
    parser.add_argument("--mode",
                        choices=["ondevice", "noisefloor", "capture", "full", "multifreq"],
                        default="ondevice",
                        help="ondevice=on-device multi-freq, noisefloor=ambient check, "
                             "capture=raw PCM dump, full=host FFT at one freq, "
                             "multifreq=host FFT at 250/1k/4k Hz")
    parser.add_argument("--freq", type=int, default=1000, help="Target frequency (Hz)")
    parser.add_argument("--seconds", type=int, default=1, help="Capture duration")
    parser.add_argument("--output", help="WAV output path (capture/full/multifreq mode)")
    parser.add_argument("--json", action="store_true", help="JSON output")
    parser.add_argument("--binary", action="store_true",
                        help="Use framed binary transfer (PCMBIN2) instead of text")
    args = parser.parse_args()

    ser = open_port(args.port)

    if args.mode == "noisefloor":
        result = run_noisefloor(ser)
        if args.json:
            print(json.dumps(result, indent=2))
        else:
            print(f"Noise floor: {result['verdict']} — {result['detail']}")

    elif args.mode == "ondevice":
        results = run_ondevice_audio_test(ser)
        if args.json:
            print(json.dumps(results, indent=2))
        else:
            for r in results:
                v = r['verdict']
                symbol = "PASS" if v == "P" else "FAIL" if v == "F" else "SKIP"
                print(f"  {r['test_id']}: {symbol} | {r['measured']} {r['units']} | {r['detail']}")

    elif args.mode == "capture":
        if args.binary:
            samples, stats = capture_bin_pcm(ser, args.seconds)
            print(f"Captured {len(samples)} samples ({len(samples)/SAMPLE_RATE:.1f}s) "
                  f"— {stats['blocks_ok']}/{stats['blocks_total']} blocks OK")
        else:
            samples = capture_raw_pcm(ser, args.seconds)
            print(f"Captured {len(samples)} samples ({len(samples)/SAMPLE_RATE:.1f}s)")
        if args.output:
            save_wav(samples, args.output)

    elif args.mode == "full":
        print(f"Capturing {args.seconds}s of audio...")
        if args.binary:
            samples, stats = capture_bin_pcm(ser, args.seconds)
            print(f"Captured {len(samples)} samples "
                  f"— {stats['blocks_ok']}/{stats['blocks_total']} blocks OK")
        else:
            samples = capture_raw_pcm(ser, args.seconds)
            print(f"Captured {len(samples)} samples")

        if args.output:
            save_wav(samples, args.output)

        result = analyze_pcm(samples, args.freq)
        if result:
            if args.json:
                print(json.dumps(result, indent=2))
            else:
                print(f"\nAudio Quality @ {args.freq}Hz:")
                print(f"  RMS:          {result['rms']:.1f}")
                print(f"  Signal mag:   {result['signal_magnitude']:.1f}")
                print(f"  SNR:          {result['snr_db']:.1f} dB")
                print(f"  THD:          {result['thd_pct']:.2f}%")
                print(f"  Samples:      {result['num_samples']}")
                snr_pass = result["snr_db"] >= 15
                print(f"\n  Verdict: {'PASS' if snr_pass else 'FAIL'} (SNR >= 15 dB required)")

    elif args.mode == "multifreq":
        print(f"Capturing {args.seconds}s of audio for multi-frequency analysis...")
        if args.binary:
            samples, stats = capture_bin_pcm(ser, args.seconds)
            print(f"Captured {len(samples)} samples "
                  f"— {stats['blocks_ok']}/{stats['blocks_total']} blocks OK")
        else:
            samples = capture_raw_pcm(ser, args.seconds)
            print(f"Captured {len(samples)} samples")

        if args.output:
            save_wav(samples, args.output)

        result = analyze_multi_freq(samples)
        if result:
            if args.json:
                print(json.dumps(result, indent=2))
            else:
                print(f"\nMulti-Frequency Audio Quality:")
                print(f"  RMS:              {result['rms']:.1f}")
                print(f"  Sensitivity:      {result.get('sensitivity_dbfs', 0):.1f} dBFS")
                for freq in [250, 1000, 4000]:
                    snr = result.get(f"snr_{freq}hz_db")
                    thd = result.get(f"thd_{freq}hz_pct")
                    resp = result.get(f"freqresp_{freq}hz_db")
                    mag = result.get(f"mag_{freq}hz")
                    print(f"  {freq:>5}Hz: mag={mag:.0f}  SNR={snr:.1f}dB  THD={thd:.2f}%"
                          + (f"  resp={resp:+.1f}dB" if resp is not None else ""))

                worst_snr = min(result.get(f"snr_{f}hz_db", 99) for f in [250, 1000, 4000]
                                if result.get(f"snr_{f}hz_db") is not None)
                print(f"\n  Verdict: {'PASS' if worst_snr >= 15 else 'FAIL'}"
                      f" (worst SNR={worst_snr:.1f}dB, >=15dB required)")

    ser.close()


if __name__ == "__main__":
    main()
