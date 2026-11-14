#!/usr/bin/env python3
"""Golden base firmware qualification — validates a candidate base can OTA to all target versions.

For each OTA target, runs a full cycle:
  1. J-Link flash candidate base (recover + program + verify)
  2. Boot verify: DIS firmware version read via BLE GATT
  3. Pre-OTA: mcumgr image list (record slot 0 hash)
  4. OTA upload: mcumgr image upload (signed bin from DFU zip)
  5. Mark pending: mcumgr image test <hash>
  6. Reset + MCUboot swap
  7. Post-OTA: mcumgr image list (verify hash changed)
  8. DIS verify: read firmware version via BLE GATT (must match target)

Usage:
    python3 golden_base_qualify.py --base 3.0.18 --ota-targets 3.0.21,3.0.22
    python3 golden_base_qualify.py --base golden-base --ota-targets target,mock
"""
import argparse
import asyncio
import json
import os
import subprocess
import sys
import time
from datetime import datetime, timezone

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
SHARED_DIR = os.path.join(os.path.dirname(TESTS_DIR), "shared")
sys.path.insert(0, TESTS_DIR)
sys.path.insert(0, SHARED_DIR)

from ota_test_run import (
    resolve_firmware, flash_version, mcumgr_upload,
    mcumgr_test_image, mcumgr_reset, _mcumgr_cmd,
    POST_FLASH_SETTLE, POST_RESET_SETTLE, BLE_DEVICE_NAME,
)

DIS_FW_UUID = "00002a26-0000-1000-8000-00805f9b34fb"
PEER = BLE_DEVICE_NAME


def _kill_jlink():
    subprocess.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
    subprocess.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)


def _mcumgr_image_list_parsed(max_attempts=3):
    """Run mcumgr image list with retries, return (images_list, raw_stdout).

    Each image is a dict with keys: image, slot, version, hash, flags.
    """
    for attempt in range(max_attempts):
        r = _mcumgr_cmd(PEER, "image", "list", timeout=90)
        if r.returncode == 0 and "slot=" in r.stdout:
            images = []
            current = {}
            for line in r.stdout.splitlines():
                line = line.strip()
                if line.startswith("image="):
                    if current:
                        images.append(current)
                    current = {"flags": ""}
                    for p in line.split():
                        k, v = p.split("=", 1)
                        current[k] = int(v) if v.isdigit() else v
                elif ":" in line and current is not None:
                    k, v = line.split(":", 1)
                    current[k.strip()] = v.strip()
                elif "flags:" in line:
                    current["flags"] = line.split(":", 1)[1].strip()
            if current:
                images.append(current)
            return images, r.stdout
        if attempt < max_attempts - 1:
            print(f"    mcumgr attempt {attempt+1} failed, waiting 10s...")
            time.sleep(10)
    return None, r.stderr if r else "no attempts"


def _slot0_hash(images):
    """Get slot 0 hash (first 16 chars) from parsed image list."""
    for img in images:
        if img.get("slot") == 0 and img.get("hash"):
            return img["hash"][:16]
    return None


async def _read_dis(max_attempts=3):
    """Read DIS firmware version via BLE. Tries scan+connect, then direct address."""
    from bleak import BleakScanner, BleakClient

    for attempt in range(max_attempts):
        try:
            # Try scanning with advertisement data (avoids CoreBluetooth cache)
            devices = await BleakScanner.discover(timeout=20.0, return_adv=True)
            omi = None
            omi_addr = None
            for addr, (dev, adv) in devices.items():
                name = adv.local_name or dev.name or ""
                if name in ("Omi", "Omi CV1", "Friend"):
                    omi = dev
                    omi_addr = addr
                    break

            if omi:
                async with BleakClient(omi, timeout=30) as client:
                    fw = await client.read_gatt_char(DIS_FW_UUID)
                    return fw.decode().strip()
            else:
                # BleakScanner can't find it but mcumgr can — try all nearby devices
                # by checking if mcumgr works first to confirm device is alive
                probe = _mcumgr_cmd(PEER, "image", "list", timeout=30)
                if probe.returncode == 0:
                    # Device alive via mcumgr. Scan again with longer timeout.
                    devices = await BleakScanner.discover(timeout=30.0, return_adv=True)
                    for addr, (dev, adv) in devices.items():
                        name = adv.local_name or dev.name or ""
                        if name in ("Omi", "Omi CV1", "Friend"):
                            async with BleakClient(dev, timeout=30) as client:
                                fw = await client.read_gatt_char(DIS_FW_UUID)
                                return fw.decode().strip()

                if attempt < max_attempts - 1:
                    print(f"    DIS attempt {attempt+1}: device not found, waiting 10s...")
                    time.sleep(10)
        except Exception as e:
            if attempt < max_attempts - 1:
                print(f"    DIS attempt {attempt+1} failed ({e}), waiting 10s...")
                time.sleep(10)
            else:
                print(f"    DIS failed after {max_attempts} attempts: {e}")
    return None


class QualifyResult:
    def __init__(self, base_version, target_version):
        self.base_version = base_version
        self.target_version = target_version
        self.steps = []
        self.verdict = "NOT_RUN"

    def step(self, name, passed, detail=""):
        status = "PASS" if passed else "FAIL"
        self.steps.append({"name": name, "status": status, "detail": detail})
        if not passed:
            self.verdict = "FAIL"
        return passed

    def finish(self):
        if self.verdict != "FAIL":
            self.verdict = "PASS"


async def run_one_ota_cycle(base_ver, target_ver, base_fw, target_fw):
    """Run one full qualification cycle: flash base -> OTA target -> verify DIS."""
    r = QualifyResult(base_fw["version"], target_fw["version"])

    print(f"\n  {'='*50}")
    print(f"  Cycle: v{base_fw['version']} -> v{target_fw['version']}")
    print(f"  {'='*50}")

    # 1. Flash candidate base via J-Link
    print(f"\n  [1/8] Flash base v{base_fw['version']} via J-Link")
    _kill_jlink()
    time.sleep(2)
    ok, msg = flash_version(base_ver)
    if not r.step("flash_base", ok, msg):
        r.finish()
        return r
    print(f"    Waiting {POST_FLASH_SETTLE}s for boot...")
    await asyncio.sleep(POST_FLASH_SETTLE)
    _kill_jlink()
    time.sleep(2)

    # 2. DIS version read — verify base firmware booted
    print(f"  [2/8] DIS verify base version")
    dis_ver = await _read_dis()
    if dis_ver:
        print(f"    DIS: {dis_ver}")
        matches = dis_ver == base_fw["version"]
        r.step("dis_base_version", matches,
               f"DIS={dis_ver}, expected={base_fw['version']}")
    else:
        print(f"    DIS read failed — continuing (mcumgr can still reach device)")
        r.step("dis_base_version", False, "Could not read DIS firmware version")

    # 3. Pre-OTA image hash
    print(f"  [3/8] Pre-OTA image list")
    images, raw = _mcumgr_image_list_parsed()
    if images is None:
        r.step("pre_ota_hash", False, f"mcumgr image list failed: {raw}")
        r.finish()
        return r
    pre_hash = _slot0_hash(images)
    print(f"    Slot 0 hash: {pre_hash}")
    r.step("pre_ota_hash", pre_hash is not None, f"hash={pre_hash}")

    # 4. Upload OTA target
    dfu_path = target_fw["dfu_path"]
    if not dfu_path or not os.path.isfile(dfu_path):
        r.step("ota_upload", False, f"No DFU package for v{target_fw['version']}")
        r.finish()
        return r

    print(f"  [4/8] Upload v{target_fw['version']} DFU via BLE SMP")
    upload_ok = False
    upload_msg = ""
    for upload_attempt in range(3):
        ok, msg, size_kb, elapsed_s = mcumgr_upload(dfu_path, PEER)
        upload_ok, upload_msg = ok, msg
        if ok:
            break
        if upload_attempt < 2:
            print(f"    Upload attempt {upload_attempt+1} failed, waiting 10s...")
            time.sleep(10)
    print(f"    {upload_msg}")
    if not r.step("ota_upload", upload_ok, upload_msg):
        r.finish()
        return r

    # 5. Read slot 1 hash + mark pending
    print(f"  [5/8] Mark slot 1 as pending test")
    time.sleep(5)
    images, raw = _mcumgr_image_list_parsed()
    if images is None:
        r.step("mark_pending", False, f"image list failed: {raw}")
        r.finish()
        return r
    slot1_hash = None
    for img in images:
        if img.get("slot") == 1 and img.get("hash"):
            slot1_hash = img["hash"]
            break
    if not slot1_hash:
        r.step("mark_pending", False, "No image in slot 1 after upload")
        r.finish()
        return r
    print(f"    Slot 1 hash: {slot1_hash[:16]}...")

    time.sleep(3)
    ok = mcumgr_test_image(slot1_hash, PEER)
    if not ok:
        time.sleep(10)
        ok = mcumgr_test_image(slot1_hash, PEER)
    r.step("mark_pending", ok, f"hash={slot1_hash[:16]}")
    if not ok:
        r.finish()
        return r

    # 6. Reset — MCUboot swap
    print(f"  [6/8] Reset device (MCUboot swap)")
    time.sleep(3)
    mcumgr_reset(PEER)
    print(f"    Waiting {POST_RESET_SETTLE}s for MCUboot swap + boot...")
    await asyncio.sleep(POST_RESET_SETTLE)

    # 7. Post-OTA image hash — verify swap happened
    print(f"  [7/8] Post-OTA image list")
    images, raw = _mcumgr_image_list_parsed()
    if images is None:
        r.step("hash_changed", False, f"post-OTA image list failed: {raw}")
        r.finish()
        return r
    post_hash = _slot0_hash(images)
    hash_changed = pre_hash is not None and post_hash is not None and pre_hash != post_hash
    print(f"    Slot 0 hash: {post_hash}")
    print(f"    Hash changed: {hash_changed} ({pre_hash} -> {post_hash})")
    if not r.step("hash_changed", hash_changed, f"pre={pre_hash} post={post_hash}"):
        r.finish()
        return r

    # 8. DIS version read — verify target firmware running
    print(f"  [8/8] DIS verify target version")
    dis_ver = await _read_dis()
    if dis_ver:
        print(f"    DIS: {dis_ver}")
        matches = dis_ver == target_fw["version"]
        r.step("dis_target_version", matches,
               f"DIS={dis_ver}, expected={target_fw['version']}")
    else:
        r.step("dis_target_version", False, "Could not read DIS firmware version after OTA")

    r.finish()
    return r


def generate_report(results, base_fw, run_dir, run_id, elapsed_s):
    """Generate qualification HTML report."""
    ts = datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC")
    overall = "PASS" if all(r.verdict == "PASS" for r in results) else "FAIL"
    vc = "verdict-pass" if overall == "PASS" else "verdict-fail"

    rows = ""
    for r in results:
        for s in r.steps:
            sc = "pass" if s["status"] == "PASS" else "fail"
            rows += (f'<tr><td>v{r.base_version} -> v{r.target_version}</td>'
                     f'<td>{s["name"]}</td>'
                     f'<td class="{sc}">{s["status"]}</td>'
                     f'<td class="mono">{s["detail"]}</td></tr>\n')

    summary_rows = ""
    for r in results:
        sc = "pass" if r.verdict == "PASS" else "fail"
        summary_rows += (f'<tr><td>v{r.base_version} -> v{r.target_version}</td>'
                         f'<td class="{sc}">{r.verdict}</td>'
                         f'<td>{len([s for s in r.steps if s["status"] == "PASS"])}/{len(r.steps)}</td></tr>\n')

    html = f"""<!DOCTYPE html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Golden Base Qualification - v{base_fw['version']}</title>
<style>
body {{ font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; max-width: 1100px; margin: 2em auto; padding: 0 1em; background: #f8f9fa; color: #1a1a2e; line-height: 1.5; }}
h1 {{ border-bottom: 3px solid #2d3436; padding-bottom: 0.3em; font-size: 1.5em; }}
h2 {{ color: #2d3436; border-bottom: 1px solid #ddd; padding-bottom: 0.2em; font-size: 1.2em; }}
.meta {{ background: #fff; border: 1px solid #ddd; border-radius: 6px; padding: 1em 1.5em; margin: 1em 0; }}
table {{ border-collapse: collapse; width: 100%; margin: 0.5em 0 1.5em; font-size: 0.88em; }}
th, td {{ border-bottom: 1px solid #ddd; padding: 6px 10px; text-align: left; }}
th {{ background: #2d3436; color: #fff; }}
.pass {{ background: #d4edda; color: #155724; font-weight: bold; }}
.fail {{ background: #f8d7da; color: #721c24; font-weight: bold; }}
.mono {{ font-family: monospace; font-size: 0.9em; color: #555; }}
.verdict-box {{ display: inline-block; padding: 0.4em 1.2em; border-radius: 6px; font-size: 1.3em; font-weight: bold; }}
.verdict-pass {{ background: #28a745; color: white; }}
.verdict-fail {{ background: #dc3545; color: white; }}
</style>
</head><body>
<h1>Golden Base Qualification Report</h1>
<div class="meta">
<strong>Candidate Base:</strong> v{base_fw['version']}<br>
<strong>Run:</strong> <code>{run_id}</code><br>
<strong>Date:</strong> {ts}<br>
<strong>Duration:</strong> {elapsed_s:.0f}s<br>
<strong>Method:</strong> J-Link flash base -> DIS verify -> OTA upload -> MCUboot swap -> hash verify -> DIS verify
</div>

<div style="text-align:center; margin: 1.5em 0;">
  <span class="verdict-box {vc}">{overall}: v{base_fw['version']} {"QUALIFIED" if overall == "PASS" else "REJECTED"} as golden base</span>
</div>

<h2>Summary</h2>
<table>
<tr><th>OTA Path</th><th>Verdict</th><th>Steps Passed</th></tr>
{summary_rows}
</table>

<h2>Detailed Steps</h2>
<table>
<tr><th>OTA Path</th><th>Step</th><th>Result</th><th>Detail</th></tr>
{rows}
</table>

<h2>Qualification Criteria</h2>
<div class="meta">
<p>A firmware qualifies as golden base when ALL of the following pass for EVERY OTA target:</p>
<ol>
<li><strong>flash_base</strong> - J-Link flash succeeds (recover + program + verify)</li>
<li><strong>dis_base_version</strong> - DIS reads the expected base version via BLE GATT</li>
<li><strong>pre_ota_hash</strong> - mcumgr can read slot 0 image hash</li>
<li><strong>ota_upload</strong> - DFU image uploads to slot 1 via BLE SMP</li>
<li><strong>mark_pending</strong> - Slot 1 marked as pending test for MCUboot</li>
<li><strong>hash_changed</strong> - After reset, slot 0 hash differs (MCUboot swap succeeded)</li>
<li><strong>dis_target_version</strong> - DIS reads the expected target version (new firmware booted)</li>
</ol>
</div>

<p style="color:#888; font-size:0.85em; margin-top:3em;">
{run_id} | {ts} | base v{base_fw['version']}
</p>
</body></html>"""

    path = os.path.join(run_dir, "report.html")
    with open(path, "w") as f:
        f.write(html)
    return path


async def main():
    parser = argparse.ArgumentParser(
        description="Golden base firmware qualification")
    parser.add_argument("--base", required=True,
                        help="Candidate base firmware version or role (e.g. 3.0.18 or golden-base)")
    parser.add_argument("--ota-targets", required=True,
                        help="Comma-separated OTA target versions or roles (e.g. 3.0.21,3.0.22)")
    parser.add_argument("--run-id", default=None, help="Custom run ID")
    args = parser.parse_args()

    base_fw = resolve_firmware(args.base)
    if not base_fw["hex_path"]:
        print(f"ERROR: No hex file found for base '{args.base}'")
        sys.exit(1)

    targets = []
    for t in args.ota_targets.split(","):
        t = t.strip()
        fw = resolve_firmware(t)
        if not fw["dfu_path"]:
            print(f"ERROR: No DFU package found for target '{t}'")
            sys.exit(1)
        targets.append((t, fw))

    ts_str = time.strftime("%Y%m%d-%H%M%S", time.gmtime())
    run_id = args.run_id or f"QUALIFY_{base_fw['version']}_{ts_str}"
    run_dir = os.path.join(
        os.environ.get("OMI_RUNS_DIR", os.path.join(os.path.dirname(TESTS_DIR), "runs")),
        run_id,
    )
    os.makedirs(run_dir, exist_ok=True)

    print("=" * 60)
    print(f"GOLDEN BASE QUALIFICATION")
    print(f"  Candidate: v{base_fw['version']} ({base_fw.get('role', 'legacy')})")
    print(f"  Source:    {base_fw['source_dir']}")
    print(f"  OTA targets ({len(targets)}):")
    for t_name, t_fw in targets:
        print(f"    -> v{t_fw['version']} ({t_fw.get('role', 'legacy')}) DFU: {t_fw['dfu_path']}")
    print(f"  Run ID:   {run_id}")
    print(f"  Output:   {run_dir}")
    print("=" * 60)

    t_start = time.time()
    results = []

    for i, (t_name, t_fw) in enumerate(targets, 1):
        print(f"\n{'='*60}")
        print(f"[{i}/{len(targets)}] OTA: v{base_fw['version']} -> v{t_fw['version']}")
        print(f"{'='*60}")
        r = await run_one_ota_cycle(args.base, t_name, base_fw, t_fw)
        results.append(r)

        sym = "+" if r.verdict == "PASS" else "!"
        print(f"\n  [{sym}] v{r.base_version} -> v{r.target_version}: {r.verdict}")
        for s in r.steps:
            ss = "+" if s["status"] == "PASS" else "!"
            print(f"      [{ss}] {s['name']}: {s['status']}  {s['detail']}")

    elapsed = time.time() - t_start
    overall = "PASS" if all(r.verdict == "PASS" for r in results) else "FAIL"

    # Save results JSON
    results_data = {
        "run_id": run_id,
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "candidate_base": base_fw["version"],
        "overall": overall,
        "elapsed_s": round(elapsed, 1),
        "cycles": [],
    }
    for r in results:
        results_data["cycles"].append({
            "base": r.base_version,
            "target": r.target_version,
            "verdict": r.verdict,
            "steps": r.steps,
        })
    results_path = os.path.join(run_dir, "qualify_results.json")
    with open(results_path, "w") as f:
        json.dump(results_data, f, indent=2)

    # Generate HTML report
    report_path = generate_report(results, base_fw, run_dir, run_id, elapsed)

    print(f"\n{'='*60}")
    print(f"QUALIFICATION RESULT: {overall}")
    print(f"  v{base_fw['version']} is {'QUALIFIED' if overall == 'PASS' else 'REJECTED'} as golden base")
    print(f"  Duration: {elapsed:.0f}s")
    print(f"  Report:  {report_path}")
    print(f"  Results: {results_path}")
    print(f"{'='*60}")

    if overall == "FAIL":
        sys.exit(1)


if __name__ == "__main__":
    asyncio.run(main())
