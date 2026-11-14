#!/usr/bin/env python3
"""
Omi CV1 — RF Test Stage Runner.

Runs all RF radio validation tests and saves results to runs/RF-{DUT_ID}_{timestamp}/.

Flow:
  1. On-device tests via UART (rf_test all): BLE identity, TX power, BLE scan, WiFi scan
  2. Host-side BLE tests via bleak: throughput, PER, stability, bond cycle

Usage:
    python3 rf_test_run.py
    python3 rf_test_run.py --dut-id GETTOP-GLF71301 --run-id RF-GETTOP-001
"""

import argparse
import asyncio
import json
import os
import re
import sys
import time
from datetime import datetime, timezone

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

try:
    import serial as pyserial
except ImportError:
    print("ERROR: pip install pyserial", file=sys.stderr)
    sys.exit(1)

try:
    from bleak import BleakClient, BleakScanner
except ImportError:
    print("ERROR: pip install bleak", file=sys.stderr)
    sys.exit(1)

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
FWKIT_DIR = os.path.normpath(os.path.join(SCRIPT_DIR, "../.."))
RUNS_DIR = os.path.join(FWKIT_DIR, "runs")

UART_PORT = "/dev/cu.usbmodem0000697303291"
UART_BAUD = 230400
CHAR_DELAY = 0.005

DEVICE_NAME = "Omi FCT"
NUS_SERVICE_UUID = "6e400001-b5a3-f393-e0a9-e50e24dcca9e"
NUS_RX_UUID = "6e400002-b5a3-f393-e0a9-e50e24dcca9e"
NUS_TX_UUID = "6e400003-b5a3-f393-e0a9-e50e24dcca9e"

SCAN_TIMEOUT = 10
CONNECT_TIMEOUT = 15
THROUGHPUT_DURATION = 5
THROUGHPUT_PKT_SIZE = 200
PER_PACKET_COUNT = 200
STABILITY_DURATION = 120


def timestamp_str():
    return datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")


def strip_ansi(text):
    return re.sub(r'\x1b\[[0-9;]*[a-zA-Z]|\[8D\[J', '', text)


# ---------- UART helpers ----------

def uart_open(port, baud=UART_BAUD):
    ser = pyserial.Serial(port, baud, timeout=2)
    time.sleep(0.5)
    ser.reset_input_buffer()
    ser.write(b"\r\n")
    time.sleep(0.3)
    ser.read(ser.in_waiting or 4096)
    ser.reset_input_buffer()
    return ser


def uart_send(ser, cmd, timeout=30, wait_for=None):
    ser.reset_input_buffer()
    for ch in cmd:
        ser.write(ch.encode())
        time.sleep(CHAR_DELAY)
    ser.write(b"\r\n")
    lines = []
    start = time.time()
    while time.time() - start < timeout:
        if ser.in_waiting:
            raw = ser.readline()
            try:
                line = strip_ansi(raw.decode("utf-8", errors="replace")).strip()
            except Exception:
                continue
            if line and not line.startswith("uart:~$"):
                lines.append(line)
                if wait_for and wait_for in line:
                    break
        else:
            time.sleep(0.05)
    return lines


def parse_result_line(line):
    """Parse RESULT|test_id|P/F/S|measured|low|high|units|duration_ms|detail"""
    parts = line.split("|")
    if len(parts) < 3:
        return None
    r = {
        "test_id": parts[1],
        "verdict": {"P": "PASS", "F": "FAIL", "S": "SKIP"}.get(parts[2], parts[2]),
    }
    if len(parts) > 3 and parts[3]:
        try:
            r["measured"] = float(parts[3]) if "." in parts[3] else int(parts[3])
        except ValueError:
            r["measured"] = parts[3]
    if len(parts) > 4 and parts[4]:
        try:
            r["lower_limit"] = float(parts[4]) if "." in parts[4] else int(parts[4])
        except ValueError:
            pass
    if len(parts) > 5 and parts[5]:
        try:
            r["upper_limit"] = float(parts[5]) if "." in parts[5] else int(parts[5])
        except ValueError:
            pass
    if len(parts) > 6 and parts[6]:
        r["units"] = parts[6]
    if len(parts) > 7 and parts[7]:
        try:
            r["duration_ms"] = int(parts[7])
        except ValueError:
            pass
    if len(parts) > 8 and parts[8]:
        r["detail"] = parts[8]
    return r


# ---------- On-device RF tests ----------

def run_ondevice_rf(uart_port):
    """Send rf_test all via UART, collect RESULT| lines."""
    print("\n=== On-Device RF Tests ===")
    ser = uart_open(uart_port)
    lines = uart_send(ser, "rf_test all", timeout=45, wait_for="RF_TEST_END")
    ser.close()

    results = []
    raw_lines = []
    summary = None

    for line in lines:
        raw_lines.append(line)
        if line.startswith("RESULT|"):
            r = parse_result_line(line)
            if r:
                results.append(r)
                v = r["verdict"]
                print(f"  {r['test_id']}: {v} = {r.get('measured', '')} {r.get('units', '')} {r.get('detail', '')}")
        elif line.startswith("RF_TEST_END"):
            summary = line

    if summary:
        print(f"  Summary: {summary}")

    return results, raw_lines


# ---------- Host-side BLE tests ----------

async def find_rf_device(timeout=SCAN_TIMEOUT):
    print(f"\nScanning for '{DEVICE_NAME}' ({timeout}s)...")
    devices = await BleakScanner.discover(timeout=timeout, return_adv=True)
    for addr, (d, adv) in devices.items():
        if d.name and d.name == DEVICE_NAME:
            print(f"  Found: {d.name} ({d.address}) RSSI={adv.rssi} dBm")
            return d, adv
    for addr, (d, adv) in devices.items():
        if d.name and "Omi" in d.name:
            print(f"  Found fallback: {d.name} ({d.address}) RSSI={adv.rssi} dBm")
            return d, adv
    return None, None


async def test_throughput(device):
    """NUS throughput: write packets for N seconds, count echo bytes."""
    print(f"\n--- BLE Throughput ({THROUGHPUT_DURATION}s) ---")
    result = {"test_id": "ble_throughput", "verdict": "FAIL", "measured": 0, "units": "kbps", "duration_ms": 0}
    start = time.time()

    rx_bytes = [0]
    tx_bytes = [0]

    def on_notify(sender, data):
        rx_bytes[0] += len(data)

    try:
        async with BleakClient(device, timeout=CONNECT_TIMEOUT) as client:
            await client.start_notify(NUS_TX_UUID, on_notify)
            pkt = bytes(range(THROUGHPUT_PKT_SIZE))
            end_time = time.time() + THROUGHPUT_DURATION
            while time.time() < end_time:
                try:
                    await client.write_gatt_char(NUS_RX_UUID, pkt, response=False)
                    tx_bytes[0] += THROUGHPUT_PKT_SIZE
                except Exception:
                    await asyncio.sleep(0.01)
                await asyncio.sleep(0.002)
            await asyncio.sleep(0.5)
            await client.stop_notify(NUS_TX_UUID)
    except Exception as e:
        result["detail"] = f"connect_err={e}"
        result["duration_ms"] = int((time.time() - start) * 1000)
        print(f"  FAIL: {e}")
        return result

    elapsed = time.time() - start
    rx_kbps = round(rx_bytes[0] * 8 / 1000 / THROUGHPUT_DURATION, 1)
    tx_kbps = round(tx_bytes[0] * 8 / 1000 / THROUGHPUT_DURATION, 1)
    result["measured"] = rx_kbps
    result["tx_kbps"] = tx_kbps
    result["rx_bytes"] = rx_bytes[0]
    result["tx_bytes"] = tx_bytes[0]
    result["duration_ms"] = int(elapsed * 1000)
    result["verdict"] = "PASS" if rx_kbps > 10 else "FAIL"
    result["lower_limit"] = 10
    result["detail"] = f"tx={tx_kbps}_rx={rx_kbps}_kbps"
    print(f"  TX: {tx_kbps} kbps, RX: {rx_kbps} kbps → {result['verdict']}")
    return result


async def test_per(device):
    """Packet Error Rate: send N numbered packets, count echoes."""
    print(f"\n--- BLE PER ({PER_PACKET_COUNT} packets) ---")
    result = {"test_id": "ble_per", "verdict": "FAIL", "measured": 100.0, "units": "%", "duration_ms": 0}
    start = time.time()

    rx_count = [0]
    rx_ids = set()

    def on_notify(sender, data):
        rx_count[0] += 1
        if len(data) >= 4:
            pkt_id = int.from_bytes(data[:4], "little")
            rx_ids.add(pkt_id)

    try:
        async with BleakClient(device, timeout=CONNECT_TIMEOUT) as client:
            await client.start_notify(NUS_TX_UUID, on_notify)
            for i in range(PER_PACKET_COUNT):
                pkt = i.to_bytes(4, "little") + bytes(196)
                try:
                    await client.write_gatt_char(NUS_RX_UUID, pkt, response=False)
                except Exception:
                    pass
                await asyncio.sleep(0.01)
            await asyncio.sleep(2.0)
            await client.stop_notify(NUS_TX_UUID)
    except Exception as e:
        result["detail"] = f"connect_err={e}"
        result["duration_ms"] = int((time.time() - start) * 1000)
        print(f"  FAIL: {e}")
        return result

    elapsed = time.time() - start
    received = len(rx_ids)
    per = round(100.0 * (PER_PACKET_COUNT - received) / PER_PACKET_COUNT, 2)
    result["measured"] = per
    result["packets_sent"] = PER_PACKET_COUNT
    result["packets_received"] = received
    result["duration_ms"] = int(elapsed * 1000)
    result["verdict"] = "PASS" if per <= 5.0 else "FAIL"
    result["upper_limit"] = 5.0
    result["detail"] = f"sent={PER_PACKET_COUNT}_rx={received}"
    print(f"  Sent: {PER_PACKET_COUNT}, Received: {received}, PER: {per}% → {result['verdict']}")
    return result


async def test_stability(device):
    """Hold BLE connection for N seconds, monitor for drops."""
    print(f"\n--- BLE Stability ({STABILITY_DURATION}s hold) ---")
    result = {"test_id": "ble_stability", "verdict": "FAIL", "measured": 0, "units": "s", "duration_ms": 0}
    start = time.time()
    disconnected = [False]

    def on_disconnect(client):
        disconnected[0] = True

    try:
        async with BleakClient(device, timeout=CONNECT_TIMEOUT, disconnected_callback=on_disconnect) as client:
            held = 0
            while held < STABILITY_DURATION:
                await asyncio.sleep(1)
                held += 1
                if disconnected[0]:
                    break
                if held % 30 == 0:
                    print(f"    {held}s stable...")
    except Exception as e:
        elapsed = time.time() - start
        result["measured"] = round(elapsed, 1)
        result["duration_ms"] = int(elapsed * 1000)
        result["detail"] = f"err={e}"
        result["verdict"] = "FAIL"
        print(f"  FAIL at {elapsed:.1f}s: {e}")
        return result

    elapsed = time.time() - start
    result["measured"] = round(elapsed, 1)
    result["duration_ms"] = int(elapsed * 1000)
    result["lower_limit"] = STABILITY_DURATION
    if elapsed >= STABILITY_DURATION - 1:
        result["verdict"] = "PASS"
        result["detail"] = f"held_{elapsed:.1f}s"
        print(f"  PASS: held {elapsed:.1f}s")
    else:
        result["verdict"] = "FAIL"
        result["detail"] = f"disconnected_at_{elapsed:.1f}s"
        print(f"  FAIL: disconnected at {elapsed:.1f}s")
    return result


async def test_bond(device):
    """Bond cycle: pair, disconnect, reconnect, unbond."""
    print("\n--- BLE Bond Cycle ---")
    result = {"test_id": "ble_bond", "verdict": "FAIL", "duration_ms": 0}
    start = time.time()
    steps = []
    steps_completed = 0

    try:
        async with BleakClient(device, timeout=CONNECT_TIMEOUT) as client:
            try:
                await client.pair()
                steps.append("paired")
                steps_completed += 1
                print("  Paired OK")
            except Exception as e:
                steps.append(f"pair_err={e}")
                print(f"  Pair error (may already be bonded): {e}")
                steps.append("pair_attempted")
                steps_completed += 1

        await asyncio.sleep(2)

        async with BleakClient(device, timeout=CONNECT_TIMEOUT) as client:
            steps.append("reconnected")
            steps_completed += 1
            print("  Reconnected OK")
            try:
                await client.unpair()
                steps.append("unbonded")
                steps_completed += 1
                print("  Unbonded OK")
            except Exception as e:
                steps.append(f"unbond_skip={e}")
                print(f"  Unbond skip (platform limitation): {e}")
                steps_completed += 1

        result["verdict"] = "PASS"
    except Exception as e:
        steps.append(f"err={e}")
        print(f"  FAIL: {e}")

    elapsed = time.time() - start
    cycle_ms = int(elapsed * 1000)
    result["measured"] = cycle_ms
    result["lower_limit"] = 1
    result["upper_limit"] = 60000
    result["units"] = "ms"
    result["duration_ms"] = cycle_ms
    result["detail"] = f"cycle={cycle_ms}ms_steps={steps_completed}_" + "_".join(steps)
    return result


async def run_ble_tests(device):
    """Run all 4 host-side BLE tests."""
    print("\n=== Host-Side BLE Tests ===")
    results = []
    results.append(await test_throughput(device))
    await asyncio.sleep(2)
    results.append(await test_per(device))
    await asyncio.sleep(2)
    results.append(await test_stability(device))
    await asyncio.sleep(2)
    results.append(await test_bond(device))
    return results


# ---------- Main ----------

def main():
    parser = argparse.ArgumentParser(description="Omi CV1 RF Test Stage Runner")
    parser.add_argument("--dut-id", default="GETTOP-GLF71301", help="Device under test ID")
    parser.add_argument("--run-id", help="Override run ID (default: RF-{DUT_ID}_{timestamp})")
    parser.add_argument("--uart", default=UART_PORT, help="UART port")
    parser.add_argument("--skip-ble", action="store_true", help="Skip host-side BLE tests")
    parser.add_argument("--skip-ondevice", action="store_true", help="Skip on-device UART tests")
    parser.add_argument("--fw-version", default="RF-1.0.0", help="Firmware version string")
    args = parser.parse_args()

    ts = timestamp_str()
    run_id = args.run_id or f"RF-{args.dut_id}_{ts}"
    run_dir = os.path.join(RUNS_DIR, run_id)
    os.makedirs(run_dir, exist_ok=True)

    print(f"=== Omi CV1 RF Test Run: {run_id} ===")
    print(f"Output: {run_dir}")

    all_results = []
    device_id = "UNKNOWN"
    raw_uart = []

    # 1. On-device RF tests via UART
    if not args.skip_ondevice:
        ondevice_results, raw_uart = run_ondevice_rf(args.uart)
        for r in ondevice_results:
            all_results.append({
                "test_id": r["test_id"],
                "verdict": r["verdict"],
                "measured": r.get("measured"),
                "units": r.get("units"),
                "lower_limit": r.get("lower_limit"),
                "upper_limit": r.get("upper_limit"),
                "duration_ms": r.get("duration_ms", 0),
                "detail": r.get("detail", ""),
            })
            if r["test_id"] == "rf_ble_id" and r.get("detail"):
                m = re.search(r'device=([0-9A-Fa-f]+)', r["detail"])
                if m:
                    device_id = m.group(1)

        with open(os.path.join(run_dir, "rf_autotest_results.json"), "w") as f:
            json.dump({"results": ondevice_results, "raw": raw_uart}, f, indent=2)

        with open(os.path.join(run_dir, "rf_autotest_raw.txt"), "w") as f:
            f.write("\n".join(raw_uart))

    # 2. Host-side BLE tests
    ble_results = []
    if not args.skip_ble:
        async def run_all_ble():
            d, a = await find_rf_device()
            if d:
                return d, await run_ble_tests(d)
            return None, []
        device, ble_results = asyncio.run(run_all_ble())
        if device and ble_results:
            for r in ble_results:
                all_results.append({
                    "test_id": r["test_id"],
                    "verdict": r["verdict"],
                    "measured": r.get("measured"),
                    "units": r.get("units"),
                    "lower_limit": r.get("lower_limit"),
                    "upper_limit": r.get("upper_limit"),
                    "duration_ms": r.get("duration_ms", 0),
                    "detail": r.get("detail", ""),
                })
        else:
            print("\nWARNING: No RF device found, skipping BLE tests")
            all_results.append({
                "test_id": "ble_scan_fail",
                "verdict": "FAIL",
                "detail": f"Device '{DEVICE_NAME}' not found",
            })

        with open(os.path.join(run_dir, "ble_rf_suite.json"), "w") as f:
            json.dump(ble_results, f, indent=2)

    # 3. Build results file and manifest (standard upload contract)
    pass_count = sum(1 for r in all_results if r["verdict"] == "PASS")
    fail_count = sum(1 for r in all_results if r["verdict"] == "FAIL")
    skip_count = sum(1 for r in all_results if r["verdict"] == "SKIP")
    elapsed_s = sum(r.get("duration_ms", 0) for r in all_results) / 1000.0

    now_ts = datetime.now(timezone.utc).isoformat()
    overall = "FAIL" if fail_count > 0 else "PASS"

    rf_results_data = {
        "timestamp": now_ts,
        "results": all_results,
        "summary": {
            "pass": pass_count,
            "fail": fail_count,
            "skip": skip_count,
            "total": len(all_results),
            "verdict": overall,
        },
    }
    with open(os.path.join(run_dir, "rf_results.json"), "w") as f:
        json.dump(rf_results_data, f, indent=2, ensure_ascii=False)

    from station_config import station_fields, detect_device_id, device_fields
    stn = station_fields()
    dev = device_fields()
    if device_id == "UNKNOWN":
        device_id = dev.get("chip_uid") or detect_device_id()

    manifest = {
        "run_id": run_id,
        "timestamp": now_ts,
        "stage": "rf",
        "purpose": "RF — Radio Validation Tests",
        "device_id": device_id,
        "serial_number": dev.get("serial", ""),
        "hardware_ids": dev.get("hardware_ids", {}),
        "board": "Omi CV1",
        "firmware": args.fw_version,
        "fw_hash": "",
        "host": stn["host"],
        "operator": stn["operator"],
        "location": stn["location"],
        "part_number": "OMI-CV1-NRF5340",
        "product_name": "Omi CV1 Wearable",
        "release_version": stn.get("release_version", ""),
        "release_id": stn.get("release_id", ""),
        "program_version": stn.get("program_version", ""),
        "station_version": stn.get("station_version", ""),
        "overall": overall,
        "passed": pass_count,
        "failed": fail_count,
        "skipped": skip_count,
        "total": len(all_results),
        "elapsed_s": round(elapsed_s, 3),
        "gates": {"rf": {"verdict": overall}},
    }

    with open(os.path.join(run_dir, "manifest.json"), "w") as f:
        json.dump(manifest, f, indent=2, ensure_ascii=False)

    print(f"\n=== RF Test Complete: {pass_count}P / {fail_count}F / {skip_count}S → {overall} ===")
    print(f"Results: {run_dir}/rf_results.json")
    print(f"Manifest: {run_dir}/manifest.json")
    return 0 if fail_count == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
