#!/usr/bin/env python3
"""
BLE bond/pair cycle test for Omi CV1 manufacturing line.

Tests the complete bonding lifecycle:
  1. Connect + pair (Just Works)
  2. Verify bond is stored (firmware reports bonded=1, sec=2)
  3. Disconnect
  4. Reconnect from bond (encrypted reconnection)
  5. Verify encryption is active on reconnect
  6. Unbond (clear all bonds)
  7. Verify clean state
  8. Repeat for N cycles

Architecture:
  - UART serial sends bond/unbond commands to firmware shell
  - BLE (bleak) handles connect/disconnect/pair operations
  - bleak on macOS uses CoreBluetooth which supports Just Works pairing

Requires: bleak, pyserial (pip install bleak pyserial)

Usage:
    python3 ble_bond_test.py --cycles 3 --output /tmp/omi_ble_bond.html
    python3 ble_bond_test.py --cycles 1 --uart /dev/cu.usbmodem0000697303291
"""

import argparse
import asyncio
import json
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

SCAN_TIMEOUT = 10
CONNECT_TIMEOUT = 15


async def find_device(timeout=SCAN_TIMEOUT):
    print(f"  Scanning for {OMI_DEVICE_NAMES} ({timeout}s)...")
    devices = await BleakScanner.discover(timeout=timeout, return_adv=True)
    for addr, (d, adv) in devices.items():
        if d.name and d.name in OMI_DEVICE_NAMES:
            print(f"    Found: {d.name} ({d.address}) RSSI={adv.rssi} dBm")
            return d, adv
    return None, None


def uart_command(port, cmd, baud=230400, wait=1.5):
    """Send a shell command via UART and return the output lines."""
    lines = []
    try:
        ser = pyserial.Serial(port, baud, timeout=2)
        ser.reset_input_buffer()
        ser.write(b"\r\n")
        time.sleep(0.3)
        ser.reset_input_buffer()
        ser.write(f"{cmd}\r\n".encode())
        time.sleep(wait)
        out = ser.read(ser.in_waiting or 4096).decode(errors="replace")
        ser.close()
        lines = [l.strip() for l in out.split("\n") if l.strip()]
    except Exception as e:
        lines = [f"UART_ERROR|{e}"]
    return lines


def parse_uart_kv(lines, prefix):
    """Parse key=value pairs from UART output lines matching prefix."""
    result = {}
    for line in lines:
        if prefix in line:
            for part in line.split("|"):
                if "=" in part:
                    k, v = part.split("=", 1)
                    try:
                        result[k] = int(v)
                    except ValueError:
                        result[k] = v
    return result


async def run_bond_cycle(cycle_num, device_address, uart_port):
    """Run a single bond/pair/unbond cycle. Returns cycle result dict."""
    result = {
        "cycle": cycle_num,
        "steps": [],
        "verdict": "PASS",
    }

    def step(name, status, detail=""):
        entry = {"name": name, "status": status, "detail": detail,
                 "time": round(time.monotonic(), 3)}
        result["steps"].append(entry)
        icon = "OK" if status == "pass" else "FAIL" if status == "fail" else "SKIP"
        print(f"    [{icon}] {name}: {detail}")
        if status == "fail":
            result["verdict"] = "FAIL"

    # Step 0: Ensure clean state — unbond before starting
    lines = uart_command(uart_port, "ble unbond")
    unbond_ok = any("BLE_UNBOND|done" in l for l in lines)
    step("pre-unbond", "pass" if unbond_ok else "warn",
         "cleared" if unbond_ok else "unbond returned error (may be empty)")

    # Step 1: Connect
    t0 = time.monotonic()
    client = BleakClient(device_address, timeout=CONNECT_TIMEOUT)
    try:
        await client.connect()
    except Exception as e:
        step("connect", "fail", str(e))
        return result

    connect_ms = int((time.monotonic() - t0) * 1000)
    step("connect", "pass", f"{connect_ms}ms, MTU={client.mtu_size}")
    result["mtu"] = client.mtu_size

    try:
        # Step 2: Pair via firmware-initiated security (CoreBluetooth doesn't expose pair())
        await asyncio.sleep(1.0)
        t0 = time.monotonic()
        lines = uart_command(uart_port, "ble bond", wait=3.0)
        pair_ms = int((time.monotonic() - t0) * 1000)
        bond_done = any("BLE_BOND|done" in l for l in lines)
        bond_failed = any("BLE_BOND|failed" in l for l in lines)
        bond_kv = parse_uart_kv(lines, "BLE_BOND|")
        if bond_done:
            step("pair", "pass",
                 f"bonded={bond_kv.get('bonded','?')}, sec={bond_kv.get('sec','?')} in {pair_ms}ms")
        elif bond_failed:
            step("pair", "fail",
                 f"reason={bond_kv.get('reason','?')}, sec={bond_kv.get('sec','?')} in {pair_ms}ms")
        else:
            sec_val = bond_kv.get("sec", 0)
            step("pair", "pass" if isinstance(sec_val, int) and sec_val >= 2 else "warn",
                 f"sec={sec_val} in {pair_ms}ms")

        # Step 3: Verify bond via firmware
        await asyncio.sleep(0.5)
        lines = uart_command(uart_port, "ble bondinfo")
        info = parse_uart_kv(lines, "BLE_BONDINFO|total")
        total_bonds = info.get("total", 0)
        sec_level = info.get("sec", 0)
        step("verify-bond",
             "pass" if total_bonds >= 1 and sec_level >= 2 else "fail",
             f"bonds={total_bonds}, sec_level={sec_level}")
        result["sec_level_after_pair"] = sec_level
        result["bonds_after_pair"] = total_bonds

        # Step 4: Verify encrypted GATT read
        try:
            fw = await client.read_gatt_char(DIS_FW_REV_UUID)
            fw_str = fw.decode(errors="replace").strip("\x00")
            step("encrypted-read", "pass", f"FW={fw_str}")
        except Exception as e:
            step("encrypted-read", "fail", str(e))

        # Step 5: Disconnect
        await client.disconnect()
        step("disconnect", "pass", "clean disconnect")
        await asyncio.sleep(2.0)

        # Step 6: Reconnect (should use bond for encrypted reconnection)
        t0 = time.monotonic()
        client2 = BleakClient(device_address, timeout=CONNECT_TIMEOUT)
        try:
            await client2.connect()
        except Exception as e:
            step("reconnect", "fail", str(e))
            return result

        reconnect_ms = int((time.monotonic() - t0) * 1000)
        step("reconnect", "pass", f"{reconnect_ms}ms, MTU={client2.mtu_size}")
        result["reconnect_ms"] = reconnect_ms

        try:
            # Step 7: Request encryption on reconnect (uses stored bond)
            await asyncio.sleep(1.0)
            uart_command(uart_port, "ble bond", wait=3.0)
            await asyncio.sleep(0.5)
            lines = uart_command(uart_port, "ble bondinfo")
            info2 = parse_uart_kv(lines, "BLE_BONDINFO|total")
            sec2 = info2.get("sec", 0)
            step("verify-reconnect-enc",
                 "pass" if sec2 >= 2 else "fail",
                 f"sec_level={sec2}")
            result["sec_level_reconnect"] = sec2

            # Step 8: Encrypted GATT read on reconnect
            try:
                fw2 = await client2.read_gatt_char(DIS_FW_REV_UUID)
                fw2_str = fw2.decode(errors="replace").strip("\x00")
                step("reconnect-read", "pass", f"FW={fw2_str}")
            except Exception as e:
                step("reconnect-read", "fail", str(e))

        finally:
            try:
                await client2.disconnect()
            except Exception:
                pass

        # Step 9: Unbond
        await asyncio.sleep(1.0)
        lines = uart_command(uart_port, "ble unbond")
        unbond_ok = any("BLE_UNBOND|done" in l for l in lines)
        step("unbond", "pass" if unbond_ok else "fail",
             "bonds cleared" if unbond_ok else "unbond failed")

        # Step 10: Verify clean state
        await asyncio.sleep(0.5)
        lines = uart_command(uart_port, "ble bondinfo")
        info3 = parse_uart_kv(lines, "BLE_BONDINFO|total")
        total3 = info3.get("total", 0)
        step("verify-clean", "pass" if total3 == 0 else "fail",
             f"bonds={total3}")
        result["bonds_after_unbond"] = total3

    except Exception as e:
        step("unexpected", "fail", str(e))
    finally:
        try:
            if client.is_connected:
                await client.disconnect()
        except Exception:
            pass

    return result


def generate_report(results, output_path):
    """Generate HTML report from bond test results."""
    ts = results.get("timestamp", "")
    device = results.get("device_name", "?")
    address = results.get("device_address", "?")
    cycles = results.get("cycles", [])
    num_cycles = len(cycles)
    passed = sum(1 for c in cycles if c["verdict"] == "PASS")
    failed = num_cycles - passed

    overall = "PASS" if failed == 0 and num_cycles > 0 else "FAIL"
    v_class = "pass" if overall == "PASS" else "fail"

    cycles_html = ""
    for c in cycles:
        v = c["verdict"]
        vc = "pass" if v == "PASS" else "fail"
        steps_rows = ""
        for s in c["steps"]:
            sc = "pass" if s["status"] == "pass" else "fail" if s["status"] == "fail" else "mono"
            icon = "&#10003;" if s["status"] == "pass" else "&#10007;" if s["status"] == "fail" else "&#9888;"
            steps_rows += (f'<tr><td class="{sc}">{icon}</td>'
                           f'<td>{s["name"]}</td>'
                           f'<td class="mono">{s["detail"]}</td></tr>\n')

        cycles_html += f"""
<div class="card">
<h2 style="margin-top:0">Cycle {c['cycle']} — <span class="{vc}">{v}</span></h2>
<table>
<tr><th style="width:30px"></th><th>Step</th><th>Detail</th></tr>
{steps_rows}
</table>
</div>"""

    html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Omi CV1 — BLE Bond/Pair Test Report</title>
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
@media(max-width:600px){{.summary-grid{{grid-template-columns:repeat(2,1fr)}}}}
</style>
</head><body>

<h1>Omi CV1 — BLE Bond/Pair Cycle Test</h1>
<p class="mono" style="color:#8b949e">Connect &rarr; Pair &rarr; Verify &rarr; Disconnect &rarr; Reconnect &rarr; Unbond | {ts}</p>

<div class="card">
<h2 style="margin:0">Verdict: <span class="verdict-{v_class}">{overall}</span></h2>
<p style="color:#8b949e;margin:8px 0 0">{device} ({address})</p>
<div class="summary-grid">
<div class="summary-box"><span class="num" style="color:{'#3fb950' if overall=='PASS' else '#f85149'}">{passed}/{num_cycles}</span><span class="label">Cycles Passed</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{num_cycles}</span><span class="label">Total Cycles</span></div>
<div class="summary-box"><span class="num" style="color:{'#3fb950' if failed==0 else '#f85149'}">{failed}</span><span class="label">Failed</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{sum(len(c['steps']) for c in cycles)}</span><span class="label">Total Steps</span></div>
</div>
</div>

{cycles_html}

<div class="card">
<h2 style="margin-top:0">Test Protocol</h2>
<table>
<tr><td>Device</td><td class="mono">nRF5340 + SKY66405 (Omi CV1)</td></tr>
<tr><td>Pairing</td><td class="mono">Just Works (BT_SECURITY_L2)</td></tr>
<tr><td>Host</td><td class="mono">macOS + bleak (CoreBluetooth)</td></tr>
<tr><td>Transport</td><td class="mono">UART (commands) + BLE (connect/pair)</td></tr>
<tr><td>Bond storage</td><td class="mono">NVS (flash-backed, persistent)</td></tr>
</table>
<p style="color:#8b949e;font-size:13px">Industry standard: bond/pair cycle test validates that BLE security works across
connect/disconnect cycles. Key checks: pairing completes, encryption is active (sec&ge;2),
bond persists across reconnection, unbond clears cleanly.</p>
</div>

</body></html>"""

    with open(output_path, "w") as f:
        f.write(html)
    print(f"\nReport: {output_path}")


async def run_all(args):
    results = {
        "timestamp": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "cycles": [],
    }

    device, adv = await find_device()
    if not device:
        print("ERROR: Device not found")
        results["verdict"] = "FAIL"
        results["error"] = "device not found"
        return results

    results["device_name"] = device.name
    results["device_address"] = device.address
    results["scan_rssi"] = adv.rssi if adv else None

    print(f"\nRunning {args.cycles} bond/pair cycle(s)...")

    for i in range(1, args.cycles + 1):
        print(f"\n--- Cycle {i}/{args.cycles} ---")
        cycle_result = await run_bond_cycle(i, device.address, args.uart)
        results["cycles"].append(cycle_result)

        if i < args.cycles:
            print("  Waiting 3s before next cycle...")
            await asyncio.sleep(3.0)

    passed = sum(1 for c in results["cycles"] if c["verdict"] == "PASS")
    results["verdict"] = "PASS" if passed == args.cycles else "FAIL"
    print(f"\n{'='*40}")
    print(f"Result: {passed}/{args.cycles} cycles PASS — {results['verdict']}")

    return results


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 BLE bond/pair cycle test")
    parser.add_argument("--cycles", type=int, default=3, help="Number of bond/pair cycles")
    parser.add_argument("--uart", type=str, default="/dev/cu.usbmodem0000697303291",
                        help="UART serial port")
    parser.add_argument("--output", type=str, default=None, help="HTML report output path")
    parser.add_argument("--json", action="store_true", help="JSON output")
    args = parser.parse_args()

    results = asyncio.run(run_all(args))

    if args.json:
        print(json.dumps(results, indent=2))

    out = args.output or "/tmp/omi_ble_bond.html"
    generate_report(results, out)

    if results.get("verdict") == "FAIL":
        sys.exit(1)
    sys.exit(0)


if __name__ == "__main__":
    main()
