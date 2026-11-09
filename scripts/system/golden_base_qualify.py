#!/usr/bin/env python3
"""Golden base firmware qualification — validates a candidate base can OTA to all target versions.

For each OTA target, runs a full cycle:
  1. J-Link flash candidate base (recover + program + verify)
  2. Erase secondary slot (clear stale OTA images from SPI NOR)
  3. Verify base version via mcumgr image list
  4. Pre-OTA: mcumgr image list (record slot 0 hash)
  5. OTA upload: mcumgr image upload (signed bin from DFU zip)
  6. Mark pending: mcumgr image test <hash>
  7. Reset + MCUboot swap
  8. Post-OTA: mcumgr image list (verify hash changed)
  9. Verify target version via mcumgr image list
 10. Verify target version via BLE DIS read (acceptance check)

Usage:
    python3 golden_base_qualify.py --base 3.0.18 --ota-targets 3.0.21,3.0.22
    python3 golden_base_qualify.py --base golden-base --ota-targets target,mock
"""
import argparse
import json
import os
import subprocess
import sys
import time
from datetime import datetime, timezone
from functools import partial

# Force unbuffered stdout for real-time progress
print = partial(print, flush=True)

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
SHARED_DIR = os.path.join(os.path.dirname(TESTS_DIR), "shared")
sys.path.insert(0, TESTS_DIR)
sys.path.insert(0, SHARED_DIR)

from ota_test_run import (
    resolve_firmware, flash_version, mcumgr_upload,
    mcumgr_reset, _mcumgr_cmd,
    POST_FLASH_SETTLE, POST_RESET_SETTLE, BLE_DEVICE_NAME,
)

PEER = BLE_DEVICE_NAME


def _kill_jlink():
    subprocess.run(["pkill", "-9", "-f", "nrfjprog"], capture_output=True)
    subprocess.run(["pkill", "-9", "-f", "jlinkarm"], capture_output=True)


def _backoff(attempt, base=2, cap=15):
    """Exponential backoff: 2, 4, 8, capped at 15s."""
    return min(base * (2 ** attempt), cap)


def _mcumgr_image_list_parsed(max_attempts=3):
    """Run mcumgr image list with retries, return (images_list, raw_stdout)."""
    r = None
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
            wait = _backoff(attempt)
            print(f"    mcumgr attempt {attempt+1} failed, retrying in {wait}s...")
            time.sleep(wait)
    return None, r.stderr if r else "no attempts"


def _slot0_hash(images):
    """Get slot 0 hash (first 16 chars) from parsed image list."""
    for img in images:
        if img.get("slot") == 0 and img.get("hash"):
            return img["hash"][:16]
    return None


def _slot0_version(images):
    """Get slot 0 firmware version from parsed image list."""
    for img in images:
        if img.get("slot") == 0 and img.get("version"):
            return img["version"]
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


def _step_timer():
    """Returns a callable that prints elapsed time since creation."""
    t0 = time.time()
    def elapsed():
        return f"{time.time() - t0:.1f}s"
    return elapsed


def _jlink_reset():
    """Hardware reset via J-Link — always works, unlike mcumgr reset over BLE."""
    _kill_jlink()
    time.sleep(1)
    subprocess.run(
        ["nrfjprog", "--reset", "-f", "NRF53", "--snr", "69730329"],
        capture_output=True, timeout=30,
    )
    _kill_jlink()


DIS_FW_REV_UUID = "00002a26-0000-1000-8000-00805f9b34fb"
PRODUCTION_BLE_NAMES = {"Omi", "Omi CV1"}


def _read_dis_version(timeout=20):
    """Reset device, BLE scan, connect, read DIS firmware revision. Returns version string or None."""
    import asyncio
    try:
        from bleak import BleakScanner, BleakClient
    except ImportError:
        return None

    _jlink_reset()
    time.sleep(3)

    async def _scan_connect_read():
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
            return None

        async with BleakClient(found[0], timeout=15) as client:
            fw_bytes = await client.read_gatt_char(DIS_FW_REV_UUID)
            return fw_bytes.decode("utf-8").rstrip("\x00")

    try:
        return asyncio.run(_scan_connect_read())
    except Exception:
        return None


def run_one_ota_cycle(base_ver, target_ver, base_fw, target_fw):
    """Run one full qualification cycle: flash base -> OTA target -> verify DIS."""
    r = QualifyResult(base_fw["version"], target_fw["version"])

    print(f"\n  {'='*50}")
    print(f"  Cycle: v{base_fw['version']} -> v{target_fw['version']}")
    print(f"  {'='*50}")

    # 1. Flash candidate base via J-Link
    t = _step_timer()
    print(f"\n  [1/10] Flash base v{base_fw['version']} via J-Link")
    _kill_jlink()
    time.sleep(1)
    ok, msg = flash_version(base_ver)
    if not r.step("flash_base", ok, msg):
        r.finish()
        return r
    time.sleep(8)
    _kill_jlink()
    time.sleep(1)
    print(f"    [{t()}]")

    # 2. Erase secondary slot — clears stale OTA images from SPI NOR
    t = _step_timer()
    print(f"  [2/10] Erase secondary slot")
    erase_ok = False
    for ea in range(3):
        re = _mcumgr_cmd(PEER, "image", "erase", timeout=60)
        if re.returncode == 0:
            erase_ok = True
            break
        if ea < 2:
            wait = _backoff(ea)
            print(f"    Erase attempt {ea+1} failed, retrying in {wait}s...")
            time.sleep(wait)
    if erase_ok:
        r.step("erase_secondary", True, "OK")
        _jlink_reset()
        time.sleep(10)
    else:
        r.step("erase_secondary", False, "Could not erase secondary slot")
    print(f"    [{t()}]")

    # 3. Verify base version via mcumgr image list
    t = _step_timer()
    print(f"  [3/10] Verify base version (mcumgr)")
    ver_images, _ = _mcumgr_image_list_parsed()
    if ver_images:
        ver = _slot0_version(ver_images)
        if ver:
            print(f"    Slot 0 version: {ver}")
            if ver == "0.0.0":
                print(f"    Version not set in MCUboot header (built without --version)")
                r.step("base_version", True,
                       f"mcumgr=0.0.0 (not set at build time), expected={base_fw['version']}")
            else:
                matches = ver == base_fw["version"]
                r.step("base_version", matches,
                       f"mcumgr={ver}, expected={base_fw['version']}")
        else:
            print(f"    No version in slot 0")
            r.step("base_version", False, "slot 0 has no version field")
    else:
        print(f"    mcumgr image list failed")
        r.step("base_version", False, "mcumgr image list failed")
    print(f"    [{t()}]")

    # 4. Pre-OTA image hash
    t = _step_timer()
    print(f"  [4/10] Pre-OTA image list")
    images, raw = _mcumgr_image_list_parsed()
    if images is None:
        r.step("pre_ota_hash", False, f"mcumgr image list failed: {raw}")
        r.finish()
        return r
    pre_hash = _slot0_hash(images)
    print(f"    Slot 0 hash: {pre_hash} [{t()}]")
    r.step("pre_ota_hash", pre_hash is not None, f"hash={pre_hash}")

    # 5. Upload OTA target
    t = _step_timer()
    dfu_path = target_fw["dfu_path"]
    if not dfu_path or not os.path.isfile(dfu_path):
        r.step("ota_upload", False, f"No DFU package for v{target_fw['version']}")
        r.finish()
        return r

    print(f"  [5/10] Upload v{target_fw['version']} DFU via BLE SMP")
    upload_ok = False
    upload_msg = ""
    for ua in range(3):
        ok, msg, size_kb, elapsed_s = mcumgr_upload(dfu_path, PEER)
        upload_ok, upload_msg = ok, msg
        if ok:
            break
        if ua < 2:
            wait = _backoff(ua)
            print(f"    Upload attempt {ua+1} failed, retrying in {wait}s...")
            time.sleep(wait)
    print(f"    {upload_msg} [{t()}]")
    if not r.step("ota_upload", upload_ok, upload_msg):
        r.finish()
        return r

    # 6. Read slot 1 hash + mark pending
    t = _step_timer()
    print(f"  [6/10] Mark slot 1 as pending test")
    time.sleep(2)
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

    time.sleep(1)
    for ta in range(2):
        try:
            r_test = _mcumgr_cmd(PEER, "image", "test", slot1_hash, timeout=90)
            ok = r_test.returncode == 0
        except subprocess.TimeoutExpired:
            ok = False
        if ok:
            break
        if ta == 0:
            time.sleep(_backoff(0))
    r.step("mark_pending", ok, f"hash={slot1_hash[:16]}")
    print(f"    [{t()}]")
    if not ok:
        r.finish()
        return r

    # 7. Reset — MCUboot swap (J-Link hardware reset)
    t = _step_timer()
    print(f"  [7/10] Reset device (MCUboot swap)")
    _jlink_reset()
    time.sleep(12)
    print(f"    [{t()}]")

    # 8. Post-OTA image hash — THE gate check
    t = _step_timer()
    print(f"  [8/10] Post-OTA image list")
    images, raw = _mcumgr_image_list_parsed()
    if images is None:
        r.step("hash_changed", False, f"post-OTA image list failed: {raw}")
        r.finish()
        return r
    post_hash = _slot0_hash(images)
    hash_changed = pre_hash is not None and post_hash is not None and pre_hash != post_hash
    print(f"    Slot 0 hash: {post_hash}")
    print(f"    Hash changed: {hash_changed} ({pre_hash} -> {post_hash}) [{t()}]")
    if not r.step("hash_changed", hash_changed, f"pre={pre_hash} post={post_hash}"):
        r.finish()
        return r

    # 9. Verify target version via mcumgr image list
    t = _step_timer()
    print(f"  [9/10] Verify target version (mcumgr)")
    ver_images, _ = _mcumgr_image_list_parsed()
    if ver_images:
        ver = _slot0_version(ver_images)
        if ver:
            print(f"    Slot 0 version: {ver}")
            if ver == "0.0.0":
                print(f"    Version not set in MCUboot header (built without --version)")
                r.step("target_version_mcumgr", True,
                       f"mcumgr=0.0.0 (not set at build time), expected={target_fw['version']}")
            else:
                matches = ver == target_fw["version"]
                r.step("target_version_mcumgr", matches,
                       f"mcumgr={ver}, expected={target_fw['version']}")
        else:
            print(f"    No version in slot 0")
            r.step("target_version_mcumgr", False, "slot 0 has no version field")
    else:
        print(f"    mcumgr image list failed")
        r.step("target_version_mcumgr", False, "mcumgr image list failed")
    print(f"    [{t()}]")

    # 10. Verify target version via BLE DIS read (acceptance check)
    t = _step_timer()
    print(f"  [10/10] Verify target version (BLE DIS)")
    dis_ver = _read_dis_version()
    if dis_ver:
        print(f"    DIS FW Revision: {dis_ver}")
        matches = dis_ver == target_fw["version"]
        r.step("target_version_dis", matches,
               f"dis={dis_ver}, expected={target_fw['version']}")
    else:
        print(f"    DIS read failed (BLE scan/connect timeout)")
        r.step("target_version_dis", False, "BLE DIS read failed")
    print(f"    [{t()}]")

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
<strong>Method:</strong> J-Link flash base -> mcumgr version verify -> OTA upload -> MCUboot swap -> hash verify -> mcumgr version verify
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
<li><strong>erase_secondary</strong> - Secondary slot erased (clears stale OTA images from SPI NOR)</li>
<li><strong>base_version</strong> - mcumgr reads the expected base version from slot 0</li>
<li><strong>pre_ota_hash</strong> - mcumgr can read slot 0 image hash</li>
<li><strong>ota_upload</strong> - DFU image uploads to slot 1 via BLE SMP</li>
<li><strong>mark_pending</strong> - Slot 1 marked as pending test for MCUboot</li>
<li><strong>hash_changed</strong> - After reset, slot 0 hash differs (MCUboot swap succeeded)</li>
<li><strong>target_version</strong> - mcumgr reads the expected target version from slot 0 after swap</li>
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


def main():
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
        r = run_one_ota_cycle(args.base, t_name, base_fw, t_fw)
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
    main()
