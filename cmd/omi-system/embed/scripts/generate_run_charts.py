#!/usr/bin/env python3
"""Generate analysis charts for SLT-AUDIO and SYSTEM runs.

Charts are saved as PNG in the run directory for WATS report embedding.

Usage:
    python3 -I generate_run_charts.py <run_dir>
"""
import json
import os
import sys

import matplotlib
matplotlib.use('Agg')
import matplotlib.pyplot as plt
import matplotlib.patches as mpatches
import numpy as np


def load_manifest(run_dir):
    path = os.path.join(run_dir, "manifest.json")
    with open(path) as f:
        return json.load(f)


def generate_slt_charts(run_dir, manifest):
    results = manifest.get("results", [])

    # Chart 1: audio_path_comparison.png
    fig, axes = plt.subplots(1, 3, figsize=(14, 5))
    fig.suptitle("SLT Audio Path Comparison", fontsize=14, fontweight='bold')

    names = []
    frames_pct = []
    ble_fps = []
    walltime_audio_pct = []

    for r in results:
        name = r["name"]
        names.append(name.replace("_", "\n"))

        if name == "mic_to_sd":
            frames_pct.append(int(r.get("frames", 0)) / 250 * 100)
            ble_fps.append(0)
            walltime_audio_pct.append(100)
        else:
            ble_f = r.get("ble_frames", 0)
            frames_pct.append(ble_f / 250 * 100 if ble_f else 0)
            ble_fps.append(r.get("ble_fps", 0))
            wt = r.get("walltime", {})
            walltime_audio_pct.append(wt.get("audio_pct", 0))

    colors = ['#28a745' if p >= 100 else '#ffc107' if p >= 90 else '#dc3545' for p in frames_pct]

    axes[0].bar(names, frames_pct, color=colors)
    axes[0].set_ylabel("Frame Delivery %")
    axes[0].set_ylim(0, 110)
    axes[0].axhline(y=100, color='#28a745', linestyle='--', alpha=0.5)
    axes[0].set_title("Frame Delivery")
    for i, v in enumerate(frames_pct):
        axes[0].text(i, v + 2, f"{v:.0f}%", ha='center', fontweight='bold')

    axes[1].bar(names, ble_fps, color=['#17a2b8' if f > 0 else '#6c757d' for f in ble_fps])
    axes[1].set_ylabel("BLE FPS")
    axes[1].set_title("BLE Transfer Rate")
    for i, v in enumerate(ble_fps):
        if v > 0:
            axes[1].text(i, v + 0.5, f"{v:.1f}", ha='center', fontweight='bold')

    axes[2].bar(names, walltime_audio_pct, color=['#28a745' if p > 80 else '#ffc107' for p in walltime_audio_pct])
    axes[2].set_ylabel("Audio %")
    axes[2].set_ylim(0, 110)
    axes[2].set_title("Wall-time Audio Coverage")
    for i, v in enumerate(walltime_audio_pct):
        axes[2].text(i, v + 2, f"{v:.0f}%", ha='center', fontweight='bold')

    plt.tight_layout()
    path = os.path.join(run_dir, "audio_path_comparison.png")
    fig.savefig(path, dpi=150, bbox_inches='tight', facecolor='white')
    plt.close(fig)
    print(f"  Chart: {path}")

    # Chart 2: walltime_gaps.png — audio vs silence timeline for BLE paths
    ble_results = [r for r in results if r["name"] in ("mic_to_ble", "sd_to_ble")]
    if not ble_results:
        return

    fig, axes = plt.subplots(len(ble_results), 1, figsize=(14, 3 * len(ble_results)))
    if len(ble_results) == 1:
        axes = [axes]
    fig.suptitle("Wall-time Audio Timeline", fontsize=14, fontweight='bold')

    for idx, r in enumerate(ble_results):
        ax = axes[idx]
        wt = r.get("walltime", {})
        total_dur = wt.get("duration_s", 0)
        gaps = wt.get("gap_details", [])

        ax.barh(0, total_dur, height=0.4, color='#28a745', alpha=0.8, label='Audio')
        for g in gaps:
            ax.barh(0, g["duration_s"], left=g["start_s"], height=0.4, color='#dc3545', alpha=0.6)

        ax.set_xlim(0, total_dur * 1.05)
        ax.set_yticks([])
        ax.set_xlabel("Time (s)")
        ax.set_title(f"{r['name']} — {total_dur}s total, {wt.get('audio_s', 0)}s audio, {wt.get('silence_s', 0)}s silence ({wt.get('audio_pct', 0)}%)")

    audio_patch = mpatches.Patch(color='#28a745', alpha=0.8, label='Audio')
    silence_patch = mpatches.Patch(color='#dc3545', alpha=0.6, label='Silence/AAD gap')
    fig.legend(handles=[audio_patch, silence_patch], loc='lower right')

    plt.tight_layout()
    path = os.path.join(run_dir, "walltime_gaps.png")
    fig.savefig(path, dpi=150, bbox_inches='tight', facecolor='white')
    plt.close(fig)
    print(f"  Chart: {path}")


def generate_system_charts(run_dir, manifest):
    results = manifest.get("results", [])

    # Chart 1: system_overview.png — test verdicts + BLE audio timeline
    fig, axes = plt.subplots(1, 2, figsize=(14, 5))
    fig.suptitle(f"System Test Overview — {manifest.get('firmware', '')}", fontsize=14, fontweight='bold')

    # Left: verdict summary
    names = [r.get("name", "") for r in results]
    verdicts = [r.get("verdict", "UNKNOWN") for r in results]
    colors = ['#28a745' if v == 'PASS' else '#ffc107' if v == 'SKIP' else '#dc3545' for v in verdicts]
    y_pos = range(len(names))

    axes[0].barh(y_pos, [1] * len(names), color=colors, height=0.6)
    axes[0].set_yticks(y_pos)
    axes[0].set_yticklabels([n.replace("_", " ") for n in names])
    axes[0].set_xticks([])
    axes[0].set_title("Test Verdicts")
    for i, v in enumerate(verdicts):
        axes[0].text(0.5, i, v, ha='center', va='center', fontweight='bold',
                     color='white' if v != 'SKIP' else 'black')

    # Right: BLE audio timeline (if available)
    audio_result = next((r for r in results if r.get("name") == "ble_audio_stream"), None)
    if audio_result and audio_result.get("metrics"):
        wt = audio_result["metrics"].get("walltime", {})
        total_dur = wt.get("duration_s", 0)
        gaps = wt.get("gap_details", [])
        n_frames = audio_result["metrics"].get("compact", {}).get("decoded", 0)

        axes[1].barh(0, total_dur, height=0.3, color='#28a745', alpha=0.8)
        for g in gaps:
            axes[1].barh(0, g["duration_s"], left=g["start_s"], height=0.3, color='#dc3545', alpha=0.4)

        axes[1].set_xlim(0, total_dur * 1.05)
        axes[1].set_yticks([])
        axes[1].set_xlabel("Time (s)")
        axes[1].set_title(f"BLE Audio: {n_frames} frames, {total_dur}s wall-time ({wt.get('audio_pct', 0)}% audio)")
    else:
        axes[1].text(0.5, 0.5, "No audio data", ha='center', va='center', transform=axes[1].transAxes)
        axes[1].set_title("BLE Audio")

    plt.tight_layout()
    path = os.path.join(run_dir, "system_overview.png")
    fig.savefig(path, dpi=150, bbox_inches='tight', facecolor='white')
    plt.close(fig)
    print(f"  Chart: {path}")

    # Chart 2: ble_services.png — GATT service map
    gatt_path = os.path.join(run_dir, "gatt_services.json")
    if not os.path.exists(gatt_path):
        return

    with open(gatt_path) as f:
        gatt = json.load(f)

    services = gatt if isinstance(gatt, list) else gatt.get("services", [])

    fig, ax = plt.subplots(figsize=(12, max(4, len(services) * 0.8)))
    ax.set_title("GATT Service Map", fontsize=14, fontweight='bold')

    svc_names = []
    svc_uuids = []
    char_counts = []
    for s in services:
        uuid = s.get("uuid", "?")
        desc = s.get("description", uuid[:8])
        chars = s.get("characteristics", [])
        svc_names.append(desc)
        svc_uuids.append(uuid[:18])
        char_counts.append(len(chars))

    y_pos = range(len(svc_names))
    ax.barh(y_pos, char_counts, color='#17a2b8', height=0.5)
    ax.set_yticks(y_pos)
    ax.set_yticklabels([f"{n}\n{u}" for n, u in zip(svc_names, svc_uuids)], fontsize=9)
    ax.set_xlabel("Characteristics")
    for i, v in enumerate(char_counts):
        ax.text(v + 0.1, i, str(v), va='center', fontweight='bold')

    plt.tight_layout()
    path = os.path.join(run_dir, "ble_services.png")
    fig.savefig(path, dpi=150, bbox_inches='tight', facecolor='white')
    plt.close(fig)
    print(f"  Chart: {path}")


def main():
    if len(sys.argv) < 2:
        print(f"Usage: {sys.argv[0]} <run_dir>")
        sys.exit(1)

    run_dir = sys.argv[1]
    manifest = load_manifest(run_dir)
    stage = manifest.get("stage", "")
    run_id = manifest.get("run_id", os.path.basename(run_dir))

    print(f"Generating charts for {run_id} (stage={stage})")

    if stage == "slt":
        generate_slt_charts(run_dir, manifest)
    elif stage == "system":
        generate_system_charts(run_dir, manifest)
    else:
        print(f"  Unknown stage '{stage}' — skipping chart generation")

    print("Done")


if __name__ == "__main__":
    main()
