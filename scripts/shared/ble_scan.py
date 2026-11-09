#!/usr/bin/env python3
"""BLE advertisement check for Omi CV1.

Verifies that the device is advertising on BLE with the expected name.
Returns 0 if found, 1 if not.

Usage:
    python3 ble_scan.py                    # Scan for "Omi", 30s timeout
    python3 ble_scan.py --name "Omi" --timeout 60
    python3 ble_scan.py --check-smp        # Also verify SMP service responds
"""

import argparse
import asyncio
import os
import sys

sys.path.insert(0, os.path.dirname(__file__))
from smp_lib import SMPClient

from bleak import BleakScanner


async def scan_for_device(name: str, timeout: float) -> dict | None:
    devices = await BleakScanner.discover(timeout=timeout, return_adv=True)
    for dev, adv in devices.values():
        if dev.name and name.lower() in dev.name.lower():
            return {
                "name": dev.name,
                "address": dev.address,
                "rssi": adv.rssi,
            }
    return None


async def check_smp(name: str) -> dict | None:
    try:
        async with SMPClient(name, scan_timeout=30.0) as client:
            slots = await client.image_list()
            return {
                "mtu": client.mtu,
                "slots": [
                    {"slot": s.slot, "hash": s.hash_hex, "version": s.version,
                     "confirmed": s.confirmed, "active": s.active}
                    for s in slots
                ],
            }
    except Exception as e:
        return {"error": str(e)}


async def main_async(args):
    print(f"Scanning for '{args.name}' ({args.timeout}s)...", flush=True)
    result = await scan_for_device(args.name, args.timeout)

    if not result:
        print(f"FAIL: '{args.name}' not found in {args.timeout}s scan")
        return False

    print(f"FOUND: {result['name']} addr={result['address']} rssi={result['rssi']} dBm")

    if args.check_smp:
        print("Checking SMP service...", flush=True)
        smp = await check_smp(args.name)
        if not smp:
            print("FAIL: SMP check returned None")
            return False
        if "error" in smp:
            print(f"FAIL: SMP error: {smp['error']}")
            return False
        print(f"  MTU: {smp['mtu']}")
        for slot in smp["slots"]:
            print(f"  Slot {slot['slot']}: hash={slot['hash']} ver={slot['version']} "
                  f"confirmed={slot['confirmed']} active={slot['active']}")
        print("SMP: OK")

    return True


def main():
    parser = argparse.ArgumentParser(description="Omi CV1 BLE scan check")
    parser.add_argument("--name", default=os.environ.get("OMI_BLE_NAME", "Omi"))
    parser.add_argument("--timeout", type=float,
                        default=float(os.environ.get("OMI_BLE_SCAN_TIMEOUT", "30")))
    parser.add_argument("--check-smp", action="store_true",
                        help="Also verify SMP responds with image list")
    args = parser.parse_args()

    ok = asyncio.run(main_async(args))
    sys.exit(0 if ok else 1)


if __name__ == "__main__":
    main()
