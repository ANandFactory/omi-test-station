"""Station config loader — single source of truth for test manifest metadata.

All test runners import this to get consistent station/device/operator fields.
Station-level config (id, location, operator, jlink, uart) comes from config.toml.
Device-level info (device_id, board model) is detected from hardware at runtime
so the same station can test multiple devices without config changes.
"""
import os
import platform
import re
import subprocess

SCRIPTS_DIR = os.path.dirname(os.path.abspath(__file__))
REPO_DIR = os.path.dirname(SCRIPTS_DIR)
FWKIT_DIR = os.path.dirname(REPO_DIR)
CONFIG_TOML = os.path.join(REPO_DIR, "config.toml")
if not os.path.exists(CONFIG_TOML):
    CONFIG_TOML = os.path.join(FWKIT_DIR, "config.toml")


def _load_toml(path):
    if not os.path.exists(path):
        return {}
    try:
        import tomllib
        with open(path, "rb") as f:
            return tomllib.load(f)
    except ImportError:
        pass
    try:
        import tomli as tomllib
        with open(path, "rb") as f:
            return tomllib.load(f)
    except ImportError:
        pass
    config = {}
    section = ""
    with open(path) as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            m = re.match(r'\[(\w+)\]', line)
            if m:
                section = m.group(1)
                config[section] = config.get(section, {})
                continue
            m = re.match(r'(\w+)\s*=\s*"([^"]*)"', line)
            if m and section:
                config[section][m.group(1)] = m.group(2)
    return config


_cfg = _load_toml(CONFIG_TOML)
_station = _cfg.get("station", {})
_device = _cfg.get("device", {})
_wats = _cfg.get("wats", {})
_acoustic = _cfg.get("acoustic", {})

STATION_ID = os.environ.get("OMI_STATION_ID") or _station.get("id", "UNKNOWN")
STATION_LOCATION = os.environ.get("OMI_STATION_LOCATION") or _station.get("location", "Unknown")
STATION_MAC = os.environ.get("OMI_STATION_MAC") or _station.get("mac", "")
DEVICE_UART = os.environ.get("OMI_DEVICE_UART") or _device.get("uart", "")
DEVICE_JLINK = os.environ.get("OMI_DEVICE_JLINK") or _device.get("jlink", "")
OPERATOR = os.environ.get("OMI_OPERATOR") or _wats.get("operator", "unknown")
HOST = os.environ.get("OMI_HOST") or platform.node() or "UNKNOWN"
ACOUSTIC_SPEAKER = os.environ.get("OMI_ACOUSTIC_SPEAKER") or _acoustic.get("speaker", "")


def _auto_detect_jlink():
    """Find first connected J-Link serial when not configured."""
    try:
        out = subprocess.check_output(
            ["nrfjprog", "--ids"], stderr=subprocess.DEVNULL, timeout=5,
        ).decode().strip()
        lines = [l.strip() for l in out.splitlines() if l.strip()]
        if lines:
            return lines[0]
    except Exception:
        pass
    return ""


def get_jlink_serial():
    """Return configured or auto-detected J-Link serial."""
    if DEVICE_JLINK:
        return DEVICE_JLINK
    return _auto_detect_jlink()


def _read_ficr_device_id(jlink_snr):
    """Read 64-bit device ID from nRF5340 FICR registers via nrfjprog."""
    try:
        out = subprocess.check_output(
            ["nrfjprog", "--memrd", "0x00FF0208", "--n", "8", "--snr", jlink_snr],
            stderr=subprocess.DEVNULL, timeout=10,
        ).decode()
        subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"],
                       capture_output=True, timeout=5)
        for line in out.splitlines():
            if line.startswith("0x00FF0208:"):
                parts = line.split(":")[1].split("|")[0].split()
                if len(parts) >= 2:
                    lo = int(parts[0], 16)
                    hi = int(parts[1], 16)
                    return f"{hi:08X}{lo:08X}"
    except Exception:
        pass
    return "UNKNOWN"


def detect_device_id():
    """Return device ID read from FICR, or 'UNKNOWN' if unavailable."""
    jlink = get_jlink_serial()
    if not jlink:
        return "UNKNOWN"
    return _read_ficr_device_id(jlink)


def read_chip_uid():
    """Read 64-bit chip UID from FICR.INFO.DEVICEID (0x00FF0204). Survives all erase."""
    jlink = get_jlink_serial()
    if not jlink:
        return "UNKNOWN"
    try:
        out = subprocess.check_output(
            ["nrfjprog", "--memrd", "0x00FF0204", "--n", "8", "--snr", jlink],
            stderr=subprocess.DEVNULL, timeout=10,
        ).decode()
        subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"],
                       capture_output=True, timeout=5)
        for line in out.splitlines():
            if line.startswith("0x00FF0204:"):
                parts = line.split(":")[1].split("|")[0].split()
                if len(parts) >= 2:
                    import struct
                    w0 = int(parts[0], 16)
                    w1 = int(parts[1], 16)
                    uid = w0.to_bytes(4, "little") + w1.to_bytes(4, "little")
                    return uid.hex()
    except Exception:
        pass
    return "UNKNOWN"


def read_uicr_serial():
    """Read provisioned serial from UICR.CUSTOMER registers. Returns serial or empty string."""
    jlink = get_jlink_serial()
    if not jlink:
        return ""
    try:
        out = subprocess.check_output(
            ["nrfjprog", "--memrd", "0x00FF8200", "--n", "32", "--snr", jlink],
            stderr=subprocess.DEVNULL, timeout=10,
        ).decode()
        subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"],
                       capture_output=True, timeout=5)
        import struct
        raw = b""
        for line in out.splitlines():
            if line.startswith("0x00FF82"):
                parts = line.split(":")[1].split("|")[0].split()
                for p in parts:
                    raw += int(p, 16).to_bytes(4, "little")
        if len(raw) < 32:
            return ""
        magic = struct.unpack_from("<I", raw, 0)[0]
        if magic != 0x4F4D4931:
            return ""
        length = struct.unpack_from("<I", raw, 4)[0]
        if length == 0 or length > 24:
            return ""
        return raw[8:8 + length].decode("ascii", errors="replace")
    except Exception:
        return ""


def _nrfjprog_memrd(addr_hex, n_bytes, jlink_snr):
    """Read n_bytes from address via nrfjprog. Returns raw bytes or empty bytes on failure."""
    try:
        out = subprocess.check_output(
            ["nrfjprog", "--memrd", addr_hex, "--n", str(n_bytes), "--snr", jlink_snr],
            stderr=subprocess.DEVNULL, timeout=10,
        ).decode()
        subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"],
                       capture_output=True, timeout=5)
        import struct
        raw = b""
        for line in out.splitlines():
            if line.startswith("0x"):
                parts = line.split(":")[1].split("|")[0].split()
                for p in parts:
                    raw += int(p, 16).to_bytes(4, "little")
        return raw
    except Exception:
        return b""


def read_ficr_info():
    """Read full FICR INFO block + BT address. Returns dict with all hardware ID fields."""
    jlink = get_jlink_serial()
    if not jlink:
        return {}
    import struct
    result = {}

    raw = _nrfjprog_memrd("0x00FF0200", 32, jlink)
    if len(raw) >= 32:
        devid0 = struct.unpack_from("<I", raw, 4)[0]
        devid1 = struct.unpack_from("<I", raw, 8)[0]
        part = struct.unpack_from("<I", raw, 12)[0]
        variant_raw = struct.unpack_from("<I", raw, 16)[0]
        package = struct.unpack_from("<I", raw, 20)[0]
        ram_kb = struct.unpack_from("<I", raw, 24)[0]
        flash_kb = struct.unpack_from("<I", raw, 28)[0]

        uid = devid0.to_bytes(4, "little") + devid1.to_bytes(4, "little")
        result["chip_uid"] = uid.hex()
        result["device_id"] = f"{part:08X}{devid1:08X}"
        result["ficr_part"] = f"0x{part:04X}"
        result["ficr_variant"] = variant_raw.to_bytes(4, "big").decode("ascii", errors="replace").strip("\x00")
        result["ficr_package"] = f"0x{package:04X}"
        result["ram_kb"] = ram_kb
        result["flash_kb"] = flash_kb

    bt_raw = _nrfjprog_memrd("0x00FF00A4", 8, jlink)
    if len(bt_raw) >= 8:
        addr0 = struct.unpack_from("<I", bt_raw, 0)[0]
        addr1 = struct.unpack_from("<I", bt_raw, 4)[0]
        if not (addr0 == 0xFFFFFFFF and addr1 == 0xFFFFFFFF):
            bt_48 = ((addr1 & 0xFFFF) << 32) | addr0
            bt_bytes = bt_48.to_bytes(6, "big")
            result["bt_addr"] = ":".join(f"{b:02X}" for b in bt_bytes)

    return result


def scan_ble_address(device_names=("Omi", "Omi CV1"), timeout=15):
    """Scan BLE, connect to device, extract real MAC from macOS Bluetooth log.

    CoreBluetooth hides the real BLE address behind opaque UUIDs.
    The actual address is logged by bluetoothd during connection.
    Returns (address, address_type) or (None, None).
    """
    import sys
    if sys.platform != "darwin":
        return None, None
    try:
        import asyncio
        from bleak import BleakScanner, BleakClient
    except ImportError:
        return None, None

    async def _scan_and_connect():
        found = []
        def cb(device, adv):
            name = adv.local_name or device.name or ""
            if name in device_names:
                found.append((device, adv))

        scanner = BleakScanner(detection_callback=cb)
        await scanner.start()
        deadline = __import__("time").time() + timeout
        while __import__("time").time() < deadline:
            await asyncio.sleep(0.3)
            if found:
                break
        await scanner.stop()
        if not found:
            return None
        dev = found[0][0]
        cb_uuid = dev.address
        async with BleakClient(dev, timeout=10) as _:
            pass
        return cb_uuid

    log_proc = subprocess.Popen(
        ["log", "stream", "--predicate",
         '(subsystem == "com.apple.bluetooth") && (eventMessage CONTAINS "adv-addr")',
         "--style", "compact"],
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True,
    )
    try:
        cb_uuid = asyncio.run(_scan_and_connect())
        if not cb_uuid:
            return None, None
    finally:
        log_proc.terminate()
        try:
            log_proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            log_proc.kill()

    import time
    time.sleep(0.5)
    log_output = log_proc.stdout.read() if log_proc.stdout else ""
    for line in log_output.splitlines():
        if cb_uuid in line and "adv-addr:" in line:
            import re
            m = re.search(r'adv-addr:\s*([0-9A-Fa-f:]{17})-(\w+)', line)
            if m:
                return m.group(1).upper(), m.group(2).lower()
    return None, None


PROGRAM_VERSION = os.environ.get("OMI_PROGRAM_VERSION", "dev")
RELEASE_VERSION = os.environ.get("OMI_RELEASE_VERSION", "")
RELEASE_ID = os.environ.get("OMI_RELEASE_ID", "")
STATION_VERSION = os.environ.get("OMI_STATION_VERSION", "dev")


def release_version():
    """Return release version matching platform format (e.g. 'v2.1.0')."""
    if RELEASE_VERSION:
        return RELEASE_VERSION
    v = PROGRAM_VERSION
    if " v" in v:
        v = v.split(" v", 1)[1]
    if v and v != "dev" and not v.startswith("v"):
        v = "v" + v
    return v


def station_fields():
    """Return dict of station/device fields to merge into any test manifest."""
    return {
        "host": HOST,
        "location": STATION_LOCATION,
        "station_id": STATION_ID,
        "station_mac": STATION_MAC,
        "operator": OPERATOR,
        "jlink_serial": get_jlink_serial(),
        "release_version": release_version(),
        "release_id": RELEASE_ID,
        "program_version": PROGRAM_VERSION,
        "station_version": STATION_VERSION,
    }


def device_fields():
    """Return dict of device-specific fields detected from hardware."""
    ficr = read_ficr_info()
    serial = read_uicr_serial()
    chip_uid = ficr.get("chip_uid", read_chip_uid())

    hw_ids = {"chip_uid": chip_uid, "serial": serial}
    for key in ("ficr_part", "ficr_variant", "ficr_package", "flash_kb", "ram_kb", "bt_addr"):
        if key in ficr:
            hw_ids[key] = ficr[key]

    return {
        "device_id": ficr.get("device_id") or detect_device_id(),
        "chip_uid": chip_uid,
        "serial": serial,
        "hardware_ids": hw_ids,
    }
