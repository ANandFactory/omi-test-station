"""Scan-once-cache-UUID BLE device manager.

On macOS, CoreBluetooth hides real BLE MACs behind opaque UUIDs.
BLE scanning is unreliable (stale cache, advertising windows, etc.).
This module scans once at test start, caches the device reference,
and reuses it for all subsequent BLE operations (DIS reads, etc.).

CoreBluetooth caveat: asyncio.run() can only be called once per process
for BLE operations on macOS — the CentralManagerDelegate binds to the
first event loop. Toggle Bluetooth between calls to reset the stack.
"""
import asyncio
import subprocess
import sys
import time

DIS_FW_REV_UUID = "00002a26-0000-1000-8000-00805f9b34fb"
PRODUCTION_BLE_NAMES = {"Omi", "Omi CV1"}

_cached_address = None


def jlink_reset(jlink_snr=None):
    """Reset device via J-Link to restart BLE advertising."""
    subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"],
                   capture_output=True, timeout=5)
    time.sleep(1)
    cmd = ["nrfjprog", "--reset", "-f", "NRF53"]
    if jlink_snr:
        cmd += ["--snr", jlink_snr]
    r = subprocess.run(cmd, capture_output=True, text=True, timeout=10)
    subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"],
                   capture_output=True, timeout=5)
    if r.returncode != 0:
        print(f"    [jlink_reset] nrfjprog failed: {r.stderr.strip()[:100]}", flush=True)


def _toggle_bluetooth():
    """Toggle macOS Bluetooth off/on to reset CoreBluetooth state."""
    if sys.platform != "darwin":
        return
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    time.sleep(2)
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    time.sleep(3)


async def _scan_for_omi(timeout=20):
    """Scan BLE for an Omi device. Returns BLEDevice or None."""
    from bleak import BleakScanner
    found = []

    def cb(device, adv):
        name = adv.local_name or ""
        if name in PRODUCTION_BLE_NAMES:
            found.append(device)

    scanner = BleakScanner(detection_callback=cb)
    await scanner.start()
    deadline = time.time() + timeout
    while time.time() < deadline:
        await asyncio.sleep(0.3)
        if found:
            break
    await scanner.stop()
    return found[0] if found else None


async def _scan_connect_read_dis(timeout=20):
    """Scan for Omi, connect, read DIS — all in one async session."""
    from bleak import BleakScanner, BleakClient
    found = []

    def cb(device, adv):
        name = adv.local_name or ""
        if name in PRODUCTION_BLE_NAMES:
            found.append(device)

    scanner = BleakScanner(detection_callback=cb)
    await scanner.start()
    deadline = time.time() + timeout
    while time.time() < deadline:
        await asyncio.sleep(0.3)
        if found:
            break
    await scanner.stop()

    if not found:
        return None, None

    dev = found[0]
    async with BleakClient(dev, timeout=15) as client:
        fw_bytes = await client.read_gatt_char(DIS_FW_REV_UUID)
        ver = fw_bytes.decode("utf-8").rstrip("\x00")
    return dev.address, ver


def scan_and_cache(jlink_snr=None, timeout=20):
    """Reset device, scan BLE, cache the CoreBluetooth UUID. Returns address or None."""
    global _cached_address
    jlink_reset(jlink_snr)
    time.sleep(3)

    async def _do():
        dev = await _scan_for_omi(timeout)
        return dev.address if dev else None

    addr = asyncio.run(_do())
    if addr:
        _cached_address = addr
    return addr


def get_cached_address():
    """Return the cached BLE address, or None if not yet scanned."""
    return _cached_address


def set_cached_address(addr):
    """Manually set the cached address (e.g. from a prior scan)."""
    global _cached_address
    _cached_address = addr


def read_dis_version(address=None, jlink_snr=None, timeout=20):
    """Read DIS firmware revision. Resets device, scans BLE, connects, reads.

    Runs in a subprocess to avoid CoreBluetooth event loop reuse issues
    (bleak + asyncio.run can only be called once per process on macOS).
    Returns version string or None.
    """
    global _cached_address

    jlink_reset(jlink_snr)
    time.sleep(5)

    script = (
        "import asyncio, time, sys\n"
        "from bleak import BleakScanner, BleakClient\n"
        f"DIS = '{DIS_FW_REV_UUID}'\n"
        f"NAMES = {PRODUCTION_BLE_NAMES!r}\n"
        "async def go():\n"
        "    found = []\n"
        "    def cb(d, a):\n"
        "        if (a.local_name or '') in NAMES:\n"
        "            found.append(d)\n"
        "    sc = BleakScanner(detection_callback=cb)\n"
        "    await sc.start()\n"
        f"    deadline = time.time() + {timeout}\n"
        "    while time.time() < deadline:\n"
        "        await asyncio.sleep(0.3)\n"
        "        if found: break\n"
        "    await sc.stop()\n"
        "    if not found: return\n"
        "    async with BleakClient(found[0], timeout=15) as c:\n"
        "        fw = await c.read_gatt_char(DIS)\n"
        "        print(found[0].address + '|' + fw.decode('utf-8').rstrip('\\x00'))\n"
        "asyncio.run(go())\n"
    )
    try:
        r = subprocess.run(
            [sys.executable, "-c", script],
            capture_output=True, text=True, timeout=timeout + 15,
        )
        out = r.stdout.strip()
        if "|" in out:
            parts = out.rsplit("|", 1)
            _cached_address = parts[0]
            return parts[1]
        if r.stderr.strip():
            print(f"    [DIS subprocess stderr] {r.stderr.strip()[:200]}", flush=True)
    except Exception as e:
        print(f"    [DIS subprocess error] {e}", flush=True)
    return None
