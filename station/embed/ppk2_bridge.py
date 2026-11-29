#!/usr/bin/env python3
"""PPK2 bridge — JSON stdin/stdout protocol server for Go instrument wrapper.

Reads newline-delimited JSON commands from stdin, writes JSON responses to stdout.
Keeps PPK2 process alive between measurements so DUT power stays on.
"""

import json
import math
import serial
import statistics
import sys
import time


def flush_ppk2(port):
    """Send raw stop + DUT power off to reset PPK2 state."""
    try:
        s = serial.Serial(port, 9600, timeout=1)
        s.write(bytes([0x07]))
        time.sleep(0.3)
        s.write(bytes([0x0C, 0x00]))
        time.sleep(0.3)
        while s.in_waiting:
            s.read(s.in_waiting)
        s.close()
        time.sleep(1)
    except Exception:
        pass


def respond(obj):
    print(json.dumps(obj), flush=True)


def main():
    ppk = None

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            cmd = json.loads(line)
        except json.JSONDecodeError as e:
            respond({"status": "error", "error": f"invalid JSON: {e}"})
            continue

        action = cmd.get("cmd", "")

        try:
            if action == "init":
                port = cmd["port"]
                flush_ppk2(port)
                from ppk2_api.ppk2_api import PPK2_API

                ppk = PPK2_API(port)
                ppk.get_modifiers()
                ppk.use_source_meter()
                respond({"status": "ready"})

            elif action == "set_voltage":
                ppk.set_source_voltage(cmd["mv"])
                respond({"status": "ok"})

            elif action == "power_on":
                ppk.toggle_DUT_power("ON")
                respond({"status": "ok"})

            elif action == "power_off":
                ppk.toggle_DUT_power("OFF")
                respond({"status": "ok"})

            elif action == "measure":
                settle = cmd.get("settle", 1.0)
                duration = cmd.get("duration", 5.0)

                ppk.start_measuring()

                # Settle — poll and discard
                t0 = time.time()
                while time.time() - t0 < settle:
                    data = ppk.get_data()
                    if data:
                        ppk.get_samples(data)
                    time.sleep(0.04)

                # Collect — poll at 40ms to keep up with PPK2 USB buffer
                all_samples = []
                t0 = time.time()
                while time.time() - t0 < duration:
                    data = ppk.get_data()
                    if data:
                        samples, _ = ppk.get_samples(data)
                        if samples:
                            all_samples.extend(samples)
                    time.sleep(0.04)

                ppk.stop_measuring()

                if not all_samples:
                    respond({"status": "error", "error": "no samples collected"})
                    continue

                # Filter: keep positive values, remove spikes above 200 mA
                samples = [s for s in all_samples if 0 < s < 200000]
                if not samples:
                    samples = [s for s in all_samples if s > 0]
                if not samples:
                    samples = all_samples

                samples_sorted = sorted(samples)
                n = len(samples_sorted)
                p95_idx = int(n * 0.95)
                p99_idx = int(n * 0.99)

                result = {
                    "status": "ok",
                    "count": n,
                    "mean_ua": statistics.mean(samples),
                    "median_ua": statistics.median(samples),
                    "min_ua": samples_sorted[0],
                    "max_ua": samples_sorted[-1],
                    "stdev_ua": statistics.stdev(samples) if n > 1 else 0.0,
                    "p95_ua": samples_sorted[min(p95_idx, n - 1)],
                    "p99_ua": samples_sorted[min(p99_idx, n - 1)],
                }
                respond(result)

            elif action == "quit":
                respond({"status": "ok"})
                if ppk:
                    try:
                        ppk.stop_measuring()
                    except Exception:
                        pass
                    try:
                        ppk.toggle_DUT_power("OFF")
                    except Exception:
                        pass
                break

            else:
                respond({"status": "error", "error": f"unknown command: {action}"})

        except Exception as e:
            respond({"status": "error", "error": str(e)})

    sys.exit(0)


if __name__ == "__main__":
    main()
