#!/usr/bin/env python3 -I
"""
Generate golden reference from multiple board measurements.

Reads per-board per-mode JSON results from results/ and computes
the golden reference table: mean, stdev, and FCT limits per mode.

FCT limit = mean + 3*stdev (99.7% of good boards should pass).
"""

import argparse
import json
import statistics
import sys
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description="Generate golden reference from measurements")
    parser.add_argument("--results-dir", required=True, help="Directory with measurement JSONs")
    parser.add_argument("--boards", required=True, help="Comma-separated board IDs")
    parser.add_argument("--output", required=True, help="Output golden_reference.json path")
    args = parser.parse_args()

    results_dir = Path(args.results_dir)
    board_ids = [b.strip() for b in args.boards.split(",")]

    # Collect measurements: mode -> [mean_ua values from each board]
    mode_data = defaultdict(list)

    for json_file in sorted(results_dir.glob("*.json")):
        try:
            with open(json_file) as f:
                data = json.load(f)
        except (json.JSONDecodeError, KeyError):
            continue

        board = data.get("board_id", "")
        mode = data.get("mode", "")
        stats = data.get("stats", {})

        if board in board_ids and mode and "mean_ua" in stats:
            mode_data[mode].append({
                "board_id": board,
                "mean_ua": stats["mean_ua"],
                "mean_ma": stats.get("mean_ma", stats["mean_ua"] / 1000),
                "p95_ua": stats.get("p95_ua", stats["mean_ua"]),
                "max_ua": stats.get("max_ua", stats["mean_ua"]),
            })

    # Compute golden reference per mode
    golden = {
        "generated": datetime.now(timezone.utc).isoformat(),
        "boards": board_ids,
        "board_count": len(board_ids),
        "modes": {},
    }

    for mode, measurements in sorted(mode_data.items()):
        means = [m["mean_ua"] for m in measurements]
        if len(means) < 2:
            print(f"  WARNING: mode '{mode}' has only {len(means)} board(s), skipping stdev")
            stdev = means[0] * 0.3  # 30% fallback
        else:
            stdev = statistics.stdev(means)

        mean = statistics.mean(means)
        fct_limit_ua = mean + 3 * stdev  # 3-sigma upper limit

        golden["modes"][mode] = {
            "mean_ua": round(mean, 2),
            "mean_ma": round(mean / 1000, 3),
            "stdev_ua": round(stdev, 2),
            "min_ua": round(min(means), 2),
            "max_ua": round(max(means), 2),
            "fct_limit_ua": round(fct_limit_ua, 2),
            "fct_limit_ma": round(fct_limit_ua / 1000, 3),
            "board_measurements": measurements,
        }

        print(f"  {mode}: mean={mean/1000:.3f}mA stdev={stdev/1000:.3f}mA "
              f"FCT_limit={fct_limit_ua/1000:.3f}mA ({len(measurements)} boards)")

    with open(args.output, "w") as f:
        json.dump(golden, f, indent=2)

    print(f"\nGolden reference: {args.output}")
    print(f"Use these FCT limits in bom.h for quick power check validation.")


if __name__ == "__main__":
    main()
