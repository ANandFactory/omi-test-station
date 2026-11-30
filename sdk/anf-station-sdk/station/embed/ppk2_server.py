#!/usr/bin/env python3
"""PPK2 WebSocket server — persistent power source + raw sample capture.

Single process holds the PPK2 serial connection. Clients connect via WebSocket
to control power and capture raw samples. Board stays powered regardless of
client connect/disconnect. All processing happens client-side.

Usage:
    python3 ppk2_server.py --port 8587 --serial /dev/cu.usbmodemFAC414B4A86C2

Dependencies:
    pip install ppk2-api websockets pyserial
"""

from __future__ import annotations

import argparse
import asyncio
import json
import logging
import sys
import threading
import time
from typing import Any

import websockets

logger = logging.getLogger('ppk2_server')


class PPK2Server:
    def __init__(self, serial_port: str) -> None:
        self.serial_port = serial_port
        self.ppk = None
        self.initialized = False
        self.voltage_mv = 0
        self.measuring = False
        self._poll_thread: threading.Thread | None = None

        self.samples: list[float] = []
        self.flags: list[dict] = []
        self.start_time: float = 0.0
        self.stop_time: float = 0.0

    def init_ppk2(self, voltage_mv: int, load_calibration: bool = True) -> dict:
        if self.ppk is not None:
            return {'status': 'already initialized'}

        from ppk2_api.ppk2_api import PPK2_API, PPK2_Command
        self.ppk = PPK2_API(self.serial_port)

        cal_status = 'skipped'
        if load_calibration:
            self.ppk.ser.write(bytes([PPK2_Command.AVERAGE_STOP]))
            time.sleep(1)
            while self.ppk.ser.in_waiting:
                self.ppk.ser.read(self.ppk.ser.in_waiting)
            time.sleep(0.5)

            self.ppk.ser.write(bytes([PPK2_Command.GET_META_DATA]))
            time.sleep(2)
            data = b''
            for _ in range(20):
                chunk = self.ppk.ser.read(self.ppk.ser.in_waiting)
                if chunk:
                    data += chunk
                if data and b'END' in data:
                    break
                time.sleep(0.2)

            if b'END' in data:
                self.ppk._parse_metadata(data.decode('utf-8', errors='replace'))
                cal_status = 'loaded'
                logger.info('Calibration loaded from device')
            else:
                cal_status = 'failed'
                logger.error('CALIBRATION NOT LOADED — using defaults')

        self.ppk.use_source_meter()
        self.ppk.set_source_voltage(voltage_mv)
        self.ppk.toggle_DUT_power('ON')
        self.voltage_mv = voltage_mv
        self.initialized = True

        modifiers = {
            'R': self.ppk.modifiers.get('R'),
            'GS': self.ppk.modifiers.get('GS'),
            'GI': self.ppk.modifiers.get('GI'),
            'O': self.ppk.modifiers.get('O'),
        }

        logger.info('PPK2 init: %d mV, cal=%s', voltage_mv, cal_status)
        return {'status': 'ok', 'calibration': cal_status, 'modifiers': modifiers}

    def _poll_loop(self) -> None:
        """Read PPK2 as fast as possible to prevent serial buffer overflow."""
        while self.measuring:
            data = self.ppk.get_data()
            if data:
                samples, _ = self.ppk.get_samples(data)
                if samples:
                    self.samples.extend(samples)
            else:
                time.sleep(0.0001)

    def start(self) -> dict:
        if not self.ppk:
            return {'status': 'error', 'error': 'not initialized'}
        if self.measuring:
            return {'status': 'error', 'error': 'already measuring'}

        self.samples = []
        self.flags = []
        self.start_time = time.time()
        self.stop_time = 0.0
        self.measuring = True
        self.ppk.start_measuring()

        self._poll_thread = threading.Thread(target=self._poll_loop, daemon=True)
        self._poll_thread.start()
        return {'status': 'ok'}

    def flag(self, name: str) -> dict:
        if not self.measuring:
            return {'status': 'error', 'error': 'not measuring'}
        t = time.time()
        idx = len(self.samples)
        self.flags.append({'name': name, 'time': t, 'sample_index': idx})
        logger.info('Flag "%s" at sample %d', name, idx)
        return {'status': 'ok', 'sample_index': idx}

    def stop(self) -> dict:
        if not self.measuring:
            return {'status': 'error', 'error': 'not measuring'}
        self.measuring = False
        if self._poll_thread:
            self._poll_thread.join(timeout=2)
            self._poll_thread = None
        self.ppk.stop_measuring()
        self.stop_time = time.time()
        n = len(self.samples)
        dur = self.stop_time - self.start_time
        logger.info('Stopped: %d samples in %.1fs (%.0f/s)', n, dur, n / dur if dur > 0 else 0)
        return {'status': 'ok', 'samples': n, 'duration_s': round(dur, 3)}

    def dump(self, path: str | None = None) -> dict:
        """Write raw samples + flags to JSON file. Returns path."""
        if not self.samples:
            return {'status': 'error', 'error': 'no data'}
        if path is None:
            path = f'/tmp/ppk2_capture_{int(self.start_time)}.json'

        dur = (self.stop_time or time.time()) - self.start_time
        data = {
            'samples': self.samples,
            'flags': self.flags,
            'start_time': self.start_time,
            'stop_time': self.stop_time,
            'duration_s': round(dur, 3),
            'sample_count': len(self.samples),
            'sample_rate': round(len(self.samples) / dur) if dur > 0 else 0,
            'voltage_mv': self.voltage_mv,
        }

        with open(path, 'w') as f:
            json.dump(data, f)

        logger.info('Dumped %d samples to %s', len(self.samples), path)
        return {'status': 'ok', 'path': path, 'samples': len(self.samples)}

    def status(self) -> dict:
        return {
            'status': 'ok',
            'initialized': self.initialized,
            'voltage_mv': self.voltage_mv,
            'measuring': self.measuring,
            'samples': len(self.samples),
            'flags': len(self.flags),
        }

    async def handle_ws(self, ws: Any) -> None:
        logger.info('Client connected')
        try:
            async for raw in ws:
                try:
                    cmd = json.loads(raw)
                except json.JSONDecodeError as e:
                    await ws.send(json.dumps({'status': 'error', 'error': str(e)}))
                    continue

                action = cmd.get('cmd', '')
                try:
                    if action == 'init':
                        r = self.init_ppk2(cmd.get('mv', 3300), cmd.get('calibrate', True))
                    elif action == 'start':
                        r = self.start()
                    elif action == 'flag':
                        r = self.flag(cmd.get('name', 'unnamed'))
                    elif action == 'stop':
                        r = self.stop()
                    elif action == 'dump':
                        r = self.dump(cmd.get('path'))
                    elif action == 'set_voltage':
                        self.ppk.set_source_voltage(cmd.get('mv', 3300))
                        self.voltage_mv = cmd.get('mv', 3300)
                        r = {'status': 'ok'}
                    elif action == 'power_on':
                        self.ppk.toggle_DUT_power('ON')
                        r = {'status': 'ok'}
                    elif action == 'power_off':
                        self.ppk.toggle_DUT_power('OFF')
                        r = {'status': 'ok'}
                    elif action == 'status':
                        r = self.status()
                    else:
                        r = {'status': 'error', 'error': f'unknown: {action}'}
                    await ws.send(json.dumps(r))
                except Exception as e:
                    logger.exception('Error: %s', action)
                    await ws.send(json.dumps({'status': 'error', 'error': str(e)}))
        except websockets.ConnectionClosed:
            pass
        finally:
            logger.info('Client disconnected — PPK2 stays powered')


async def main() -> None:
    parser = argparse.ArgumentParser(description='PPK2 WebSocket server')
    parser.add_argument('--port', type=int, default=8587)
    parser.add_argument('--serial', type=str, required=True)
    parser.add_argument('--voltage', type=int, default=0)
    parser.add_argument('--no-calibrate', action='store_true')
    args = parser.parse_args()

    server = PPK2Server(args.serial)
    if args.voltage > 0:
        r = server.init_ppk2(args.voltage, not args.no_calibrate)
        print(f'PPK2: {args.voltage} mV, cal={r["calibration"]}', flush=True)

    async with websockets.serve(server.handle_ws, '127.0.0.1', args.port, ping_interval=None):
        print(f'ws://127.0.0.1:{args.port} ready', flush=True)
        await asyncio.Future()


if __name__ == '__main__':
    logging.basicConfig(level=logging.INFO, format='%(asctime)s %(name)s %(message)s')
    asyncio.run(main())
