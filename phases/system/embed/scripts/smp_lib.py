"""SMP (Simple Management Protocol) library for nRF5340 OTA testing over BLE.

Usage:
    from smp_lib import SMPClient
    async with SMPClient("Omi") as client:
        images = await client.image_list()
        await client.image_upload("/path/to/dfu_application.zip")
        await client.image_test(slot1_hash)
        await client.reset()
"""

import asyncio
import hashlib
import struct
import time
import zipfile
from dataclasses import dataclass

import cbor2
from ble_compat import BleakClient, BleakScanner

SMP_CHAR = "da2e7828-fbce-4e01-ae9e-261174997c48"

# SMP opcodes
OP_READ = 0
OP_WRITE = 2

# SMP groups
GRP_OS = 0
GRP_IMG = 1

# SMP command IDs
CMD_OS_RESET = 5
CMD_IMG_STATE = 0
CMD_IMG_UPLOAD = 1
CMD_IMG_ERASE = 5


@dataclass
class SlotInfo:
    slot: int
    hash: bytes
    version: str
    bootable: bool
    pending: bool
    confirmed: bool
    active: bool

    @property
    def hash_hex(self) -> str:
        return self.hash.hex()[:16]


@dataclass
class UploadResult:
    success: bool
    bytes_sent: int
    elapsed_secs: float
    speed_kbps: float
    error: str | None = None


@dataclass
class OTAResult:
    success: bool
    base_hash: str
    new_hash: str | None
    upload: UploadResult | None = None
    error: str | None = None


def smp_header(op: int, group: int, cmd_id: int, payload: bytes, seq: int = 0) -> bytes:
    return struct.pack(">BBHHBB", op, 0, len(payload), group, seq, cmd_id) + payload


class SMPClient:
    def __init__(self, device_name: str = "Omi", scan_timeout: float = 30.0):
        self.device_name = device_name
        self.scan_timeout = scan_timeout
        self._client: BleakClient | None = None
        self._response = bytearray()
        self._event = asyncio.Event()

    async def __aenter__(self):
        await self.connect()
        return self

    async def __aexit__(self, *exc):
        if self._client and self._client.is_connected:
            try:
                await self._client.disconnect()
            except Exception:
                pass

    def _notification_handler(self, _sender, data):
        self._response = bytearray(data)
        self._event.set()

    async def connect(self, timeout: float = 30.0):
        dev = await BleakScanner.find_device_by_name(self.device_name, timeout=self.scan_timeout)
        if not dev:
            raise ConnectionError(f"Device '{self.device_name}' not found in {self.scan_timeout}s scan")
        self._client = BleakClient(dev, timeout=timeout)
        await self._client.connect()
        await self._client.start_notify(SMP_CHAR, self._notification_handler)

    async def _send_recv(self, op: int, group: int, cmd_id: int, payload: dict, timeout: float = 15.0) -> dict:
        encoded = cbor2.dumps(payload)
        pkt = smp_header(op, group, cmd_id, encoded)
        self._event.clear()
        self._response = bytearray()
        await self._client.write_gatt_char(SMP_CHAR, pkt, response=False)
        await asyncio.wait_for(self._event.wait(), timeout=timeout)
        return cbor2.loads(self._response[8:])

    async def image_list(self) -> list[SlotInfo]:
        resp = await self._send_recv(OP_READ, GRP_IMG, CMD_IMG_STATE, {})
        slots = []
        for img in resp.get("images", []):
            slots.append(SlotInfo(
                slot=img["slot"],
                hash=img.get("hash", b""),
                version=img.get("version", "?"),
                bootable=img.get("bootable", False),
                pending=img.get("pending", False),
                confirmed=img.get("confirmed", False),
                active=img.get("active", False),
            ))
        return slots

    async def image_upload(self, dfu_path: str, chunk_size: int = 400,
                           progress_cb=None) -> UploadResult:
        with zipfile.ZipFile(dfu_path) as z:
            img = None
            for name in z.namelist():
                if name.endswith(".bin"):
                    img = z.read(name)
                    break
            if img is None:
                return UploadResult(False, 0, 0, 0, "No .bin file in DFU zip")

        sha = hashlib.sha256(img).digest()
        total = len(img)
        off = 0
        start = time.time()

        while off < total:
            chunk = img[off : off + chunk_size]
            payload = {"off": off, "data": chunk}
            if off == 0:
                payload.update({"len": total, "sha": sha, "image": 0})

            resp = await self._send_recv(OP_WRITE, GRP_IMG, CMD_IMG_UPLOAD, payload)

            if "rc" in resp and resp["rc"] != 0:
                return UploadResult(False, off, time.time() - start, 0,
                                    f"SMP rc={resp['rc']} at offset {off}/{total}")

            off = resp.get("off", off + len(chunk))
            if progress_cb:
                progress_cb(off, total)

        elapsed = time.time() - start
        speed = total / elapsed / 1024 if elapsed > 0 else 0
        return UploadResult(True, total, elapsed, speed)

    async def image_test(self, img_hash: bytes) -> dict:
        return await self._send_recv(OP_WRITE, GRP_IMG, CMD_IMG_STATE,
                                     {"hash": img_hash, "confirm": False})

    async def image_confirm(self, img_hash: bytes) -> dict:
        return await self._send_recv(OP_WRITE, GRP_IMG, CMD_IMG_STATE,
                                     {"hash": img_hash, "confirm": True})

    async def image_erase(self) -> dict:
        return await self._send_recv(OP_WRITE, GRP_IMG, CMD_IMG_ERASE, {}, timeout=30.0)

    async def reset(self) -> None:
        encoded = cbor2.dumps({})
        pkt = smp_header(OP_WRITE, GRP_OS, CMD_OS_RESET, encoded)
        await self._client.write_gatt_char(SMP_CHAR, pkt, response=False)

    @property
    def mtu(self) -> int:
        return self._client.mtu_size if self._client else 0


async def ota_full_cycle(dfu_path: str, device_name: str = "Omi",
                         reboot_wait: float = 30.0) -> OTAResult:
    """Run a complete OTA cycle: check base → upload → mark pending → reset → verify."""
    async with SMPClient(device_name) as client:
        slots = await client.image_list()
        base_hash = next((s.hash_hex for s in slots if s.slot == 0), None)
        if not base_hash:
            return OTAResult(False, "", None, error="No slot 0 image")

        upload = await client.image_upload(dfu_path,
                                           progress_cb=lambda off, tot: None)
        if not upload.success:
            return OTAResult(False, base_hash, None, upload=upload, error=upload.error)

        slots = await client.image_list()
        slot1 = next((s for s in slots if s.slot == 1), None)
        if not slot1:
            return OTAResult(False, base_hash, None, upload=upload,
                             error="Slot 1 empty after upload")

        await client.image_test(slot1.hash)
        await client.reset()
        await asyncio.sleep(reboot_wait)

    async with SMPClient(device_name, scan_timeout=45.0) as client:
        slots = await client.image_list()
        new_hash = next((s.hash_hex for s in slots if s.slot == 0), None)

        success = new_hash is not None and new_hash != base_hash
        return OTAResult(
            success=success,
            base_hash=base_hash,
            new_hash=new_hash,
            upload=upload,
            error=None if success else f"Hash unchanged: {base_hash}",
        )
