#!/usr/bin/env python3 -I
"""
PPK2 current measurement for a single operating mode.

Workflow:
  1. Connect to PPK2 in ammeter mode
  2. Send shell command to device via UART to enter target mode
  3. Wait for settling
  4. Sample current for N seconds
  5. Compute statistics (mean, min, max, p50, p95, p99)
  6. Send cleanup command to restore idle
  7. Save raw + stats to JSON
"""

import argparse
import json
import os
import statistics
import sys
import time
from datetime import datetime, timezone
from pathlib import Path


def send_uart_cmd(port, cmd):
    """Send a shell command to device via UART."""
    import serial
    ser = serial.Serial(port, 115200, timeout=1)
    time.sleep(0.2)
    ser.write(f"{cmd}\r\n".encode())
    time.sleep(0.5)
    ser.close()


def measure_ppk2(ppk2_serial, supply_mv, settle_s, sample_s):
    """Run PPK2 ammeter measurement, return list of current samples in µA."""
    from ppk2_api.ppk2_api import PPK2_API

    ppk2 = PPK2_API(ppk2_serial if ppk2_serial else "auto")
    ppk2.get_modifiers()
    ppk2.set_source_voltage(supply_mv)
    ppk2.use_ampere_meter()
    ppk2.toggle_DUT_power("ON")

    # Settle
    time.sleep(settle_s)

    # Sample
    ppk2.start_measuring()
    samples = []
    end_time = time.time() + sample_s

    while time.time() < end_time:
        read_data = ppk2.get_data()
        if read_data is not None:
            samples_chunk, raw_digital = ppk2.get_samples(read_data)
            samples.extend(samples_chunk)
        time.sleep(0.01)

    ppk2.stop_measuring()
    return samples


def compute_stats(samples_ua):
    """Compute statistics from µA samples."""
    if not samples_ua:
        return {}

    sorted_s = sorted(samples_ua)
    n = len(sorted_s)

    return {
        "count": n,
        "mean_ua": round(statistics.mean(sorted_s), 2),
        "median_ua": round(statistics.median(sorted_s), 2),
        "min_ua": round(sorted_s[0], 2),
        "max_ua": round(sorted_s[-1], 2),
        "stdev_ua": round(statistics.stdev(sorted_s), 2) if n > 1 else 0,
        "p95_ua": round(sorted_s[int(n * 0.95)], 2),
        "p99_ua": round(sorted_s[int(n * 0.99)], 2),
        "mean_ma": round(statistics.mean(sorted_s) / 1000, 3),
    }


def main():
    parser = argparse.ArgumentParser(description="PPK2 single-mode current measurement")
    parser.add_argument("--mode", required=True, help="Mode name (idle, rec_ble, etc)")
    parser.add_argument("--board-id", required=True, help="Board serial number")
    parser.add_argument("--uart-port", required=True, help="UART port for shell commands")
    parser.add_argument("--shell-cmd", required=True, help="Shell command to enter mode")
    parser.add_argument("--cleanup-cmd", default="", help="Shell command to restore idle")
    parser.add_argument("--settle-seconds", type=float, default=2)
    parser.add_argument("--sample-seconds", type=float, default=5)
    parser.add_argument("--supply-mv", type=int, default=3700)
    parser.add_argument("--ppk2-serial", default="", help="PPK2 serial (auto if empty)")
    parser.add_argument("--output-dir", required=True, help="Results directory")
    args = parser.parse_args()

    print(f"  Mode: {args.mode}")
    print(f"  Shell cmd: {args.shell_cmd}")
    print(f"  Settle: {args.settle_seconds}s, Sample: {args.sample_seconds}s")

    # Enter target mode
    print(f"  Sending: {args.shell_cmd}")
    send_uart_cmd(args.uart_port, args.shell_cmd)

    # Measure
    print(f"  Measuring ({args.settle_seconds}s settle + {args.sample_seconds}s sample)...")
    try:
        samples = measure_ppk2(
            args.ppk2_serial, args.supply_mv,
            args.settle_seconds, args.sample_seconds
        )
    except Exception as e:
        print(f"  ERROR: PPK2 measurement failed: {e}")
        print(f"  Is PPK2 connected and ppk2-api installed?")
        if args.cleanup_cmd:
            send_uart_cmd(args.uart_port, args.cleanup_cmd)
        sys.exit(1)

    # Cleanup
    if args.cleanup_cmd:
        print(f"  Cleanup: {args.cleanup_cmd}")
        send_uart_cmd(args.uart_port, args.cleanup_cmd)

    # Stats
    stats = compute_stats(samples)
    print(f"  Samples: {stats.get('count', 0)}")
    print(f"  Mean: {stats.get('mean_ma', 0)} mA ({stats.get('mean_ua', 0)} µA)")
    print(f"  Range: {stats.get('min_ua', 0)} - {stats.get('max_ua', 0)} µA")

    # Save
    ts = datetime.now(timezone.utc).strftime("%Y%m%d_%H%M%S")
    result = {
        "board_id": args.board_id,
        "mode": args.mode,
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "supply_mv": args.supply_mv,
        "settle_seconds": args.settle_seconds,
        "sample_seconds": args.sample_seconds,
        "stats": stats,
    }

    out_path = Path(args.output_dir) / f"{args.board_id}_{args.mode}_{ts}.json"
    out_path.parent.mkdir(parents=True, exist_ok=True)
    with open(out_path, "w") as f:
        json.dump(result, f, indent=2)
    print(f"  Saved: {out_path}")


if __name__ == "__main__":
    main()
