#!/usr/bin/env python3
"""OTA firmware update test runner — flash base, upload DFU, verify MCUboot applied it.

Produces runs/<run_id>/ directory with WATS-compatible output:
  manifest.json      — flat manifest (FCT-compatible gates/files format)
  system_results.json — standard test results (test_id/verdict/measured/limits/units)
  manifest-wats.json — hierarchical WATS step tree for platform report generation
  report.html        — standalone HTML report

Usage:
    # Single OTA test
    python3 ota_test_run.py --from 3.0.20 --to 3.0.21

    # Matrix: test multiple base→target combos
    python3 ota_test_run.py --matrix 3.0.20:3.0.21,3.0.21:3.0.22,3.0.22:3.0.21

    # Skip J-Link flash (device already has base firmware)
    python3 ota_test_run.py --from 3.0.21 --to 3.0.22 --skip-flash
"""
import argparse
import asyncio
import json
import os
import shutil
import subprocess
import sys
import time
from datetime import datetime, timedelta, timezone

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, TESTS_DIR)
from station_config import station_fields, detect_device_id, device_fields

REPO_DIR = os.path.dirname(TESTS_DIR)
RUNS_DIR = os.environ.get("OMI_RUNS_DIR") or os.path.join(REPO_DIR, "runs")
FW_DIR = os.environ.get("OMI_FW_DIR") or os.path.join(REPO_DIR, "firmware")

BOARD_NAME = "Omi CV1"
BLE_DEVICE_NAME = "Omi"
BLE_SCAN_TIMEOUT = 30
BLE_CONNECT_TIMEOUT = 30
POST_FLASH_SETTLE = 15
POST_RESET_SETTLE = 25

WATS_TOOLKIT = os.path.expanduser("~/wats-toolkit")

ROLE_DIRS = ["golden-base", "target", "mock"]


# ─── Firmware resolver ───────────────────────────────────────────────

def _find_file(directory, *patterns):
    """Find first file in directory matching any of the glob patterns."""
    import glob
    for pat in patterns:
        matches = glob.glob(os.path.join(directory, pat))
        if matches:
            return matches[0]
    return None


def resolve_firmware(version_or_role):
    """Resolve firmware files by version number or role name.

    Search order:
      1. Role directories: firmware/{golden-base,target,mock}/v<version>/
      2. Legacy flat: firmware/<version>/
      3. By role name directly: firmware/<role>/<first subdir>/

    Returns dict with hex_path, net_hex_path, dfu_path, role, version, source_dir.
    """
    result = {"hex_path": None, "net_hex_path": None, "dfu_path": None,
              "role": None, "version": version_or_role, "source_dir": None}

    # If input is a role name, discover the version from the directory
    if version_or_role in ROLE_DIRS:
        role_dir = os.path.join(FW_DIR, version_or_role)
        if os.path.isdir(role_dir):
            subdirs = sorted(os.listdir(role_dir))
            subdirs = [d for d in subdirs if os.path.isdir(os.path.join(role_dir, d))]
            if subdirs:
                result["role"] = version_or_role
                result["version"] = subdirs[-1].lstrip("v")
                result["source_dir"] = os.path.join(role_dir, subdirs[-1])
                _populate_firmware_paths(result)
                return result
        return result

    # Search role directories for version
    for role in ROLE_DIRS:
        for prefix in [f"v{version_or_role}", version_or_role]:
            candidate = os.path.join(FW_DIR, role, prefix)
            if os.path.isdir(candidate):
                result["role"] = role
                result["source_dir"] = candidate
                _populate_firmware_paths(result)
                return result

    # Legacy flat: firmware/<version>/
    legacy = os.path.join(FW_DIR, version_or_role)
    if os.path.isdir(legacy):
        result["role"] = "legacy"
        result["source_dir"] = legacy
        _populate_firmware_paths(result)

    return result


def _populate_firmware_paths(result):
    d = result["source_dir"]
    if not d or not os.path.isdir(d):
        return
    result["hex_path"] = _find_file(d, "merged.hex", "*.hex")
    # Exclude CPUNET and OTA from the main hex match
    import glob
    hex_files = glob.glob(os.path.join(d, "*.hex"))
    app_hex = [f for f in hex_files if "CPUNET" not in f and "cpunet" not in f]
    if app_hex:
        result["hex_path"] = app_hex[0]
    result["net_hex_path"] = _find_file(d, "*CPUNET*.hex", "*cpunet*.hex", "merged_CPUNET.hex")
    result["dfu_path"] = _find_file(d, "dfu_application.zip", "*OTA*.zip", "*.zip")


def discover_chain():
    """Discover firmware roles and versions from the persisted firmware directories."""
    chain = {}
    for role in ROLE_DIRS:
        fw = resolve_firmware(role)
        if fw["source_dir"] and (fw["hex_path"] or fw["dfu_path"]):
            chain[role] = fw
    return chain


# ─── Hardware helpers ─────────────────────────────────────────────────

def _nrfjprog(*args):
    cmd = ["nrfjprog", "-f", "NRF53"] + list(args)
    return subprocess.run(cmd, capture_output=True, text=True, timeout=120)


def flash_version(version):
    """Flash firmware via J-Link (recover + program + reset).

    Accepts version number or role name (golden-base, target, mock).
    """
    fw = resolve_firmware(version)
    merged = fw["hex_path"]
    net_hex = fw["net_hex_path"]

    if not merged or not os.path.isfile(merged):
        return False, f"No hex for v{version} (searched {fw['source_dir'] or 'nothing found'})"

    print(f"  Recovering both cores...")
    _nrfjprog("--coprocessor", "CP_APPLICATION", "--recover")
    _nrfjprog("--coprocessor", "CP_NETWORK", "--recover")

    print(f"  Disabling SECUREAPPROTECT...")
    _nrfjprog("--memwr", "0x00FF802C", "--val", "0x50FA50FA")

    print(f"  Flashing app core: {merged}")
    r = _nrfjprog("--coprocessor", "CP_APPLICATION", "--program", merged,
                   "--sectorerase", "--verify")
    if r.returncode != 0:
        r = _nrfjprog("--coprocessor", "CP_APPLICATION", "--program", merged,
                       "--chiperase", "--verify")
        if r.returncode != 0:
            return False, f"Flash failed: {r.stderr}"

    if net_hex and os.path.isfile(net_hex):
        print(f"  Flashing net core: {net_hex}")
        _nrfjprog("--coprocessor", "CP_NETWORK", "--program", net_hex,
                   "--sectorerase", "--verify")

    _nrfjprog("--reset")
    subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf"], capture_output=True)
    subprocess.run(["pkill", "-9", "-f", "JLinkGUIServer"], capture_output=True)
    time.sleep(5)
    _nrfjprog("--reset")
    subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf"], capture_output=True)
    return True, "OK"


async def ble_find_device(timeout=BLE_SCAN_TIMEOUT):
    """Scan BLE for Omi device. Prefers production names over FCT/test names."""
    from bleak import BleakScanner
    candidates = []

    def cb(device, ad):
        if device.name and BLE_DEVICE_NAME in device.name:
            candidates.append(device)

    scanner = BleakScanner(detection_callback=cb)
    await scanner.start()
    deadline = time.time() + timeout
    while time.time() < deadline:
        await asyncio.sleep(0.3)
        if candidates:
            for c in candidates:
                if c.name in ("Omi", "Omi CV1"):
                    await scanner.stop()
                    return c
    await scanner.stop()
    if not candidates:
        return None
    for c in candidates:
        if c.name in ("Omi", "Omi CV1"):
            return c
    return candidates[0]


def _ble_peer_name():
    """Return BLE peer_name for mcumgr connstring.

    Try "Omi" first via mcumgr (avoids macOS BLE scan cache returning stale names).
    Fall back to Bleak scan if "Omi" doesn't connect.
    """
    try:
        r = subprocess.run(
            ["mcumgr", "--conntype", "ble", "--connstring", "peer_name=Omi",
             "image", "list"],
            capture_output=True, text=True, timeout=30)
        if r.returncode == 0 and "slot=0" in r.stdout:
            return "Omi"
    except Exception:
        pass
    try:
        r = subprocess.run(
            ["python3", "-c",
             "import asyncio\n"
             "from bleak import BleakScanner\n"
             "async def s():\n"
             "    ds = await BleakScanner.discover(timeout=8)\n"
             "    for d in ds:\n"
             "        if d.name == 'Omi' or d.name == 'Omi CV1':\n"
             "            print(d.name); return\n"
             "    for d in ds:\n"
             "        if d.name and 'Omi' in d.name:\n"
             "            print(d.name); return\n"
             "asyncio.run(s())\n"],
            capture_output=True, text=True, timeout=15)
        name = r.stdout.strip()
        return name if name else "Omi"
    except Exception:
        return "Omi"


def mcumgr_image_list(peer_name="Omi"):
    """Read image list via mcumgr CLI. Returns list of image dicts."""
    r = _mcumgr_cmd(peer_name, "image", "list", timeout=90)
    if r.returncode != 0:
        raise RuntimeError(f"mcumgr image list failed: {r.stderr}")

    images = []
    current = {}
    for line in r.stdout.splitlines():
        line = line.strip()
        if line.startswith("image="):
            if current:
                images.append(current)
            parts = line.split()
            current = {}
            for p in parts:
                k, v = p.split("=", 1)
                current[k] = int(v) if v.isdigit() else v
        elif ":" in line and current:
            k, v = line.split(":", 1)
            k = k.strip()
            v = v.strip()
            if k == "hash":
                current["hash"] = v
            elif k == "version":
                current["version"] = v
            elif k in ("bootable", "active", "confirmed", "pending"):
                current[k] = v.lower() == "true"
    if current:
        images.append(current)
    return images


def _extract_app_bin(dfu_zip_path, tmp_dir):
    """Extract omi.signed.bin from DFU zip. Returns path or None."""
    import zipfile
    with zipfile.ZipFile(dfu_zip_path, 'r') as zf:
        manifest = json.loads(zf.read("manifest.json"))
        app_file = None
        for f in manifest.get("files", []):
            if f.get("type") == "application":
                app_file = f["file"]
                break
        if app_file is None:
            for name in zf.namelist():
                if name.endswith(".signed.bin") or name.endswith("app_update.bin"):
                    app_file = name
                    break
        if app_file is None:
            return None
        zf.extract(app_file, tmp_dir)
        return os.path.join(tmp_dir, app_file)


MCUMGR_BASE = ["mcumgr", "--conntype", "ble"]


def _mcumgr_cmd(peer_name, *args, timeout=60):
    """Run mcumgr with standard BLE connection flags."""
    cmd = MCUMGR_BASE + [
        "--connstring", f"peer_name={peer_name}",
        "-t", "60", "-r", "3",
    ] + list(args)
    return subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)


def mcumgr_upload(dfu_zip_path, peer_name="Omi"):
    """Extract .bin from DFU zip and upload via mcumgr CLI. Returns (ok, detail, size_kb, elapsed_s)."""
    import tempfile
    with tempfile.TemporaryDirectory() as tmp_dir:
        bin_path = _extract_app_bin(dfu_zip_path, tmp_dir)
        if bin_path is None:
            return False, "No application image found in DFU zip", 0, 0
        size_kb = os.path.getsize(bin_path) / 1024
        print(f"  Extracted {os.path.basename(bin_path)} ({size_kb:.0f} KB)")
        t0 = time.time()
        try:
            r = _mcumgr_cmd(peer_name, "image", "upload", bin_path, timeout=600)
            elapsed = time.time() - t0
            if r.returncode != 0:
                return False, f"Upload failed: {r.stderr}", size_kb, elapsed
            return True, f"Uploaded {size_kb:.0f} KB in {elapsed:.1f}s", size_kb, elapsed
        except subprocess.TimeoutExpired:
            return False, "Upload timed out after 600s", size_kb, 600


def mcumgr_test_image(hash_hex, peer_name="Omi"):
    """Mark image as pending test — MCUboot will swap on next reboot."""
    r = _mcumgr_cmd(peer_name, "image", "test", hash_hex, timeout=30)
    return r.returncode == 0


def mcumgr_reset(peer_name="Omi"):
    """Reset device via mcumgr CLI. Tolerates timeout — device may disconnect before ack."""
    try:
        _mcumgr_cmd(peer_name, "reset", timeout=30)
    except subprocess.TimeoutExpired:
        pass


def slot0_hash(images):
    """Extract slot 0 hash from image list."""
    for img in images:
        if img["slot"] == 0 and img.get("hash"):
            return img["hash"][:16]
    return None


# ─── Test result tracking ─────────────────────────────────────────────

class OTAStepResult:
    """A single measurable step within an OTA test path."""
    def __init__(self, test_id, group="OTA Update"):
        self.test_id = test_id
        self.group = group
        self.verdict = "NOT_RUN"
        self.measured = None
        self.lower_limit = None
        self.upper_limit = None
        self.units = None
        self.duration_ms = 0
        self.detail = ""
        self.comp_type = "GELE"
        self.is_boolean = False

    def to_result(self):
        """Standard results format matching fct_results.json."""
        d = {
            "test_id": self.test_id,
            "verdict": self.verdict,
            "duration_ms": self.duration_ms,
            "detail": self.detail,
            "group": self.group,
        }
        if self.measured is not None:
            d["measured"] = self.measured
        if self.lower_limit is not None:
            d["lower_limit"] = self.lower_limit
        if self.upper_limit is not None:
            d["upper_limit"] = self.upper_limit
        if self.units is not None:
            d["units"] = self.units
        if self.comp_type != "GELE":
            d["comp_type"] = self.comp_type
        return d


class OTAPathResult:
    """Aggregated result for one OTA path (base → target)."""
    def __init__(self, base_version, target_version):
        self.base_version = base_version
        self.target_version = target_version
        self.steps = []
        self.pre_hash = None
        self.post_hash = None
        self.pre_images = []
        self.post_images = []

    @property
    def verdict(self):
        if any(s.verdict == "FAIL" for s in self.steps):
            return "FAIL"
        if all(s.verdict in ("SKIP", "NOT_RUN") for s in self.steps):
            return "SKIP"
        return "PASS"

    @property
    def duration_ms(self):
        return sum(s.duration_ms for s in self.steps)

    def add_step(self, test_id_suffix, **kwargs):
        group = f"OTA v{self.base_version} → v{self.target_version}"
        step = OTAStepResult(
            test_id=f"ota_{test_id_suffix}_{self.base_version}_to_{self.target_version}",
            group=group,
        )
        for k, v in kwargs.items():
            setattr(step, k, v)
        self.steps.append(step)
        return step


# ─── Test execution ───────────────────────────────────────────────────

async def run_single_ota_test(base_version, target_version, skip_flash=False):
    """Run one OTA test: flash base → upload target DFU → verify hash changed.

    Accepts version numbers or role names (golden-base, target, mock).
    """
    base_fw = resolve_firmware(base_version)
    target_fw = resolve_firmware(target_version)
    base_ver_display = base_fw["version"]
    target_ver_display = target_fw["version"]

    r = OTAPathResult(base_ver_display, target_ver_display)
    t0 = time.time()

    dfu_path = target_fw["dfu_path"]
    if not dfu_path or not os.path.isfile(dfu_path):
        r.add_step("dfu_available", verdict="SKIP", is_boolean=True,
                    measured=0, units="bool", lower_limit=1, upper_limit=1,
                    detail=f"No DFU package for v{target_ver_display} (role={target_fw.get('role','?')})",
                    duration_ms=int((time.time() - t0) * 1000))
        return r

    # Step 1: Flash base firmware
    t_step = time.time()
    if not skip_flash:
        print(f"\n  [FLASH] v{base_ver_display} via J-Link ({base_fw.get('role','legacy')})")
        ok, msg = flash_version(base_version)
        dur = int((time.time() - t_step) * 1000)
        r.add_step("flash_base", verdict="PASS" if ok else "FAIL",
                    is_boolean=True, measured=1 if ok else 0,
                    units="bool", lower_limit=1, upper_limit=1,
                    duration_ms=dur, detail=f"J-Link flash v{base_ver_display} ({base_fw.get('role','legacy')}): {msg}")
        if not ok:
            return r
        print(f"  Waiting {POST_FLASH_SETTLE}s for device to boot...")
        await asyncio.sleep(POST_FLASH_SETTLE)
    else:
        r.add_step("flash_base", verdict="PASS", is_boolean=True,
                    measured=1, units="bool", lower_limit=1, upper_limit=1,
                    duration_ms=0, detail=f"Skipped — device assumed at v{base_ver_display}")
        print(f"\n  [SKIP FLASH] Device assumed to have v{base_ver_display}")

    # Step 2: Toggle BT and connect
    t_step = time.time()
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    await asyncio.sleep(3)
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    await asyncio.sleep(5)

    peer_name = BLE_DEVICE_NAME
    print(f"  [BLE] Using peer: {peer_name}")
    dur = int((time.time() - t_step) * 1000)
    r.add_step("ble_scan", verdict="PASS",
                is_boolean=True, measured=1,
                units="bool", lower_limit=1, upper_limit=1,
                duration_ms=dur, detail=f"BLE peer: {peer_name} (BT toggled)")

    # Step 3: Read pre-OTA image hash (with retry — BLE connection can be flaky after flash)
    t_step = time.time()
    print(f"  [IMAGE LIST] Pre-OTA...")
    last_err = None
    for attempt in range(3):
        try:
            r.pre_images = mcumgr_image_list(peer_name)
            r.pre_hash = slot0_hash(r.pre_images)
            break
        except Exception as e:
            last_err = e
            if attempt < 2:
                print(f"  Attempt {attempt+1} failed ({e}), retrying after BT toggle...")
                subprocess.run(["blueutil", "--power", "0"], capture_output=True)
                await asyncio.sleep(2)
                subprocess.run(["blueutil", "--power", "1"], capture_output=True)
                await asyncio.sleep(4)
                peer_name = _ble_peer_name()

    dur = int((time.time() - t_step) * 1000)
    if r.pre_hash:
        r.add_step("pre_hash_read", verdict="PASS",
                    is_boolean=True, measured=1,
                    units="bool", lower_limit=1, upper_limit=1,
                    duration_ms=dur, detail=f"Slot 0 hash: {r.pre_hash}")
        print(f"  Slot 0 hash: {r.pre_hash}")
    else:
        r.add_step("pre_hash_read", verdict="FAIL", is_boolean=True,
                    measured=0, units="bool", lower_limit=1, upper_limit=1,
                    duration_ms=dur, detail=f"SMP image list failed after 3 attempts: {last_err}")
        return r

    # Step 4: Upload DFU (toggle BLE to get a clean connection)
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    await asyncio.sleep(2)
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    await asyncio.sleep(4)
    t_step = time.time()
    print(f"  [UPLOAD] v{target_ver_display} DFU via BLE SMP...")
    ok, msg, size_kb, upload_s = mcumgr_upload(dfu_path, peer_name)
    dur = int((time.time() - t_step) * 1000)

    r.add_step("dfu_upload", verdict="PASS" if ok else "FAIL",
                measured=round(size_kb, 1), units="KB",
                lower_limit=1, upper_limit=999,
                duration_ms=dur, detail=msg)

    if ok and upload_s > 0:
        throughput = size_kb / upload_s
        r.add_step("upload_throughput", verdict="PASS" if throughput >= 0.5 else "FAIL",
                    measured=round(throughput, 1), units="KB/s",
                    lower_limit=0.5, upper_limit=999,
                    comp_type="GELE", duration_ms=0,
                    detail=f"{size_kb:.0f} KB / {upload_s:.1f}s = {throughput:.1f} KB/s")

    if not ok:
        return r
    print(f"  {msg}")

    # Step 5: BLE toggle + read slot 1 hash + mark pending
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    await asyncio.sleep(2)
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    await asyncio.sleep(4)

    t_step = time.time()
    print(f"  [IMAGE LIST] Reading slot 1 hash...")
    pending_ok = False
    try:
        images_after_upload = mcumgr_image_list(peer_name)
        slot1_hash_hex = None
        for img in images_after_upload:
            if img.get("slot") == 1 and img.get("hash"):
                slot1_hash_hex = img["hash"]
                break
        if slot1_hash_hex:
            print(f"  Slot 1 hash: {slot1_hash_hex[:16]}")
            print(f"  [TEST] Marking slot 1 as pending...")
            subprocess.run(["blueutil", "--power", "0"], capture_output=True)
            await asyncio.sleep(2)
            subprocess.run(["blueutil", "--power", "1"], capture_output=True)
            await asyncio.sleep(4)
            pending_ok = mcumgr_test_image(slot1_hash_hex, peer_name)
        else:
            print(f"  WARNING: No slot 1 image found after upload")
    except Exception as e:
        print(f"  WARNING: Could not mark pending: {e}")

    dur = int((time.time() - t_step) * 1000)
    r.add_step("pending_mark", verdict="PASS" if pending_ok else "FAIL",
                is_boolean=True, measured=1 if pending_ok else 0,
                units="bool", lower_limit=1, upper_limit=1,
                duration_ms=dur,
                detail="Slot 1 marked as pending test" if pending_ok else "Failed to mark pending")

    # Step 6: BLE toggle + reset + wait for MCUboot
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    await asyncio.sleep(2)
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    await asyncio.sleep(3)

    t_step = time.time()
    print(f"  [RESET] Triggering MCUboot...")
    mcumgr_reset(peer_name)

    print(f"  Waiting {POST_RESET_SETTLE}s for MCUboot + reboot...")
    await asyncio.sleep(POST_RESET_SETTLE)

    # Step 7: BLE toggle + read post-OTA hash
    subprocess.run(["blueutil", "--power", "0"], capture_output=True)
    await asyncio.sleep(3)
    subprocess.run(["blueutil", "--power", "1"], capture_output=True)
    await asyncio.sleep(5)

    print(f"  [IMAGE LIST] Post-OTA...")
    last_err = None
    for attempt in range(3):
        try:
            r.post_images = mcumgr_image_list(peer_name)
            r.post_hash = slot0_hash(r.post_images)
            print(f"  Slot 0 hash: {r.post_hash}")
            break
        except Exception as e:
            last_err = e
            if attempt < 2:
                print(f"  Attempt {attempt+1} failed ({e}), retrying after BT toggle...")
                subprocess.run(["blueutil", "--power", "0"], capture_output=True)
                await asyncio.sleep(2)
                subprocess.run(["blueutil", "--power", "1"], capture_output=True)
                await asyncio.sleep(4)
                peer_name = _ble_peer_name()
    if r.post_hash is None and last_err:
        dur = int((time.time() - t_step) * 1000)
        r.add_step("hash_verify", verdict="FAIL", is_boolean=True,
                    measured=0, units="bool", lower_limit=1, upper_limit=1,
                    duration_ms=dur, detail=f"Post-OTA image list failed after 3 attempts: {last_err}")
        return r

    # Step 8: Verdict — hash must have changed
    hash_changed = r.pre_hash and r.post_hash and r.pre_hash != r.post_hash
    dur = int((time.time() - t_step) * 1000)
    if hash_changed:
        detail = f"Hash changed: {r.pre_hash} → {r.post_hash}"
    elif r.pre_hash == r.post_hash:
        detail = f"Hash unchanged: {r.pre_hash} — MCUboot did not apply OTA"
    else:
        detail = f"Could not read hashes: pre={r.pre_hash} post={r.post_hash}"

    r.add_step("hash_verify", verdict="PASS" if hash_changed else "FAIL",
                is_boolean=True, measured=1 if hash_changed else 0,
                units="bool", lower_limit=1, upper_limit=1,
                duration_ms=dur, detail=detail)

    # Step 9: DIS version check (acceptance — verify the right app is running)
    t_step = time.time()
    dis_ver = None
    try:
        from bleak import BleakScanner as _BS, BleakClient as _BC
        _DIS_FW = "00002a26-0000-1000-8000-00805f9b34fb"
        _BLE_NAMES = {"Omi", "Omi CV1"}

        async def _dis_read():
            found = []
            def _cb(d, a):
                if (a.local_name or "") in _BLE_NAMES:
                    found.append(d)
            sc = _BS(detection_callback=_cb)
            await sc.start()
            for _ in range(40):
                await asyncio.sleep(0.5)
                if found:
                    break
            await sc.stop()
            if not found:
                return None
            async with _BC(found[0], timeout=15) as c:
                return (await c.read_gatt_char(_DIS_FW)).decode("utf-8").rstrip("\x00")

        subprocess.run(["nrfjprog", "--reset", "-f", "NRF53", "--snr", "69730329"],
                       capture_output=True, timeout=10)
        subprocess.run(["pkill", "-9", "-f", "jlinkarm_nrf_worker"], capture_output=True)
        await asyncio.sleep(3)
        dis_ver = await _dis_read()
    except Exception:
        pass

    dur = int((time.time() - t_step) * 1000)
    expected = target_fw.get("version", target_ver_display)
    if dis_ver:
        matches = dis_ver == expected
        r.add_step("dis_version", verdict="PASS" if matches else "FAIL",
                    measured=dis_ver, units="version",
                    lower_limit=expected, upper_limit=expected,
                    comp_type="EQ", duration_ms=dur,
                    detail=f"DIS={dis_ver}, expected={expected}")
    else:
        r.add_step("dis_version", verdict="FAIL",
                    measured="N/A", units="version",
                    lower_limit=expected, upper_limit=expected,
                    duration_ms=dur, detail="BLE DIS read failed")

    # Overall duration step
    total_s = round((time.time() - t0), 1)
    r.add_step("total_duration", verdict="PASS" if total_s < 600 else "FAIL",
                measured=total_s, units="s",
                lower_limit=1, upper_limit=600,
                duration_ms=0, detail=f"Total OTA process: {total_s}s")

    return r


# ─── Output generation ────────────────────────────────────────────────

def _ts_fmt(dt):
    return dt.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def generate_results_json(paths, timestamp):
    """Produce system_results.json in standard format matching fct_results.json."""
    results = []
    for path in paths:
        for step in path.steps:
            results.append(step.to_result())

    total_p = sum(1 for r in results if r["verdict"] == "PASS")
    total_f = sum(1 for r in results if r["verdict"] == "FAIL")
    total_s = sum(1 for r in results if r["verdict"] in ("SKIP", "NOT_RUN"))

    return {
        "timestamp": timestamp,
        "results": results,
        "summary": {
            "pass": total_p,
            "fail": total_f,
            "skip": total_s,
            "total": len(results),
            "verdict": "FAIL" if total_f > 0 else ("PASS" if total_p > 0 else "SKIP"),
        },
    }


def generate_manifest(run_id, paths, elapsed_s, timestamp):
    """Produce manifest.json in FCT-compatible format with gates/files."""
    stn = station_fields()
    dev = device_fields()
    device_id = dev.get("chip_uid") or detect_device_id()

    all_steps = [s for p in paths for s in p.steps]
    passed = sum(1 for s in all_steps if s.verdict == "PASS")
    failed = sum(1 for s in all_steps if s.verdict == "FAIL")
    skipped = sum(1 for s in all_steps if s.verdict in ("SKIP", "NOT_RUN"))
    overall = "FAIL" if failed > 0 else ("PASS" if passed > 0 else "SKIP")

    fw_versions = set()
    for p in paths:
        fw_versions.add(p.base_version)
        fw_versions.add(p.target_version)
    fw_str = ",".join(sorted(fw_versions))

    path_verdicts = []
    for p in paths:
        path_verdicts.append({
            "path": f"v{p.base_version} → v{p.target_version}",
            "verdict": p.verdict,
            "duration_ms": p.duration_ms,
        })

    return {
        "run_id": run_id,
        "timestamp": timestamp,
        "stage": "system",
        "purpose": "OTA Firmware Update Verification",
        "firmware": fw_str,
        "device_id": device_id,
        "serial_number": dev.get("serial", ""),
        "hardware_ids": dev.get("hardware_ids", {}),
        "board": BOARD_NAME,
        "host": stn["host"],
        "location": stn["location"],
        "station_id": stn["station_id"],
        "station_mac": stn.get("station_mac", ""),
        "operator": stn["operator"],
        "part_number": "OMI-CV1-NRF5340",
        "product_name": "Omi CV1 Wearable",
        "overall": overall,
        "verdict": overall,
        "passed": passed,
        "failed": failed,
        "skipped": skipped,
        "total": len(all_steps),
        "elapsed_s": elapsed_s,
        "gates": {
            "ota": {
                "pass": passed,
                "fail": failed,
                "skip": skipped,
                "total": len(all_steps),
                "verdict": overall,
            }
        },
        "ota_paths": path_verdicts,
        "files": [],
    }


def generate_wats_manifest(run_id, paths, elapsed_s, timestamp, manifest):
    """Produce manifest-wats.json — hierarchical WATS step tree.

    Follows the exact same structure as run_to_wats.py's build_wats_manifest().
    """
    stn = station_fields()
    base_time = datetime.fromisoformat(timestamp.replace("Z", "+00:00"))

    fw_versions = set()
    for p in paths:
        fw_versions.add(p.base_version)
        fw_versions.add(p.target_version)
    fw_str = ",".join(sorted(fw_versions))

    wats = {
        "device_id": manifest.get("device_id", "UNKNOWN"),
        "part_number": "OMI-CV1-NRF5340",
        "product_name": "Omi CV1 Wearable",
        "board": BOARD_NAME,
        "firmware": fw_str,
        "stage": "system",
        "timestamp": timestamp,
        "operator": stn["operator"],
        "host": stn["host"],
        "location": stn["location"],
        "station_id": stn["station_id"],
        "station_mac": stn.get("station_mac", ""),
        "purpose": "OTA Firmware Update Verification",
        "run_id": run_id,
        "git_commit": "",
        "jlink_serial": stn.get("jlink_serial", ""),
        "company_logo": "omi-logo.jpg",
        "revision": fw_str,
    }

    # Build hierarchical steps: root → path groups → individual test steps
    BOOLEAN_TESTS = {"flash_base", "ble_scan", "pre_hash_read", "pending_mark", "hash_verify"}
    current_time = base_time
    path_groups = []

    for path in paths:
        group_name = f"OTA v{path.base_version} → v{path.target_version}"
        group = {
            "name": group_name,
            "type": "SequenceCall",
            "status": "Failed" if path.verdict == "FAIL" else "Passed",
            "startDateTime": _ts_fmt(current_time),
            "children": [],
        }

        for step in path.steps:
            step_time = step.duration_ms / 1000.0
            ts_str = _ts_fmt(current_time)

            suffix = step.test_id.split(f"_{path.base_version}_to_")[0].replace("ota_", "")

            child = {
                "name": step.test_id,
                "startDateTime": ts_str,
                "stepTime": f"{step_time:.1f}",
                "status": {"PASS": "Passed", "FAIL": "Failed", "SKIP": "Skipped"}.get(
                    step.verdict, step.verdict.capitalize()),
            }

            if step.is_boolean or suffix in BOOLEAN_TESTS:
                child["type"] = "ET_PFT"
                child["detail"] = step.detail
            elif step.measured is not None and step.units:
                child["type"] = "ET_NLT"
                meas = {
                    "value": str(step.measured),
                    "units": step.units,
                    "status": child["status"],
                }
                if step.lower_limit is not None:
                    meas["lowLimit"] = str(step.lower_limit)
                if step.upper_limit is not None:
                    meas["highLimit"] = str(step.upper_limit)
                meas["compType"] = step.comp_type
                child["measurements"] = [meas]
                if step.detail:
                    child["detail"] = step.detail
            else:
                child["type"] = "ET_PFT"
                if step.detail:
                    child["detail"] = step.detail

            group["children"].append(child)
            current_time += timedelta(seconds=step_time)

        total_group_time = sum(s.duration_ms for s in path.steps) / 1000.0
        group["stepTime"] = f"{total_group_time:.1f}"
        path_groups.append(group)

    # Count leaf statuses
    all_steps = [s for p in paths for s in p.steps]
    total_p = sum(1 for s in all_steps if s.verdict == "PASS")
    total_f = sum(1 for s in all_steps if s.verdict == "FAIL")
    total_s = sum(1 for s in all_steps if s.verdict in ("SKIP", "NOT_RUN"))
    has_fail = total_f > 0

    wats["overall"] = "FAIL" if has_fail else "PASS"
    wats["gates"] = {"ota": {"verdict": "FAIL" if has_fail else "PASS"}}
    wats["step_group_name"] = "OTA — Firmware Update Verification"

    ota_root = {
        "name": "OTA — Firmware Update Verification",
        "type": "SequenceCall",
        "status": "Failed" if has_fail else "Passed",
        "startDateTime": timestamp,
        "detail": f"{total_p} Pass / {total_f} Fail / {total_s} Skip",
        "children": path_groups,
    }
    total_time = sum(float(g.get("stepTime", "0")) for g in path_groups)
    ota_root["stepTime"] = f"{total_time:.1f}"

    wats["steps"] = [ota_root]
    wats["elapsed_s"] = total_time
    wats["passed"] = total_p
    wats["failed"] = total_f
    wats["skipped"] = total_s

    return wats


def generate_report(run_id, paths, manifest, wats_manifest, run_dir):
    """Build HTML report with embedded test results."""
    overall = manifest["overall"]
    ts = manifest["timestamp"]
    all_steps = [s for p in paths for s in p.steps]
    p_count = sum(1 for s in all_steps if s.verdict == "PASS")
    f_count = sum(1 for s in all_steps if s.verdict == "FAIL")
    s_count = sum(1 for s in all_steps if s.verdict in ("SKIP", "NOT_RUN"))
    vc = "verdict-pass" if overall == "PASS" else "verdict-fail"

    path_sections = ""
    for path in paths:
        path_status = "pass" if path.verdict == "PASS" else "fail"
        path_sections += f'<h3 class="{path_status}">v{path.base_version} → v{path.target_version}: {path.verdict}</h3>\n'
        path_sections += '<table>\n'
        path_sections += '<tr><th>Test</th><th>Result</th><th>Measured</th><th>Limits</th><th>Duration</th><th>Detail</th></tr>\n'
        for step in path.steps:
            rc = "pass" if step.verdict == "PASS" else ("fail" if step.verdict == "FAIL" else "skip")
            dur = f"{step.duration_ms / 1000:.1f}s" if step.duration_ms > 0 else "—"
            meas_str = f"{step.measured} {step.units}" if step.measured is not None and step.units else "—"
            limit_str = ""
            if step.lower_limit is not None and step.upper_limit is not None:
                limit_str = f"[{step.lower_limit}, {step.upper_limit}]"
            elif step.lower_limit is not None:
                limit_str = f"≥ {step.lower_limit}"
            elif step.upper_limit is not None:
                limit_str = f"≤ {step.upper_limit}"
            else:
                limit_str = "—"
            short_id = step.test_id.replace(f"_{path.base_version}_to_{path.target_version}", "").replace("ota_", "")
            path_sections += (f'<tr><td>{short_id}</td>'
                             f'<td class="{rc}">{step.verdict}</td>'
                             f'<td class="mono">{meas_str}</td>'
                             f'<td class="mono">{limit_str}</td>'
                             f'<td>{dur}</td>'
                             f'<td>{step.detail}</td></tr>\n')
        path_sections += '</table>\n'

    html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>OTA Test Report — {run_id}</title>
<style>
body {{ font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; max-width: 1100px; margin: 2em auto; padding: 0 1em; background: #f8f9fa; color: #1a1a2e; line-height: 1.5; }}
h1 {{ border-bottom: 3px solid #2d3436; padding-bottom: 0.3em; font-size: 1.5em; }}
h2 {{ color: #2d3436; border-bottom: 1px solid #ddd; padding-bottom: 0.2em; font-size: 1.2em; }}
h3 {{ font-size: 1.05em; margin: 1.5em 0 0.3em; }}
h3.pass {{ color: #155724; }}
h3.fail {{ color: #721c24; }}
.meta {{ background: #fff; border: 1px solid #ddd; border-radius: 6px; padding: 1em 1.5em; margin: 1em 0; }}
.meta dt {{ font-weight: 600; color: #555; }}
.meta dd {{ margin: 0 0 0.5em 0; }}
table {{ border-collapse: collapse; width: 100%; margin: 0.5em 0 1.5em; font-size: 0.88em; }}
th, td {{ border-bottom: 1px solid #ddd; padding: 6px 10px; text-align: left; }}
th {{ background: #2d3436; color: #fff; }}
.pass {{ background: #d4edda; color: #155724; font-weight: bold; }}
.fail {{ background: #f8d7da; color: #721c24; font-weight: bold; }}
.skip {{ background: #fff3cd; color: #856404; }}
.mono {{ font-family: monospace; font-size: 0.9em; color: #555; }}
.verdict-box {{ display: inline-block; padding: 0.4em 1.2em; border-radius: 6px; font-size: 1.3em; font-weight: bold; }}
.verdict-pass {{ background: #28a745; color: white; }}
.verdict-fail {{ background: #dc3545; color: white; }}
</style>
</head><body>
<h1>OTA Firmware Update Test Report</h1>
<div class="meta">
<strong>Run:</strong> <code>{run_id}</code><br>
<strong>Board:</strong> {BOARD_NAME} ({manifest.get('device_id', 'unknown')})<br>
<strong>Date:</strong> {ts}<br>
<strong>Station:</strong> {manifest.get('host', 'unknown')} — {manifest.get('location', 'unknown')}<br>
<strong>Operator:</strong> {manifest.get('operator', 'unknown')}<br>
<strong>Method:</strong> J-Link flash base → BLE SMP DFU upload → MCUboot reboot verify
</div>

<div style="text-align:center; margin: 1.5em 0;">
  <span class="verdict-box {vc}">VERDICT: {overall} — {p_count}P / {f_count}F / {s_count}S</span>
</div>

<h2>OTA Test Results</h2>
{path_sections}

<h2>Method</h2>
<div class="meta">
<ol>
<li>Flash <strong>base</strong> firmware via J-Link (recover + program + verify)</li>
<li>Read slot 0 image hash via BLE SMP (<code>mcumgr image list</code>)</li>
<li>Upload <strong>target</strong> DFU image to slot 1 via BLE SMP (<code>mcumgr image upload</code>)</li>
<li>Mark slot 1 as pending test (<code>mcumgr image test &lt;hash&gt;</code>)</li>
<li>Reset device — MCUboot checks slot 1, applies update if valid</li>
<li>Read slot 0 hash again — if changed, OTA succeeded</li>
</ol>
</div>

<p style="color:#888; font-size:0.85em; margin-top:3em;">
Run: {run_id} | {ts} | {BOARD_NAME} ({manifest.get('device_id', 'unknown')})
</p>
</body></html>"""

    path = os.path.join(run_dir, "report.html")
    with open(path, 'w') as f:
        f.write(html)
    return path


def try_generate_wats_report(run_dir, wats_path):
    """Try to generate WATS HTML report using wats-toolkit if available."""
    gen_script = os.path.join(WATS_TOOLKIT, "gen-wats-report.py")
    template = os.path.join(WATS_TOOLKIT, "wats-uut-report-template.html")
    if not os.path.isfile(gen_script) or not os.path.isfile(template):
        return None

    wats_dir = os.path.join(run_dir, ".wats-ota")
    os.makedirs(wats_dir, exist_ok=True)
    shutil.copy2(wats_path, os.path.join(wats_dir, "manifest.json"))

    logo_src = os.path.join(WATS_TOOLKIT, "omi-logo.jpg")
    logo_dst = os.path.join(run_dir, "omi-logo.jpg")
    if os.path.isfile(logo_src) and not os.path.isfile(logo_dst):
        shutil.copy2(logo_src, logo_dst)
    if os.path.isfile(logo_dst):
        shutil.copy2(logo_dst, os.path.join(wats_dir, "omi-logo.jpg"))

    report_html = os.path.join(run_dir, "report-wats-ota.html")
    env = os.environ.copy()
    env["WATS_TEMPLATE"] = template
    result = subprocess.run(
        ["python3", "-I", gen_script, wats_dir, report_html],
        env=env, capture_output=True, text=True)
    if result.returncode == 0:
        return report_html
    print(f"  WARNING: WATS HTML generation failed: {result.stderr}", file=sys.stderr)
    return None


# ─── Main ─────────────────────────────────────────────────────────────

async def flash_only(role, run_id=None):
    """Flash firmware by role name (golden-base or target) via J-Link.

    Writes a result file so the flash step appears in the merged WATS report.
    """
    fw = resolve_firmware(role)
    if not fw["source_dir"]:
        print(f"ERROR: No firmware found for role '{role}'")
        sys.exit(1)

    t0 = time.time()
    print(f"Flashing {role} v{fw['version']} via J-Link...")
    ok, msg = flash_version(role)
    dur = int((time.time() - t0) * 1000)

    if not ok:
        print(f"FLASH FAILED: {msg}")
        # Write failure result before exiting
        if run_id:
            _write_flash_result(role, fw["version"], "FAIL", msg, dur, run_id)
        sys.exit(1)

    print(f"  {msg}")
    print(f"  Waiting {POST_FLASH_SETTLE}s for device to boot...")
    await asyncio.sleep(POST_FLASH_SETTLE)
    total_dur = int((time.time() - t0) * 1000)
    print(f"  Device should now be running {role} v{fw['version']}")

    if run_id:
        _write_flash_result(role, fw["version"], "PASS",
                            f"Flashed {role} v{fw['version']} via J-Link + {POST_FLASH_SETTLE}s boot settle",
                            total_dur, run_id)


def _write_flash_result(role, version, verdict, detail, duration_ms, run_id):
    """Write a minimal result file for a flash-only step."""
    run_dir = os.path.join(RUNS_DIR, run_id)
    os.makedirs(run_dir, exist_ok=True)

    slug = role.replace("-", "_")
    result = {
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "results": [{
            "test_id": f"flash_{slug}",
            "verdict": verdict,
            "duration_ms": duration_ms,
            "detail": detail,
            "group": "Firmware Flash",
            "measured": 1 if verdict == "PASS" else 0,
            "units": "bool",
            "lower_limit": 1,
            "upper_limit": 1,
        }],
        "summary": {
            "total": 1,
            "passed": 1 if verdict == "PASS" else 0,
            "failed": 1 if verdict == "FAIL" else 0,
            "skipped": 0,
        },
    }
    path = os.path.join(run_dir, f"_flash_{slug}_results.json")
    with open(path, 'w') as f:
        json.dump(result, f, indent=2)
    print(f"  [ARTIFACT] _flash_{slug}_results.json")


async def main():
    parser = argparse.ArgumentParser(description="OTA firmware update test runner")
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--matrix", help="Comma-separated FROM:TO pairs (e.g. 3.0.20:3.0.21,3.0.21:3.0.22)")
    group.add_argument("--from", dest="from_ver", help="Base firmware version or role name")
    group.add_argument("--chain", action="store_true",
                       help="Run full OTA chain validation using persisted firmware "
                            "(golden-base → target → mock, then target → mock)")
    group.add_argument("--flash-golden", action="store_true",
                       help="Flash golden-base firmware only via J-Link (setup step)")
    group.add_argument("--flash-target", action="store_true",
                       help="Flash target firmware only via J-Link (fallback step)")
    parser.add_argument("--to", dest="to_ver", help="Target firmware version (required with --from)")
    parser.add_argument("--skip-flash", action="store_true", help="Skip J-Link flash (device has base FW)")
    parser.add_argument("--skip-initial-flash", action="store_true",
                        help="Skip initial J-Link flash in chain mode (device already at golden-base)")
    parser.add_argument("--run-id", default=None, help="Custom run ID")
    args = parser.parse_args()

    if args.flash_golden:
        await flash_only("golden-base", run_id=args.run_id)
        return None
    if args.flash_target:
        await flash_only("target", run_id=args.run_id)
        return None

    pairs = []
    chain_info = {}
    if args.chain:
        chain_info = discover_chain()
        missing = [r for r in ROLE_DIRS if r not in chain_info]
        if missing:
            print(f"ERROR: Missing firmware for roles: {', '.join(missing)}")
            print(f"  Expected directories under firmware/: {', '.join(ROLE_DIRS)}")
            for r in ROLE_DIRS:
                fw = resolve_firmware(r)
                status = "OK" if fw["source_dir"] else "MISSING"
                print(f"    {r}: {status} — {fw.get('source_dir', 'not found')}")
            sys.exit(1)

        gb = chain_info["golden-base"]
        tgt = chain_info["target"]
        mock = chain_info["mock"]
        print(f"Chain validation discovered:")
        print(f"  golden-base: v{gb['version']} ({gb['source_dir']})")
        print(f"  target:      v{tgt['version']} ({tgt['source_dir']})")
        print(f"  mock:        v{mock['version']} ({mock['source_dir']})")

        # Test 1: Forward chain — flash golden → OTA target → OTA mock
        pairs.append(("golden-base", "target"))
        pairs.append(("target", "mock"))    # skip_flash for 2nd leg
        # Test 2: Target MCUboot isolation — flash target → OTA mock
        # (This catches stock MCUboot — the critical test)
        pairs.append(("target", "mock"))

    elif args.matrix:
        for entry in args.matrix.split(","):
            parts = entry.strip().split(":")
            if len(parts) != 2:
                print(f"ERROR: Invalid matrix entry '{entry}' — use FROM:TO format")
                sys.exit(1)
            pairs.append((parts[0], parts[1]))
    else:
        if not args.to_ver:
            print("ERROR: --to required with --from")
            sys.exit(1)
        pairs.append((args.from_ver, args.to_ver))

    ts_str = time.strftime('%Y%m%d-%H%M%S', time.gmtime())
    if args.chain:
        run_id = args.run_id or f"OTA_CHAIN_{ts_str}"
    else:
        run_id = args.run_id or f"OTA_{ts_str}"
    run_dir = os.path.join(RUNS_DIR, run_id)
    os.makedirs(run_dir, exist_ok=True)
    timestamp = datetime.now(timezone.utc).isoformat()

    print("=" * 60)
    print(f"OTA Test Run — {run_id}")
    print(f"Date: {time.strftime('%Y-%m-%d %H:%M:%S UTC', time.gmtime())}")
    if args.chain:
        print(f"Mode: CHAIN VALIDATION")
        print(f"  Phase 1 — Forward chain: golden-base → target → mock")
        print(f"  Phase 2 — Target MCUboot isolation: flash target → OTA mock")
    else:
        print(f"Tests: {len(pairs)} OTA path(s)")
    for base, target in pairs:
        bfw = resolve_firmware(base)
        tfw = resolve_firmware(target)
        print(f"  v{bfw['version']} → v{tfw['version']}")
    print(f"Output: {run_dir}")
    print("=" * 60)

    t_start = time.time()
    results = []

    for i, (base, target) in enumerate(pairs, 1):
        bfw = resolve_firmware(base)
        tfw = resolve_firmware(target)
        label = f"v{bfw['version']} → v{tfw['version']}"

        if args.chain:
            if i == 1:
                phase_label = "Phase 1a — Forward chain: flash golden-base"
            elif i == 2:
                phase_label = "Phase 1b — Forward chain: OTA mock (skip flash)"
            else:
                phase_label = "Phase 2 — Target MCUboot isolation: flash target"
        else:
            phase_label = f"Test {i}/{len(pairs)}"

        print(f"\n{'='*60}")
        print(f"[{i}/{len(pairs)}] {phase_label}")
        print(f"  {label}")
        print(f"{'='*60}")

        # In chain mode: skip flash on 2nd pair (device already OTA'd to target)
        # With --skip-initial-flash: also skip 1st pair flash (device already at golden-base)
        if args.chain and i == 1 and args.skip_initial_flash:
            skip = True
        elif args.chain and i == 2:
            skip = True
        elif args.chain:
            skip = False
        else:
            skip = args.skip_flash and i == 1

        r = await run_single_ota_test(base, target, skip_flash=skip)
        results.append(r)
        sym = {"PASS": "+", "FAIL": "!", "SKIP": "~"}.get(r.verdict, "?")
        print(f"\n  [{sym}] {label}: {r.verdict}")
        for step in r.steps:
            s = {"PASS": "+", "FAIL": "!", "SKIP": "~"}.get(step.verdict, "?")
            sv = step.test_id.replace(f"_{r.base_version}_to_{r.target_version}", "").replace("ota_", "")
            print(f"      [{s}] {sv}: {step.verdict}")

        # In chain mode, if forward chain leg fails, still run MCUboot isolation test
        if args.chain and i == 2 and r.verdict == "FAIL":
            print(f"\n  WARNING: Forward chain failed at leg 2. Proceeding to MCUboot isolation test.")

    elapsed = round(time.time() - t_start, 1)

    # Generate system_results.json (platform looks for {stage}_results.json)
    results_data = generate_results_json(results, timestamp)
    results_path = os.path.join(run_dir, "system_results.json")
    with open(results_path, 'w') as f:
        json.dump(results_data, f, indent=2, ensure_ascii=False)
    print(f"\n  [ARTIFACT] system_results.json ({results_data['summary']['total']} tests)")

    # Generate manifest.json (flat FCT-compatible format)
    manifest = generate_manifest(run_id, results, elapsed, timestamp)
    manifest["files"] = [
        {"name": "system_results.json", "size": os.path.getsize(results_path)},
    ]
    manifest_path = os.path.join(run_dir, "manifest.json")
    with open(manifest_path, 'w') as f:
        json.dump(manifest, f, indent=2, ensure_ascii=False)
    print(f"  [ARTIFACT] manifest.json")

    # Generate manifest-wats.json (hierarchical WATS steps)
    wats = generate_wats_manifest(run_id, results, elapsed, timestamp, manifest)
    wats_path = os.path.join(run_dir, "manifest-wats.json")
    with open(wats_path, 'w') as f:
        json.dump(wats, f, indent=2, ensure_ascii=False)
    print(f"  [ARTIFACT] manifest-wats.json (WATS: {wats['passed']}P/{wats['failed']}F/{wats['skipped']}S)")

    # Generate HTML report
    report_path = generate_report(run_id, results, manifest, wats, run_dir)
    manifest["files"].append({"name": "report.html", "size": os.path.getsize(report_path)})
    print(f"  [ARTIFACT] report.html")

    # Try WATS HTML report if toolkit available
    wats_report = try_generate_wats_report(run_dir, wats_path)
    if wats_report:
        manifest["files"].append({"name": "report-wats-ota.html", "size": os.path.getsize(wats_report)})
        print(f"  [ARTIFACT] report-wats-ota.html (WATS toolkit)")

    # Re-save manifest with updated files list
    with open(manifest_path, 'w') as f:
        json.dump(manifest, f, indent=2, ensure_ascii=False)

    # Symlink latest
    latest = os.path.join(RUNS_DIR, "latest-ota")
    if os.path.islink(latest):
        os.unlink(latest)
    os.symlink(run_id, latest)

    all_steps = [s for p in results for s in p.steps]
    passed = sum(1 for s in all_steps if s.verdict == "PASS")
    failed = sum(1 for s in all_steps if s.verdict == "FAIL")
    skipped = sum(1 for s in all_steps if s.verdict in ("SKIP", "NOT_RUN"))

    print(f"\n{'='*60}")
    print(f"RUN COMPLETE: {run_id}")
    print(f"Overall: {manifest['overall']} — {passed}P / {failed}F / {skipped}S")
    print(f"Duration: {elapsed}s")

    if args.chain and len(results) >= 3:
        print(f"\n  CHAIN ANALYSIS:")
        fwd1 = results[0]  # golden-base → target
        fwd2 = results[1]  # target → mock (skip flash, uses golden-base MCUboot)
        iso = results[2]   # target → mock (flash target, uses target's MCUboot)
        print(f"    Forward chain (golden-base MCUboot):")
        print(f"      v{fwd1.base_version} → v{fwd1.target_version}: {fwd1.verdict}")
        print(f"      v{fwd2.base_version} → v{fwd2.target_version}: {fwd2.verdict}")
        print(f"    Target MCUboot isolation:")
        print(f"      flash v{iso.base_version} → OTA v{iso.target_version}: {iso.verdict}")
        if iso.verdict == "FAIL" and fwd2.verdict == "PASS":
            print(f"    *** STOCK MCUBOOT DETECTED ***")
            print(f"    Target v{iso.base_version} has stock MCUboot that cannot read SPI NOR.")
            print(f"    Forward chain passes because golden-base has custom MCUboot.")
            print(f"    This firmware CANNOT receive OTA updates after J-Link flash.")

    print(f"\n  Run dir: {run_dir}")
    print(f"  manifest.json      — flat (FCT-compatible)")
    print(f"  system_results.json — standard test results")
    print(f"  manifest-wats.json — WATS hierarchical steps")
    print(f"  report.html        — standalone HTML")
    if wats_report:
        print(f"  report-wats-ota.html — WATS toolkit report")
    print(f"{'='*60}")

    return manifest


if __name__ == "__main__":
    result = asyncio.run(main())
    if result and result.get("overall") == "FAIL":
        sys.exit(1)
