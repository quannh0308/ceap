import json
import struct
import zlib
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks.contract import validate_file
from ceap_jobs.ingest import objects
from ceap_jobs.ingest.objects import LoadError, image_size, parse_args, probe
from ceap_jobs.profile import kinds
from ceap_jobs.profile.job import main as profile_main

BUCKET = "owner-media"


def box(kind: bytes, body: bytes) -> bytes:
    return struct.pack(">I", 8 + len(body)) + kind + body


def chunk(kind: bytes, body: bytes) -> bytes:
    return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body))


def png(w: int, h: int) -> bytes:
    ihdr = struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)
    pixels = zlib.compress(b"".join(b"\x00" + bytes(3 * w) for _ in range(h)))
    return (
        b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", pixels) + chunk(b"IEND", b"")
    )


def jpeg(w: int, h: int) -> bytes:
    app = b"\xff\xe1" + struct.pack(">H", 18) + b"Exif\x00\x00" + b"\x00" * 10
    sof = b"\xff\xc0" + struct.pack(">HBHH", 17, 8, h, w) + b"\x03" + b"\x00" * 9
    sos = b"\xff\xda" + struct.pack(">H", 12) + b"\x03" + b"\x00" * 9
    return b"\xff\xd8" + app + sof + sos + b"\x12\x34" * 200 + b"\xff\xd9"


def mp4(seconds: int, fps: int, w: int, h: int, moov_last: bool = True) -> bytes:
    scale = 1000
    ftyp = box(b"ftyp", b"isom\x00\x00\x02\x00isomiso2mp41")

    def moov_at(first: int) -> bytes:
        mvhd = box(
            b"mvhd", b"\x00" * 12 + struct.pack(">II", scale, seconds * scale) + b"\x00" * 80
        )
        tkhd = box(b"tkhd", b"\x00" * 76 + struct.pack(">II", w << 16, h << 16))
        hdlr = box(b"hdlr", b"\x00" * 8 + b"vide" + b"\x00" * 12)
        mdhd = box(b"mdhd", b"\x00" * 12 + struct.pack(">II", scale, seconds * scale) + b"\x00" * 4)
        stts = box(b"stts", b"\x00" * 4 + struct.pack(">III", 1, seconds * fps, scale // fps))
        stco = box(b"stco", b"\x00" * 4 + struct.pack(">III", 2, first, first + 30_000))
        mdia = box(b"mdia", mdhd + hdlr + box(b"minf", box(b"stbl", stts + stco)))
        return box(b"moov", mvhd + box(b"trak", tkhd + mdia))

    mdat = box(b"mdat", b"\x00" * 70_000)
    if moov_last:
        return ftyp + mdat + moov_at(len(ftyp) + 8)
    size = len(moov_at(0))
    return ftyp + moov_at(len(ftyp) + size + 8) + mdat


class Body:
    def __init__(self, data: bytes) -> None:
        self.data = data

    def read(self) -> bytes:
        return self.data


class FakeS3:
    def __init__(self, files: dict[str, bytes], denied: bool = False) -> None:
        self.files, self.denied = files, denied
        self.put: dict[str, bytes] = {}

    def get_object(self, **kw: Any) -> dict[str, Any]:
        if self.denied:
            raise PermissionError("AccessDenied")
        data = self.files[f"s3://{kw['Bucket']}/{kw['Key']}"]
        if "Range" not in kw:
            return {"Body": Body(data)}
        start, end = (int(x) for x in kw["Range"].removeprefix("bytes=").split("-"))
        if start >= len(data):
            raise ValueError("InvalidRange: The requested range is not satisfiable")
        part = data[start : end + 1]
        return {"Body": Body(part), "ContentRange": f"bytes {start}-{end}/{len(data)}"}

    def put_object(self, **kw: Any) -> None:
        self.put[f"s3://{kw['Bucket']}/{kw['Key']}"] = kw["Body"]

    def get_paginator(self, name: str) -> "FakeS3":
        return self

    def paginate(self, **kw: Any) -> list[dict[str, Any]]:
        if self.denied:
            raise PermissionError("AccessDenied")
        base = f"s3://{kw['Bucket']}/{kw['Prefix']}"
        stamp = datetime(2026, 12, 1, tzinfo=UTC)
        keys = [u for u in self.files if u.startswith(base)]
        contents = [
            {
                "Key": u.split("/", 3)[3],
                "Size": len(self.files[u]),
                "ETag": "e",
                "LastModified": stamp,
            }
            for u in keys
        ]
        return [{"Contents": contents}]


def planted() -> dict[str, bytes]:
    files = {}
    for i in range(5):
        files[f"s3://{BUCKET}/set/pics/a/{i}.png"] = png(32 + i, 24)
        files[f"s3://{BUCKET}/set/pics/b/{i}.jpg"] = jpeg(64, 48 + i)
    for i in range(2):
        files[f"s3://{BUCKET}/set/clips/{i}.mp4"] = mp4(10 + i, 25, 320, 240, moov_last=i == 0)
    files[f"s3://{BUCKET}/set/broken.jpg"] = b"not an image at all"
    return files


def test_probe_reads_sizes_and_clip_timing() -> None:
    s3 = FakeS3(planted())
    got = probe(s3, f"s3://{BUCKET}/set/clips/0.mp4")
    assert (got["kind"], got["width"], got["height"]) == ("video", 320, 240)
    assert (got["duration_seconds"], got["frames_per_second"]) == (10.0, 25.0)
    assert probe(s3, f"s3://{BUCKET}/set/clips/1.mp4")["duration_seconds"] == 11.0
    pic = probe(s3, f"s3://{BUCKET}/set/pics/b/2.jpg")
    assert (pic["content_type"], pic["width"], pic["height"]) == ("image/jpeg", 64, 50)
    assert probe(s3, f"s3://{BUCKET}/set/broken.jpg")["reason"].startswith("not an image")
    assert probe(FakeS3({}, denied=True), f"s3://{BUCKET}/x.png")["reason"].startswith(
        "cannot read"
    )


@pytest.mark.parametrize(
    ("head", "fmt", "size"),
    [
        (b"GIF89a" + struct.pack("<HH", 7, 9), "gif", (7, 9)),
        (b"BM" + b"\x00" * 16 + struct.pack("<ii", 5, -6), "bmp", (5, 6)),
        (
            b"RIFF\x00\x00\x00\x00WEBPVP8X"
            + b"\x00" * 8
            + (9).to_bytes(3, "little")
            + (4).to_bytes(3, "little"),
            "webp",
            (10, 5),
        ),
        (b"\x00" * 8, "tiff", None),
    ],
)
def test_image_size_by_format(head: bytes, fmt: str, size: tuple[int, int] | None) -> None:
    assert image_size(head, fmt) == size


def test_sniff_never_reads_the_name() -> None:
    assert kinds.sniff(png(1, 1)).kind == "image"  # type: ignore[union-attr]
    assert kinds.sniff(mp4(1, 1, 1, 1)[:64]).kind == "video"  # type: ignore[union-attr]
    heic = b"\x00\x00\x00\x18ftypheic" + b"\x00" * 8
    assert kinds.sniff(heic).format == "heif"  # type: ignore[union-attr]
    assert kinds.sniff(b"plain text") is None


def run_load(
    spark: SparkSession, s3: FakeS3, dataset: str, manifest: str | None = None
) -> dict[str, Any]:
    argv = [
        "--dataset_id",
        dataset,
        "--dataset_version",
        "1",
        "--prefix",
        f"s3://{BUCKET}/set/",
        "--catalog",
        "local",
    ]
    argv += ["--summary_uri", f"s3://out/ingest/{dataset}/1/objects.json"]
    if manifest:
        argv += ["--manifest_uri", manifest]
    return objects.load(spark, s3, parse_args(argv), lambda: s3)


def test_load_without_manifest_lists_folders_and_skips(spark: SparkSession) -> None:
    summary = run_load(spark, FakeS3(planted()), "objlist")
    assert (summary["rowCount"], summary["objectCount"], summary["skipped"]) == (12, 12, 1)
    assert summary["skippedKeys"] == [
        {"key": "broken.jpg", "reason": "not an image or video by its first bytes"}
    ]
    table = spark.table("local.ceap.ds_objlist")
    assert {"folder_1", "folder_2", "modified", "object_uri", "width", "duration_seconds"} <= set(
        table.columns
    )
    assert table.where("folder_1 = 'clips'").count() == 2
    assert len(summary["manifestSha256"]) == 64


def test_load_with_segment_rows_and_refusals(spark: SparkSession, tmp_path: Path) -> None:
    files = planted()
    rows: list[dict[str, object]] = [{"key": f"pics/a/{i}.png", "label": "a"} for i in range(5)]
    rows += [
        {"key": "clips/0.mp4", "start_seconds": s, "end_seconds": s + 4, "label": "walk"}
        for s in (0, 4)
    ]
    rows += [{"key": "clips/1.mp4", "start_seconds": 8, "end_seconds": 30, "label": "run"}]
    files["s3://owner-media/m.jsonl"] = "\n".join(json.dumps(r) for r in rows).encode()
    summary = run_load(spark, FakeS3(files), "objseg", "s3://owner-media/m.jsonl")
    assert (summary["rowCount"], summary["segmentRows"], summary["skipped"]) == (7, 2, 1)
    assert summary["skippedKeys"][0]["reason"] == "the span ends after the clip"
    files["s3://owner-media/m.jsonl"] += b"\n" + json.dumps(rows[0]).encode()
    with pytest.raises(LoadError, match="row keys appear twice: pics/a/0.png"):
        run_load(spark, FakeS3(files), "objdup", "s3://owner-media/m.jsonl")
    with pytest.raises(LoadError, match="cannot list"):
        run_load(spark, FakeS3(files, denied=True), "objdenied")


def test_profile_tags_the_object_column_and_no_event_time(spark: SparkSession) -> None:
    files = planted()
    files["s3://owner-media/m.csv"] = (
        "key,caption\n" + "".join(f"pics/a/{i}.png,c{i}\n" for i in range(5))
    ).encode()
    run_load(spark, FakeS3(files), "objprof", "s3://owner-media/m.csv")
    s3 = FakeS3(files)
    argv = [
        "--dataset_id",
        "objprof",
        "--dataset_version",
        "1",
        "--catalog",
        "local",
        "--summary_uri",
        "s3://out/p/objprof/1/summary.json",
    ]
    profile_main(argv, s3)
    doc = json.loads(s3.put["s3://out/p/objprof/1/kinds.json"])
    validate_file("kinds", doc)
    by = {c["column"]: c for c in doc["columns"]}
    assert by["object_uri"]["inputKind"] == "image"
    assert by["caption"]["inputKind"] == "tabular"
    assert doc["eventTime"] is None
    assert doc["objects"]["count"] == 5
    kept = spark.table("local.ceap.ds_objprof__kinds").where("column_name = 'object_uri'").first()
    assert kept is not None and kept["input_kind"] == "image"


def gif(w: int, h: int) -> bytes:
    image = (
        b"\x2c"
        + struct.pack("<HHHH", 0, 0, w, h)
        + b"\x00"
        + b"\x02"
        + b"\x04"
        + b"\x01" * 4
        + b"\x00"
    )
    return b"GIF89a" + struct.pack("<HH", w, h) + b"\x00\x00\x00" + image + b"\x3b"


def bmp(w: int, h: int) -> bytes:
    pixels = ((w * 24 + 31) // 32) * 4 * h
    size = 54 + pixels
    head = b"BM" + struct.pack("<I4xI", size, 54) + struct.pack("<IiiHHI", 40, w, -h, 1, 24, 0)
    return head + b"\x00" * (54 - len(head)) + b"\x00" * pixels


def webp(w: int, h: int) -> bytes:
    vp8x = b"\x00" * 4 + (w - 1).to_bytes(3, "little") + (h - 1).to_bytes(3, "little")
    body = (
        b"WEBP"
        + b"VP8X"
        + struct.pack("<I", 10)
        + vp8x
        + b"ALPH"
        + struct.pack("<I", 4)
        + b"\x00" * 4
    )
    return b"RIFF" + struct.pack("<I", len(body)) + body


def tiff(w: int, h: int) -> bytes:
    entries = struct.pack("<HHI4s", 256, 3, 1, struct.pack("<H", w) + b"\x00\x00")
    entries += struct.pack("<HHI4s", 257, 4, 1, struct.pack("<I", h))
    entries += struct.pack("<HHII", 273, 4, 1, 50) + struct.pack("<HHII", 279, 4, 1, w * h)
    head = b"II*\x00" + struct.pack("<I", 8) + struct.pack("<H", 4) + entries + b"\x00\x00\x00\x00"
    return head + b"\x00" * (50 - len(head)) + b"\x00" * (w * h)


def heif(w: int, h: int, brand: bytes = b"heic") -> bytes:
    ispe = box(b"ispe", b"\x00" * 4 + struct.pack(">II", w, h))
    meta = box(b"meta", b"\x00" * 4 + box(b"iprp", box(b"ipco", ispe)))
    return box(b"ftyp", brand + b"\x00" * 4 + b"mif1") + meta + box(b"mdat", b"\x00" * 400)


def avi(seconds: int, fps: int, w: int, h: int) -> bytes:
    avih = struct.pack("<IIIIIIIIII", 1_000_000 // fps, 0, 0, 0, seconds * fps, 0, 1, 0, w, h)
    avih += b"\x00" * 16
    hdrl = b"LIST" + struct.pack("<I", 4 + 8 + len(avih)) + b"hdrl"
    hdrl += b"avih" + struct.pack("<I", len(avih)) + avih
    movi = b"LIST" + struct.pack("<I", 4 + 8 + 2000) + b"movi" + b"00dc" + struct.pack("<I", 2000)
    movi += b"\x00" * 2000
    body = b"AVI " + hdrl + movi
    return b"RIFF" + struct.pack("<I", len(body)) + body


WHOLE_IMAGES = [
    ("png", png(30, 20)),
    ("jpg", jpeg(30, 20)),
    ("gif", gif(30, 20)),
    ("bmp", bmp(30, 20)),
    ("webp", webp(30, 20)),
    ("tif", tiff(30, 20)),
    ("heic", heif(30, 20)),
    ("avif", heif(30, 20, b"avif")),
]
HEADERS = {
    "png": 33,
    "jpg": 45,
    "gif": 13,
    "bmp": 54,
    "webp": 30,
    "tif": 50,
    "heic": 76,
    "avif": 76,
}
IMAGES = [(e, d, len(d) // 2) for e, d in WHOLE_IMAGES] + [
    (e, d, HEADERS[e]) for e, d in WHOLE_IMAGES
]
IMAGES += [(e, d, n) for e, d, n in [("png", png(30, 20), 20), ("jpg", jpeg(30, 20), 25)]]


@pytest.mark.parametrize(("ext", "data", "cut"), IMAGES)
def test_every_image_kind_is_kept_whole_and_skipped_cut(ext: str, data: bytes, cut: int) -> None:
    s3 = FakeS3({f"s3://{BUCKET}/a.{ext}": data, f"s3://{BUCKET}/b.{ext}": data[:cut]})
    whole = probe(s3, f"s3://{BUCKET}/a.{ext}")
    assert (whole["reason"], whole["width"], whole["height"]) == (None, 30, 20)
    part = probe(s3, f"s3://{BUCKET}/b.{ext}")
    assert part["kind"] == "image"
    assert part["reason"], part


WHOLE_VIDEOS = [
    ("mp4", mp4(10, 25, 320, 240)),
    ("mp4", mp4(10, 25, 320, 240, moov_last=False)),
    ("avi", avi(8, 25, 320, 240)),
]
VIDEOS = [(e, d, len(d) // 2) for e, d in WHOLE_VIDEOS]
VIDEOS += [("mp4", mp4(10, 25, 320, 240), 400), ("avi", avi(8, 25, 320, 240), 50)]


def test_an_mp4_header_with_no_media_data_is_skipped() -> None:
    whole = mp4(10, 25, 320, 240, moov_last=False)
    head = whole[: whole.index(b"mdat") - 4]
    got = probe(FakeS3({f"s3://{BUCKET}/h.mp4": head}), f"s3://{BUCKET}/h.mp4")
    assert got["reason"] == "the file is not whole: it holds no media data"


@pytest.mark.parametrize(("ext", "data", "cut"), VIDEOS)
def test_every_clip_kind_is_kept_whole_and_skipped_cut(ext: str, data: bytes, cut: int) -> None:
    s3 = FakeS3({f"s3://{BUCKET}/a.{ext}": data, f"s3://{BUCKET}/b.{ext}": data[:cut]})
    whole = probe(s3, f"s3://{BUCKET}/a.{ext}")
    assert whole["reason"] is None
    assert (whole["width"], whole["height"], whole["frames_per_second"]) == (320, 240, 25.0)
    assert whole["duration_seconds"] in (8.0, 10.0)
    part = probe(s3, f"s3://{BUCKET}/b.{ext}")
    assert part["kind"] == "video"
    assert part["reason"], part


@pytest.mark.parametrize(
    "head",
    [
        b"\x1a\x45\xdf\xa3" + b"\x00" * 60,
        b"\x00\x00\x01\xba" + b"\x00" * 60,
        b"FLV\x01" + b"\x00" * 60,
    ],
)
def test_a_clip_whose_length_cannot_be_read_is_skipped(head: bytes) -> None:
    got = probe(FakeS3({f"s3://{BUCKET}/c": head}), f"s3://{BUCKET}/c")
    assert got["kind"] == "video"
    fmt = got["content_type"]
    assert got["reason"].startswith("cannot read the length and frame rate and width and height of")
    assert fmt.startswith("video/")
