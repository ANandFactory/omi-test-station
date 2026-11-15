"""BLE transport via companion app HTTP + WebSocket API.

Drop-in replacement for bleak when BLE_BACKEND=http. Routes all BLE
operations through the companion app on Android. Notifications use
WebSocket (ws://localhost:PORT/ble/ws?handle=X) for real-time push.

Usage:
    import os
    if os.environ.get("BLE_BACKEND") == "http":
        from ble_http_transport import BleakClient, BleakScanner
    else:
        from bleak import BleakClient, BleakScanner
"""

import asyncio
import base64
import hashlib
import json
import os
import socket
import struct
import threading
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

    def __str__(self):
        return self.uuid


def _to_uuid(uuid_or_char):
    """Accept either a UUID string or a _BLECharacteristic and return the UUID string."""
    if isinstance(uuid_or_char, _BLECharacteristic):
        return uuid_or_char.uuid
    return str(uuid_or_char)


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

    def get_service(self, uuid):
        uuid_lower = uuid.lower()
        for svc in self._services:
            if svc.uuid.lower() == uuid_lower:
                return svc
        return None

    def get_characteristic(self, uuid):
        uuid_lower = uuid.lower()
        for svc in self._services:
            for char in svc.characteristics:
                if char.uuid.lower() == uuid_lower:
                    return char
        return None


class _WebSocketClient:
    """Minimal WebSocket client using stdlib only."""

    def __init__(self, host, port, path):
        self._sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self._sock.connect((host, port))
        self._handshake(host, port, path)
        self._closed = False

    def _handshake(self, host, port, path):
        key = base64.b64encode(os.urandom(16)).decode()
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}:{port}\r\n"
            f"Upgrade: websocket\r\n"
            f"Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            f"Sec-WebSocket-Version: 13\r\n"
            f"\r\n"
        )
        self._sock.sendall(req.encode())
        resp = b""
        while b"\r\n\r\n" not in resp:
            chunk = self._sock.recv(4096)
            if not chunk:
                raise ConnectionError("WebSocket handshake failed")
            resp += chunk
        crlf = b"\r\n"
        status_line = resp.split(crlf)[0]
        if b"101" not in status_line:
            raise ConnectionError(f"WebSocket upgrade rejected: {status_line.decode()}")

    def recv(self):
        b1 = self._recv_bytes(1)[0]
        b2 = self._recv_bytes(1)[0]
        opcode = b1 & 0x0F
        if opcode == 0x08:
            self._closed = True
            return None
        length = b2 & 0x7F
        if length == 126:
            length = struct.unpack(">H", self._recv_bytes(2))[0]
        elif length == 127:
            length = struct.unpack(">Q", self._recv_bytes(8))[0]
        payload = self._recv_bytes(length)
        if opcode == 0x09:
            self._send_pong(payload)
            return self.recv()
        return payload.decode()

    def _recv_bytes(self, n):
        buf = bytearray()
        while len(buf) < n:
            chunk = self._sock.recv(n - len(buf))
            if not chunk:
                raise ConnectionError("WebSocket connection closed")
            buf += chunk
        return bytes(buf)

    def _send_pong(self, payload):
        frame = bytearray([0x8A, len(payload) | 0x80])
        mask = os.urandom(4)
        frame += mask
        frame += bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        self._sock.sendall(frame)

    def close(self):
        if not self._closed:
            self._closed = True
            try:
                close_frame = bytearray([0x88, 0x80]) + os.urandom(4)
                self._sock.sendall(close_frame)
            except Exception:
                pass
            try:
                self._sock.close()
            except Exception:
                pass


class BleakClient:
    """HTTP + WebSocket backed BLE client matching bleak's BleakClient interface."""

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
        self._ws = None
        self._ws_thread = None
        self._notify_callbacks = {}
        self._ws_running = False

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
        self._start_ws()

    async def disconnect(self):
        if self._handle:
            self._stop_ws()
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

    def _start_ws(self):
        if self._ws_running:
            return
        try:
            self._ws = _WebSocketClient("localhost", _HTTP_PORT, f"/ble/ws?handle={self._handle}")
            self._ws_running = True
            self._ws_thread = threading.Thread(target=self._ws_reader, daemon=True)
            self._ws_thread.start()
        except Exception as e:
            self._ws = None
            self._ws_running = False

    def _stop_ws(self):
        self._ws_running = False
        self._notify_callbacks.clear()
        if self._ws:
            try:
                self._ws.close()
            except Exception:
                pass
            self._ws = None

    def _ws_reader(self):
        loop = None
        try:
            loop = asyncio.new_event_loop()
        except Exception:
            pass
        while self._ws_running and self._ws:
            try:
                msg = self._ws.recv()
                if msg is None:
                    break
                data = json.loads(msg)
                uuid = data.get("uuid", "")
                raw = base64.b64decode(data.get("data", ""))
                for cb_uuid, cb in list(self._notify_callbacks.items()):
                    if cb_uuid.lower() == uuid.lower() or cb_uuid == "*":
                        try:
                            cb(uuid, raw)
                        except Exception:
                            pass
            except Exception:
                break
        self._ws_running = False

    async def read_gatt_char(self, uuid_or_char, **kwargs):
        if not self._handle:
            raise ConnectionError("Not connected")
        uuid = _to_uuid(uuid_or_char)
        try:
            result = await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/read", {"handle": self._handle, "uuid": uuid})
            )
        except Exception as e:
            raise IOError(f"BLE read failed: {e}")
        return base64.b64decode(result["data"])

    async def write_gatt_char(self, uuid_or_char, data, response=True, **kwargs):
        if not self._handle:
            raise ConnectionError("Not connected")
        uuid = _to_uuid(uuid_or_char)
        b64 = base64.b64encode(data).decode()
        try:
            await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/write", {"handle": self._handle, "uuid": uuid, "data": b64})
            )
        except Exception as e:
            raise IOError(f"BLE write failed: {e}")

    async def stop_notify(self, uuid_or_char, **kwargs):
        uuid = _to_uuid(uuid_or_char)
        self._notify_callbacks.pop(uuid, None)

    async def start_notify(self, uuid_or_char, callback, **kwargs):
        if not self._handle:
            raise ConnectionError("Not connected")
        uuid = _to_uuid(uuid_or_char)
        try:
            await asyncio.get_event_loop().run_in_executor(
                None, lambda: _post("/ble/notify", {"handle": self._handle, "uuid": uuid})
            )
        except Exception as e:
            raise IOError(f"BLE notify enable failed: {e}")
        self._notify_callbacks[uuid] = callback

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
