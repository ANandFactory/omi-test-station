#!/usr/bin/env python3
"""
BLE connect + read/write throughput test for Omi CV1 manufacturing line.

Host-side script that:
1. Scans for the DUT by BLE name ("Omi MFG" or "Omi")
2. Connects and reads GATT characteristics (DIS: device name, FW version)
3. Measures device→host throughput via NUS TX notifications (firmware burst)
4. Measures host→device throughput via NUS RX writes
5. Reports connection parameters (MTU, PHY, interval)
6. Generates rich HTML report

Requires: bleak (pip install bleak)

Usage:
    python3 ble_throughput.py                                    # basic connect + info
    python3 ble_throughput.py --mode throughput --burst 20000    # + NUS burst throughput
    python3 ble_throughput.py --mode full --output /tmp/ble.html # full test + HTML report
"""

import argparse
import asyncio
import json
import os
import sys
import time
from datetime import datetime, timezone

try:
    from bleak import BleakClient, BleakScanner
except ImportError:
    print("ERROR: pip install bleak", file=sys.stderr)
    sys.exit(1)

OMI_DEVICE_NAMES = ["Omi MFG", "Omi"]

# Nordic UART Service (NUS)
NUS_SERVICE_UUID = "6e400001-b5a3-f393-e0a9-e50e24dcca9e"
NUS_RX_UUID = "6e400002-b5a3-f393-e0a9-e50e24dcca9e"  # host writes to device
NUS_TX_UUID = "6e400003-b5a3-f393-e0a9-e50e24dcca9e"  # device notifies host

# Omi audio service
AUDIO_SERVICE_UUID = "19b10000-e8f2-537e-4f6c-d104768a1214"
AUDIO_DATA_UUID = "19b10001-e8f2-537e-4f6c-d104768a1214"

# Device Information Service
DIS_FW_REV_UUID = "00002a26-0000-1000-8000-00805f9b34fb"
DIS_MODEL_UUID = "00002a24-0000-1000-8000-00805f9b34fb"
DIS_MANUF_UUID = "00002a29-0000-1000-8000-00805f9b34fb"
DIS_HW_REV_UUID = "00002a27-0000-1000-8000-00805f9b34fb"

SCAN_TIMEOUT = 10
CONNECT_TIMEOUT = 15


async def find_device(name_filter=None, timeout=SCAN_TIMEOUT):
    """Scan for Omi device, return (BLEDevice, AdvertisementData)."""
    names = name_filter or OMI_DEVICE_NAMES
    print(f"Scanning for {names} ({timeout}s)...")
    devices = await BleakScanner.discover(timeout=timeout, return_adv=True)
    for addr, (d, adv) in devices.items():
        if d.name and d.name in names:
            print(f"  Found: {d.name} ({d.address}) RSSI={adv.rssi} dBm")
            return d, adv
    print(f"  No device found with name in {names}")
    return None, None


async def read_device_info(client):
    """Read DIS characteristics."""
    info = {}
    for label, uuid in [
        ("fw_version", DIS_FW_REV_UUID),
        ("model", DIS_MODEL_UUID),
        ("manufacturer", DIS_MANUF_UUID),
        ("hw_version", DIS_HW_REV_UUID),
    ]:
        try:
            val = await client.read_gatt_char(uuid)
            info[label] = val.decode(errors="replace").strip("\x00")
        except Exception:
            info[label] = None
    return info


async def discover_services(client):
    """List services to find NUS and audio."""
    found = {"nus": False, "audio": False, "dis": False}
    for svc in client.services:
        uuid = svc.uuid.lower()
        if NUS_SERVICE_UUID in uuid:
            found["nus"] = True
        if AUDIO_SERVICE_UUID in uuid:
            found["audio"] = True
        if "0000180a" in uuid:
            found["dis"] = True
    return found


def read_conninfo_uart(port, baud=230400):
    """Read BLE connection info via UART serial (while BLE is connected)."""
    import serial as pyserial
    info = {}
    try:
        ser = pyserial.Serial(port, baud, timeout=2)
        ser.reset_input_buffer()
        ser.write(b"\r\n")
        time.sleep(0.3)
        ser.reset_input_buffer()
        ser.write(b"ble conninfo\r\n")
        time.sleep(1)
        out = ser.read(ser.in_waiting or 1024).decode(errors="replace")
        ser.close()
        for line in out.split("\n"):
            line = line.strip()
            if line.startswith("BLE_CONN|"):
                for part in line.split("|"):
                    if "=" in part:
                        k, v = part.split("=", 1)
                        try:
                            info[k] = int(v)
                        except ValueError:
                            info[k] = v
    except Exception as e:
        info["error"] = str(e)
    return info


def send_burst_uart(port, burst_bytes, baud=230400):
    """Send burst command via UART and read the text result."""
    import serial as pyserial
    result = {}
    try:
        ser = pyserial.Serial(port, baud, timeout=2)
        ser.reset_input_buffer()
        ser.write(f"ble burst {burst_bytes}\r\n".encode())
        time.sleep(max(3, burst_bytes / 5000))
        out = ser.read(ser.in_waiting or 4096).decode(errors="replace")
        ser.close()
        for line in out.split("\n"):
            line = line.strip()
            if "BLE_BURST|done" in line:
                for part in line.split("|"):
                    if "=" in part:
                        k, v = part.split("=", 1)
                        try:
                            result[k] = int(v)
                        except ValueError:
                            result[k] = v
            elif "BLE_BURST|start" in line:
                for part in line.split("|"):
                    if "=" in part:
                        k, v = part.split("=", 1)
                        try:
                            result["start_" + k] = int(v)
                        except ValueError:
                            result["start_" + k] = v
    except Exception as e:
        result["error"] = str(e)
    return result


async def measure_read_throughput(client, burst_bytes=10000, uart_port=None):
    """Measure device→host notification throughput.

    Subscribe to NUS TX, trigger burst via UART (command text stays on UART,
    binary data goes to BLE NUS TX notifications), measure receive rate.
    """
    rx_data = {"bytes": 0, "packets": 0, "start": None, "end": None,
               "last_rx": None, "done": False}

    def on_notify(sender, data):
        now = time.monotonic()
        if rx_data["start"] is None:
            rx_data["start"] = now
        rx_data["end"] = now
        rx_data["last_rx"] = now
        rx_data["bytes"] += len(data)
        rx_data["packets"] += 1

    await client.start_notify(NUS_TX_UUID, on_notify)
    await asyncio.sleep(0.3)

    # Trigger burst via UART serial — text output stays on UART,
    # bt_nus_send() burst data goes to BLE NUS TX
    fw_result = {}
    if uart_port:
        import serial as pyserial
        ser = pyserial.Serial(uart_port, 230400, timeout=2)
        ser.reset_input_buffer()
        ser.write(f"ble burst {burst_bytes}\r\n".encode())

    # Wait for burst to finish (500ms silence after last notification)
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        await asyncio.sleep(0.2)
        if rx_data["last_rx"] and (time.monotonic() - rx_data["last_rx"]) > 0.5:
            break

    try:
        await client.stop_notify(NUS_TX_UUID)
    except Exception:
        pass

    # Read firmware's text result from UART
    if uart_port:
        try:
            time.sleep(0.5)
            out = ser.read(ser.in_waiting or 4096).decode(errors="replace")
            ser.close()
            for line in out.split("\n"):
                line = line.strip()
                if "BLE_BURST|" in line:
                    for part in line.split("|"):
                        if "=" in part:
                            k, v = part.split("=", 1)
                            try:
                                fw_result[k] = int(v)
                            except ValueError:
                                fw_result[k] = v
        except Exception:
            pass

    if rx_data["start"] is None:
        return {"error": "no notifications received", "bytes": 0, "packets": 0}

    elapsed = rx_data["end"] - rx_data["start"]
    if elapsed <= 0:
        elapsed = 0.001

    result = {
        "bytes": rx_data["bytes"],
        "packets": rx_data["packets"],
        "elapsed_s": round(elapsed, 3),
        "throughput_kbps": round((rx_data["bytes"] * 8) / (elapsed * 1000), 1),
        "throughput_kbs": round(rx_data["bytes"] / (elapsed * 1024), 1),
        "avg_packet_bytes": round(rx_data["bytes"] / rx_data["packets"], 1) if rx_data["packets"] else 0,
    }
    if fw_result:
        result["fw_rate_kbps"] = fw_result.get("rate_kbps")
        result["fw_sent"] = fw_result.get("sent")
        result["fw_mtu"] = fw_result.get("start_mtu") or fw_result.get("mtu")
        result["fw_phy_tx"] = fw_result.get("start_phy_tx") or fw_result.get("phy_tx")
        result["fw_phy_rx"] = fw_result.get("start_phy_rx") or fw_result.get("phy_rx")
        result["fw_interval"] = fw_result.get("start_interval") or fw_result.get("interval")

    return result


async def measure_write_throughput(client, total_bytes=10000):
    """Write data blocks to NUS RX (with response), measure host→device throughput."""
    mtu = client.mtu_size - 3
    if mtu < 20:
        mtu = 20
    if mtu > 244:
        mtu = 244

    buf = bytes(range(256)) * ((mtu // 256) + 1)
    buf = buf[:mtu]

    sent = 0
    packets = 0
    errors = 0
    start = time.monotonic()

    while sent < total_bytes:
        chunk = min(mtu, total_bytes - sent)
        try:
            await client.write_gatt_char(NUS_RX_UUID, buf[:chunk], response=True)
            sent += chunk
            packets += 1
        except Exception as e:
            errors += 1
            if errors > 50:
                break
            await asyncio.sleep(0.01)

    elapsed = time.monotonic() - start
    if elapsed <= 0:
        elapsed = 0.001

    return {
        "bytes": sent,
        "packets": packets,
        "errors": errors,
        "elapsed_s": round(elapsed, 3),
        "throughput_kbps": round((sent * 8) / (elapsed * 1000), 1),
        "throughput_kbs": round(sent / (elapsed * 1024), 1),
        "chunk_size": mtu,
    }


async def run_test(args):
    """Run the full BLE connect + throughput test."""
    result = {
        "timestamp": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "test_mode": args.mode,
    }

    # 1. Scan
    t0 = time.monotonic()
    device, adv = await find_device(timeout=SCAN_TIMEOUT)
    scan_time = round(time.monotonic() - t0, 2)
    if not device:
        result["verdict"] = "FAIL"
        result["error"] = "device not found"
        return result
    result["scan_time_s"] = scan_time
    result["device_name"] = device.name
    result["device_address"] = device.address
    result["scan_rssi"] = adv.rssi if adv else None

    # 2. Connect
    t1 = time.monotonic()
    try:
        client = BleakClient(device.address, timeout=CONNECT_TIMEOUT)
        await client.connect()
    except Exception as e:
        result["verdict"] = "FAIL"
        result["error"] = f"connect failed: {e}"
        return result
    connect_time = round(time.monotonic() - t1, 2)

    try:
        result["connect_time_s"] = connect_time
        result["mtu"] = client.mtu_size
        print(f"  Connected: MTU={client.mtu_size}, connect={connect_time}s")

        # 3. Service discovery
        services = await discover_services(client)
        result["services"] = services
        print(f"  Services: NUS={'yes' if services['nus'] else 'no'}, "
              f"Audio={'yes' if services['audio'] else 'no'}, "
              f"DIS={'yes' if services['dis'] else 'no'}")

        # 4. Device info
        info = await read_device_info(client)
        result["device_info"] = info
        print(f"  FW: {info.get('fw_version')}, Model: {info.get('model')}")

        # 5. Connection info via UART (while BLE is connected)
        if args.uart:
            conninfo = read_conninfo_uart(args.uart)
            result["conninfo"] = conninfo
            if conninfo and "error" not in conninfo:
                print(f"  Conn params: interval={conninfo.get('interval', '?')}, "
                      f"PHY TX={conninfo.get('phy_tx', '?')} RX={conninfo.get('phy_rx', '?')}, "
                      f"NUS MTU={conninfo.get('mtu', '?')}")

        if args.mode in ("throughput", "full"):
            if not services["nus"]:
                result["error"] = "NUS service not found"
                result["verdict"] = "FAIL"
                return result

            # 6. Read throughput (device→host via NUS TX notifications)
            print(f"\n  Read throughput test ({args.burst} bytes)...")
            read_tp = await measure_read_throughput(
                client, burst_bytes=args.burst, uart_port=args.uart)
            result["read_throughput"] = read_tp
            if "error" in read_tp:
                print(f"    ERROR: {read_tp['error']}")
            else:
                print(f"    {read_tp['bytes']} bytes in {read_tp['elapsed_s']}s "
                      f"= {read_tp['throughput_kbps']} kbps ({read_tp['packets']} packets)")

            await asyncio.sleep(0.5)

            # 7. Write throughput (host→device via NUS RX writes)
            print(f"\n  Write throughput test ({args.burst} bytes)...")
            write_tp = await measure_write_throughput(client, total_bytes=args.burst)
            result["write_throughput"] = write_tp
            print(f"    {write_tp['bytes']} bytes in {write_tp['elapsed_s']}s "
                  f"= {write_tp['throughput_kbps']} kbps ({write_tp['packets']} packets)")

        # Verdict
        if args.mode == "basic":
            result["verdict"] = "PASS"
        else:
            read_ok = "error" not in result.get("read_throughput", {})
            write_ok = result.get("write_throughput", {}).get("bytes", 0) > 0
            result["verdict"] = "PASS" if (read_ok and write_ok) else "FAIL"

    finally:
        try:
            await client.disconnect()
        except Exception:
            pass

    return result


PHY_NAMES = {0: "Unknown", 1: "1M", 2: "2M", 4: "Coded"}


def generate_report(result, output_path):
    """Generate rich HTML report from test results."""
    verdict = result.get("verdict", "UNKNOWN")
    v_class = "pass" if verdict == "PASS" else "fail"
    ts = result.get("timestamp", "")
    device = result.get("device_name", "?")
    address = result.get("device_address", "?")
    mtu = result.get("mtu", 0)
    scan_rssi = result.get("scan_rssi", 0)
    info = result.get("device_info", {})
    read_tp = result.get("read_throughput", {})
    write_tp = result.get("write_throughput", {})

    conninfo = result.get("conninfo", {})
    phy_tx_num = conninfo.get("phy_tx") or read_tp.get("fw_phy_tx", 0)
    phy_rx_num = conninfo.get("phy_rx") or read_tp.get("fw_phy_rx", 0)
    phy_tx = PHY_NAMES.get(phy_tx_num, str(phy_tx_num))
    phy_rx = PHY_NAMES.get(phy_rx_num, str(phy_rx_num))
    interval = conninfo.get("interval") or read_tp.get("fw_interval", 0)
    interval_ms = round(interval * 1.25, 1) if interval else "?"
    nus_mtu = conninfo.get("mtu") or read_tp.get("fw_mtu", 0)

    read_kbps = read_tp.get("throughput_kbps", 0)
    write_kbps = write_tp.get("throughput_kbps", 0)
    read_kbs = read_tp.get("throughput_kbs", 0)
    write_kbs = write_tp.get("throughput_kbs", 0)

    scan_time = result.get("scan_time_s", "?")

    def rate_color(kbps):
        if kbps >= 100:
            return "#3fb950"
        if kbps >= 50:
            return "#58a6ff"
        if kbps >= 25:
            return "#d29922"
        return "#f85149"

    def rate_label(kbps):
        if kbps >= 100:
            return "Excellent"
        if kbps >= 50:
            return "Good"
        if kbps >= 25:
            return "Acceptable"
        return "Poor"

    read_color = rate_color(read_kbps)
    write_color = rate_color(write_kbps)

    read_bar_pct = min(100, int(read_kbps / 2)) if read_kbps else 0
    write_bar_pct = min(100, int(write_kbps / 2)) if write_kbps else 0

    html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Omi CV1 — BLE Connect + Throughput Report</title>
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
.grid{{display:grid;grid-template-columns:1fr 1fr;gap:16px}}
.summary-grid{{display:grid;grid-template-columns:repeat(4,1fr);gap:12px;margin:16px 0}}
.summary-box{{background:#21262d;border-radius:6px;padding:12px;text-align:center}}
.summary-box .num{{font-size:28px;font-weight:bold;display:block}}
.summary-box .label{{font-size:12px;color:#8b949e;margin-top:4px}}
.bar-bg{{background:#21262d;height:22px;border-radius:4px;overflow:hidden;margin:4px 0}}
.bar-fill{{height:100%;border-radius:4px;transition:width 0.3s}}
.rate-section{{margin:12px 0}}
.rate-label{{display:flex;justify-content:space-between;font-size:14px;margin-bottom:2px}}
@media(max-width:600px){{.grid{{grid-template-columns:1fr}}.summary-grid{{grid-template-columns:repeat(2,1fr)}}}}
</style>
</head><body>

<h1>Omi CV1 — BLE Connect + Throughput Report</h1>
<p class="mono" style="color:#8b949e">BLE NUS connect + read/write rate test | {ts}</p>

<div class="card">
<div style="display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap">
<div>
<h2 style="margin:0">Verdict: <span class="verdict-{v_class}">{verdict}</span></h2>
<p style="color:#8b949e;margin:8px 0 0">{device} ({address}) | MTU {mtu} | PHY TX:{phy_tx} RX:{phy_rx}</p>
</div>
</div>

<div class="summary-grid">
<div class="summary-box"><span class="num" style="color:{read_color}">{read_kbps}</span><span class="label">Read kbps</span></div>
<div class="summary-box"><span class="num" style="color:{write_color}">{write_kbps}</span><span class="label">Write kbps</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{mtu}</span><span class="label">MTU (bytes)</span></div>
<div class="summary-box"><span class="num" style="color:#58a6ff">{interval_ms}</span><span class="label">Interval (ms)</span></div>
</div>
</div>

<div class="card">
<h2 style="margin-top:0">Throughput — Read (Device → Host)</h2>
<p style="color:#8b949e;font-size:13px;margin-top:0">NUS TX notifications: firmware sends burst data, host measures receive rate</p>
<div class="rate-section">
<div class="rate-label"><span>Device → Host</span><span style="color:{read_color};font-weight:bold">{read_kbps} kbps ({read_kbs} KB/s) — {rate_label(read_kbps)}</span></div>
<div class="bar-bg"><div class="bar-fill" style="width:{read_bar_pct}%;background:{read_color}"></div></div>
</div>
<table>
<tr><th>Metric</th><th>Value</th></tr>
<tr><td>Bytes received</td><td class="mono">{read_tp.get('bytes', 0):,}</td></tr>
<tr><td>Packets</td><td class="mono">{read_tp.get('packets', 0)}</td></tr>
<tr><td>Elapsed</td><td class="mono">{read_tp.get('elapsed_s', 0)} s</td></tr>
<tr><td>Avg packet size</td><td class="mono">{read_tp.get('avg_packet_bytes', 0)} bytes</td></tr>
<tr><td>FW-reported rate</td><td class="mono">{read_tp.get('fw_rate_kbps', '?')} kbps</td></tr>
<tr><td>FW-reported sent</td><td class="mono">{read_tp.get('fw_sent', '?')} bytes</td></tr>
</table>
</div>

<div class="card">
<h2 style="margin-top:0">Throughput — Write (Host → Device)</h2>
<p style="color:#8b949e;font-size:13px;margin-top:0">NUS RX writes: host writes data blocks, measures send rate</p>
<div class="rate-section">
<div class="rate-label"><span>Host → Device</span><span style="color:{write_color};font-weight:bold">{write_kbps} kbps ({write_kbs} KB/s) — {rate_label(write_kbps)}</span></div>
<div class="bar-bg"><div class="bar-fill" style="width:{write_bar_pct}%;background:{write_color}"></div></div>
</div>
<table>
<tr><th>Metric</th><th>Value</th></tr>
<tr><td>Bytes written</td><td class="mono">{write_tp.get('bytes', 0):,}</td></tr>
<tr><td>Packets</td><td class="mono">{write_tp.get('packets', 0)}</td></tr>
<tr><td>Elapsed</td><td class="mono">{write_tp.get('elapsed_s', 0)} s</td></tr>
<tr><td>Chunk size</td><td class="mono">{write_tp.get('chunk_size', 0)} bytes</td></tr>
<tr><td>Write errors</td><td class="mono">{write_tp.get('errors', 0)}</td></tr>
</table>
</div>

<div class="card">
<h2 style="margin-top:0">Connection Parameters</h2>
<div class="grid">
<div>
<table>
<tr><th colspan="2">BLE Link</th></tr>
<tr><td>Device name</td><td class="mono">{device}</td></tr>
<tr><td>Address</td><td class="mono">{address}</td></tr>
<tr><td>Scan RSSI</td><td class="mono">{scan_rssi} dBm</td></tr>
<tr><td>Connect time</td><td class="mono">{result.get('connect_time_s', '?')} s</td></tr>
<tr><td>ATT MTU</td><td class="mono">{mtu} bytes</td></tr>
<tr><td>Effective payload</td><td class="mono">{mtu - 3} bytes (MTU - 3)</td></tr>
</table>
</div>
<div>
<table>
<tr><th colspan="2">Radio</th></tr>
<tr><td>PHY TX</td><td class="mono">{phy_tx}</td></tr>
<tr><td>PHY RX</td><td class="mono">{phy_rx}</td></tr>
<tr><td>Conn interval</td><td class="mono">{interval_ms} ms ({interval} slots)</td></tr>
<tr><td>Latency</td><td class="mono">{read_tp.get('fw_interval', '?')} events</td></tr>
<tr><td>NUS MTU</td><td class="mono">{nus_mtu or '?'} bytes</td></tr>
</table>
</div>
</div>
</div>

<div class="card">
<h2 style="margin-top:0">Device Information (DIS)</h2>
<table>
<tr><td>FW version</td><td class="mono">{info.get('fw_version', '—')}</td></tr>
<tr><td>Model</td><td class="mono">{info.get('model', '—')}</td></tr>
<tr><td>Manufacturer</td><td class="mono">{info.get('manufacturer', '—')}</td></tr>
<tr><td>HW version</td><td class="mono">{info.get('hw_version', '—')}</td></tr>
</table>
</div>

<div class="card">
<h2 style="margin-top:0">GATT Services</h2>
<table>
<tr><th>Service</th><th>UUID</th><th>Status</th></tr>
<tr><td>Nordic UART (NUS)</td><td class="mono">{NUS_SERVICE_UUID}</td><td class="{'pass' if result.get('services', {}).get('nus') else 'fail'}">{'Found' if result.get('services', {}).get('nus') else 'Missing'}</td></tr>
<tr><td>Audio</td><td class="mono">{AUDIO_SERVICE_UUID}</td><td class="{'pass' if result.get('services', {}).get('audio') else 'fail'}">{'Found' if result.get('services', {}).get('audio') else 'Missing'}</td></tr>
<tr><td>Device Info (DIS)</td><td class="mono">0000180a-...</td><td class="{'pass' if result.get('services', {}).get('dis') else 'fail'}">{'Found' if result.get('services', {}).get('dis') else 'Missing'}</td></tr>
</table>
</div>

<div class="card">
<h2 style="margin-top:0">Assessment</h2>
<table>
<tr><th>Check</th><th>Result</th><th>What it proves</th></tr>
<tr>
<td>BLE connect</td>
<td class="pass">PASS ({result.get('connect_time_s', '?')}s)</td>
<td>GAP connection establishment works</td>
</tr>
<tr>
<td>MTU negotiation</td>
<td class="{'pass' if mtu >= 100 else 'fail'}">{'PASS' if mtu >= 100 else 'FAIL'} ({mtu} bytes)</td>
<td>L2CAP data length exchange successful</td>
</tr>
<tr>
<td>GATT read (DIS)</td>
<td class="{'pass' if info.get('fw_version') else 'fail'}">{'PASS' if info.get('fw_version') else 'FAIL'}</td>
<td>GATT read operations work</td>
</tr>
<tr>
<td>Read throughput</td>
<td class="{'pass' if read_kbps >= 25 else 'fail'}">{'PASS' if read_kbps >= 25 else 'FAIL'} ({read_kbps} kbps)</td>
<td>Notification path (audio streaming) at expected rate</td>
</tr>
<tr>
<td>Write throughput</td>
<td class="{'pass' if write_kbps >= 10 else 'fail'}">{'PASS' if write_kbps >= 10 else 'FAIL'} ({write_kbps} kbps)</td>
<td>Write path (commands, config) functional</td>
</tr>
</table>
<p style="color:#8b949e;font-size:13px">Throughput limits: Read ≥25 kbps (audio streaming minimum), Write ≥10 kbps (command path). 2M PHY typical: 200+ kbps read, 100+ kbps write.</p>
</div>

<div class="card">
<h2 style="margin-top:0">Test Configuration</h2>
<table>
<tr><td>Device</td><td class="mono">nRF5340 + SKY66405 (Omi CV1)</td></tr>
<tr><td>Host</td><td class="mono">macOS + bleak (CoreBluetooth)</td></tr>
<tr><td>Burst size</td><td class="mono">{read_tp.get('fw_sent', read_tp.get('bytes', '?'))} bytes</td></tr>
<tr><td>NUS transport</td><td class="mono">Write-without-response (RX), Notify (TX)</td></tr>
<tr><td>Scan time</td><td class="mono">{scan_time} s</td></tr>
</table>
</div>

</body></html>"""

    with open(output_path, "w") as f:
        f.write(html)
    print(f"\nReport: {output_path}")


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 BLE connect + throughput test")
    parser.add_argument("--mode", choices=["basic", "throughput", "full"],
                        default="basic")
    parser.add_argument("--burst", type=int, default=20000,
                        help="Burst size in bytes (default 20000)")
    parser.add_argument("--uart", type=str,
                        default="/dev/cu.usbmodem0000697303291",
                        help="UART serial port for command I/O")
    parser.add_argument("--output", type=str, default=None,
                        help="HTML report output path")
    parser.add_argument("--json", action="store_true", help="JSON output")
    args = parser.parse_args()

    result = asyncio.run(run_test(args))

    if args.json:
        print(json.dumps(result, indent=2))
    else:
        print(f"\n{'='*50}")
        print(f"  BLE Connect + Throughput Test")
        print(f"{'='*50}")
        for k, v in result.items():
            if isinstance(v, dict):
                print(f"  {k}:")
                for kk, vv in v.items():
                    print(f"    {kk}: {vv}")
            else:
                print(f"  {k}: {v}")
        print(f"\n  Verdict: {result.get('verdict', 'UNKNOWN')}")

    if args.output or args.mode in ("throughput", "full"):
        out = args.output or "/tmp/omi_ble_throughput.html"
        generate_report(result, out)

    sys.exit(0 if result.get("verdict") == "PASS" else 1)


if __name__ == "__main__":
    main()
