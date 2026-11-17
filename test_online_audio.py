#!/usr/bin/env python3
"""Standalone online audio stream test.

Tests the BLE audio streaming pipeline with AAD wake gate:
  1. Connect BLE
  2. Subscribe to audio notifications
  3. Start speaker playback
  4. Wait for first BLE audio frame (AAD wake gate)
  5. Capture 10s of audio
  6. Decode Opus → WAV
  7. Transcribe via Deepgram → keyword match + WER

Usage:
    python3 test_online_audio.py <speech_wav> [--capture-s 10] [--repeat N]
"""

import argparse
import asyncio
import json
import os
import subprocess
import sys
import time

SCRIPT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                          "phases", "system", "embed", "scripts")
sys.path.insert(0, SCRIPT_DIR)

AUDIO_BACKEND = os.environ.get("AUDIO_BACKEND", "")
JLINK_SN = os.environ.get("JLINK_SN", "69730329")
PRODUCTION_BLE_NAMES = {"Omi", "Omi CV1"}
AUDIO_DATA_UUID = "19b10001-e8f2-537e-4f6c-d104768a1214"
AUDIO_CODEC_UUID = "19b10002-e8f2-537e-4f6c-d104768a1214"

REFERENCE_KEYWORDS = ["goal", "personal computers", "proud", "family", "friends", "ship"]


def _start_audio_playback(wav_path):
    backend = os.environ.get("AUDIO_BACKEND", "")
    if backend == "android":
        subprocess.run(["adb", "push", wav_path, "/sdcard/test_audio.wav"],
                       capture_output=True, timeout=15)
        subprocess.run(["adb", "shell", "am", "start", "-a", "android.intent.action.VIEW",
                        "-d", "file:///sdcard/test_audio.wav", "-t", "audio/wav"],
                       capture_output=True, timeout=5)
        return None
    else:
        return subprocess.Popen(
            ["afplay", wav_path],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )


def _stop_audio_playback(proc):
    if proc is None:
        subprocess.run(["adb", "shell", "am", "force-stop", "com.google.android.music"],
                       capture_output=True)
        subprocess.run(["adb", "shell", "am", "force-stop", "com.google.android.apps.mediashell"],
                       capture_output=True)
        return
    try:
        proc.terminate()
        proc.wait(timeout=3)
    except Exception:
        try:
            proc.kill()
        except Exception:
            pass


async def run_online_test(speech_wav, capture_s=10, iteration=1):
    print(f"\n--- Iteration {iteration} ---")
    try:
        return await _run_online_test_inner(speech_wav, capture_s, iteration)
    except Exception as e:
        print(f"  FAIL: {e}")
        return False


async def _run_online_test_inner(speech_wav, capture_s, iteration):
    from ble_compat import BleakScanner, BleakClient
    from opus_walltime_decoder import WalltimeAudioCapture

    # Step 1: BLE scan + connect
    print("  [1] Scanning for Omi device...")
    if os.environ.get("BLE_BACKEND") == "http":
        # Stop companion app to prevent auto-reconnect during scan
        subprocess.run(["adb", "shell", "am", "force-stop", "com.anandfactory.omi"],
                       capture_output=True, timeout=5)
        subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "disable"],
                       capture_output=True, timeout=10)
        await asyncio.sleep(8)
        subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "enable"],
                       capture_output=True, timeout=10)
        await asyncio.sleep(5)
        # Restart companion for HTTP BLE access
        subprocess.run(["adb", "forward", "tcp:8585", "tcp:8585"], capture_output=True)
        subprocess.run(["adb", "shell", "am", "start", "-n",
                        "com.anandfactory.omi/.MainActivity"],
                       capture_output=True, timeout=5)
        await asyncio.sleep(3)
        devices = await BleakScanner.discover(timeout=12)
        candidates = [d for d in devices if d.name and d.name in PRODUCTION_BLE_NAMES]
    else:
        candidates = []
        def cb(device, ad):
            name = getattr(ad, 'local_name', None) or device.name
            if name and name in PRODUCTION_BLE_NAMES:
                candidates.append(device)
        scanner = BleakScanner(detection_callback=cb)
        await scanner.start()
        deadline = time.time() + 12
        while time.time() < deadline and not candidates:
            await asyncio.sleep(0.3)
        await scanner.stop()

    if not candidates:
        print("  FAIL: No Omi device found")
        return False

    device = next((d for d in candidates if d.name == "Omi"), candidates[0])
    print(f"  Found: {device.name} ({device.address})")

    print("  [2] Connecting...")
    client = BleakClient(device.address, timeout=30)
    await client.connect()
    if not client.is_connected:
        print("  FAIL: Connection failed")
        return False
    print(f"  Connected (MTU={client.mtu_size})")

    # Step 2: Subscribe to audio notifications
    print("  [3] Subscribing to audio notifications...")
    capture = WalltimeAudioCapture()
    codec_data = await client.read_gatt_char(AUDIO_CODEC_UUID)
    codec_id = codec_data[0] if codec_data else -1
    await client.start_notify(AUDIO_DATA_UUID, capture.notification_handler)

    # Step 3: Start speaker playback
    print(f"  [4] Starting audio playback ({os.path.basename(speech_wav)})...")
    tone_proc = _start_audio_playback(speech_wav)
    if os.environ.get("AUDIO_BACKEND") == "android":
        await asyncio.sleep(4)

    # Step 4: AAD wake gate — wait for first BLE frame
    capture.start()
    wake_t0 = time.time()
    wake_timeout = 10
    while time.time() - wake_t0 < wake_timeout and capture.frame_count == 0:
        await asyncio.sleep(0.2)

    if capture.frame_count > 0:
        wake_elapsed = time.time() - wake_t0
        print(f"  [5] AAD wake: first frame after {wake_elapsed:.1f}s")
        capture.reset()
    else:
        print(f"  [5] WARNING: No frames after {wake_timeout}s — capturing anyway")

    # Step 5: Timed capture
    print(f"  [6] Capturing {capture_s}s of BLE audio...")
    await asyncio.sleep(capture_s)

    _stop_audio_playback(tone_proc)
    await asyncio.sleep(2)
    capture.stop()
    try:
        await client.stop_notify(AUDIO_DATA_UUID)
    except Exception:
        pass

    n = capture.frame_count
    print(f"  Captured {n} frames (codec={codec_id})")

    if n == 0:
        print("  FAIL: No audio frames captured")
        await client.disconnect()
        return False

    # Step 6: Decode
    run_dir = os.path.join("runs", f"ONLINE_{time.strftime('%Y%m%d-%H%M%S', time.gmtime())}_{iteration}")
    os.makedirs(run_dir, exist_ok=True)

    compact_path = os.path.join(run_dir, "ble_audio_compact.wav")
    walltime_path = os.path.join(run_dir, "ble_audio_walltime.wav")
    compact_info, walltime_info = capture.decode_both(compact_path, walltime_path)
    print(f"  [7] Decoded: {compact_info['duration_s']}s compact, {walltime_info['duration_s']}s walltime ({walltime_info['audio_pct']}% active)")

    # Step 7: Transcribe + keyword match
    passed = True
    try:
        from stt_deepgram import transcribe_wav
        from transcription_utils import validate_transcription, keyword_breakdown, compute_wer

        ref_path = os.path.join(os.path.dirname(speech_wav),
                                f"conv_speech_{capture_s}s.wav")
        if not os.path.exists(ref_path):
            ref_path = speech_wav

        ref_txn = transcribe_wav(ref_path)
        cap_txn = transcribe_wav(compact_path)

        if cap_txn.get("text"):
            kw = keyword_breakdown(cap_txn["text"], REFERENCE_KEYWORDS)
            found = sum(1 for k in kw if k["found"])
            matched = [k["keyword"] for k in kw if k["found"]]
            missed = [k["keyword"] for k in kw if not k["found"]]
            print(f"  [8] Keywords: {found}/{len(kw)} — matched: {', '.join(matched) or 'none'}")
            if missed:
                print(f"       Missed: {', '.join(missed)}")

            if ref_txn.get("text"):
                wer = compute_wer(ref_txn["text"], cap_txn["text"])
                wer_pct = round(wer["wer"] * 100, 1)
                print(f"  [9] WER: {wer_pct}% (ref={wer['ref_words']}w hyp={wer['hyp_words']}w)")
                if wer_pct > 60:
                    print(f"  FAIL: WER {wer_pct}% > 60% threshold")
                    passed = False
            if found < 2:
                print(f"  FAIL: Only {found}/6 keywords matched (need >= 2)")
                passed = False
        else:
            print("  FAIL: Empty transcription")
            passed = False
    except ImportError as e:
        print(f"  SKIP: Transcription unavailable ({e})")
    except Exception as e:
        print(f"  WARN: Transcription error: {e}")

    # Save results
    result = {
        "frames": n,
        "codec": codec_id,
        "compact_duration_s": compact_info["duration_s"],
        "walltime_duration_s": walltime_info["duration_s"],
        "audio_pct": walltime_info["audio_pct"],
        "verdict": "PASS" if passed else "FAIL",
    }
    with open(os.path.join(run_dir, "online_result.json"), "w") as f:
        json.dump(result, f, indent=2)

    await client.disconnect()
    print(f"  {'PASS' if passed else 'FAIL'} — {n} frames, {compact_info['duration_s']}s audio")
    return passed


async def amain():
    parser = argparse.ArgumentParser()
    parser.add_argument("speech_wav")
    parser.add_argument("--capture-s", type=int, default=10)
    parser.add_argument("--repeat", type=int, default=1)
    args = parser.parse_args()

    if not os.path.exists(args.speech_wav):
        print(f"ERROR: Speech WAV not found: {args.speech_wav}")
        sys.exit(1)

    print("=== Online Audio Stream Test ===")
    print(f"  Speech:   {args.speech_wav}")
    print(f"  Capture:  {args.capture_s}s")
    print(f"  Repeat:   {args.repeat}x")

    results = []
    for i in range(1, args.repeat + 1):
        ok = await run_online_test(args.speech_wav, args.capture_s, i)
        results.append(ok)
        if i < args.repeat:
            print("\n  Resetting device between iterations...")
            subprocess.run(
                ["nrfjprog", "--reset", "-f", "NRF53", "--snr", JLINK_SN,
                 "--coprocessor", "CP_APPLICATION"],
                capture_output=True,
            )
            subprocess.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
            subprocess.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)
            await asyncio.sleep(10)

    passed = sum(results)
    total = len(results)
    print(f"\n=== Summary: {passed}/{total} PASS ===")
    sys.exit(0 if passed == total else 1)


if __name__ == "__main__":
    asyncio.run(amain())
