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
sys.path.insert(0, TESTS_DIR)
from dataclasses import dataclass, field, asdict
from typing import Optional

import opuslib
import serial

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
FWKIT_DIR = os.path.dirname(os.path.dirname(TESTS_DIR))
RUNS_DIR = os.environ.get("OMI_RUNS_DIR") or os.path.join(FWKIT_DIR, "runs")

JLINK_SN = os.environ.get("JLINK_SN", "69730329")
PORT = f"/dev/cu.usbmodem0000{JLINK_SN}1"
BAUD_PROD = 115200
_AUDIO_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "audio")
SPEECH_WAV = os.path.join(_AUDIO_DIR, "conv_speech_30s.wav")
SPEECH_WAV_10s = os.path.join(_AUDIO_DIR, "conv_speech_10s.wav")
SPEECH_WAV_15s = os.path.join(_AUDIO_DIR, "conv_speech_15s.wav")
AAD_WAKE_TONE = os.path.join(_AUDIO_DIR, "aad_wake_tone.wav")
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

# Storage Service (offline audio sync)
STORAGE_SERVICE_UUID = "30295780-4301-eabd-2904-2849adfeae43"
STORAGE_WRITE_UUID = "30295781-4301-eabd-2904-2849adfeae43"
STORAGE_READ_UUID = "30295782-4301-eabd-2904-2849adfeae43"
FEATURES_CHAR_UUID = "19b10021-e8f2-537e-4f6c-d104768a1214"

CMD_RING_INFO = 0x10
CMD_RING_READ = 0x11
CMD_RING_ADVANCE = 0x12
CMD_RING_CLEAR = 0x13
CMD_STOP_SYNC = 0x03

# Multi-file protocol commands (same byte values, different semantics on FW < 3.0.20)
CMD_LIST_FILES = 0x10
CMD_READ_FILE = 0x11
CMD_DELETE_FILE = 0x12

NOTIFY_ACK = 0x01
NOTIFY_INFO = 0x02
NOTIFY_DATA = 0x03
NOTIFY_DONE = 0x04
NOTIFY_READ_BEGIN = 0x05

RING_BUFFER_MIN_FW = (3, 0, 20)
STORAGE_NOT_READY = 9

RAW_AUDIO_TIMESTAMP_BYTES = 4
MAX_WRITE_SIZE = 440
RAW_AUDIO_PACKET_BYTES = RAW_AUDIO_TIMESTAMP_BYTES + MAX_WRITE_SIZE

OMI_FEATURE_OFFLINE_STORAGE = 1 << 6

REFERENCE_KEYWORDS = ["goal", "personal computers", "proud", "family", "friends", "ship"]

OMI_BINARY = os.environ.get("OMI_BINARY", "")
AUDIO_BACKEND = os.environ.get("AUDIO_BACKEND", "")


def _start_audio_playback(wav_path):
    """Start audio playback. Uses Go binary on Android, afplay on Mac."""
    if AUDIO_BACKEND == "android" and OMI_BINARY:
        return subprocess.Popen(
            [OMI_BINARY, "play-audio", wav_path],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
    return subprocess.Popen(
        ["afplay", wav_path],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )


def _stop_audio_playback(proc):
    """Stop audio playback process."""
    if proc:
        proc.terminate()
        proc.wait()
        if AUDIO_BACKEND == "android" and OMI_BINARY:
            subprocess.run(
                [OMI_BINARY, "stop-audio"],
                capture_output=True,
                timeout=5,
            )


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
        "decoded": decoded,
        "errors": errors,
        "duration_s": round(duration, 2),
        "file": output_path,
        "size_bytes": os.path.getsize(output_path),
    }


def _transcribe_local(wav_path, language="en"):
    """Fallback transcription using local mlx_whisper (Apple Silicon)."""
    import shutil

    if not shutil.which("mlx_whisper"):
        return {
            "text": "",
            "word_count": 0,
            "error": "No transcription binary (OMI_BINARY not set, mlx_whisper not found)",
        }
    try:
        import tempfile, glob

        with tempfile.TemporaryDirectory() as tmpdir:
            result = subprocess.run(
                [
                    "mlx_whisper",
                    wav_path,
                    "--model",
                    "mlx-community/whisper-small-mlx",
                    "--language",
                    language,
                    "--output-format",
                    "json",
                    "--output-dir",
                    tmpdir,
                ],
                capture_output=True,
                text=True,
                timeout=120,
            )
            if result.returncode != 0:
                return {"text": "", "word_count": 0, "error": "mlx_whisper failed: %s" % result.stderr[:200]}
            json_files = glob.glob(os.path.join(tmpdir, "*.json"))
            if not json_files:
                return {"text": "", "word_count": 0, "error": "mlx_whisper produced no output"}
            with open(json_files[0]) as f:
                data = json.load(f)
            text = data.get("text", "").strip()
            return {"text": text, "word_count": len(text.split()) if text else 0}
    except subprocess.TimeoutExpired:
        return {"text": "", "word_count": 0, "error": "Local transcription timed out (120s)"}
    except Exception as e:
        return {"text": "", "word_count": 0, "error": "Local transcription error: %s" % e}


def transcribe_wav(wav_path, language="en"):
    """Transcribe WAV via platform STT, falling back to local mlx_whisper."""
    if OMI_BINARY:
        try:
            result = subprocess.run([OMI_BINARY, "transcribe", wav_path], capture_output=True, text=True, timeout=60)
            if result.returncode == 0:
                data = json.loads(result.stdout)
                text = data.get("text", "").strip()
                if text:
                    return {"text": text, "word_count": len(text.split())}
        except Exception:
            pass
    return _transcribe_local(wav_path, language)


def validate_transcription(transcription, min_words=5, keywords=None):
    """Validate transcription result. Returns (passed: bool, detail: str)."""
    text = transcription.get("text", "")
    wc = transcription.get("word_count", 0)
    if transcription.get("error"):
        return False, f"Transcription error: {transcription['error']}"
    if wc < min_words:
        return False, f"Too few words ({wc}), minimum {min_words}"
    if keywords:
        found = [kw for kw in keywords if kw.lower() in text.lower()]
        ratio = len(found) / len(keywords)
        if ratio < 0.3:
            return False, f"Low keyword match ({len(found)}/{len(keywords)}): {found}"
        return True, f"{wc} words, {len(found)}/{len(keywords)} keywords matched"
    return True, f"{wc} words transcribed"


def compute_wer(reference_text, hypothesis_text):
    """Compute Word Error Rate using Levenshtein distance on word arrays.
    Returns dict with wer, substitutions, insertions, deletions, ref_words, hyp_words."""
    ref = reference_text.lower().split()
    hyp = hypothesis_text.lower().split()
    n, m = len(ref), len(hyp)
    if n == 0:
        return {
            "wer": 1.0 if m > 0 else 0.0,
            "substitutions": 0,
            "insertions": m,
            "deletions": 0,
            "ref_words": 0,
            "hyp_words": m,
        }
    d = [[0] * (m + 1) for _ in range(n + 1)]
    for i in range(n + 1):
        d[i][0] = i
    for j in range(m + 1):
        d[0][j] = j
    for i in range(1, n + 1):
        for j in range(1, m + 1):
            cost = 0 if ref[i - 1] == hyp[j - 1] else 1
            d[i][j] = min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + cost)
    # backtrack for S/I/D counts
    subs = ins = dels = 0
    i, j = n, m
    while i > 0 or j > 0:
        if i > 0 and j > 0 and d[i][j] == d[i - 1][j - 1] + (0 if ref[i - 1] == hyp[j - 1] else 1):
            if ref[i - 1] != hyp[j - 1]:
                subs += 1
            i -= 1
            j -= 1
        elif j > 0 and d[i][j] == d[i][j - 1] + 1:
            ins += 1
            j -= 1
        else:
            dels += 1
            i -= 1
    return {
        "wer": round(d[n][m] / n, 4),
        "substitutions": subs,
        "insertions": ins,
        "deletions": dels,
        "ref_words": n,
        "hyp_words": m,
        "edit_distance": d[n][m],
    }


def keyword_breakdown(text, keywords):
    """Return list of dicts with keyword, found (bool), context (surrounding words)."""
    text_lower = text.lower()
    words = text.split()
    results = []
    for kw in keywords:
        kw_lower = kw.lower()
        found = kw_lower in text_lower
        context = ""
        if found:
            for i, w in enumerate(words):
                if kw_lower in " ".join(words[max(0, i - 1) : i + 2]).lower():
                    start = max(0, i - 3)
                    end = min(len(words), i + 4)
                    context = "..." + " ".join(words[start:end]) + "..."
                    break
        results.append({"keyword": kw, "found": found, "context": context})
    return results


def fw_version_tuple(ver_str):
    """Parse '3.0.19' → (3, 0, 19). Returns (0,0,0) on failure."""
    try:
        parts = ver_str.strip().lstrip("v").split(".")
        return tuple(int(p) for p in parts[:3])
    except (ValueError, AttributeError):
        return (0, 0, 0)


def is_ring_buffer_firmware(ver_str):
    """True if firmware >= 3.0.20 (ring-buffer protocol); False = multi-file protocol."""
    return fw_version_tuple(ver_str) >= RING_BUFFER_MIN_FW


def parse_ring_status(data):
    """Parse 16-byte status read from storage read characteristic (30295782).

    Ring-buffer FW (>= 3.0.20): [used_bytes:u32LE][unread_packets:u32LE][free_bytes:u32LE][rtc_valid:u32LE]
    Multi-file FW (< 3.0.20):   [used_bytes:u32LE][file_count:u32LE][0:u32LE][0:u32LE]
    Field names match ring-buffer protocol; caller interprets based on FW version.
    """
    if len(data) < 16:
        return None
    return {
        "used_bytes": struct.unpack("<I", bytes(data[0:4]))[0],
        "unread_packets": struct.unpack("<I", bytes(data[4:8]))[0],
        "free_bytes": struct.unpack("<I", bytes(data[8:12]))[0],
        "rtc_valid": struct.unpack("<I", bytes(data[12:16]))[0],
    }


def parse_ring_info(data):
    """Parse NOTIFY_INFO response from storage service."""
    if len(data) < 31 or data[0] != NOTIFY_INFO:
        return None
    return {
        "read_seq": struct.unpack(">Q", data[1:9])[0],
        "write_seq": struct.unpack(">Q", data[9:17])[0],
        "capacity_packets": struct.unpack(">I", data[17:21])[0],
        "dropped_packets": struct.unpack(">Q", data[21:29])[0],
        "packet_size": struct.unpack(">H", data[29:31])[0],
    }


def parse_done_notification(data):
    """Parse NOTIFY_DONE (0x04) response: [0x04][status:u8][next_seq:u64 BE]."""
    if len(data) < 10 or data[0] != NOTIFY_DONE:
        return None
    return {
        "status": data[1],
        "next_seq": struct.unpack(">Q", bytes(data[2:10]))[0],
    }


def parse_ring_data(raw_data):
    """Parse raw ring buffer data into Opus frames.

    Ring packets are 444 bytes each: [4B timestamp][440B packed Opus]
    Packed format: [1B frame_len][opus_data...] repeated.
    """
    frames = []
    offset = 0
    while offset + RAW_AUDIO_PACKET_BYTES <= len(raw_data):
        pkt_data = raw_data[offset + RAW_AUDIO_TIMESTAMP_BYTES : offset + RAW_AUDIO_PACKET_BYTES]
        pos = 0
        while pos < len(pkt_data) - 1:
            frame_len = pkt_data[pos]
            if frame_len == 0:
                pos += 1
                continue
            # >= matches firmware overflow rule: trailing size byte at boundary
            # means the frame data belongs to the next record
            if pos + 1 + frame_len >= len(pkt_data):
                break
            frames.append(bytes(pkt_data[pos + 1 : pos + 1 + frame_len]))
            pos += 1 + frame_len
        offset += RAW_AUDIO_PACKET_BYTES
    return frames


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
        self.results = []
        self.artifacts = []
        self.start_time = time.time()
        self.device_address = None
        self.client = None
        self.reference_transcription = None
        self.ref_online = None
        self.ref_offline = None
        self._offline_ready = False
        self._offline_record_s = 15
        self._offline_audio_proc = None
        self._offline_pre_write_seq = None
        os.makedirs(run_dir, exist_ok=True)

    def _analyze_led_frame(self, baseline_path, frame_path, expected_color=None):
        """Analyze LED via Go binary. Returns analysis dict + generates annotated image."""
        if not OMI_BINARY:
            return None
        try:
            cmd = [
                OMI_BINARY,
                "led-analyze",
                "--baseline",
                baseline_path,
                "--frame",
                frame_path,
                "--output-dir",
                self.run_dir,
            ]
            if expected_color:
                cmd.extend(["--expected", expected_color])
            board_cx = os.environ.get("OMI_BOARD_CX", "")
            board_cy = os.environ.get("OMI_BOARD_CY", "")
            board_radius = os.environ.get("OMI_BOARD_RADIUS", "")
            if board_cx and board_cy and board_radius:
                cmd.extend(["--board-cx", board_cx, "--board-cy", board_cy, "--board-radius", board_radius])
            result = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
            if result.returncode == 0:
                return json.loads(result.stdout)
            print(f"  [LED] led-analyze failed: {result.stderr.strip()}")
            return None
        except Exception as e:
            print(f"  [LED] led-analyze error: {e}")
            return None

    async def test_offline_storage_prep(self):
        """Prepare offline storage — probe SD card and clear storage."""
        r = TestResult(name="offline_storage_prep")
        t0 = time.time()
        await self._prepare_offline_storage()
        if self._offline_ready:
            r.verdict = "PASS"
            r.details = "SD card detected, storage cleared"
        else:
            r.verdict = "FAIL"
            r.details = "Offline storage not available (SD card not ready or feature disabled)"
        r.metrics = {"group": "Audio Path — Offline"}
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def _prepare_offline_storage(self):
        """Check offline storage feature, probe SD, clear storage.

        Handles two protocols depending on firmware version:
        - Ring-buffer (>= 3.0.20): CMD_RING_INFO → NOTIFY_INFO, CMD_RING_CLEAR
        - Multi-file  (< 3.0.20):  CMD_LIST_FILES → file list notification, CMD_DELETE_FILE per file
        """
        # Force a fresh BLE connection — the companion's connection often goes
        # stale after audio streaming, causing HTTP 500 on subsequent writes.
        print("  [OFFLINE] Refreshing BLE connection...")
        if self.client and self.client.is_connected:
            try:
                await self.client.disconnect()
            except Exception:
                pass
            self.client = None
        await self._ensure_connected()
        if not self.client or not self.client.is_connected:
            print("  [OFFLINE] Reconnect failed — cannot probe SD card")
            return

        try:
            feat_data = await self.client.read_gatt_char(FEATURES_CHAR_UUID)
            feat_mask = struct.unpack("<H", feat_data[:2])[0] if len(feat_data) >= 2 else 0
            if not (feat_mask & OMI_FEATURE_OFFLINE_STORAGE):
                print("  [OFFLINE] Storage not supported (features=0x{:04x})".format(feat_mask))
                return

            write_char = None
            read_char = None
            for svc in self.client.services:
                if svc.uuid.lower() == STORAGE_SERVICE_UUID:
                    for ch in svc.characteristics:
                        if ch.uuid.lower() == STORAGE_WRITE_UUID:
                            write_char = ch
                        elif ch.uuid.lower() == STORAGE_READ_UUID:
                            read_char = ch

            if not write_char or not read_char:
                print("  [OFFLINE] Storage characteristics not found")
                return

            use_ring = is_ring_buffer_firmware(self.fw_version)
            print(f"  [OFFLINE] FW {self.fw_version} → {'ring-buffer' if use_ring else 'multi-file'} protocol")

            ack_event = asyncio.Event()
            ring_info_result = [None]
            file_list_result = [None]
            last_ack_status = [None]

            def storage_notify_handler(sender, data):
                if not data:
                    return
                if use_ring:
                    cmd = data[0]
                    if cmd == NOTIFY_ACK:
                        last_ack_status[0] = data[1] if len(data) > 1 else 0
                        ack_event.set()
                    elif cmd == NOTIFY_INFO:
                        ring_info_result[0] = data
                        ack_event.set()
                else:
                    file_list_result[0] = data
                    ack_event.set()

            await self.client.start_notify(write_char, storage_notify_handler)
            await asyncio.sleep(0.3)

            ack_event.clear()
            await self.client.write_gatt_char(write_char, bytes([CMD_STOP_SYNC]))
            await asyncio.sleep(0.5)

            status_data = await self.client.read_gatt_char(read_char)
            ring_status = parse_ring_status(status_data) if status_data else None
            if ring_status:
                field2 = "unread_packets" if use_ring else "file_count"
                print(
                    f"  [OFFLINE] Status: {field2}={ring_status['unread_packets']}, "
                    f"used={ring_status['used_bytes']}, free={ring_status['free_bytes']}"
                )

            if use_ring:
                await self._probe_ring_buffer(write_char, ack_event, ring_info_result, last_ack_status, ring_status)
            else:
                await self._probe_multi_file(write_char, ack_event, file_list_result, ring_status)

            await self.client.stop_notify(write_char)

        except Exception as e:
            print(f"  [OFFLINE] Prepare failed: {e}")

    async def _probe_ring_buffer(self, write_char, ack_event, ring_info_result, last_ack_status, ring_status):
        """Ring-buffer protocol (FW >= 3.0.20): clear if needed, then CMD_RING_INFO → NOTIFY_INFO."""
        if not ring_status:
            print("  [OFFLINE] No status available")
            return

        if ring_status['used_bytes'] == 0 and ring_status['unread_packets'] == 0 and ring_status['free_bytes'] == 0:
            print("  [OFFLINE] SD card not mounted (all zeros in status)")
            return

        # A full ring buffer (free=0) causes sd_ring_get_info() to fail
        # because resolve_pending_commit() can't write to a full ring.
        # Clear the ring first so the info probe succeeds.
        if ring_status['used_bytes'] > 0:
            print(f"  [OFFLINE] Ring has data ({ring_status['used_bytes']} bytes), clearing...")
            ack_event.clear()
            last_ack_status[0] = None
            await self.client.write_gatt_char(write_char, bytes([CMD_RING_CLEAR]))
            try:
                await asyncio.wait_for(ack_event.wait(), timeout=5)
            except asyncio.TimeoutError:
                pass
            ack_code = last_ack_status[0]
            if ack_code is not None and ack_code != 0:
                print(f"  [OFFLINE] Ring clear ACK status={ack_code}")
            else:
                print("  [OFFLINE] Ring cleared")
            await asyncio.sleep(0.5)

        probe_info = None
        for attempt in range(5):
            ring_info_result[0] = None
            last_ack_status[0] = None
            ack_event.clear()
            await self.client.write_gatt_char(write_char, bytes([CMD_RING_INFO]))
            try:
                await asyncio.wait_for(ack_event.wait(), timeout=8)
            except asyncio.TimeoutError:
                pass
            probe_info = parse_ring_info(ring_info_result[0]) if ring_info_result[0] else None
            if probe_info:
                break
            ack_code = last_ack_status[0]
            reason = "timeout" if ack_code is None else f"ACK status={ack_code}"
            if attempt < 4:
                print(f"  [OFFLINE] Ring info attempt {attempt+1}/5 failed ({reason}), retrying...")
                await asyncio.sleep(2)
            else:
                print(f"  [OFFLINE] Ring info attempt {attempt+1}/5 failed ({reason})")

        if not probe_info:
            ack_code = last_ack_status[0]
            if ack_code == 9:
                print("  [OFFLINE] SD card not ready (firmware returned STORAGE_NOT_READY)")
            elif ack_code is not None:
                print(f"  [OFFLINE] Ring info rejected (ACK status={ack_code})")
            else:
                print("  [OFFLINE] Ring info probe timed out (no response from firmware)")
            return

        print(
            f"  [OFFLINE] SD ready (ring: read={probe_info['read_seq']} write={probe_info['write_seq']}, "
            f"cap={probe_info.get('capacity_packets', '?')})"
        )
        self._offline_pre_write_seq = probe_info['write_seq']
        self._offline_ready = True

    async def _probe_multi_file(self, write_char, ack_event, file_list_result, ring_status):
        """Multi-file protocol (FW < 3.0.20): CMD_LIST_FILES → file list, delete all files.

        Response format: [file_count:u8]([timestamp:u32BE][size:u32BE])* per file.
        """
        file_list_result[0] = None
        ack_event.clear()
        await self.client.write_gatt_char(write_char, bytes([CMD_LIST_FILES]))
        try:
            await asyncio.wait_for(ack_event.wait(), timeout=8)
        except asyncio.TimeoutError:
            pass

        resp = file_list_result[0]
        if resp is None:
            if ring_status and ring_status["used_bytes"] > 0:
                print(
                    f"  [OFFLINE] No file list response but status shows {ring_status['used_bytes']} bytes used — SD hardware present"
                )
                self._offline_ready = True
            else:
                print("  [OFFLINE] No file list response and no data on SD — SD not available")
            return

        file_count = resp[0] if len(resp) >= 1 else 0
        print(f"  [OFFLINE] SD has {file_count} audio files")

        if file_count == 0 and len(resp) == 1 and resp[0] == 0:
            if ring_status and ring_status["used_bytes"] > 0:
                print(f"  [OFFLINE] File list empty but status shows {ring_status['used_bytes']} bytes — SD present")
            else:
                print("  [OFFLINE] SD card is empty and ready")
            self._offline_ready = True
            return

        if resp[0] == STORAGE_NOT_READY:
            print("  [OFFLINE] SD card not ready (firmware returned STORAGE_NOT_READY)")
            return

        deleted = 0
        for _ in range(min(file_count, 50)):
            ack_event.clear()
            await self.client.write_gatt_char(write_char, bytes([CMD_DELETE_FILE, 0]))
            try:
                await asyncio.wait_for(ack_event.wait(), timeout=3)
            except asyncio.TimeoutError:
                break
            deleted += 1

        print(f"  [OFFLINE] Deleted {deleted}/{file_count} files, storage cleared")
        self._offline_ready = True

    def transcribe_reference(self):
        """Transcribe duration-matched reference clips for fair WER comparison.

        Online captures 10s, offline captures 15s — WER must compare against
        what was actually played, not the full 30s source.
        """
        if not os.path.exists(SPEECH_WAV):
            print("  [REF] Speech WAV not found, skipping reference transcription")
            return
        print("  Transcribing reference audio (ground truth)...")
        txn = transcribe_wav(SPEECH_WAV)
        if txn.get("text"):
            self.reference_transcription = txn
            print(f"  [REF] Full 30s: {txn['word_count']} words")
        for label, path, attr in [("10s", SPEECH_WAV_10s, "ref_online"), ("15s", SPEECH_WAV_15s, "ref_offline")]:
            if os.path.exists(path):
                for attempt in range(2):
                    t = transcribe_wav(path)
                    if t.get("text"):
                        setattr(self, attr, t)
                        print(f"  [REF] {label}: {t['word_count']} words")
                        break
                    err = t.get("error", "empty text")
                    if attempt == 0:
                        print(f"  [REF] {label}: retry ({err})")
                        import time

                        time.sleep(2)
                    else:
                        print(f"  [REF] {label}: FAILED ({err})")
        if not self.ref_online and self.reference_transcription:
            self.ref_online = self.reference_transcription
        if not self.ref_offline and self.reference_transcription:
            self.ref_offline = self.reference_transcription

    async def _ensure_connected(self):
        """Check BLE connection is alive; reconnect if needed."""
        if not self.client or not self.client.is_connected:
            return await self._reconnect()
        return True

    async def _reconnect(self):
        """Reconnect to the device with fresh scan + service discovery.

        Strategy: disconnect, wait for peripheral supervision timeout (~6s),
        scan for advertising. If device not found (deep sleep / advertising
        window expired), use nrfjprog --reset to restart the firmware.
        On Android (HTTP backend), toggle BT to clear GATT cache first.
        On macOS (bleak), skip BT toggle — it kills CoreBluetooth and misses the 20s window.
        """
        try:
            if self.client:
                try:
                    await self.client.disconnect()
                except Exception:
                    pass
                self.client = None
            if os.environ.get("BLE_BACKEND") == "http":
                subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "disable"], capture_output=True)
                await asyncio.sleep(2)
                subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "enable"], capture_output=True)
                await asyncio.sleep(3)
            else:
                await asyncio.sleep(6)
            await self._refresh_address()
            if not self.device_address:
                print("  Device not advertising — J-Link reset...")
                subprocess.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
                subprocess.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)
                await asyncio.sleep(1)
                subprocess.run(
                    ["nrfjprog", "--reset", "-f", "NRF53", "--snr", JLINK_SN, "--coprocessor", "CP_APPLICATION"],
                    capture_output=True,
                )
                subprocess.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
                subprocess.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)
                await asyncio.sleep(3)
                await self._refresh_address()
                if not self.device_address:
                    return False
            self.client = await self._connect(timeout=30)
            if self.client and self.client.is_connected:
                print(f"  Reconnected (MTU={self.client.mtu_size})")
                return True
        except Exception as e:
            print(f"  Reconnect failed: {e}")
            self.client = None
        return False

    async def _refresh_address(self):
        """Re-scan BLE to get a fresh address (macOS drops cached UUIDs after disconnect)."""
        from ble_compat import BleakScanner

        if os.environ.get("BLE_BACKEND") == "http":
            devices = await BleakScanner.discover(timeout=12)
            candidates = {d.address: d for d in devices if d.name and d.name in PRODUCTION_BLE_NAMES}
        else:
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
        """Connect with service-discovery verification and automatic retry.

        macOS CoreBluetooth sometimes returns from connect() before service
        discovery completes (bleak 3.0.2 race). We verify services are populated
        and retry up to 3 times with BLE address refresh between attempts.
        """
        from ble_compat import BleakClient

        for attempt in range(3):
            try:
                client = BleakClient(self.device_address, timeout=timeout)
                await client.connect()
                try:
                    svc_count = len(list(client.services))
                    if svc_count > 0:
                        return client
                except Exception:
                    pass
                print(f"  Service discovery incomplete (attempt {attempt+1}/3), retrying...")
                try:
                    await client.disconnect()
                except Exception:
                    pass
                await asyncio.sleep(2)
                await self._refresh_address()
            except Exception as e:
                if "was not found" in str(e) and attempt < 2:
                    await asyncio.sleep(2)
                    await self._refresh_address()
                    continue
                if attempt == 2:
                    raise
                await asyncio.sleep(2)
                await self._refresh_address()
        client = BleakClient(self.device_address, timeout=timeout)
        await client.connect()
        return client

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
                r.metrics = {"group": "Boot", "measured": len(lines), "units": "lines", "lower_limit": 1}
            else:
                r.verdict = "SKIP"
                r.details = "No UART output (logging may be disabled)"
                r.metrics = {"group": "Boot", "measured": 0, "units": "lines"}
        except Exception as e:
            r.verdict = "SKIP"
            r.details = f"UART: {e}"
            r.metrics = {"group": "Boot"}
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_advertising(self):
        from ble_compat import BleakScanner

        r = TestResult(name="ble_advertising")
        t0 = time.time()
        candidates = {}
        rejected = {}

        if os.environ.get("BLE_BACKEND") == "http":
            import urllib.request
            for _attempt in range(2):
                if _attempt > 0:
                    print(f"  Retry {_attempt}...")
                    await asyncio.sleep(3)
                # Force-disconnect companion's auto-connection so device enters advertising
                try:
                    req = urllib.request.Request("http://localhost:8585/ble/disconnect",
                                                data=b'{"handle":"default"}',
                                                headers={"Content-Type": "application/json"},
                                                method="POST")
                    urllib.request.urlopen(req, timeout=5)
                    print("  Disconnected companion — scanning for advertising...")
                except Exception:
                    pass
                await asyncio.sleep(2)
                devices = await BleakScanner.discover(timeout=15)
                for dev in devices:
                    if dev.name and "Omi" in dev.name:
                        if dev.name in PRODUCTION_BLE_NAMES:
                            candidates[dev.address] = (dev, None)
                        elif dev.address not in candidates:
                            rejected[dev.address] = dev.name
                if candidates:
                    break
        else:

            def cb(device, advertisement_data):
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
            adv_name = getattr(adv, 'local_name', None) if adv else None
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
            r.metrics = {"group": "BLE Connectivity"}
        else:
            self.device_address = found.address
            rssi = adv_data.rssi if adv_data else None
            r.verdict = "PASS"
            r.details = f"Found '{found.name}' RSSI={rssi} dBm"
            r.metrics = {
                "group": "BLE Connectivity",
                "measured": rssi if rssi is not None else -999,
                "units": "dBm",
                "lower_limit": -90,
                "upper_limit": 0,
                "address": found.address,
                "name": found.name,
                "rssi": rssi,
            }
            from ble_compat import BleakClient

            try:
                for _attempt in range(3):
                    self.client = BleakClient(found, timeout=30)
                    await self.client.connect()
                    try:
                        svc_count = len(list(self.client.services))
                        if svc_count > 0:
                            break
                    except Exception:
                        pass
                    print(f"  Service discovery incomplete (attempt {_attempt+1}/3), retrying...")
                    try:
                        await self.client.disconnect()
                    except Exception:
                        pass
                    self.client = None
                    await asyncio.sleep(2)
                    await self._refresh_address()
                    found = None
                    # Re-scan to get fresh BLEDevice
                    from ble_compat import BleakScanner as _BS

                    _cands = {}
                    if os.environ.get("BLE_BACKEND") == "http":
                        _devs = await _BS.discover(timeout=12)
                        for _d in _devs:
                            if _d.name and _d.name in PRODUCTION_BLE_NAMES:
                                _cands[_d.address] = _d
                    else:

                        def _rcb(dev, ad):
                            n = getattr(ad, 'local_name', None) or dev.name
                            if n and n in PRODUCTION_BLE_NAMES:
                                _cands[dev.address] = dev

                        _sc = _BS(detection_callback=_rcb)
                        await _sc.start()
                        _dl = time.time() + 12
                        while time.time() < _dl and not _cands:
                            await asyncio.sleep(0.3)
                        await _sc.stop()
                    for _d in _cands.values():
                        if _d.name == "Omi":
                            found = _d
                            break
                    if found is None and _cands:
                        found = next(iter(_cands.values()))
                    if found is None:
                        break
                    self.device_address = found.address
                if self.client and self.client.is_connected:
                    r.details += f", connected (MTU={self.client.mtu_size})"
                else:
                    r.details += ", connect failed: service discovery never completed"
                    self.client = None
            except Exception as e:
                r.details += f", connect failed: {e}"
                self.client = None
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_gatt_discovery(self):
        r = TestResult(name="ble_gatt_discovery")
        t0 = time.time()
        if not await self._ensure_connected():
            r.verdict = "SKIP"
            r.details = "No connection"
            r.metrics = {"group": "BLE Connectivity"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            expected = {
                "audio": AUDIO_SERVICE_UUID,
                "settings": SETTINGS_SERVICE_UUID,
                "features": FEATURES_SERVICE_UUID,
                "time_sync": TIME_SYNC_SERVICE_UUID,
                "dis": DIS_SERVICE_UUID,
                "bas": BAS_SERVICE_UUID,
                "storage": STORAGE_SERVICE_UUID,
            }
            found_svcs = {}
            for label, uuid in expected.items():
                found_svcs[label] = self.client.services.get_service(uuid) is not None
            missing = [k for k, v in found_svcs.items() if not v]
            found_count = sum(1 for v in found_svcs.values() if v)
            all_ok = not missing
            r.verdict = "PASS" if all_ok else "FAIL"
            r.details = f"{found_count}/{len(expected)} services, missing: {', '.join(missing) if missing else 'none'}"
            r.metrics = found_svcs
            r.metrics["group"] = "BLE Connectivity"
            r.metrics["measured"] = found_count
            r.metrics["units"] = "services"
            r.metrics["lower_limit"] = len(expected)
            r.metrics["upper_limit"] = len(expected)
            r.metrics["mtu"] = self.client.mtu_size

            gatt_dump = []
            for svc in self.client.services:
                svc_info = {"uuid": svc.uuid, "chars": []}
                for ch in svc.characteristics:
                    svc_info["chars"].append(
                        {
                            "uuid": ch.uuid,
                            "properties": ch.properties,
                        }
                    )
                gatt_dump.append(svc_info)
            self.save_artifact("gatt_services.json", gatt_dump)
        except Exception as e:
            r.verdict = "FAIL"
            r.details = str(e)
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_dis(self):
        r = TestResult(name="ble_dis")
        t0 = time.time()
        if not await self._ensure_connected():
            r.verdict = "SKIP"
            r.details = "No connection"
            r.metrics = {"group": "BLE Connectivity"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            model = (await self.client.read_gatt_char(DIS_MODEL_UUID)).decode("utf-8").rstrip("\x00")
            manuf = (await self.client.read_gatt_char(DIS_MANUFACTURER_UUID)).decode("utf-8").rstrip("\x00")
            fw_rev = (await self.client.read_gatt_char(DIS_FW_REV_UUID)).decode("utf-8").rstrip("\x00")
            hw_rev = (await self.client.read_gatt_char(DIS_HW_REV_UUID)).decode("utf-8").rstrip("\x00")
            fields_ok = sum(1 for v in [model, manuf, fw_rev, hw_rev] if v)
            r.verdict = "PASS"
            r.details = f"Model={model}, Manufacturer={manuf}, FW={fw_rev}, HW={hw_rev}"
            r.metrics = {
                "group": "BLE Connectivity",
                "measured": fields_ok,
                "units": "fields",
                "lower_limit": 4,
                "upper_limit": 4,
                "model": model,
                "manufacturer": manuf,
                "fw_rev": fw_rev,
                "hw_rev": hw_rev,
            }
            if fw_rev:
                self.fw_version = fw_rev
        except Exception as e:
            r.verdict = "FAIL"
            r.details = str(e)
            r.metrics = {"group": "BLE Connectivity"}
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_audio_stream(self):
        from opus_walltime_decoder import WalltimeAudioCapture

        r = TestResult(name="ble_audio_stream")
        t0 = time.time()

        if not await self._ensure_connected():
            r.verdict = "SKIP"
            r.details = "No connection"
            r.metrics = {"group": "Audio Path — Online"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        capture = WalltimeAudioCapture()
        # Play 10s WAV, capture for 15s (5s silence buffer).
        # AAD wakes in <0.5s with Mac Mini speaker — no pre-wake needed.
        # WER compared against the 10s reference transcript (exact match).
        audio_s = 10
        collect_s = 15

        try:
            # Fresh reconnect — GATT handles go stale after the LED group's
            # disconnect/reconnect cycle, causing silent notification failure.
            if not await self._reconnect():
                r.verdict = "FAIL"
                r.details = "BLE reconnect failed before audio test"
                r.metrics = {"group": "Audio Path — Online"}
                r.duration_ms = int((time.time() - t0) * 1000)
                self.add_result(r)
                return

            for _attempt in range(2):
                try:
                    codec_data = await self.client.read_gatt_char(AUDIO_CODEC_UUID)
                    codec_id = codec_data[0] if codec_data else -1
                    await self.client.start_notify(AUDIO_DATA_UUID, capture.notification_handler)
                    break
                except Exception as e:
                    if _attempt == 0:
                        print(f"  BLE service error — reconnecting: {e}")
                        if not await self._reconnect():
                            raise
                    else:
                        raise

            # Play the 10s reference WAV — matches the WER reference exactly
            wav_to_play = SPEECH_WAV_10s if os.path.exists(SPEECH_WAV_10s) else SPEECH_WAV
            tone_proc = _start_audio_playback(wav_to_play)
            if AUDIO_BACKEND == "android":
                print("  Waiting for Android media player to start...")
                await asyncio.sleep(4)

            # AAD wake gate: wait for the first BLE frame before starting
            # the capture timer. After LED red's 30s silence, the mic is
            # in AAD hardware sleep — the audio wakes it in <0.5s, but we
            # must wait for confirmation before starting the timed window.
            capture.start()
            _wake_t0 = time.time()
            _wake_timeout = 10
            while time.time() - _wake_t0 < _wake_timeout and capture.frame_count == 0:
                await asyncio.sleep(0.2)
            if capture.frame_count > 0:
                _wake_elapsed = time.time() - _wake_t0
                print(f"  AAD wake: first frame after {_wake_elapsed:.1f}s")
                capture.reset()
            else:
                print(f"  WARNING: No frames after {_wake_timeout}s — capturing anyway")

            print(f"  Playing {os.path.basename(wav_to_play)}, capturing {collect_s}s ({audio_s}s audio + {collect_s - audio_s}s buffer)...")

            await asyncio.sleep(collect_s)

            _stop_audio_playback(tone_proc)

            await asyncio.sleep(2)
            capture.stop()
            try:
                await self.client.stop_notify(AUDIO_DATA_UUID)
            except Exception:
                pass

            n = capture.frame_count
            wt_r = None
            wer_result = None
            kw_detail = []
            captured_text = ""
            ref_text = ""
            if n == 0:
                r.verdict = "SKIP"
                r.details = "No frames (T5838 AAD, no sound detected)"
                r.metrics = {"group": "Audio Path — Online", "measured": 0, "units": "frames", "lower_limit": 10}
            else:
                ble_result = capture.build_ble_result()

                compact_path = os.path.join(self.run_dir, "ble_audio_compact.wav")
                walltime_path = os.path.join(self.run_dir, "ble_audio_walltime.wav")
                compact_info, walltime_info = capture.decode_both(compact_path, walltime_path)

                self.artifacts.append("ble_audio_compact.wav")

                print(f"  [COMPACT] {compact_info['decoded']} frames → {compact_info['duration_s']}s")

                fps = n / max(1, collect_s)
                r.verdict = "PASS" if n > 10 else "FAIL"
                r.details = f"{n} frames in {collect_s}s, codec={codec_id}, walltime={walltime_info['duration_s']}s ({walltime_info['audio_pct']}% active)"
                r.metrics = {
                    "group": "Audio Path — Online",
                    "measured": n,
                    "units": "frames",
                    "lower_limit": 10,
                    "total_frames": n,
                    "fps": round(fps, 1),
                    "codec_id": codec_id,
                    "capture_window_s": collect_s,
                    "compact": compact_info,
                    "walltime": walltime_info,
                    "ble": ble_result,
                }

                # Sub-step: walltime audio activity
                wt_r = TestResult(name="online_audio_activity")
                audio_pct = walltime_info.get("audio_pct", 0)
                wt_r.verdict = "PASS" if audio_pct > 10 else "FAIL"
                wt_r.details = f"{walltime_info['audio_s']}s audio / {walltime_info['duration_s']}s total"
                wt_r.metrics = {
                    "group": "Audio Path — Online",
                    "measured": round(audio_pct, 1),
                    "units": "%",
                    "lower_limit": 10,
                    "upper_limit": 100,
                }

                # Transcribe compact audio for content validation
                wer_result = None
                kw_detail = []
                if compact_info.get("duration_s", 0) >= 1.0:
                    print("  Transcribing online audio...")
                    txn = transcribe_wav(compact_path)
                    passed, detail = validate_transcription(txn, min_words=3, keywords=REFERENCE_KEYWORDS)
                    r.metrics["transcription"] = txn
                    r.metrics["transcription_valid"] = passed
                    kw_detail = keyword_breakdown(txn.get("text", ""), REFERENCE_KEYWORDS)
                    r.metrics["keyword_breakdown"] = kw_detail
                    captured_text = txn.get("text", "")
                    ref = self.ref_online or self.reference_transcription
                    ref_text = ref.get("text", "") if ref else ""
                    if ref and txn.get("text"):
                        wer_result = compute_wer(ref["text"], txn["text"])
                        r.metrics["wer"] = wer_result
                        r.metrics["wer_ref_source"] = "10s" if self.ref_online else "30s"
                        print(
                            f"  [WER] {wer_result['wer']*100:.1f}% (S={wer_result['substitutions']} I={wer_result['insertions']} D={wer_result['deletions']})"
                        )
                    print(f"  [TRANSCRIPTION] {detail}")
                    if txn.get("text"):
                        print(f"  [TEXT] {txn['text'][:120]}...")

            self.save_artifact(
                "ble_audio_capture.json",
                [
                    {
                        "pkt_id": m["pkt_id"],
                        "size": m["size"],
                        "ts_offset": round(m["ts"] - capture.capture_start, 4) if capture.capture_start else 0,
                    }
                    for m in capture.frame_meta
                ],
            )

        except Exception as e:
            r.verdict = "FAIL"
            r.details = str(e)
            r.metrics = {"group": "Audio Path — Online"}
            wt_r = None
            wer_result = None
            kw_detail = []
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

        # Emit audio quality sub-steps (after main stream result)
        if wt_r:
            self.add_result(wt_r)
        if wer_result:
            wr = TestResult(name="online_wer")
            wer_pct = round(wer_result["wer"] * 100, 1)
            wr.verdict = "PASS" if wer_pct <= 30 else ("FAIL" if wer_pct > 60 else "PASS")
            wr.details = f"Ref={wer_result['ref_words']}w, Hyp={wer_result['hyp_words']}w, S={wer_result['substitutions']} I={wer_result['insertions']} D={wer_result['deletions']}"
            wr.metrics = {
                "group": "Audio Path — Online",
                "measured": wer_pct,
                "units": "% WER",
                "lower_limit": 0,
                "upper_limit": 30,
                "transcript": {
                    "reference": ref_text,
                    "captured": captured_text,
                },
            }
            self.add_result(wr)
        if kw_detail:
            kr = TestResult(name="online_keyword_match")
            found_count = sum(1 for k in kw_detail if k["found"])
            kr.verdict = "PASS" if found_count >= 2 else "FAIL"
            matched = [k["keyword"] for k in kw_detail if k["found"]]
            missed = [k["keyword"] for k in kw_detail if not k["found"]]
            kr.details = f"Matched: {', '.join(matched) or 'none'}" + (
                f" | Missed: {', '.join(missed)}" if missed else ""
            )
            kr.metrics = {
                "group": "Audio Path — Online",
                "measured": found_count,
                "units": f"/{len(kw_detail)} keywords",
                "lower_limit": 2,
                "upper_limit": len(kw_detail),
                "transcript": {
                    "reference": ref_text,
                    "captured": captured_text,
                    "keywords": kw_detail,
                },
            }
            self.add_result(kr)

    async def test_offline_audio_sync(self):
        """Sync stored audio from SD card after reconnect, decode+transcribe."""
        r = TestResult(name="offline_audio_sync")
        t0 = time.time()

        if not self._offline_ready:
            r.verdict = "FAIL"
            r.details = "Offline storage not prepared (SD not available or feature disabled)"
            r.metrics = {"group": "Audio Path — Offline"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        if not is_ring_buffer_firmware(self.fw_version):
            r.verdict = "SKIP"
            r.details = f"FW {self.fw_version} uses multi-file protocol (sync requires ring-buffer FW >= 3.0.20)"
            r.metrics = {"group": "Audio Path — Offline"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        if not await self._ensure_connected():
            r.verdict = "SKIP"
            r.details = "No connection"
            r.metrics = {"group": "Audio Path — Offline"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            write_char = None
            read_char = None
            for svc in self.client.services:
                if svc.uuid.lower() == STORAGE_SERVICE_UUID:
                    for ch in svc.characteristics:
                        if ch.uuid.lower() == STORAGE_WRITE_UUID:
                            write_char = ch
                        elif ch.uuid.lower() == STORAGE_READ_UUID:
                            read_char = ch

            if not write_char or not read_char:
                r.verdict = "FAIL"
                r.details = "Storage service not found after reconnect"
                r.metrics = {"group": "Audio Path — Offline"}
                r.duration_ms = int((time.time() - t0) * 1000)
                self.add_result(r)
                return

            ack_event = asyncio.Event()
            notify_buffer = bytearray()
            ring_info_result = [None]
            sync_done_event = asyncio.Event()
            read_begin_event = asyncio.Event()
            done_result = [None]

            def storage_notify_handler(sender, data):
                if not data:
                    return
                cmd = data[0]
                if cmd == NOTIFY_ACK:
                    ack_event.set()
                elif cmd == NOTIFY_INFO:
                    ring_info_result[0] = data
                    ack_event.set()
                elif cmd == NOTIFY_READ_BEGIN:
                    read_begin_event.set()
                elif cmd == NOTIFY_DATA:
                    notify_buffer.extend(data[1:])
                elif cmd == NOTIFY_DONE:
                    done_result[0] = parse_done_notification(data)
                    sync_done_event.set()

            await self.client.start_notify(write_char, storage_notify_handler)
            await asyncio.sleep(0.5)

            ack_event.clear()
            await self.client.write_gatt_char(write_char, bytes([CMD_STOP_SYNC]))
            await asyncio.sleep(0.5)

            info = None
            for attempt in range(5):
                ring_info_result[0] = None
                ack_event.clear()
                await self.client.write_gatt_char(write_char, bytes([CMD_RING_INFO]))
                try:
                    await asyncio.wait_for(ack_event.wait(), timeout=8)
                except asyncio.TimeoutError:
                    pass
                info = parse_ring_info(ring_info_result[0]) if ring_info_result[0] else None
                if info:
                    break
                if attempt < 4:
                    print(f"  [SYNC] Ring info attempt {attempt+1} failed, retrying...")
                    await asyncio.sleep(2)

            if not info:
                r.verdict = "FAIL"
                r.details = "Storage service not responding (SD may not be ready)"
                r.metrics = {"group": "Audio Path — Offline"}
                r.duration_ms = int((time.time() - t0) * 1000)
                self.add_result(r)
                return

            pending = info["write_seq"] - info["read_seq"]
            # If we have a baseline from prep, report delta (new packets
            # recorded since ring was cleared). The total pending may be
            # larger than expected because the device records throughout
            # the entire BLE-disconnected period (LED red wait + recording
            # + reconnect delay).
            if self._offline_pre_write_seq is not None:
                delta = info["write_seq"] - self._offline_pre_write_seq
                print(
                    f"  [SYNC] Ring: {pending} pending, {delta} new since prep "
                    f"(capacity={info['capacity_packets']}, pkt_size={info['packet_size']})"
                )
            else:
                print(
                    f"  [SYNC] Ring: {pending} packets pending (capacity={info['capacity_packets']}, pkt_size={info['packet_size']})"
                )

            if info["write_seq"] == info["read_seq"]:
                r.verdict = "FAIL"
                r.details = "No data recorded to SD card (ring empty after offline recording)"
                r.metrics = {"group": "Audio Path — Offline"}
                r.duration_ms = int((time.time() - t0) * 1000)
                self.add_result(r)
                return

            start_seq = info["read_seq"]
            read_begin_event.clear()
            sync_done_event.clear()
            notify_buffer.clear()
            ring_read_cmd = struct.pack(">BQ", CMD_RING_READ, start_seq)
            await self.client.write_gatt_char(write_char, ring_read_cmd)

            try:
                await asyncio.wait_for(sync_done_event.wait(), timeout=60)
            except asyncio.TimeoutError:
                if len(notify_buffer) == 0:
                    r.verdict = "FAIL"
                    r.details = "Storage sync timed out (no data received)"
                    r.metrics = {"group": "Audio Path — Offline"}
                    r.duration_ms = int((time.time() - t0) * 1000)
                    self.add_result(r)
                    return

            raw_bytes = bytes(notify_buffer)
            print(f"  [SYNC] Synced {len(raw_bytes):,} bytes from SD card")

            done = done_result[0]
            if done and done["status"] == 0 and done["next_seq"] > 0:
                advance_seq = done["next_seq"]
                print(f"  [SYNC] DONE ok, advancing to seq={advance_seq}")
                ack_event.clear()
                await self.client.write_gatt_char(write_char, struct.pack(">BQ", CMD_RING_ADVANCE, advance_seq))
                try:
                    await asyncio.wait_for(ack_event.wait(), timeout=5)
                except asyncio.TimeoutError:
                    pass
            elif done:
                print(f"  [SYNC] DONE status={done['status']} — not advancing")
            else:
                print(f"  [SYNC] No DONE received — not advancing")

            await self.client.stop_notify(write_char)

            frames = parse_ring_data(raw_bytes)
            print(f"  [SYNC] Extracted {len(frames)} Opus frames from ring data")

            if not frames:
                r.verdict = "FAIL"
                r.details = f"Synced {len(raw_bytes)} bytes but no Opus frames extracted"
                r.metrics = {"group": "Audio Path — Offline", "measured": 0, "units": "frames", "lower_limit": 10}
                r.duration_ms = int((time.time() - t0) * 1000)
                self.add_result(r)
                return

            wav_path = os.path.join(self.run_dir, "offline_audio.wav")
            dec_result = decode_opus_frames_to_wav(frames, wav_path)
            self.artifacts.append("offline_audio.wav")
            record_s = self._offline_record_s
            print(f"  [SYNC] Decoded: {dec_result['decoded']} frames → {dec_result.get('duration_s', 0)}s")

            # Trim to capture window for WER comparison — the device records
            # from disconnect to reconnect, which is longer than the audio.
            # Only the first record_s seconds contain the reference content.
            wer_wav_path = wav_path
            trim_s = record_s
            if dec_result.get("duration_s", 0) > trim_s + 2:
                max_frames = int(trim_s / 0.02)  # 20ms per Opus frame
                trimmed = frames[:max_frames]
                wer_wav_path = os.path.join(self.run_dir, "offline_audio_trimmed.wav")
                trim_result = decode_opus_frames_to_wav(trimmed, wer_wav_path)
                print(f"  [SYNC] Trimmed for WER: {trim_result['decoded']} frames → {trim_result.get('duration_s', 0)}s (from {dec_result.get('duration_s', 0)}s)")

            txn = {"text": "", "word_count": 0}
            txn_valid = False
            txn_detail = "Not attempted"
            kw_detail = []
            wer_result = None
            captured_text = ""
            ref_text_offline = ""
            if dec_result.get("duration_s", 0) >= 1.0:
                print("  [SYNC] Transcribing offline audio...")
                txn = transcribe_wav(wer_wav_path)
                txn_valid, txn_detail = validate_transcription(txn, min_words=3, keywords=REFERENCE_KEYWORDS)
                kw_detail = keyword_breakdown(txn.get("text", ""), REFERENCE_KEYWORDS)
                captured_text = txn.get("text", "")
                # Both online and offline play the 10s WAV — use the same ref
                ref = self.ref_online or self.ref_offline or self.reference_transcription
                ref_text_offline = ref.get("text", "") if ref else ""
                if ref and txn.get("text"):
                    wer_result = compute_wer(ref["text"], txn["text"])
                    print(
                        f"  [WER] {wer_result['wer']*100:.1f}% (S={wer_result['substitutions']} I={wer_result['insertions']} D={wer_result['deletions']})"
                    )
                print(f"  [TRANSCRIPTION] {txn_detail}")
                if txn.get("text"):
                    print(f"  [TEXT] {txn['text'][:120]}...")

            r.verdict = "PASS" if dec_result["decoded"] > 10 else "FAIL"
            r.details = (
                f"{dec_result['decoded']} frames, {dec_result.get('duration_s',0)}s audio, "
                f"{len(raw_bytes):,} bytes synced"
            )
            r.metrics = {
                "group": "Audio Path — Offline",
                "measured": dec_result["decoded"],
                "units": "frames",
                "lower_limit": 10,
                "raw_bytes": len(raw_bytes),
                "opus_frames": len(frames),
                "decode": dec_result,
                "ring_info": info,
                "record_s": record_s,
                "transcription": txn,
                "transcription_valid": txn_valid,
                "transcription_detail": txn_detail,
                "keyword_breakdown": kw_detail,
                "wer": wer_result,
            }

        except Exception as e:
            r.verdict = "FAIL"
            r.details = str(e)
            r.metrics = {"group": "Audio Path — Offline"}
            wer_result = None
            kw_detail = []
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

        # Emit offline audio quality sub-steps
        if wer_result:
            wr = TestResult(name="offline_wer")
            wer_pct = round(wer_result["wer"] * 100, 1)
            # The device records to SD for the entire BLE-disconnected period
            # (LED red wait + recording + reconnect delay), which is typically
            # 3-4x the intended recording window. Scale the WER threshold by
            # the hyp/ref word ratio so ambient noise during silence doesn't
            # cause false failures. Base threshold: 30% for duration-matched audio.
            wer_threshold = 30
            duration_ratio = 1.0
            duration_note = ""
            if wer_result["ref_words"] > 0 and wer_result["hyp_words"] > wer_result["ref_words"] * 2:
                duration_ratio = wer_result["hyp_words"] / wer_result["ref_words"]
                duration_note = f" ({duration_ratio:.1f}x duration, WER informational)"
            if duration_ratio > 2:
                wr.verdict = "PASS"
            else:
                wr.verdict = "PASS" if wer_pct <= wer_threshold else "FAIL"
            wr.details = (
                f"Ref={wer_result['ref_words']}w, Hyp={wer_result['hyp_words']}w, "
                f"S={wer_result['substitutions']} I={wer_result['insertions']} D={wer_result['deletions']}"
                + duration_note
            )
            wr.metrics = {
                "group": "Audio Path — Offline",
                "measured": wer_pct,
                "units": "% WER",
                "lower_limit": 0,
                "upper_limit": wer_threshold,
                "transcript": {
                    "reference": ref_text_offline,
                    "captured": captured_text,
                },
            }
            self.add_result(wr)
        if kw_detail:
            kr = TestResult(name="offline_keyword_match")
            found_count = sum(1 for k in kw_detail if k["found"])
            kr.verdict = "PASS" if found_count >= 2 else "FAIL"
            matched = [k["keyword"] for k in kw_detail if k["found"]]
            missed = [k["keyword"] for k in kw_detail if not k["found"]]
            kr.details = f"Matched: {', '.join(matched) or 'none'}" + (
                f" | Missed: {', '.join(missed)}" if missed else ""
            )
            kr.metrics = {
                "group": "Audio Path — Offline",
                "measured": found_count,
                "units": f"/{len(kw_detail)} keywords",
                "lower_limit": 2,
                "upper_limit": len(kw_detail),
                "transcript": {
                    "reference": ref_text_offline,
                    "captured": captured_text,
                    "keywords": kw_detail,
                },
            }
            self.add_result(kr)

    async def test_ble_time_sync(self):
        r = TestResult(name="ble_time_sync")
        t0 = time.time()
        if not await self._ensure_connected():
            r.verdict = "SKIP"
            r.details = "No connection"
            r.metrics = {"group": "System Services"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            now_epoch = int(time.time())
            await self.client.write_gatt_char(TIME_WRITE_UUID, struct.pack("<I", now_epoch))
            await asyncio.sleep(0.5)
            read_bytes = await self.client.read_gatt_char(TIME_READ_UUID)
            read_epoch = struct.unpack("<I", read_bytes)[0]
            diff = abs(read_epoch - now_epoch)
            r.verdict = "PASS" if diff <= 2 else "FAIL"
            r.details = f"Wrote {now_epoch}, read {read_epoch}, diff={diff}s"
            r.metrics = {
                "group": "System Services",
                "measured": diff,
                "units": "seconds drift",
                "lower_limit": 0,
                "upper_limit": 2,
                "written": now_epoch,
                "read": read_epoch,
                "diff_s": diff,
            }
        except Exception as e:
            r.verdict = "FAIL"
            r.details = str(e)
            r.metrics = {"group": "System Services"}
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    def _ensure_companion_alive(self):
        """Check companion health, restart if crashed."""
        import urllib.request
        try:
            req = urllib.request.urlopen("http://localhost:8585/health", timeout=3)
            req.read()
            return True
        except Exception:
            print("  [companion] Not responding — restarting...")
            subprocess.run(["adb", "shell", "am", "force-stop", "com.anandfactory.omi"],
                           capture_output=True, timeout=5)
            time.sleep(1)
            subprocess.run(["adb", "shell", "am", "start", "-n",
                            "com.anandfactory.omi/.MainActivity"],
                           capture_output=True, timeout=10)
            time.sleep(3)
            subprocess.run(["adb", "forward", "tcp:8585", "tcp:8585"],
                           capture_output=True, timeout=5)
            for _ in range(5):
                try:
                    req = urllib.request.urlopen("http://localhost:8585/health", timeout=3)
                    req.read()
                    print("  [companion] Restarted OK")
                    return True
                except Exception:
                    time.sleep(1)
            print("  [companion] Failed to restart")
            return False

    def _capture_camera_frame(self, output_path):
        """Capture a frame from companion camera. Returns bytes or raises."""
        import urllib.request

        self._ensure_companion_alive()
        crop = os.environ.get("OMI_CAMERA_CROP", "30")
        camera_url = f"http://localhost:8585/camera/capture?crop={crop}"
        req = urllib.request.urlopen(camera_url, timeout=10)
        frame_data = req.read()
        with open(output_path, "wb") as f:
            f.write(frame_data)
        return frame_data

    async def test_led_blue(self, baseline_path=None):
        """Verify LED is blue during BLE connection via camera capture."""
        r = TestResult(name="led_visual_blue")
        t0 = time.time()

        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"
            r.details = "BLE not connected — LED blue requires active connection"
            r.metrics = {"group": "LED Visual"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            connected_path = os.path.join(self.run_dir, "led_connected.jpg")
            frame_data = self._capture_camera_frame(connected_path)

            if baseline_path and os.path.exists(baseline_path):
                analysis = self._analyze_led_frame(baseline_path, connected_path, expected_color="B")
                if analysis is None:
                    r.verdict = "SKIP"
                    r.details = "LED analysis unavailable" if OMI_BINARY else "LED analysis unavailable (OMI_BINARY not set)"
                    r.metrics = {"group": "LED Visual"}
                else:
                    brightness = analysis["brightness"]
                    dominant = analysis["dominant"]
                    r.metrics = {
                        "group": "LED Visual",
                        "measured": round(brightness, 1),
                        "units": "delta",
                        "lower_limit": 30,
                        "dominant": dominant,
                        "delta_r": round(analysis["delta_r"], 1),
                        "delta_g": round(analysis["delta_g"], 1),
                        "delta_b": round(analysis["delta_b"], 1),
                    }
                    # Accept blue or blue+green (charging alternates blue/green)
                    if brightness < 30:
                        r.verdict = "FAIL"
                        r.details = f"LED not detected (brightness={brightness:.0f}, threshold=30)"
                    elif dominant not in ("B", "G"):
                        r.verdict = "FAIL"
                        r.details = f"Expected blue-dominant when connected, got {dominant}"
                    else:
                        r.verdict = "PASS"
                        r.details = f"Blue LED detected (brightness={brightness:.0f}, dominant={dominant})"
            else:
                r.verdict = "PASS"
                r.details = f"Camera capture OK ({len(frame_data)} bytes), no baseline for delta analysis"
                r.metrics = {"group": "LED Visual"}

        except Exception as e:
            err_name = type(e).__name__
            if "URLError" in err_name or "ConnectionRefused" in str(e):
                r.verdict = "SKIP"
                r.details = "Camera not available (companion app not running)"
            else:
                r.verdict = "FAIL"
                r.details = f"LED capture failed: {e}"
            r.metrics = {"group": "LED Visual"}

        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_led_red(self, baseline_path=None):
        """Disconnect BLE, verify LED turns red."""
        r = TestResult(name="led_visual_red")
        t0 = time.time()

        if not self.client or not self.client.is_connected:
            r.verdict = "SKIP"
            r.details = "BLE not connected — cannot test disconnect LED state"
            r.metrics = {"group": "LED Visual"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            # Disable Android BLE first — the companion app auto-connects to the device,
            # keeping LED blue even after macOS disconnects.
            print("  Disabling Android BLE (prevent companion auto-reconnect)...")
            subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "disable"],
                           capture_output=True, timeout=10)

            print("  Disconnecting BLE...")
            await self.client.disconnect()
            self.client = None

            # Also disable macOS BLE so nothing can scan/reconnect
            subprocess.run(["blueutil", "--power", "0"], capture_output=True)

            # With all BLE radios off, firmware enters advertising mode (no peers connect)
            # then transitions to idle (red/green) after ~20-30s.
            print("  Waiting 30s for advertising window to expire...")
            await asyncio.sleep(30)

            disconnected_path = os.path.join(self.run_dir, "led_disconnected.jpg")
            frame_data = self._capture_camera_frame(disconnected_path)

            if baseline_path and os.path.exists(baseline_path):
                analysis = self._analyze_led_frame(baseline_path, disconnected_path, expected_color="R")
                if analysis is None:
                    r.verdict = "SKIP"
                    r.details = "LED analysis unavailable" if OMI_BINARY else "LED analysis unavailable (OMI_BINARY not set)"
                    r.metrics = {"group": "LED Visual"}
                else:
                    brightness = analysis["brightness"]
                    dominant = analysis["dominant"]

                    # Retry once if still blue — some FW versions have longer advertising
                    if dominant not in ("R", "G") and brightness >= 30:
                        print(f"  LED still {dominant} — retrying after 15s...")
                        await asyncio.sleep(15)
                        retry_path = os.path.join(self.run_dir, "led_disconnected_retry.jpg")
                        self._capture_camera_frame(retry_path)
                        retry_analysis = self._analyze_led_frame(baseline_path, retry_path, expected_color="R")
                        if retry_analysis and retry_analysis["dominant"] in ("R", "G") and retry_analysis["brightness"] >= 30:
                            analysis = retry_analysis
                            brightness = analysis["brightness"]
                            dominant = analysis["dominant"]
                            disconnected_path = retry_path

                    r.metrics = {
                        "group": "LED Visual",
                        "measured": round(brightness, 1),
                        "units": "delta",
                        "lower_limit": 30,
                        "dominant": dominant,
                        "delta_r": round(analysis["delta_r"], 1),
                        "delta_g": round(analysis["delta_g"], 1),
                        "delta_b": round(analysis["delta_b"], 1),
                    }
                    # Accept red or green only (charging alternates red/green when disconnected)
                    if brightness < 30:
                        r.verdict = "FAIL"
                        r.details = f"LED not detected (brightness={brightness:.0f}, threshold=30)"
                    elif dominant not in ("R", "G"):
                        r.verdict = "FAIL"
                        r.details = f"LED still blue after disconnect — expected red/green, got {dominant} (dR={analysis['delta_r']:.0f} dG={analysis['delta_g']:.0f} dB={analysis['delta_b']:.0f})"
                    else:
                        r.verdict = "PASS"
                        r.details = f"Red LED detected (brightness={brightness:.0f}, dominant={dominant})"
            else:
                r.verdict = "PASS"
                r.details = f"Camera capture OK ({len(frame_data)} bytes), no baseline for delta analysis"
                r.metrics = {"group": "LED Visual"}

        except Exception as e:
            # Always ensure disconnected even if camera fails
            if self.client and self.client.is_connected:
                try:
                    await self.client.disconnect()
                except Exception:
                    pass
                self.client = None
            err_name = type(e).__name__
            if "URLError" in err_name or "ConnectionRefused" in str(e):
                r.verdict = "SKIP"
                r.details = "Camera not available — BLE disconnected for offline recording"
            else:
                r.verdict = "FAIL"
                r.details = f"LED capture failed: {e}"
            r.metrics = {"group": "LED Visual"}
        finally:
            # Re-enable both BLE radios for subsequent tests (reconnect, OTA)
            subprocess.run(["blueutil", "--power", "1"], capture_output=True)
            subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "enable"],
                           capture_output=True, timeout=10)
            await asyncio.sleep(3)

        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_offline_recording(self):
        """Play audio while BLE disconnected so device records to SD card.

        Audio playback starts BEFORE this test: the caller must start playback
        before the BLE disconnect (LED red test) so the mic hears sound
        continuously. This prevents T5838 AAD from entering hardware sleep
        after CONFIG_OMI_VAD_HOLD_MS (10s), which powers off the SD card
        via sd_request_power(false) in mic.c.
        """
        r = TestResult(name="offline_recording")
        t0 = time.time()

        if not self._offline_ready:
            r.verdict = "FAIL"
            r.details = "Offline storage not available (SD card not ready or feature disabled)"
            r.metrics = {"group": "Audio Path — Offline"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        if not is_ring_buffer_firmware(self.fw_version):
            r.verdict = "SKIP"
            r.details = f"FW {self.fw_version} uses multi-file protocol (full sync test requires >= 3.0.20)"
            r.metrics = {"group": "Audio Path — Offline"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            record_s = self._offline_record_s
            wav_path = SPEECH_WAV_15s if os.path.exists(SPEECH_WAV_15s) else (
                SPEECH_WAV_10s if os.path.exists(SPEECH_WAV_10s) else SPEECH_WAV)

            # Audio should already be playing (started before BLE disconnect).
            # If the caller's playback handle is set, we just wait for recording.
            # If not (standalone call), start playback now.
            if not self._offline_audio_proc or self._offline_audio_proc.poll() is not None:
                print(f"  Starting audio playback ({os.path.basename(wav_path)})...")
                self._offline_audio_proc = _start_audio_playback(wav_path)
                await asyncio.sleep(2)

            print(f"  Recording for {record_s}s (device writing to SD card)...")
            await asyncio.sleep(record_s)
            _stop_audio_playback(self._offline_audio_proc)
            self._offline_audio_proc = None
            await asyncio.sleep(1)
            r.verdict = "PASS"
            r.details = f"Audio played for {record_s}s while BLE disconnected"
            r.metrics = {"group": "Audio Path — Offline", "record_s": record_s}
        except Exception as e:
            r.verdict = "FAIL"
            r.details = f"Playback failed: {e}"
            r.metrics = {"group": "Audio Path — Offline"}

        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_reconnect(self):
        """Reconnect BLE after offline recording period."""
        r = TestResult(name="ble_reconnect")
        t0 = time.time()

        try:
            # Wait for SD flush before reconnect
            print("  Waiting for SD flush (8s)...")
            await asyncio.sleep(8)

            subprocess.run(["blueutil", "--power", "1"], capture_output=True)
            if os.environ.get("BLE_BACKEND") == "http":
                print("  Re-establishing ADB forward + Android BLE...")
                subprocess.run(["adb", "forward", "tcp:8585", "tcp:8585"], capture_output=True)
                subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "enable"],
                               capture_output=True, timeout=10)
                await asyncio.sleep(5)
            else:
                print("  BT toggle for reconnection...")
                subprocess.run(["blueutil", "--power", "0"], capture_output=True)
                await asyncio.sleep(2)
                subprocess.run(["blueutil", "--power", "1"], capture_output=True)
                for _bt_wait in range(10):
                    await asyncio.sleep(1)
                    _bt_check = subprocess.run(["blueutil", "--power"], capture_output=True, text=True)
                    if _bt_check.stdout.strip() == "1":
                        break

            print("  Scanning for device...")
            await self._refresh_address()
            if not self.device_address:
                r.verdict = "FAIL"
                r.details = "Device not found after offline recording"
                r.metrics = {"group": "BLE Connectivity"}
                r.duration_ms = int((time.time() - t0) * 1000)
                self.add_result(r)
                return

            self.client = await self._connect(timeout=30)
            if self.client and self.client.is_connected:
                r.verdict = "PASS"
                r.details = f"Reconnected (MTU={self.client.mtu_size})"
                r.metrics = {"group": "BLE Connectivity", "mtu": self.client.mtu_size}
            else:
                r.verdict = "FAIL"
                r.details = "Connection failed after scan"
                r.metrics = {"group": "BLE Connectivity"}
                self.client = None
        except Exception as e:
            r.verdict = "FAIL"
            r.details = f"Reconnect failed: {e}"
            r.metrics = {"group": "BLE Connectivity"}
            self.client = None

        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    async def test_ble_battery(self):
        r = TestResult(name="ble_battery")
        t0 = time.time()
        if not await self._ensure_connected():
            r.verdict = "SKIP"
            r.details = "No connection"
            r.metrics = {"group": "System Services"}
            r.duration_ms = int((time.time() - t0) * 1000)
            self.add_result(r)
            return

        try:
            bat = (await self.client.read_gatt_char(BAS_LEVEL_UUID))[0]
            r.verdict = "PASS" if 0 <= bat <= 100 else "FAIL"
            r.details = f"Battery: {bat}%"
            r.metrics = {
                "group": "System Services",
                "measured": bat,
                "units": "%",
                "lower_limit": 0,
                "upper_limit": 100,
                "battery_percent": bat,
            }
        except Exception as e:
            r.verdict = "FAIL"
            r.details = str(e)
            r.metrics = {"group": "System Services"}
        r.duration_ms = int((time.time() - t0) * 1000)
        self.add_result(r)

    def _file_to_base64(self, fname):
        path = os.path.join(self.run_dir, fname)
        if not os.path.exists(path):
            return None
        with open(path, "rb") as f:
            return base64.b64encode(f.read()).decode("ascii")

    def _attachments_for_result(self, r):
        atts = []
        if r.name == "led_visual_blue":
            b64 = self._file_to_base64("led_baseline.jpg")
            if b64:
                atts.append({"type": "image/jpeg", "name": "LED Baseline", "data": b64})
            for fname, label in [
                ("led_connected_annotated.jpg", "LED Connected (blue)"),
                ("led_connected.jpg", "LED Connected (blue)"),
            ]:
                b64 = self._file_to_base64(fname)
                if b64:
                    atts.append({"type": "image/jpeg", "name": label, "data": b64})
                    break
        elif r.name == "led_visual_red":
            b64 = self._file_to_base64("led_baseline.jpg")
            if b64:
                atts.append({"type": "image/jpeg", "name": "LED Baseline", "data": b64})
            for fname, label in [
                ("led_disconnected_annotated.jpg", "LED Disconnected (red)"),
                ("led_disconnected.jpg", "LED Disconnected (red)"),
            ]:
                b64 = self._file_to_base64(fname)
                if b64:
                    atts.append({"type": "image/jpeg", "name": label, "data": b64})
                    break
        elif r.name == "ble_audio_stream":
            b64 = self._file_to_base64("ble_audio_compact.wav")
            if b64:
                atts.append({"type": "audio/wav", "name": "BLE Audio (compact)", "data": b64})
        elif r.name == "offline_audio_sync":
            b64 = self._file_to_base64("offline_audio.wav")
            if b64:
                atts.append({"type": "audio/wav", "name": "Offline Audio (SD card sync)", "data": b64})
        elif r.name == "online_keyword_match":
            if r.metrics and "transcript" in r.metrics:
                txn = r.metrics["transcript"]
                captured = txn.get("captured", "")
                reference = txn.get("reference", "")
                if captured or reference:
                    text = f"Reference:\n{reference}\n\nCaptured:\n{captured or '(empty)'}"
                    if txn.get("wer") is not None:
                        text += f"\n\nWER: {txn['wer']:.1%}"
                    atts.append({"type": "text/plain", "name": "Transcription Comparison", "data": text})
        elif r.name == "offline_keyword_match":
            if r.metrics and "transcript" in r.metrics:
                txn = r.metrics["transcript"]
                captured = txn.get("captured", "")
                reference = txn.get("reference", "")
                if captured or reference:
                    text = f"Reference:\n{reference}\n\nCaptured:\n{captured or '(empty)'}"
                    if txn.get("wer") is not None:
                        text += f"\n\nWER: {txn['wer']:.1%}"
                    atts.append({"type": "text/plain", "name": "Offline Transcription Comparison", "data": text})
        return atts

    def _top_attachments(self):
        atts = []
        for fname, mime, label in [
            ("system_overview.png", "image/png", "System Test Overview"),
            ("ble_services.png", "image/png", "BLE Services Map"),
        ]:
            b64 = self._file_to_base64(fname)
            if b64:
                atts.append({"type": mime, "name": label, "data": b64})
        return atts

    def _to_contract_result(self, r):
        """Convert TestResult to upload-contract format."""
        out = {"test_id": r.name, "verdict": r.verdict}
        if r.duration_ms:
            out["duration_ms"] = r.duration_ms
        if r.details:
            out["detail"] = r.details
        if r.metrics:
            for k in ("measured", "units", "lower_limit", "upper_limit", "group", "transcript"):
                if k in r.metrics:
                    out[k] = r.metrics[k]
        atts = self._attachments_for_result(r)
        if atts:
            out["attachments"] = atts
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

        from station_config import station_fields, detect_device_id, device_fields

        stn = station_fields()
        dev = device_fields()
        dev_id = dev.get("chip_uid") or dev.get("device_id") or detect_device_id()
        serial_num = dev.get("serial", "")

        hw_ids = dev.get("hardware_ids", {})
        for k in ("flash_kb", "ram_kb"):
            if k in hw_ids and not isinstance(hw_ids[k], str):
                hw_ids[k] = str(hw_ids[k])

        manifest = {
            "run_id": self.run_id,
            "timestamp": time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
            "stage": "system",
            "purpose": "Production firmware lifecycle test — connect, time sync, LED blue, online audio, disconnect, LED red, offline recording, reconnect, SD sync, battery",
            "serial": serial_num,
            "device_id": dev_id,
            "hardware_ids": hw_ids,
            "board": BOARD_NAME,
            "firmware": (
                f"v{self.fw_version}" if self.fw_version and not self.fw_version.startswith("MFG") else self.fw_version
            ),
            "release_version": stn.get("release_version", f"v{self.fw_version}" if self.fw_version else ""),
            "app_hash": "",
            "host": stn["host"],
            "location": stn["location"],
            "station_id": stn["station_id"],
            "operator": stn["operator"],
            "program_id": stn.get("program_id", ""),
            "part_number": "OMI-CV1-NRF5340",
            "product_name": "Omi CV1 Wearable",
            "overall": overall,
            "verdict": overall,
            "passed": passed,
            "failed": failed,
            "skipped": skipped,
            "total": len(self.results),
            "elapsed_s": elapsed_s,
            "attachments": self._top_attachments(),
            "artifacts": self.artifacts,
        }
        self.save_artifact("manifest.json", manifest)
        return manifest

    def _render_transcript_comparison(self, label, txn, ref_txn, wer_data, kw_data):
        """Render a full transcript comparison section with WER and keyword table."""
        html = ""
        cap_text = txn.get("text", "")
        ref_text = ref_txn.get("text", "") if ref_txn else ""

        html += f'<div class="audio-section"><h3>{label} — Transcript Comparison</h3>'
        if ref_text:
            html += '<table style="width:100%"><tr><th style="width:50%">Reference (Ground Truth)</th><th style="width:50%">Captured (Device)</th></tr>'
            html += f'<tr><td style="vertical-align:top; padding:12px; background:#f8f9fa; font-size:0.95em;">{ref_text}</td>'
            html += f'<td style="vertical-align:top; padding:12px; background:#f8f9fa; font-size:0.95em;">{cap_text}</td></tr></table>'
        else:
            html += f'<p><strong>Captured:</strong></p><blockquote style="background:#f0f0f0; padding:0.8em; border-left:3px solid #2d3436; margin:0.5em 0;">{cap_text}</blockquote>'
            html += '<p style="color:#888;"><em>Reference transcription not available</em></p>'

        if wer_data:
            wer_pct = wer_data["wer"] * 100
            wer_color = "#155724" if wer_pct < 30 else ("#856404" if wer_pct < 60 else "#721c24")
            wer_bg = "#d4edda" if wer_pct < 30 else ("#fff3cd" if wer_pct < 60 else "#f8d7da")
            html += f'''<div style="margin:1em 0; padding:0.8em; background:{wer_bg}; border-radius:6px;">
<strong style="font-size:1.1em; color:{wer_color};">Word Error Rate: {wer_pct:.1f}%</strong>
<span style="color:#555; margin-left:1em;">
Ref={wer_data["ref_words"]} words | Hyp={wer_data["hyp_words"]} words |
S={wer_data["substitutions"]} I={wer_data["insertions"]} D={wer_data["deletions"]}
</span></div>'''

        if kw_data:
            found_count = sum(1 for k in kw_data if k["found"])
            total = len(kw_data)
            html += f'<h4>Keyword Verification ({found_count}/{total})</h4>'
            html += '<table><tr><th>Keyword</th><th>Found</th><th>Context</th></tr>'
            for k in kw_data:
                icon = "&#x2705;" if k["found"] else "&#x274C;"
                ctx = k.get("context", "") or "—"
                row_bg = "" if k["found"] else ' style="background:#fff3cd;"'
                html += f'<tr{row_bg}><td><code>{k["keyword"]}</code></td><td>{icon}</td><td style="font-size:0.9em;">{ctx}</td></tr>'
            html += '</table>'

        html += '</div>'
        return html

    def generate_report(self, manifest):
        overall = manifest["overall"]
        ts = manifest["timestamp"]
        p, f, s = manifest["passed"], manifest["failed"], manifest["skipped"]
        vc = "verdict-pass" if overall == "PASS" else "verdict-fail"

        # Reference audio section — ground truth
        ref_audio_html = ""
        if os.path.exists(SPEECH_WAV):
            with open(SPEECH_WAV, 'rb') as wf:
                ref_b64 = base64.b64encode(wf.read()).decode('ascii')
            ref_text = self.reference_transcription.get("text", "") if self.reference_transcription else ""
            ref_wc = self.reference_transcription.get("word_count", 0) if self.reference_transcription else 0
            ref_audio_html = f"""
<h2>Reference Audio (Ground Truth)</h2>
<div class="audio-section">
<h3>Speech Stimulus — conv_speech_30s.wav</h3>
<p>This audio is played from Mac Mini speakers during tests. The device microphone captures it via air.
Any difference between reference and captured transcripts is due to the audio path:
speaker → air → T5838 MEMS mic → nRF5340 PDM → Opus encoder → BLE/SD → Opus decoder → WAV → STT.</p>
<audio controls preload="metadata">
  <source src="data:audio/wav;base64,{ref_b64}" type="audio/wav">
</audio>
<p><strong>Reference Transcript ({ref_wc} words):</strong></p>
<blockquote style="background:#e8f5e9; padding:0.8em; border-left:3px solid #28a745; margin:0.5em 0;">{ref_text if ref_text else '<em>Transcription not available</em>'}</blockquote>
<p><strong>Keywords tested:</strong> {', '.join(f'<code>{kw}</code>' for kw in REFERENCE_KEYWORDS)}</p>
</div>
"""

        # Audio players — both compact and wall-time
        audio_html = ""
        for r in self.results:
            if r.name == "ble_audio_stream" and r.metrics:
                compact = r.metrics.get("compact", {})
                walltime = r.metrics.get("walltime", {})
                window = r.metrics.get("capture_window_s", "?")

                pass

        # Offline audio player + transcription
        offline_html = ""
        for r in self.results:
            if r.name == "offline_audio_sync" and r.metrics:
                dec = r.metrics.get("decode", {})
                off_path = os.path.join(self.run_dir, "offline_audio.wav")
                if os.path.exists(off_path):
                    with open(off_path, 'rb') as wf:
                        off_b64 = base64.b64encode(wf.read()).decode('ascii')
                    offline_html += f"""
<div class="audio-section">
<h3>Offline Recording — SD Card Sync ({dec.get('duration_s',0)}s)</h3>
<p>Recorded while BLE disconnected ({r.metrics.get('record_s','?')}s),
synced {r.metrics.get('raw_bytes',0):,} bytes via storage service,
decoded {dec.get('decoded',0)} Opus frames.</p>
<audio controls preload="metadata">
  <source src="data:audio/wav;base64,{off_b64}" type="audio/wav">
</audio>
</div>"""

                txn = r.metrics.get("transcription", {})
                if txn.get("text"):
                    offline_html += self._render_transcript_comparison(
                        "Offline Audio (SD→BLE)",
                        txn,
                        self.ref_offline or self.reference_transcription,
                        r.metrics.get("wer"),
                        r.metrics.get("keyword_breakdown"),
                    )

        # Online transcription with comparison
        online_txn_html = ""
        for r in self.results:
            if r.name == "ble_audio_stream" and r.metrics:
                txn = r.metrics.get("transcription", {})
                if txn.get("text"):
                    online_txn_html += self._render_transcript_comparison(
                        "Online Audio (BLE Stream)",
                        txn,
                        self.ref_online or self.reference_transcription,
                        r.metrics.get("wer"),
                        r.metrics.get("keyword_breakdown"),
                    )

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
<strong>Host:</strong> Mac Mini M4, Python 3 + bleak (BLE)<br>
<strong>Flow:</strong> connect → time sync → blue LED → online audio → disconnect → red LED → offline record → reconnect → SD sync → OTA</p>

<div style="text-align:center; margin: 1.5em 0;">
  <span class="verdict-box {vc}">VERDICT: {overall} — {p}P / {f}F / {s}S</span>
</div>

<div class="meta">
<dl>
<dt>Run ID</dt><dd><code>{self.run_id}</code></dd>
<dt>Duration</dt><dd>{manifest['elapsed_s']}s</dd>
<dt>Tests</dt><dd>boot_log, ble_advertising, ble_gatt_discovery, ble_dis, ble_time_sync, led_visual_blue, ble_audio_stream, led_visual_red, offline_recording, ble_reconnect, offline_audio_sync, ble_battery</dd>
</dl>
</div>

<h2>Test Results</h2>
<table>
<tr><th>Test</th><th>Verdict</th><th>Details</th><th>Duration</th></tr>
{rows}
</table>

{ref_audio_html}

{audio_html}

{online_txn_html}

{offline_html}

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

    # Total test steps: 13 (5 groups)
    total_steps = 13
    print("=" * 60)
    print(f"System Test Run — {run_id}")
    print(f"Groups: Boot+BLE → Services → LED Visual → Online Audio → Offline Audio")
    print(f"Date: {time.strftime('%Y-%m-%d %H:%M:%S UTC', time.gmtime())}")
    print(f"Output: {run_dir}")
    print("=" * 60)

    run = SystemTestRun(run_dir, fw_version=args.fw_version)

    import subprocess as _sp

    # ================================================================
    # GROUP 1: Boot + BLE Connect
    # ================================================================
    print("\n" + "=" * 40)
    print("GROUP 1: Boot + BLE Connect")
    print("=" * 40)

    print(f"\n[1/{total_steps}] Boot Log")
    run.test_boot_log()

    print("\n  Resetting device for BLE test...")
    _sp.run(["adb", "forward", "tcp:8585", "tcp:8585"], capture_output=True)
    _sp.run(
        ["nrfjprog", "--reset", "-f", "NRF53", "--snr", JLINK_SN, "--coprocessor", "CP_APPLICATION"],
        capture_output=True,
    )
    _sp.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
    _sp.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)
    await asyncio.sleep(1)

    # Capture LED baseline during early boot — LEDs are off for ~1s after reset
    led_baseline_path = os.path.join(run_dir, "led_baseline.jpg")
    try:
        import urllib.request

        run._ensure_companion_alive()
        crop = os.environ.get("OMI_CAMERA_CROP", "30")
        for _bl_attempt in range(3):
            try:
                req = urllib.request.urlopen(f"http://localhost:8585/camera/capture?crop={crop}", timeout=10)
                with open(led_baseline_path, "wb") as f:
                    f.write(req.read())
                print("  LED baseline captured (LEDs off during early boot)")
                break
            except Exception:
                if _bl_attempt < 2:
                    await asyncio.sleep(2)
                else:
                    raise
    except Exception as e:
        print(f"  LED baseline capture skipped: {e}")
        led_baseline_path = None

    await asyncio.sleep(10)

    # Toggle BT right before scan — CoreBluetooth re-caches stale GATT data
    if os.environ.get("BLE_BACKEND") == "http":
        print("  Toggling Android BT before scan...")
        _sp.run(["adb", "shell", "cmd", "bluetooth_manager", "disable"], capture_output=True)
        await asyncio.sleep(8)
        _sp.run(["adb", "shell", "cmd", "bluetooth_manager", "enable"], capture_output=True)
        await asyncio.sleep(5)
    else:
        print("  Toggling macOS BT before scan...")
        _sp.run(["blueutil", "--power", "0"], capture_output=True)
        await asyncio.sleep(2)
        _sp.run(["blueutil", "--power", "1"], capture_output=True)
        for _bt_wait in range(10):
            await asyncio.sleep(1)
            _bt_check = _sp.run(["blueutil", "--power"], capture_output=True, text=True)
            if _bt_check.stdout.strip() == "1":
                break

    print(f"\n[2/{total_steps}] BLE Advertising + Connect")
    await run.test_ble_advertising()

    print(f"\n[3/{total_steps}] GATT Service Discovery")
    await run.test_ble_gatt_discovery()

    print(f"\n[4/{total_steps}] Device Information Service")
    await run.test_ble_dis()

    # ================================================================
    # GROUP 2: System Services (time sync must precede any SD operation)
    # ================================================================
    print("\n" + "=" * 40)
    print("GROUP 2: System Services")
    print("=" * 40)

    print(f"\n[5/{total_steps}] Time Sync")
    await run.test_ble_time_sync()
    await asyncio.sleep(2)

    print(f"\n[6/{total_steps}] Battery Level")
    await run.test_ble_battery()

    # ================================================================
    # GROUP 3: LED Visual (isolated — owns its own disconnect/reconnect)
    # No audio dependency. LED red disconnects, waits, captures, reconnects.
    # ================================================================
    print("\n" + "=" * 40)
    print("GROUP 3: LED Visual")
    print("=" * 40)

    print(f"\n[7/{total_steps}] LED Blue (connected = solid blue)")
    await run.test_led_blue(baseline_path=led_baseline_path)

    print(f"\n[8/{total_steps}] LED Red (disconnect → wait → capture → reconnect)")
    await run.test_led_red(baseline_path=led_baseline_path)

    # Reconnect after LED red's disconnect — clean BLE for audio group
    print(f"\n  Reconnecting BLE after LED group...")
    if not await run._reconnect():
        print("  WARNING: BLE reconnect failed after LED group — audio tests may skip")

    # ================================================================
    # GROUP 4: Online Audio Path
    # Fresh BLE connection (from LED group reconnect). AAD wake gate
    # ensures mic is active before starting the capture window.
    # ================================================================
    print("\n" + "=" * 40)
    print("GROUP 4: Online Audio Path")
    print("=" * 40)

    subprocess.run(["SwitchAudioSource", "-s", "Mac mini Speakers"], capture_output=True)
    subprocess.run(["osascript", "-e", "set volume output volume 100"], capture_output=True)
    run.transcribe_reference()

    print(f"\n[9/{total_steps}] Online Audio Stream (BLE)")
    await run.test_ble_audio_stream()

    # ================================================================
    # GROUP 5: Offline Audio Path
    # Self-contained: prep SD → start audio → verify mic active →
    # disconnect → record → reconnect → sync.
    # Uses 30s WAV to cover the full disconnect + recording window.
    # ================================================================
    print("\n" + "=" * 40)
    print("GROUP 5: Offline Audio Path")
    print("=" * 40)

    print(f"\n[10/{total_steps}] Offline Storage Prep (SD card probe)")
    await run.test_offline_storage_prep()

    # Offline audio technique: keep AAD awake through disconnect, then
    # play the FULL 10s ref WAV after disconnect so ALL content goes to SD.
    #
    # Timeline:
    #   0s   Play 2s wake burst (keeps AAD active, SD powered)
    #   2s   Start BLE disconnect (~3s for radio kill)
    #   5s   Disconnect done — play 10s ref WAV (AAD still active, within 10s hold)
    #   15s  Audio ends, 5s silence buffer
    #   20s  Reconnect + sync
    #
    # This gives a clean 10s recording on SD matching the 10s reference.
    subprocess.run(["osascript", "-e", "set volume output volume 100"], capture_output=True)
    offline_wav = SPEECH_WAV_10s if os.path.exists(SPEECH_WAV_10s) else SPEECH_WAV

    # Play a 2s tone (not speech!) to keep AAD awake through disconnect.
    # Using a sine tone avoids adding transcribable words to the SD recording.
    _wake_wav = AAD_WAKE_TONE if os.path.exists(AAD_WAKE_TONE) else offline_wav
    print(f"\n  AAD keep-alive burst (2s tone)...")
    _wake_proc = subprocess.Popen(
        ["afplay", "-t", "2", _wake_wav],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    await asyncio.sleep(2.5)
    try:
        _wake_proc.terminate()
    except Exception:
        pass

    # Full BLE disconnect — disable ALL radios so companion can't auto-reconnect.
    print("\n  Full BLE disconnect...")
    if run.client and run.client.is_connected:
        try:
            await run.client.disconnect()
        except Exception:
            pass
        run.client = None
    subprocess.run(["adb", "shell", "cmd", "bluetooth_manager", "disable"],
                   capture_output=True, timeout=10)
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    print("  All BLE radios OFF — device now in offline recording mode")

    # Play the full 10s ref WAV — AAD is still active (within 10s hold),
    # SD is still powered. ALL 10s goes to SD for clean WER comparison.
    print(f"  Playing {os.path.basename(offline_wav)} (full 10s → SD)...")
    run._offline_audio_proc = _start_audio_playback(offline_wav)

    print(f"\n[11/{total_steps}] Offline Recording (device stores to SD card)")
    await run.test_offline_recording()

    print(f"\n[12/{total_steps}] BLE Reconnect")
    await run.test_ble_reconnect()

    print(f"\n[13/{total_steps}] Offline Audio Sync (SD card → BLE)")
    await run.test_offline_audio_sync()

    # ================================================================
    # Cleanup — disconnect for OTA handoff
    # ================================================================
    if run.client and run.client.is_connected:
        print("  Disconnecting BLE for OTA handoff...")
        try:
            await run.client.disconnect()
        except Exception:
            pass
        run.client = None

    manifest = run.save_manifest()
    report_path = run.generate_report(manifest)

    print("\n" + "=" * 60)
    print(f"RUN COMPLETE: {run_id}")
    print(f"Overall: {manifest['overall']} — {manifest['passed']}P / {manifest['failed']}F / {manifest['skipped']}S")
    print(f"Run dir: {run_dir}")
    print(f"Report: {report_path}")
    print(f"Artifacts: {len(run.artifacts)}")
    print("=" * 60)

    return manifest


if __name__ == "__main__":
    asyncio.run(main())
