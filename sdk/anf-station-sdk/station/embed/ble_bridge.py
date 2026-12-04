#!/usr/bin/env python3
"""BLE WebSocket bridge — exposes bleak operations over a single WebSocket.

Strongly-typed JSON protocol matching Go ble_ws_types.go.
All messages use dataclasses — no raw dicts.

Usage:
    python3 ble_bridge.py --port 8586

Dependencies:
    pip install bleak websockets
"""

from __future__ import annotations

import argparse
import asyncio
import base64
import json
import logging
import uuid as _uuid
from dataclasses import asdict, dataclass, field
from enum import Enum
from typing import Any, Callable

import websockets
from bleak import BleakScanner, BleakClient

logger = logging.getLogger('ble_bridge')


# --- Message types (must match Go ble_ws_types.go) ---


class MsgType(str, Enum):
    # Requests (Go -> Bridge)
    SCAN = 'scan'
    CONNECT = 'connect'
    DISCONNECT = 'disconnect'
    SERVICES = 'services'
    READ = 'read'
    WRITE = 'write'
    NOTIFY_START = 'notify_start'
    NOTIFY_STOP = 'notify_stop'
    PAIR = 'pair'
    # Responses (Bridge -> Go)
    SCAN_RESULT = 'scan_result'
    CONNECTED = 'connected'
    DISCONNECTED = 'disconnected'
    SERVICES_RESULT = 'services_result'
    READ_RESULT = 'read_result'
    WRITE_RESULT = 'write_result'
    NOTIFY_STARTED = 'notify_started'
    NOTIFY_STOPPED = 'notify_stopped'
    NOTIFICATION = 'notification'
    ERROR = 'error'


# --- Request payloads ---


@dataclass(frozen=True)
class ScanReq:
    timeout: int = 5


@dataclass(frozen=True)
class ConnectReq:
    address: str = ''


@dataclass(frozen=True)
class HandleReq:
    handle: str = ''


@dataclass(frozen=True)
class ReadReq:
    handle: str = ''
    uuid: str = ''


@dataclass(frozen=True)
class WriteReq:
    handle: str = ''
    uuid: str = ''
    data: str = ''  # base64


@dataclass(frozen=True)
class NotifyStartReq:
    handle: str = ''
    uuid: str = ''
    duration: int = 0


@dataclass(frozen=True)
class NotifyStopReq:
    handle: str = ''
    uuid: str = ''


# --- Response payloads ---


@dataclass(frozen=True)
class ScanDevice:
    address: str
    name: str
    rssi: int


@dataclass(frozen=True)
class ScanResult:
    devices: list[ScanDevice]


@dataclass(frozen=True)
class ConnectedResult:
    handle: str
    mtu: int


@dataclass(frozen=True)
class Characteristic:
    uuid: str
    properties: list[str]


@dataclass(frozen=True)
class Service:
    uuid: str
    characteristics: list[Characteristic]


@dataclass(frozen=True)
class ServicesResult:
    services: list[Service]


@dataclass(frozen=True)
class ReadResult:
    data: str  # base64


@dataclass(frozen=True)
class NotificationData:
    handle: str
    uuid: str
    data: str  # base64


@dataclass(frozen=True)
class ErrorData:
    error: str


# --- Wire envelope ---


@dataclass
class Envelope:
    type: str
    id: str = ''
    data: Any = field(default_factory=dict)


def encode_envelope(msg_type: MsgType, msg_id: str, payload: Any) -> str:
    data = asdict(payload) if hasattr(payload, '__dataclass_fields__') else payload
    return json.dumps({'type': msg_type.value, 'id': msg_id, 'data': data})


def decode_envelope(raw: str) -> Envelope:
    obj = json.loads(raw)
    return Envelope(type=obj.get('type', ''), id=obj.get('id', ''), data=obj.get('data', {}))


# --- Request parsers ---

REQUEST_PARSERS: dict[str, type] = {
    MsgType.SCAN.value: ScanReq,
    MsgType.CONNECT.value: ConnectReq,
    MsgType.DISCONNECT.value: HandleReq,
    MsgType.SERVICES.value: HandleReq,
    MsgType.READ.value: ReadReq,
    MsgType.WRITE.value: WriteReq,
    MsgType.NOTIFY_START.value: NotifyStartReq,
    MsgType.NOTIFY_STOP.value: NotifyStopReq,
    MsgType.PAIR.value: HandleReq,
}


def parse_request(msg_type: str, data: dict) -> Any:
    cls = REQUEST_PARSERS.get(msg_type)
    if cls is None:
        return data
    known = {f.name for f in cls.__dataclass_fields__.values()}
    filtered = {k: v for k, v in data.items() if k in known}
    return cls(**filtered)


# --- Bridge ---


class BLEBridge:
    def __init__(self, loop: asyncio.AbstractEventLoop) -> None:
        self.loop = loop
        self.connections: dict[str, BleakClient] = {}
        self.active_notifs: dict[str, bool] = {}
        self.ws: Any = None

    async def handle_ws(self, ws: Any) -> None:
        self.ws = ws
        logger.info('Client connected')
        try:
            async for raw in ws:
                try:
                    env = decode_envelope(raw)
                except json.JSONDecodeError:
                    continue
                try:
                    req = parse_request(env.type, env.data)
                    await self.dispatch(ws, env.type, env.id, req)
                except Exception as e:
                    logger.exception('Handler error for %s', env.type)
                    await self.send_error(ws, env.id, str(e))
        except websockets.ConnectionClosed:
            pass
        finally:
            logger.info('Client disconnected')
            await self.cleanup()
            self.ws = None

    async def dispatch(self, ws: Any, msg_type: str, msg_id: str, req: Any) -> None:
        handlers: dict[str, Callable] = {
            MsgType.SCAN.value: self.handle_scan,
            MsgType.CONNECT.value: self.handle_connect,
            MsgType.DISCONNECT.value: self.handle_disconnect,
            MsgType.SERVICES.value: self.handle_services,
            MsgType.READ.value: self.handle_read,
            MsgType.WRITE.value: self.handle_write,
            MsgType.NOTIFY_START.value: self.handle_notify_start,
            MsgType.NOTIFY_STOP.value: self.handle_notify_stop,
            MsgType.PAIR.value: self.handle_pair,
        }
        handler = handlers.get(msg_type)
        if handler:
            await handler(ws, msg_id, req)
        else:
            await self.send_error(ws, msg_id, f'unknown message type: {msg_type}')

    # --- Handlers ---

    async def handle_scan(self, ws: Any, msg_id: str, req: ScanReq) -> None:
        discovered = await BleakScanner.discover(timeout=req.timeout, return_adv=True)
        result: list[ScanDevice] = []
        for addr, (device, adv_data) in discovered.items():
            name = adv_data.local_name or device.name or ''
            rssi = adv_data.rssi if adv_data.rssi is not None else -127
            result.append(ScanDevice(address=device.address, name=name, rssi=rssi))
        await self.send_response(ws, MsgType.SCAN_RESULT, msg_id, ScanResult(devices=result))

    async def handle_connect(self, ws: Any, msg_id: str, req: ConnectReq) -> None:
        if not req.address:
            await self.send_error(ws, msg_id, 'missing address')
            return
        client = BleakClient(req.address)
        await client.connect()
        handle = str(_uuid.uuid4())[:8]
        self.connections[handle] = client
        mtu: int = getattr(client, 'mtu_size', 247)
        await self.send_response(ws, MsgType.CONNECTED, msg_id, ConnectedResult(handle=handle, mtu=mtu))

    async def handle_disconnect(self, ws: Any, msg_id: str, req: HandleReq) -> None:
        client = self.connections.pop(req.handle, None)
        if client:
            to_stop = [k for k in self.active_notifs if k.startswith(req.handle + ':')]
            for key in to_stop:
                self.active_notifs.pop(key, None)
            try:
                await client.disconnect()
            except Exception:
                pass
        await self.send_response(ws, MsgType.DISCONNECTED, msg_id, {})

    async def handle_services(self, ws: Any, msg_id: str, req: HandleReq) -> None:
        client = self.connections.get(req.handle)
        if not client:
            await self.send_error(ws, msg_id, f'no connection: {req.handle}')
            return
        services: list[Service] = []
        for svc in client.services:
            chars = [
                Characteristic(uuid=str(c.uuid), properties=[str(p) for p in c.properties]) for c in svc.characteristics
            ]
            services.append(Service(uuid=str(svc.uuid), characteristics=chars))
        await self.send_response(ws, MsgType.SERVICES_RESULT, msg_id, ServicesResult(services=services))

    async def handle_read(self, ws: Any, msg_id: str, req: ReadReq) -> None:
        client = self.connections.get(req.handle)
        if not client:
            await self.send_error(ws, msg_id, f'no connection: {req.handle}')
            return
        raw = await client.read_gatt_char(req.uuid)
        await self.send_response(ws, MsgType.READ_RESULT, msg_id, ReadResult(data=base64.b64encode(raw).decode()))

    async def handle_write(self, ws: Any, msg_id: str, req: WriteReq) -> None:
        client = self.connections.get(req.handle)
        if not client:
            await self.send_error(ws, msg_id, f'no connection: {req.handle}')
            return
        raw = base64.b64decode(req.data)
        await client.write_gatt_char(req.uuid, raw)
        await self.send_response(ws, MsgType.WRITE_RESULT, msg_id, {})

    async def handle_notify_start(self, ws: Any, msg_id: str, req: NotifyStartReq) -> None:
        client = self.connections.get(req.handle)
        if not client:
            await self.send_error(ws, msg_id, f'no connection: {req.handle}')
            return

        key = f'{req.handle}:{req.uuid}'
        self.active_notifs[key] = True
        captured_ws = ws
        captured_handle = req.handle
        captured_uuid = req.uuid

        captured_loop = self.loop

        def on_notify(_: Any, raw_data: bytes) -> None:
            notif = NotificationData(
                handle=captured_handle,
                uuid=captured_uuid,
                data=base64.b64encode(raw_data).decode(),
            )
            msg = encode_envelope(MsgType.NOTIFICATION, '', notif)
            try:
                captured_loop.call_soon_threadsafe(asyncio.ensure_future, captured_ws.send(msg))
            except Exception:
                pass

        await client.start_notify(req.uuid, on_notify)
        await self.send_response(ws, MsgType.NOTIFY_STARTED, msg_id, {})

    async def handle_notify_stop(self, ws: Any, msg_id: str, req: NotifyStopReq) -> None:
        key = f'{req.handle}:{req.uuid}'
        self.active_notifs.pop(key, None)
        client = self.connections.get(req.handle)
        if client:
            try:
                await client.stop_notify(req.uuid)
            except Exception:
                pass
        await self.send_response(ws, MsgType.NOTIFY_STOPPED, msg_id, {})

    async def handle_pair(self, ws: Any, msg_id: str, req: HandleReq) -> None:
        client = self.connections.get(req.handle)
        if not client:
            await self.send_error(ws, msg_id, f'no connection: {req.handle}')
            return
        await client.pair()
        await self.send_response(ws, MsgType.WRITE_RESULT, msg_id, {})

    # --- Wire helpers ---

    async def send_response(self, ws: Any, msg_type: MsgType, msg_id: str, payload: Any) -> None:
        await ws.send(encode_envelope(msg_type, msg_id, payload))

    async def send_error(self, ws: Any, msg_id: str, error: str) -> None:
        await ws.send(encode_envelope(MsgType.ERROR, msg_id, ErrorData(error=error)))

    async def cleanup(self) -> None:
        self.active_notifs.clear()
        for _, client in list(self.connections.items()):
            try:
                await client.disconnect()
            except Exception:
                pass
        self.connections.clear()


async def main() -> None:
    parser = argparse.ArgumentParser(description='BLE WebSocket bridge using bleak')
    parser.add_argument('--port', type=int, default=8586)
    args = parser.parse_args()

    bridge = BLEBridge(asyncio.get_running_loop())

    async with websockets.serve(bridge.handle_ws, '127.0.0.1', args.port, reuse_address=True):
        print(f'BLE bridge listening on ws://127.0.0.1:{args.port}/ws', flush=True)
        await asyncio.Future()


if __name__ == '__main__':
    logging.basicConfig(level=logging.INFO, format='%(asctime)s %(name)s %(message)s')
    asyncio.run(main())
