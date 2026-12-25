import io
import random
import struct
import tempfile
import zlib
from pathlib import Path
from typing import Any

import av.container
from av.video.frame import VideoFrame
from PIL import Image
from pillow_heif import register_heif_opener  # type: ignore[import-untyped]

register_heif_opener()

SAVE: dict[str, tuple[str, dict[str, Any]]] = {
    "png": ("PNG", {}),
    "jpg": ("JPEG", {"quality": 90}),
    "gif": ("GIF", {}),
    "bmp": ("BMP", {}),
    "webp": ("WEBP", {"quality": 80}),
    "tif": ("TIFF", {"compression": "tiff_adobe_deflate"}),
    "avif": ("AVIF", {"quality": 60}),
    "heic": ("HEIF", {"quality": 60}),
}


def picture(w: int, h: int) -> Image.Image:
    im = Image.new("RGB", (w, h))
    im.putdata(
        [((x * 7) % 256, (y * 11) % 256, ((x + y) * 5) % 256) for y in range(h) for x in range(w)]
    )
    return im


def image(ext: str, w: int, h: int) -> bytes:
    fmt, opts = SAVE[ext]
    out = io.BytesIO()
    picture(w, h).save(out, format=fmt, **opts)
    return out.getvalue()


def clip(ext: str, seconds: int, fps: int, w: int, h: int, faststart: bool = False) -> bytes:
    options = {"movflags": "faststart"} if faststart else {}
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / f"clip.{ext}"
        with av.container.open(str(path), mode="w", options=options) as c:
            s: Any = c.add_stream("mjpeg" if ext == "avi" else "mpeg4", rate=fps)
            s.width, s.height, s.pix_fmt = w, h, "yuvj420p" if ext == "avi" else "yuv420p"
            base = picture(w, h)
            for n in range(seconds * fps):
                for packet in s.encode(VideoFrame.from_image(base.rotate(n % 360))):
                    c.mux(packet)
            for packet in s.encode():
                c.mux(packet)
        return path.read_bytes()


def noise(n: int, seed: int = 7) -> bytes:
    rng = random.Random(seed)
    return bytes(rng.randrange(256) for _ in range(n))


def header_end(ext: str, data: bytes) -> int:
    if ext == "png":
        return data.index(b"IDAT") - 4
    if ext == "jpg":
        at = data.index(b"\xff\xda")
        return at + 2 + int(struct.unpack(">H", data[at + 2 : at + 4])[0])
    if ext == "gif":
        return 13
    if ext in ("bmp", "tif"):
        return 54 if ext == "bmp" else 8
    if ext == "webp":
        return 30
    if ext in ("avif", "heic", "mp4", "mov"):
        return data.index(b"mdat") + 4
    return data.index(b"movi") - 8


def random_body(ext: str, data: bytes) -> bytes:
    if ext == "png":
        at = data.index(b"IDAT") - 4
        n = struct.unpack(">I", data[at : at + 4])[0]
        body = noise(n)
        idat = struct.pack(">I", n) + b"IDAT" + body + struct.pack(">I", zlib.crc32(b"IDAT" + body))
        return data[:at] + idat + data[at + 12 + n :]
    if ext == "jpg":
        start = header_end(ext, data)
        return data[:start] + noise(len(data) - start - 2) + data[-2:]
    if ext in ("mp4", "mov", "avif", "heic"):
        at = data.index(b"mdat") - 4
        n = struct.unpack(">I", data[at : at + 4])[0]
        return data[: at + 8] + noise(n - 8) + data[at + n :]
    if ext == "avi":
        out = bytearray(data)
        at = out.index(b"movi") + 4
        while (at := out.find(b"00dc", at)) >= 0:
            n = struct.unpack("<I", out[at + 4 : at + 8])[0]
            out[at + 8 : at + 8 + n] = noise(n, at)
            at += 8 + n
        return bytes(out)
    if ext == "tif":
        return tiff_noise(data)
    return gif_noise(data)


def tiff_noise(data: bytes) -> bytes:
    with Image.open(io.BytesIO(data)) as im:
        offsets, counts = im.tag_v2[273], im.tag_v2[279]
    out = bytearray(data)
    for at, n in zip(offsets, counts, strict=True):
        out[at : at + n] = noise(n, at)
    return bytes(out)


def gif_noise(data: bytes) -> bytes:
    out = bytearray(data)
    flags = out[10]
    at = 13 + ((3 << ((flags & 7) + 1)) if flags & 0x80 else 0)
    while out[at] == 0x21:
        at += 2
        while out[at]:
            at += 1 + out[at]
        at += 1
    local = out[at + 9]
    at += 10 + ((3 << ((local & 7) + 1)) if local & 0x80 else 0) + 1
    while out[at]:
        n = out[at]
        out[at + 1 : at + 1 + n] = noise(n, at)
        at += 1 + n
    return bytes(out)
