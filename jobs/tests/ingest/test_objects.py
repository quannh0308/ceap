import json
import struct
import zlib
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks.contract import validate_file
from ceap_jobs.ingest import objects, whole
from ceap_jobs.ingest.objects import LoadError, image_size, parse_args, probe
from ceap_jobs.profile import kinds
from ceap_jobs.profile.job import main as profile_main
from tests.ingest import media

BUCKET = "owner-media"


def box(kind: bytes, body: bytes) -> bytes:
    return struct.pack(">I", 8 + len(body)) + kind + body


def chunk(kind: bytes, body: bytes) -> bytes:
    return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body))


def png(w: int, h: int) -> bytes:
    return media.image("png", w, h)


def jpeg(w: int, h: int) -> bytes:
    return media.image("jpg", w, h)


def mp4(seconds: int, fps: int, w: int, h: int, moov_last: bool = True) -> bytes:
    return media.clip("mp4", seconds, fps, w, h, faststart=not moov_last)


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
    return media.image("gif", w, h)


def bmp(w: int, h: int) -> bytes:
    return media.image("bmp", w, h)


def webp(w: int, h: int) -> bytes:
    return media.image("webp", w, h)


def tiff(w: int, h: int) -> bytes:
    return media.image("tif", w, h)


def heif(w: int, h: int, brand: bytes = b"heic") -> bytes:
    ispe = box(b"ispe", b"\x00" * 4 + struct.pack(">II", w, h))
    meta = box(b"meta", b"\x00" * 4 + box(b"iprp", box(b"ipco", ispe)))
    return box(b"ftyp", brand + b"\x00" * 4 + b"mif1") + meta + box(b"mdat", b"\x00" * 400)


def avi(seconds: int, fps: int, w: int, h: int) -> bytes:
    return media.clip("avi", seconds, fps, w, h)


IMAGE_EXTS = ["png", "jpg", "gif", "bmp", "webp", "tif", "avif", "heic"]
WHOLE_IMAGES = [(e, media.image(e, 30, 20)) for e in IMAGE_EXTS]
IMAGES = [(e, d, len(d) // 2) for e, d in WHOLE_IMAGES]
IMAGES += [(e, d, len(d) - 1) for e, d in WHOLE_IMAGES]
IMAGES += [(e, d, media.header_end(e, d)) for e, d in WHOLE_IMAGES]


def test_a_heif_header_over_blank_data_is_skipped_in_plain_words() -> None:
    s3 = FakeS3({f"s3://{BUCKET}/a.heic": heif(30, 20)})
    got = probe(s3, f"s3://{BUCKET}/a.heic")
    assert got["reason"].startswith("the file is not whole: its image data does not decode"), got
    assert " object at 0x" not in got["reason"]


def heif_with_primary(w: int, h: int, clap: tuple[int, int], turn: int) -> bytes:
    tile = box(b"ispe", b"\x00" * 4 + struct.pack(">II", 64, 64))
    full = box(b"ispe", b"\x00" * 4 + struct.pack(">II", w, h))
    crop = box(b"clap", struct.pack(">8I", clap[0], 1, clap[1], 1, 0, 1, 0, 1))
    rot = box(b"irot", bytes([turn]))
    ipma = b"\x00" * 4 + struct.pack(">IHB", 2, 1, 1) + b"\x81" + struct.pack(">HB", 2, 3)
    ipma += bytes([0x82, 0x03, 0x04])
    iprp = box(b"iprp", box(b"ipco", tile + full + crop + rot) + box(b"ipma", ipma))
    pitm = box(b"pitm", b"\x00" * 4 + struct.pack(">H", 2))
    meta = box(b"meta", b"\x00" * 4 + pitm + iprp)
    return box(b"ftyp", b"heic" + b"\x00" * 4 + b"mif1") + meta + box(b"mdat", b"\x00" * 400)


@pytest.mark.parametrize(
    ("turn", "size"), [(0, (4000, 3000)), (1, (3000, 4000)), (2, (4000, 3000))]
)
def test_a_heif_size_is_its_primary_item_after_crop_and_turn(
    turn: int, size: tuple[int, int]
) -> None:
    data = heif_with_primary(4032, 3024, (4000, 3000), turn)
    assert objects.heif_size(data) == size


def huge_png(w: int, h: int) -> bytes:
    ihdr = struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)
    return media.image("png", 30, 20)[:8] + box_png(b"IHDR", ihdr) + box_png(b"IEND", b"")


def box_png(kind: bytes, body: bytes) -> bytes:
    crc = struct.pack(">I", zlib.crc32(kind + body))
    return struct.pack(">I", len(body)) + kind + body + crc


@pytest.mark.parametrize(
    ("name", "data"), [("big.heic", heif(40000, 30000)), ("big.png", huge_png(40000, 30000))]
)
def test_an_image_declaring_too_many_pixels_never_reaches_a_decoder(
    name: str, data: bytes, monkeypatch: pytest.MonkeyPatch
) -> None:
    def no_decode(_: bytes, fmt: str) -> str:
        raise AssertionError(f"the {fmt} decoder ran")

    monkeypatch.setattr(whole, "decode_image", no_decode)
    got = probe(FakeS3({f"s3://{BUCKET}/{name}": data}), f"s3://{BUCKET}/{name}")
    assert (got["width"], got["height"]) == (40000, 30000)
    assert got["reason"] == (
        "it declares 40000 x 30000 pixels, over the 89478485 pixel limit for decoding an image"
    )


@pytest.mark.parametrize("ext", ["heic", "avif"])
def test_a_whole_heif_or_avif_photo_is_kept_with_its_size(ext: str) -> None:
    s3 = FakeS3({f"s3://{BUCKET}/p.{ext}": media.image(ext, 640, 480)})
    got = probe(s3, f"s3://{BUCKET}/p.{ext}")
    assert (got["reason"], got["width"], got["height"]) == (None, 640, 480), got


@pytest.mark.parametrize("ext", ["png", "jpg", "gif", "tif", "avif", "heic", "mp4", "mov", "avi"])
def test_a_random_body_under_a_valid_structure_is_skipped(ext: str) -> None:
    good = (
        media.clip(ext, 2, 10, 64, 48)
        if ext in ("mp4", "mov", "avi")
        else media.image(ext, 150, 102)
    )
    bad = media.random_body(ext, good)
    assert len(bad) == len(good)
    s3 = FakeS3({f"s3://{BUCKET}/g.{ext}": good, f"s3://{BUCKET}/b.{ext}": bad})
    assert probe(s3, f"s3://{BUCKET}/g.{ext}")["reason"] is None
    reason = probe(s3, f"s3://{BUCKET}/b.{ext}")["reason"]
    assert reason.startswith("the file is not whole:"), reason
    assert "struct" not in reason and "Error -3" not in reason


@pytest.mark.parametrize(("ext", "data", "cut"), IMAGES)
def test_every_image_kind_is_kept_whole_and_skipped_cut(ext: str, data: bytes, cut: int) -> None:
    s3 = FakeS3({f"s3://{BUCKET}/a.{ext}": data, f"s3://{BUCKET}/b.{ext}": data[:cut]})
    whole = probe(s3, f"s3://{BUCKET}/a.{ext}")
    assert (whole["reason"], whole["width"], whole["height"]) == (None, 30, 20), whole
    part = probe(s3, f"s3://{BUCKET}/b.{ext}")
    assert part["kind"] == "image"
    assert part["reason"], part


WHOLE_VIDEOS = [
    ("mp4", mp4(4, 10, 96, 64)),
    ("mp4", mp4(4, 10, 96, 64, moov_last=False)),
    ("mov", media.clip("mov", 4, 10, 96, 64)),
    ("avi", avi(4, 10, 96, 64)),
]
VIDEOS = [(e, d, len(d) // 2) for e, d in WHOLE_VIDEOS]
VIDEOS += [(e, d, len(d) - 1) for e, d in WHOLE_VIDEOS]
VIDEOS += [(e, d, media.header_end(e, d)) for e, d in WHOLE_VIDEOS]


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
    assert (whole["width"], whole["height"], whole["frames_per_second"]) == (96, 64, 10.0)
    assert whole["duration_seconds"] == pytest.approx(4.0, abs=0.2)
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


def test_an_import_warning_inside_the_decoder_does_not_break_a_good_image(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    import warnings

    from PIL import Image

    real = Image.open

    def noisy(*args: Any, **kwargs: Any) -> Any:
        warnings.warn(
            "find_spec() not found; falling back to find_module()", ImportWarning, stacklevel=1
        )
        return real(*args, **kwargs)

    monkeypatch.setattr(Image, "open", noisy)
    for ext in ("tif", "webp", "png"):
        s3 = FakeS3({f"s3://{BUCKET}/a.{ext}": media.image(ext, 60, 40)})
        assert probe(s3, f"s3://{BUCKET}/a.{ext}")["reason"] is None


def test_a_truncation_warning_from_the_decoder_breaks_the_image() -> None:
    data = media.image("tif", 60, 40)
    s3 = FakeS3({f"s3://{BUCKET}/a.tif": data[:-1]})
    assert probe(s3, f"s3://{BUCKET}/a.tif")["reason"].startswith("the file is not whole:")


def jpeg_cases() -> dict[str, bytes]:
    good = media.image("jpg", 200, 150)
    start = media.header_end("jpg", good)
    scan = media.noise(len(good) - start - 2, 11).replace(b"\xff", b"\x12")
    flip = bytearray(good)
    mid = start + (len(good) - start) // 2
    for q in range(mid, mid + 400):
        if flip[q] != 0xFF and flip[q - 1] != 0xFF:
            flip[q] = (flip[q] * 37 + 11) % 255
    return {
        "good": good,
        "header_only": good[:start] + b"\xff\xd9",
        "random_scan": good[:start] + scan + b"\xff\xd9",
        "midflip": bytes(flip),
    }


@pytest.mark.parametrize(
    ("case", "reason"),
    [
        (
            "header_only",
            "the file is not whole: it has no image data between its header and its end marker",
        ),
        ("random_scan", "the file is not whole: its image data does not decode"),
        ("midflip", "the file is not whole: its image data does not decode"),
    ],
)
def test_a_jpeg_whose_scan_is_missing_or_corrupt_is_skipped(case: str, reason: str) -> None:
    s3 = FakeS3({f"s3://{BUCKET}/a.jpg": jpeg_cases()[case]})
    got = probe(s3, f"s3://{BUCKET}/a.jpg")["reason"]
    assert got.startswith(reason), got
