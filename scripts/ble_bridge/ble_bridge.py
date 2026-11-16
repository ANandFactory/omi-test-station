#!/usr/bin/env python3
"""Thin BLE HTTP bridge — exposes bleak operations as HTTP endpoints.

Same API contract as the Android companion app, so the Go BLE client
works identically for both platforms.

Usage:
    python3 ble_bridge.py --port 8586
"""
import argparse
import asyncio
import base64
import json
import sys
import threading
import uuid
from http.server import HTTPServer, BaseHTTPRequestHandler
from urllib.parse import urlparse, parse_qs

from bleak import BleakScanner, BleakClient

connections = {}
lock = threading.Lock()


def run_async(coro):
    loop = asyncio.new_event_loop()
    try:
        return loop.run_until_complete(coro)
    finally:
        loop.close()


class BLEHandler(BaseHTTPRequestHandler):
    def log_message(self, format, *args):
        pass

    def _json_response(self, code, data):
        body = json.dumps(data).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _read_body(self):
        length = int(self.headers.get('Content-Length', 0))
        if length == 0:
            return {}
        return json.loads(self.rfile.read(length))

    def _get_connection(self, handle):
        with lock:
            conn = connections.get(handle)
        if conn is None:
            self._json_response(404, {'error': f'no connection with handle {handle}'})
        return conn

    def do_GET(self):
        parsed = urlparse(self.path)
        params = parse_qs(parsed.query)

        if parsed.path == '/health':
            self._json_response(200, {'status': 'ok', 'version': '1.0.0', 'backend': 'bleak'})

        elif parsed.path == '/ble/scan':
            timeout = int(params.get('timeout', ['5'])[0])
            try:
                devices = run_async(BleakScanner.discover(timeout=timeout))
                result = []
                for d in devices:
                    name = d.name or ''
                    if not name and d.metadata and 'local_name' in d.metadata.get('advertisement_data', {}):
                        name = d.metadata['advertisement_data']['local_name']
                    result.append({'address': d.address, 'name': name, 'rssi': d.rssi})
                self._json_response(200, result)
            except Exception as e:
                self._json_response(500, {'error': str(e)})

        elif parsed.path == '/ble/services':
            handle = params.get('handle', [None])[0]
            if not handle:
                self._json_response(400, {'error': 'missing handle parameter'})
                return
            conn = self._get_connection(handle)
            if not conn:
                return
            try:
                services = []
                for svc in conn.services:
                    chars = []
                    for c in svc.characteristics:
                        chars.append({
                            'uuid': str(c.uuid),
                            'properties': [str(p) for p in c.properties],
                            'descriptors': [{'uuid': str(d.uuid)} for d in c.descriptors],
                        })
                    services.append({'uuid': str(svc.uuid), 'characteristics': chars})
                self._json_response(200, services)
            except Exception as e:
                self._json_response(500, {'error': str(e)})
        else:
            self._json_response(404, {'error': 'not found'})

    def do_POST(self):
        parsed = urlparse(self.path)
        body = self._read_body()

        if parsed.path == '/ble/connect':
            address = body.get('address', '')
            if not address:
                self._json_response(400, {'error': 'missing address'})
                return
            try:
                client = BleakClient(address)
                run_async(client.connect())
                handle = str(uuid.uuid4())[:8]
                with lock:
                    connections[handle] = client
                mtu = getattr(client, 'mtu_size', 247)
                self._json_response(200, {'handle': handle, 'mtu': mtu})
            except Exception as e:
                self._json_response(500, {'error': str(e)})

        elif parsed.path == '/ble/disconnect':
            handle = body.get('handle', '')
            conn = self._get_connection(handle)
            if not conn:
                return
            try:
                run_async(conn.disconnect())
            except Exception:
                pass
            with lock:
                connections.pop(handle, None)
            self._json_response(200, {'ok': True})

        elif parsed.path == '/ble/read':
            handle = body.get('handle', '')
            char_uuid = body.get('uuid', '')
            conn = self._get_connection(handle)
            if not conn:
                return
            try:
                data = run_async(conn.read_gatt_char(char_uuid))
                self._json_response(200, {'data': base64.b64encode(data).decode()})
            except Exception as e:
                self._json_response(500, {'error': str(e)})

        elif parsed.path == '/ble/write':
            handle = body.get('handle', '')
            char_uuid = body.get('uuid', '')
            data_b64 = body.get('data', '')
            conn = self._get_connection(handle)
            if not conn:
                return
            try:
                data = base64.b64decode(data_b64)
                run_async(conn.write_gatt_char(char_uuid, data))
                self._json_response(200, {'ok': True})
            except Exception as e:
                self._json_response(500, {'error': str(e)})

        elif parsed.path == '/ble/notify':
            handle = body.get('handle', '')
            char_uuid = body.get('uuid', '')
            duration = body.get('duration', 10)
            conn = self._get_connection(handle)
            if not conn:
                return
            try:
                self.send_response(200)
                self.send_header('Content-Type', 'text/event-stream')
                self.send_header('Cache-Control', 'no-cache')
                self.end_headers()

                collected = []
                stop_event = asyncio.Event()

                def on_notify(_, data):
                    collected.append(data)

                async def stream():
                    await conn.start_notify(char_uuid, on_notify)
                    try:
                        await asyncio.sleep(duration)
                    finally:
                        try:
                            await conn.stop_notify(char_uuid)
                        except Exception:
                            pass

                run_async(stream())

                for frame in collected:
                    encoded = base64.b64encode(frame).decode()
                    line = f"data: {json.dumps({'data': encoded})}\n\n"
                    self.wfile.write(line.encode())
                    self.wfile.flush()

                self.wfile.write(b"data: {\"done\":true}\n\n")
                self.wfile.flush()
            except Exception as e:
                try:
                    self.wfile.write(f"data: {json.dumps({'error': str(e)})}\n\n".encode())
                    self.wfile.flush()
                except Exception:
                    pass

        elif parsed.path == '/ble/pair':
            handle = body.get('handle', '')
            conn = self._get_connection(handle)
            if not conn:
                return
            try:
                run_async(conn.pair())
                self._json_response(200, {'ok': True})
            except Exception as e:
                self._json_response(500, {'error': str(e)})

        else:
            self._json_response(404, {'error': 'not found'})


def main():
    parser = argparse.ArgumentParser(description='BLE HTTP bridge using bleak')
    parser.add_argument('--port', type=int, default=8586)
    args = parser.parse_args()

    server = HTTPServer(('127.0.0.1', args.port), BLEHandler)
    print(f"BLE bridge listening on http://127.0.0.1:{args.port}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        with lock:
            for handle, conn in list(connections.items()):
                try:
                    run_async(conn.disconnect())
                except Exception:
                    pass
            connections.clear()
        server.server_close()


if __name__ == '__main__':
    main()
