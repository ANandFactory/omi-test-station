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

STATION_ID = os.environ.get("OMI_STATION_ID") or _station.get("id", "UNKNOWN")
STATION_LOCATION = os.environ.get("OMI_STATION_LOCATION") or _station.get("location", "Unknown")
STATION_MAC = os.environ.get("OMI_STATION_MAC") or _station.get("mac", "")
DEVICE_UART = os.environ.get("OMI_DEVICE_UART") or _device.get("uart", "")
DEVICE_JLINK = os.environ.get("OMI_DEVICE_JLINK") or _device.get("jlink", "")
OPERATOR = os.environ.get("OMI_OPERATOR") or _wats.get("operator", "unknown")
HOST = os.environ.get("OMI_HOST") or platform.node() or "UNKNOWN"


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


def station_fields():
    """Return dict of station/device fields to merge into any test manifest."""
    return {
        "host": HOST,
        "location": STATION_LOCATION,
        "station_id": STATION_ID,
        "station_mac": STATION_MAC,
        "operator": OPERATOR,
        "jlink_serial": get_jlink_serial(),
    }


def device_fields():
    """Return dict of device-specific fields detected from hardware."""
    return {
        "device_id": detect_device_id(),
    }
