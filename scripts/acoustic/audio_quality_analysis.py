#!/usr/bin/env python3
"""Audio quality/integrity analysis — compare captured audio against original.

Compares:
  1. Waveform alignment via cross-correlation (time-domain)
  2. SNR (signal-to-noise ratio)
  3. Spectral similarity (frequency-domain correlation)
  4. PESQ-like perceptual metrics (spectral distortion)
  5. Frame-level integrity statistics
  6. Generates comparison plots and HTML report

Usage:
    python3 audio_quality_analysis.py --reference /tmp/conv_speech.wav \
        --captured /tmp/mic_to_ble_audio.wav /tmp/sd_to_ble_audio.wav /tmp/system_ble_audio.wav
"""
import argparse
import base64
import io
import json
import os
import sys
import time
import wave

import matplotlib
matplotlib.use('Agg')
import matplotlib.pyplot as plt
import numpy as np
from scipy import signal as scipy_signal
from scipy.io import wavfile
from scipy.fft import fft, fftfreq


def load_wav(path):
    """Load WAV file, return (rate, samples_float)."""
    rate, data = wavfile.read(path)
    if data.dtype == np.int16:
        data = data.astype(np.float64) / 32768.0
    elif data.dtype == np.int32:
        data = data.astype(np.float64) / 2147483648.0
    elif data.dtype == np.float32:
        data = data.astype(np.float64)
    if data.ndim > 1:
        data = data.mean(axis=1)
    return rate, data


def resample_to(data, src_rate, dst_rate):
    """Resample audio to target rate."""
    if src_rate == dst_rate:
        return data
    n_samples = int(len(data) * dst_rate / src_rate)
    return scipy_signal.resample(data, n_samples)


def align_signals(ref, cap):
    """Align captured signal to reference using cross-correlation.
    Returns (aligned_ref, aligned_cap, lag_samples, correlation)."""
    corr = np.correlate(cap, ref, mode='full')
    lag = np.argmax(np.abs(corr)) - len(ref) + 1

    if lag > 0:
        cap_aligned = cap[lag:]
        ref_aligned = ref[:len(cap_aligned)]
    else:
        ref_aligned = ref[-lag:]
        cap_aligned = cap[:len(ref_aligned)]

    min_len = min(len(ref_aligned), len(cap_aligned))
    ref_aligned = ref_aligned[:min_len]
    cap_aligned = cap_aligned[:min_len]

    if min_len > 0:
        norm = np.sqrt(np.sum(ref_aligned**2) * np.sum(cap_aligned**2))
        peak_corr = np.sum(ref_aligned * cap_aligned) / norm if norm > 0 else 0
    else:
        peak_corr = 0

    return ref_aligned, cap_aligned, lag, peak_corr


def compute_snr(ref, cap):
    """Compute SNR in dB: signal power / noise power."""
    noise = cap - ref
    sig_power = np.mean(ref**2)
    noise_power = np.mean(noise**2)
    if noise_power == 0:
        return float('inf')
    if sig_power == 0:
        return float('-inf')
    return 10 * np.log10(sig_power / noise_power)


def compute_spectral_similarity(ref, cap, rate):
    """Compute spectral correlation between reference and captured."""
    n = min(len(ref), len(cap))
    ref_fft = np.abs(fft(ref[:n]))[:n//2]
    cap_fft = np.abs(fft(cap[:n]))[:n//2]

    ref_fft_db = 20 * np.log10(ref_fft + 1e-10)
    cap_fft_db = 20 * np.log10(cap_fft + 1e-10)

    corr = np.corrcoef(ref_fft_db, cap_fft_db)[0, 1]

    spectral_dist = np.sqrt(np.mean((ref_fft_db - cap_fft_db)**2))

    return corr, spectral_dist


def compute_mel_spectral_distortion(ref, cap, rate, n_bands=24):
    """Compute mel-frequency spectral distortion (simplified PESQ-like)."""
    n = min(len(ref), len(cap))
    frame_size = int(0.025 * rate)  # 25ms frames
    hop = int(0.010 * rate)  # 10ms hop

    def mel_spectrum(sig):
        frames = []
        for start in range(0, len(sig) - frame_size, hop):
            frame = sig[start:start+frame_size]
            windowed = frame * np.hanning(frame_size)
            spectrum = np.abs(fft(windowed))[:frame_size//2]
            frames.append(spectrum)
        return np.array(frames) if frames else np.zeros((1, frame_size//2))

    ref_spec = mel_spectrum(ref[:n])
    cap_spec = mel_spectrum(cap[:n])

    min_frames = min(len(ref_spec), len(cap_spec))
    ref_spec = ref_spec[:min_frames]
    cap_spec = cap_spec[:min_frames]

    ref_db = 20 * np.log10(ref_spec + 1e-10)
    cap_db = 20 * np.log10(cap_spec + 1e-10)

    frame_dist = np.sqrt(np.mean((ref_db - cap_db)**2, axis=1))
    mean_dist = np.mean(frame_dist)
    max_dist = np.max(frame_dist)

    return mean_dist, max_dist, frame_dist


def analyze_pair(ref_path, cap_path, target_rate=16000):
    """Full analysis of one reference-captured pair."""
    ref_rate, ref_data = load_wav(ref_path)
    cap_rate, cap_data = load_wav(cap_path)

    # Resample reference to match captured rate
    if ref_rate != target_rate:
        ref_data = resample_to(ref_data, ref_rate, target_rate)

    if cap_rate != target_rate:
        cap_data = resample_to(cap_data, cap_rate, target_rate)

    # Basic stats
    ref_rms = np.sqrt(np.mean(ref_data**2))
    cap_rms = np.sqrt(np.mean(cap_data**2))
    ref_peak = np.max(np.abs(ref_data))
    cap_peak = np.max(np.abs(cap_data))
    ref_duration = len(ref_data) / target_rate
    cap_duration = len(cap_data) / target_rate

    # Align
    ref_aligned, cap_aligned, lag, xcorr = align_signals(ref_data, cap_data)
    lag_ms = lag * 1000 / target_rate

    # SNR
    snr = compute_snr(ref_aligned, cap_aligned)

    # Spectral similarity
    spec_corr, spec_dist = compute_spectral_similarity(ref_aligned, cap_aligned, target_rate)

    # Mel spectral distortion
    mel_mean, mel_max, mel_frames = compute_mel_spectral_distortion(ref_aligned, cap_aligned, target_rate)

    # Energy ratio per segment (integrity check)
    seg_len = target_rate  # 1-second segments
    n_segs = min(len(ref_aligned), len(cap_aligned)) // seg_len
    seg_ratios = []
    for i in range(n_segs):
        s = i * seg_len
        e = s + seg_len
        ref_e = np.sqrt(np.mean(ref_aligned[s:e]**2))
        cap_e = np.sqrt(np.mean(cap_aligned[s:e]**2))
        ratio = cap_e / ref_e if ref_e > 0 else 0
        seg_ratios.append(ratio)

    result = {
        "reference": os.path.basename(ref_path),
        "captured": os.path.basename(cap_path),
        "sample_rate": target_rate,
        "ref_duration_s": round(ref_duration, 2),
        "cap_duration_s": round(cap_duration, 2),
        "ref_rms": round(ref_rms, 4),
        "cap_rms": round(cap_rms, 4),
        "ref_peak": round(ref_peak, 4),
        "cap_peak": round(cap_peak, 4),
        "xcorr": round(xcorr, 4),
        "lag_samples": int(lag),
        "lag_ms": round(lag_ms, 1),
        "snr_db": round(snr, 1) if np.isfinite(snr) else None,
        "spectral_correlation": round(spec_corr, 4),
        "spectral_distortion_db": round(spec_dist, 1),
        "mel_distortion_mean_db": round(mel_mean, 1),
        "mel_distortion_max_db": round(mel_max, 1),
        "segment_energy_ratios": [round(r, 3) for r in seg_ratios],
    }

    # Quality verdict
    if xcorr > 0.5 and (snr is None or snr > 5):
        result["quality_verdict"] = "GOOD"
    elif xcorr > 0.3:
        result["quality_verdict"] = "ACCEPTABLE"
    elif xcorr > 0.1:
        result["quality_verdict"] = "DEGRADED"
    else:
        result["quality_verdict"] = "POOR"

    return result, ref_aligned, cap_aligned, mel_frames


def generate_plots(analyses, plot_data, rate=16000):
    """Generate comparison plots as base64 PNGs."""
    plots = {}

    for i, (analysis, (ref_a, cap_a, mel_f)) in enumerate(zip(analyses, plot_data)):
        cap_name = analysis["captured"].replace(".wav", "")

        # --- Waveform comparison ---
        fig, axes = plt.subplots(3, 1, figsize=(12, 8), dpi=150)
        fig.patch.set_facecolor('white')

        t_ref = np.arange(len(ref_a)) / rate
        t_cap = np.arange(len(cap_a)) / rate

        axes[0].plot(t_ref, ref_a, color='#2196F3', alpha=0.8, linewidth=0.5)
        axes[0].set_title(f'Reference (resampled to {rate} Hz)', fontsize=10)
        axes[0].set_ylabel('Amplitude')
        axes[0].set_ylim(-1, 1)
        axes[0].grid(True, alpha=0.3)

        axes[1].plot(t_cap, cap_a, color='#4CAF50', alpha=0.8, linewidth=0.5)
        axes[1].set_title(f'Captured: {cap_name}', fontsize=10)
        axes[1].set_ylabel('Amplitude')
        axes[1].set_ylim(-1, 1)
        axes[1].grid(True, alpha=0.3)

        noise = cap_a - ref_a
        axes[2].plot(t_ref, noise, color='#F44336', alpha=0.8, linewidth=0.5)
        axes[2].set_title(f'Difference (noise) — SNR={analysis["snr_db"]} dB', fontsize=10)
        axes[2].set_ylabel('Amplitude')
        axes[2].set_xlabel('Time (s)')
        axes[2].grid(True, alpha=0.3)

        plt.tight_layout()
        buf = io.BytesIO()
        fig.savefig(buf, format='png', bbox_inches='tight', facecolor='white')
        plt.close(fig)
        buf.seek(0)
        plots[f"waveform_{cap_name}"] = base64.b64encode(buf.read()).decode('ascii')

        # --- Spectrum comparison ---
        fig, ax = plt.subplots(1, 1, figsize=(12, 5), dpi=150)
        fig.patch.set_facecolor('white')

        n = min(len(ref_a), len(cap_a))
        freqs = fftfreq(n, 1/rate)[:n//2]
        ref_fft = 20 * np.log10(np.abs(fft(ref_a[:n]))[:n//2] + 1e-10)
        cap_fft = 20 * np.log10(np.abs(fft(cap_a[:n]))[:n//2] + 1e-10)

        # Smooth for readability
        win = 64
        if len(ref_fft) > win:
            ref_smooth = np.convolve(ref_fft, np.ones(win)/win, mode='valid')
            cap_smooth = np.convolve(cap_fft, np.ones(win)/win, mode='valid')
            freqs_smooth = freqs[:len(ref_smooth)]
        else:
            ref_smooth, cap_smooth, freqs_smooth = ref_fft, cap_fft, freqs

        ax.plot(freqs_smooth, ref_smooth, color='#2196F3', alpha=0.8, label='Reference', linewidth=1)
        ax.plot(freqs_smooth, cap_smooth, color='#4CAF50', alpha=0.8, label=f'Captured ({cap_name})', linewidth=1)
        ax.set_xlabel('Frequency (Hz)')
        ax.set_ylabel('Magnitude (dB)')
        ax.set_title(f'Spectrum Comparison — spectral corr={analysis["spectral_correlation"]:.3f}')
        ax.legend()
        ax.set_xlim(0, rate/2)
        ax.grid(True, alpha=0.3)

        plt.tight_layout()
        buf = io.BytesIO()
        fig.savefig(buf, format='png', bbox_inches='tight', facecolor='white')
        plt.close(fig)
        buf.seek(0)
        plots[f"spectrum_{cap_name}"] = base64.b64encode(buf.read()).decode('ascii')

        # --- Mel distortion over time ---
        if len(mel_f) > 1:
            fig, ax = plt.subplots(1, 1, figsize=(12, 3), dpi=150)
            fig.patch.set_facecolor('white')
            t_mel = np.arange(len(mel_f)) * 0.010  # 10ms hop
            ax.plot(t_mel, mel_f, color='#FF9800', linewidth=1)
            ax.axhline(y=analysis["mel_distortion_mean_db"], color='#F44336', linestyle='--',
                       label=f'Mean={analysis["mel_distortion_mean_db"]:.1f} dB')
            ax.set_xlabel('Time (s)')
            ax.set_ylabel('Spectral Distortion (dB)')
            ax.set_title(f'Frame-level Spectral Distortion — {cap_name}')
            ax.legend()
            ax.grid(True, alpha=0.3)

            plt.tight_layout()
            buf = io.BytesIO()
            fig.savefig(buf, format='png', bbox_inches='tight', facecolor='white')
            plt.close(fig)
            buf.seek(0)
            plots[f"distortion_{cap_name}"] = base64.b64encode(buf.read()).decode('ascii')

    return plots


def generate_report(analyses, plots, run_dir):
    """Generate HTML report with embedded plots and audio players."""
    ts = time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())

    # Summary table rows
    summary_rows = ""
    for a in analyses:
        qv = a["quality_verdict"]
        qc = "pass" if qv in ("GOOD", "ACCEPTABLE") else "fail"
        snr = f'{a["snr_db"]} dB' if a["snr_db"] is not None else "N/A"
        summary_rows += f"""<tr>
<td><code>{a['captured']}</code></td>
<td class="{qc}">{qv}</td>
<td>{a['xcorr']:.3f}</td>
<td>{snr}</td>
<td>{a['spectral_correlation']:.3f}</td>
<td>{a['mel_distortion_mean_db']:.1f} dB</td>
<td>{a['lag_ms']:.0f} ms</td>
</tr>\n"""

    # Detail sections
    detail_sections = ""
    for a in analyses:
        cap_name = a["captured"].replace(".wav", "")
        wav_path = None
        for d in [run_dir, "/tmp"]:
            p = os.path.join(d, a["captured"])
            if os.path.exists(p):
                wav_path = p
                break

        audio_player = ""
        if wav_path:
            with open(wav_path, 'rb') as f:
                b64 = base64.b64encode(f.read()).decode('ascii')
            audio_player = f"""
<p><strong>Captured audio:</strong></p>
<audio controls preload="metadata">
  <source src="data:audio/wav;base64,{b64}" type="audio/wav">
</audio>"""

        wf_key = f"waveform_{cap_name}"
        sp_key = f"spectrum_{cap_name}"
        di_key = f"distortion_{cap_name}"

        wf_img = f'<img src="data:image/png;base64,{plots[wf_key]}" style="width:100%;max-width:900px;">' if wf_key in plots else ""
        sp_img = f'<img src="data:image/png;base64,{plots[sp_key]}" style="width:100%;max-width:900px;">' if sp_key in plots else ""
        di_img = f'<img src="data:image/png;base64,{plots[di_key]}" style="width:100%;max-width:900px;">' if di_key in plots else ""

        seg_ratios = a.get("segment_energy_ratios", [])
        seg_html = ""
        if seg_ratios:
            seg_html = "<p><strong>Per-second energy ratio (captured/reference):</strong> "
            seg_html += " | ".join([f"s{i+1}: {r:.2f}" for i, r in enumerate(seg_ratios)])
            seg_html += "</p>"

        detail_sections += f"""
<h2>{a['captured']}</h2>
<div class="meta">
<table>
<tr><th>Metric</th><th>Value</th><th>Assessment</th></tr>
<tr><td>Cross-correlation</td><td>{a['xcorr']:.4f}</td><td class="{'pass' if a['xcorr'] > 0.3 else 'fail'}">{'Aligned' if a['xcorr'] > 0.3 else 'Weak alignment'}</td></tr>
<tr><td>SNR</td><td>{a['snr_db']} dB</td><td class="{'pass' if a['snr_db'] and a['snr_db'] > 0 else 'warn'}">{'Good' if a['snr_db'] and a['snr_db'] > 5 else 'Moderate' if a['snr_db'] and a['snr_db'] > 0 else 'Low'}</td></tr>
<tr><td>Spectral correlation</td><td>{a['spectral_correlation']:.4f}</td><td class="{'pass' if a['spectral_correlation'] > 0.7 else 'warn'}">{'High fidelity' if a['spectral_correlation'] > 0.8 else 'Moderate' if a['spectral_correlation'] > 0.5 else 'Degraded'}</td></tr>
<tr><td>Mel spectral distortion</td><td>{a['mel_distortion_mean_db']:.1f} dB (mean) / {a['mel_distortion_max_db']:.1f} dB (max)</td><td>Lower is better</td></tr>
<tr><td>Time alignment lag</td><td>{a['lag_samples']} samples ({a['lag_ms']:.1f} ms)</td><td>{'OK' if abs(a['lag_ms']) < 500 else 'Large'}</td></tr>
<tr><td>Reference duration</td><td>{a['ref_duration_s']}s</td><td>—</td></tr>
<tr><td>Captured duration</td><td>{a['cap_duration_s']}s</td><td>—</td></tr>
<tr><td>RMS (ref / cap)</td><td>{a['ref_rms']:.4f} / {a['cap_rms']:.4f}</td><td>Ratio: {a['cap_rms']/a['ref_rms']:.2f}x</td></tr>
</table>
</div>
{audio_player}
{seg_html}
<h3>Waveform Comparison</h3>
{wf_img}
<h3>Spectrum Comparison</h3>
{sp_img}
<h3>Frame-level Distortion</h3>
{di_img}
"""

    # Reference audio player
    ref_path = "/tmp/conv_speech.wav"
    ref_player = ""
    if os.path.exists(ref_path):
        with open(ref_path, 'rb') as f:
            b64 = base64.b64encode(f.read()).decode('ascii')
        ref_player = f"""
<p><strong>Reference audio (original speech, 44.1 kHz → resampled to 16 kHz for comparison):</strong></p>
<audio controls preload="metadata">
  <source src="data:audio/wav;base64,{b64}" type="audio/wav">
</audio>"""

    # Overall verdict
    all_good = all(a["quality_verdict"] in ("GOOD", "ACCEPTABLE") for a in analyses)
    overall = "PASS" if all_good else "DEGRADED"
    vc = "verdict-pass" if all_good else "verdict-warn"

    html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Audio Quality Analysis — Omi CV1 Gettop GLF71301</title>
<style>
  body {{ font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; max-width: 960px; margin: 2em auto; padding: 0 1em; background: #f8f9fa; color: #1a1a2e; line-height: 1.5; }}
  h1 {{ border-bottom: 3px solid #2d3436; padding-bottom: 0.3em; font-size: 1.5em; }}
  h2 {{ color: #2d3436; border-bottom: 1px solid #ddd; padding-bottom: 0.2em; font-size: 1.2em; margin-top: 2em; }}
  h3 {{ color: #555; font-size: 1.05em; }}
  .meta {{ background: #fff; border: 1px solid #ddd; border-radius: 6px; padding: 1em 1.5em; margin: 1em 0; overflow-x: auto; }}
  table {{ border-collapse: collapse; width: 100%; margin: 0.5em 0; }}
  th, td {{ border-bottom: 1px solid #ddd; padding: 6px 10px; text-align: left; font-size: 0.9em; }}
  th {{ background: #2d3436; color: #fff; }}
  .pass {{ background: #d4edda; color: #155724; font-weight: bold; }}
  .fail {{ background: #f8d7da; color: #721c24; font-weight: bold; }}
  .warn {{ background: #fff3cd; color: #856404; font-weight: bold; }}
  code {{ background: #e9ecef; padding: 2px 6px; border-radius: 3px; font-size: 0.9em; }}
  .verdict-box {{ display: inline-block; padding: 0.4em 1.2em; border-radius: 6px; font-size: 1.3em; font-weight: bold; }}
  .verdict-pass {{ background: #28a745; color: white; }}
  .verdict-warn {{ background: #ffc107; color: #333; }}
  audio {{ display: block; margin: 0.5em 0 1em 0; width: 100%; max-width: 500px; }}
  img {{ border-radius: 6px; margin: 0.5em 0; }}
  .note {{ background: #e2e3e5; border-left: 4px solid #6c757d; padding: 0.8em 1em; margin: 1em 0; border-radius: 0 4px 4px 0; }}
</style>
</head><body>
<h1>Audio Quality / Integrity Analysis</h1>
<p><strong>Board:</strong> Gettop GLF71301 (device_id=0494A11CD68D0441)<br>
<strong>Date:</strong> {ts}<br>
<strong>Reference:</strong> Conversational speech (macOS TTS, 6.1s, 44.1 kHz → resampled to 16 kHz)<br>
<strong>Codec:</strong> Opus 1.2.1 CELT-only, 32 kbps VBR, 20ms frames, 16 kHz mono<br>
<strong>Pipeline:</strong> Speaker → T5838 DMIC → nRF PDM → Opus encode → [SD/BLE] → Opus decode → WAV</p>

<div style="text-align:center; margin: 1.5em 0;">
  <span class="verdict-box {vc}">AUDIO QUALITY: {overall}</span>
</div>

{ref_player}

<div class="note">
<strong>Methodology:</strong> Reference audio (macOS TTS) is played through Mac Mini speakers.
The Omi device captures it via T5838 DMIC, encodes to Opus (32 kbps CELT-only, complexity 0),
transmits via BLE GATT notify, and the Python host decodes back to PCM/WAV using opuslib.
The reference is resampled from 44.1 kHz to 16 kHz for fair comparison.<br><br>
<strong>Key metrics:</strong><br>
- <strong>Cross-correlation (xcorr):</strong> Time-domain similarity after alignment. >0.5 = good, >0.3 = acceptable.<br>
- <strong>SNR:</strong> Signal-to-noise ratio of aligned signals. >10 dB = high quality, >5 dB = acceptable for speech.<br>
- <strong>Spectral correlation:</strong> Frequency-domain similarity. >0.8 = high fidelity.<br>
- <strong>Mel spectral distortion:</strong> Perceptual distortion per frame. Lower = better. <15 dB = good for lossy codec.
</div>

<h2>Summary</h2>
<div class="meta">
<table>
<tr><th>Captured Audio</th><th>Quality</th><th>XCorr</th><th>SNR</th><th>Spectral Corr</th><th>Mel Dist</th><th>Lag</th></tr>
{summary_rows}
</table>
</div>

{detail_sections}

<h2>Interpretation</h2>
<div class="note">
<strong>Expected quality profile for this pipeline:</strong><br>
The audio path has <strong>three lossy stages</strong>: (1) acoustic coupling (speaker → air → mic), (2) Opus encoding at 32 kbps with complexity 0 (MFG mode, minimum CPU), (3) Opus decoding.
Stage 1 dominates the quality loss — room acoustics, speaker frequency response, and mic placement
all add noise and distortion. A "GOOD" or "ACCEPTABLE" verdict confirms the audio pipeline is
functionally intact: speech is recognizable after the full round-trip.<br><br>
<strong>sd_to_ble vs mic_to_ble:</strong> These should be nearly identical because sd_to_ble replays
the SAME Opus frames recorded by mic_to_sd. Any difference indicates BLE transfer corruption (expected: none).
</div>

<p style="color:#888; font-size:0.85em; margin-top:3em;">
Analysis: {ts} | Board: Gettop GLF71301 (0494A11CD68D0441) | Mac Mini M4
</p>
</body></html>"""

    return html


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--reference", required=True)
    parser.add_argument("--captured", nargs="+", required=True)
    parser.add_argument("--output-dir", default="/tmp/slt_results")
    args = parser.parse_args()

    os.makedirs(args.output_dir, exist_ok=True)

    print("=" * 60)
    print("Audio Quality / Integrity Analysis")
    print(f"Reference: {args.reference}")
    print(f"Captured:  {', '.join(args.captured)}")
    print("=" * 60)

    analyses = []
    plot_data = []

    for cap_path in args.captured:
        if not os.path.exists(cap_path):
            print(f"[SKIP] {cap_path} not found")
            continue

        print(f"\n[ANALYZE] {os.path.basename(cap_path)}...")
        result, ref_a, cap_a, mel_f = analyze_pair(args.reference, cap_path)
        analyses.append(result)
        plot_data.append((ref_a, cap_a, mel_f))

        qv = result["quality_verdict"]
        snr = result["snr_db"]
        xcorr = result["xcorr"]
        sc = result["spectral_correlation"]
        print(f"  Quality: {qv} | XCorr: {xcorr:.3f} | SNR: {snr} dB | Spectral: {sc:.3f}")

    if not analyses:
        print("No files to analyze")
        return

    # Generate plots
    print("\n[PLOTS] Generating comparison plots...")
    plots = generate_plots(analyses, plot_data)

    # Save analysis JSON
    json_path = os.path.join(args.output_dir, "audio_quality_analysis.json")
    with open(json_path, 'w') as f:
        json.dump({"timestamp": time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
                    "analyses": analyses}, f, indent=2)
    print(f"[SAVE] {json_path}")

    # Generate HTML report
    html = generate_report(analyses, plots, args.output_dir)
    html_path = os.path.join(args.output_dir, "audio_quality_report.html")
    with open(html_path, 'w') as f:
        f.write(html)
    print(f"[SAVE] {html_path} ({os.path.getsize(html_path):,} bytes)")

    # Summary
    print("\n" + "=" * 60)
    print("ANALYSIS COMPLETE")
    print("=" * 60)
    for a in analyses:
        print(f"  {a['captured']}: {a['quality_verdict']} | xcorr={a['xcorr']:.3f} | SNR={a['snr_db']} dB")

    return analyses


if __name__ == "__main__":
    main()
