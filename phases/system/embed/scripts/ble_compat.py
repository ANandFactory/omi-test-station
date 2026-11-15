"""BLE import shim — routes to HTTP transport or native bleak based on BLE_BACKEND env var."""
import os

if os.environ.get("BLE_BACKEND") == "http":
    from ble_http_transport import BleakClient, BleakScanner
else:
    from bleak import BleakClient, BleakScanner

__all__ = ["BleakClient", "BleakScanner"]
