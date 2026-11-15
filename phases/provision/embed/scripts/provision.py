#!/usr/bin/env python3
"""Device provisioning — reads chip UID, mints serial via platform, writes serial to UICR.

This must be the FIRST step that touches a device. It is the device birth certificate.
If provisioning fails (bad chip, no UID readable), no further testing proceeds.

Flow:
  1. Recover both cores (unlock APPROTECT on fresh devices)
  2. Read FICR.INFO.DEVICEID (64-bit chip UID, survives all erase operations)
  3. POST /api/v1/stations/:id/provision → platform mints serial (e.g. OMI-CV1-00001)
  4. Write serial to UICR.CUSTOMER registers (readable by production firmware)
  5. Verify serial readback from UICR
  6. Report results

UICR layout (nRF5340 application core, base 0x00FF8000):
  CUSTOMER[0] (0x00FF8200): magic marker 0x4F4D4931 ("OMI1")
  CUSTOMER[1] (0x00FF8204): serial length (uint32)
  CUSTOMER[2..7] (0x00FF8208..0x00FF821C): serial string (up to 24 bytes, null-padded)

After provisioning, subsequent phases MUST use --sectorerase (not --recover)
to preserve the serial in UICR.

Usage:
  python3 provision.py --platform-url https://platform.anandfactory.com \\
    --token <auth_token> --product-id <uuid> --revision-id <uuid>
"""
import argparse
import json
import os
import struct
import subprocess
import sys
import time
import urllib.request
import urllib.error
from datetime import datetime, timezone
from functools import partial

print = partial(print, flush=True)

FICR_DEVICEID_ADDR = 0x00FF0204
UICR_CUSTOMER_BASE = 0x00FF8200
UICR_MAGIC = 0x4F4D4931  # "OMI1" in ASCII
UICR_APPROTECT = 0x00FF8000
UICR_SECUREAPPROTECT = 0x00FF8004
APPROTECT_DISABLE = 0x50FA50FA
MAX_SERIAL_LEN = 24

JLINK_SNR = os.environ.get("JLINK_SNR", "69730329")


def _kill_jlink():
    subprocess.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
    subprocess.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)


def _nrfjprog(*args, timeout=30):
    """Run nrfjprog with standard flags, return CompletedProcess."""
    cmd = ["nrfjprog"] + list(args) + ["-f", "NRF53", "--snr", JLINK_SNR]
    r = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
    _kill_jlink()
    time.sleep(0.5)
    return r


def recover_device():
    """Recover both cores to unlock APPROTECT and erase all flash + UICR."""
    print("  Recovering application core...")
    r = _nrfjprog("--recover", "--coprocessor", "CP_APPLICATION", timeout=60)
    if r.returncode != 0:
        return False, f"App core recover failed: {r.stderr.strip()}"

    print("  Recovering network core...")
    r = _nrfjprog("--recover", "--coprocessor", "CP_NETWORK", timeout=60)
    if r.returncode != 0:
        return False, f"Net core recover failed: {r.stderr.strip()}"

    print("  Disabling APPROTECT...")
    _nrfjprog("--memwr", hex(UICR_APPROTECT), "--val", hex(APPROTECT_DISABLE))
    _nrfjprog("--memwr", hex(UICR_SECUREAPPROTECT), "--val", hex(APPROTECT_DISABLE))
    _nrfjprog("--reset")
    time.sleep(1)

    return True, "OK"


def read_chip_uid():
    """Read 64-bit chip UID from FICR.INFO.DEVICEID."""
    r = _nrfjprog("--memrd", hex(FICR_DEVICEID_ADDR), "--n", "8")
    if r.returncode != 0:
        return None, f"memrd failed: {r.stderr.strip()}"

    for line in r.stdout.splitlines():
        if line.startswith("0x00FF0204:"):
            parts = line.split(":")[1].split("|")[0].split()
            if len(parts) >= 2:
                w0 = int(parts[0], 16)
                w1 = int(parts[1], 16)
                uid_bytes = w0.to_bytes(4, "little") + w1.to_bytes(4, "little")
                return uid_bytes.hex(), None

    return None, f"Could not parse FICR output: {r.stdout}"


def read_ficr_info():
    """Read FICR INFO block (PART, VARIANT, PACKAGE, RAM, FLASH) + BT.ADDR."""
    hw = {}
    r = _nrfjprog("--memrd", "0x00FF0200", "--n", "32")
    if r.returncode == 0:
        raw = b""
        for line in r.stdout.splitlines():
            if line.startswith("0x00FF02"):
                parts = line.split(":")[1].split("|")[0].split()
                for p in parts:
                    raw += int(p, 16).to_bytes(4, "little")
        if len(raw) >= 32:
            part = struct.unpack_from("<I", raw, 12)[0]
            variant_raw = struct.unpack_from("<I", raw, 16)[0]
            package = struct.unpack_from("<I", raw, 20)[0]
            ram_kb = struct.unpack_from("<I", raw, 24)[0]
            flash_kb = struct.unpack_from("<I", raw, 28)[0]
            hw["ficr_part"] = f"0x{part:04X}"
            hw["ficr_variant"] = variant_raw.to_bytes(4, "big").decode("ascii", errors="replace").strip("\x00")
            hw["ficr_package"] = f"0x{package:04X}"
            hw["ram_kb"] = ram_kb
            hw["flash_kb"] = flash_kb

    r = _nrfjprog("--memrd", "0x00FF00A4", "--n", "8")
    if r.returncode == 0:
        for line in r.stdout.splitlines():
            if line.startswith("0x00FF00A4:"):
                parts = line.split(":")[1].split("|")[0].split()
                if len(parts) >= 2:
                    a0 = int(parts[0], 16)
                    a1 = int(parts[1], 16)
                    if not (a0 == 0xFFFFFFFF and a1 == 0xFFFFFFFF):
                        bt_48 = ((a1 & 0xFFFF) << 32) | a0
                        bt_bytes = bt_48.to_bytes(6, "big")
                        hw["bt_addr"] = ":".join(f"{b:02X}" for b in bt_bytes)
    return hw


def call_provision_api(platform_url, token, product_id, revision_id, chip_uid,
                       hardware_ids=None, station_id=None):
    """POST /api/v1/stations/:id/provision and return the response dict."""
    if station_id:
        url = f"{platform_url}/api/v1/stations/{station_id}/provision"
    else:
        url = f"{platform_url}/api/v1/devices/provision"
    hw = {"chip_uid": chip_uid}
    if hardware_ids:
        hw.update(hardware_ids)
    hw = {k: str(v) for k, v in hw.items()}
    payload = {
        "product_id": product_id,
        "revision_id": revision_id,
        "persistent_id": chip_uid,
        "hardware_ids": hw,
    }
    body = json.dumps(payload).encode()

    req = urllib.request.Request(
        url, data=body, method="POST",
        headers={
            "Authorization": f"Bearer {token}",
            "Content-Type": "application/json",
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            data = json.loads(resp.read())
            if "device" in data:
                return data["device"], None
            return data, None
    except urllib.error.HTTPError as e:
        body = e.read().decode() if e.fp else ""
        return None, f"HTTP {e.code}: {body}"
    except Exception as e:
        return None, str(e)


def write_serial_to_uicr(serial):
    """Write serial string to UICR.CUSTOMER registers."""
    if len(serial) > MAX_SERIAL_LEN:
        return False, f"Serial too long ({len(serial)} > {MAX_SERIAL_LEN})"

    serial_bytes = serial.encode("ascii").ljust(MAX_SERIAL_LEN, b"\x00")

    # CUSTOMER[0] = magic
    r = _nrfjprog("--memwr", hex(UICR_CUSTOMER_BASE), "--val", hex(UICR_MAGIC))
    if r.returncode != 0:
        return False, f"Write magic failed: {r.stderr.strip()}"

    # CUSTOMER[1] = serial length
    r = _nrfjprog("--memwr", hex(UICR_CUSTOMER_BASE + 4), "--val", hex(len(serial)))
    if r.returncode != 0:
        return False, f"Write length failed: {r.stderr.strip()}"

    # CUSTOMER[2..7] = serial bytes (6 words = 24 bytes)
    n_words = (MAX_SERIAL_LEN + 3) // 4
    for i in range(n_words):
        word = struct.unpack_from("<I", serial_bytes, i * 4)[0]
        addr = UICR_CUSTOMER_BASE + 8 + (i * 4)
        r = _nrfjprog("--memwr", hex(addr), "--val", hex(word))
        if r.returncode != 0:
            return False, f"Write serial word {i} failed: {r.stderr.strip()}"

    return True, "OK"


def verify_serial_from_uicr():
    """Read back serial from UICR.CUSTOMER and verify."""
    # Read 32 bytes: magic(4) + length(4) + serial(24)
    r = _nrfjprog("--memrd", hex(UICR_CUSTOMER_BASE), "--n", "32")
    if r.returncode != 0:
        return None, f"memrd failed: {r.stderr.strip()}"

    raw_bytes = b""
    for line in r.stdout.splitlines():
        if line.startswith("0x00FF82"):
            parts = line.split(":")[1].split("|")[0].split()
            for p in parts:
                raw_bytes += int(p, 16).to_bytes(4, "little")

    if len(raw_bytes) < 32:
        return None, f"Short read: {len(raw_bytes)} bytes"

    magic = struct.unpack_from("<I", raw_bytes, 0)[0]
    if magic != UICR_MAGIC:
        return None, f"Bad magic: 0x{magic:08X} (expected 0x{UICR_MAGIC:08X})"

    length = struct.unpack_from("<I", raw_bytes, 4)[0]
    if length == 0 or length > MAX_SERIAL_LEN:
        return None, f"Bad serial length: {length}"
    serial = raw_bytes[8:8 + length].decode("ascii", errors="replace")
    return serial, None


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 device provisioning")
    parser.add_argument("--platform-url", default="https://platform.anandfactory.com")
    parser.add_argument("--token", default=os.environ.get("OMI_AUTH_TOKEN", ""),
                        help="Platform auth token (env: OMI_AUTH_TOKEN)")
    parser.add_argument("--product-id", default=os.environ.get("OMI_PRODUCT_ID", ""),
                        help="Product UUID (env: OMI_PRODUCT_ID)")
    parser.add_argument("--revision-id", default=os.environ.get("OMI_REVISION_ID", ""),
                        help="Revision UUID (env: OMI_REVISION_ID)")
    parser.add_argument("--skip-recover", action="store_true",
                        help="Skip recover (device already unlocked)")
    parser.add_argument("--dry-run", action="store_true",
                        help="Read UID and call API but don't write to UICR")
    parser.add_argument("--local-serial", default=os.environ.get("OMI_LOCAL_SERIAL", ""),
                        help="Skip API, write this serial directly (env: OMI_LOCAL_SERIAL)")
    args = parser.parse_args()

    if not args.local_serial:
        if not args.token:
            parser.error("--token or OMI_AUTH_TOKEN required (or use --local-serial for dev)")
        if not args.product_id:
            parser.error("--product-id or OMI_PRODUCT_ID required")
        if not args.revision_id:
            parser.error("--revision-id or OMI_REVISION_ID required")

    ts_start = time.time()
    results = {"results": [], "summary": {"total": 0, "pass": 0, "fail": 0, "skip": 0}}

    def step(name, passed, detail=""):
        verdict = "PASS" if passed else "FAIL"
        elapsed_ms = int((time.time() - ts_start) * 1000)
        results["results"].append({
            "test_id": name,
            "verdict": verdict,
            "measured": elapsed_ms,
            "lower_limit": 0,
            "upper_limit": 300000,
            "units": "ms",
            "duration_ms": elapsed_ms,
            "detail": detail,
        })
        results["summary"]["total"] += 1
        results["summary"]["pass" if passed else "fail"] += 1
        sym = "+" if passed else "!"
        print(f"  [{sym}] {name}: {verdict}  {detail}")
        return passed

    print("=" * 60)
    print("DEVICE PROVISIONING")
    print(f"  Platform: {args.platform_url}")
    print(f"  Product:  {args.product_id}")
    print(f"  Revision: {args.revision_id}")
    print("=" * 60)

    # 1. Recover device
    if not args.skip_recover:
        print("\n[1/5] Recover device")
        ok, msg = recover_device()
        if not step("recover", ok, msg):
            _save_results(results, ts_start, args)
            sys.exit(1)
    else:
        print("\n[1/5] Recover device — SKIPPED")
        step("recover", True, "skipped (--skip-recover)")

    # 2. Read chip UID + FICR fingerprint
    print("\n[2/5] Read chip UID + FICR info")
    chip_uid, err = read_chip_uid()
    if not step("read_chip_uid", chip_uid is not None,
                chip_uid if chip_uid else err):
        _save_results(results, ts_start, args)
        sys.exit(1)
    print(f"    Chip UID: {chip_uid}")

    ficr_hw = read_ficr_info()
    if ficr_hw:
        for k, v in ficr_hw.items():
            print(f"    {k}: {v}")
        step("read_ficr_info", True, f"{len(ficr_hw)} fields")
    else:
        step("read_ficr_info", True, "no extra FICR fields (non-blocking)")

    # 3. Call provision API (or use local serial)
    station_id = os.environ.get("OMI_STATION_ID", "")
    print("\n[3/5] Provision device")
    if args.local_serial:
        serial = args.local_serial
        device_id = f"local-{chip_uid}"
        activation_code = ""
        step("provision_api", True, f"local-serial={serial}")
        print(f"    Mode: LOCAL (no API call)")
    else:
        if station_id:
            print(f"    Station: {station_id}")
        resp, err = call_provision_api(
            args.platform_url, args.token,
            args.product_id, args.revision_id, chip_uid, ficr_hw,
            station_id=station_id,
        )
        if not step("provision_api", resp is not None,
                    f"serial={resp['serial']}" if resp else err):
            _save_results(results, ts_start, args)
            sys.exit(1)

        serial = resp["serial"]
        device_id = resp["id"]
        activation_code = resp.get("activation_code", "")
    print(f"    Serial:          {serial}")
    print(f"    Device ID:       {device_id}")
    if not args.local_serial:
        print(f"    Status:          {resp['status']}")
    if activation_code:
        print(f"    Activation Code: {activation_code}")
        print(f"    *** SAVE THIS — shown only once ***")

    if args.dry_run:
        print("\n[4/5] Write serial to UICR — SKIPPED (dry-run)")
        step("write_serial", True, f"dry-run, would write: {serial}")
        print("\n[5/5] Verify serial readback — SKIPPED (dry-run)")
        step("verify_serial", True, "dry-run")
    else:
        # 4. Write serial to UICR
        print(f"\n[4/5] Write serial to UICR: {serial}")
        ok, msg = write_serial_to_uicr(serial)
        if not step("write_serial", ok, f"{serial} -> UICR.CUSTOMER" if ok else msg):
            _save_results(results, ts_start, args)
            sys.exit(1)

        # 5. Verify readback
        print("\n[5/5] Verify serial readback")
        readback, err = verify_serial_from_uicr()
        if readback:
            matches = readback == serial
            step("verify_serial", matches,
                 f"readback={readback}, expected={serial}")
        else:
            step("verify_serial", False, err)

    elapsed = time.time() - ts_start
    overall = "PASS" if results["summary"]["fail"] == 0 else "FAIL"

    results["chip_uid"] = chip_uid
    results["serial"] = serial
    results["device_id"] = device_id
    results["activation_code"] = activation_code
    results["ficr_hw"] = ficr_hw
    results["station_id"] = station_id
    results["elapsed_s"] = round(elapsed, 1)
    results["overall"] = overall

    _save_results(results, ts_start, args)

    print(f"\n{'=' * 60}")
    print(f"PROVISIONING: {overall}")
    print(f"  Chip UID:          {chip_uid}")
    print(f"  Serial:            {serial}")
    if activation_code:
        print(f"  Activation Code:   {activation_code}")
    print(f"  Duration:          {elapsed:.1f}s")
    print(f"{'=' * 60}")

    if overall == "FAIL":
        sys.exit(1)


def _save_results(results, ts_start, args=None):
    """Save results JSON + manifest to runs directory, optionally upload."""
    runs_dir = os.environ.get("OMI_RUNS_DIR",
        os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "runs"))
    ts_str = time.strftime("%Y%m%d-%H%M%S", time.gmtime())
    uid = results.get("chip_uid", "UNKNOWN")
    run_id = f"PROVISION_{uid}_{ts_str}"
    run_dir = os.path.join(runs_dir, run_id)
    os.makedirs(run_dir, exist_ok=True)

    results["run_id"] = run_id
    results["timestamp"] = datetime.now(timezone.utc).isoformat()

    path = os.path.join(run_dir, "provision_results.json")
    with open(path, "w") as f:
        json.dump(results, f, indent=2)
    print(f"  Results: {path}")

    if args:
        station_id = os.environ.get("OMI_STATION_ID", "")
        program_id = os.environ.get("OMI_PROGRAM_ID", "")
        program_version = os.environ.get("OMI_PROGRAM_VERSION", "")
        release_version = os.environ.get("OMI_RELEASE_VERSION", "")
        release_id = os.environ.get("OMI_RELEASE_ID", "")
        manifest = {
            "run_id": run_id,
            "timestamp": results["timestamp"],
            "program_id": program_id,
            "release_version": release_version,
            "release_id": release_id,
            "program_version": program_version,
            "stage": "provision",
            "purpose": "Device provisioning - chip UID, serial mint, UICR write",
            "device_id": results.get("chip_uid", ""),
            "serial_number": results.get("serial", ""),
            "hardware_ids": {
                "chip_uid": results.get("chip_uid", ""),
                "serial": results.get("serial", ""),
                **results.get("ficr_hw", {}),
            },
            "board": "Omi CV1",
            "firmware": "N/A (provisioning only)",
            "host": station_id,
            "operator": os.environ.get("OMI_OPERATOR", "unknown"),
            "location": os.environ.get("OMI_STATION_LOCATION", "Unknown"),
            "part_number": "OMI-CV1-NRF5340",
            "product_name": "Omi CV1 Wearable",
            "overall": results.get("overall", "FAIL"),
            "passed": results.get("summary", {}).get("pass", 0),
            "failed": results.get("summary", {}).get("fail", 0),
            "skipped": results.get("summary", {}).get("skip", 0),
            "total": results.get("summary", {}).get("total", 0),
            "elapsed_s": results.get("elapsed_s", 0),
            "gates": {},
            "meta": {
                "device_uuid": results.get("device_id", ""),
                "provision_serial": results.get("serial", ""),
                "activation_code": results.get("activation_code", ""),
            },
        }
        mpath = os.path.join(run_dir, "manifest.json")
        with open(mpath, "w") as f:
            json.dump(manifest, f, indent=2)
        print(f"  Manifest: {mpath}")

        upload_url = os.environ.get("OMI_UPLOAD_URL", "")
        age_pubkey = os.environ.get("OMI_AGE_PUBLIC_KEY", "")
        auth_token = os.environ.get("OMI_AUTH_TOKEN", args.token)
        if upload_url and age_pubkey:
            _upload_run(run_dir, run_id, upload_url, age_pubkey, auth_token, station_id, program_id)


def _upload_run(run_dir, run_id, upload_url, age_pubkey, auth_token, station_id, program_id):
    """Tar, encrypt with age, and upload run to the platform."""
    import tarfile
    import io
    import tempfile

    print(f"\n  Uploading {run_id} to platform...")

    tar_path = run_dir + ".tar.gz"
    with tarfile.open(tar_path, "w:gz") as tar:
        tar.add(run_dir, arcname=os.path.basename(run_dir))

    age_path = run_dir + ".age"
    r = subprocess.run(
        ["age", "-r", age_pubkey, "-o", age_path, tar_path],
        capture_output=True, text=True,
    )
    os.remove(tar_path)
    if r.returncode != 0:
        print(f"  age encrypt failed: {r.stderr}")
        return

    import http.client
    from urllib.parse import urlparse
    parsed = urlparse(upload_url)
    boundary = f"----ProvisionUpload{int(time.time())}"
    release_version = os.environ.get("OMI_RELEASE_VERSION", "dev")
    release_id = os.environ.get("OMI_RELEASE_ID", "")
    fields = [
        ("station_id", station_id),
        ("program_id", program_id),
        ("station_location", os.environ.get("OMI_STATION_LOCATION", "")),
        ("release_version", release_version),
    ]
    if release_id:
        fields.append(("program_release_id", release_id))
    body = b""
    for k, v in fields:
        body += f"--{boundary}\r\n".encode()
        body += f"Content-Disposition: form-data; name=\"{k}\"\r\n\r\n{v}\r\n".encode()

    with open(age_path, "rb") as f:
        file_data = f.read()
    body += f"--{boundary}\r\n".encode()
    body += f"Content-Disposition: form-data; name=\"run\"; filename=\"{os.path.basename(age_path)}\"\r\n".encode()
    body += b"Content-Type: application/octet-stream\r\n\r\n"
    body += file_data + b"\r\n"
    body += f"--{boundary}--\r\n".encode()

    conn_cls = http.client.HTTPSConnection if parsed.scheme == "https" else http.client.HTTPConnection
    conn = conn_cls(parsed.hostname, parsed.port or (443 if parsed.scheme == "https" else 80), timeout=60)
    headers = {
        "Content-Type": f"multipart/form-data; boundary={boundary}",
        "X-Station-ID": station_id,
        "Authorization": f"Bearer {auth_token}",
    }
    conn.request("POST", parsed.path, body, headers)
    resp = conn.getresponse()
    resp_body = resp.read().decode()
    conn.close()

    if resp.status in (200, 201):
        try:
            data = json.loads(resp_body)
            print(f"  Upload OK: {data.get('run_id', run_id)}")
            if data.get("report_url"):
                print(f"  Report: {data['report_url']}")
        except json.JSONDecodeError:
            print(f"  Upload OK")
    else:
        print(f"  Upload failed ({resp.status}): {resp_body}")


if __name__ == "__main__":
    main()
