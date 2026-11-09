#!/usr/bin/env python3
"""
Omi CV1 — Comparative Audio Analysis.

Compares a source (reference) WAV against a DUT-recorded WAV across
every metric that matters for manufacturing mic validation:

  1. Cross-correlation (alignment + similarity)
  2. Frequency response (source vs recorded spectrum, per octave-band)
  3. SNR (using source as clean reference)
  4. THD (for pure-tone tests)
  5. Magnitude-Squared Coherence (frequency-domain correlation)
  6. Log-Spectral Distance (spectral shape distortion)
  7. Level / sensitivity (RMS ratio in dB)
  8. Bandwidth (-3dB rolloff point)

Usage:
    # Compare 1kHz tone: generated source vs mic recording
    python3 audio_comparative_analysis.py \\
        --source /tmp/ref_1khz.wav \\
        --recorded runs/DUT001_.../mic_1khz_tone_3s.wav \\
        --test-type tone --tone-freq 1000

    # Compare conversation: reference playback vs mic recording
    python3 audio_comparative_analysis.py \\
        --source assets/reference_conversation_30_40s.wav \\
        --recorded runs/DUT001_.../mic_conversation_5s.wav \\
        --test-type speech

    # Full suite: multiple pairs, single report
    python3 audio_comparative_analysis.py \\
        --pairs tone:1000:/tmp/ref_1khz.wav:runs/.../mic_1khz_tone.wav \\
        --pairs speech:0:assets/ref_conv.wav:runs/.../mic_conv.wav \\
        --output-dir runs/DUT001_.../audio_comparison \\
        --report runs/DUT001_.../audio_comparison_report.html

Output:
    JSON metrics + comparative spectrum charts + HTML report
"""

import argparse
import json
import math
import os
import struct
import sys
import wave
from datetime import datetime, timezone

try:
    import numpy as np
except ImportError:
    print("ERROR: pip install numpy", file=sys.stderr)
    sys.exit(1)

# Thresholds for acoustic coupling: speaker → air → MEMS mic → ADC.
# Level drops 25-40 dB through air. Coherence and LSD are computed on
# level-normalized signals so they measure spectral shape, not gain.
#
# WHAT EACH METRIC CATCHES:
#   xcorr     — dead mic (0.0), wrong PDM channel, broken clock
#   snr       — excessive self-noise, bad grounding, power supply coupling
#   thd       — clipping, PDM decimation distortion, nonlinearity
#   coherence — frequency-selective defects (rolloff, resonance, notch)
#   lsd       — spectral shape distortion vs reference
#   level_diff — sensitivity too low/high (mic gain, acoustic seal)
#   rms_min   — mic completely dead or gated to zero
PASS_THRESHOLDS = {
    "tone": {
        "xcorr_min": 0.70,
        "snr_db_min": 3.0,
        "thd_pct_max": 10.0,
        "coherence_norm_min": 0.30,
        "lsd_norm_max": 25.0,
        "level_diff_db_max": 45.0,
        "bandwidth_hz_min": 1500,
    },
    "speech": {
        "xcorr_min": 0.30,
        "snr_db_min": -5.0,
        "coherence_norm_min": 0.35,
        "lsd_norm_max": 20.0,
        "level_diff_db_max": 40.0,
        "rms_min": 200,
    },
    "sweep": {
        "xcorr_min": 0.30,
        "snr_db_min": 5.0,
        "coherence_norm_min": 0.20,
        "lsd_norm_max": 28.0,
        "level_diff_db_max": 45.0,
        "bandwidth_hz_min": 3000,
    },
}


def load_wav(path):
    with wave.open(path, "r") as wf:
        ch = wf.getnchannels()
        sw = wf.getsampwidth()
        sr = wf.getframerate()
        n = wf.getnframes()
        raw = wf.readframes(n)

    if sw == 2:
        samples = np.array(struct.unpack(f"<{n * ch}h", raw), dtype=np.float64)
    elif sw == 1:
        samples = np.array(struct.unpack(f"{n * ch}B", raw), dtype=np.float64) - 128.0
        samples *= 256.0
    else:
        raise ValueError(f"Unsupported sample width: {sw}")

    if ch > 1:
        samples = samples.reshape(-1, ch)[:, 0]

    return samples, sr


def resample(samples, sr_from, sr_to):
    if sr_from == sr_to:
        return samples
    ratio = sr_to / sr_from
    n_out = int(len(samples) * ratio)
    indices = np.arange(n_out) / ratio
    idx_floor = np.floor(indices).astype(int)
    idx_ceil = np.minimum(idx_floor + 1, len(samples) - 1)
    frac = indices - idx_floor
    return samples[idx_floor] * (1 - frac) + samples[idx_ceil] * frac


def align_signals(source, recorded, sr):
    """Cross-correlate to find time offset, return aligned segments."""
    n = min(len(source), len(recorded))
    src = source[:n]
    rec = recorded[:n]

    src_norm = src - np.mean(src)
    rec_norm = rec - np.mean(rec)

    fft_size = 1
    while fft_size < 2 * n:
        fft_size *= 2
    S = np.fft.rfft(src_norm, fft_size)
    R = np.fft.rfft(rec_norm, fft_size)
    xcorr = np.fft.irfft(S * np.conj(R), fft_size)

    max_lag = min(sr * 2, n // 2)  # max 2s lag
    search = np.concatenate([xcorr[:max_lag], xcorr[-max_lag:]])
    peak_idx = np.argmax(np.abs(search))

    if peak_idx < max_lag:
        lag = peak_idx
    else:
        lag = peak_idx - 2 * max_lag

    norm_factor = np.sqrt(np.sum(src_norm ** 2) * np.sum(rec_norm ** 2))
    xcorr_coeff = float(np.abs(search[peak_idx]) / norm_factor) if norm_factor > 0 else 0
    lag_ms = lag * 1000 / sr

    if lag > 0:
        src_aligned = source[lag:]
        rec_aligned = recorded[:len(src_aligned)]
    elif lag < 0:
        rec_aligned = recorded[-lag:]
        src_aligned = source[:len(rec_aligned)]
    else:
        min_len = min(len(source), len(recorded))
        src_aligned = source[:min_len]
        rec_aligned = recorded[:min_len]

    min_len = min(len(src_aligned), len(rec_aligned))
    return src_aligned[:min_len], rec_aligned[:min_len], xcorr_coeff, lag_ms


def compute_snr(source_aligned, recorded_aligned):
    """SNR using source as reference: noise = recorded - scaled_source."""
    src_power = np.sum(source_aligned ** 2)
    if src_power == 0:
        return 0.0

    scale = np.sum(source_aligned * recorded_aligned) / src_power
    noise = recorded_aligned - scale * source_aligned
    noise_power = np.sum(noise ** 2)
    signal_power = np.sum((scale * source_aligned) ** 2)
    if noise_power <= 0:
        return 60.0
    return float(10 * np.log10(signal_power / noise_power))


def compute_thd(samples, sr, fundamental_freq):
    """THD from recorded signal at a known fundamental frequency."""
    n = len(samples)
    window = np.hanning(n)
    fft = np.fft.rfft(samples * window)
    mags = np.abs(fft)
    freq_res = sr / n
    fund_bin = int(round(fundamental_freq / freq_res))

    search_range = max(3, int(50 / freq_res))
    lo = max(0, fund_bin - search_range)
    hi = min(len(mags), fund_bin + search_range + 1)
    fund_bin = lo + np.argmax(mags[lo:hi])
    fund_power = float(mags[fund_bin]) ** 2

    harm_power = 0.0
    for h in range(2, 8):
        h_bin = fund_bin * h
        if h_bin >= len(mags):
            break
        lo_h = max(0, h_bin - search_range)
        hi_h = min(len(mags), h_bin + search_range + 1)
        peak = np.max(mags[lo_h:hi_h])
        harm_power += float(peak) ** 2

    if fund_power <= 0:
        return 100.0
    return float(100.0 * math.sqrt(harm_power / fund_power))


def compute_coherence(source, recorded, sr, nperseg=1024):
    """Magnitude-Squared Coherence (Welch method)."""
    n = min(len(source), len(recorded))
    noverlap = nperseg // 2
    step = nperseg - noverlap
    n_segments = max(1, (n - nperseg) // step + 1)

    Pxx = np.zeros(nperseg // 2 + 1)
    Pyy = np.zeros(nperseg // 2 + 1)
    Pxy = np.zeros(nperseg // 2 + 1, dtype=complex)

    window = np.hanning(nperseg)
    for i in range(n_segments):
        start = i * step
        sx = source[start:start + nperseg] * window
        sy = recorded[start:start + nperseg] * window
        Sx = np.fft.rfft(sx)
        Sy = np.fft.rfft(sy)
        Pxx += np.abs(Sx) ** 2
        Pyy += np.abs(Sy) ** 2
        Pxy += Sx * np.conj(Sy)

    denom = Pxx * Pyy
    denom[denom == 0] = 1e-20
    coh = np.abs(Pxy) ** 2 / denom
    freqs = np.fft.rfftfreq(nperseg, 1 / sr)
    return freqs, coh


def compute_frequency_response(source, recorded, sr, nperseg=2048):
    """Transfer function H(f) = Pxy / Pxx — mic frequency response relative to source."""
    n = min(len(source), len(recorded))
    noverlap = nperseg // 2
    step = nperseg - noverlap
    n_segments = max(1, (n - nperseg) // step + 1)

    Pxx = np.zeros(nperseg // 2 + 1, dtype=complex)
    Pxy = np.zeros(nperseg // 2 + 1, dtype=complex)

    window = np.hanning(nperseg)
    for i in range(n_segments):
        start = i * step
        if start + nperseg > n:
            break
        sx = source[start:start + nperseg] * window
        sy = recorded[start:start + nperseg] * window
        Sx = np.fft.rfft(sx)
        Sy = np.fft.rfft(sy)
        Pxx += Sx * np.conj(Sx)
        Pxy += Sy * np.conj(Sx)

    Pxx_abs = np.abs(Pxx)
    Pxx_abs[Pxx_abs == 0] = 1e-20
    H = Pxy / Pxx_abs
    mag_db = 20 * np.log10(np.maximum(np.abs(H), 1e-10))
    phase_deg = np.angle(H, deg=True)
    freqs = np.fft.rfftfreq(nperseg, 1 / sr)
    return freqs, mag_db, phase_deg


def compute_lsd(source, recorded, sr, nperseg=1024):
    """Log-Spectral Distance (lower = more similar spectral shape)."""
    n = min(len(source), len(recorded))
    noverlap = nperseg // 2
    step = nperseg - noverlap
    n_segments = max(1, (n - nperseg) // step + 1)

    total_lsd = 0.0
    count = 0
    window = np.hanning(nperseg)

    for i in range(n_segments):
        start = i * step
        if start + nperseg > n:
            break
        sx = source[start:start + nperseg] * window
        sy = recorded[start:start + nperseg] * window
        Sx = np.abs(np.fft.rfft(sx)) ** 2
        Sy = np.abs(np.fft.rfft(sy)) ** 2
        Sx[Sx == 0] = 1e-20
        Sy[Sy == 0] = 1e-20
        diff = (10 * np.log10(Sy) - 10 * np.log10(Sx)) ** 2
        total_lsd += np.sqrt(np.mean(diff))
        count += 1

    return float(total_lsd / count) if count > 0 else 99.0


def compute_bandwidth(freqs, mag_db):
    """Find -3dB bandwidth from frequency response."""
    peak_db = np.max(mag_db)
    threshold = peak_db - 3.0
    above = mag_db >= threshold
    if not np.any(above):
        return 0.0
    indices = np.where(above)[0]
    return float(freqs[indices[-1]])


def octave_band_analysis(source, recorded, sr):
    """Compare energy in standard octave bands."""
    n = min(len(source), len(recorded))
    window = np.hanning(n)
    S_src = np.abs(np.fft.rfft(source[:n] * window))
    S_rec = np.abs(np.fft.rfft(recorded[:n] * window))
    freqs = np.fft.rfftfreq(n, 1 / sr)

    bands = [
        ("125 Hz", 88, 177),
        ("250 Hz", 177, 354),
        ("500 Hz", 354, 707),
        ("1 kHz", 707, 1414),
        ("2 kHz", 1414, 2828),
        ("4 kHz", 2828, 5657),
    ]

    results = []
    for name, lo, hi in bands:
        if hi > sr / 2:
            continue
        mask = (freqs >= lo) & (freqs < hi)
        src_energy = np.sum(S_src[mask] ** 2)
        rec_energy = np.sum(S_rec[mask] ** 2)
        if src_energy > 0 and rec_energy > 0:
            ratio_db = float(10 * np.log10(rec_energy / src_energy))
        else:
            ratio_db = -99.0
        results.append({
            "band": name, "lo_hz": lo, "hi_hz": hi,
            "source_energy_db": float(10 * np.log10(max(src_energy, 1e-20))),
            "recorded_energy_db": float(10 * np.log10(max(rec_energy, 1e-20))),
            "diff_db": ratio_db,
        })

    return results


def analyze_pair(source_path, recorded_path, test_type="tone", tone_freq=1000):
    """Run full comparative analysis on one source/recorded pair."""
    src_raw, src_sr = load_wav(source_path)
    rec_raw, rec_sr = load_wav(recorded_path)

    target_sr = min(src_sr, rec_sr)
    source = resample(src_raw, src_sr, target_sr) if src_sr != target_sr else src_raw
    recorded = resample(rec_raw, rec_sr, target_sr) if rec_sr != target_sr else rec_raw

    src_aligned, rec_aligned, xcorr_coeff, lag_ms = align_signals(source, recorded, target_sr)

    src_rms = float(np.sqrt(np.mean(src_aligned ** 2)))
    rec_rms = float(np.sqrt(np.mean(rec_aligned ** 2)))
    level_diff_db = float(20 * np.log10(rec_rms / src_rms)) if src_rms > 0 and rec_rms > 0 else -99

    snr_db = compute_snr(src_aligned, rec_aligned)

    thd_pct = None
    freq_accuracy_hz = None
    if test_type == "tone" and tone_freq > 0:
        thd_pct = compute_thd(rec_aligned, target_sr, tone_freq)
        # Verify recorded tone is at the expected frequency
        n_fft = len(rec_aligned)
        window = np.hanning(n_fft)
        rec_fft = np.abs(np.fft.rfft(rec_aligned * window))
        rec_freqs = np.fft.rfftfreq(n_fft, 1 / target_sr)
        peak_bin = np.argmax(rec_fft[10:]) + 10  # skip DC
        freq_accuracy_hz = float(rec_freqs[peak_bin])

    # Normalize levels before coherence/LSD so they measure shape, not gain
    src_rms_v = np.sqrt(np.mean(src_aligned ** 2))
    rec_rms_v = np.sqrt(np.mean(rec_aligned ** 2))
    src_norm = src_aligned / max(src_rms_v, 1e-10) * 1000
    rec_norm = rec_aligned / max(rec_rms_v, 1e-10) * 1000

    nperseg_coh = 2048 if test_type == "tone" else 1024
    coh_freqs, coherence = compute_coherence(src_norm, rec_norm, target_sr, nperseg=nperseg_coh)
    voice_mask = (coh_freqs >= 100) & (coh_freqs <= 4000)
    coherence_mean = float(np.mean(coherence[voice_mask])) if np.any(voice_mask) else 0

    fr_freqs, fr_mag_db, fr_phase_deg = compute_frequency_response(src_aligned, rec_aligned, target_sr)
    bandwidth_hz = compute_bandwidth(fr_freqs, fr_mag_db)

    lsd = compute_lsd(src_norm, rec_norm, target_sr)

    octave_bands = octave_band_analysis(src_aligned, rec_aligned, target_sr)

    thresholds = PASS_THRESHOLDS.get(test_type, PASS_THRESHOLDS["speech"])
    verdicts = {}
    verdicts["xcorr"] = "PASS" if xcorr_coeff >= thresholds["xcorr_min"] else "FAIL"
    verdicts["snr"] = "PASS" if snr_db >= thresholds["snr_db_min"] else "FAIL"
    verdicts["level"] = "PASS" if abs(level_diff_db) <= thresholds["level_diff_db_max"] else "FAIL"
    if thd_pct is not None and "thd_pct_max" in thresholds:
        verdicts["thd"] = "PASS" if thd_pct <= thresholds["thd_pct_max"] else "FAIL"
    # Coherence/LSD/bandwidth are only meaningful for broadband signals
    if test_type != "tone":
        verdicts["coherence"] = "PASS" if coherence_mean >= thresholds.get("coherence_norm_min", 0.1) else "FAIL"
        verdicts["lsd"] = "PASS" if lsd <= thresholds.get("lsd_norm_max", 30) else "FAIL"
    if "bandwidth_hz_min" in thresholds and test_type != "tone":
        verdicts["bandwidth"] = "PASS" if bandwidth_hz >= thresholds["bandwidth_hz_min"] else "FAIL"
    if "rms_min" in thresholds:
        verdicts["rms"] = "PASS" if rec_rms >= thresholds["rms_min"] else "FAIL"

    overall = "PASS" if all(v == "PASS" for v in verdicts.values()) else "FAIL"

    metrics = {
        "test_type": test_type,
        "source": os.path.basename(source_path),
        "recorded": os.path.basename(recorded_path),
        "sample_rate": target_sr,
        "source_samples": len(src_raw),
        "recorded_samples": len(rec_raw),
        "aligned_samples": len(src_aligned),
        "alignment": {
            "xcorr_coefficient": round(xcorr_coeff, 4),
            "lag_ms": round(lag_ms, 2),
            "verdict": verdicts["xcorr"],
        },
        "level": {
            "source_rms": round(src_rms, 1),
            "recorded_rms": round(rec_rms, 1),
            "diff_db": round(level_diff_db, 1),
            "source_dbfs": round(20 * np.log10(max(src_rms, 1) / 32768), 1),
            "recorded_dbfs": round(20 * np.log10(max(rec_rms, 1) / 32768), 1),
            "verdict": verdicts["level"],
        },
        "snr": {
            "value_db": round(snr_db, 1),
            "verdict": verdicts["snr"],
        },
        "coherence": {
            "mean_100_4000hz": round(coherence_mean, 4),
            "verdict": verdicts.get("coherence", "N/A"),
        },
        "spectral_distortion": {
            "log_spectral_distance": round(lsd, 2),
            "verdict": verdicts.get("lsd", "N/A"),
        },
        "bandwidth": {
            "neg3db_hz": round(bandwidth_hz, 0),
        },
        "octave_bands": octave_bands,
        "overall_verdict": overall,
        "verdicts": verdicts,
        "thresholds_applied": thresholds,
    }

    if thd_pct is not None:
        metrics["thd"] = {
            "value_pct": round(thd_pct, 2),
            "fundamental_hz": tone_freq,
            "verdict": verdicts.get("thd", "N/A"),
        }
    if freq_accuracy_hz is not None:
        freq_err = abs(freq_accuracy_hz - tone_freq)
        freq_verdict = "PASS" if freq_err <= 50 else "FAIL"
        verdicts["freq_accuracy"] = freq_verdict
        metrics["frequency_accuracy"] = {
            "expected_hz": tone_freq,
            "measured_hz": round(freq_accuracy_hz, 1),
            "error_hz": round(freq_err, 1),
            "verdict": freq_verdict,
        }

    spectra = {
        "fr_freqs": fr_freqs.tolist(),
        "fr_mag_db": fr_mag_db.tolist(),
        "fr_phase_deg": fr_phase_deg.tolist(),
        "coh_freqs": coh_freqs.tolist(),
        "coherence": coherence.tolist(),
        "src_aligned": src_aligned,
        "rec_aligned": rec_aligned,
    }

    return metrics, spectra


def generate_comparison_chart(all_results, output_path):
    """Generate a multi-panel comparison chart for all test pairs."""
    try:
        import matplotlib
        matplotlib.use("Agg")
        import matplotlib.pyplot as plt
    except ImportError:
        print("WARNING: matplotlib not available, skipping chart", file=sys.stderr)
        return

    n_pairs = len(all_results)
    fig, axes = plt.subplots(n_pairs, 4, figsize=(20, 5 * n_pairs), facecolor="#0d1117")
    if n_pairs == 1:
        axes = [axes]

    for row, (metrics, spectra) in enumerate(all_results):
        src = spectra["src_aligned"]
        rec = spectra["rec_aligned"]
        sr = metrics["sample_rate"]
        label = f"{metrics['test_type'].upper()}: {metrics['source']} vs {metrics['recorded']}"

        # Col 0: Waveform overlay
        ax = axes[row][0]
        ax.set_facecolor("#161b22")
        t = np.arange(min(len(src), sr * 2)) / sr  # first 2s
        n_show = len(t)
        src_norm = src[:n_show] / max(np.max(np.abs(src[:n_show])), 1)
        rec_norm = rec[:n_show] / max(np.max(np.abs(rec[:n_show])), 1)
        ax.plot(t, src_norm, color="#58a6ff", linewidth=0.3, alpha=0.7, label="Source")
        ax.plot(t, rec_norm, color="#f85149", linewidth=0.3, alpha=0.7, label="Recorded")
        ax.set_title(f"Waveform — {label}", color="#79c0ff", fontsize=9)
        ax.legend(fontsize=7, loc="upper right", facecolor="#161b22", edgecolor="#30363d",
                  labelcolor="#c9d1d9")
        ax.tick_params(colors="#8b949e", labelsize=7)
        ax.set_xlabel("Time (s)", color="#8b949e", fontsize=7)

        # Col 1: Spectrum overlay
        ax = axes[row][1]
        ax.set_facecolor("#161b22")
        n_fft = min(len(src), len(rec))
        win = np.hanning(n_fft)
        S_src = 20 * np.log10(np.maximum(np.abs(np.fft.rfft(src[:n_fft] * win)) / (n_fft / 2), 1e-10))
        S_rec = 20 * np.log10(np.maximum(np.abs(np.fft.rfft(rec[:n_fft] * win)) / (n_fft / 2), 1e-10))
        freqs = np.fft.rfftfreq(n_fft, 1 / sr)
        ax.plot(freqs, S_src, color="#58a6ff", linewidth=0.5, alpha=0.8, label="Source")
        ax.plot(freqs, S_rec, color="#f85149", linewidth=0.5, alpha=0.8, label="Recorded")
        ax.set_xlim(0, sr / 2)
        ax.set_ylim(-60, 60)
        ax.set_title("Spectrum Overlay", color="#79c0ff", fontsize=9)
        ax.legend(fontsize=7, loc="upper right", facecolor="#161b22", edgecolor="#30363d",
                  labelcolor="#c9d1d9")
        ax.tick_params(colors="#8b949e", labelsize=7)
        ax.set_xlabel("Frequency (Hz)", color="#8b949e", fontsize=7)

        # Col 2: Frequency response (transfer function)
        ax = axes[row][2]
        ax.set_facecolor("#161b22")
        fr_freqs = np.array(spectra["fr_freqs"])
        fr_mag = np.array(spectra["fr_mag_db"])
        ax.plot(fr_freqs, fr_mag, color="#3fb950", linewidth=0.8)
        ax.axhline(y=0, color="#8b949e", linewidth=0.3, linestyle="--")
        ax.axhline(y=-3, color="#f85149", linewidth=0.3, linestyle="--", alpha=0.5)
        ax.set_xlim(0, sr / 2)
        ax.set_ylim(-40, 20)
        ax.set_title("Frequency Response H(f)", color="#79c0ff", fontsize=9)
        ax.tick_params(colors="#8b949e", labelsize=7)
        ax.set_xlabel("Frequency (Hz)", color="#8b949e", fontsize=7)
        ax.set_ylabel("Magnitude (dB)", color="#8b949e", fontsize=7)

        # Col 3: Coherence
        ax = axes[row][3]
        ax.set_facecolor("#161b22")
        coh_freqs = np.array(spectra["coh_freqs"])
        coh = np.array(spectra["coherence"])
        ax.plot(coh_freqs, coh, color="#d2a8ff", linewidth=0.8)
        ax.axhline(y=0.5, color="#f85149", linewidth=0.3, linestyle="--", alpha=0.5)
        ax.set_xlim(0, sr / 2)
        ax.set_ylim(0, 1.05)
        ax.set_title(f"Coherence (mean={metrics['coherence']['mean_100_4000hz']:.3f})",
                     color="#79c0ff", fontsize=9)
        ax.tick_params(colors="#8b949e", labelsize=7)
        ax.set_xlabel("Frequency (Hz)", color="#8b949e", fontsize=7)
        ax.set_ylabel("MSC", color="#8b949e", fontsize=7)

    plt.tight_layout()
    plt.savefig(output_path, dpi=150, facecolor="#0d1117")
    plt.close()
    print(f"Chart saved: {output_path}")


def generate_html_report(all_metrics, chart_path, output_path):
    """Generate self-contained HTML comparison report."""
    import base64

    chart_b64 = ""
    if chart_path and os.path.exists(chart_path):
        with open(chart_path, "rb") as f:
            chart_b64 = base64.b64encode(f.read()).decode()

    html = ['<!DOCTYPE html><html><head><meta charset="utf-8">']
    html.append('<title>Omi CV1 — Audio Comparative Analysis</title>')
    html.append('''<style>
*{margin:0;padding:0;box-sizing:border-box}
body{background:#0d1117;color:#c9d1d9;font:13px/1.6 'SF Mono',Monaco,Menlo,monospace;padding:20px}
h1{color:#58a6ff;font-size:18px;margin-bottom:4px}
h2{color:#79c0ff;font-size:14px;margin:16px 0 8px;border-bottom:1px solid #21262d;padding-bottom:4px}
h3{color:#8b949e;font-size:12px;margin:12px 0 4px}
.pass{color:#3fb950;font-weight:bold}.fail{color:#f85149;font-weight:bold}
.verdict-box{display:inline-block;padding:4px 12px;border-radius:4px;font-size:14px;font-weight:bold;margin:8px 0}
.verdict-pass{background:#0d421f;border:1px solid #3fb950;color:#3fb950}
.verdict-fail{background:#421f1f;border:1px solid #f85149;color:#f85149}
table{border-collapse:collapse;width:100%;margin:8px 0}
th,td{padding:4px 8px;border:1px solid #21262d;text-align:left;font-size:12px}
th{background:#161b22;color:#8b949e}
.metric-val{color:#d2a8ff;font-weight:bold}
.threshold{color:#8b949e;font-size:10px}
.band-bar{display:inline-block;height:12px;background:#58a6ff;border-radius:2px;vertical-align:middle}
.pair{background:#161b22;border:1px solid #21262d;border-radius:6px;padding:12px;margin:12px 0}
img{max-width:100%;border-radius:6px;margin:12px 0}
.ts{color:#484f58;font-size:11px}
</style></head><body>''')

    ts = datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC")
    html.append(f'<h1>Omi CV1 — Audio Comparative Analysis</h1>')
    html.append(f'<div class="ts">{ts}</div>')

    overall_pass = all(m["overall_verdict"] == "PASS" for m in all_metrics)
    vclass = "verdict-pass" if overall_pass else "verdict-fail"
    html.append(f'<div class="verdict-box {vclass}">{"ALL PASS" if overall_pass else "FAIL"}</div>')

    # Summary table
    html.append('<h2>Summary</h2><table>')
    html.append('<tr><th>Test</th><th>Source</th><th>Recorded</th>'
                '<th>X-Corr</th><th>SNR</th><th>THD</th>'
                '<th>Coherence</th><th>LSD</th><th>Level Diff</th><th>Verdict</th></tr>')
    for m in all_metrics:
        v = m["overall_verdict"]
        vc = "pass" if v == "PASS" else "fail"
        thd = f"{m['thd']['value_pct']:.1f}%" if "thd" in m else "—"
        html.append(f'<tr>'
                     f'<td>{m["test_type"]}</td>'
                     f'<td>{m["source"]}</td>'
                     f'<td>{m["recorded"]}</td>'
                     f'<td>{m["alignment"]["xcorr_coefficient"]:.3f}</td>'
                     f'<td>{m["snr"]["value_db"]:.1f} dB</td>'
                     f'<td>{thd}</td>'
                     f'<td>{m["coherence"]["mean_100_4000hz"]:.3f}</td>'
                     f'<td>{m["spectral_distortion"]["log_spectral_distance"]:.1f}</td>'
                     f'<td>{m["level"]["diff_db"]:.1f} dB</td>'
                     f'<td class="{vc}">{v}</td>'
                     f'</tr>')
    html.append('</table>')

    # Chart
    if chart_b64:
        html.append('<h2>Comparative Spectra</h2>')
        html.append(f'<img src="data:image/png;base64,{chart_b64}" />')

    # Detailed per-pair results
    for i, m in enumerate(all_metrics):
        html.append(f'<div class="pair">')
        html.append(f'<h2>Test {i+1}: {m["test_type"].upper()} — {m["source"]} vs {m["recorded"]}</h2>')

        html.append('<table>')
        html.append('<tr><th>Metric</th><th>Value</th><th>Threshold</th><th>Verdict</th></tr>')

        rows = [
            ("Cross-correlation", f'{m["alignment"]["xcorr_coefficient"]:.4f}',
             f'≥ {m["thresholds_applied"].get("xcorr_min", "—")}', m["verdicts"]["xcorr"]),
            ("Alignment lag", f'{m["alignment"]["lag_ms"]:.1f} ms', "—", "—"),
            ("SNR (ref-based)", f'{m["snr"]["value_db"]:.1f} dB',
             f'≥ {m["thresholds_applied"].get("snr_db_min", "—")} dB', m["verdicts"]["snr"]),
            ("Coherence (100-4kHz)", f'{m["coherence"]["mean_100_4000hz"]:.4f}',
             f'≥ {m["thresholds_applied"].get("coherence_norm_min", "—")}',
             m["verdicts"].get("coherence", "N/A")),
            ("Log-Spectral Distance", f'{m["spectral_distortion"]["log_spectral_distance"]:.2f}',
             f'≤ {m["thresholds_applied"].get("lsd_norm_max", "—")}',
             m["verdicts"].get("lsd", "N/A")),
            ("Level diff (rec-src)", f'{m["level"]["diff_db"]:.1f} dB',
             f'≤ ±{m["thresholds_applied"].get("level_diff_db_max", "—")} dB', m["verdicts"]["level"]),
            ("Source RMS", f'{m["level"]["source_rms"]:.0f} ({m["level"]["source_dbfs"]:.1f} dBFS)', "—", "—"),
            ("Recorded RMS", f'{m["level"]["recorded_rms"]:.0f} ({m["level"]["recorded_dbfs"]:.1f} dBFS)', "—", "—"),
            ("Bandwidth (-3dB)", f'{m["bandwidth"]["neg3db_hz"]:.0f} Hz', "—",
             m["verdicts"].get("bandwidth", "—")),
        ]
        if "thd" in m:
            rows.insert(3, ("THD", f'{m["thd"]["value_pct"]:.2f}%',
                            f'≤ {m["thresholds_applied"].get("thd_pct_max", "—")}%',
                            m["thd"]["verdict"]))

        for name, val, thresh, vd in rows:
            vc = "pass" if vd == "PASS" else "fail" if vd == "FAIL" else ""
            html.append(f'<tr><td>{name}</td><td class="metric-val">{val}</td>'
                        f'<td class="threshold">{thresh}</td>'
                        f'<td class="{vc}">{vd}</td></tr>')
        html.append('</table>')

        # Octave band analysis
        if m.get("octave_bands"):
            html.append('<h3>Octave Band Energy Comparison</h3><table>')
            html.append('<tr><th>Band</th><th>Source (dB)</th><th>Recorded (dB)</th>'
                        '<th>Difference</th><th>Visual</th></tr>')
            for band in m["octave_bands"]:
                diff = band["diff_db"]
                bar_w = max(1, min(100, int(50 + diff)))
                color = "#3fb950" if abs(diff) < 6 else "#f0883e" if abs(diff) < 12 else "#f85149"
                html.append(f'<tr><td>{band["band"]}</td>'
                            f'<td>{band["source_energy_db"]:.1f}</td>'
                            f'<td>{band["recorded_energy_db"]:.1f}</td>'
                            f'<td style="color:{color}">{diff:+.1f} dB</td>'
                            f'<td><div class="band-bar" style="width:{bar_w}px;background:{color}"></div></td>'
                            f'</tr>')
            html.append('</table>')

        html.append('</div>')

    html.append('</body></html>')

    with open(output_path, "w") as f:
        f.write("\n".join(html))
    print(f"Report saved: {output_path}")


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 comparative audio analysis")
    parser.add_argument("--source", help="Source (reference) WAV path")
    parser.add_argument("--recorded", help="Recorded (DUT) WAV path")
    parser.add_argument("--test-type", choices=["tone", "speech", "sweep"], default="tone")
    parser.add_argument("--tone-freq", type=int, default=1000)
    parser.add_argument("--pairs", action="append",
                        help="type:freq:source_path:recorded_path (repeatable)")
    parser.add_argument("--output-dir", help="Directory for output files")
    parser.add_argument("--report", help="HTML report output path")
    parser.add_argument("--chart", help="Chart PNG output path")
    parser.add_argument("--json-output", help="JSON metrics output path")
    args = parser.parse_args()

    pairs = []
    if args.pairs:
        for p in args.pairs:
            parts = p.split(":")
            if len(parts) >= 4:
                pairs.append({
                    "type": parts[0], "freq": int(parts[1]),
                    "source": parts[2], "recorded": parts[3],
                })
    elif args.source and args.recorded:
        pairs.append({
            "type": args.test_type, "freq": args.tone_freq,
            "source": args.source, "recorded": args.recorded,
        })
    else:
        parser.error("Provide --source + --recorded, or --pairs")

    out_dir = args.output_dir or os.path.dirname(args.report or args.chart or pairs[0]["recorded"])
    os.makedirs(out_dir, exist_ok=True)

    all_results = []
    all_metrics = []
    for pair in pairs:
        print(f"\n{'='*60}")
        print(f"Analyzing: {pair['type']} — {os.path.basename(pair['source'])} vs {os.path.basename(pair['recorded'])}")
        print(f"{'='*60}")

        metrics, spectra = analyze_pair(pair["source"], pair["recorded"],
                                        test_type=pair["type"], tone_freq=pair["freq"])
        all_results.append((metrics, spectra))
        all_metrics.append(metrics)

        v = metrics["overall_verdict"]
        print(f"  Alignment: xcorr={metrics['alignment']['xcorr_coefficient']:.4f}  "
              f"lag={metrics['alignment']['lag_ms']:.1f}ms")
        print(f"  SNR:       {metrics['snr']['value_db']:.1f} dB")
        if "thd" in metrics:
            print(f"  THD:       {metrics['thd']['value_pct']:.2f}%")
        print(f"  Coherence: {metrics['coherence']['mean_100_4000hz']:.4f}")
        print(f"  LSD:       {metrics['spectral_distortion']['log_spectral_distance']:.2f}")
        print(f"  Level:     {metrics['level']['diff_db']:.1f} dB  "
              f"(src={metrics['level']['source_rms']:.0f} rec={metrics['level']['recorded_rms']:.0f})")
        print(f"  Bandwidth: {metrics['bandwidth']['neg3db_hz']:.0f} Hz")
        print(f"  VERDICT:   {v}")

    chart_path = args.chart or os.path.join(out_dir, "audio_comparison_chart.png")
    generate_comparison_chart(all_results, chart_path)

    json_path = args.json_output or os.path.join(out_dir, "audio_comparison_metrics.json")
    with open(json_path, "w") as f:
        json.dump(all_metrics, f, indent=2, default=str)
    print(f"Metrics saved: {json_path}")

    report_path = args.report or os.path.join(out_dir, "audio_comparison_report.html")
    generate_html_report(all_metrics, chart_path, report_path)

    overall = "PASS" if all(m["overall_verdict"] == "PASS" for m in all_metrics) else "FAIL"
    print(f"\n{'='*60}")
    print(f"OVERALL: {overall}")
    print(f"{'='*60}")
    return 0 if overall == "PASS" else 1


if __name__ == "__main__":
    sys.exit(main())
