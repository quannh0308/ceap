import io
import re
import struct
import warnings
import zlib
from collections.abc import Callable, Iterator
from typing import Any, Protocol

FRAMES_SAMPLED = 64
FIRST_FRAMES = 8
SPREAD = (0.25, 0.5, 0.75)
BLOCK = 1 << 20
MAX_IFDS = 64
STRICT_SECOND = ("jpeg",)


class Reader(Protocol):
    size: int

    def read(self, start: int, length: int) -> bytes: ...


def png(data: bytes) -> str | None:
    at, seen, packed = 8, [], bytearray()
    while at + 12 <= len(data):
        length, kind = struct.unpack(">I4s", data[at : at + 8])
        end = at + 12 + length
        if end > len(data):
            return f"its {kind.decode('latin-1')} chunk runs past the end of the file"
        body = data[at + 8 : at + 8 + length]
        if zlib.crc32(kind + body) != struct.unpack(">I", data[end - 4 : end])[0]:
            return f"its {kind.decode('latin-1')} chunk fails its checksum"
        seen.append(kind)
        if kind == b"IDAT":
            packed += body
        at = end
        if kind == b"IEND":
            break
    if not seen or seen[0] != b"IHDR" or seen[-1] != b"IEND" or b"IDAT" not in seen:
        return "it does not hold a header, image data and an end chunk"
    return png_pixels(data, bytes(packed))


def png_pixels(data: bytes, packed: bytes) -> str | None:
    w, h, depth, colour, _, _, interlace = struct.unpack(">IIBBBBB", data[16:29])
    channels = {0: 1, 2: 3, 3: 1, 4: 2, 6: 4}.get(colour, 0)
    try:
        raw = zlib.decompress(packed)
    except zlib.error:
        return "its image data does not decompress"
    want = h * (1 + (w * channels * depth + 7) // 8)
    if not interlace and len(raw) != want:
        return f"its image data holds {len(raw)} bytes, not the {want} its size needs"
    return None


def jpeg(data: bytes) -> str | None:
    at, scan = 2, False
    while at + 4 <= len(data) and not scan:
        if data[at] != 0xFF:
            return "its segments are broken"
        marker = data[at + 1]
        if marker in (0xD8, 0x01) or 0xD0 <= marker <= 0xD7:
            at += 2
            continue
        length = struct.unpack(">H", data[at + 2 : at + 4])[0]
        if at + 2 + length > len(data):
            return "a segment runs past the end of the file"
        scan = marker == 0xDA
        at += 2 + length
    if not scan:
        return "it has no image data"
    if data[-2:] != b"\xff\xd9" or len(data) - at < 2:
        return "its image data does not reach the end marker"
    if len(data) - at == 2:
        return "it has no image data between its header and its end marker"
    return None


def gif(data: bytes) -> str | None:
    at = 13 + ((3 << ((data[10] & 7) + 1)) if data[10] & 0x80 else 0)
    images = 0
    while at < len(data):
        block = data[at]
        if block == 0x3B:
            return None if images else "it holds no image"
        if block == 0x21:
            at = sub_blocks(data, at + 2)
        elif block == 0x2C:
            flags = data[at + 9] if at + 9 < len(data) else 0
            at += 10 + ((3 << ((flags & 7) + 1)) if flags & 0x80 else 0) + 1
            at, images = sub_blocks(data, at), images + 1
        else:
            return "a block of unknown type sits in it"
        if at < 0:
            return "a block runs past the end of the file"
    return "it has no trailer"


def sub_blocks(data: bytes, at: int) -> int:
    while at < len(data):
        size = data[at]
        at += 1 + size
        if size == 0:
            return at if at <= len(data) else -1
    return -1


def bmp(data: bytes) -> str | None:
    size, offset = struct.unpack("<I4xI", data[2:14])
    w, h, _, bits, compression = struct.unpack("<iiHHI", data[18:34])
    if size != len(data):
        return f"its header says {size} bytes, the file holds {len(data)}"
    need = offset + ((abs(w) * bits + 31) // 32) * 4 * abs(h)
    if compression == 0 and need > len(data):
        return f"its pixels need {need} bytes, the file holds {len(data)}"
    return None


def riff(data: bytes) -> str | None:
    size = struct.unpack("<I", data[4:8])[0] + 8
    if size != len(data):
        return f"its header says {size} bytes, the file holds {len(data)}"
    at = 12
    while at + 8 <= len(data):
        length = struct.unpack("<I", data[at + 4 : at + 8])[0]
        at += 8 + length + (length & 1)
    return None if at == len(data) else "a chunk runs past the end of the file"


def tiff(data: bytes) -> str | None:
    order = "<" if data[:2] == b"II" else ">"
    at, seen, strips = struct.unpack(order + "I", data[4:8])[0], 0, False
    while at:
        seen += 1
        if seen > MAX_IFDS or at + 2 > len(data):
            return "an image directory lies outside the file"
        count = struct.unpack(order + "H", data[at : at + 2])[0]
        end = at + 2 + 12 * count + 4
        if end > len(data):
            return "an image directory runs past the end of the file"
        tags = tiff_tags(data, order, at, count)
        if isinstance(tags, str):
            return tags
        offsets = tags.get(273, tags.get(324, []))
        counts = tags.get(279, tags.get(325, []))
        if offsets and len(offsets) == len(counts):
            strips = True
            if any(o + c > len(data) for o, c in zip(offsets, counts, strict=True)):
                return "an image strip runs past the end of the file"
        at = struct.unpack(order + "I", data[end - 4 : end])[0]
    return None if strips else "it names no image strips"


TIFF_WIDTH = {1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8, 16: 8}


def tiff_tags(data: bytes, order: str, at: int, count: int) -> dict[int, list[int]] | str:
    tags: dict[int, list[int]] = {}
    for k in range(count):
        entry = data[at + 2 + 12 * k : at + 14 + 12 * k]
        tag, kind, n, value = struct.unpack(order + "HHI4s", entry)
        size = TIFF_WIDTH.get(kind, 1) * n
        raw = value
        if size > 4:
            where = struct.unpack(order + "I", value)[0]
            if where + size > len(data):
                return "a tag's values lie past the end of the file"
            raw = data[where : where + size]
        if tag in (273, 279, 324, 325) and kind in (3, 4):
            fmt = order + ("H" if kind == 3 else "I") * n
            tags[tag] = list(struct.unpack(fmt, raw[:size]))
    return tags


class Whole:
    def __init__(self, data: bytes) -> None:
        self.data, self.size = data, len(data)

    def read(self, start: int, length: int) -> bytes:
        return self.data[start : start + length]


def iso_image(data: bytes) -> str | None:
    found = top_boxes(Whole(data))
    if isinstance(found, str):
        return found
    return None if any(k == "mdat" for k, _, _ in found) else "it holds no image data"


IMAGES: dict[str, Callable[[bytes], str | None]] = {
    "png": png,
    "jpeg": jpeg,
    "gif": gif,
    "bmp": bmp,
    "webp": riff,
    "tiff": tiff,
    "heif": iso_image,
    "avif": iso_image,
}


def top_boxes(r: Reader) -> list[tuple[str, int, int]] | str:
    at, found = 0, []
    while at < r.size:
        head = r.read(at, 16)
        if len(head) < 8:
            return "a box header is cut"
        size, kind = struct.unpack(">I4s", head[:8])
        if size == 1:
            size = struct.unpack(">Q", head[8:16])[0]
        size = r.size - at if size == 0 else size
        if size < 8 or at + size > r.size:
            return f"its {kind.decode('latin-1')} box runs past the end of the file"
        found.append((kind.decode("latin-1"), at, at + size))
        at += size
    return found


def chunk_offsets(
    moov: bytes, boxes: Callable[[bytes, int, int], list[tuple[str, int, int]]]
) -> list[int]:
    out: list[int] = []
    stack = [(0, len(moov))]
    while stack:
        start, end = stack.pop()
        for kind, s, e in boxes(moov, start, end):
            if kind in ("trak", "mdia", "minf", "stbl"):
                stack.append((s, e))
            elif kind in ("stco", "co64"):
                n = struct.unpack(">I", moov[s + 4 : s + 8])[0]
                width = 4 if kind == "stco" else 8
                fmt = ">" + ("I" if width == 4 else "Q") * n
                out += list(struct.unpack(fmt, moov[s + 8 : s + 8 + width * n]))
    return out


def iso_video(
    r: Reader, moov: bytes, boxes: Callable[[bytes, int, int], list[tuple[str, int, int]]]
) -> str | None:
    found = top_boxes(r)
    if isinstance(found, str):
        return found
    data = [(s, e) for kind, s, e in found if kind == "mdat"]
    if not data:
        return "it holds no media data"
    offsets = chunk_offsets(moov, boxes)
    if not offsets:
        return "it names no media chunks"
    step = max(1, len(offsets) // FRAMES_SAMPLED)
    for o in [*offsets[::step], offsets[-1]]:
        if not any(s <= o < e for s, e in data):
            return f"a media chunk at byte {o} lies outside its media data"
    return None


def avi(r: Reader) -> str | None:
    head = r.read(0, 12)
    size = struct.unpack("<I", head[4:8])[0] + 8
    if size != r.size:
        return f"its header says {size} bytes, the file holds {r.size}"
    at = 12
    movi = False
    while at + 12 <= r.size:
        chunk = r.read(at, 12)
        length = struct.unpack("<I", chunk[4:8])[0]
        movi = movi or chunk[:4] == b"LIST" and chunk[8:12] == b"movi" and length > 4
        at += 8 + length + (length & 1)
    if at != r.size:
        return "a chunk runs past the end of the file"
    return None if movi else "it holds no frames"


def plain(e: BaseException) -> str:
    text = str(e).split("; last error log: ")[-1].strip()
    text = re.sub(r"^\[Errno -?\d+\] ", "", text).replace(": '<none>'", "")
    text = re.sub(r" <[^<>]* object at 0x[0-9a-f]+>", "", text)
    return text.replace("[", "").replace("] ", ": ").rstrip("]") or type(e).__name__


def decode_image(data: bytes, fmt: str) -> str | None:
    from PIL import Image, ImageSequence  # noqa: PLC0415 - the decoder loads where objects are probed
    from pillow_heif import register_heif_opener  # type: ignore[import-untyped]  # noqa: PLC0415

    Image.init()
    register_heif_opener()
    try:
        with warnings.catch_warnings():
            warnings.simplefilter("ignore", ImportWarning)
            warnings.filterwarnings("error", category=UserWarning)
            warnings.filterwarnings("error", category=Image.DecompressionBombWarning)
            with Image.open(io.BytesIO(data)) as im:
                for frame in ImageSequence.Iterator(im):
                    frame.load()
    except Exception as e:  # noqa: BLE001 - every decoder error or warning means a broken image
        return f"its image data does not decode ({plain(e)})"
    if fmt in STRICT_SECOND:
        why = decode_video(Whole(data))
        return (
            None
            if why is None
            else why.replace("a frame does not decode", "its image data does not decode")
        )
    return None


class Stream(io.RawIOBase):
    def __init__(self, r: Reader) -> None:
        self.r, self.at, self.blocks = r, 0, dict[int, bytes]()

    def readable(self) -> bool:
        return True

    def seekable(self) -> bool:
        return True

    def tell(self) -> int:
        return self.at

    def seek(self, offset: int, whence: int = io.SEEK_SET) -> int:
        base = {io.SEEK_SET: 0, io.SEEK_CUR: self.at, io.SEEK_END: self.r.size}[whence]
        self.at = max(0, base + offset)
        return self.at

    def block(self, n: int) -> bytes:
        if n not in self.blocks:
            if len(self.blocks) >= 8:
                self.blocks.pop(next(iter(self.blocks)))
            self.blocks[n] = self.r.read(n * BLOCK, BLOCK)
        return self.blocks[n]

    def readinto(self, buffer: Any) -> int:
        if self.at >= self.r.size:
            return 0
        n, off = divmod(self.at, BLOCK)
        got = self.block(n)[off : off + len(buffer)]
        buffer[: len(got)] = got
        self.at += len(got)
        return len(got)


def first_frames(c: Any, s: Any, n: int) -> Iterator[Any]:
    got = 0
    for packet in c.demux(s):
        for frame in packet.decode():
            yield frame
            got += 1
            if got >= n:
                return


def decode_video(r: Reader) -> str | None:
    import av  # noqa: PLC0415 - the decoder loads where objects are probed

    av.logging.set_level(av.logging.PANIC)
    try:
        with av.container.open(Stream(r), mode="r") as c:
            s = c.streams.video[0]
            s.codec_context.options = {"err_detect": "explode"}
            if not list(first_frames(c, s, FIRST_FRAMES)):
                return "no frame of it decodes"
            length = c.duration or 0
            for share in SPREAD if length else ():
                c.seek(int(length * share))
                if not list(first_frames(c, s, 1)):
                    return f"no frame decodes {share:.0%} of the way in"
    except Exception as e:  # noqa: BLE001 - every decoder error means a broken clip
        return f"a frame does not decode ({plain(e)})"
    return None
