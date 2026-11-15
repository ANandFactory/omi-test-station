"""BLE transport via companion app HTTP API.

Drop-in replacement for bleak when BLE_BACKEND=http. Routes all BLE
operations through the companion app on Android (HTTP server on port 8585).

Usage:
    import os
    if os.environ.get("BLE_BACKEND") == "http":
        from ble_http_transport import BleakClient, BleakScanner
    else:
        from bleak import BleakClient, BleakScanner
"""

import asyncio
import base64
import json
import os
import urllib.request
import urllib.error
from dataclasses import dataclass, field

_HTTP_PORT = int(os.environ.get("BLE_HTTP_PORT", "8585"))
_BASE_URL = f"http://localhost:{_HTTP_PORT}"


def _get(path, timeout=30):
    url = f"{_BASE_URL}{path}"
    req = urllib.request.Request(url)
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.loads(resp.read())


def _post(path, body=None, timeout=30):
    url = f"{_BASE_URL}{path}"
    data = json.dumps(body or {}).encode()
    req = urllib.request.Request(url, data=data, headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.loads(resp.read())


@dataclass
class _BLEDevice:
    address: str
    name: str
    rssi: int = -100

    def __str__(self):
        return f"{self.name} ({self.address})"


@dataclass
class _BLECharacteristic:
    uuid: str
    properties: list = field(default_factory=list)


@dataclass
class _BLEService:
    uuid: str
    characteristics: list = field(default_factory=list)


class BleakScanner:
    """HTTP-backed BLE scanner matching bleak's BleakScanner interface."""

    def __init__(self, detection_callback=None, **kwargs):
        self._callback = detection_callback
        self._devices = {}

    async def start(self):
        pass

    async def stop(self):
        pass

    @staticmethod
    async def find_device_by_name(name, timeout=10):
        try:
            devices = await asyncio.get_event_loop().run_in_executor(
                None, lambda: _get(f"/ble/scan?timeout={int(timeout)}", timeout=timeout + 5)
            )
        except Exception as e:
            raise ConnectionError(f"BLE scan via companion app failed: {e}")
        for d in devices:
            if d.get("name") == name:
                return _BLEDevice(address=d["address"], name=d["name"], rssi=d.get("rssi", -100))
        return None

    @staticmethod
    async def discover(timeout=10, **kwargs):
        try:
            devices = await asyncio.get_event_loop().run_in_executor(
                None, lambda: _get(f"/ble/scan?timeout={int(timeout)}", timeout=timeout + 5)
            )
        except Exception as e:
            raise ConnectionError(f"BLE scan via companion app failed: {e}")
        return [_BLEDevice(address=d["address"], name=d.get("name", ""), rssi=d.get("rssi", -100)) for d in devices]


class _ServiceCollection:
    """Mimics bleak's BleakGATTServiceCollection for iteration and lookup."""

    def __init__(self, services):
        self._services = services

    def __iter__(self):
        return iter(self._services)

    def __len__(self):
        return len(self._services)

    def get_characteristic(self, uuid):
        uuid_lower = uuid.lower()
        for svc in self._services:
            for char in svc.characteristics:
                if char.uuid.lower() == uuid_lower:
                    return char
        return None


class BleakClient:
    """HTTP-backed BLE client matching bleak's BleakClient interface."""

    def __init__(self, address_or_device, timeout=30, **kwargs):
        if isinstance(address_or_device, _BLEDevice):
            self._address = address_or_device.address
        elif isinstance(address_or_device, str):
            self._address = address_or_device
        else:
            self._address = str(address_or_device)
        self._timeout = timeout
        self._handle = None
        self._mtu = 23
        self._services_cache = None
        self._notify_tasks = {}

    @property
    def is_connected(self):
        return self._handle is not None

    @property
    def mtu_size(self):
        return self._mtu

    @property
    def services(self):
        return self._services_cache or _ServiceCollection([])

    async def connect(self, **kwargs):
        try:
            result = await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/connect", {"address": self._address}, timeout=self._timeout)
            )
        except Exception as e:
            raise ConnectionError(f"BLE connect failed: {e}")
        self._handle = result.get("handle", "default")
        self._mtu = result.get("mtu", 23)
        await self._discover_services()

    async def disconnect(self):
        if self._handle:
            for task in self._notify_tasks.values():
                task.cancel()
            self._notify_tasks.clear()
            try:
                await asyncio.get_event_loop().run_in_executor(
                    None, lambda: _post("/ble/disconnect", {"handle": self._handle})
                )
            except Exception:
                pass
            self._handle = None
            self._services_cache = None

    async def _discover_services(self):
        try:
            raw = await asyncio.get_event_loop().run_in_executor(
                None, lambda: _get(f"/ble/services?handle={self._handle}", timeout=30)
            )
        except Exception as e:
            raise ConnectionError(f"Service discovery failed: {e}")
        services = []
        for svc in raw:
            chars = []
            for c in svc.get("characteristics", []):
                props = c.get("properties", [])
                if isinstance(props, int):
                    props = _decode_props(props)
                chars.append(_BLECharacteristic(uuid=c["uuid"], properties=props))
            services.append(_BLEService(uuid=svc["uuid"], characteristics=chars))
        self._services_cache = _ServiceCollection(services)

    async def read_gatt_char(self, uuid, **kwargs):
        if not self._handle:
            raise ConnectionError("Not connected")
        try:
            result = await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/read", {"handle": self._handle, "uuid": uuid})
            )
        except Exception as e:
            raise IOError(f"BLE read failed: {e}")
        return base64.b64decode(result["data"])

    async def write_gatt_char(self, uuid, data, response=True, **kwargs):
        if not self._handle:
            raise ConnectionError("Not connected")
        b64 = base64.b64encode(data).decode()
        try:
            await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/write", {"handle": self._handle, "uuid": uuid, "data": b64})
            )
        except Exception as e:
            raise IOError(f"BLE write failed: {e}")

    async def start_notify(self, uuid, callback, **kwargs):
        if not self._handle:
            raise ConnectionError("Not connected")
        try:
            await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/notify", {"handle": self._handle, "uuid": uuid})
            )
        except Exception as e:
            raise IOError(f"BLE notify enable failed: {e}")

        async def _poll_notifications():
            handle = self._handle
            while self._handle == handle:
                try:
                    items = await asyncio.get_event_loop().run_in_executor(
                        None, lambda: _get(
                            f"/ble/notifications?handle={handle}&timeout_ms=5000",
                            timeout=10
                        )
                    )
                    for item in items:
                        data = base64.b64decode(item["data"])
                        callback(item.get("uuid", uuid), data)
                except asyncio.CancelledError:
                    break
                except Exception:
                    await asyncio.sleep(0.1)

        self._notify_tasks[uuid] = asyncio.create_task(_poll_notifications())

    async def __aenter__(self):
        await self.connect()
        return self

    async def __aexit__(self, *exc):
        await self.disconnect()


def _decode_props(bitmask):
    props = []
    if bitmask & 0x01:
        props.append("broadcast")
    if bitmask & 0x02:
        props.append("read")
    if bitmask & 0x04:
        props.append("write-without-response")
    if bitmask & 0x08:
        props.append("write")
    if bitmask & 0x10:
        props.append("notify")
    if bitmask & 0x20:
        props.append("indicate")
    return props
