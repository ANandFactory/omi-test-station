#!/usr/bin/env python3
"""Opus wall-time decoder — reconstructs full-duration audio with silence for gaps.

Two output modes:
  1. AAD mode (compact): only decoded Opus frames, no silence padding
  2. Wall-time mode: full duration WAV with silence inserted for AAD gaps

Each Opus frame = 320 samples @ 16 kHz = 20ms of audio.
"""
import struct
import time
import wave

import numpy as np
import opuslib

OPUS_SAMPLE_RATE = 16000
OPUS_CHANNELS = 1
OPUS_FRAME_SAMPLES = 320
OPUS_FRAME_DURATION_S = OPUS_FRAME_SAMPLES / OPUS_SAMPLE_RATE  # 0.02s = 20ms


def decode_compact(opus_frames, output_path):
    """AAD mode — decode only received frames, no silence padding.
    Returns dict with stats."""
    decoder = opuslib.Decoder(OPUS_SAMPLE_RATE, OPUS_CHANNELS)
    pcm_chunks = []
    decoded = 0
    errors = 0

    for frame in opus_frames:
        try:
            pcm = decoder.decode(frame, OPUS_FRAME_SAMPLES)
            pcm_chunks.append(pcm)
            decoded += 1
        except Exception:
            errors += 1

    if not pcm_chunks:
        return {"mode": "compact", "decoded": 0, "errors": errors, "duration_s": 0}

    with wave.open(output_path, 'wb') as wf:
        wf.setnchannels(OPUS_CHANNELS)
        wf.setsampwidth(2)
        wf.setframerate(OPUS_SAMPLE_RATE)
        for pcm in pcm_chunks:
            wf.writeframes(pcm)

    duration = decoded * OPUS_FRAME_DURATION_S
    return {
        "mode": "compact",
        "decoded": decoded,
        "errors": errors,
        "duration_s": round(duration, 2),
        "file": output_path,
        "size_bytes": __import__('os').path.getsize(output_path),
    }


def decode_walltime(opus_frames, timestamps, output_path, capture_start_ts=None, capture_end_ts=None):
    """Wall-time mode — full duration WAV with silence for AAD gaps.

    Args:
        opus_frames: list of raw Opus frame bytes
        timestamps: list of monotonic timestamps (one per frame), same length as opus_frames
        output_path: where to write the WAV
        capture_start_ts: monotonic timestamp when capture started (for leading silence)
        capture_end_ts: monotonic timestamp when capture ended (for trailing silence)

    Returns dict with detailed stats.
    """
    if not opus_frames or not timestamps:
        return {"mode": "walltime", "decoded": 0, "errors": 0, "duration_s": 0,
                "silence_s": 0, "audio_s": 0, "gaps": 0}

    decoder = opuslib.Decoder(OPUS_SAMPLE_RATE, OPUS_CHANNELS)

    # Determine timeline bounds
    first_ts = timestamps[0]
    last_ts = timestamps[-1]

    if capture_start_ts is None:
        capture_start_ts = first_ts
    if capture_end_ts is None:
        # End = last frame timestamp + one frame duration
        capture_end_ts = last_ts + OPUS_FRAME_DURATION_S

    total_duration = capture_end_ts - capture_start_ts
    total_samples = int(total_duration * OPUS_SAMPLE_RATE)

    # Pre-fill with silence
    pcm_buffer = np.zeros(total_samples, dtype=np.int16)

    decoded = 0
    errors = 0
    gaps = []  # list of (start_s, end_s) silence gaps
    audio_regions = []  # list of (start_s, end_s) audio regions

    prev_end_s = 0  # end of previous frame relative to capture start

    for i, (frame, ts) in enumerate(zip(opus_frames, timestamps)):
        # Time offset from capture start
        offset_s = ts - capture_start_ts
        sample_offset = int(offset_s * OPUS_SAMPLE_RATE)

        # Detect gap before this frame
        if i == 0 and offset_s > OPUS_FRAME_DURATION_S * 1.5:
            gaps.append((0, offset_s))
        elif i > 0:
            gap = offset_s - prev_end_s
            if gap > OPUS_FRAME_DURATION_S * 1.5:  # >30ms gap = silence
                gaps.append((prev_end_s, offset_s))

        # Decode frame
        try:
            pcm = decoder.decode(frame, OPUS_FRAME_SAMPLES)
            pcm_array = np.frombuffer(pcm, dtype=np.int16)

            # Place in buffer at correct position
            end_offset = min(sample_offset + OPUS_FRAME_SAMPLES, total_samples)
            n_copy = end_offset - sample_offset
            if sample_offset >= 0 and n_copy > 0:
                pcm_buffer[sample_offset:end_offset] = pcm_array[:n_copy]

            decoded += 1
            frame_end_s = offset_s + OPUS_FRAME_DURATION_S
            audio_regions.append((offset_s, frame_end_s))
            prev_end_s = frame_end_s
        except Exception:
            errors += 1
            prev_end_s = offset_s + OPUS_FRAME_DURATION_S

    # Trailing silence gap
    if prev_end_s < total_duration - OPUS_FRAME_DURATION_S:
        gaps.append((prev_end_s, total_duration))

    # Write WAV
    with wave.open(output_path, 'wb') as wf:
        wf.setnchannels(OPUS_CHANNELS)
        wf.setsampwidth(2)
        wf.setframerate(OPUS_SAMPLE_RATE)
        wf.writeframes(pcm_buffer.tobytes())

    audio_s = decoded * OPUS_FRAME_DURATION_S
    silence_s = total_duration - audio_s

    return {
        "mode": "walltime",
        "decoded": decoded,
        "errors": errors,
        "duration_s": round(total_duration, 2),
        "audio_s": round(audio_s, 2),
        "silence_s": round(silence_s, 2),
        "audio_pct": round(audio_s / total_duration * 100, 1) if total_duration > 0 else 0,
        "gaps": len(gaps),
        "gap_details": [{"start_s": round(s, 2), "end_s": round(e, 2),
                         "duration_s": round(e - s, 2)} for s, e in gaps],
        "file": output_path,
        "size_bytes": __import__('os').path.getsize(output_path),
    }


class WalltimeAudioCapture:
    """BLE notification handler that records both Opus data and timestamps.
    Use with bleak's start_notify callback."""

    def __init__(self):
        self.opus_frames = []
        self.timestamps = []
        self.frame_meta = []
        self.capture_start = None
        self.capture_end = None

    def start(self):
        """Mark capture start time."""
        self.capture_start = time.monotonic()

    def reset(self):
        """Clear accumulated frames and restart capture timer."""
        self.opus_frames.clear()
        self.timestamps.clear()
        self.frame_meta.clear()
        self.capture_start = time.monotonic()
        self.capture_end = None

    def stop(self):
        """Mark capture end time."""
        self.capture_end = time.monotonic()

    def notification_handler(self, sender, data):
        """BLE notification callback — saves raw Opus + timestamp."""
        ts = time.monotonic()
        if len(data) > 3:
            pkt_id = struct.unpack_from("<H", data, 0)[0]
            opus_data = bytes(data[3:])
            self.opus_frames.append(opus_data)
            self.timestamps.append(ts)
            self.frame_meta.append({
                "pkt_id": pkt_id,
                "size": len(opus_data),
                "ts": ts,
            })

    def decode_both(self, compact_path, walltime_path):
        """Decode to both compact and wall-time WAV files.
        Returns (compact_info, walltime_info)."""
        compact_info = decode_compact(self.opus_frames, compact_path)
        walltime_info = decode_walltime(
            self.opus_frames, self.timestamps, walltime_path,
            capture_start_ts=self.capture_start,
            capture_end_ts=self.capture_end,
        )
        return compact_info, walltime_info

    @property
    def frame_count(self):
        return len(self.opus_frames)

    def build_ble_result(self):
        """Build BLE capture result dict (compatible with existing code)."""
        n = len(self.frame_meta)
        if n == 0:
            return {"verdict": "FAIL", "total_frames": 0, "details": "No frames"}

        elapsed = self.frame_meta[-1]["ts"] - self.frame_meta[0]["ts"] if n > 1 else 1.0
        fps = (n - 1) / elapsed if elapsed > 0 and n > 1 else 0
        sizes = [f["size"] for f in self.frame_meta]

        pkt_ids = [f["pkt_id"] for f in self.frame_meta]
        expected_ids = list(range(pkt_ids[0], pkt_ids[0] + n))
        missing = set(expected_ids) - set(pkt_ids)

        return {
            "total_frames": n,
            "fps": round(fps, 1),
            "avg_frame_bytes": round(sum(sizes) / n, 1),
            "min_frame_bytes": min(sizes),
            "max_frame_bytes": max(sizes),
            "missing_packets": len(missing),
            "sequential": pkt_ids == sorted(pkt_ids),
            "elapsed_s": round(elapsed, 2),
        }
