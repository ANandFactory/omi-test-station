#!/usr/bin/env python3
"""
BLE quality test suite for Omi CV1 manufacturing line.

Tests:
  1. PER (Packet Error Rate) — send N sequenced packets via NUS, count lost/duplicate/OOO
  2. Connection Stability — hold BLE connection for N seconds, track drops and write failures
  3. Generates rich HTML report combining both results

Architecture:
  - UART serial sends commands to firmware shell (text stays on UART)
  - BLE NUS TX notifications carry binary burst/PER data (measured by host)
  - This avoids text/binary mixing on the NUS characteristic

Requires: bleak, pyserial (pip install bleak pyserial)

Usage:
    python3 ble_quality_test.py --test per                      # PER test only
    python3 ble_quality_test.py --test stability --duration 60   # stability test only
    python3 ble_quality_test.py --test all --output /tmp/r.html  # full suite + report
"""

import argparse
import asyncio
import json
import struct
import sys
import time
from datetime import datetime, timezone

try:
    from bleak import BleakClient, BleakScanner
except ImportError:
    print("ERROR: pip install bleak", file=sys.stderr)
    sys.exit(1)

try:
    import serial as pyserial
except ImportError:
    print("ERROR: pip install pyserial", file=sys.stderr)
    sys.exit(1)

OMI_DEVICE_NAMES = ["Omi MFG", "Omi"]
NUS_SERVICE_UUID = "6e400001-b5a3-f393-e0a9-e50e24dcca9e"
NUS_RX_UUID = "6e400002-b5a3-f393-e0a9-e50e24dcca9e"
NUS_TX_UUID = "6e400003-b5a3-f393-e0a9-e50e24dcca9e"
DIS_FW_REV_UUID = "00002a26-0000-1000-8000-00805f9b34fb"
DIS_MODEL_UUID = "00002a24-0000-1000-8000-00805f9b34fb"

SCAN_TIMEOUT = 10
CONNECT_TIMEOUT = 15


async def find_device(timeout=SCAN_TIMEOUT):
    print(f"Scanning for {OMI_DEVICE_NAMES} ({timeout}s)...")
    devices = await BleakScanner.discover(timeout=timeout, return_adv=True)
    for addr, (d, adv) in devices.items():
        if d.name and d.name in OMI_DEVICE_NAMES:
            print(f"  Found: {d.name} ({d.address}) RSSI={adv.rssi} dBm")
            return d, adv
    return None, None


def read_uart_conninfo(port, baud=230400):
    """Read connection info from firmware via UART."""
    info = {}
    try:
        ser = pyserial.Serial(port, baud, timeout=2)
        ser.reset_input_buffer()
        ser.write(b"\r\n")
        time.sleep(0.3)
        ser.reset_input_buffer()
        ser.write(b"ble conninfo\r\n")
        time.sleep(1.0)
        out = ser.read(ser.in_waiting or 1024).decode(errors="replace")
        ser.close()
        for line in out.split("\n"):
            if "BLE_CONN|" in line:
                for part in line.strip().split("|"):
                    if "=" in part:
                        k, v = part.split("=", 1)
                        try:
                            info[k] = int(v)
                        except ValueError:
                            info[k] = v
    except Exception as e:
        info["error"] = str(e)
    return info


# --------------- PER TEST ---------------

async def run_per_test(client, uart_port, num_packets=100, pkt_size=100):
    """PER test: firmware sends sequenced packets via NUS TX, host counts losses."""
    print(f"\n  PER Test: {num_packets} packets x {pkt_size} bytes")

    rx_packets = []
    rx_lock = asyncio.Lock()

    def on_notify(sender, data):
        ts = time.monotonic()
        rx_packets.append((ts, bytes(data)))

    await client.start_notify(NUS_TX_UUID, on_notify)
    await asyncio.sleep(0.3)

    # Trigger PER test via UART
    ser = pyserial.Serial(uart_port, 230400, timeout=2)
    ser.reset_input_buffer()
    cmd = f"ble per {num_packets} {pkt_size}\r\n"
    ser.write(cmd.encode())

    # Wait for all packets + 500ms silence
    timeout_at = time.monotonic() + max(30, num_packets * 0.1)
    last_count = 0
    while time.monotonic() < timeout_at:
        await asyncio.sleep(0.3)
        if len(rx_packets) > last_count:
            last_count = len(rx_packets)
            timeout_at = time.monotonic() + 2.0  # extend on activity
        elif len(rx_packets) > 0 and (time.monotonic() - rx_packets[-1][0]) > 1.0:
            break

    try:
        await client.stop_notify(NUS_TX_UUID)
    except Exception:
        pass

    # Read UART result
    fw_result = {}
    time.sleep(0.5)
    try:
        out = ser.read(ser.in_waiting or 4096).decode(errors="replace")
        for line in out.split("\n"):
            if "BLE_PER|done" in line:
                for part in line.strip().split("|"):
                    if "=" in part:
                        k, v = part.split("=", 1)
                        try:
                            fw_result[k] = int(v)
                        except ValueError:
                            fw_result[k] = v
    except Exception:
        pass
    ser.close()

    # Analyze received packets
    seq_numbers = []
    bad_packets = 0
    for ts, data in rx_packets:
        if len(data) >= 4:
            seq = struct.unpack(">I", data[:4])[0]
            if 0 <= seq < num_packets:
                seq_numbers.append(seq)
            else:
                bad_packets += 1
        else:
            bad_packets += 1

    # Calculate PER metrics
    received_set = set(seq_numbers)
    expected_set = set(range(num_packets))
    missing = expected_set - received_set
    duplicates = len(seq_numbers) - len(received_set)

    # Out-of-order detection
    ooo_count = 0
    for i in range(1, len(seq_numbers)):
        if seq_numbers[i] < seq_numbers[i - 1]:
            ooo_count += 1

    per_pct = (len(missing) / num_packets * 100) if num_packets > 0 else 0

    # Timing
    if len(rx_packets) >= 2:
        elapsed = rx_packets[-1][0] - rx_packets[0][0]
        total_bytes = sum(len(d) for _, d in rx_packets)
    else:
        elapsed = 0
        total_bytes = 0

    result = {
        "sent": num_packets,
        "received": len(received_set),
        "missing": len(missing),
        "duplicates": duplicates,
        "out_of_order": ooo_count,
        "bad_packets": bad_packets,
        "per_pct": round(per_pct, 2),
        "total_notifications": len(rx_packets),
        "elapsed_s": round(elapsed, 3),
        "total_bytes": total_bytes,
        "pkt_size": pkt_size,
        "fw_sent": fw_result.get("sent"),
        "fw_errors": fw_result.get("errors"),
        "fw_elapsed_ms": fw_result.get("elapsed_ms"),
    }

    # Verdict
    if per_pct == 0:
        result["verdict"] = "PASS"
        result["quality"] = "Perfect"
    elif per_pct < 1:
        result["verdict"] = "PASS"
        result["quality"] = "Excellent"
    elif per_pct < 5:
        result["verdict"] = "PASS"
        result["quality"] = "Good"
    elif per_pct < 10:
        result["verdict"] = "MARGINAL"
        result["quality"] = "Marginal"
    else:
        result["verdict"] = "FAIL"
        result["quality"] = "Poor"

    print(f"    Sent: {num_packets}, Received: {len(received_set)}, "
          f"Missing: {len(missing)}, PER: {per_pct:.2f}%")
    print(f"    Duplicates: {duplicates}, Out-of-order: {ooo_count}, "
          f"Bad: {bad_packets}")
    print(f"    Verdict: {result['verdict']} ({result['quality']})")

    return result


# --------------- STABILITY TEST ---------------

async def run_stability_test(client, duration_s=60):
    """Hold BLE connection, send periodic writes, track health."""
    print(f"\n  Stability Test: {duration_s}s hold")

    stats = {
        "writes_ok": 0,
        "writes_fail": 0,
        "notifications": 0,
        "notif_gaps": [],
        "disconnected": False,
        "last_notif_time": None,
        "max_gap_s": 0,
    }

    def on_notify(sender, data):
        now = time.monotonic()
        if stats["last_notif_time"] is not None:
            gap = now - stats["last_notif_time"]
            if gap > 2.0:
                stats["notif_gaps"].append(round(gap, 2))
            if gap > stats["max_gap_s"]:
                stats["max_gap_s"] = round(gap, 2)
        stats["last_notif_time"] = now
        stats["notifications"] += 1

    # Subscribe to NUS TX for notification monitoring
    try:
        await client.start_notify(NUS_TX_UUID, on_notify)
    except Exception:
        pass

    start = time.monotonic()
    end_at = start + duration_s
    ping_data = b"ping\r\n"

    while time.monotonic() < end_at:
        # Write a small ping every second
        try:
            await client.write_gatt_char(NUS_RX_UUID, ping_data, response=True)
            stats["writes_ok"] += 1
        except Exception:
            stats["writes_fail"] += 1
            if not client.is_connected:
                stats["disconnected"] = True
                break

        remaining = end_at - time.monotonic()
        elapsed_so_far = time.monotonic() - start
        if int(elapsed_so_far) % 10 == 0 and elapsed_so_far > 1:
            pct = int(elapsed_so_far / duration_s * 100)
            sys.stdout.write(f"\r    Progress: {pct}% ({int(elapsed_so_far)}s/{duration_s}s) "
                             f"writes={stats['writes_ok']} notifs={stats['notifications']}")
            sys.stdout.flush()

        await asyncio.sleep(1.0)

    print()  # newline after progress

    try:
        await client.stop_notify(NUS_TX_UUID)
    except Exception:
        pass

    actual_duration = time.monotonic() - start
    total_writes = stats["writes_ok"] + stats["writes_fail"]
    write_success_pct = (stats["writes_ok"] / total_writes * 100) if total_writes > 0 else 0
    uptime_pct = (actual_duration / duration_s * 100) if not stats["disconnected"] else (
        (actual_duration / duration_s * 100))

    result = {
        "duration_s": round(actual_duration, 1),
        "target_duration_s": duration_s,
        "writes_ok": stats["writes_ok"],
        "writes_fail": stats["writes_fail"],
        "write_success_pct": round(write_success_pct, 1),
        "notifications": stats["notifications"],
        "notif_gaps_gt_2s": len(stats["notif_gaps"]),
        "max_gap_s": stats["max_gap_s"],
        "disconnected": stats["disconnected"],
        "uptime_pct": round(min(uptime_pct, 100), 1),
    }

    # Verdict
    if stats["disconnected"]:
        result["verdict"] = "FAIL"
        result["quality"] = "Disconnected"
    elif stats["writes_fail"] > 0:
        result["verdict"] = "MARGINAL"
        result["quality"] = "Write failures"
    elif len(stats["notif_gaps"]) > 2:
        result["verdict"] = "MARGINAL"
        result["quality"] = "Notification gaps"
    else:
        result["verdict"] = "PASS"
        result["quality"] = "Stable"

    print(f"    Duration: {result['duration_s']}s, "
          f"Writes: {stats['writes_ok']}/{total_writes} ({write_success_pct:.0f}%)")
    print(f"    Notifications: {stats['notifications']}, "
          f"Gaps >2s: {len(stats['notif_gaps'])}, "
          f"Max gap: {stats['max_gap_s']}s")
    print(f"    Disconnected: {stats['disconnected']}")
    print(f"    Verdict: {result['verdict']} ({result['quality']})")

    return result


# --------------- REPORT ---------------

PHY_NAMES = {0: "Unknown", 1: "1M", 2: "2M", 4: "Coded"}


def generate_report(results, output_path):
    """Generate HTML report from combined test results."""
    ts = results.get("timestamp", "")
    device = results.get("device_name", "?")
    address = results.get("device_address", "?")
    mtu = results.get("mtu", 0)
    scan_rssi = results.get("scan_rssi", 0)
    conninfo = results.get("conninfo", {})

    phy_tx = PHY_NAMES.get(conninfo.get("phy_tx", 0), "?")
    phy_rx = PHY_NAMES.get(conninfo.get("phy_rx", 0), "?")
    interval = conninfo.get("interval", 0)
    interval_ms = round(interval * 1.25, 1) if interval else "?"

    per = results.get("per", {})
    stab = results.get("stability", {})

    # Overall verdict
    verdicts = []
    if per:
        verdicts.append(per.get("verdict", "?"))
    if stab:
        verdicts.append(stab.get("verdict", "?"))
    if "FAIL" in verdicts:
        overall = "FAIL"
    elif "MARGINAL" in verdicts:
        overall = "MARGINAL"
    elif verdicts:
        overall = "PASS"
    else:
        overall = "UNKNOWN"

    v_class = "pass" if overall == "PASS" else "fail"

    per_pct = per.get("per_pct", "?") if per else "N/A"
    stab_uptime = stab.get("uptime_pct", "?") if stab else "N/A"

    # PER section
    per_html = ""
    if per:
        per_v = per.get("verdict", "?")
        per_c = "pass" if per_v == "PASS" else "fail"
        per_html = f"""
<div class="card">
<h2 style="margin-top:0">Packet Error Rate (PER)</h2>
<p style="color:#8b949e;font-size:13px;margin-top:0">{per.get('sent',0)} sequenced packets via NUS TX notifications</p>
<div class="summary-grid">
<div class="summary-box"><span class="num" style="color:{'#3fb950' if per.get('per_pct',100)==0 else '#f85149'}">{per.get('per_pct','?')}%</span><span class="label">Packet Error Rate</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{per.get('received','?')}/{per.get('sent','?')}</span><span class="label">Received/Sent</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{per.get('out_of_order',0)}</span><span class="label">Out-of-Order</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{per.get('duplicates',0)}</span><span class="label">Duplicates</span></div>
</div>
<table>
<tr><th>Metric</th><th>Value</th><th>Limit</th><th>Result</th></tr>
<tr><td>Packets sent</td><td class="mono">{per.get('sent',0)}</td><td class="mono">-</td><td class="mono">-</td></tr>
<tr><td>Packets received</td><td class="mono">{per.get('received',0)}</td><td class="mono">= sent</td><td class="{per_c}">{per_v}</td></tr>
<tr><td>Missing</td><td class="mono">{per.get('missing',0)}</td><td class="mono">&lt; 5%</td><td class="{per_c}">{per.get('per_pct','?')}%</td></tr>
<tr><td>Out-of-order</td><td class="mono">{per.get('out_of_order',0)}</td><td class="mono">0 ideal</td><td class="mono">{per.get('out_of_order',0)}</td></tr>
<tr><td>Duplicates</td><td class="mono">{per.get('duplicates',0)}</td><td class="mono">0</td><td class="mono">{per.get('duplicates',0)}</td></tr>
<tr><td>Bad packets</td><td class="mono">{per.get('bad_packets',0)}</td><td class="mono">0</td><td class="mono">{per.get('bad_packets',0)}</td></tr>
<tr><td>Elapsed</td><td class="mono">{per.get('elapsed_s',0)} s</td><td class="mono">-</td><td class="mono">-</td></tr>
<tr><td>FW sent</td><td class="mono">{per.get('fw_sent','?')}</td><td class="mono">-</td><td class="mono">-</td></tr>
<tr><td>FW send errors</td><td class="mono">{per.get('fw_errors','?')}</td><td class="mono">0</td><td class="mono">{per.get('fw_errors','?')}</td></tr>
</table>
<p style="color:#8b949e;font-size:13px">PER thresholds: 0% = Perfect, &lt;1% = Excellent, &lt;5% = Good, &lt;10% = Marginal, &ge;10% = Fail.
Industry standard: &lt;1% PER for consumer BLE products at rated range.</p>
</div>"""

    # Stability section
    stab_html = ""
    if stab:
        stab_v = stab.get("verdict", "?")
        stab_c = "pass" if stab_v == "PASS" else "fail"
        stab_html = f"""
<div class="card">
<h2 style="margin-top:0">Connection Stability</h2>
<p style="color:#8b949e;font-size:13px;margin-top:0">{stab.get('target_duration_s',0)}s hold with 1/s write-with-response pings</p>
<div class="summary-grid">
<div class="summary-box"><span class="num" style="color:{'#3fb950' if stab.get('uptime_pct',0)>=99 else '#f85149'}">{stab.get('uptime_pct','?')}%</span><span class="label">Uptime</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{stab.get('write_success_pct','?')}%</span><span class="label">Write Success</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{stab.get('notifications',0)}</span><span class="label">Notifications</span></div>
<div class="summary-box"><span class="num" style="color:{'#3fb950' if stab.get('max_gap_s',0)<2 else '#f85149'}">{stab.get('max_gap_s',0)}s</span><span class="label">Max Gap</span></div>
</div>
<table>
<tr><th>Metric</th><th>Value</th><th>Limit</th><th>Result</th></tr>
<tr><td>Duration</td><td class="mono">{stab.get('duration_s',0)} s</td><td class="mono">{stab.get('target_duration_s',0)} s</td><td class="{stab_c}">{stab_v}</td></tr>
<tr><td>Writes OK</td><td class="mono">{stab.get('writes_ok',0)}</td><td class="mono">-</td><td class="mono">-</td></tr>
<tr><td>Writes failed</td><td class="mono">{stab.get('writes_fail',0)}</td><td class="mono">0</td><td class="{'pass' if stab.get('writes_fail',0)==0 else 'fail'}">{stab.get('writes_fail',0)}</td></tr>
<tr><td>Notification gaps &gt;2s</td><td class="mono">{stab.get('notif_gaps_gt_2s',0)}</td><td class="mono">&le;2</td><td class="{'pass' if stab.get('notif_gaps_gt_2s',0)<=2 else 'fail'}">{stab.get('notif_gaps_gt_2s',0)}</td></tr>
<tr><td>Max notification gap</td><td class="mono">{stab.get('max_gap_s',0)} s</td><td class="mono">&lt;5 s</td><td class="{'pass' if stab.get('max_gap_s',0)<5 else 'fail'}">{stab.get('max_gap_s',0)}s</td></tr>
<tr><td>Disconnected</td><td class="mono">{'Yes' if stab.get('disconnected') else 'No'}</td><td class="mono">No</td><td class="{'fail' if stab.get('disconnected') else 'pass'}">{'FAIL' if stab.get('disconnected') else 'OK'}</td></tr>
</table>
<p style="color:#8b949e;font-size:13px">Stability thresholds: 100% uptime + 0 write failures = PASS. Any disconnect = FAIL. Industry standard: &lt;0.1% connection drop rate over 24h for wearables.</p>
</div>"""

    html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Omi CV1 — BLE Quality Test Report</title>
<style>
body{{font-family:system-ui,-apple-system,sans-serif;max-width:960px;margin:0 auto;padding:20px;background:#0d1117;color:#c9d1d9}}
h1{{color:#58a6ff;border-bottom:1px solid #30363d;padding-bottom:10px;font-size:22px}}
h2{{color:#79c0ff;margin-top:28px;font-size:17px}}
.card{{background:#161b22;border:1px solid #30363d;border-radius:8px;padding:16px;margin:12px 0}}
table{{border-collapse:collapse;width:100%;margin:8px 0;font-size:14px}}
th,td{{border:1px solid #30363d;padding:6px 10px;text-align:left}}
th{{background:#21262d;color:#79c0ff;font-size:13px}}
.pass{{color:#3fb950;font-weight:bold}} .fail{{color:#f85149;font-weight:bold}}
.mono{{font-family:monospace;font-size:13px}}
.verdict-pass{{background:#238636;color:#fff;padding:6px 14px;border-radius:4px;font-weight:bold;font-size:16px}}
.verdict-fail{{background:#da3633;color:#fff;padding:6px 14px;border-radius:4px;font-weight:bold;font-size:16px}}
.summary-grid{{display:grid;grid-template-columns:repeat(4,1fr);gap:12px;margin:16px 0}}
.summary-box{{background:#21262d;border-radius:6px;padding:12px;text-align:center}}
.summary-box .num{{font-size:28px;font-weight:bold;display:block}}
.summary-box .label{{font-size:12px;color:#8b949e;margin-top:4px}}
.grid{{display:grid;grid-template-columns:1fr 1fr;gap:16px}}
@media(max-width:600px){{.grid{{grid-template-columns:1fr}}.summary-grid{{grid-template-columns:repeat(2,1fr)}}}}
</style>
</head><body>

<h1>Omi CV1 — BLE Quality Test Report</h1>
<p class="mono" style="color:#8b949e">PER + Connection Stability | {ts}</p>

<div class="card">
<h2 style="margin:0">Verdict: <span class="verdict-{v_class}">{overall}</span></h2>
<p style="color:#8b949e;margin:8px 0 0">{device} ({address}) | MTU {mtu} | PHY TX:{phy_tx} RX:{phy_rx} | Interval {interval_ms}ms</p>
<div class="summary-grid">
<div class="summary-box"><span class="num" style="color:{'#3fb950' if per.get('per_pct',100)==0 else '#f85149' if per else '#8b949e'}">{per_pct}{'%' if per else ''}</span><span class="label">PER</span></div>
<div class="summary-box"><span class="num" style="color:{'#3fb950' if stab and stab.get('uptime_pct',0)>=99 else '#f85149' if stab else '#8b949e'}">{stab_uptime}{'%' if stab else ''}</span><span class="label">Uptime</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{mtu}</span><span class="label">MTU</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{scan_rssi}</span><span class="label">RSSI (dBm)</span></div>
</div>
</div>

{per_html}
{stab_html}

<div class="card">
<h2 style="margin-top:0">Connection Parameters</h2>
<div class="grid">
<div>
<table>
<tr><th colspan="2">BLE Link</th></tr>
<tr><td>Device</td><td class="mono">{device}</td></tr>
<tr><td>Address</td><td class="mono">{address}</td></tr>
<tr><td>RSSI</td><td class="mono">{scan_rssi} dBm</td></tr>
<tr><td>ATT MTU</td><td class="mono">{mtu}</td></tr>
<tr><td>NUS MTU</td><td class="mono">{conninfo.get('mtu', '?')}</td></tr>
</table>
</div>
<div>
<table>
<tr><th colspan="2">Radio</th></tr>
<tr><td>PHY TX</td><td class="mono">{phy_tx}</td></tr>
<tr><td>PHY RX</td><td class="mono">{phy_rx}</td></tr>
<tr><td>Interval</td><td class="mono">{interval_ms} ms</td></tr>
<tr><td>Latency</td><td class="mono">{conninfo.get('latency', '?')}</td></tr>
<tr><td>Timeout</td><td class="mono">{conninfo.get('timeout', '?')}</td></tr>
</table>
</div>
</div>
</div>

<div class="card">
<h2 style="margin-top:0">Test Configuration</h2>
<table>
<tr><td>Device</td><td class="mono">nRF5340 + SKY66405 (Omi CV1)</td></tr>
<tr><td>Host</td><td class="mono">macOS + bleak (CoreBluetooth)</td></tr>
<tr><td>PER packets</td><td class="mono">{per.get('sent', 'N/A')}</td></tr>
<tr><td>PER packet size</td><td class="mono">{per.get('pkt_size', 'N/A')} bytes</td></tr>
<tr><td>Stability duration</td><td class="mono">{stab.get('target_duration_s', 'N/A')} s</td></tr>
<tr><td>Transport</td><td class="mono">UART (commands) + BLE NUS (data)</td></tr>
</table>
</div>

</body></html>"""

    with open(output_path, "w") as f:
        f.write(html)
    print(f"\nReport: {output_path}")


# --------------- MAIN ---------------

async def run_all(args):
    results = {
        "timestamp": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
    }

    device, adv = await find_device()
    if not device:
        results["verdict"] = "FAIL"
        results["error"] = "device not found"
        return results

    results["device_name"] = device.name
    results["device_address"] = device.address
    results["scan_rssi"] = adv.rssi if adv else None

    client = BleakClient(device.address, timeout=CONNECT_TIMEOUT)
    try:
        await client.connect()
    except Exception as e:
        results["verdict"] = "FAIL"
        results["error"] = f"connect failed: {e}"
        return results

    try:
        results["mtu"] = client.mtu_size
        print(f"  Connected: MTU={client.mtu_size}")

        # Read device info
        try:
            fw = await client.read_gatt_char(DIS_FW_REV_UUID)
            results["fw_version"] = fw.decode(errors="replace").strip("\x00")
        except Exception:
            results["fw_version"] = None
        try:
            model = await client.read_gatt_char(DIS_MODEL_UUID)
            results["model"] = model.decode(errors="replace").strip("\x00")
        except Exception:
            results["model"] = None

        print(f"  FW: {results.get('fw_version')}, Model: {results.get('model')}")

        # Connection info via UART
        if args.uart:
            conninfo = read_uart_conninfo(args.uart)
            results["conninfo"] = conninfo
            if "error" not in conninfo:
                print(f"  Conn: interval={conninfo.get('interval','?')}, "
                      f"PHY={conninfo.get('phy_tx','?')}/{conninfo.get('phy_rx','?')}, "
                      f"NUS MTU={conninfo.get('mtu','?')}")

        # PER test
        if args.test in ("per", "all"):
            per_result = await run_per_test(
                client, args.uart,
                num_packets=args.packets, pkt_size=args.pkt_size)
            results["per"] = per_result

        # Stability test
        if args.test in ("stability", "all"):
            stab_result = await run_stability_test(client, duration_s=args.duration)
            results["stability"] = stab_result

    finally:
        try:
            await client.disconnect()
        except Exception:
            pass

    return results


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 BLE quality test suite")
    parser.add_argument("--test", choices=["per", "stability", "all"], default="all")
    parser.add_argument("--packets", type=int, default=100, help="PER packet count")
    parser.add_argument("--pkt-size", type=int, default=100, help="PER packet size (bytes)")
    parser.add_argument("--duration", type=int, default=60, help="Stability test duration (s)")
    parser.add_argument("--uart", type=str, default="/dev/cu.usbmodem0000697303291",
                        help="UART serial port")
    parser.add_argument("--output", type=str, default=None, help="HTML report output path")
    parser.add_argument("--json", action="store_true", help="JSON output")
    args = parser.parse_args()

    results = asyncio.run(run_all(args))

    if args.json:
        print(json.dumps(results, indent=2))

    out = args.output or "/tmp/omi_ble_quality.html"
    generate_report(results, out)

    # Exit code based on verdicts
    per_v = results.get("per", {}).get("verdict", "PASS")
    stab_v = results.get("stability", {}).get("verdict", "PASS")
    if "FAIL" in (per_v, stab_v):
        sys.exit(1)
    sys.exit(0)


if __name__ == "__main__":
    main()
